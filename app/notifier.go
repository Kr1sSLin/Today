package main

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/background"

	"today/app/kotlin"
	"today/shared"
)

// NotificationBackend abstracts platform scheduling and immediate notification delivery.
type NotificationBackend interface {
	ScheduleAll(ctx context.Context, enabled bool, reminders []shared.Reminder) error
	ShowNow(ctx context.Context, r shared.Reminder) error
}

type androidBackend struct{}

func (androidBackend) ScheduleAll(ctx context.Context, enabled bool, reminders []shared.Reminder) error {
	return kotlin.SyncAlarms(ctx, enabled, reminders)
}

func (androidBackend) ShowNow(ctx context.Context, r shared.Reminder) error {
	return kotlin.NotifyNow(ctx, r)
}

type desktopBackend struct{}

func (desktopBackend) ScheduleAll(_ context.Context, _ bool, _ []shared.Reminder) error {
	return nil
}

func (desktopBackend) ShowNow(_ context.Context, r shared.Reminder) error {
	return mygo.NewNotification(mygo.NotificationOptions{
		ID:    r.ID,
		Title: r.Title,
		Body:  r.Body,
	}).Show()
}

// Notifier coordinates local scheduled alarms, desktop timers, and same-day conflict alerts.
type Notifier struct {
	store           *LocalStore
	backend         NotificationBackend
	useDesktopTimer bool
	nowFn           func() time.Time

	mu      sync.Mutex
	timer   *time.Timer
	gen     uint64
	stopped bool
}

// NewNotifier creates a platform-appropriate Notifier (Android exact alarms vs desktop time.Timer).
func NewNotifier(store *LocalStore, backend NotificationBackend, useDesktopTimer bool) *Notifier {
	if backend == nil {
		if kotlin.Available() {
			backend = androidBackend{}
			useDesktopTimer = false
		} else {
			backend = desktopBackend{}
			useDesktopTimer = true
		}
	}
	return &Notifier{
		store:           store,
		backend:         backend,
		useDesktopTimer: useDesktopTimer,
		nowFn:           store.nowFn,
	}
}

// Stop permanently stops the notifier and cancels any active desktop reminder timer.
func (n *Notifier) Stop() {
	n.mu.Lock()
	n.stopped = true
	n.stopTimerLocked()
	n.mu.Unlock()
}

func (n *Notifier) stopTimerLocked() {
	n.gen++
	if n.timer != nil {
		n.timer.Stop()
		n.timer = nil
	}
}

// Refresh reconciles scheduled reminders, triggers immediate same-day conflict alerts, and arms desktop timers.
func (n *Notifier) Refresh(ctx context.Context) error {
	n.mu.Lock()
	stopped := n.stopped
	n.mu.Unlock()
	if stopped {
		return nil
	}

	prefs := n.store.Prefs(ctx)
	if !prefs.NotifyEnabled {
		n.mu.Lock()
		n.stopTimerLocked()
		n.mu.Unlock()
		return n.backend.ScheduleAll(ctx, false, nil)
	}

	now := n.nowFn()
	nowMs := now.UnixMilli()
	items := n.store.Items(ctx)
	settings := n.store.Settings(ctx)
	fired := n.store.FiredIDs(ctx)

	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	horizon := now.Add(14 * 24 * time.Hour)
	allOccs := shared.ExpandOccurrences(items, settings, todayStart.Add(-24*time.Hour), horizon)
	allConflicts := shared.DetectConflicts(allOccs, settings.CampusCoord, n.store)

	for _, alert := range shared.BuildSameDayConflictAlerts(allConflicts, now, fired) {
		if err := n.backend.ShowNow(ctx, alert); err == nil {
			_ = n.store.MarkReminderFired(ctx, alert.ID, nowMs)
			fired[alert.ID] = true
		}
	}

	merged := mergeReminderLists(
		n.store.Reminders(ctx),
		shared.BuildReminders(allOccs, allConflicts, now, horizon),
	)

	if err := n.backend.ScheduleAll(ctx, true, merged); err != nil {
		return err
	}
	if n.useDesktopTimer {
		n.reconcileDesktopTimers(ctx, merged, fired)
	}
	return nil
}

func mergeReminderLists(server, local []shared.Reminder) []shared.Reminder {
	byID := make(map[string]shared.Reminder, len(server)+len(local))
	for _, r := range server {
		byID[r.ID] = r
	}
	for _, r := range local {
		byID[r.ID] = r
	}
	out := make([]shared.Reminder, 0, len(byID))
	for _, r := range byID {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].TriggerAt != out[j].TriggerAt {
			return out[i].TriggerAt < out[j].TriggerAt
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func (n *Notifier) reconcileDesktopTimers(ctx context.Context, reminders []shared.Reminder, fired map[string]bool) {
	nowMs := n.nowFn().UnixMilli()
	var nextDelay time.Duration
	hasNext := false

	for _, r := range reminders {
		if fired[r.ID] {
			continue
		}
		if r.TriggerAt <= nowMs {
			if shared.ShouldFireDesktopReminder(r, nowMs) {
				if err := n.backend.ShowNow(ctx, r); err == nil {
					_ = n.store.MarkReminderFired(ctx, r.ID, nowMs)
					fired[r.ID] = true
				}
			} else {
				// Stale > 30 minutes after sleep/wake: discard without firing (PRD §4.5).
				_ = n.store.MarkReminderFired(ctx, r.ID, nowMs)
				fired[r.ID] = true
			}
			continue
		}
		delay := time.Duration(r.TriggerAt-nowMs) * time.Millisecond
		if !hasNext || delay < nextDelay {
			nextDelay = delay
			hasNext = true
		}
	}

	n.mu.Lock()
	n.gen++
	gen := n.gen
	if n.timer != nil {
		n.timer.Stop()
		n.timer = nil
	}
	if hasNext && !n.stopped {
		n.timer = time.AfterFunc(nextDelay, func() {
			n.mu.Lock()
			active := !n.stopped && n.gen == gen
			n.mu.Unlock()
			if active {
				_ = n.Refresh(context.Background())
			}
		})
	}
	n.mu.Unlock()
}

// RegisterBackgroundSync registers the 15-minute WorkManager sync handler before mygo.App.Run.
func RegisterBackgroundSync(fn func(context.Context) error) {
	background.Handle("sync", fn)
}

// ScheduleBackgroundSync schedules periodic background sync on Android (no-op on desktop).
func ScheduleBackgroundSync(ctx context.Context) error {
	return background.Schedule(ctx, "sync", background.Options{
		Every:   15 * time.Minute,
		Network: true,
	})
}
