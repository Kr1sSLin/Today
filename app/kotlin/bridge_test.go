package kotlin

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"today/shared"
)

func TestBridgeDesktopUnavailable(t *testing.T) {
	if Available() {
		t.Fatal("Available() = true on desktop, want false")
	}
	ctx := context.Background()
	if _, err := Ping(ctx); !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("Ping() error = %v, want errors.ErrUnsupported", err)
	}
	if _, err := RequestNotificationPermission(ctx); !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("RequestNotificationPermission() error = %v, want errors.ErrUnsupported", err)
	}
	if err := SyncAlarms(ctx, true, []shared.Reminder{{ID: "r1"}}); !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("SyncAlarms() error = %v, want errors.ErrUnsupported", err)
	}
	if err := NotifyNow(ctx, shared.Reminder{ID: "r1", Title: "t"}); !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("NotifyNow() error = %v, want errors.ErrUnsupported", err)
	}
}

func TestPluginManifestAndKotlinSource(t *testing.T) {
	data, err := os.ReadFile("mygo-plugin.json")
	if err != nil {
		t.Fatalf("read mygo-plugin.json: %v", err)
	}
	var manifest struct {
		Mobile struct {
			ID      string `json:"id"`
			Android struct {
				Sources     []string `json:"sources"`
				Class       string   `json:"class"`
				Permissions []string `json:"permissions"`
				Application []string `json:"application"`
			} `json:"android"`
		} `json:"mobile"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatalf("parse mygo-plugin.json: %v", err)
	}
	if manifest.Mobile.ID != PluginID {
		t.Errorf("mobile.id = %q, want %q", manifest.Mobile.ID, PluginID)
	}
	if manifest.Mobile.Android.Class != "TodayBridgePlugin" {
		t.Errorf("mobile.android.class = %q, want TodayBridgePlugin", manifest.Mobile.Android.Class)
	}
	perms := manifest.Mobile.Android.Permissions
	for _, want := range []string{"USE_EXACT_ALARM", "POST_NOTIFICATIONS", "RECEIVE_BOOT_COMPLETED"} {
		if !slices.Contains(perms, want) {
			t.Errorf("permissions %v missing %q", perms, want)
		}
	}
	if slices.Contains(perms, "SCHEDULE_EXACT_ALARM") {
		t.Error("manifest must not declare both USE_EXACT_ALARM and SCHEDULE_EXACT_ALARM")
	}
	appXML := strings.Join(manifest.Mobile.Android.Application, "\n")
	for _, want := range []string{"TodayAlarmReceiver", "BOOT_COMPLETED"} {
		if !strings.Contains(appXML, want) {
			t.Errorf("application tags missing %q", want)
		}
	}

	var ktFiles []string
	for _, pat := range manifest.Mobile.Android.Sources {
		matches, err := filepath.Glob(pat)
		if err != nil {
			t.Fatalf("glob %q: %v", pat, err)
		}
		if len(matches) == 0 {
			t.Fatalf("glob %q matched no files", pat)
		}
		ktFiles = append(ktFiles, matches...)
	}

	var combined strings.Builder
	for _, f := range ktFiles {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		combined.Write(src)
		combined.WriteByte('\n')
	}
	text := combined.String()
	for _, want := range []string{
		"package dev.mygo",
		"class TodayBridgePlugin : MyGoPlugin",
		"class TodayAlarmReceiver : BroadcastReceiver()",
		"setExactAndAllowWhileIdle",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("kotlin sources missing %q", want)
		}
	}
}
