package shared

import (
	"fmt"
	"sort"
	"time"
)

// DesktopReminderMaxLateMs discards desktop reminders delayed beyond 30 minutes after sleep/wake.
const DesktopReminderMaxLateMs int64 = 30 * 60 * 1000

// ReminderKind identifies the notification type scheduled on clients.
type ReminderKind string

const (
	ReminderCourse30m ReminderKind = "cls_30m"
	ReminderCourse10m ReminderKind = "cls_10m"
	ReminderTaskD1    ReminderKind = "task_24h"
	ReminderConflict  ReminderKind = "conflict"
)

// Reminder describes a scheduled or immediate client notification.
type Reminder struct {
	ID        string       `json:"id"`
	Kind      ReminderKind `json:"kind"`
	TriggerAt int64        `json:"triggerAt"`
	EventAt   int64        `json:"eventAt"`
	Title     string       `json:"title"`
	Body      string       `json:"body"`
}

// BuildReminders builds scheduled reminders whose TriggerAt falls in [now, ...] for events in (now, horizon).
func BuildReminders(occs []Occurrence, conflicts []Conflict, now, horizon time.Time) []Reminder {
	var out []Reminder
	for _, occ := range occs {
		if !occ.Start.After(now) || !occ.Start.Before(horizon) {
			continue
		}
		switch occ.Type {
		case TypeCourse:
			t30 := occ.Start.Add(-30 * time.Minute)
			if !t30.Before(now) {
				out = append(out, Reminder{
					ID:        fmt.Sprintf("%s:%s", ReminderCourse30m, occ.OccurrenceKey),
					Kind:      ReminderCourse30m,
					TriggerAt: t30.UnixMilli(),
					EventAt:   occ.Start.UnixMilli(),
					Title:     fmt.Sprintf("30 分钟后上课：%s", occ.Title),
					Body:      formatCourseReminderBody(occ),
				})
			}
			t10 := occ.Start.Add(-10 * time.Minute)
			if !t10.Before(now) {
				out = append(out, Reminder{
					ID:        fmt.Sprintf("%s:%s", ReminderCourse10m, occ.OccurrenceKey),
					Kind:      ReminderCourse10m,
					TriggerAt: t10.UnixMilli(),
					EventAt:   occ.Start.UnixMilli(),
					Title:     fmt.Sprintf("10 分钟后上课：%s", occ.Title),
					Body:      formatCourseReminderBody(occ),
				})
			}
		case TypeTask:
			t24 := occ.Start.Add(-24 * time.Hour)
			if !t24.Before(now) {
				out = append(out, Reminder{
					ID:        fmt.Sprintf("%s:%s", ReminderTaskD1, occ.OccurrenceKey),
					Kind:      ReminderTaskD1,
					TriggerAt: t24.UnixMilli(),
					EventAt:   occ.Start.UnixMilli(),
					Title:     fmt.Sprintf("作业明天截止：%s", occ.Title),
					Body:      fmt.Sprintf("截止时间 %s", occ.Start.Format("01-02 15:04")),
				})
			}
		}
	}

	loc := now.Location()
	for _, c := range conflicts {
		if !c.B.Start.After(now) || !c.B.Start.Before(horizon) {
			continue
		}
		bLocal := c.B.Start.In(loc)
		prevEvening := time.Date(bLocal.Year(), bLocal.Month(), bLocal.Day()-1, 20, 0, 0, 0, loc)
		if !prevEvening.Before(now) {
			out = append(out, Reminder{
				ID:        c.ID(),
				Kind:      ReminderConflict,
				TriggerAt: prevEvening.UnixMilli(),
				EventAt:   c.B.Start.UnixMilli(),
				Title:     "明天排不开",
				Body:      FormatConflict(c),
			})
		}
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].TriggerAt != out[j].TriggerAt {
			return out[i].TriggerAt < out[j].TriggerAt
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func formatCourseReminderBody(occ Occurrence) string {
	if occ.Place != "" {
		return fmt.Sprintf("%s · %s", occ.Start.Format(ClockLayout), occ.Place)
	}
	return occ.Start.Format(ClockLayout)
}

// BuildSameDayConflictAlerts emits immediate alerts for unnotified conflicts occurring later today after last night's 20:00 passed.
func BuildSameDayConflictAlerts(conflicts []Conflict, now time.Time, notifiedIDs map[string]bool) []Reminder {
	loc := now.Location()
	y, m, d := now.Date()
	nowMs := now.UnixMilli()

	var out []Reminder
	for _, c := range conflicts {
		if !c.B.Start.After(now) {
			continue
		}
		by, bm, bd := c.B.Start.In(loc).Date()
		if by != y || bm != m || bd != d {
			continue
		}
		id := c.ID()
		if notifiedIDs[id] {
			continue
		}
		out = append(out, Reminder{
			ID:        id,
			Kind:      ReminderConflict,
			TriggerAt: nowMs,
			EventAt:   c.B.Start.UnixMilli(),
			Title:     "今天新增排不开",
			Body:      FormatConflict(c),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].ID < out[j].ID
	})
	return out
}

// ShouldFireDesktopReminder reports whether a desktop reminder is due and within the 30-minute staleness limit.
func ShouldFireDesktopReminder(r Reminder, nowMs int64) bool {
	return nowMs >= r.TriggerAt && nowMs-r.TriggerAt <= DesktopReminderMaxLateMs
}
