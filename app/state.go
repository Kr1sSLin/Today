package main

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"today/shared"
)

type editorForm struct {
	editingID string
	typeIdx   int // 0=cls, 1=task, 2=other
	title     string
	start     string
	end       string
	place     string
	note      string

	placeKind  shared.PlaceKind
	placeCoord shared.Coord
	lngText    string
	latText    string

	dayOfWeekIdx int
	period       string
	teacher      string
	weekRuleIdx  int // 0=range, 1=odd, 2=even
	weekFrom     string
	weekTo       string
	courseLabel  string
	courseOpts   []string // parallel courseIDs ("", ...)
	courseLabels []string

	steps         []shared.TaskStep
	newStepText   string
	attachments   []string
	newAttachText string

	placeCandidates []shared.PlaceCandidate
	errMsg          string
}

type settingsDraft struct {
	serverURL     string
	tokenInput    string
	notifyEnabled bool
	showTeacher   bool
	termName      string
	termStart     string
	buildingsText string
	campusLng     string
	campusLat     string
	originName    string
	originLng     string
	originLat     string
	statusMsg     string
}

type todayApp struct {
	win        *mygo.Window
	store      *LocalStore
	notifier   *Notifier
	parser     shared.TaskParser
	httpClient *http.Client
	nowFn      func() time.Time

	tab           int // 0=今天, 1=日历, 2=设置
	calAnchor     time.Time
	recentOpen    bool
	historyOpen   bool
	expandedTasks  map[string]bool
	taskNewStep    map[string]string
	taskNewAttach  map[string]string
	taskEditStep   map[string]int
	taskEditText   map[string]string
	taskEditAttIdx map[string]int
	taskEditAttTxt map[string]string
	syncStatus     string

	editorOpen bool
	form       editorForm

	icsOpen  bool
	icsText  string
	icsError string

	settings settingsDraft
}

func newTodayApp(store *LocalStore, notifier *Notifier, nowFn func() time.Time) *todayApp {
	if nowFn == nil {
		nowFn = time.Now
	}
	a := &todayApp{
		store:         store,
		notifier:      notifier,
		parser:        shared.RuleTaskParser{},
		httpClient:    &http.Client{Timeout: 10 * time.Second},
		nowFn:         nowFn,
		calAnchor:      nowFn(),
		expandedTasks:  map[string]bool{},
		taskNewStep:    map[string]string{},
		taskNewAttach:  map[string]string{},
		taskEditStep:   map[string]int{},
		taskEditText:   map[string]string{},
		taskEditAttIdx: map[string]int{},
		taskEditAttTxt: map[string]string{},
		syncStatus:     "就绪",
	}
	a.reloadSettingsDraft(context.Background())
	return a
}

func (a *todayApp) reloadSettingsDraft(ctx context.Context) {
	prefs := a.store.Prefs(ctx)
	s := a.store.Settings(ctx)
	a.settings = settingsDraft{
		serverURL:     prefs.ServerURL,
		notifyEnabled: prefs.NotifyEnabled,
		showTeacher:   prefs.ShowTeacher,
		termName:      s.TermName,
		termStart:     s.TermStart,
		buildingsText: strings.Join(s.CampusBuildings, ", "),
		campusLng:     formatCoordVal(s.CampusCoord.Lng),
		campusLat:     formatCoordVal(s.CampusCoord.Lat),
		originName:    s.DefaultOrigin,
		originLng:     formatCoordVal(s.DefaultOriginCoord.Lng),
		originLat:     formatCoordVal(s.DefaultOriginCoord.Lat),
	}
}

func formatCoordVal(v float64) string {
	if v == 0 {
		return ""
	}
	return fmt.Sprintf("%.6f", v)
}

func (a *todayApp) refreshUI(fn func()) {
	if a.win != nil {
		a.win.Update(fn)
		return
	}
	fn()
}

func (a *todayApp) openNewEditor(ctx context.Context, typ shared.ItemType, defaultStart string) {
	items := a.store.Items(ctx)
	now := a.nowFn()
	if defaultStart == "" {
		switch typ {
		case shared.TypeCourse:
			defaultStart = "08:00"
		case shared.TypeTask:
			defaultStart = now.Add(24*time.Hour).Format(shared.DateLayout) + "T23:59"
		default:
			defaultStart = now.Format(shared.DateTimeLayout)
		}
	}
	defaultEnd := ""
	if typ == shared.TypeCourse {
		defaultEnd = "09:40"
	}

	courseOpts, courseLabels := buildCourseOptions(items)
	dow := int(now.Weekday()) - 1
	if dow < 0 {
		dow = 6
	}
	a.form = editorForm{
		typeIdx:      itemTypeToIdx(typ),
		start:        defaultStart,
		end:          defaultEnd,
		dayOfWeekIdx: dow,
		weekFrom:     "1",
		weekTo:       "16",
		courseLabel:  courseLabels[0],
		courseOpts:   courseOpts,
		courseLabels: courseLabels,
	}
	a.editorOpen = true
}

func (a *todayApp) openEditEditor(ctx context.Context, it shared.Item) {
	items := a.store.Items(ctx)
	courseOpts, courseLabels := buildCourseOptions(items)
	courseLabel := courseLabels[0]
	for i, id := range courseOpts {
		if id != "" && id == it.Meta.CourseID {
			courseLabel = courseLabels[i]
			break
		}
	}
	weekRuleIdx := 0
	switch it.Meta.Weeks.Type {
	case shared.WeekOdd:
		weekRuleIdx = 1
	case shared.WeekEven:
		weekRuleIdx = 2
	}
	dowIdx := max(it.Meta.DayOfWeek-1, 0)
	from := it.Meta.Weeks.From
	if from == 0 {
		from = 1
	}
	to := it.Meta.Weeks.To
	if to == 0 {
		to = 16
	}
	a.form = editorForm{
		editingID:    it.ID,
		typeIdx:      itemTypeToIdx(it.Type),
		title:        it.Title,
		start:        it.Start,
		end:          it.End,
		place:        it.Place,
		note:         it.Note,
		placeKind:    it.PlaceKind,
		placeCoord:   it.PlaceCoord,
		lngText:      formatCoordVal(it.PlaceCoord.Lng),
		latText:      formatCoordVal(it.PlaceCoord.Lat),
		dayOfWeekIdx: dowIdx,
		period:       it.Meta.Period,
		teacher:      it.Meta.Teacher,
		weekRuleIdx:  weekRuleIdx,
		weekFrom:     strconv.Itoa(from),
		weekTo:       strconv.Itoa(to),
		courseLabel:  courseLabel,
		courseOpts:   courseOpts,
		courseLabels: courseLabels,
		steps:        slices.Clone(it.Meta.Steps),
		attachments:  slices.Clone(it.Meta.Attachments),
	}
	a.editorOpen = true
}

func (a *todayApp) onFormTypeChanged() {
	typ := idxToItemType(a.form.typeIdx)
	anchorDate := a.calAnchor.Format(shared.DateLayout)
	switch typ {
	case shared.TypeCourse:
		if _, after, ok := strings.Cut(a.form.start, "T"); ok {
			a.form.start = after
		}
		if a.form.end == "" {
			if st, err := time.Parse(shared.ClockLayout, a.form.start); err == nil {
				a.form.end = st.Add(100 * time.Minute).Format(shared.ClockLayout)
			} else {
				a.form.end = "09:40"
			}
		} else if _, after, ok := strings.Cut(a.form.end, "T"); ok {
			a.form.end = after
		}
	case shared.TypeTask:
		if !strings.Contains(a.form.start, "T") {
			clk := a.form.start
			if clk == "" {
				clk = "23:59"
			}
			a.form.start = anchorDate + "T" + clk
		}
		a.form.end = ""
	case shared.TypeOther:
		if !strings.Contains(a.form.start, "T") {
			clk := a.form.start
			if clk == "" {
				clk = "09:00"
			}
			a.form.start = anchorDate + "T" + clk
		}
	}
	a.form.errMsg = ""
}

func buildCourseOptions(items []shared.Item) ([]string, []string) {
	opts := []string{""}
	labels := []string{"（无归属课程）"}
	for _, it := range items {
		if it.Deleted || it.Type != shared.TypeCourse {
			continue
		}
		cid := it.Meta.CourseID
		if cid == "" {
			cid = it.ID
		}
		opts = append(opts, cid)
		labels = append(labels, it.Title)
	}
	return opts, labels
}

func itemTypeToIdx(t shared.ItemType) int {
	switch t {
	case shared.TypeCourse:
		return 0
	case shared.TypeTask:
		return 1
	default:
		return 2
	}
}

func idxToItemType(idx int) shared.ItemType {
	switch idx {
	case 0:
		return shared.TypeCourse
	case 1:
		return shared.TypeTask
	default:
		return shared.TypeOther
	}
}

func (a *todayApp) parseTaskFromClipboard(ctx context.Context, raw string) {
	if strings.TrimSpace(raw) == "" {
		a.form.errMsg = "剪贴板为空，请先复制通知或作业文本"
		return
	}
	draft := a.parser.ParseTask(raw, a.nowFn(), a.store.Items(ctx))
	if draft.Title != "" {
		a.form.title = draft.Title
	}
	if draft.Deadline != "" {
		a.form.start = draft.Deadline
	}
	if draft.CourseID != "" {
		for i, cid := range a.form.courseOpts {
			if cid == draft.CourseID {
				a.form.courseLabel = a.form.courseLabels[i]
				break
			}
		}
	}
	if len(draft.Steps) > 0 {
		a.form.steps = draft.Steps
	}
	if len(draft.Attachments) > 0 {
		a.form.attachments = draft.Attachments
	}
	if draft.Note != "" {
		a.form.note = draft.Note
	}
	if draft.Deadline == "" {
		a.form.errMsg = "未识别出截止日期，已保留其他识别字段供补充"
	} else {
		a.form.errMsg = ""
	}
}

func (a *todayApp) saveEditor(ctx context.Context) bool {
	typ := idxToItemType(a.form.typeIdx)
	item := shared.Item{
		ID:    a.form.editingID,
		Type:  typ,
		Title: a.form.title,
		Start: a.form.start,
		End:   a.form.end,
		Place: a.form.place,
		Note:  a.form.note,
	}

	switch typ {
	case shared.TypeCourse:
		from, err1 := strconv.Atoi(strings.TrimSpace(a.form.weekFrom))
		to, err2 := strconv.Atoi(strings.TrimSpace(a.form.weekTo))
		if err1 != nil {
			from = 1
		}
		if err2 != nil {
			to = 16
		}
		ruleType := shared.WeekRange
		switch a.form.weekRuleIdx {
		case 1:
			ruleType = shared.WeekOdd
		case 2:
			ruleType = shared.WeekEven
		}
		cid := a.form.editingID
		if cid == "" {
			cid = shared.NewULID(a.nowFn())
			item.ID = cid
		}
		item.Meta = shared.ItemMeta{
			DayOfWeek: a.form.dayOfWeekIdx + 1,
			Period:    strings.TrimSpace(a.form.period),
			Teacher:   strings.TrimSpace(a.form.teacher),
			Weeks:     shared.WeekRule{Type: ruleType, From: from, To: to},
			CourseID:  cid,
		}
		if a.form.editingID != "" {
			for _, old := range a.store.Items(ctx) {
				if old.ID == a.form.editingID {
					item.SkipDates = slices.Clone(old.SkipDates)
					if old.Meta.CourseID != "" {
						item.Meta.CourseID = old.Meta.CourseID
					}
					break
				}
			}
		}

	case shared.TypeTask:
		var cid string
		for i, label := range a.form.courseLabels {
			if label == a.form.courseLabel && i < len(a.form.courseOpts) {
				cid = a.form.courseOpts[i]
				break
			}
		}
		item.Meta = shared.ItemMeta{
			CourseID:    cid,
			Deadline:    a.form.start,
			Steps:       slices.Clone(a.form.steps),
			Attachments: slices.Clone(a.form.attachments),
		}

	case shared.TypeOther:
		rawEnd := strings.TrimSpace(a.form.end)
		normEnd, crossedDay, err := shared.NormalizeCrossDayEnd(a.form.start, rawEnd)
		if err != nil {
			a.form.errMsg = err.Error()
			return false
		}
		if crossedDay && normEnd != rawEnd {
			a.form.end = normEnd
			a.form.errMsg = "结束时刻早于开始时刻，已自动补为次日（" + normEnd + "），请再次点击保存确认跨天"
			return false
		}
		item.End = normEnd
		coord, err := parseCoordInputs(a.form.lngText, a.form.latText)
		if err != nil {
			a.form.errMsg = err.Error()
			return false
		}
		item.PlaceCoord = coord
		if a.form.placeKind != "" {
			item.PlaceKind = a.form.placeKind
		}
	}

	if _, err := a.store.UpsertItem(ctx, item); err != nil {
		a.form.errMsg = err.Error()
		return false
	}
	a.editorOpen = false
	a.form.errMsg = ""
	_ = a.notifier.Refresh(ctx)
	return true
}

func parseCoordInputs(lngStr, latStr string) (shared.Coord, error) {
	lngStr = strings.TrimSpace(lngStr)
	latStr = strings.TrimSpace(latStr)
	if lngStr == "" && latStr == "" {
		return shared.Coord{}, nil
	}
	lng, err1 := strconv.ParseFloat(lngStr, 64)
	lat, err2 := strconv.ParseFloat(latStr, 64)
	if err1 != nil || err2 != nil {
		return shared.Coord{}, fmt.Errorf("坐标格式应为 BD-09 数字经纬度")
	}
	return shared.Coord{Lng: lng, Lat: lat}, nil
}

func (a *todayApp) deleteItem(ctx context.Context, id string) {
	if err := a.store.DeleteItem(ctx, id); err == nil {
		_ = a.notifier.Refresh(ctx)
	}
}

func (a *todayApp) toggleSkipDate(ctx context.Context, id, dateStr string, skip bool) {
	if err := a.store.ToggleSkipDate(ctx, id, dateStr, skip); err == nil {
		_ = a.notifier.Refresh(ctx)
	}
}

func (a *todayApp) updateTaskMeta(ctx context.Context, id string, mutate func(meta *shared.ItemMeta)) {
	for _, it := range a.store.Items(ctx) {
		if it.ID == id && it.Type == shared.TypeTask {
			mutate(&it.Meta)
			if _, err := a.store.UpsertItem(ctx, it); err == nil {
				_ = a.notifier.Refresh(ctx)
			}
			return
		}
	}
}

func (a *todayApp) importICS(ctx context.Context, raw string) bool {
	settings := a.store.Settings(ctx)
	items, err := shared.ParseICS(raw, settings, a.nowFn().UnixMilli())
	if err != nil {
		a.icsError = err.Error()
		return false
	}
	for _, it := range items {
		if _, err := a.store.UpsertItem(ctx, it); err != nil {
			a.icsError = err.Error()
			return false
		}
	}
	a.icsOpen = false
	a.icsText = ""
	a.icsError = ""
	_ = a.notifier.Refresh(ctx)
	return true
}

func (a *todayApp) saveSettingsForm(ctx context.Context) bool {
	campusCoord, err := parseCoordInputs(a.settings.campusLng, a.settings.campusLat)
	if err != nil {
		a.settings.statusMsg = "校区" + err.Error()
		return false
	}
	originCoord, err := parseCoordInputs(a.settings.originLng, a.settings.originLat)
	if err != nil {
		a.settings.statusMsg = "起点" + err.Error()
		return false
	}

	var buildings []string
	for _, part := range strings.FieldsFunc(a.settings.buildingsText, func(r rune) bool {
		return r == ',' || r == '，' || r == '\n'
	}) {
		if b := strings.TrimSpace(part); b != "" {
			buildings = append(buildings, b)
		}
	}

	if err := a.store.SavePrefs(ctx, AppPrefs{
		ServerURL:     a.settings.serverURL,
		NotifyEnabled: a.settings.notifyEnabled,
		ShowTeacher:   a.settings.showTeacher,
	}); err != nil {
		a.settings.statusMsg = err.Error()
		return false
	}
	if tok := strings.TrimSpace(a.settings.tokenInput); tok != "" {
		if err := a.store.SaveToken(tok); err != nil {
			a.settings.statusMsg = "保存令牌失败：" + err.Error()
			return false
		}
		a.settings.tokenInput = ""
	}
	if err := a.store.SaveSettings(ctx, shared.Settings{
		TermName:           a.settings.termName,
		TermStart:          a.settings.termStart,
		CampusBuildings:    buildings,
		CampusCoord:        campusCoord,
		DefaultOrigin:      a.settings.originName,
		DefaultOriginCoord: originCoord,
	}); err != nil {
		a.settings.statusMsg = err.Error()
		return false
	}
	_ = a.notifier.Refresh(ctx)
	a.settings.statusMsg = "设置已保存"
	return true
}

func (a *todayApp) syncOnce(ctx context.Context) error {
	out, err := a.store.Sync(ctx, a.httpClient)
	if err != nil {
		a.refreshUI(func() {
			a.syncStatus = "同步失败：" + err.Error()
		})
		return err
	}
	_ = a.notifier.Refresh(ctx)
	a.refreshUI(func() {
		a.syncStatus = fmt.Sprintf("已同步 #%d", out.ServerSeq)
		if a.tab != 2 {
			a.reloadSettingsDraft(ctx)
		}
	})
	return nil
}

func (a *todayApp) triggerSyncAsync() {
	a.syncStatus = "同步中…"
	if a.win == nil {
		_ = a.syncOnce(context.Background())
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = a.syncOnce(ctx)
	}()
}

func (a *todayApp) queryPlacesAsync(query string) {
	query = strings.TrimSpace(query)
	if query == "" {
		a.form.errMsg = "请先输入校外地点名称再查询坐标"
		return
	}
	run := func(ctx context.Context) {
		cands, err := a.store.SearchPlaces(ctx, a.httpClient, query, "")
		a.refreshUI(func() {
			if err != nil {
				a.form.errMsg = "地点查询失败：" + err.Error()
				return
			}
			a.form.errMsg = ""
			a.form.placeCandidates = cands
			if len(cands) == 0 {
				a.form.errMsg = "未找到匹配 BD-09 坐标，可手动填写经纬度"
			}
		})
	}
	if a.win == nil {
		run(context.Background())
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		run(ctx)
	}()
}
