package shared

import (
	"slices"
	"sort"
	"time"
)

// Occurrence is a concrete schedule instance expanded at the calculation/render boundary.
type Occurrence struct {
	ItemID        string
	OccurrenceKey string
	Type          ItemType
	Title         string
	Start         time.Time
	End           time.Time // Zero value indicates a point event.
	Place         string
	PlaceKind     PlaceKind
	PlaceCoord    Coord
	Note          string
	Meta          ItemMeta
}

// ExpandOccurrences expands non-deleted items overlapping [windowStart, windowEnd) and sorts them by Start.
func ExpandOccurrences(items []Item, settings Settings, windowStart, windowEnd time.Time) []Occurrence {
	loc := windowStart.Location()
	var termStart time.Time
	hasTermStart := false
	if settings.TermStart != "" {
		if d, err := time.ParseInLocation(DateLayout, settings.TermStart, loc); err == nil {
			termStart = d
			hasTermStart = true
		}
	}

	var out []Occurrence
	for _, it := range items {
		if it.Deleted {
			continue
		}
		coord := it.PlaceCoord
		if it.PlaceKind == PlaceCampus {
			coord = settings.CampusCoord
		}

		if it.Type == TypeCourse {
			if !hasTermStart {
				continue
			}
			sh, sm, okS := parseClockParts(it.Start)
			eh, em, okE := parseClockParts(it.End)
			if !okS || !okE {
				continue
			}
			for w := it.Meta.Weeks.From; w <= it.Meta.Weeks.To; w++ {
				if it.Meta.Weeks.Type == WeekOdd && w%2 == 0 {
					continue
				}
				if it.Meta.Weeks.Type == WeekEven && w%2 == 1 {
					continue
				}
				d := termStart.AddDate(0, 0, (w-1)*7+(it.Meta.DayOfWeek-1))
				dateStr := d.Format(DateLayout)
				if slices.Contains(it.SkipDates, dateStr) {
					continue
				}
				st := time.Date(d.Year(), d.Month(), d.Day(), sh, sm, 0, 0, loc)
				et := time.Date(d.Year(), d.Month(), d.Day(), eh, em, 0, 0, loc)
				if st.Before(windowEnd) && et.After(windowStart) {
					out = append(out, Occurrence{
						ItemID:        it.ID,
						OccurrenceKey: it.ID + ":" + dateStr,
						Type:          it.Type,
						Title:         it.Title,
						Start:         st,
						End:           et,
						Place:         it.Place,
						PlaceKind:     it.PlaceKind,
						PlaceCoord:    coord,
						Note:          it.Note,
						Meta:          it.Meta,
					})
				}
			}
			continue
		}

		st, err := time.ParseInLocation(DateTimeLayout, it.Start, loc)
		if err != nil {
			continue
		}
		var et time.Time
		if it.End != "" {
			et, err = time.ParseInLocation(DateTimeLayout, it.End, loc)
			if err != nil {
				continue
			}
		}

		var overlaps bool
		if et.IsZero() {
			overlaps = !st.Before(windowStart) && st.Before(windowEnd)
		} else {
			overlaps = st.Before(windowEnd) && et.After(windowStart)
		}
		if !overlaps {
			continue
		}
		out = append(out, Occurrence{
			ItemID:        it.ID,
			OccurrenceKey: it.ID + ":" + it.Start,
			Type:          it.Type,
			Title:         it.Title,
			Start:         st,
			End:           et,
			Place:         it.Place,
			PlaceKind:     it.PlaceKind,
			PlaceCoord:    coord,
			Note:          it.Note,
			Meta:          it.Meta,
		})
	}

	sort.Slice(out, func(i, j int) bool {
		if !out[i].Start.Equal(out[j].Start) {
			return out[i].Start.Before(out[j].Start)
		}
		ei := effectiveEnd(out[i])
		ej := effectiveEnd(out[j])
		if !ei.Equal(ej) {
			return ei.Before(ej)
		}
		return out[i].OccurrenceKey < out[j].OccurrenceKey
	})
	return out
}

func parseClockParts(clock string) (int, int, bool) {
	t, err := time.Parse(ClockLayout, clock)
	if err != nil {
		return 0, 0, false
	}
	return t.Hour(), t.Minute(), true
}

func effectiveEnd(occ Occurrence) time.Time {
	if occ.End.IsZero() {
		return occ.Start
	}
	return occ.End
}

// IsCrossDayContinuation reports whether a multi-day occurrence started before day's 00:00 and continues into day.
func IsCrossDayContinuation(occ Occurrence, day time.Time) bool {
	if occ.End.IsZero() {
		return false
	}
	loc := day.Location()
	dayStart := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, loc)
	return occ.Start.Before(dayStart) && occ.End.After(dayStart)
}

// FilterHistoryItems returns non-deleted single-shot items whose end (or start for point events) is before cutoff.
func FilterHistoryItems(items []Item, cutoff time.Time) []Item {
	loc := cutoff.Location()
	var out []Item
	for _, it := range items {
		if it.Deleted || it.Type == TypeCourse {
			continue
		}
		refStr := it.End
		if refStr == "" {
			refStr = it.Start
		}
		ref, err := time.ParseInLocation(DateTimeLayout, refStr, loc)
		if err != nil {
			continue
		}
		if ref.Before(cutoff) {
			out = append(out, it)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Start > out[j].Start
	})
	return out
}
