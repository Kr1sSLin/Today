package main

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"today/shared"
)

func setupTestApp(t *testing.T, now time.Time) (*todayApp, *LocalStore) {
	t.Helper()
	if err := registerFonts(); err != nil {
		t.Fatalf("registerFonts: %v", err)
	}
	ctx := context.Background()
	store, err := OpenLocalStore(ctx, ":memory:", &memSecretStore{})
	if err != nil {
		t.Fatalf("OpenLocalStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	store.nowFn = func() time.Time { return now }

	if err := store.SaveSettings(ctx, shared.Settings{
		TermStart:       "2026-09-07",
		TermName:        "2026 秋",
		CampusBuildings: []string{"一教", "图书馆"},
		CampusCoord:     shared.Coord{Lng: 116.310000, Lat: 39.990000},
	}); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}

	notifier := NewNotifier(store, &mockNotifyBackend{}, false)
	t.Cleanup(notifier.Stop)
	app := newTodayApp(store, notifier, func() time.Time { return now })
	return app, store
}

func TestTodayScreenConflictCardsAndHistory(t *testing.T) {
	ctx := context.Background()
	loc := time.FixedZone("UTC+8", 8*3600)
	now := time.Date(2026, 12, 1, 8, 30, 0, 0, loc) // Tuesday
	app, store := setupTestApp(t, now)

	hasCJK := slices.ContainsFunc(ui.FontFamilies(), func(f ui.FontFamily) bool {
		return f.Name == cjkFontFamily && f.Registered
	})
	if !hasCJK {
		t.Fatalf("registered font %q not found in ui.FontFamilies()", cjkFontFamily)
	}

	campus := shared.Coord{Lng: 116.310000, Lat: 39.990000}
	hospital := shared.Coord{Lng: 116.417000, Lat: 39.908000}
	if err := store.SaveRoute(ctx, hospital, campus, 35); err != nil {
		t.Fatalf("SaveRoute: %v", err)
	}

	// Cross-day item continuing into 2026-12-01
	if _, err := store.UpsertItem(ctx, shared.Item{
		Type:  shared.TypeOther,
		Title: "通宵观测",
		Start: "2026-11-30T22:00",
		End:   "2026-12-01T07:00",
		Place: "天文台",
	}); err != nil {
		t.Fatalf("UpsertItem cross-day: %v", err)
	}

	// Off-campus event + course causing tight conflict (gap 20m - travel 35m = -15m -> overlap 15m)
	if _, err := store.UpsertItem(ctx, shared.Item{
		Type:       shared.TypeOther,
		Title:      "复诊",
		Start:      "2026-12-01T09:00",
		End:        "2026-12-01T09:40",
		Place:      "北京医院",
		PlaceKind:  shared.PlaceOff,
		PlaceCoord: hospital,
	}); err != nil {
		t.Fatalf("UpsertItem other: %v", err)
	}
	cls, err := store.UpsertItem(ctx, shared.Item{
		Type:  shared.TypeCourse,
		Title: "高等数学",
		Start: "10:00",
		End:   "11:40",
		Place: "一教 101",
		Meta: shared.ItemMeta{
			DayOfWeek: 2,
			Period:    "3-4节",
			Teacher:   "李教授",
			Weeks:     shared.WeekRule{Type: shared.WeekRange, From: 1, To: 16},
		},
	})
	if err != nil {
		t.Fatalf("UpsertItem cls: %v", err)
	}

	// Task referencing deleted course
	task, err := store.UpsertItem(ctx, shared.Item{
		Type:  shared.TypeTask,
		Title: "体系结构报告",
		Start: "2026-12-01T23:59",
		Meta: shared.ItemMeta{
			CourseID:    "DELETED-COURSE",
			Steps:       []shared.TaskStep{{Text: "读论文"}, {Text: "写代码"}},
			Attachments: []string{"spec.pdf"},
		},
	})
	if err != nil {
		t.Fatalf("UpsertItem task: %v", err)
	}

	// 10-day-old single-shot item -> goes into history drawer
	if _, err := store.UpsertItem(ctx, shared.Item{
		Type:  shared.TypeOther,
		Title: "十天前讲座",
		Start: "2026-11-20T19:00",
	}); err != nil {
		t.Fatalf("UpsertItem old: %v", err)
	}

	tt := ui.NewTesterWith(app.view, 900, 1200, ui.TesterOptions{Now: now})

	for _, want := range []string{
		"排不开（1 处）",
		"「复诊」与「高等数学」重叠，差 15 分钟（路程 35 分钟）",
		"延续",
		"任课教师：李教授",
		"（课程已删）",
		"2 个步骤 / 1 个附件",
		"12-01 23:59 截止",
		"历史（1）",
	} {
		if !tt.HasText(want) {
			t.Errorf("missing text %q in %q", want, tt.Texts())
		}
	}

	// Toggle teacher visibility off in Settings
	if err := tt.Click("设置"); err != nil {
		t.Fatalf("click 设置: %v", err)
	}
	if err := tt.Click("显示任课教师"); err != nil {
		t.Fatalf("click 显示任课教师: %v", err)
	}
	if err := tt.Click("保存设置"); err != nil {
		t.Fatalf("click 保存设置: %v", err)
	}
	if err := tt.Click("今天"); err != nil {
		t.Fatalf("click 今天: %v", err)
	}
	if tt.HasText("任课教师：李教授") {
		t.Fatal("teacher should be hidden when ShowTeacher=false")
	}

	// Expand task card, check a step, move second step up, delete attachment
	if err := tt.Click("展开"); err != nil {
		t.Fatalf("click 展开: %v", err)
	}
	if err := tt.Click("完成步骤 读论文"); err != nil {
		t.Fatalf("click step checkbox: %v", err)
	}
	if err := tt.Click("上移步骤 写代码"); err != nil {
		t.Fatalf("click 上移步骤: %v", err)
	}
	if err := tt.Click("删除附件 spec.pdf"); err != nil {
		t.Fatalf("click 删除附件: %v", err)
	}

	var updatedTask shared.Item
	for _, it := range store.Items(ctx) {
		if it.ID == task.ID {
			updatedTask = it
		}
	}
	if len(updatedTask.Meta.Steps) != 2 || updatedTask.Meta.Steps[0].Text != "写代码" || !updatedTask.Meta.Steps[1].Done || len(updatedTask.Meta.Attachments) != 0 {
		t.Fatalf("unexpected task meta after edits: %+v", updatedTask.Meta)
	}

	// Skip today's course -> skipDates updated and conflict red banner disappears
	if err := tt.Click("今天停课"); err != nil {
		t.Fatalf("click 今天停课: %v", err)
	}
	if tt.HasText("排不开（1 处）") {
		t.Fatal("conflict banner should disappear after skipping today's course")
	}
	for _, it := range store.Items(ctx) {
		if it.ID == cls.ID && !slices.Equal(it.SkipDates, []string{"2026-12-01"}) {
			t.Fatalf("expected skipDates=[2026-12-01], got %v", it.SkipDates)
		}
	}

	// History drawer contains old single item, never course template
	if err := tt.Click("历史（1）"); err != nil {
		t.Fatalf("click 历史抽屉: %v", err)
	}
	if !tt.HasText("2026-11-20T19:00 · 十天前讲座") {
		t.Fatalf("missing history item in %q", tt.Texts())
	}

	// Render pixel check
	img := ui.Render(app.view, 900, 900, 1)
	pix := img.Pix
	if len(pix) < 4 {
		t.Fatal("empty rendered image")
	}
	first := [4]byte{pix[0], pix[1], pix[2], pix[3]}
	varied := false
	for i := 4; i+3 < len(pix); i += 4 {
		if pix[i] != first[0] || pix[i+1] != first[1] || pix[i+2] != first[2] || pix[i+3] != first[3] {
			varied = true
			break
		}
	}
	if !varied {
		t.Fatal("rendered image is uniform blank")
	}
}

func TestCalendarSlotClipboardAndICSImport(t *testing.T) {
	ctx := context.Background()
	loc := time.FixedZone("UTC+8", 8*3600)
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, loc) // Wednesday
	app, store := setupTestApp(t, now)

	// Existing tasks appear as dot badges on calendar slots (including 23:59 default slot)
	if _, err := store.UpsertItem(ctx, shared.Item{
		Type:  shared.TypeTask,
		Title: "交实验",
		Start: "2026-12-03T10:00",
	}); err != nil {
		t.Fatalf("UpsertItem task: %v", err)
	}
	if _, err := store.UpsertItem(ctx, shared.Item{
		Type:  shared.TypeTask,
		Title: "午夜截稿",
		Start: "2026-12-03T23:59",
	}); err != nil {
		t.Fatalf("UpsertItem 23:59 task: %v", err)
	}

	tt := ui.NewTesterWith(app.view, 1000, 1200, ui.TesterOptions{Now: now})

	// 1. Calendar week view: task shown as dot "• 交实验" & "• 午夜截稿", clicking empty slot prefills YYYY-MM-DDTHH:00
	if err := tt.Click("日历"); err != nil {
		t.Fatalf("click 日历: %v", err)
	}
	if !tt.HasText("• 交实验") {
		t.Fatalf("expected task dot badge on calendar, texts=%q", tt.Texts())
	}
	tt.Scroll(500, 500, 0, -600)
	if !tt.HasText("• 午夜截稿") {
		t.Fatalf("expected 23:59 task dot badge on calendar, texts=%q", tt.Texts())
	}
	tt.Scroll(500, 500, 0, 600)
	if err := tt.Click("新建 2026-12-03 14:00"); err != nil {
		t.Fatalf("click calendar empty slot: %v", err)
	}
	if !app.editorOpen || app.form.start != "2026-12-03T14:00" {
		t.Fatalf("expected prefilled start 2026-12-03T14:00, got open=%v start=%q", app.editorOpen, app.form.start)
	}

	// Switch to 作业: empty clipboard shows prompt without panic, partial text keeps fallback fields, full text parses all
	if err := tt.Click("作业"); err != nil {
		t.Fatalf("switch to 作业: %v", err)
	}
	if err := tt.Click("从剪贴板解析"); err != nil {
		t.Fatalf("click empty 从剪贴板解析: %v", err)
	}
	if app.form.errMsg == "" {
		t.Fatal("expected empty clipboard message")
	}
	tt.SetClipboard("随堂思考题\n1. 写一段总结")
	if err := tt.Click("从剪贴板解析"); err != nil {
		t.Fatalf("click partial 从剪贴板解析: %v", err)
	}
	if app.form.title != "随堂思考题" || len(app.form.steps) != 1 || app.form.errMsg == "" {
		t.Fatalf("unexpected partial parse fallback: %+v", app.form)
	}
	tt.SetClipboard("【作业】编译原理实验二\n下周五晚上8点前提交：\n1. 提交源码 lab2.zip")
	if err := tt.Click("从剪贴板解析"); err != nil {
		t.Fatalf("click 从剪贴板解析: %v", err)
	}
	if app.form.start != "2026-12-11T20:00" || len(app.form.steps) != 1 || len(app.form.attachments) != 1 {
		t.Fatalf("unexpected parsed task form: %+v", app.form)
	}
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("click 保存 parsed task: %v", err)
	}
	if app.editorOpen {
		t.Fatalf("editor stayed open with err=%q", app.form.errMsg)
	}

	// 2. Cross-day normalization prompt & confirm
	if err := tt.Click("今天"); err != nil {
		t.Fatalf("click 今天: %v", err)
	}
	if err := tt.Click("+ 新建"); err != nil {
		t.Fatalf("click + 新建: %v", err)
	}
	app.form.title = "夜间火车备用"
	app.form.start = "2026-12-02T22:00"
	app.form.end = "06:30"
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("first cross-day save click: %v", err)
	}
	if !app.editorOpen || app.form.end != "2026-12-03T06:30" {
		t.Fatalf("expected auto-filled next-day end and confirmation prompt, got open=%v end=%q err=%q", app.editorOpen, app.form.end, app.form.errMsg)
	}
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("second cross-day save click: %v", err)
	}
	if app.editorOpen {
		t.Fatalf("cross-day confirm save failed: %q", app.form.errMsg)
	}

	// 3. ICS import modal
	if err := tt.Click("导入 .ics"); err != nil {
		t.Fatalf("click 导入 .ics: %v", err)
	}
	app.icsText = "BEGIN:VCALENDAR\nVERSION:2.0\nBEGIN:VEVENT\nSUMMARY:操作系统\nLOCATION:图书馆 202\nDTSTART:20260909T140000\nDTEND:20260909T154000\nRRULE:FREQ=WEEKLY;COUNT=16\nEND:VEVENT\nEND:VCALENDAR"
	tt.Frame()
	if err := tt.Click("确认导入"); err != nil {
		t.Fatalf("click 确认导入: %v", err)
	}
	if app.icsOpen {
		t.Fatalf("ics modal remained open with err=%q", app.icsError)
	}

	hasOSCourse := false
	for _, it := range store.Items(ctx) {
		if it.Type == shared.TypeCourse && it.Title == "操作系统" {
			hasOSCourse = true
		}
	}
	if !hasOSCourse {
		t.Fatal("expected imported 操作系统 course in store")
	}

	// 4. Editing a campus item's place to an off-campus name with manual coords resets PlaceKind to off
	campusIt, err := store.UpsertItem(ctx, shared.Item{
		Type:  shared.TypeOther,
		Title: "校内讨论",
		Start: "2026-12-04T10:00",
		Place: "图书馆",
	})
	if err != nil || campusIt.PlaceKind != shared.PlaceCampus {
		t.Fatalf("expected campus item, got %+v err=%v", campusIt, err)
	}
	app.openEditEditor(ctx, campusIt)
	tt.Frame()
	if err := tt.Click("地点输入"); err != nil {
		t.Fatalf("click 地点输入: %v", err)
	}
	tt.Key(ui.Ctrl, ui.KeyA)
	tt.Type("朝阳大悦城")
	if app.form.placeKind != "" {
		t.Fatalf("expected placeKind reset on place edit, got %q", app.form.placeKind)
	}
	app.form.lngText = "116.518000"
	app.form.latText = "39.924000"
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("save edited off-campus item: %v", err)
	}
	for _, it := range store.Items(ctx) {
		if it.ID == campusIt.ID && (it.PlaceKind != shared.PlaceOff || it.PlaceCoord.Lng != 116.518) {
			t.Fatalf("expected PlaceOff with manual coords, got %+v", it)
		}
	}
}
