package main

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"today/shared"
)

type mockNotifyBackend struct {
	scheduledEnabled bool
	scheduled        []shared.Reminder
	shown            []shared.Reminder
}

func (m *mockNotifyBackend) ScheduleAll(_ context.Context, enabled bool, reminders []shared.Reminder) error {
	m.scheduledEnabled = enabled
	m.scheduled = append([]shared.Reminder(nil), reminders...)
	return nil
}

func (m *mockNotifyBackend) ShowNow(_ context.Context, r shared.Reminder) error {
	m.shown = append(m.shown, r)
	return nil
}

func TestNotifierBehavior(t *testing.T) {
	ctx := context.Background()
	loc := time.FixedZone("UTC+8", 8*3600)
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, loc)

	store, err := OpenLocalStore(ctx, ":memory:", &memSecretStore{})
	if err != nil {
		t.Fatalf("OpenLocalStore: %v", err)
	}
	defer func() { _ = store.Close() }()
	store.nowFn = func() time.Time { return now }

	if err := store.SaveSettings(ctx, shared.Settings{
		TermStart:       "2026-09-07",
		CampusBuildings: []string{"一教"},
		CampusCoord:     shared.Coord{Lng: 116.31, Lat: 39.99},
	}); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}

	// Same-day overlap between other (09:30-10:15) and course (10:00-11:40)
	if _, err := store.UpsertItem(ctx, shared.Item{
		Type:      shared.TypeOther,
		Title:     "临时会议",
		Start:     "2026-12-01T09:30",
		End:       "2026-12-01T10:15",
		Place:     "一教 101",
		PlaceKind: shared.PlaceCampus,
	}); err != nil {
		t.Fatalf("UpsertItem other: %v", err)
	}
	if _, err := store.UpsertItem(ctx, shared.Item{
		Type:  shared.TypeCourse,
		Title: "数据结构",
		Start: "10:00",
		End:   "11:40",
		Place: "一教 201",
		Meta: shared.ItemMeta{
			DayOfWeek: 2, // 2026-12-01
			Weeks:     shared.WeekRule{Type: shared.WeekRange, From: 1, To: 16},
		},
	}); err != nil {
		t.Fatalf("UpsertItem cls: %v", err)
	}

	// Inject two cached server reminders: one stale >30m (must be discarded), one due within 10m (must fire).
	staleRem := shared.Reminder{
		ID:        "stale-35m",
		Kind:      shared.ReminderCourse30m,
		TriggerAt: now.Add(-35 * time.Minute).UnixMilli(),
		Title:     "已过期超过30分",
	}
	freshRem := shared.Reminder{
		ID:        "fresh-10m",
		Kind:      shared.ReminderCourse10m,
		TriggerAt: now.Add(-10 * time.Minute).UnixMilli(),
		Title:     "10分钟内补弹",
	}
	remJSON, _ := json.Marshal([]shared.Reminder{staleRem, freshRem})
	if err := store.setKV(ctx, kvRemindersJSON, string(remJSON)); err != nil {
		t.Fatalf("setKV reminders: %v", err)
	}

	backend := &mockNotifyBackend{}
	notifier := NewNotifier(store, backend, true)
	defer notifier.Stop()

	// 1. NotifyEnabled=false suppresses all notifications and schedules empty alarms.
	if err := store.SavePrefs(ctx, AppPrefs{NotifyEnabled: false}); err != nil {
		t.Fatalf("SavePrefs off: %v", err)
	}
	if err := notifier.Refresh(ctx); err != nil {
		t.Fatalf("Refresh off: %v", err)
	}
	if backend.scheduledEnabled || len(backend.shown) != 0 {
		t.Fatalf("expected suppressed notifications when disabled, got enabled=%v shown=%+v", backend.scheduledEnabled, backend.shown)
	}

	// 2. Re-enable: fires same-day conflict alert + fresh-10m, discards stale-35m, schedules future 30m/10m course reminders.
	if err := store.SavePrefs(ctx, AppPrefs{NotifyEnabled: true}); err != nil {
		t.Fatalf("SavePrefs on: %v", err)
	}
	if err := notifier.Refresh(ctx); err != nil {
		t.Fatalf("Refresh on: %v", err)
	}
	if !backend.scheduledEnabled {
		t.Fatal("expected scheduledEnabled=true")
	}
	if len(backend.shown) != 2 {
		t.Fatalf("expected 2 immediate notifications (same-day conflict + fresh <=30m), got %+v", backend.shown)
	}
	for _, s := range backend.shown {
		if s.ID == "stale-35m" {
			t.Fatalf("stale reminder >30m should be discarded, got %+v", s)
		}
	}

	// 3. Second Refresh must not re-fire already fired alerts.
	backend.shown = nil
	if err := notifier.Refresh(ctx); err != nil {
		t.Fatalf("Refresh second: %v", err)
	}
	if len(backend.shown) != 0 {
		t.Fatalf("expected 0 duplicate notifications on second refresh, got %+v", backend.shown)
	}
}
