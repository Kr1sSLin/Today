package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"today/shared"
)

func TestTokenAuthAndRevocation(t *testing.T) {
	dir := t.TempDir()
	tokA, err := AddToken(dir, "phone")
	if err != nil {
		t.Fatalf("AddToken A: %v", err)
	}
	tokB, err := AddToken(dir, "laptop")
	if err != nil {
		t.Fatalf("AddToken B: %v", err)
	}

	store, err := OpenStore(dir)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	h := newHandler(serverDeps{
		store: store,
		auth:  NewTokenAuth(dir),
		baidu: NewBaiduClient("", "", store),
	})

	doSync := func(tok string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/sync", strings.NewReader(`{"sinceSeq":0}`))
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	if rec := doSync(""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing token status = %d, want 401", rec.Code)
	}
	if rec := doSync("invalid"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("invalid token status = %d, want 401", rec.Code)
	}
	if rec := doSync(tokA); rec.Code != http.StatusOK {
		t.Fatalf("valid token A status = %d, want 200", rec.Code)
	}
	if rec := doSync(tokB); rec.Code != http.StatusOK {
		t.Fatalf("valid token B status = %d, want 200", rec.Code)
	}

	// Revoke token A by deleting its line from tokens.txt (PRD §5.4).
	tokFile := filepath.Join(dir, "tokens.txt")
	raw, err := os.ReadFile(tokFile)
	if err != nil {
		t.Fatalf("read tokens.txt: %v", err)
	}
	var kept []string
	for _, line := range strings.Split(string(raw), "\n") {
		if !strings.Contains(line, tokA) {
			kept = append(kept, line)
		}
	}
	if err := os.WriteFile(tokFile, []byte(strings.Join(kept, "\n")), 0o600); err != nil {
		t.Fatalf("rewrite tokens.txt: %v", err)
	}

	if rec := doSync(tokA); rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked token A status = %d, want 401", rec.Code)
	}
	if rec := doSync(tokB); rec.Code != http.StatusOK {
		t.Fatalf("remaining token B status = %d, want 200", rec.Code)
	}
}

func TestSyncLifecycleAndTombstoneReset(t *testing.T) {
	dir := t.TempDir()
	tok, err := AddToken(dir, "main")
	if err != nil {
		t.Fatalf("AddToken: %v", err)
	}
	store, err := OpenStore(dir)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}

	loc := time.FixedZone("UTC+8", 8*3600)
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, loc)
	baseTS := now.UnixMilli()
	h := newHandler(serverDeps{
		store: store,
		auth:  NewTokenAuth(dir),
		baidu: NewBaiduClient("", "", store),
		loc:   loc,
		nowFn: func() time.Time { return now },
	})

	callSync := func(reqBody shared.SyncRequest) shared.SyncResponse {
		b, err := json.Marshal(reqBody)
		if err != nil {
			t.Fatalf("marshal req: %v", err)
		}
		req := httptest.NewRequest(http.MethodPost, "/sync", bytes.NewReader(b))
		req.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("sync HTTP %d: %s", rec.Code, rec.Body.String())
		}
		var resp shared.SyncResponse
		if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
			t.Fatalf("decode resp: %v", err)
		}
		return resp
	}

	// Device 1 pushes settings + course + task.
	resp1 := callSync(shared.SyncRequest{
		SinceSeq: 0,
		Settings: shared.Settings{
			TermStart:       "2026-09-07",
			CampusBuildings: []string{"一教"},
			CampusCoord:     shared.Coord{Lng: 116.31, Lat: 39.99},
			TS:              map[string]int64{"termStart": baseTS, "campusBuildings": baseTS, "campusCoord": baseTS},
		},
		Changes: []shared.Item{
			{
				ID:    "01JCLS1",
				Type:  shared.TypeCourse,
				Title: "编译原理",
				Start: "10:00",
				End:   "11:40",
				Place: "一教 201",
				Meta: shared.ItemMeta{
					DayOfWeek: 2, // 2026-12-01 is Tuesday
					Weeks:     shared.WeekRule{Type: shared.WeekRange, From: 1, To: 16},
				},
				TS: map[string]int64{"_": baseTS},
			},
			{
				ID:    "01JOTHER_OLD",
				Type:  shared.TypeOther,
				Title: "临时讨论",
				Start: "2026-12-02T14:00",
				TS:    map[string]int64{"_": baseTS},
			},
		},
	})
	if resp1.ServerSeq != 3 || len(resp1.Reminders) != 4 {
		t.Fatalf("resp1 = %+v, want seq=3 and 4 course reminders across 14d horizon", resp1)
	}

	// Device 2 deletes 01JOTHER_OLD, and Device 1 tries to revive it with a later edit -> delete wins.
	respDel := callSync(shared.SyncRequest{
		SinceSeq: 0,
		Changes: []shared.Item{
			{ID: "01JOTHER_OLD", Deleted: true, TS: map[string]int64{"_": baseTS + 1000}},
		},
	})
	if respDel.ServerSeq != 4 {
		t.Fatalf("after delete seq = %d, want 4", respDel.ServerSeq)
	}

	respRevive := callSync(shared.SyncRequest{
		SinceSeq: 3,
		Changes: []shared.Item{
			{ID: "01JOTHER_OLD", Type: shared.TypeOther, Title: "复活尝试", Start: "2026-12-02T14:00", TS: map[string]int64{"_": baseTS + 9999}},
		},
	})
	if len(respRevive.Changes) != 1 || !respRevive.Changes[0].Deleted {
		t.Fatalf("expected tombstone returned to sinceSeq=3 client, got %+v", respRevive.Changes)
	}

	// Advance clock > 90 days so tombstone purges and MinValidSeq advances to 4.
	// Even if a stale offline client (0 < sinceSeq < minValidSeq) brings back 01JOTHER_OLD, it must not resurrect.
	now = now.Add(91 * 24 * time.Hour)
	respReset := callSync(shared.SyncRequest{
		SinceSeq: 2,
		Changes: []shared.Item{
			{ID: "01JOTHER_OLD", Type: shared.TypeOther, Title: "九十天后复活尝试", Start: "2026-12-02T14:00", TS: map[string]int64{"_": baseTS + 99999}},
		},
	})
	if !respReset.ResetRequired || respReset.MinValidSeq != 4 || respReset.ServerSeq != 4 {
		t.Fatalf("expected resetRequired=true, minValidSeq=4, serverSeq=4, got %+v", respReset)
	}
	if len(respReset.Changes) != 1 || respReset.Changes[0].ID != "01JCLS1" {
		t.Fatalf("expected only active 01JCLS1 after reset (no resurrection), got %+v", respReset.Changes)
	}
}

func TestBaiduProxyAndRouteCache(t *testing.T) {
	var routeHits atomic.Int32
	var placeHits atomic.Int32

	mockBaidu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/directionlite/v1/transit":
			routeHits.Add(1)
			_, _ = w.Write([]byte(`{"status":0,"result":{"routes":[{"duration":2100}]}}`)) // 35 min
		case "/place/v2/search":
			placeHits.Add(1)
			_, _ = w.Write([]byte(`{"status":0,"results":[{"name":"北京医院","address":"东单大华路1号","location":{"lng":116.417,"lat":39.908}}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockBaidu.Close()

	dir := t.TempDir()
	tok, err := AddToken(dir, "dev")
	if err != nil {
		t.Fatalf("AddToken: %v", err)
	}
	store, err := OpenStore(dir)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}

	loc := time.FixedZone("UTC+8", 8*3600)
	now := time.Date(2026, 12, 1, 8, 0, 0, 0, loc)
	baidu := NewBaiduClient("secret-ak", mockBaidu.URL, store)
	h := newHandler(serverDeps{
		store: store,
		auth:  NewTokenAuth(dir),
		baidu: baidu,
		loc:   loc,
		nowFn: func() time.Time { return now },
	})

	// Place search
	reqPlace := httptest.NewRequest(http.MethodGet, "/map/place?q=北京医院&region=北京", nil)
	reqPlace.Header.Set("Authorization", "Bearer "+tok)
	recPlace := httptest.NewRecorder()
	h.ServeHTTP(recPlace, reqPlace)
	if recPlace.Code != http.StatusOK || placeHits.Load() != 1 {
		t.Fatalf("place search failed: code=%d hits=%d body=%s", recPlace.Code, placeHits.Load(), recPlace.Body.String())
	}
	var places []shared.PlaceCandidate
	if err := json.NewDecoder(recPlace.Body).Decode(&places); err != nil || len(places) != 1 || places[0].Name != "北京医院" {
		t.Fatalf("unexpected places: %+v err=%v", places, err)
	}

	// Route query twice -> second call served from persistent cache (routeHits stays 1)
	for range 2 {
		reqRoute := httptest.NewRequest(http.MethodGet, "/map/route?fromLng=116.3100&fromLat=39.9900&toLng=116.4170&toLat=39.9080", nil)
		reqRoute.Header.Set("Authorization", "Bearer "+tok)
		recRoute := httptest.NewRecorder()
		h.ServeHTTP(recRoute, reqRoute)
		if recRoute.Code != http.StatusOK {
			t.Fatalf("route HTTP %d: %s", recRoute.Code, recRoute.Body.String())
		}
		var rr struct {
			Minutes int  `json:"minutes"`
			Known   bool `json:"known"`
		}
		if err := json.NewDecoder(recRoute.Body).Decode(&rr); err != nil || !rr.Known || rr.Minutes != 35 {
			t.Fatalf("unexpected route response: %+v err=%v", rr, err)
		}
	}
	if routeHits.Load() != 1 {
		t.Fatalf("expected 1 baidu route hit due to cache, got %d", routeHits.Load())
	}

	// Sync returns conflict reminder + cached route entry
	syncReq := shared.SyncRequest{
		SinceSeq: 0,
		Settings: shared.Settings{
			TermStart:       "2026-09-07",
			CampusBuildings: []string{"一教"},
			CampusCoord:     shared.Coord{Lng: 116.3100, Lat: 39.9900},
			TS:              map[string]int64{"termStart": 1000, "campusBuildings": 1000, "campusCoord": 1000},
		},
		Changes: []shared.Item{
			{
				ID:         "01JHOSP",
				Type:       shared.TypeOther,
				Title:      "复诊",
				Start:      "2026-12-02T09:00",
				End:        "2026-12-02T09:40",
				Place:      "北京医院",
				PlaceKind:  shared.PlaceOff,
				PlaceCoord: shared.Coord{Lng: 116.4170, Lat: 39.9080},
				TS:         map[string]int64{"_": 1000},
			},
			{
				ID:    "01JCLS2",
				Type:  shared.TypeCourse,
				Title: "数据库",
				Start: "10:00",
				End:   "11:40",
				Place: "一教 102",
				Meta: shared.ItemMeta{
					DayOfWeek: 3, // 2026-12-02 is Wednesday
					Weeks:     shared.WeekRule{Type: shared.WeekRange, From: 1, To: 16},
				},
				TS: map[string]int64{"_": 1000},
			},
		},
	}
	b, _ := json.Marshal(syncReq)
	reqSync := httptest.NewRequest(http.MethodPost, "/sync", bytes.NewReader(b))
	reqSync.Header.Set("Authorization", "Bearer "+tok)
	recSync := httptest.NewRecorder()
	h.ServeHTTP(recSync, reqSync)
	if recSync.Code != http.StatusOK {
		t.Fatalf("sync HTTP %d: %s", recSync.Code, recSync.Body.String())
	}
	var syncResp shared.SyncResponse
	if err := json.NewDecoder(recSync.Body).Decode(&syncResp); err != nil {
		t.Fatalf("decode sync: %v", err)
	}
	if len(syncResp.Routes) != 2 || syncResp.Routes[0].Minutes != 35 || syncResp.Routes[1].Minutes != 35 {
		t.Fatalf("expected 2 directional cached routes in sync response, got %+v", syncResp.Routes)
	}
	hasConflictReminder := false
	for _, r := range syncResp.Reminders {
		if r.Kind == shared.ReminderConflict {
			hasConflictReminder = true
		}
	}
	if !hasConflictReminder {
		t.Fatalf("expected conflict reminder in %+v", syncResp.Reminders)
	}

	// Upstream failure must never leak BAIDU_MAP_AK in SearchPlaces error or HTTP 502 response.
	mockBaidu.Close()
	if _, err := baidu.SearchPlaces(t.Context(), "协和医院", "北京"); err == nil || strings.Contains(err.Error(), "secret-ak") {
		t.Fatalf("expected sanitized error without AK, got %v", err)
	}
	reqFail := httptest.NewRequest(http.MethodGet, "/map/place?q=协和医院&region=北京", nil)
	reqFail.Header.Set("Authorization", "Bearer "+tok)
	recFail := httptest.NewRecorder()
	h.ServeHTTP(recFail, reqFail)
	if recFail.Code != http.StatusBadGateway || strings.Contains(recFail.Body.String(), "secret-ak") {
		t.Fatalf("expected HTTP 502 without AK leak, got code=%d body=%q", recFail.Code, recFail.Body.String())
	}
}
