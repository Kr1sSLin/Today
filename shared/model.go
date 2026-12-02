package shared

import (
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

const (
	DateTimeLayout = "2006-01-02T15:04"
	DateLayout     = "2006-01-02"
	ClockLayout    = "15:04"
)

// ItemType identifies one of the supported schedule item categories.
type ItemType string

const (
	TypeCourse ItemType = "cls"
	TypeTask   ItemType = "task"
	TypeOther  ItemType = "other"
)

// ParticipatesInSchedule reports whether this item type participates in conflict detection.
func (t ItemType) ParticipatesInSchedule() bool {
	return t == TypeCourse || t == TypeOther
}

// LeadMinutes returns the required arrival lead time in minutes before Start.
func LeadMinutes(t ItemType) int {
	if t == TypeCourse {
		return 10
	}
	return 0
}

// PlaceKind classifies a location as on-campus or off-campus.
type PlaceKind string

const (
	PlaceCampus PlaceKind = "campus"
	PlaceOff    PlaceKind = "off"
)

// Coord holds a BD-09 coordinate pair; zero value {0, 0} means missing coordinate.
type Coord struct {
	Lng float64 `json:"lng"`
	Lat float64 `json:"lat"`
}

// IsZero reports whether the coordinate is unset.
func (c Coord) IsZero() bool {
	return c.Lng == 0 && c.Lat == 0
}

// WeekRuleType defines how a course repeats across semester weeks.
type WeekRuleType string

const (
	WeekRange WeekRuleType = "range"
	WeekOdd   WeekRuleType = "odd"
	WeekEven  WeekRuleType = "even"
)

// WeekRule represents the active week span and parity for a course template.
type WeekRule struct {
	Type WeekRuleType `json:"type,omitempty"`
	From int          `json:"from,omitempty"`
	To   int          `json:"to,omitempty"`
}

// TaskStep represents one actionable step inside a task item.
type TaskStep struct {
	Text string `json:"text"`
	Done bool   `json:"done,omitempty"`
}

// ItemMeta holds type-specific metadata replaced as a unit during LWW sync.
type ItemMeta struct {
	DayOfWeek int      `json:"dayOfWeek,omitempty"`
	Period    string   `json:"period,omitempty"`
	Teacher   string   `json:"teacher,omitempty"`
	Weeks     WeekRule `json:"weeks,omitempty"`
	CourseID  string   `json:"courseId,omitempty"`

	Deadline    string     `json:"deadline,omitempty"`
	Steps       []TaskStep `json:"steps,omitempty"`
	Attachments []string   `json:"attachments,omitempty"`
}

// Item is the flat storage and sync record shared by all item types.
type Item struct {
	ID         string           `json:"id"`
	Type       ItemType         `json:"type"`
	Title      string           `json:"title"`
	Start      string           `json:"start"`
	End        string           `json:"end,omitempty"`
	Place      string           `json:"place"`
	PlaceKind  PlaceKind        `json:"placeKind,omitempty"`
	PlaceCoord Coord            `json:"placeCoord"`
	Note       string           `json:"note"`
	SkipDates  []string         `json:"skipDates,omitempty"`
	Meta       ItemMeta         `json:"meta"`
	Deleted    bool             `json:"deleted"`
	ServerSeq  int64            `json:"serverSeq"`
	TS         map[string]int64 `json:"ts"`
}

// Settings holds global single-user settings synchronized across all devices.
type Settings struct {
	TermStart          string           `json:"termStart"`
	TermName           string           `json:"termName"`
	CampusBuildings    []string         `json:"campusBuildings"`
	CampusCoord        Coord            `json:"campusCoord"`
	DefaultOrigin      string           `json:"defaultOrigin"`
	DefaultOriginCoord Coord            `json:"defaultOriginCoord"`
	TS                 map[string]int64 `json:"ts,omitempty"`
}

const crockfordBase32 = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// NewULID generates a 26-character Crockford Base32 ULID using millisecond timestamp and crypto/rand.
func NewULID(now time.Time) string {
	ms := max(now.UnixMilli(), 0)
	var rnd [10]byte
	_, _ = rand.Read(rnd[:])

	var out [26]byte
	u := uint64(ms)
	for i := 9; i >= 0; i-- {
		out[i] = crockfordBase32[u&31]
		u >>= 5
	}
	encodeFiveBytes(out[10:18], rnd[0:5])
	encodeFiveBytes(out[18:26], rnd[5:10])
	return string(out[:])
}

func encodeFiveBytes(dst, src []byte) {
	v := uint64(src[0])<<32 | uint64(src[1])<<24 | uint64(src[2])<<16 | uint64(src[3])<<8 | uint64(src[4])
	for i := 7; i >= 0; i-- {
		dst[i] = crockfordBase32[v&31]
		v >>= 5
	}
}

// NormalizeCrossDayEnd normalizes end for single events; if end is earlier than or equal to start on the same date, it advances end by one day.
func NormalizeCrossDayEnd(start, end string) (string, bool, error) {
	start = strings.TrimSpace(start)
	end = strings.TrimSpace(end)
	if end == "" {
		return "", false, nil
	}
	st, err := time.Parse(DateTimeLayout, start)
	if err != nil {
		return "", false, fmt.Errorf("invalid start %q: %w", start, err)
	}
	var et time.Time
	if len(end) == len(ClockLayout) {
		if _, err := time.Parse(ClockLayout, end); err == nil {
			et, err = time.Parse(DateTimeLayout, start[:10]+"T"+end)
			if err != nil {
				return "", false, fmt.Errorf("invalid end clock %q: %w", end, err)
			}
		}
	}
	if et.IsZero() {
		et, err = time.Parse(DateTimeLayout, end)
		if err != nil {
			return "", false, fmt.Errorf("invalid end %q: %w", end, err)
		}
	}

	sDate := st.Format(DateLayout)
	eDate := et.Format(DateLayout)
	if eDate < sDate {
		return "", false, fmt.Errorf("end %s is before start %s", eDate, sDate)
	}
	if eDate == sDate && !et.After(st) {
		et = et.AddDate(0, 0, 1)
		return et.Format(DateTimeLayout), true, nil
	}
	return et.Format(DateTimeLayout), eDate > sDate, nil
}

// ValidateAndNormalizeItem validates and normalizes an Item at an external input boundary.
func ValidateAndNormalizeItem(it Item, settings Settings) (Item, error) {
	it.ID = strings.TrimSpace(it.ID)
	if it.ID == "" {
		return Item{}, errors.New("item id is required")
	}
	if it.TS == nil {
		it.TS = map[string]int64{}
	}
	if it.Deleted {
		return it, nil
	}

	it.Title = strings.TrimSpace(it.Title)
	if it.Title == "" {
		return Item{}, errors.New("item title is required")
	}
	it.Place = strings.TrimSpace(it.Place)
	it.Note = strings.TrimSpace(it.Note)

	if it.Place == "" {
		it.PlaceKind = ""
		it.PlaceCoord = Coord{}
	} else if matchesCampusBuilding(it.Place, settings.CampusBuildings) {
		it.PlaceKind = PlaceCampus
		if !settings.CampusCoord.IsZero() {
			it.PlaceCoord = settings.CampusCoord
		}
	} else {
		if it.PlaceKind == "" {
			it.PlaceKind = PlaceOff
		}
		if it.PlaceKind != PlaceCampus && it.PlaceKind != PlaceOff {
			return Item{}, fmt.Errorf("invalid placeKind %q", it.PlaceKind)
		}
		if it.PlaceKind == PlaceCampus && !settings.CampusCoord.IsZero() {
			it.PlaceCoord = settings.CampusCoord
		}
	}

	switch it.Type {
	case TypeCourse:
		st, err := time.Parse(ClockLayout, strings.TrimSpace(it.Start))
		if err != nil {
			return Item{}, fmt.Errorf("course start %q: %w", it.Start, err)
		}
		et, err := time.Parse(ClockLayout, strings.TrimSpace(it.End))
		if err != nil {
			return Item{}, fmt.Errorf("course end %q: %w", it.End, err)
		}
		if !et.After(st) {
			return Item{}, errors.New("course end must be after start on the same day")
		}
		it.Start = st.Format(ClockLayout)
		it.End = et.Format(ClockLayout)

		if it.Meta.DayOfWeek < 1 || it.Meta.DayOfWeek > 7 {
			return Item{}, fmt.Errorf("course dayOfWeek %d out of 1..7", it.Meta.DayOfWeek)
		}
		if it.Meta.Weeks.Type == "" {
			it.Meta.Weeks.Type = WeekRange
		}
		switch it.Meta.Weeks.Type {
		case WeekRange, WeekOdd, WeekEven:
		default:
			return Item{}, fmt.Errorf("invalid week rule %q", it.Meta.Weeks.Type)
		}
		if it.Meta.Weeks.From == 0 {
			it.Meta.Weeks.From = 1
		}
		if it.Meta.Weeks.To == 0 {
			it.Meta.Weeks.To = 16
		}
		if it.Meta.Weeks.From < 1 || it.Meta.Weeks.To < it.Meta.Weeks.From {
			return Item{}, fmt.Errorf("invalid week range %d..%d", it.Meta.Weeks.From, it.Meta.Weeks.To)
		}

		skipDates := make([]string, 0, len(it.SkipDates))
		for _, raw := range it.SkipDates {
			d, err := time.Parse(DateLayout, strings.TrimSpace(raw))
			if err != nil {
				return Item{}, fmt.Errorf("invalid skipDate %q: %w", raw, err)
			}
			skipDates = append(skipDates, d.Format(DateLayout))
		}
		slices.Sort(skipDates)
		it.SkipDates = slices.Compact(skipDates)
		it.Meta.Deadline = ""
		it.Meta.Steps = nil
		it.Meta.Attachments = nil

	case TypeTask:
		start := strings.TrimSpace(it.Start)
		if start == "" {
			start = strings.TrimSpace(it.Meta.Deadline)
		}
		st, err := time.Parse(DateTimeLayout, start)
		if err != nil {
			return Item{}, fmt.Errorf("task start/deadline %q: %w", start, err)
		}
		it.Start = st.Format(DateTimeLayout)
		it.Meta.Deadline = it.Start
		it.End = ""
		it.SkipDates = nil

	case TypeOther:
		st, err := time.Parse(DateTimeLayout, strings.TrimSpace(it.Start))
		if err != nil {
			return Item{}, fmt.Errorf("other start %q: %w", it.Start, err)
		}
		it.Start = st.Format(DateTimeLayout)
		end := strings.TrimSpace(it.End)
		if end != "" {
			et, err := time.Parse(DateTimeLayout, end)
			if err != nil {
				return Item{}, fmt.Errorf("other end %q: %w", end, err)
			}
			if !et.After(st) {
				return Item{}, errors.New("other end must be after start")
			}
			it.End = et.Format(DateTimeLayout)
		} else {
			it.End = ""
		}
		it.SkipDates = nil

	default:
		return Item{}, fmt.Errorf("unsupported item type %q", it.Type)
	}

	return it, nil
}

func matchesCampusBuilding(place string, buildings []string) bool {
	for _, b := range buildings {
		b = strings.TrimSpace(b)
		if b != "" && (place == b || strings.HasPrefix(place, b)) {
			return true
		}
	}
	return false
}

// ValidateAndNormalizeSettings validates and normalizes Settings at an external input boundary.
func ValidateAndNormalizeSettings(s Settings) (Settings, error) {
	s.TermStart = strings.TrimSpace(s.TermStart)
	if s.TermStart != "" {
		d, err := time.Parse(DateLayout, s.TermStart)
		if err != nil {
			return Settings{}, fmt.Errorf("invalid termStart %q: %w", s.TermStart, err)
		}
		s.TermStart = d.Format(DateLayout)
	}
	s.TermName = strings.TrimSpace(s.TermName)
	s.DefaultOrigin = strings.TrimSpace(s.DefaultOrigin)

	seen := make(map[string]bool, len(s.CampusBuildings))
	clean := make([]string, 0, len(s.CampusBuildings))
	for _, b := range s.CampusBuildings {
		b = strings.TrimSpace(b)
		if b != "" && !seen[b] {
			seen[b] = true
			clean = append(clean, b)
		}
	}
	s.CampusBuildings = clean
	if s.TS == nil {
		s.TS = map[string]int64{}
	}
	return s, nil
}

// CourseLabel resolves the display name of a task's courseId, returning "（课程已删）" if dangling.
func CourseLabel(courseID string, items []Item) string {
	if courseID == "" {
		return ""
	}
	for _, it := range items {
		if it.Deleted || it.Type != TypeCourse {
			continue
		}
		if it.Meta.CourseID == courseID || it.ID == courseID {
			return it.Title
		}
	}
	return "（课程已删）"
}
