package kotlin

import (
	"context"
	"errors"

	"github.com/egoist/mygo"

	"today/shared"
)

// PluginID matches mobile.id in mygo-plugin.json.
const PluginID = "today_bridge"

// PingResult holds the response from TodayBridgePlugin's ping probe.
type PingResult struct {
	Platform      string `json:"platform"`
	SDKInt        int    `json:"sdkInt"`
	CanExactAlarm bool   `json:"canExactAlarm"`
}

// Available reports whether the Android plugin bridge is active on this platform.
func Available() bool {
	return mygo.Native(PluginID).Available()
}

// Ping invokes the Android Kotlin bridge probe.
func Ping(ctx context.Context) (PingResult, error) {
	if !Available() {
		return PingResult{}, errors.ErrUnsupported
	}
	var res PingResult
	err := mygo.Native(PluginID).Call(ctx, "ping", nil, &res)
	return res, err
}

// RequestNotificationPermission requests POST_NOTIFICATIONS on Android 13+ when active.
func RequestNotificationPermission(ctx context.Context) (bool, error) {
	if !Available() {
		return false, errors.ErrUnsupported
	}
	var res struct {
		Granted bool `json:"granted"`
	}
	if err := mygo.Native(PluginID).Call(ctx, "requestNotificationPermission", nil, &res); err != nil {
		return false, err
	}
	return res.Granted, nil
}

// SyncAlarms replaces all persisted Android exact alarms with the provided reminder list.
func SyncAlarms(ctx context.Context, enabled bool, reminders []shared.Reminder) error {
	if !Available() {
		return errors.ErrUnsupported
	}
	if reminders == nil {
		reminders = []shared.Reminder{}
	}
	return mygo.Native(PluginID).Call(ctx, "syncAlarms", map[string]any{
		"enabled":   enabled,
		"reminders": reminders,
	}, nil)
}

// NotifyNow displays an immediate Android notification for an urgent alert.
func NotifyNow(ctx context.Context, r shared.Reminder) error {
	if !Available() {
		return errors.ErrUnsupported
	}
	return mygo.Native(PluginID).Call(ctx, "notifyNow", map[string]any{
		"id":    r.ID,
		"title": r.Title,
		"body":  r.Body,
	}, nil)
}
