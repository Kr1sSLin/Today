package shared

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

type icsEvent struct {
	Summary     string
	Location    string
	Description string
	Start       time.Time
	End         time.Time
	RRule       string
	ExDates     []string
}

// ParseICS parses a standard RFC 5545 .ics calendar into normalized cls template items.
func ParseICS(icsText string, settings Settings, nowMs int64) ([]Item, error) {
	lines := unfoldICSLines(icsText)
	loc := time.Local

	var termMonday time.Time
	hasTermStart := false
	if settings.TermStart != "" {
		if d, err := time.ParseInLocation(DateLayout, settings.TermStart, loc); err == nil {
			termMonday = mondayOf(d)
			hasTermStart = true
		}
	}

	var events []icsEvent
	var cur *icsEvent
	for _, line := range lines {
		switch {
		case line == "BEGIN:VEVENT":
			cur = &icsEvent{}
		case line == "END:VEVENT":
			if cur != nil && cur.Summary != "" && !cur.Start.IsZero() && cur.End.After(cur.Start) {
				events = append(events, *cur)
			}
			cur = nil
		case cur != nil:
			prop, params, val, ok := splitICSProp(line)
			if !ok {
				continue
			}
			switch prop {
			case "SUMMARY":
				cur.Summary = unescapeICSText(val)
			case "LOCATION":
				cur.Location = unescapeICSText(val)
			case "DESCRIPTION":
				cur.Description = unescapeICSText(val)
			case "RRULE":
				cur.RRule = strings.ToUpper(strings.TrimSpace(val))
			case "DTSTART":
				if t, ok := parseICSTime(params, val, loc); ok {
					cur.Start = t
				}
			case "DTEND":
				if t, ok := parseICSTime(params, val, loc); ok {
					cur.End = t
				}
			case "EXDATE":
				for _, part := range strings.Split(val, ",") {
					if t, ok := parseICSTime(params, strings.TrimSpace(part), loc); ok {
						cur.ExDates = append(cur.ExDates, t.Format(DateLayout))
					}
				}
			}
		}
	}

	if len(events) == 0 {
		return nil, errors.New("未在 .ics 中找到有效课程事件")
	}

	if !hasTermStart {
		earliest := events[0].Start
		for _, ev := range events[1:] {
			if ev.Start.Before(earliest) {
				earliest = ev.Start
			}
		}
		termMonday = mondayOf(earliest)
	}

	var out []Item
	type groupKey struct {
		summary  string
		dow      int
		startClk string
		endClk   string
		place    string
	}
	groups := map[groupKey][]icsEvent{}
	var groupOrder []groupKey

	for i, ev := range events {
		if ev.RRule == "" {
			key := groupKey{
				summary:  ev.Summary,
				dow:      isoWeekday(ev.Start),
				startClk: ev.Start.Format(ClockLayout),
				endClk:   ev.End.Format(ClockLayout),
				place:    ev.Location,
			}
			if _, exists := groups[key]; !exists {
				groupOrder = append(groupOrder, key)
			}
			groups[key] = append(groups[key], ev)
			continue
		}

		items := buildItemsFromRRule(ev, termMonday, settings, nowMs+int64(i))
		out = append(out, items...)
	}

	for idx, key := range groupOrder {
		evs := groups[key]
		item, ok := buildItemFromDiscreteEvents(evs, termMonday, settings, nowMs+int64(len(events)+idx))
		if ok {
			out = append(out, item)
		}
	}

	if len(out) == 0 {
		return nil, errors.New("未能从 .ics 生成有效课程模板")
	}
	return out, nil
}

func unfoldICSLines(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	raw := strings.Split(s, "\n")
	var out []string
	for _, line := range raw {
		if len(line) > 0 && (line[0] == ' ' || line[0] == '\t') && len(out) > 0 {
			out[len(out)-1] += line[1:]
		} else {
			out = append(out, strings.TrimRight(line, " \t"))
		}
	}
	return out
}

func splitICSProp(line string) (prop string, params map[string]string, val string, ok bool) {
	colon := strings.IndexByte(line, ':')
	if colon <= 0 {
		return "", nil, "", false
	}
	head := line[:colon]
	val = line[colon+1:]
	parts := strings.Split(head, ";")
	prop = strings.ToUpper(strings.TrimSpace(parts[0]))
	params = make(map[string]string, len(parts)-1)
	for _, p := range parts[1:] {
		if eq := strings.IndexByte(p, '='); eq > 0 {
			params[strings.ToUpper(strings.TrimSpace(p[:eq]))] = strings.TrimSpace(p[eq+1:])
		}
	}
	return prop, params, val, true
}

func unescapeICSText(s string) string {
	r := strings.NewReplacer(`\,`, ",", `\;`, ";", `\n`, "\n", `\N`, "\n", `\\`, `\`)
	return strings.TrimSpace(r.Replace(s))
}

func parseICSTime(params map[string]string, val string, defaultLoc *time.Location) (time.Time, bool) {
	val = strings.TrimSpace(val)
	if val == "" {
		return time.Time{}, false
	}
	if strings.HasSuffix(val, "Z") {
		t, err := time.Parse("20060102T150405Z", val)
		if err != nil {
			return time.Time{}, false
		}
		return t.In(defaultLoc), true
	}
	loc := defaultLoc
	if tz := params["TZID"]; tz != "" {
		if loaded, err := time.LoadLocation(tz); err == nil {
			loc = loaded
		}
	}
	if t, err := time.ParseInLocation("20060102T150405", val, loc); err == nil {
		return t.In(defaultLoc), true
	}
	if t, err := time.ParseInLocation("20060102", val, loc); err == nil {
		return t.In(defaultLoc), true
	}
	return time.Time{}, false
}

func mondayOf(t time.Time) time.Time {
	d := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
	offset := isoWeekday(d) - 1
	return d.AddDate(0, 0, -offset)
}

func isoWeekday(t time.Time) int {
	w := int(t.Weekday())
	if w == 0 {
		return 7
	}
	return w
}

func weekNumber(termMonday, date time.Time) int {
	d := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, termMonday.Location())
	diffDays := int(d.Sub(termMonday) / (24 * time.Hour))
	if diffDays < 0 {
		return 0
	}
	return diffDays/7 + 1
}

func extractTeacher(desc string) string {
	for _, line := range strings.Split(desc, "\n") {
		line = strings.TrimSpace(line)
		for _, prefix := range []string{"教师：", "教师:", "老师：", "老师:", "Teacher:", "teacher:"} {
			if strings.HasPrefix(line, prefix) {
				return strings.TrimSpace(strings.TrimPrefix(line, prefix))
			}
		}
	}
	return ""
}

func buildItemsFromRRule(ev icsEvent, termMonday time.Time, settings Settings, seedMs int64) []Item {
	rules := map[string]string{}
	for _, part := range strings.Split(ev.RRule, ";") {
		if eq := strings.IndexByte(part, '='); eq > 0 {
			rules[part[:eq]] = part[eq+1:]
		}
	}
	if rules["FREQ"] != "" && rules["FREQ"] != "WEEKLY" {
		return nil
	}
	interval := 1
	if iv, err := strconv.Atoi(rules["INTERVAL"]); err == nil && iv > 0 {
		interval = iv
	}
	fromWeek := max(weekNumber(termMonday, ev.Start), 1)
	toWeek := 16
	if untilStr := rules["UNTIL"]; untilStr != "" {
		if untilT, ok := parseICSTime(nil, untilStr, ev.Start.Location()); ok {
			if w := weekNumber(termMonday, untilT); w >= fromWeek {
				toWeek = w
			}
		}
	} else if cnt, err := strconv.Atoi(rules["COUNT"]); err == nil && cnt > 0 {
		toWeek = fromWeek + (cnt-1)*interval
	}

	ruleType := WeekRange
	if interval == 2 {
		if fromWeek%2 == 1 {
			ruleType = WeekOdd
		} else {
			ruleType = WeekEven
		}
	}

	dows := []int{isoWeekday(ev.Start)}
	if byday := rules["BYDAY"]; byday != "" {
		var parsed []int
		for _, code := range strings.Split(byday, ",") {
			if d, ok := icsDayCode(code); ok {
				parsed = append(parsed, d)
			}
		}
		if len(parsed) > 0 {
			dows = parsed
		}
	}

	teacher := extractTeacher(ev.Description)
	var out []Item
	for i, dow := range dows {
		id := NewULID(time.UnixMilli(seedMs + int64(i)))
		raw := Item{
			ID:        id,
			Type:      TypeCourse,
			Title:     ev.Summary,
			Start:     ev.Start.Format(ClockLayout),
			End:       ev.End.Format(ClockLayout),
			Place:     ev.Location,
			SkipDates: slices.Clone(ev.ExDates),
			Meta: ItemMeta{
				DayOfWeek: dow,
				Teacher:   teacher,
				Weeks:     WeekRule{Type: ruleType, From: fromWeek, To: toWeek},
				CourseID:  id,
			},
			TS: map[string]int64{"_": seedMs},
		}
		if norm, err := ValidateAndNormalizeItem(raw, settings); err == nil {
			out = append(out, norm)
		}
	}
	return out
}

func icsDayCode(code string) (int, bool) {
	switch strings.TrimSpace(strings.ToUpper(code)) {
	case "MO":
		return 1, true
	case "TU":
		return 2, true
	case "WE":
		return 3, true
	case "TH":
		return 4, true
	case "FR":
		return 5, true
	case "SA":
		return 6, true
	case "SU":
		return 7, true
	default:
		return 0, false
	}
}

func buildItemFromDiscreteEvents(evs []icsEvent, termMonday time.Time, settings Settings, seedMs int64) (Item, bool) {
	weekSet := map[int]bool{}
	var weeks []int
	var exDates []string
	var teacher string

	for _, ev := range evs {
		if teacher == "" {
			teacher = extractTeacher(ev.Description)
		}
		exDates = append(exDates, ev.ExDates...)
		w := weekNumber(termMonday, ev.Start)
		if w >= 1 && !weekSet[w] {
			weekSet[w] = true
			weeks = append(weeks, w)
		}
	}
	if len(weeks) == 0 {
		return Item{}, false
	}
	slices.Sort(weeks)
	fromWeek, toWeek := weeks[0], weeks[len(weeks)-1]

	allOdd, allEven := true, true
	for _, w := range weeks {
		if w%2 == 0 {
			allOdd = false
		} else {
			allEven = false
		}
	}
	ruleType := WeekRange
	if len(weeks) > 1 {
		if allOdd {
			ruleType = WeekOdd
		} else if allEven {
			ruleType = WeekEven
		}
	}

	dow := isoWeekday(evs[0].Start)
	for w := fromWeek; w <= toWeek; w++ {
		if ruleType == WeekOdd && w%2 == 0 {
			continue
		}
		if ruleType == WeekEven && w%2 == 1 {
			continue
		}
		if !weekSet[w] {
			d := termMonday.AddDate(0, 0, (w-1)*7+(dow-1))
			exDates = append(exDates, d.Format(DateLayout))
		}
	}

	id := NewULID(time.UnixMilli(seedMs))
	raw := Item{
		ID:        id,
		Type:      TypeCourse,
		Title:     evs[0].Summary,
		Start:     evs[0].Start.Format(ClockLayout),
		End:       evs[0].End.Format(ClockLayout),
		Place:     evs[0].Location,
		SkipDates: exDates,
		Meta: ItemMeta{
			DayOfWeek: dow,
			Teacher:   teacher,
			Weeks:     WeekRule{Type: ruleType, From: fromWeek, To: toWeek},
			CourseID:  id,
		},
		TS: map[string]int64{"_": seedMs},
	}
	norm, err := ValidateAndNormalizeItem(raw, settings)
	if err != nil {
		return Item{}, false
	}
	return norm, true
}

// TaskDraft holds prefilled fields extracted from a pasted homework message.
type TaskDraft struct {
	Title       string     `json:"title"`
	Deadline    string     `json:"deadline"`
	CourseID    string     `json:"courseId"`
	Steps       []TaskStep `json:"steps"`
	Attachments []string   `json:"attachments"`
	Note        string     `json:"note"`
}

// TaskParser defines a replaceable parser interface for long homework messages.
type TaskParser interface {
	ParseTask(text string, now time.Time, courses []Item) TaskDraft
}

// RuleTaskParser implements deterministic rule-based parsing of homework announcements.
type RuleTaskParser struct{}

var (
	reAttachment = regexp.MustCompile(`[\p{Han}A-Za-z0-9._-]+\.(?:pdf|docx?|xlsx?|pptx?|zip|rar|7z|tar\.gz|txt|md|csv|png|jpe?g|go|py|ipynb)`)
	reStepLine   = regexp.MustCompile(`^\s*(?:\d+[.、)）]|[(（]\d+[)）]|[①②③④⑤⑥⑦⑧⑨⑩]|[-*•])\s*(.+)$`)
	reFullDate   = regexp.MustCompile(`(\d{4})[-/.年](\d{1,2})[-/.月](\d{1,2})日?`)
	reMonthDayCN = regexp.MustCompile(`(\d{1,2})月(\d{1,2})[日号]?`)
	reMonthDaySp = regexp.MustCompile(`(?:^|[^\d])(\d{1,2})[./-](\d{1,2})(?:[^\d]|$)`)
	reRelWeekday = regexp.MustCompile(`(下下周|下周|下星期|本周|这周|这星期|周|星期)([一二三四五六日天])`)
	reClockHM    = regexp.MustCompile(`(?:^|[^\d])(\d{1,2})[:：](\d{2})(?:[^\d]|$)`)
	reClockCN    = regexp.MustCompile(`(早上|上午|中午|下午|晚上|晚)?\s*(\d{1,2})\s*[点时]\s*(半|(\d{1,2})\s*分?)?`)
)

// ParseTask parses deadline, steps, attachments, and matching course from raw message text.
func (RuleTaskParser) ParseTask(text string, now time.Time, courses []Item) TaskDraft {
	trimmed := strings.TrimSpace(text)
	draft := TaskDraft{
		Note:        trimmed,
		CourseID:    matchCourseID(trimmed, courses),
		Attachments: extractAttachments(trimmed),
	}

	lines := strings.Split(trimmed, "\n")
	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		if m := reStepLine.FindStringSubmatch(line); len(m) == 2 {
			stepText := strings.TrimSpace(m[1])
			if stepText != "" {
				draft.Steps = append(draft.Steps, TaskStep{Text: stepText})
			}
			continue
		}
		if draft.Title == "" {
			draft.Title = cleanTaskTitle(line)
		}
	}
	if draft.Title == "" && len(draft.Steps) > 0 {
		draft.Title = truncateRunes(draft.Steps[0].Text, 32)
	}

	if d, ok := extractTaskDate(trimmed, now); ok {
		h, m := extractTaskClock(trimmed)
		draft.Deadline = fmt.Sprintf("%sT%02d:%02d", d.Format(DateLayout), h, m)
	}
	return draft
}

func matchCourseID(text string, courses []Item) string {
	bestLen := 0
	bestID := ""
	for _, c := range courses {
		if c.Deleted || c.Type != TypeCourse || c.Title == "" {
			continue
		}
		if strings.Contains(text, c.Title) && len([]rune(c.Title)) > bestLen {
			bestLen = len([]rune(c.Title))
			if c.Meta.CourseID != "" {
				bestID = c.Meta.CourseID
			} else {
				bestID = c.ID
			}
		}
	}
	return bestID
}

func extractAttachments(text string) []string {
	matches := reAttachment.FindAllString(text, -1)
	seen := make(map[string]bool, len(matches))
	var out []string
	for _, m := range matches {
		if !seen[m] {
			seen[m] = true
			out = append(out, m)
		}
	}
	return out
}

func cleanTaskTitle(line string) string {
	for _, prefix := range []string{"【作业】", "作业：", "作业:", "通知：", "通知:", "任务：", "任务:"} {
		line = strings.TrimPrefix(line, prefix)
	}
	return truncateRunes(strings.TrimSpace(line), 40)
}

func truncateRunes(s string, limit int) string {
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	return string(r[:limit])
}

func extractTaskDate(text string, now time.Time) (time.Time, bool) {
	loc := now.Location()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)

	if m := reFullDate.FindStringSubmatch(text); len(m) == 4 {
		y, _ := strconv.Atoi(m[1])
		mo, _ := strconv.Atoi(m[2])
		d, _ := strconv.Atoi(m[3])
		if dt, ok := validDate(y, mo, d, loc); ok {
			return dt, true
		}
	}
	if m := reMonthDayCN.FindStringSubmatch(text); len(m) == 3 {
		mo, _ := strconv.Atoi(m[1])
		d, _ := strconv.Atoi(m[2])
		if dt, ok := resolveMonthDay(today, mo, d, loc); ok {
			return dt, true
		}
	}
	if m := reMonthDaySp.FindStringSubmatch(text); len(m) == 3 {
		mo, _ := strconv.Atoi(m[1])
		d, _ := strconv.Atoi(m[2])
		if dt, ok := resolveMonthDay(today, mo, d, loc); ok {
			return dt, true
		}
	}

	switch {
	case strings.Contains(text, "大后天"):
		return today.AddDate(0, 0, 3), true
	case strings.Contains(text, "后天"):
		return today.AddDate(0, 0, 2), true
	case strings.Contains(text, "明天") || strings.Contains(text, "明早") || strings.Contains(text, "明晚"):
		return today.AddDate(0, 0, 1), true
	case strings.Contains(text, "今天") || strings.Contains(text, "今晚") || strings.Contains(text, "今日"):
		return today, true
	}

	if m := reRelWeekday.FindStringSubmatch(text); len(m) == 3 {
		targetDow := cnWeekday(m[2])
		if targetDow > 0 {
			thisMonday := mondayOf(today)
			switch m[1] {
			case "下下周":
				return thisMonday.AddDate(0, 0, 14+targetDow-1), true
			case "下周", "下星期":
				return thisMonday.AddDate(0, 0, 7+targetDow-1), true
			case "本周", "这周", "这星期":
				return thisMonday.AddDate(0, 0, targetDow-1), true
			default:
				diff := targetDow - isoWeekday(today)
				if diff < 0 {
					diff += 7
				}
				return today.AddDate(0, 0, diff), true
			}
		}
	}
	return time.Time{}, false
}

func validDate(year, month, day int, loc *time.Location) (time.Time, bool) {
	if month < 1 || month > 12 || day < 1 || day > 31 {
		return time.Time{}, false
	}
	t := time.Date(year, time.Month(month), day, 0, 0, 0, 0, loc)
	if t.Year() != year || int(t.Month()) != month || t.Day() != day {
		return time.Time{}, false
	}
	return t, true
}

func resolveMonthDay(today time.Time, month, day int, loc *time.Location) (time.Time, bool) {
	dt, ok := validDate(today.Year(), month, day, loc)
	if !ok {
		return time.Time{}, false
	}
	if today.Sub(dt) > 180*24*time.Hour {
		if next, ok := validDate(today.Year()+1, month, day, loc); ok {
			return next, true
		}
	}
	return dt, true
}

func cnWeekday(s string) int {
	switch s {
	case "一":
		return 1
	case "二":
		return 2
	case "三":
		return 3
	case "四":
		return 4
	case "五":
		return 5
	case "六":
		return 6
	case "日", "天":
		return 7
	default:
		return 0
	}
}

func extractTaskClock(text string) (int, int) {
	if m := reClockHM.FindStringSubmatch(text); len(m) == 3 {
		h, _ := strconv.Atoi(m[1])
		mi, _ := strconv.Atoi(m[2])
		if h >= 0 && h <= 23 && mi >= 0 && mi <= 59 {
			return h, mi
		}
	}
	if m := reClockCN.FindStringSubmatch(text); len(m) >= 3 {
		period := m[1]
		h, _ := strconv.Atoi(m[2])
		mi := 0
		if m[3] == "半" {
			mi = 30
		} else if m[4] != "" {
			mi, _ = strconv.Atoi(m[4])
		}
		if (period == "下午" || period == "晚上" || period == "晚") && h >= 1 && h <= 11 {
			h += 12
		}
		if period == "中午" && h >= 1 && h <= 10 {
			h += 12
		}
		if h >= 0 && h <= 23 && mi >= 0 && mi <= 59 {
			return h, mi
		}
	}
	return 23, 59
}
