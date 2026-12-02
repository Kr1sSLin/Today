package main

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"log"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"today/app/kotlin"
	"today/shared"
)

func buildTrayIconPNG() []byte {
	const size = 32
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	fg := color.NRGBA{R: 0, G: 0, B: 0, A: 255}
	for y := 4; y < size-4; y++ {
		for x := 4; x < size-4; x++ {
			border := x <= 6 || x >= size-7 || y <= 9 || y >= size-7
			dot := x >= 13 && x <= 18 && y >= 15 && y <= 20
			if border || dot {
				img.SetNRGBA(x, y, fg)
			}
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func openAppStore(ctx context.Context) (*LocalStore, error) {
	dbPath, err := DefaultDBPath()
	if err != nil {
		return nil, err
	}
	return OpenLocalStore(ctx, dbPath, mygoSecretStore{})
}

func main() {
	RegisterBackgroundSync(func(ctx context.Context) error {
		store, err := openAppStore(ctx)
		if err != nil {
			return err
		}
		defer func() { _ = store.Close() }()

		if _, err := store.Sync(ctx, nil); err != nil {
			return err
		}
		notifier := NewNotifier(store, nil, false)
		return notifier.Refresh(ctx)
	})

	mygo.App.WhenReady(func() {
		if err := registerFonts(); err != nil {
			log.Printf("register font %s: %v", cjkFontFamily, err)
		}

		ctx := context.Background()
		store, err := openAppStore(ctx)
		if err != nil {
			log.Fatalf("open local store: %v", err)
		}
		if srv := strings.TrimSpace(os.Getenv("TODAY_SERVER")); srv != "" {
			prefs := store.Prefs(ctx)
			if prefs.ServerURL == "" {
				prefs.ServerURL = srv
				_ = store.SavePrefs(ctx, prefs)
			}
		}

		notifier := NewNotifier(store, nil, !kotlin.Available())
		app := newTodayApp(store, notifier, time.Now)

		win := mygo.NewWindow(mygo.WindowOptions{
			Title:    shared.AppName,
			StateKey: "main",
			Width:    480,
			Height:   760,
			Content:  ui.View(app.view),
		})
		app.win = win

		var trayReady atomic.Bool
		var quitting atomic.Bool

		if !kotlin.Available() {
			menu := mygo.NewMenu([]*mygo.MenuItem{
				{
					Label: "打开今天",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						win.Show()
						win.Focus()
					},
				},
				mygo.Separator(),
				{
					Label: "退出",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						quitting.Store(true)
						notifier.Stop()
						mygo.App.Quit()
					},
				},
			})
			if _, err := mygo.NewTray(mygo.TrayOptions{
				ID:             "today-tray",
				Icon:           buildTrayIconPNG(),
				IconIsTemplate: true,
				Title:          shared.AppName,
				ToolTip:        shared.AppName,
				Menu:           menu,
			}); err == nil {
				trayReady.Store(true)
			}
		}

		win.OnClose(func(e *mygo.CloseEvent) {
			if trayReady.Load() && !quitting.Load() {
				e.PreventDefault()
				win.Hide()
			}
		})

		mygo.Power.OnResume(func() {
			go func() {
				_ = notifier.Refresh(context.Background())
			}()
		})

		mygo.App.OnWillQuit(func(_ *mygo.QuitEvent) {
			notifier.Stop()
			_ = store.Close()
		})

		if kotlin.Available() {
			go func() {
				_, _ = kotlin.RequestNotificationPermission(context.Background())
				_ = ScheduleBackgroundSync(context.Background())
			}()
		}

		_ = notifier.Refresh(ctx)
		if store.Prefs(ctx).ServerURL != "" && store.Token() != "" {
			app.triggerSyncAsync()
		}

		// Foreground 1-minute sync loop (PRD §5.3).
		go func() {
			ticker := time.NewTicker(time.Minute)
			defer ticker.Stop()
			for range ticker.C {
				p := store.Prefs(context.Background())
				if p.ServerURL != "" && store.Token() != "" {
					_ = app.syncOnce(context.Background())
				}
			}
		}()
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
