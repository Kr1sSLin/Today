package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/sqlite"

	"today/shared"
)

const (
	kvSinceSeq      = "since_seq"
	kvClockOffsetMs = "clock_offset_ms"
	kvSettingsJSON  = "settings_json"
	kvSettingsDirty = "settings_dirty"
	kvRemindersJSON = "reminders_json"
	kvServerURL     = "server_url"
	kvNotifyEnabled = "notify_enabled"
	kvShowTeacher   = "show_teacher"
)

// SecretStore abstracts device token storage (mygo.Secrets in production, memory in tests).
type SecretStore interface {
	GetToken() (string, error)
	SetToken(token string) error
}

type mygoSecretStore struct{}

func (mygoSecretStore) GetToken() (string, error) {
	b, err := mygo.Secrets.Service("today").Get("device_token")
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func (mygoSecretStore) SetToken(token string) error {
	return mygo.Secrets.Service("today").Set("device_token", []byte(token))
}

// AppPrefs stores per-device preferences that are not synced across devices.
type AppPrefs struct {
	ServerURL     string
	NotifyEnabled bool
	ShowTeacher   bool
}

// SyncOutcome summarizes one client-server sync round-trip.
type SyncOutcome struct {
	ServerSeq     int64
	ResetRequired bool
	Applied       int
}

// LocalStore persists items, settings, routes, reminders, and fired notification history in SQLite.
type LocalStore struct {
	db      *sqlite.DB
	secrets SecretStore
	nowFn   func() time.Time

	syncMu sync.Mutex
	mu     sync.RWMutex
	routes map[string]int
}

// DefaultDBPath returns the SQLite database path under mygo.PathUserData.
func DefaultDBPath() (string, error) {
	dir, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return filepath.Join(dir, "today.db"), nil
}

// OpenLocalStore opens SQLite storage, initializes schema, and loads cached routes.
func OpenLocalStore(ctx context.Context, dbPath string, secrets SecretStore) (*LocalStore, error) {
	if secrets == nil {
		secrets = mygoSecretStore{}
	}
	db, err := sqlite.Open(ctx, dbPath, sqlite.OpenOptions{})
	if err != nil {
		return nil, err
	}
	stmts := []sqlite.Statement{
		{SQL: `CREATE TABLE IF NOT EXISTS items (id TEXT PRIMARY KEY, json TEXT NOT NULL, dirty INTEGER NOT NULL DEFAULT 0)`},
		{SQL: `CREATE TABLE IF NOT EXISTS meta_kv (k TEXT PRIMARY KEY, v TEXT NOT NULL)`},
		{SQL: `CREATE TABLE IF NOT EXISTS routes (key TEXT PRIMARY KEY, minutes INTEGER NOT NULL)`},
		{SQL: `CREATE TABLE IF NOT EXISTS fired_reminders (id TEXT PRIMARY KEY, fired_at INTEGER NOT NULL)`},
	}
	if _, err := db.Transaction(ctx, stmts); err != nil {
		_ = db.Close()
		return nil, err
	}

	s := &LocalStore{
		db:      db,
		secrets: secrets,
		nowFn:   time.Now,
		routes:  map[string]int{},
	}
	if err := s.reloadRoutes(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the underlying SQLite connection.
func (s *LocalStore) Close() error {
	return s.db.Close()
}

func routeKey(from, to shared.Coord) string {
	return fmt.Sprintf("%.6f,%.6f->%.6f,%.6f", from.Lng, from.Lat, to.Lng, to.Lat)
}

func (s *LocalStore) reloadRoutes(ctx context.Context) error {
	rows, err := s.db.Query(ctx, `SELECT key, minutes FROM routes`)
	if err != nil {
		return err
	}
	m := make(map[string]int, len(rows.Values))
	for _, r := range rows.Values {
		k, _ := r[0].(string)
		mins, _ := r[1].(int64)
		if k != "" {
			m[k] = int(mins)
		}
	}
	s.mu.Lock()
	s.routes = m
	s.mu.Unlock()
	return nil
}

// TravelMinutes implements shared.TravelQuerier using locally cached off-campus routes.
func (s *LocalStore) TravelMinutes(from, to shared.Coord) (int, bool) {
	if from.IsZero() || to.IsZero() {
		return 0, false
	}
	if from == to {
		return 0, true
	}
	s.mu.RLock()
	mins, ok := s.routes[routeKey(from, to)]
	s.mu.RUnlock()
	return mins, ok
}

// SaveRoute persists an off-campus route duration locally.
func (s *LocalStore) SaveRoute(ctx context.Context, from, to shared.Coord, minutes int) error {
	k := routeKey(from, to)
	if _, err := s.db.Execute(ctx, `INSERT OR REPLACE INTO routes(key, minutes) VALUES (?, ?)`, k, minutes); err != nil {
		return err
	}
	s.mu.Lock()
	s.routes[k] = minutes
	s.mu.Unlock()
	return nil
}

func (s *LocalStore) getKV(ctx context.Context, k string) (string, bool) {
	rows, err := s.db.Query(ctx, `SELECT v FROM meta_kv WHERE k = ?`, k)
	if err != nil || len(rows.Values) == 0 {
		return "", false
	}
	v, _ := rows.Values[0][0].(string)
	return v, true
}

func (s *LocalStore) setKV(ctx context.Context, k, v string) error {
	_, err := s.db.Execute(ctx, `INSERT OR REPLACE INTO meta_kv(k, v) VALUES (?, ?)`, k, v)
	return err
}

func (s *LocalStore) clockOffsetMs(ctx context.Context) int64 {
	raw, ok := s.getKV(ctx, kvClockOffsetMs)
	if !ok {
		return 0
	}
	v, _ := strconv.ParseInt(raw, 10, 64)
	return v
}

func (s *LocalStore) adjustedNowMs(ctx context.Context) int64 {
	return shared.AdjustedNowMilli(s.nowFn(), s.clockOffsetMs(ctx))
}

// Prefs returns per-device preferences (server URL, notify enabled, show teacher).
func (s *LocalStore) Prefs(ctx context.Context) AppPrefs {
	p := AppPrefs{
		NotifyEnabled: true,
		ShowTeacher:   true,
	}
	if v, ok := s.getKV(ctx, kvServerURL); ok {
		p.ServerURL = strings.TrimSpace(v)
	}
	if v, ok := s.getKV(ctx, kvNotifyEnabled); ok {
		p.NotifyEnabled = v != "0" && v != "false"
	}
	if v, ok := s.getKV(ctx, kvShowTeacher); ok {
		p.ShowTeacher = v != "0" && v != "false"
	}
	return p
}

// SavePrefs persists per-device preferences locally.
func (s *LocalStore) SavePrefs(ctx context.Context, p AppPrefs) error {
	stmts := []sqlite.Statement{
		{SQL: `INSERT OR REPLACE INTO meta_kv(k, v) VALUES (?, ?)`, Args: []any{kvServerURL, strings.TrimSpace(p.ServerURL)}},
		{SQL: `INSERT OR REPLACE INTO meta_kv(k, v) VALUES (?, ?)`, Args: []any{kvNotifyEnabled, boolFlag(p.NotifyEnabled)}},
		{SQL: `INSERT OR REPLACE INTO meta_kv(k, v) VALUES (?, ?)`, Args: []any{kvShowTeacher, boolFlag(p.ShowTeacher)}},
	}
	_, err := s.db.Transaction(ctx, stmts)
	return err
}

func boolFlag(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

// Token reads the device authentication token from SecretStore.
func (s *LocalStore) Token() string {
	tok, err := s.secrets.GetToken()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(tok)
}

// SaveToken stores the device authentication token in SecretStore.
func (s *LocalStore) SaveToken(token string) error {
	return s.secrets.SetToken(strings.TrimSpace(token))
}

// Settings returns global synchronized settings from local cache.
func (s *LocalStore) Settings(ctx context.Context) shared.Settings {
	raw, ok := s.getKV(ctx, kvSettingsJSON)
	if !ok || raw == "" {
		return shared.Settings{}
	}
	var out shared.Settings
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return shared.Settings{}
	}
	return out
}

// SaveSettings validates, timestamps changed fields, and marks settings dirty for sync.
func (s *LocalStore) SaveSettings(ctx context.Context, next shared.Settings) error {
	norm, err := shared.ValidateAndNormalizeSettings(next)
	if err != nil {
		return err
	}
	prev := s.Settings(ctx)
	nowMs := s.adjustedNowMs(ctx)
	if norm.TS == nil {
		norm.TS = map[string]int64{}
	}
	for k, v := range prev.TS {
		if _, ok := norm.TS[k]; !ok {
			norm.TS[k] = v
		}
	}
	bump := func(field string, changed bool) {
		if changed {
			norm.TS[field] = max(nowMs, prev.TS[field]+1)
		}
	}
	bump("termStart", norm.TermStart != prev.TermStart)
	bump("termName", norm.TermName != prev.TermName)
	bump("campusBuildings", strings.Join(norm.CampusBuildings, "\x00") != strings.Join(prev.CampusBuildings, "\x00"))
	bump("campusCoord", norm.CampusCoord != prev.CampusCoord)
	bump("defaultOrigin", norm.DefaultOrigin != prev.DefaultOrigin)
	bump("defaultOriginCoord", norm.DefaultOriginCoord != prev.DefaultOriginCoord)

	b, err := json.Marshal(norm)
	if err != nil {
		return err
	}
	_, err = s.db.Transaction(ctx, []sqlite.Statement{
		{SQL: `INSERT OR REPLACE INTO meta_kv(k, v) VALUES (?, ?)`, Args: []any{kvSettingsJSON, string(b)}},
		{SQL: `INSERT OR REPLACE INTO meta_kv(k, v) VALUES (?, ?)`, Args: []any{kvSettingsDirty, "1"}},
	})
	return err
}

// Items returns all non-deleted items from SQLite sorted by Start ascending.
func (s *LocalStore) Items(ctx context.Context) []shared.Item {
	rows, err := s.db.Query(ctx, `SELECT json FROM items`)
	if err != nil {
		return nil
	}
	out := make([]shared.Item, 0, len(rows.Values))
	for _, r := range rows.Values {
		raw, _ := r[0].(string)
		var it shared.Item
		if err := json.Unmarshal([]byte(raw), &it); err == nil && !it.Deleted {
			out = append(out, it)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Start != out[j].Start {
			return out[i].Start < out[j].Start
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func (s *LocalStore) getItem(ctx context.Context, id string) (shared.Item, bool) {
	rows, err := s.db.Query(ctx, `SELECT json FROM items WHERE id = ?`, id)
	if err != nil || len(rows.Values) == 0 {
		return shared.Item{}, false
	}
	raw, _ := rows.Values[0][0].(string)
	var it shared.Item
	if err := json.Unmarshal([]byte(raw), &it); err != nil {
		return shared.Item{}, false
	}
	return it, true
}

// UpsertItem validates, assigns ULID and field LWW timestamps, and marks the item dirty.
func (s *LocalStore) UpsertItem(ctx context.Context, it shared.Item) (shared.Item, error) {
	nowMs := s.adjustedNowMs(ctx)
	if strings.TrimSpace(it.ID) == "" {
		it.ID = shared.NewULID(time.UnixMilli(nowMs))
	}
	norm, err := shared.ValidateAndNormalizeItem(it, s.Settings(ctx))
	if err != nil {
		return shared.Item{}, err
	}

	prev, exists := s.getItem(ctx, norm.ID)
	if !exists {
		if norm.TS == nil || norm.TS["_"] == 0 {
			norm.TS = map[string]int64{"_": nowMs}
		}
	} else {
		if prev.Deleted {
			return shared.Item{}, errors.New("deleted item cannot be revived")
		}
		ts := map[string]int64{}
		for k, v := range prev.TS {
			ts[k] = v
		}
		bump := func(field string, changed bool) {
			if changed {
				ts[field] = max(nowMs, ts[field]+1)
			}
		}
		bump("type", norm.Type != prev.Type)
		bump("title", norm.Title != prev.Title)
		bump("start", norm.Start != prev.Start)
		bump("end", norm.End != prev.End)
		bump("place", norm.Place != prev.Place)
		bump("placeKind", norm.PlaceKind != prev.PlaceKind)
		bump("placeCoord", norm.PlaceCoord != prev.PlaceCoord)
		bump("note", norm.Note != prev.Note)
		bump("skipDates", strings.Join(norm.SkipDates, ",") != strings.Join(prev.SkipDates, ","))
		metaNew, _ := json.Marshal(norm.Meta)
		metaOld, _ := json.Marshal(prev.Meta)
		bump("meta", !bytes.Equal(metaNew, metaOld))
		norm.TS = ts
		norm.ServerSeq = prev.ServerSeq
	}

	b, err := json.Marshal(norm)
	if err != nil {
		return shared.Item{}, err
	}
	if _, err := s.db.Execute(ctx, `INSERT OR REPLACE INTO items(id, json, dirty) VALUES (?, ?, 1)`, norm.ID, string(b)); err != nil {
		return shared.Item{}, err
	}
	return norm, nil
}

// DeleteItem writes a delete-wins tombstone locally and marks the item dirty.
func (s *LocalStore) DeleteItem(ctx context.Context, id string) error {
	it, ok := s.getItem(ctx, id)
	if !ok {
		return sql.ErrNoRows
	}
	if it.Deleted {
		return nil
	}
	nowMs := s.adjustedNowMs(ctx)
	if it.TS == nil {
		it.TS = map[string]int64{}
	}
	it.Deleted = true
	it.TS["_"] = max(nowMs, it.TS["_"]+1)
	b, err := json.Marshal(it)
	if err != nil {
		return err
	}
	_, err = s.db.Execute(ctx, `INSERT OR REPLACE INTO items(id, json, dirty) VALUES (?, ?, 1)`, it.ID, string(b))
	return err
}

// ToggleSkipDate adds or removes dateStr in a course's top-level skipDates field.
func (s *LocalStore) ToggleSkipDate(ctx context.Context, courseID, dateStr string, skip bool) error {
	it, ok := s.getItem(ctx, courseID)
	if !ok || it.Deleted || it.Type != shared.TypeCourse {
		return errors.New("course not found")
	}
	var next []string
	for _, d := range it.SkipDates {
		if d != dateStr {
			next = append(next, d)
		}
	}
	if skip {
		next = append(next, dateStr)
	}
	it.SkipDates = next
	_, err := s.UpsertItem(ctx, it)
	return err
}

// Reminders returns the cached server-computed reminder list.
func (s *LocalStore) Reminders(ctx context.Context) []shared.Reminder {
	raw, ok := s.getKV(ctx, kvRemindersJSON)
	if !ok || raw == "" {
		return nil
	}
	var out []shared.Reminder
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil
	}
	return out
}

// FiredIDs returns the set of already-fired or dismissed reminder IDs.
func (s *LocalStore) FiredIDs(ctx context.Context) map[string]bool {
	rows, err := s.db.Query(ctx, `SELECT id FROM fired_reminders`)
	if err != nil {
		return map[string]bool{}
	}
	out := make(map[string]bool, len(rows.Values))
	for _, r := range rows.Values {
		if id, ok := r[0].(string); ok && id != "" {
			out[id] = true
		}
	}
	return out
}

// MarkReminderFired records a reminder ID so it is never fired twice.
func (s *LocalStore) MarkReminderFired(ctx context.Context, id string, firedAtMs int64) error {
	_, err := s.db.Execute(ctx, `INSERT OR REPLACE INTO fired_reminders(id, fired_at) VALUES (?, ?)`, id, firedAtMs)
	return err
}

// Sync exchanges dirty local changes with POST /sync and reconciles local SQLite state.
func (s *LocalStore) Sync(ctx context.Context, client *http.Client) (SyncOutcome, error) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()

	prefs := s.Prefs(ctx)
	if prefs.ServerURL == "" {
		return SyncOutcome{}, errors.New("server URL is not configured")
	}
	tok := s.Token()
	if tok == "" {
		return SyncOutcome{}, errors.New("device token is not configured")
	}
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}

	var sinceSeq int64
	if raw, ok := s.getKV(ctx, kvSinceSeq); ok {
		sinceSeq, _ = strconv.ParseInt(raw, 10, 64)
	}

	dirtyRows, err := s.db.Query(ctx, `SELECT id, json FROM items WHERE dirty = 1`)
	if err != nil {
		return SyncOutcome{}, err
	}
	var dirtyItems []shared.Item
	pushedJSON := map[string]string{}
	for _, r := range dirtyRows.Values {
		id, _ := r[0].(string)
		raw, _ := r[1].(string)
		var it shared.Item
		if err := json.Unmarshal([]byte(raw), &it); err == nil {
			dirtyItems = append(dirtyItems, it)
			pushedJSON[id] = raw
		}
	}

	reqBody := shared.SyncRequest{
		SinceSeq: sinceSeq,
		Changes:  dirtyItems,
	}
	if flag, ok := s.getKV(ctx, kvSettingsDirty); ok && flag == "1" {
		reqBody.Settings = s.Settings(ctx)
	}

	payload, err := json.Marshal(reqBody)
	if err != nil {
		return SyncOutcome{}, err
	}
	endpoint := strings.TrimRight(prefs.ServerURL, "/") + "/sync"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return SyncOutcome{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+tok)

	resp, err := client.Do(req)
	if err != nil {
		return SyncOutcome{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusUnauthorized {
		return SyncOutcome{}, errors.New("设备令牌无效或已被废除（401）")
	}
	if resp.StatusCode != http.StatusOK {
		return SyncOutcome{}, fmt.Errorf("sync HTTP %d", resp.StatusCode)
	}

	var syncResp shared.SyncResponse
	if err := json.NewDecoder(resp.Body).Decode(&syncResp); err != nil {
		return SyncOutcome{}, err
	}

	offsetMs := shared.ClockOffsetMs(s.nowFn(), syncResp.ServerTime)
	settingsBytes, _ := json.Marshal(syncResp.Settings)
	remindersBytes, _ := json.Marshal(syncResp.Reminders)

	stmts := make([]sqlite.Statement, 0, len(syncResp.Changes)+len(syncResp.Routes)+8)
	if syncResp.ResetRequired {
		stmts = append(stmts, sqlite.Statement{SQL: `DELETE FROM items`})
	} else {
		for id, raw := range pushedJSON {
			stmts = append(stmts, sqlite.Statement{
				SQL:  `UPDATE items SET dirty = 0 WHERE id = ? AND json = ?`,
				Args: []any{id, raw},
			})
		}
	}

	for _, inc := range syncResp.Changes {
		var toSave shared.Item
		dirty := 0
		if !syncResp.ResetRequired {
			if local, ok := s.getItem(ctx, inc.ID); ok {
				// Keep newer offline edits made while sync HTTP was in flight.
				curDirtyRaw, hasPushed := pushedJSON[inc.ID]
				if curRows, err := s.db.Query(ctx, `SELECT json, dirty FROM items WHERE id = ?`, inc.ID); err == nil && len(curRows.Values) > 0 {
					curJSON, _ := curRows.Values[0][0].(string)
					curDirty, _ := curRows.Values[0][1].(int64)
					if curDirty == 1 && (!hasPushed || curJSON != curDirtyRaw) {
						dirty = 1
					}
				}
				if dirty == 1 {
					merged, _ := shared.MergeItem(local, inc)
					merged.ServerSeq = inc.ServerSeq
					toSave = merged
				} else {
					toSave = inc
				}
			} else {
				toSave = inc
			}
		} else {
			toSave = inc
		}
		b, err := json.Marshal(toSave)
		if err != nil {
			continue
		}
		stmts = append(stmts, sqlite.Statement{
			SQL:  `INSERT OR REPLACE INTO items(id, json, dirty) VALUES (?, ?, ?)`,
			Args: []any{toSave.ID, string(b), dirty},
		})
	}

	stmts = append(stmts, sqlite.Statement{SQL: `DELETE FROM routes`})
	newRoutes := make(map[string]int, len(syncResp.Routes))
	for _, r := range syncResp.Routes {
		k := routeKey(r.From, r.To)
		newRoutes[k] = r.Minutes
		stmts = append(stmts, sqlite.Statement{
			SQL:  `INSERT OR REPLACE INTO routes(key, minutes) VALUES (?, ?)`,
			Args: []any{k, r.Minutes},
		})
	}

	stmts = append(stmts,
		sqlite.Statement{SQL: `INSERT OR REPLACE INTO meta_kv(k, v) VALUES (?, ?)`, Args: []any{kvSinceSeq, strconv.FormatInt(syncResp.ServerSeq, 10)}},
		sqlite.Statement{SQL: `INSERT OR REPLACE INTO meta_kv(k, v) VALUES (?, ?)`, Args: []any{kvClockOffsetMs, strconv.FormatInt(offsetMs, 10)}},
		sqlite.Statement{SQL: `INSERT OR REPLACE INTO meta_kv(k, v) VALUES (?, ?)`, Args: []any{kvSettingsJSON, string(settingsBytes)}},
		sqlite.Statement{SQL: `INSERT OR REPLACE INTO meta_kv(k, v) VALUES (?, ?)`, Args: []any{kvSettingsDirty, "0"}},
		sqlite.Statement{SQL: `INSERT OR REPLACE INTO meta_kv(k, v) VALUES (?, ?)`, Args: []any{kvRemindersJSON, string(remindersBytes)}},
	)

	if _, err := s.db.Transaction(ctx, stmts); err != nil {
		return SyncOutcome{}, err
	}

	s.mu.Lock()
	s.routes = newRoutes
	s.mu.Unlock()

	return SyncOutcome{
		ServerSeq:     syncResp.ServerSeq,
		ResetRequired: syncResp.ResetRequired,
		Applied:       len(syncResp.Changes),
	}, nil
}

// SearchPlaces queries the server's Baidu Maps proxy for off-campus BD-09 coordinates.
func (s *LocalStore) SearchPlaces(ctx context.Context, client *http.Client, query, region string) ([]shared.PlaceCandidate, error) {
	prefs := s.Prefs(ctx)
	if prefs.ServerURL == "" {
		return nil, errors.New("server URL is not configured")
	}
	tok := s.Token()
	if tok == "" {
		return nil, errors.New("device token is not configured")
	}
	if client == nil {
		client = &http.Client{Timeout: 8 * time.Second}
	}
	q := url.Values{}
	q.Set("q", strings.TrimSpace(query))
	if strings.TrimSpace(region) != "" {
		q.Set("region", strings.TrimSpace(region))
	}
	endpoint := strings.TrimRight(prefs.ServerURL, "/") + "/map/place?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("place search HTTP %d", resp.StatusCode)
	}
	var out []shared.PlaceCandidate
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}
