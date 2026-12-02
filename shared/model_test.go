package shared

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestNewULID(t *testing.T) {
	now := time.UnixMilli(1733000000123)
	a := NewULID(now)
	b := NewULID(now)
	if len(a) != 26 || len(b) != 26 {
		t.Fatalf("unexpected ULID lengths: %d, %d", len(a), len(b))
	}
	if a == b {
		t.Fatalf("expected distinct ULIDs, got %q twice", a)
	}
	for _, ch := range a {
		if !strings.ContainsRune(crockfordBase32, ch) {
			t.Fatalf("invalid ULID char %q in %q", ch, a)
		}
	}
}

func TestNormalizeCrossDayEnd(t *testing.T) {
	cases := []struct {
		name      string
		start     string
		end       string
		wantEnd   string
		wantCross bool
		wantErr   bool
	}{
		{name: "point event", start: "2026-12-01T14:00", end: "", wantEnd: "", wantCross: false},
		{name: "same day later", start: "2026-12-01T14:00", end: "2026-12-01T16:30", wantEnd: "2026-12-01T16:30", wantCross: false},
		{name: "same day clock earlier wraps next day", start: "2026-12-01T22:00", end: "08:00", wantEnd: "2026-12-02T08:00", wantCross: true},
		{name: "same day full datetime earlier wraps next day", start: "2026-12-01T22:00", end: "2026-12-01T08:00", wantEnd: "2026-12-02T08:00", wantCross: true},
		{name: "already next day", start: "2026-12-01T22:00", end: "2026-12-02T08:00", wantEnd: "2026-12-02T08:00", wantCross: true},
		{name: "previous date rejected", start: "2026-12-02T10:00", end: "2026-12-01T12:00", wantErr: true},
		{name: "bad start", start: "bad", end: "12:00", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, cross, err := NormalizeCrossDayEnd(tc.start, tc.end)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %q", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.wantEnd || cross != tc.wantCross {
				t.Fatalf("got (%q, %v), want (%q, %v)", got, cross, tc.wantEnd, tc.wantCross)
			}
		})
	}
}

func TestValidateAndNormalizeItem(t *testing.T) {
	settings := Settings{
		TermStart:       "2026-09-07",
		CampusBuildings: []string{"图书馆", "一教"},
		CampusCoord:     Coord{Lng: 116.316, Lat: 39.992},
	}

	cases := []struct {
		name    string
		in      Item
		wantErr bool
		check   func(t *testing.T, got Item)
	}{
		{
			name: "course matches campus building and sorts skipDates",
			in: Item{
				ID:        "01JCOURSE1",
				Type:      TypeCourse,
				Title:     " 计算机网络 ",
				Start:     "10:00",
				End:       "11:40",
				Place:     "图书馆 401",
				SkipDates: []string{"2026-10-07", "2026-10-01", "2026-10-01"},
				Meta: ItemMeta{
					DayOfWeek: 3,
					Teacher:   "张维",
					Weeks:     WeekRule{Type: WeekRange, From: 1, To: 16},
					CourseID:  "C-NET",
				},
			},
			check: func(t *testing.T, got Item) {
				if got.PlaceKind != PlaceCampus {
					t.Fatalf("PlaceKind = %q, want campus", got.PlaceKind)
				}
				if got.PlaceCoord != settings.CampusCoord {
					t.Fatalf("PlaceCoord = %+v, want %+v", got.PlaceCoord, settings.CampusCoord)
				}
				if !slices.Equal(got.SkipDates, []string{"2026-10-01", "2026-10-07"}) {
					t.Fatalf("SkipDates = %v", got.SkipDates)
				}
			},
		},
		{
			name: "course cannot cross day",
			in: Item{
				ID:    "01JCOURSE2",
				Type:  TypeCourse,
				Title: "晚课",
				Start: "22:00",
				End:   "01:00",
				Meta:  ItemMeta{DayOfWeek: 1},
			},
			wantErr: true,
		},
		{
			name: "task syncs deadline and enforces point event",
			in: Item{
				ID:    "01JTASK1",
				Type:  TypeTask,
				Title: "实验报告",
				End:   "2026-12-03T23:59",
				Meta:  ItemMeta{Deadline: "2026-12-03T20:00"},
			},
			check: func(t *testing.T, got Item) {
				if got.Start != "2026-12-03T20:00" || got.End != "" {
					t.Fatalf("got start=%q end=%q", got.Start, got.End)
				}
			},
		},
		{
			name: "other defaults off-campus when not in buildings",
			in: Item{
				ID:         "01JOTHER1",
				Type:       TypeOther,
				Title:      "牙科复诊",
				Start:      "2026-12-02T15:00",
				Place:      "口腔医院",
				PlaceCoord: Coord{Lng: 116.4, Lat: 39.9},
			},
			check: func(t *testing.T, got Item) {
				if got.PlaceKind != PlaceOff {
					t.Fatalf("PlaceKind = %q, want off", got.PlaceKind)
				}
			},
		},
		{
			name: "deleted tombstone skips business validation",
			in: Item{
				ID:      "01JDEL1",
				Deleted: true,
			},
			check: func(t *testing.T, got Item) {
				if !got.Deleted || got.TS == nil {
					t.Fatalf("unexpected deleted item: %+v", got)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ValidateAndNormalizeItem(tc.in, settings)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %+v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.check != nil {
				tc.check(t, got)
			}
		})
	}
}

func TestCourseLabelAndLead(t *testing.T) {
	items := []Item{
		{ID: "c1", Type: TypeCourse, Title: "操作系统", Meta: ItemMeta{CourseID: "CS-OS"}},
		{ID: "c2", Type: TypeCourse, Title: "编译原理", Deleted: true, Meta: ItemMeta{CourseID: "CS-COMP"}},
	}
	if got := CourseLabel("", items); got != "" {
		t.Fatalf("empty courseId got %q", got)
	}
	if got := CourseLabel("CS-OS", items); got != "操作系统" {
		t.Fatalf("active course got %q", got)
	}
	if got := CourseLabel("CS-COMP", items); got != "（课程已删）" {
		t.Fatalf("deleted course got %q", got)
	}
	if got := CourseLabel("NOPE", items); got != "（课程已删）" {
		t.Fatalf("missing course got %q", got)
	}
	if LeadMinutes(TypeCourse) != 10 || LeadMinutes(TypeOther) != 0 || LeadMinutes(TypeTask) != 0 {
		t.Fatalf("unexpected lead minutes")
	}
	if !TypeCourse.ParticipatesInSchedule() || !TypeOther.ParticipatesInSchedule() || TypeTask.ParticipatesInSchedule() {
		t.Fatalf("unexpected schedule participation")
	}
}
