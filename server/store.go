package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"today/shared"
)

const tombstoneTTLMs = int64(90) * 24 * 3600 * 1000

type serverState struct {
	ServerSeq   int64                  `json:"serverSeq"`
	MinValidSeq int64                  `json:"minValidSeq"`
	Items       map[string]shared.Item `json:"items"`
	Settings    shared.Settings        `json:"settings"`
	Routes      map[string]int         `json:"routes,omitempty"`
}

// Store manages atomic JSON state persistence and serverSeq ordering.
type Store struct {
	mu    sync.Mutex
	path  string
	state serverState
}

// OpenStore loads or initializes persistent server state inside dataDir.
func OpenStore(dataDir string) (*Store, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	path := filepath.Join(dataDir, "state.json")
	st := serverState{
		Items:  map[string]shared.Item{},
		Routes: map[string]int{},
	}
	data, err := os.ReadFile(path)
	if err == nil && len(data) > 0 {
		if err := json.Unmarshal(data, &st); err != nil {
			return nil, fmt.Errorf("decode state: %w", err)
		}
		if st.Items == nil {
			st.Items = map[string]shared.Item{}
		}
		if st.Routes == nil {
			st.Routes = map[string]int{}
		}
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return &Store{path: path, state: st}, nil
}

func (s *Store) saveLocked() error {
	data, err := json.MarshalIndent(s.state, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func routeKey(from, to shared.Coord) string {
	return fmt.Sprintf("%.6f,%.6f->%.6f,%.6f", from.Lng, from.Lat, to.Lng, to.Lat)
}

func parseRouteKey(k string) (shared.RouteEntry, bool) {
	var e shared.RouteEntry
	n, err := fmt.Sscanf(k, "%f,%f->%f,%f", &e.From.Lng, &e.From.Lat, &e.To.Lng, &e.To.Lat)
	return e, err == nil && n == 4
}

// GetRoute returns a cached route duration in minutes if present.
func (s *Store) GetRoute(from, to shared.Coord) (int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.state.Routes[routeKey(from, to)]
	return m, ok
}

// SetRoute caches an off-campus route duration in minutes and persists state.
func (s *Store) SetRoute(from, to shared.Coord, minutes int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := routeKey(from, to)
	if prev, ok := s.state.Routes[k]; ok && prev == minutes {
		return nil
	}
	s.state.Routes[k] = minutes
	return s.saveLocked()
}

// PurgeExpiredTombstones removes tombstones older than 90 days and advances MinValidSeq.
func (s *Store) PurgeExpiredTombstones(nowMs int64) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	purged := s.purgeLocked(nowMs)
	if purged > 0 {
		if err := s.saveLocked(); err != nil {
			return purged, err
		}
	}
	return purged, nil
}

func (s *Store) purgeLocked(nowMs int64) int {
	purged := 0
	for id, it := range s.state.Items {
		if !it.Deleted {
			continue
		}
		delTS := it.TS["_"]
		if delTS > 0 && nowMs-delTS > tombstoneTTLMs {
			if it.ServerSeq > s.state.MinValidSeq {
				s.state.MinValidSeq = it.ServerSeq
			}
			delete(s.state.Items, id)
			purged++
		}
	}
	return purged
}

// ErrBadSyncInput indicates client validation failure (HTTP 400).
type ErrBadSyncInput struct {
	Err error
}

func (e ErrBadSyncInput) Error() string { return e.Err.Error() }
func (e ErrBadSyncInput) Unwrap() error { return e.Err }

// Sync applies incoming changes with field-level LWW, purges expired tombstones, and builds reminders.
func (s *Store) Sync(now time.Time, req shared.SyncRequest, travel shared.TravelQuerier) (shared.SyncResponse, error) {
	nowMs := now.UnixMilli()

	normSettings, err := shared.ValidateAndNormalizeSettings(req.Settings)
	if err != nil {
		return shared.SyncResponse{}, ErrBadSyncInput{Err: err}
	}

	s.mu.Lock()
	mutated := s.purgeLocked(nowMs) > 0
	resetRequired := req.SinceSeq > 0 && req.SinceSeq < s.state.MinValidSeq

	incomingTombstoneHits := map[string]bool{}
	if !resetRequired {
		mergedSettings, settingsChanged := shared.MergeSettings(s.state.Settings, normSettings)
		if settingsChanged {
			s.state.ServerSeq++
			s.state.Settings = mergedSettings
			mutated = true
		}

		for _, raw := range req.Changes {
			norm, err := shared.ValidateAndNormalizeItem(raw, s.state.Settings)
			if err != nil {
				s.mu.Unlock()
				return shared.SyncResponse{}, ErrBadSyncInput{Err: err}
			}
			base := s.state.Items[norm.ID]
			if base.Deleted {
				incomingTombstoneHits[norm.ID] = true
			}
			merged, changed := shared.MergeItem(base, norm)
			if changed {
				s.state.ServerSeq++
				merged.ServerSeq = s.state.ServerSeq
				s.state.Items[merged.ID] = merged
				mutated = true
			}
		}
	}

	if mutated {
		if err := s.saveLocked(); err != nil {
			s.mu.Unlock()
			return shared.SyncResponse{}, err
		}
	}

	var changes []shared.Item
	switch {
	case resetRequired:
		changes = s.activeItemsLocked()
	case req.SinceSeq == 0:
		changes = s.activeItemsLocked()
		for id := range incomingTombstoneHits {
			if it, ok := s.state.Items[id]; ok && it.Deleted {
				changes = append(changes, cloneServerItem(it))
			}
		}
	default:
		for _, it := range s.state.Items {
			if it.ServerSeq > req.SinceSeq {
				changes = append(changes, cloneServerItem(it))
			}
		}
	}
	sort.Slice(changes, func(i, j int) bool {
		if changes[i].ServerSeq != changes[j].ServerSeq {
			return changes[i].ServerSeq < changes[j].ServerSeq
		}
		return changes[i].ID < changes[j].ID
	})

	allItems := s.allItemsLocked()
	settingsSnapshot := s.state.Settings
	serverSeq := s.state.ServerSeq
	minValidSeq := s.state.MinValidSeq
	s.mu.Unlock()

	winStart := now.Add(-24 * time.Hour)
	horizon := now.Add(14 * 24 * time.Hour)
	occs := shared.ExpandOccurrences(allItems, settingsSnapshot, winStart, horizon)
	conflicts := shared.DetectConflicts(occs, settingsSnapshot.CampusCoord, travel)
	reminders := shared.BuildReminders(occs, conflicts, now, horizon)

	routes := s.snapshotRoutes()

	return shared.SyncResponse{
		ServerSeq:     serverSeq,
		MinValidSeq:   minValidSeq,
		ServerTime:    nowMs,
		ResetRequired: resetRequired,
		Changes:       changes,
		Reminders:     reminders,
		Routes:        routes,
		Settings:      settingsSnapshot,
	}, nil
}

func (s *Store) activeItemsLocked() []shared.Item {
	out := make([]shared.Item, 0, len(s.state.Items))
	for _, it := range s.state.Items {
		if !it.Deleted {
			out = append(out, cloneServerItem(it))
		}
	}
	return out
}

func (s *Store) allItemsLocked() []shared.Item {
	out := make([]shared.Item, 0, len(s.state.Items))
	for _, it := range s.state.Items {
		out = append(out, cloneServerItem(it))
	}
	return out
}

func (s *Store) snapshotRoutes() []shared.RouteEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.state.Routes) == 0 {
		return nil
	}
	keys := make([]string, 0, len(s.state.Routes))
	for k := range s.state.Routes {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]shared.RouteEntry, 0, len(keys))
	for _, k := range keys {
		if entry, ok := parseRouteKey(k); ok {
			entry.Minutes = s.state.Routes[k]
			out = append(out, entry)
		}
	}
	return out
}

func cloneServerItem(it shared.Item) shared.Item {
	it.SkipDates = slices.Clone(it.SkipDates)
	it.Meta.Steps = slices.Clone(it.Meta.Steps)
	it.Meta.Attachments = slices.Clone(it.Meta.Attachments)
	it.TS = maps.Clone(it.TS)
	return it
}

// TokenInfo describes a device token entry stored in tokens.txt.
type TokenInfo struct {
	Token     string
	Comment   string
	LineIndex int
}

// TokenAuth validates bearer tokens by hot-reloading tokens.txt on file stat changes.
type TokenAuth struct {
	mu      sync.Mutex
	path    string
	modTime time.Time
	size    int64
	tokens  map[string]bool
}

// NewTokenAuth creates a hot-reloading token validator backed by dataDir/tokens.txt.
func NewTokenAuth(dataDir string) *TokenAuth {
	return &TokenAuth{
		path:   filepath.Join(dataDir, "tokens.txt"),
		tokens: map[string]bool{},
	}
}

// Valid reports whether token currently exists in tokens.txt.
func (a *TokenAuth) Valid(token string) bool {
	if token == "" {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()

	info, err := os.Stat(a.path)
	if err != nil {
		a.tokens = map[string]bool{}
		a.modTime = time.Time{}
		a.size = 0
		return false
	}
	if !info.ModTime().Equal(a.modTime) || info.Size() != a.size {
		entries, err := loadTokenEntries(a.path)
		if err != nil {
			return false
		}
		m := make(map[string]bool, len(entries))
		for _, e := range entries {
			m[e.Token] = true
		}
		a.tokens = m
		a.modTime = info.ModTime()
		a.size = info.Size()
	}
	return a.tokens[token]
}

// AddToken generates a random device token and appends it to dataDir/tokens.txt.
func AddToken(dataDir, label string) (string, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return "", err
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	token := hex.EncodeToString(raw[:])
	label = strings.TrimSpace(label)
	if label == "" {
		label = "device"
	}
	line := fmt.Sprintf("%s # %s %s\n", token, label, time.Now().UTC().Format(time.RFC3339))

	path := filepath.Join(dataDir, "tokens.txt")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	if _, err := f.WriteString(line); err != nil {
		return "", err
	}
	return token, nil
}

// ListTokens reads active token entries from dataDir/tokens.txt.
func ListTokens(dataDir string) ([]TokenInfo, error) {
	return loadTokenEntries(filepath.Join(dataDir, "tokens.txt"))
}

func loadTokenEntries(path string) ([]TokenInfo, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	lines := strings.Split(string(data), "\n")
	var out []TokenInfo
	for i, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		tokenPart, comment, _ := strings.Cut(line, "#")
		token := strings.TrimSpace(tokenPart)
		if token == "" {
			continue
		}
		out = append(out, TokenInfo{
			Token:     token,
			Comment:   strings.TrimSpace(comment),
			LineIndex: i + 1,
		})
	}
	return out, nil
}
