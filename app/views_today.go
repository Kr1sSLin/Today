package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"today/shared"
)

func (a *todayApp) renderToday(c *ui.Context, ctx context.Context, items []shared.Item, settings shared.Settings, prefs AppPrefs) {
	now := a.nowFn()
	loc := now.Location()
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	tomorrowStart := todayStart.AddDate(0, 0, 1)
	recentStart := todayStart.AddDate(0, 0, -7)

	byID := make(map[string]shared.Item, len(items))
	for _, it := range items {
		byID[it.ID] = it
	}

	// Expand [todayStart-24h, tomorrowStart) so cross-day events ending today are included in conflict checks.
	todayAndPrev := shared.ExpandOccurrences(items, settings, todayStart.Add(-24*time.Hour), tomorrowStart)
	allConflicts := shared.DetectConflicts(todayAndPrev, settings.CampusCoord, a.store)
	todayConflicts := shared.ConflictsInWindow(allConflicts, todayStart, tomorrowStart)

	todayOccs := shared.ExpandOccurrences(items, settings, todayStart, tomorrowStart)
	recentOccs := shared.ExpandOccurrences(items, settings, recentStart, todayStart)
	historyItems := shared.FilterHistoryItems(items, recentStart)

	theme := c.Theme()

	// Header action bar
	ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Column(c).Gap(2).Children(func() {
			ui.Text(c, todayStart.Format("2006年01月02日")+" · "+weekdayLabel(todayStart)).FontSize(18).Bold()
			if label := semesterWeekLabel(settings, todayStart); label != "" {
				ui.Text(c, label).FontSize(12).TextColor(theme.TextMuted)
			}
		})
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			if ui.Button(c.Key("btn-import-ics"), "导入 .ics").Clicked() {
				a.icsError = ""
				a.icsOpen = true
			}
			if ui.PrimaryButton(c.Key("btn-new-item"), "+ 新建").Clicked() {
				a.openNewEditor(ctx, shared.TypeOther, now.Format(shared.DateTimeLayout))
			}
		})
	})

	// 1. 排不开红条（仅在今天存在冲突时显示，只陈述事实不给建议）
	if len(todayConflicts) > 0 {
		redBg := ui.Hex("#D92D20")
		white := ui.Hex("#FFFFFF")
		ui.Column(c).FillWidth().Padding(12).Radius(8).Background(redBg).Gap(4).Children(func() {
			ui.Textf(c, "排不开（%d 处）", len(todayConflicts)).Bold().FontSize(15).TextColor(white)
			for _, cf := range todayConflicts {
				ui.Text(c, shared.FormatConflict(cf)).FontSize(13).TextColor(white)
			}
		})
	}

	// 2. 今天时间线
	if len(todayOccs) == 0 {
		ui.Column(c).FillWidth().Padding(16).Radius(8).Border(1, theme.Border).Background(theme.Surface).Children(func() {
			ui.Text(c, "今天暂无日程安排").TextColor(theme.TextMuted)
		})
	} else {
		ui.Column(c).FillWidth().Gap(10).Children(func() {
			for _, occ := range todayOccs {
				src := byID[occ.ItemID]
				switch occ.Type {
				case shared.TypeCourse:
					a.renderCourseCard(c, ctx, occ, src, todayStart, prefs)
				case shared.TypeTask:
					a.renderTaskCard(c, ctx, occ, src, items)
				default:
					a.renderOtherCard(c, ctx, occ, src, todayStart)
				}
			}
		})
	}

	// 3. 最近 7 天可回看（灰化）
	ui.Collapsible(c.Key("recent-7d"), fmt.Sprintf("最近 7 天（%d）", len(recentOccs)), &a.recentOpen, func() {
		if len(recentOccs) == 0 {
			ui.Text(c, "过去 7 天无日程记录").FontSize(12).TextColor(theme.TextMuted)
			return
		}
		ui.Column(c).FillWidth().Gap(8).Opacity(0.55).Children(func() {
			for i := len(recentOccs) - 1; i >= 0; i-- {
				occ := recentOccs[i]
				ui.Row(c).FillWidth().Padding(8).Radius(6).Border(1, theme.Border).Justify(ui.SpaceBetween).Children(func() {
					ui.Textf(c, "%s · %s", occ.Start.Format("01-02 15:04"), occ.Title).FontSize(13)
					ui.Text(c, itemTypeCN(occ.Type)).FontSize(12).TextColor(theme.TextMuted)
				})
			}
		})
	})

	// 4. 历史抽屉（仅单次条目；cls 模板永不进历史）
	ui.Collapsible(c.Key("history-drawer"), fmt.Sprintf("历史（%d）", len(historyItems)), &a.historyOpen, func() {
		if len(historyItems) == 0 {
			ui.Text(c, "暂无更早的历史单次记录").FontSize(12).TextColor(theme.TextMuted)
			return
		}
		ui.Column(c).FillWidth().Gap(6).Opacity(0.55).Children(func() {
			for _, it := range historyItems {
				ui.Row(c).FillWidth().Padding(8).Radius(6).Border(1, theme.Border).Justify(ui.SpaceBetween).Children(func() {
					ui.Textf(c, "%s · %s", it.Start, it.Title).FontSize(13)
					ui.Text(c, itemTypeCN(it.Type)).FontSize(12).TextColor(theme.TextMuted)
				})
			}
		})
	})
}

func (a *todayApp) renderCourseCard(c *ui.Context, ctx context.Context, occ shared.Occurrence, src shared.Item, today time.Time, prefs AppPrefs) {
	theme := c.Theme()
	dateStr := today.Format(shared.DateLayout)
	ui.Column(c).FillWidth().Padding(12).Radius(10).Border(1, ui.Hex("#3B82F6").Alpha(0.35)).Background(theme.Surface).Gap(6).Children(func() {
		// 课程卡第一眼：地点和时间
		ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
			place := occ.Place
			if place == "" {
				place = "校内教室"
			}
			ui.Textf(c, "%s–%s · %s", occ.Start.Format(shared.ClockLayout), occ.End.Format(shared.ClockLayout), place).
				FontSize(15).Bold().TextColor(ui.Hex("#2563EB"))
			if occ.Meta.Period != "" {
				ui.Badge(c, occ.Meta.Period)
			}
		})
		ui.Text(c, occ.Title).FontSize(16).Bold()
		if prefs.ShowTeacher && occ.Meta.Teacher != "" {
			ui.Text(c, "任课教师："+occ.Meta.Teacher).FontSize(12).TextColor(theme.TextMuted)
		}
		ui.Row(c).Gap(8).Children(func() {
			if ui.Button(c.Key("skip-"+occ.ItemID), "今天停课").Clicked() {
				a.toggleSkipDate(ctx, occ.ItemID, dateStr, true)
			}
			if ui.Button(c.Key("edit-"+occ.ItemID), "编辑").Clicked() {
				a.openEditEditor(ctx, src)
			}
			if ui.Button(c.Key("del-"+occ.ItemID), "删除").Clicked() {
				a.deleteItem(ctx, occ.ItemID)
			}
		})
	})
}

func (a *todayApp) renderTaskCard(c *ui.Context, ctx context.Context, occ shared.Occurrence, src shared.Item, allItems []shared.Item) {
	theme := c.Theme()
	courseName := shared.CourseLabel(occ.Meta.CourseID, allItems)
	expanded := a.expandedTasks[occ.ItemID]

	ui.Column(c).FillWidth().Padding(12).Radius(10).Border(1, ui.Hex("#F59E0B").Alpha(0.45)).Background(theme.Surface).Gap(6).Children(func() {
		// 作业卡第一眼：截止时刻顶右上
		ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Column(c).Grow(1).Gap(2).Children(func() {
				ui.Text(c, occ.Title).FontSize(15).Bold()
				if courseName != "" {
					ui.Text(c, courseName).FontSize(12).TextColor(theme.TextMuted)
				}
			})
			ui.Text(c, occ.Start.Format("01-02 15:04 截止")).FontSize(13).Bold().TextColor(ui.Hex("#D97706"))
		})

		ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
			ui.Textf(c, "%d 个步骤 / %d 个附件", len(src.Meta.Steps), len(src.Meta.Attachments)).FontSize(12).TextColor(theme.TextMuted)
			ui.Row(c).Gap(6).Children(func() {
				toggleLabel := "展开"
				if expanded {
					toggleLabel = "收起"
				}
				if ui.Button(c.Key("task-exp-"+occ.ItemID), toggleLabel).Clicked() {
					a.expandedTasks[occ.ItemID] = !expanded
				}
				if ui.Button(c.Key("edit-"+occ.ItemID), "编辑").Clicked() {
					a.openEditEditor(ctx, src)
				}
				if ui.Button(c.Key("del-"+occ.ItemID), "删除").Clicked() {
					a.deleteItem(ctx, occ.ItemID)
				}
			})
		})

		if expanded {
			a.renderTaskExpandedBody(c, ctx, src)
		}
	})
}

func (a *todayApp) renderTaskExpandedBody(c *ui.Context, ctx context.Context, src shared.Item) {
	theme := c.Theme()
	ui.Divider(c)
	ui.Column(c).FillWidth().Gap(6).Children(func() {
		ui.Text(c, "步骤").FontSize(13).Bold()
		editStepIdx := a.taskEditStep[src.ID] // 1-based
		for i, st := range src.Meta.Steps {
			idx := i
			ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
				done := st.Done
				if ui.Checkbox(c.Key(fmt.Sprintf("st-chk-%s-%d", src.ID, idx)), &done, "").Label("完成步骤 " + st.Text).Changed() {
					a.updateTaskMeta(ctx, src.ID, func(m *shared.ItemMeta) {
						if idx < len(m.Steps) {
							m.Steps[idx].Done = done
						}
					})
				}
				if editStepIdx == idx+1 {
					txt := a.taskEditText[src.ID]
					if ui.TextInput(c.Key(fmt.Sprintf("st-in-%s-%d", src.ID, idx)), &txt).Grow(1).Changed() {
						a.taskEditText[src.ID] = txt
					}
					if ui.Button(c.Key(fmt.Sprintf("st-sv-%s-%d", src.ID, idx)), "保存步骤").Clicked() {
						v := strings.TrimSpace(a.taskEditText[src.ID])
						if v != "" {
							a.updateTaskMeta(ctx, src.ID, func(m *shared.ItemMeta) {
								if idx < len(m.Steps) {
									m.Steps[idx].Text = v
								}
							})
						}
						delete(a.taskEditStep, src.ID)
					}
				} else {
					ui.Text(c, st.Text).Grow(1).FontSize(13)
					if ui.Button(c.Key(fmt.Sprintf("st-ed-%s-%d", src.ID, idx)), "改步骤").Clicked() {
						a.taskEditStep[src.ID] = idx + 1
						a.taskEditText[src.ID] = st.Text
					}
				}
				if idx > 0 {
					if ui.Button(c.Key(fmt.Sprintf("st-up-%s-%d", src.ID, idx)), "↑").Label("上移步骤 " + st.Text).Clicked() {
						a.updateTaskMeta(ctx, src.ID, func(m *shared.ItemMeta) {
							if idx > 0 && idx < len(m.Steps) {
								m.Steps[idx-1], m.Steps[idx] = m.Steps[idx], m.Steps[idx-1]
							}
						})
					}
				}
				if idx+1 < len(src.Meta.Steps) {
					if ui.Button(c.Key(fmt.Sprintf("st-dn-%s-%d", src.ID, idx)), "↓").Label("下移步骤 " + st.Text).Clicked() {
						a.updateTaskMeta(ctx, src.ID, func(m *shared.ItemMeta) {
							if idx+1 < len(m.Steps) {
								m.Steps[idx], m.Steps[idx+1] = m.Steps[idx+1], m.Steps[idx]
							}
						})
					}
				}
				if ui.Button(c.Key(fmt.Sprintf("st-dl-%s-%d", src.ID, idx)), "删步骤").Label("删除步骤 " + st.Text).Clicked() {
					a.updateTaskMeta(ctx, src.ID, func(m *shared.ItemMeta) {
						if idx < len(m.Steps) {
							m.Steps = slices.Delete(m.Steps, idx, idx+1)
						}
					})
				}
			})
		}

		ui.Row(c).FillWidth().Gap(6).Children(func() {
			newStep := a.taskNewStep[src.ID]
			if ui.TextInput(c.Key("st-new-"+src.ID), &newStep).Placeholder("新增步骤内容").Grow(1).Changed() {
				a.taskNewStep[src.ID] = newStep
			}
			if ui.Button(c.Key("st-add-"+src.ID), "+ 步骤").Clicked() {
				if v := strings.TrimSpace(a.taskNewStep[src.ID]); v != "" {
					a.updateTaskMeta(ctx, src.ID, func(m *shared.ItemMeta) {
						m.Steps = append(m.Steps, shared.TaskStep{Text: v})
					})
					a.taskNewStep[src.ID] = ""
				}
			}
		})

		ui.Text(c, "附件名").FontSize(13).Bold()
		editAttIdx := a.taskEditAttIdx[src.ID] // 1-based
		for i, att := range src.Meta.Attachments {
			idx := i
			ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
				if editAttIdx == idx+1 {
					txt := a.taskEditAttTxt[src.ID]
					if ui.TextInput(c.Key(fmt.Sprintf("att-in-%s-%d", src.ID, idx)), &txt).Grow(1).Changed() {
						a.taskEditAttTxt[src.ID] = txt
					}
					if ui.Button(c.Key(fmt.Sprintf("att-sv-%s-%d", src.ID, idx)), "保存附件").Clicked() {
						v := strings.TrimSpace(a.taskEditAttTxt[src.ID])
						if v != "" {
							a.updateTaskMeta(ctx, src.ID, func(m *shared.ItemMeta) {
								if idx < len(m.Attachments) {
									m.Attachments[idx] = v
								}
							})
						}
						delete(a.taskEditAttIdx, src.ID)
					}
				} else {
					ui.Text(c, att).Grow(1).FontSize(13).TextColor(theme.TextMuted)
					if ui.Button(c.Key(fmt.Sprintf("att-ed-%s-%d", src.ID, idx)), "改附件").Clicked() {
						a.taskEditAttIdx[src.ID] = idx + 1
						a.taskEditAttTxt[src.ID] = att
					}
				}
				if idx > 0 {
					if ui.Button(c.Key(fmt.Sprintf("att-up-%s-%d", src.ID, idx)), "↑").Label("上移附件 " + att).Clicked() {
						a.updateTaskMeta(ctx, src.ID, func(m *shared.ItemMeta) {
							if idx > 0 && idx < len(m.Attachments) {
								m.Attachments[idx-1], m.Attachments[idx] = m.Attachments[idx], m.Attachments[idx-1]
							}
						})
					}
				}
				if idx+1 < len(src.Meta.Attachments) {
					if ui.Button(c.Key(fmt.Sprintf("att-dn-%s-%d", src.ID, idx)), "↓").Label("下移附件 " + att).Clicked() {
						a.updateTaskMeta(ctx, src.ID, func(m *shared.ItemMeta) {
							if idx+1 < len(m.Attachments) {
								m.Attachments[idx], m.Attachments[idx+1] = m.Attachments[idx+1], m.Attachments[idx]
							}
						})
					}
				}
				if ui.Button(c.Key(fmt.Sprintf("att-dl-%s-%d", src.ID, idx)), "删附件").Label("删除附件 " + att).Clicked() {
					a.updateTaskMeta(ctx, src.ID, func(m *shared.ItemMeta) {
						if idx < len(m.Attachments) {
							m.Attachments = slices.Delete(m.Attachments, idx, idx+1)
						}
					})
				}
			})
		}

		ui.Row(c).FillWidth().Gap(6).Children(func() {
			newAtt := a.taskNewAttach[src.ID]
			if ui.TextInput(c.Key("att-new-"+src.ID), &newAtt).Placeholder("新增附件名").Grow(1).Changed() {
				a.taskNewAttach[src.ID] = newAtt
			}
			if ui.Button(c.Key("att-add-"+src.ID), "+ 附件").Clicked() {
				if v := strings.TrimSpace(a.taskNewAttach[src.ID]); v != "" {
					a.updateTaskMeta(ctx, src.ID, func(m *shared.ItemMeta) {
						m.Attachments = append(m.Attachments, v)
					})
					a.taskNewAttach[src.ID] = ""
				}
			}
		})
	})
}

func (a *todayApp) renderOtherCard(c *ui.Context, ctx context.Context, occ shared.Occurrence, src shared.Item, today time.Time) {
	theme := c.Theme()
	ui.Column(c).FillWidth().Padding(12).Radius(10).Border(1, theme.Border).Background(theme.Surface).Gap(6).Children(func() {
		ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
			ui.Text(c, occ.Title).FontSize(15).Bold()
			ui.Row(c).Gap(6).Children(func() {
				if shared.IsCrossDayContinuation(occ, today) {
					ui.Badge(c, "延续")
				}
				if occ.PlaceKind == shared.PlaceOff && occ.PlaceCoord.IsZero() && occ.Place != "" {
					ui.Badge(c, "缺坐标·路程未知")
				}
			})
		})

		timeStr := occ.Start.Format("15:04") + " 出发"
		if !occ.End.IsZero() {
			if occ.Start.Format(shared.DateLayout) == occ.End.Format(shared.DateLayout) {
				timeStr = occ.Start.Format("15:04") + "–" + occ.End.Format("15:04")
			} else {
				timeStr = occ.Start.Format("01-02 15:04") + " → " + occ.End.Format("01-02 15:04")
			}
		}
		if occ.Place != "" {
			ui.Textf(c, "%s · %s", timeStr, occ.Place).FontSize(13).TextColor(theme.TextMuted)
		} else {
			ui.Text(c, timeStr).FontSize(13).TextColor(theme.TextMuted)
		}
		if occ.Note != "" {
			ui.Text(c, occ.Note).FontSize(12).TextColor(theme.TextMuted).MaxLines(2)
		}
		ui.Row(c).Gap(8).Children(func() {
			if ui.Button(c.Key("edit-"+occ.ItemID), "编辑").Clicked() {
				a.openEditEditor(ctx, src)
			}
			if ui.Button(c.Key("del-"+occ.ItemID), "删除").Clicked() {
				a.deleteItem(ctx, occ.ItemID)
			}
		})
	})
}

func weekdayLabel(t time.Time) string {
	names := []string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}
	return names[int(t.Weekday())]
}

func semesterWeekLabel(settings shared.Settings, day time.Time) string {
	if settings.TermStart == "" {
		return settings.TermName
	}
	ts, err := time.ParseInLocation(shared.DateLayout, settings.TermStart, day.Location())
	if err != nil {
		return settings.TermName
	}
	d := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, day.Location())
	diff := int(d.Sub(ts) / (24 * time.Hour))
	if diff < 0 {
		return settings.TermName
	}
	w := diff/7 + 1
	if settings.TermName != "" {
		return fmt.Sprintf("%s · 第 %d 周", settings.TermName, w)
	}
	return fmt.Sprintf("第 %d 周", w)
}

func itemTypeCN(t shared.ItemType) string {
	switch t {
	case shared.TypeCourse:
		return "课程"
	case shared.TypeTask:
		return "作业"
	default:
		return "其他"
	}
}
