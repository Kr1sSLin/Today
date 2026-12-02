package shared

import (
	"testing"
	"time"
)

type stubTravel map[[2]Coord]int

func (s stubTravel) TravelMinutes(from, to Coord) (int, bool) {
	m, ok := s[[2]Coord{from, to}]
	return m, ok
}

func TestDetectConflicts(t *testing.T) {
	loc := time.FixedZone("UTC+8", 8*3600)
	campus := Coord{Lng: 116.31, Lat: 39.99}
	hospital := Coord{Lng: 116.41, Lat: 39.91}
	station := Coord{Lng: 116.38, Lat: 39.86}
	ts := func(day, h, m int) time.Time {
		return time.Date(2026, 12, day, h, m, 0, 0, loc)
	}

	cases := []struct {
		name     string
		occs     []Occurrence
		travel   TravelQuerier
		wantLen  int
		wantKind ConflictKind
		wantMin  int
	}{
		{
			name: "campus to campus uses zero travel and checks lead",
			occs: []Occurrence{
				{OccurrenceKey: "a", Type: TypeCourse, Title: "英语", Start: ts(1, 8, 0), End: ts(1, 9, 55), PlaceKind: PlaceCampus},
				{OccurrenceKey: "b", Type: TypeCourse, Title: "高数", Start: ts(1, 10, 0), End: ts(1, 11, 40), PlaceKind: PlaceCampus},
			},
			wantLen:  1,
			wantKind: ConflictTight,
			wantMin:  5, // gap=5m, lead=10m -> shortfall 5m
		},
		{
			name: "campus 25m break passes lead 10m without conflict",
			occs: []Occurrence{
				{OccurrenceKey: "a", Type: TypeCourse, Title: "英语", Start: ts(1, 8, 0), End: ts(1, 9, 40), PlaceKind: PlaceCampus},
				{OccurrenceKey: "b", Type: TypeCourse, Title: "高数", Start: ts(1, 10, 5), End: ts(1, 11, 45), PlaceKind: PlaceCampus},
			},
			wantLen: 0,
		},
		{
			name: "task is soft event and skipped between physical events",
			occs: []Occurrence{
				{OccurrenceKey: "a", Type: TypeOther, Title: "医院", Start: ts(1, 9, 0), End: ts(1, 10, 0), PlaceKind: PlaceOff, PlaceCoord: hospital},
				{OccurrenceKey: "soft", Type: TypeTask, Title: "交作业", Start: ts(1, 10, 5)},
				{OccurrenceKey: "b", Type: TypeCourse, Title: "网络", Start: ts(1, 10, 40), End: ts(1, 12, 0), PlaceKind: PlaceCampus},
			},
			travel:   stubTravel{{hospital, campus}: 45},
			wantLen:  1,
			wantKind: ConflictOverlap,
			wantMin:  5, // gap=40, travel=45 -> slack=-5
		},
		{
			name: "point event acts as departure and participates in conflict",
			occs: []Occurrence{
				{OccurrenceKey: "a", Type: TypeOther, Title: "公园集合", Start: ts(1, 14, 0), PlaceKind: PlaceOff, PlaceCoord: hospital},
				{OccurrenceKey: "b", Type: TypeCourse, Title: "实验课", Start: ts(1, 14, 30), End: ts(1, 16, 0), PlaceKind: PlaceCampus},
			},
			travel:   stubTravel{{hospital, campus}: 25},
			wantLen:  1,
			wantKind: ConflictTight,
			wantMin:  5, // slack = 30 - 25 = 5 < lead(10)
		},
		{
			name: "long wrapping event keeps latest end for subsequent event",
			occs: []Occurrence{
				{OccurrenceKey: "long", Type: TypeOther, Title: "长会议", Start: ts(1, 9, 0), End: ts(1, 15, 0), PlaceKind: PlaceOff, PlaceCoord: hospital},
				{OccurrenceKey: "short", Type: TypeOther, Title: "短电话", Start: ts(1, 10, 0), End: ts(1, 10, 30), PlaceKind: PlaceCampus},
				{OccurrenceKey: "next", Type: TypeOther, Title: "见面", Start: ts(1, 14, 30), End: ts(1, 16, 0), PlaceKind: PlaceOff, PlaceCoord: station},
			},
			travel:   stubTravel{{hospital, campus}: 0, {hospital, station}: 20},
			wantLen:  2, // long->short overlap + long->next overlap
			wantKind: ConflictOverlap,
			wantMin:  300,
		},
		{
			name: "missing coord skips conflict safely",
			occs: []Occurrence{
				{OccurrenceKey: "a", Type: TypeOther, Title: "未知地", Start: ts(1, 9, 0), End: ts(1, 10, 0), PlaceKind: PlaceOff},
				{OccurrenceKey: "b", Type: TypeCourse, Title: "课", Start: ts(1, 10, 5), End: ts(1, 11, 45), PlaceKind: PlaceCampus},
			},
			wantLen: 0,
		},
		{
			name: "cross-day conflict detected across midnight",
			occs: []Occurrence{
				{OccurrenceKey: "a", Type: TypeOther, Title: "夜班", Start: ts(1, 22, 0), End: ts(2, 8, 30), PlaceKind: PlaceCampus},
				{OccurrenceKey: "b", Type: TypeCourse, Title: "早八", Start: ts(2, 8, 0), End: ts(2, 9, 40), PlaceKind: PlaceCampus},
			},
			wantLen:  1,
			wantKind: ConflictOverlap,
			wantMin:  30,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := DetectConflicts(tc.occs, campus, tc.travel)
			if len(got) != tc.wantLen {
				t.Fatalf("got %d conflicts, want %d: %+v", len(got), tc.wantLen, got)
			}
			if tc.wantLen > 0 {
				if got[0].Kind != tc.wantKind || got[0].ShortfallMin != tc.wantMin {
					t.Fatalf("got[0] = (%s, %d), want (%s, %d)", got[0].Kind, got[0].ShortfallMin, tc.wantKind, tc.wantMin)
				}
				if FormatConflict(got[0]) == "" {
					t.Fatal("empty conflict format")
				}
			}
		})
	}
}
