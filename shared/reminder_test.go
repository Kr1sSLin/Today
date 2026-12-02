package shared

import (
	"testing"
	"time"
)

func TestBuildRemindersAndSameDayConflicts(t *testing.T) {
	loc := time.FixedZone("UTC+8", 8*3600)
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, loc)
	horizon := now.Add(7 * 24 * time.Hour)

	occs := []Occurrence{
		{
			OccurrenceKey: "cls1:2026-12-01",
			Type:          TypeCourse,
			Title:         "高数",
			Start:         time.Date(2026, 12, 1, 10, 0, 0, 0, loc),
			End:           time.Date(2026, 12, 1, 11, 40, 0, 0, loc),
			Place:         "一教 101",
		},
		{
			OccurrenceKey: "task1:2026-12-03T12:00",
			Type:          TypeTask,
			Title:         "实验报告",
			Start:         time.Date(2026, 12, 3, 12, 0, 0, 0, loc),
		},
	}

	conflicts := []Conflict{
		{
			A:            Occurrence{OccurrenceKey: "a1", Title: "今天早会", Start: time.Date(2026, 12, 1, 13, 0, 0, 0, loc), End: time.Date(2026, 12, 1, 14, 0, 0, 0, loc)},
			B:            Occurrence{OccurrenceKey: "b1", Title: "今天大课", Start: time.Date(2026, 12, 1, 13, 50, 0, 0, loc), End: time.Date(2026, 12, 1, 15, 30, 0, 0, loc)},
			Kind:         ConflictOverlap,
			ShortfallMin: 10,
		},
		{
			A:            Occurrence{OccurrenceKey: "a2", Title: "明天早课", Start: time.Date(2026, 12, 2, 8, 0, 0, 0, loc), End: time.Date(2026, 12, 2, 9, 55, 0, 0, loc)},
			B:            Occurrence{OccurrenceKey: "b2", Title: "明天二节", Start: time.Date(2026, 12, 2, 10, 0, 0, 0, loc), End: time.Date(2026, 12, 2, 11, 40, 0, 0, loc)},
			Kind:         ConflictTight,
			ShortfallMin: 5,
			LeadMin:      10,
		},
	}

	rems := BuildReminders(occs, conflicts, now, horizon)
	// Expect: cls 30m (09:30), cls 10m (09:50), tomorrow conflict prev20:00 (12-01 20:00), task D-1 (12-02 12:00)
	if len(rems) != 4 {
		t.Fatalf("got %d reminders, want 4: %+v", len(rems), rems)
	}
	if rems[0].Kind != ReminderCourse30m || rems[1].Kind != ReminderCourse10m {
		t.Fatalf("unexpected first two kinds: %+v", rems[:2])
	}
	if rems[2].Kind != ReminderConflict || rems[2].ID != conflicts[1].ID() || rems[2].TriggerAt != time.Date(2026, 12, 1, 20, 0, 0, 0, loc).UnixMilli() {
		t.Fatalf("unexpected conflict reminder: %+v", rems[2])
	}
	if rems[3].Kind != ReminderTaskD1 || rems[3].TriggerAt != time.Date(2026, 12, 2, 12, 0, 0, 0, loc).UnixMilli() {
		t.Fatalf("unexpected task reminder: %+v", rems[3])
	}

	alerts := BuildSameDayConflictAlerts(conflicts, now, map[string]bool{})
	if len(alerts) != 1 || alerts[0].ID != conflicts[0].ID() {
		t.Fatalf("got same-day alerts = %+v, want [conflicts[0]]", alerts)
	}
	if got := BuildSameDayConflictAlerts(conflicts, now, map[string]bool{conflicts[0].ID(): true}); len(got) != 0 {
		t.Fatalf("expected deduplicated alerts, got %+v", got)
	}
}

func TestShouldFireDesktopReminder(t *testing.T) {
	trigger := int64(1_000_000_000)
	r := Reminder{ID: "r1", TriggerAt: trigger}
	cases := []struct {
		name  string
		nowMs int64
		want  bool
	}{
		{name: "before trigger", nowMs: trigger - 1, want: false},
		{name: "exact trigger", nowMs: trigger, want: true},
		{name: "within 30m", nowMs: trigger + DesktopReminderMaxLateMs, want: true},
		{name: "stale over 30m", nowMs: trigger + DesktopReminderMaxLateMs + 1, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ShouldFireDesktopReminder(r, tc.nowMs); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}
