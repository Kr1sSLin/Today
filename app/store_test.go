package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"today/shared"
)

type memSecretStore struct {
	token string
}

func (m *memSecretStore) GetToken() (string, error) { return m.token, nil }
func (m *memSecretStore) SetToken(t string) error   { m.token = t; return nil }

func TestLocalStoreCRUDAndSync(t *testing.T) {
	ctx := context.Background()
	loc := time.FixedZone("UTC+8", 8*3600)
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, loc)

	secrets := &memSecretStore{token: "dev-token-123"}
	store, err := OpenLocalStore(ctx, ":memory:", secrets)
	if err != nil {
		t.Fatalf("OpenLocalStore: %v", err)
	}
	defer func() { _ = store.Close() }()
	store.nowFn = func() time.Time { return now }

	if err := store.SaveSettings(ctx, shared.Settings{
		TermStart:       "2026-09-07",
		TermName:        "2026 秋",
		CampusBuildings: []string{"图书馆"},
		CampusCoord:     shared.Coord{Lng: 116.310000, Lat: 39.990000},
	}); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}

	cls, err := store.UpsertItem(ctx, shared.Item{
		Type:  shared.TypeCourse,
		Title: "计算机网络",
		Start: "10:00",
		End:   "11:40",
		Place: "图书馆 401",
		Meta: shared.ItemMeta{
			DayOfWeek: 2,
			Weeks:     shared.WeekRule{Type: shared.WeekRange, From: 1, To: 16},
		},
	})
	if err != nil {
		t.Fatalf("UpsertItem cls: %v", err)
	}
	if cls.PlaceKind != shared.PlaceCampus || cls.ID == "" {
		t.Fatalf("unexpected normalized course: %+v", cls)
	}

	if err := store.ToggleSkipDate(ctx, cls.ID, "2026-12-01", true); err != nil {
		t.Fatalf("ToggleSkipDate: %v", err)
	}
	items := store.Items(ctx)
	if len(items) != 1 || !slices.Equal(items[0].SkipDates, []string{"2026-12-01"}) {
		t.Fatalf("items after skipDate = %+v", items)
	}

	// Mock server handles normal sync + resetRequired sync.
	resetMode := false
	serverNow := now.Add(-5 * time.Second) // test clock offset estimation
	hospital := shared.Coord{Lng: 116.417000, Lat: 39.908000}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer dev-token-123" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/map/place" {
			_ = json.NewEncoder(w).Encode([]shared.PlaceCandidate{
				{Name: "北京医院", Address: "东单", Coord: hospital},
			})
			return
		}
		var req shared.SyncRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		resp := shared.SyncResponse{
			ServerSeq:     10,
			MinValidSeq:   5,
			ServerTime:    serverNow.UnixMilli(),
			ResetRequired: resetMode,
			Settings:      req.Settings,
			Routes: []shared.RouteEntry{
				{From: shared.Coord{Lng: 116.310000, Lat: 39.990000}, To: hospital, Minutes: 35},
			},
			Reminders: []shared.Reminder{
				{ID: "r-srv", Kind: shared.ReminderTaskD1, TriggerAt: now.Add(time.Hour).UnixMilli(), Title: "作业提醒"},
			},
		}
		if resetMode {
			resp.Changes = []shared.Item{
				{
					ID:    "01JSERVERONLY",
					Type:  shared.TypeOther,
					Title: "重置后仅保留服务端条目",
					Start: "2026-12-02T14:00",
					TS:    map[string]int64{"_": now.UnixMilli()},
				},
			}
		} else {
			resp.Changes = req.Changes
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	if err := store.SavePrefs(ctx, AppPrefs{ServerURL: srv.URL, NotifyEnabled: true, ShowTeacher: false}); err != nil {
		t.Fatalf("SavePrefs: %v", err)
	}

	outcome, err := store.Sync(ctx, srv.Client())
	if err != nil {
		t.Fatalf("Sync 1: %v", err)
	}
	if outcome.ServerSeq != 10 || outcome.ResetRequired {
		t.Fatalf("unexpected outcome: %+v", outcome)
	}
	if mins, ok := store.TravelMinutes(shared.Coord{Lng: 116.310000, Lat: 39.990000}, hospital); !ok || mins != 35 {
		t.Fatalf("TravelMinutes = (%d, %v), want (35, true)", mins, ok)
	}
	if len(store.Reminders(ctx)) != 1 {
		t.Fatalf("expected 1 cached server reminder, got %+v", store.Reminders(ctx))
	}

	// Verify SearchPlaces client proxy
	places, err := store.SearchPlaces(ctx, srv.Client(), "北京医院", "北京")
	if err != nil || len(places) != 1 || places[0].Coord != hospital {
		t.Fatalf("SearchPlaces = (%+v, %v)", places, err)
	}

	// Trigger ResetRequired: local stale item must be wiped and replaced by server snapshot.
	resetMode = true
	outcome2, err := store.Sync(ctx, srv.Client())
	if err != nil {
		t.Fatalf("Sync reset: %v", err)
	}
	if !outcome2.ResetRequired {
		t.Fatal("expected ResetRequired=true")
	}
	afterReset := store.Items(ctx)
	if len(afterReset) != 1 || afterReset[0].ID != "01JSERVERONLY" {
		t.Fatalf("after reset items = %+v, want only 01JSERVERONLY", afterReset)
	}
}
