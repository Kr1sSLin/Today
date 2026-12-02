package shared

import (
	"fmt"
	"sort"
	"time"
)

// TravelQuerier resolves off-campus travel time in minutes between two BD-09 coordinates.
type TravelQuerier interface {
	TravelMinutes(from, to Coord) (minutes int, ok bool)
}

// ConflictKind classifies a schedule conflict.
type ConflictKind string

const (
	ConflictOverlap ConflictKind = "overlap"
	ConflictTight   ConflictKind = "tight"
)

// Conflict describes an unschedulable transition between two physical occurrences.
type Conflict struct {
	A            Occurrence
	B            Occurrence
	Kind         ConflictKind
	ShortfallMin int
	TravelMin    int
	LeadMin      int
}

// ID returns a deterministic identifier for deduplicating conflict notifications.
func (c Conflict) ID() string {
	return "conflict:" + c.A.OccurrenceKey + "->" + c.B.OccurrenceKey
}

// FormatConflict formats a factual conflict description without rescheduling suggestions.
func FormatConflict(c Conflict) string {
	if c.Kind == ConflictOverlap {
		return fmt.Sprintf("「%s」与「%s」重叠，差 %d 分钟（路程 %d 分钟）", c.A.Title, c.B.Title, c.ShortfallMin, c.TravelMin)
	}
	return fmt.Sprintf("「%s」赶不上「%s」，差 %d 分钟（路程 %d 分钟，需提前 %d 分钟到场）", c.A.Title, c.B.Title, c.ShortfallMin, c.TravelMin, c.LeadMin)
}

// DetectConflicts filters out soft events (tasks) and checks transitions across the latest-ending physical occurrence.
func DetectConflicts(occs []Occurrence, campusCoord Coord, travel TravelQuerier) []Conflict {
	phys := make([]Occurrence, 0, len(occs))
	for _, occ := range occs {
		if occ.Type.ParticipatesInSchedule() {
			phys = append(phys, occ)
		}
	}
	if len(phys) < 2 {
		return nil
	}
	sort.Slice(phys, func(i, j int) bool {
		if !phys[i].Start.Equal(phys[j].Start) {
			return phys[i].Start.Before(phys[j].Start)
		}
		ei := effectiveEnd(phys[i])
		ej := effectiveEnd(phys[j])
		if !ei.Equal(ej) {
			return ei.Before(ej)
		}
		return phys[i].OccurrenceKey < phys[j].OccurrenceKey
	})

	var conflicts []Conflict
	a := phys[0]
	aEnd := effectiveEnd(a)

	for _, b := range phys[1:] {
		travelMin, ok := resolvePairTravel(a, b, campusCoord, travel)
		if ok {
			slack := int(b.Start.Sub(aEnd)/time.Minute) - travelMin
			lead := LeadMinutes(b.Type)
			if slack < 0 {
				conflicts = append(conflicts, Conflict{
					A:            a,
					B:            b,
					Kind:         ConflictOverlap,
					ShortfallMin: -slack,
					TravelMin:    travelMin,
					LeadMin:      lead,
				})
			} else if slack < lead {
				conflicts = append(conflicts, Conflict{
					A:            a,
					B:            b,
					Kind:         ConflictTight,
					ShortfallMin: lead - slack,
					TravelMin:    travelMin,
					LeadMin:      lead,
				})
			}
		}

		bEnd := effectiveEnd(b)
		if !bEnd.Before(aEnd) {
			a = b
			aEnd = bEnd
		}
	}
	return conflicts
}

func resolvePairTravel(a, b Occurrence, campusCoord Coord, travel TravelQuerier) (int, bool) {
	if a.PlaceKind == PlaceCampus && b.PlaceKind == PlaceCampus {
		return 0, true
	}
	from := resolveOccurrenceCoord(a, campusCoord)
	to := resolveOccurrenceCoord(b, campusCoord)
	if from.IsZero() || to.IsZero() {
		return 0, false
	}
	if from == to {
		return 0, true
	}
	if travel == nil {
		return 0, false
	}
	return travel.TravelMinutes(from, to)
}

func resolveOccurrenceCoord(occ Occurrence, campusCoord Coord) Coord {
	if occ.PlaceKind == PlaceCampus && !campusCoord.IsZero() {
		return campusCoord
	}
	return occ.PlaceCoord
}

// ConflictsInWindow filters conflicts whose second event B starts within [from, to).
func ConflictsInWindow(conflicts []Conflict, from, to time.Time) []Conflict {
	var out []Conflict
	for _, c := range conflicts {
		if !c.B.Start.Before(from) && c.B.Start.Before(to) {
			out = append(out, c)
		}
	}
	return out
}
