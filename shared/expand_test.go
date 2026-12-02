package shared

import (
	"testing"
	"time"
)

func TestExpandOccurrences(t *testing.T) {
	loc := time.FixedZone("UTC+8", 8*3600)
	settings := Settings{
		TermStart:       "2026-09-07", // Monday week 1
		CampusBuildings: []string{"一教"},
		CampusCoord:     Coord{Lng: 116.3, Lat: 40.0},
	}

	items := []Item{
		{
			ID:        "cls-odd",
			Type:      TypeCourse,
			Title:     "单周实验",
			Start:     "10:00",
			End:       "11:40",
			Place:     "一教 201",
			PlaceKind: PlaceCampus,
			SkipDates: []string{"2026-09-21"}, // week 3 Monday skipped
			Meta: ItemMeta{
				DayOfWeek: 1,
				Weeks:     WeekRule{Type: WeekOdd, From: 1, To: 4},
			},
		},
		{
			ID:        "cls-even",
			Type:      TypeCourse,
			Title:     "双周讨论",
			Start:     "14:00",
			End:       "15:40",
			Place:     "一教 202",
			PlaceKind: PlaceCampus,
			Meta: ItemMeta{
				DayOfWeek: 1,
				Weeks:     WeekRule{Type: WeekEven, From: 1, To: 4},
			},
		},
		{
			ID:    "cross",
			Type:  TypeOther,
			Title: "通宵值班",
			Start: "2026-09-07T22:00",
			End:   "2026-09-08T08:00",
		},
		{
			ID:      "del",
			Type:    TypeOther,
			Title:   "已删",
			Start:   "2026-09-07T12:00",
			Deleted: true,
		},
	}

	// Week 1..3 Monday windows
	winStart := time.Date(2026, 9, 7, 0, 0, 0, 0, loc)
	winEnd := time.Date(2026, 9, 22, 0, 0, 0, 0, loc)
	occs := ExpandOccurrences(items, settings, winStart, winEnd)

	// Expect:
	// 2026-09-07: cls-odd 10:00, cross 22:00
	// 2026-09-14 (week 2): cls-even 14:00
	// 2026-09-21 (week 3): cls-odd skipped!
	if len(occs) != 3 {
		t.Fatalf("got %d occs, want 3: %+v", len(occs), occs)
	}
	if occs[0].OccurrenceKey != "cls-odd:2026-09-07" || occs[0].PlaceCoord != settings.CampusCoord {
		t.Fatalf("occ[0] = %+v", occs[0])
	}
	if occs[1].OccurrenceKey != "cross:2026-09-07T22:00" {
		t.Fatalf("occ[1] = %+v", occs[1])
	}
	if occs[2].OccurrenceKey != "cls-even:2026-09-14" {
		t.Fatalf("occ[2] = %+v", occs[2])
	}

	// Query only 2026-09-08 should still include cross-day continuation
	day2Start := time.Date(2026, 9, 8, 0, 0, 0, 0, loc)
	day2End := time.Date(2026, 9, 9, 0, 0, 0, 0, loc)
	day2 := ExpandOccurrences(items, settings, day2Start, day2End)
	if len(day2) != 1 || !IsCrossDayContinuation(day2[0], day2Start) {
		t.Fatalf("expected cross-day continuation on 09-08, got %+v", day2)
	}
	if IsCrossDayContinuation(day2[0], winStart) {
		t.Fatalf("start day should not be continuation")
	}
}

func TestFilterHistoryItems(t *testing.T) {
	loc := time.FixedZone("UTC+8", 8*3600)
	cutoff := time.Date(2026, 12, 1, 0, 0, 0, 0, loc)
	items := []Item{
		{ID: "c1", Type: TypeCourse, Title: "高数", Start: "08:00", End: "09:40"},
		{ID: "o1", Type: TypeOther, Title: "旧聚会", Start: "2026-11-20T18:00"},
		{ID: "o2", Type: TypeOther, Title: "跨窗活动", Start: "2026-11-30T23:00", End: "2026-12-01T01:00"},
		{ID: "t1", Type: TypeTask, Title: "旧作业", Start: "2026-11-29T23:59"},
		{ID: "d1", Type: TypeTask, Title: "已删旧作业", Start: "2026-11-10T23:59", Deleted: true},
	}

	got := FilterHistoryItems(items, cutoff)
	if len(got) != 2 || got[0].ID != "t1" || got[1].ID != "o1" {
		t.Fatalf("got history = %+v, want [t1, o1]", got)
	}
}
