package shared

import (
	"slices"
	"testing"
	"time"
)

func TestMergeItem(t *testing.T) {
	t.Run("field-level LWW across devices", func(t *testing.T) {
		base := Item{
			ID:        "01J1",
			Type:      TypeCourse,
			Title:     "编译原理",
			Start:     "10:00",
			End:       "11:40",
			Place:     "一教 101",
			Note:      "旧备注",
			SkipDates: []string{"2026-10-01"},
			Meta:      ItemMeta{DayOfWeek: 1, Teacher: "王老师", Weeks: WeekRule{Type: WeekRange, From: 1, To: 16}},
			TS:        map[string]int64{"_": 100, "place": 200, "note": 150, "skipDates": 100, "meta": 120},
		}
		incoming := Item{
			ID:        "01J1",
			Type:      TypeCourse,
			Title:     "编译原理",
			Start:     "10:00",
			End:       "11:40",
			Place:     "旧教室",
			Note:      "带电脑",
			SkipDates: []string{"2026-10-01", "2026-10-08"},
			Meta:      ItemMeta{DayOfWeek: 1, Teacher: "李老师", Weeks: WeekRule{Type: WeekRange, From: 1, To: 16}},
			TS:        map[string]int64{"_": 100, "place": 180, "note": 300, "skipDates": 250, "meta": 110},
		}

		merged, changed := MergeItem(base, incoming)
		if !changed {
			t.Fatal("expected merge change")
		}
		if merged.Place != "一教 101" {
			t.Fatalf("place = %q, expected base newer value", merged.Place)
		}
		if merged.Note != "带电脑" {
			t.Fatalf("note = %q, expected incoming newer value", merged.Note)
		}
		if !slices.Equal(merged.SkipDates, []string{"2026-10-01", "2026-10-08"}) {
			t.Fatalf("skipDates = %v", merged.SkipDates)
		}
		if merged.Meta.Teacher != "王老师" {
			t.Fatalf("meta.Teacher = %q, expected base newer meta preserved", merged.Meta.Teacher)
		}
	})

	t.Run("fallback root underscore timestamp updates fields cleanly", func(t *testing.T) {
		base := Item{
			ID:    "01JROOT",
			Type:  TypeOther,
			Title: "旧标题",
			Place: "旧地点",
			TS:    map[string]int64{"_": 100},
		}
		incoming := Item{
			ID:    "01JROOT",
			Type:  TypeOther,
			Title: "新标题",
			Place: "新地点",
			TS:    map[string]int64{"_": 200},
		}
		merged, changed := MergeItem(base, incoming)
		if !changed || merged.Title != "新标题" || merged.Place != "新地点" || merged.TS["_"] != 200 {
			t.Fatalf("expected fallback timestamp merge, got changed=%v merged=%+v", changed, merged)
		}
	})

	t.Run("delete wins and never resurrects", func(t *testing.T) {
		deletedBase := Item{
			ID:      "01J2",
			Type:    TypeOther,
			Title:   "已删",
			Deleted: true,
			TS:      map[string]int64{"_": 100},
		}
		lateEdit := Item{
			ID:    "01J2",
			Type:  TypeOther,
			Title: "离线复活尝试",
			TS:    map[string]int64{"_": 9999, "title": 9999},
		}

		merged, changed := MergeItem(deletedBase, lateEdit)
		if changed || !merged.Deleted {
			t.Fatalf("deleted item resurrected or marked changed: changed=%v merged=%+v", changed, merged)
		}

		liveBase := Item{
			ID:    "01J3",
			Type:  TypeOther,
			Title: "活记录",
			TS:    map[string]int64{"_": 500},
		}
		tombstone := Item{
			ID:      "01J3",
			Deleted: true,
			TS:      map[string]int64{"_": 200},
		}
		merged2, changed2 := MergeItem(liveBase, tombstone)
		if !changed2 || !merged2.Deleted || merged2.TS["_"] != 500 {
			t.Fatalf("expected delete-wins tombstone, got changed=%v %+v", changed2, merged2)
		}
	})
}

func TestMergeSettingsAndClock(t *testing.T) {
	base := Settings{
		TermStart: "2026-09-07",
		TermName:  "2026 秋",
		TS:        map[string]int64{"termStart": 100, "termName": 200},
	}
	inc := Settings{
		TermStart:       "2026-09-14",
		TermName:        "旧学期",
		CampusBuildings: []string{"图书馆"},
		TS:              map[string]int64{"termStart": 300, "termName": 150, "campusBuildings": 250},
	}
	merged, changed := MergeSettings(base, inc)
	if !changed {
		t.Fatal("expected settings change")
	}
	if merged.TermStart != "2026-09-14" || merged.TermName != "2026 秋" || !slices.Equal(merged.CampusBuildings, []string{"图书馆"}) {
		t.Fatalf("unexpected merged settings: %+v", merged)
	}

	localNow := time.UnixMilli(1733000010000)
	offset := ClockOffsetMs(localNow, 1733000000000)
	if offset != 10000 {
		t.Fatalf("offset = %d, want 10000", offset)
	}
	if got := AdjustedNowMilli(localNow, offset); got != 1733000000000 {
		t.Fatalf("adjusted = %d, want 1733000000000", got)
	}
}
