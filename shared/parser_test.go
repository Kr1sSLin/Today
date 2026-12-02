package shared

import (
	"slices"
	"testing"
	"time"
)

func TestParseICS(t *testing.T) {
	settings := Settings{
		TermStart:       "2026-09-07",
		CampusBuildings: []string{"图书馆", "一教"},
		CampusCoord:     Coord{Lng: 116.3, Lat: 40.0},
	}

	ics := "BEGIN:VCALENDAR\r\n" +
		"VERSION:2.0\r\n" +
		"BEGIN:VEVENT\r\n" +
		"SUMMARY:计算机\r\n" +
		" 网络\r\n" +
		"LOCATION:图书馆 401\r\n" +
		"DESCRIPTION:教师：张维\r\n" +
		"DTSTART:20260909T100000\r\n" +
		"DTEND:20260909T114000\r\n" +
		"RRULE:FREQ=WEEKLY;COUNT=16\r\n" +
		"EXDATE:20261007T100000\r\n" +
		"END:VEVENT\r\n" +
		"BEGIN:VEVENT\r\n" +
		"SUMMARY:算法设计\r\n" +
		"LOCATION:一教 105\r\n" +
		"DTSTART:20260908T140000\r\n" +
		"DTEND:20260908T154000\r\n" +
		"END:VEVENT\r\n" +
		"BEGIN:VEVENT\r\n" +
		"SUMMARY:算法设计\r\n" +
		"LOCATION:一教 105\r\n" +
		"DTSTART:20260922T140000\r\n" +
		"DTEND:20260922T154000\r\n" +
		"END:VEVENT\r\n" +
		"END:VCALENDAR\r\n"

	items, err := ParseICS(ics, settings, 1733000000000)
	if err != nil {
		t.Fatalf("ParseICS: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("got %d items, want 2: %+v", len(items), items)
	}

	net := items[0]
	if net.Title != "计算机网络" || net.Meta.DayOfWeek != 3 || net.Meta.Teacher != "张维" || net.PlaceKind != PlaceCampus {
		t.Fatalf("unexpected rrule course: %+v", net)
	}
	if !slices.Equal(net.SkipDates, []string{"2026-10-07"}) {
		t.Fatalf("skipDates = %v", net.SkipDates)
	}

	algo := items[1]
	if algo.Title != "算法设计" || algo.Meta.DayOfWeek != 2 || algo.Meta.Weeks.Type != WeekOdd || algo.Meta.Weeks.From != 1 || algo.Meta.Weeks.To != 3 {
		t.Fatalf("unexpected discrete course: %+v", algo)
	}

	if _, err := ParseICS("BEGIN:VCALENDAR\nEND:VCALENDAR", settings, 1); err == nil {
		t.Fatal("expected error for empty calendar")
	}
}

func TestRuleTaskParser(t *testing.T) {
	loc := time.FixedZone("UTC+8", 8*3600)
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, loc) // Wednesday
	courses := []Item{
		{ID: "c1", Type: TypeCourse, Title: "计算机网络", Meta: ItemMeta{CourseID: "C-NET"}},
	}

	parser := RuleTaskParser{}
	cases := []struct {
		name         string
		text         string
		wantDeadline string
		wantCourseID string
		wantSteps    int
		wantAttach   int
	}{
		{
			name: "relative next week with steps and attachments",
			text: "【作业】计算机网络实验三\n下周五晚上8点半前提交：\n1. 完成实验报告 report.docx\n2. 打包抓包文件 trace.zip\n",
			wantDeadline: "2026-12-11T20:30",
			wantCourseID: "C-NET",
			wantSteps:    2,
			wantAttach:   2,
		},
		{
			name: "explicit date without clock defaults to 23:59",
			text: "请于 2026-12-20 前提交大作业说明.pdf",
			wantDeadline: "2026-12-20T23:59",
			wantAttach:   1,
		},
		{
			name: "unparseable deadline falls back with empty deadline",
			text: "随堂思考题\n1. 写一段总结",
			wantDeadline: "",
			wantSteps:    1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := parser.ParseTask(tc.text, now, courses)
			if got.Deadline != tc.wantDeadline {
				t.Fatalf("Deadline = %q, want %q", got.Deadline, tc.wantDeadline)
			}
			if got.CourseID != tc.wantCourseID {
				t.Fatalf("CourseID = %q, want %q", got.CourseID, tc.wantCourseID)
			}
			if len(got.Steps) != tc.wantSteps {
				t.Fatalf("Steps len = %d, want %d: %+v", len(got.Steps), tc.wantSteps, got.Steps)
			}
			if len(got.Attachments) != tc.wantAttach {
				t.Fatalf("Attachments = %v, want len %d", got.Attachments, tc.wantAttach)
			}
		})
	}
}
