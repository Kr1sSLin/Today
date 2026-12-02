package shared

import (
	"maps"
	"slices"
	"time"
)

// RouteEntry caches an off-campus route duration between two BD-09 coordinates.
type RouteEntry struct {
	From    Coord `json:"from"`
	To      Coord `json:"to"`
	Minutes int   `json:"minutes"`
}

// PlaceCandidate represents a place search result with BD-09 coordinates.
type PlaceCandidate struct {
	Name    string `json:"name"`
	Address string `json:"address"`
	Coord   Coord  `json:"coord"`
}

// SyncRequest is the client payload sent to POST /sync.
type SyncRequest struct {
	SinceSeq int64    `json:"sinceSeq"`
	Changes  []Item   `json:"changes"`
	Settings Settings `json:"settings,omitempty"`
}

// SyncResponse is the server response returned by POST /sync.
type SyncResponse struct {
	ServerSeq     int64        `json:"serverSeq"`
	MinValidSeq   int64        `json:"minValidSeq"`
	ServerTime    int64        `json:"serverTime"`
	ResetRequired bool         `json:"resetRequired"`
	Changes       []Item       `json:"changes"`
	Reminders     []Reminder   `json:"reminders"`
	Routes        []RouteEntry `json:"routes,omitempty"`
	Settings      Settings     `json:"settings"`
}

// MergeItem merges incoming into base using field-level LWW timestamps and delete-wins tombstones.
func MergeItem(base, incoming Item) (Item, bool) {
	if base.ID == "" {
		return cloneItem(incoming), true
	}
	if base.Deleted {
		return cloneItem(base), false
	}
	if incoming.Deleted {
		out := cloneItem(base)
		out.Deleted = true
		delTS := max(fieldTS(base.TS, "_"), fieldTS(incoming.TS, "_"))
		out.TS["_"] = delTS
		return out, true
	}

	out := cloneItem(base)
	changed := false

	if tsIn := fieldTS(incoming.TS, "type"); tsIn > fieldTS(out.TS, "type") {
		if out.Type != incoming.Type {
			changed = true
		}
		out.Type = incoming.Type
		out.TS["type"] = tsIn
	}
	if tsIn := fieldTS(incoming.TS, "title"); tsIn > fieldTS(out.TS, "title") {
		if out.Title != incoming.Title {
			changed = true
		}
		out.Title = incoming.Title
		out.TS["title"] = tsIn
	}
	if tsIn := fieldTS(incoming.TS, "start"); tsIn > fieldTS(out.TS, "start") {
		if out.Start != incoming.Start {
			changed = true
		}
		out.Start = incoming.Start
		out.TS["start"] = tsIn
	}
	if tsIn := fieldTS(incoming.TS, "end"); tsIn > fieldTS(out.TS, "end") {
		if out.End != incoming.End {
			changed = true
		}
		out.End = incoming.End
		out.TS["end"] = tsIn
	}
	if tsIn := fieldTS(incoming.TS, "place"); tsIn > fieldTS(out.TS, "place") {
		if out.Place != incoming.Place {
			changed = true
		}
		out.Place = incoming.Place
		out.TS["place"] = tsIn
	}
	if tsIn := fieldTS(incoming.TS, "placeKind"); tsIn > fieldTS(out.TS, "placeKind") {
		if out.PlaceKind != incoming.PlaceKind {
			changed = true
		}
		out.PlaceKind = incoming.PlaceKind
		out.TS["placeKind"] = tsIn
	}
	if tsIn := fieldTS(incoming.TS, "placeCoord"); tsIn > fieldTS(out.TS, "placeCoord") {
		if out.PlaceCoord != incoming.PlaceCoord {
			changed = true
		}
		out.PlaceCoord = incoming.PlaceCoord
		out.TS["placeCoord"] = tsIn
	}
	if tsIn := fieldTS(incoming.TS, "note"); tsIn > fieldTS(out.TS, "note") {
		if out.Note != incoming.Note {
			changed = true
		}
		out.Note = incoming.Note
		out.TS["note"] = tsIn
	}
	if tsIn := fieldTS(incoming.TS, "skipDates"); tsIn > fieldTS(out.TS, "skipDates") {
		if !slices.Equal(out.SkipDates, incoming.SkipDates) {
			changed = true
		}
		out.SkipDates = slices.Clone(incoming.SkipDates)
		out.TS["skipDates"] = tsIn
	}
	if tsIn := fieldTS(incoming.TS, "meta"); tsIn > fieldTS(out.TS, "meta") {
		if !itemMetaEqual(out.Meta, incoming.Meta) {
			changed = true
		}
		out.Meta = cloneItemMeta(incoming.Meta)
		out.TS["meta"] = tsIn
	}
	if tsIn, tsBase := fieldTS(incoming.TS, "_"), fieldTS(out.TS, "_"); tsIn > tsBase {
		out.TS["_"] = tsIn
	}

	return out, changed
}

// MergeSettings merges incoming global settings into base using field-level LWW timestamps.
func MergeSettings(base, incoming Settings) (Settings, bool) {
	out := cloneSettings(base)
	changed := false

	if tsIn := fieldTS(incoming.TS, "termStart"); tsIn > fieldTS(out.TS, "termStart") {
		if out.TermStart != incoming.TermStart {
			changed = true
		}
		out.TermStart = incoming.TermStart
		out.TS["termStart"] = tsIn
	}
	if tsIn := fieldTS(incoming.TS, "termName"); tsIn > fieldTS(out.TS, "termName") {
		if out.TermName != incoming.TermName {
			changed = true
		}
		out.TermName = incoming.TermName
		out.TS["termName"] = tsIn
	}
	if tsIn := fieldTS(incoming.TS, "campusBuildings"); tsIn > fieldTS(out.TS, "campusBuildings") {
		if !slices.Equal(out.CampusBuildings, incoming.CampusBuildings) {
			changed = true
		}
		out.CampusBuildings = slices.Clone(incoming.CampusBuildings)
		out.TS["campusBuildings"] = tsIn
	}
	if tsIn := fieldTS(incoming.TS, "campusCoord"); tsIn > fieldTS(out.TS, "campusCoord") {
		if out.CampusCoord != incoming.CampusCoord {
			changed = true
		}
		out.CampusCoord = incoming.CampusCoord
		out.TS["campusCoord"] = tsIn
	}
	if tsIn := fieldTS(incoming.TS, "defaultOrigin"); tsIn > fieldTS(out.TS, "defaultOrigin") {
		if out.DefaultOrigin != incoming.DefaultOrigin {
			changed = true
		}
		out.DefaultOrigin = incoming.DefaultOrigin
		out.TS["defaultOrigin"] = tsIn
	}
	if tsIn := fieldTS(incoming.TS, "defaultOriginCoord"); tsIn > fieldTS(out.TS, "defaultOriginCoord") {
		if out.DefaultOriginCoord != incoming.DefaultOriginCoord {
			changed = true
		}
		out.DefaultOriginCoord = incoming.DefaultOriginCoord
		out.TS["defaultOriginCoord"] = tsIn
	}

	return out, changed
}

func fieldTS(ts map[string]int64, field string) int64 {
	if v, ok := ts[field]; ok {
		return v
	}
	return ts["_"]
}

func itemMetaEqual(a, b ItemMeta) bool {
	return a.DayOfWeek == b.DayOfWeek &&
		a.Period == b.Period &&
		a.Teacher == b.Teacher &&
		a.Weeks == b.Weeks &&
		a.CourseID == b.CourseID &&
		a.Deadline == b.Deadline &&
		slices.Equal(a.Steps, b.Steps) &&
		slices.Equal(a.Attachments, b.Attachments)
}

func cloneItemMeta(m ItemMeta) ItemMeta {
	m.Steps = slices.Clone(m.Steps)
	m.Attachments = slices.Clone(m.Attachments)
	return m
}

func cloneItem(it Item) Item {
	it.SkipDates = slices.Clone(it.SkipDates)
	it.Meta = cloneItemMeta(it.Meta)
	if it.TS == nil {
		it.TS = map[string]int64{}
	} else {
		it.TS = maps.Clone(it.TS)
	}
	return it
}

func cloneSettings(s Settings) Settings {
	s.CampusBuildings = slices.Clone(s.CampusBuildings)
	if s.TS == nil {
		s.TS = map[string]int64{}
	} else {
		s.TS = maps.Clone(s.TS)
	}
	return s
}

// ClockOffsetMs computes local clock skew relative to server time in milliseconds.
func ClockOffsetMs(localNow time.Time, serverTimeMs int64) int64 {
	return localNow.UnixMilli() - serverTimeMs
}

// AdjustedNowMilli returns localNow adjusted by subtracting the estimated clock offset.
func AdjustedNowMilli(localNow time.Time, offsetMs int64) int64 {
	return localNow.UnixMilli() - offsetMs
}
