package main

import (
	"context"
	"fmt"
	"os"
	"slices"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"today/app/kotlin"
	"today/shared"
)

func (a *todayApp) view(c *ui.Context) {
	theme := *c.Theme()
	theme.Font = cjkFontFamily + ", sans-serif"
	c.SetTheme(&theme)

	ctx := context.Background()
	items := a.store.Items(ctx)
	settings := a.store.Settings(ctx)
	prefs := a.store.Prefs(ctx)

	ui.Column(c).Fill().Padding(14).Gap(10).Children(func() {
		// Top navigation bar
		ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, shared.AppName+" · 日程").FontSize(20).Bold()
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, a.syncStatus).FontSize(12).TextColor(theme.TextMuted)
				if ui.Button(c.Key("top-sync"), "同步").Clicked() {
					a.triggerSyncAsync()
				}
			})
		})

		ui.Segmented(c.Key("main-tabs"), &a.tab, "今天", "日历", "设置").FillEqually().Label("主导航")

		ui.Scroll(c.Key("main-scroll")).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Gap(12).Children(func() {
				switch a.tab {
				case 0:
					a.renderToday(c, ctx, items, settings, prefs)
				case 1:
					a.renderCalendar(c, ctx, items, settings)
				case 2:
					a.renderSettings(c, ctx)
				}
			})
		})
	})

	if ui.Modal(c, &a.editorOpen, func() {
		a.renderEditorModal(c, ctx, settings)
	}).Dismissed() {
		a.editorOpen = false
	}

	if ui.Modal(c, &a.icsOpen, func() {
		a.renderICSModal(c, ctx)
	}).Dismissed() {
		a.icsOpen = false
	}
}

func (a *todayApp) renderEditorModal(c *ui.Context, ctx context.Context, settings shared.Settings) {
	theme := c.Theme()
	ui.Column(c).MaxWidth(520).Width(460).MaxHeight(620).Padding(16).Gap(10).Children(func() {
		heading := "新建日程"
		if a.form.editingID != "" {
			heading = "编辑日程"
		}
		ui.Text(c, heading).FontSize(18).Bold()

		if a.form.editingID == "" {
			if ui.Segmented(c.Key("ed-type"), &a.form.typeIdx, "课程", "作业", "其他").FillEqually().Changed() {
				a.onFormTypeChanged()
			}
		}

		typ := idxToItemType(a.form.typeIdx)
		if typ == shared.TypeTask {
			if ui.Button(c.Key("ed-clip-parse"), "从剪贴板解析").Clicked() {
				a.parseTaskFromClipboard(ctx, c.ReadClipboard())
			}
		}

		ui.Scroll(c.Key("editor-scroll")).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Gap(10).Children(func() {
				ui.Text(c, "标题").FontSize(12).TextColor(theme.TextMuted)
				ui.TextInput(c.Key("ed-title"), &a.form.title).Placeholder("名称")

				switch typ {
				case shared.TypeCourse:
					a.renderCourseEditorFields(c, settings)
				case shared.TypeTask:
					a.renderTaskEditorFields(c)
				case shared.TypeOther:
					a.renderOtherEditorFields(c, settings)
				}

				ui.Text(c, "备注").FontSize(12).TextColor(theme.TextMuted)
				ui.TextArea(c.Key("ed-note"), &a.form.note).Placeholder("备注（可选）")
			})
		})

		if a.form.errMsg != "" {
			ui.Text(c, a.form.errMsg).FontSize(12).TextColor(ui.Hex("#D92D20"))
		}

		ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
			if ui.Button(c.Key("ed-cancel"), "取消").Clicked() {
				a.editorOpen = false
			}
			if ui.PrimaryButton(c.Key("ed-save"), "保存").Clicked() {
				a.saveEditor(ctx)
			}
		})
	})
}

func (a *todayApp) renderCourseEditorFields(c *ui.Context, settings shared.Settings) {
	theme := c.Theme()
	ui.Row(c).FillWidth().Gap(8).Children(func() {
		ui.Column(c).Grow(1).Gap(4).Children(func() {
			ui.Text(c, "上课时刻 (HH:MM)").FontSize(12).TextColor(theme.TextMuted)
			ui.TextInput(c.Key("ed-cls-start"), &a.form.start).Placeholder("10:00")
		})
		ui.Column(c).Grow(1).Gap(4).Children(func() {
			ui.Text(c, "下课时刻 (HH:MM)").FontSize(12).TextColor(theme.TextMuted)
			ui.TextInput(c.Key("ed-cls-end"), &a.form.end).Placeholder("11:40")
		})
	})

	ui.Text(c, "星期").FontSize(12).TextColor(theme.TextMuted)
	ui.Segmented(c.Key("ed-dow"), &a.form.dayOfWeekIdx, "一", "二", "三", "四", "五", "六", "日").FillEqually()

	ui.Row(c).FillWidth().Gap(8).Children(func() {
		ui.Column(c).Grow(1).Gap(4).Children(func() {
			ui.Text(c, "节次").FontSize(12).TextColor(theme.TextMuted)
			ui.TextInput(c.Key("ed-period"), &a.form.period).Placeholder("3-4节")
		})
		ui.Column(c).Grow(1).Gap(4).Children(func() {
			ui.Text(c, "任课教师").FontSize(12).TextColor(theme.TextMuted)
			ui.TextInput(c.Key("ed-teacher"), &a.form.teacher).Placeholder("可选")
		})
	})

	ui.Text(c, "周次规则").FontSize(12).TextColor(theme.TextMuted)
	ui.Segmented(c.Key("ed-weekrule"), &a.form.weekRuleIdx, "连续周", "单周", "双周").FillEqually()
	ui.Row(c).FillWidth().Gap(8).Children(func() {
		ui.TextInput(c.Key("ed-wfrom"), &a.form.weekFrom).Grow(1).Placeholder("起始周")
		ui.TextInput(c.Key("ed-wto"), &a.form.weekTo).Grow(1).Placeholder("结束周")
	})

	a.renderPlaceField(c, settings)
}

func (a *todayApp) renderTaskEditorFields(c *ui.Context) {
	theme := c.Theme()
	ui.Text(c, "截止时刻 (YYYY-MM-DDTHH:MM)").FontSize(12).TextColor(theme.TextMuted)
	ui.TextInput(c.Key("ed-task-dl"), &a.form.start).Placeholder("2026-12-10T23:59")

	if len(a.form.courseLabels) > 0 {
		ui.Text(c, "归属课程").FontSize(12).TextColor(theme.TextMuted)
		ui.Select(c.Key("ed-task-course"), &a.form.courseLabel, a.form.courseLabels)
	}

	ui.Text(c, "步骤").FontSize(12).TextColor(theme.TextMuted)
	for i := range a.form.steps {
		idx := i
		ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
			ui.Checkbox(c.Key(fmt.Sprintf("ed-st-chk-%d", idx)), &a.form.steps[idx].Done, "")
			ui.TextInput(c.Key(fmt.Sprintf("ed-st-txt-%d", idx)), &a.form.steps[idx].Text).Grow(1)
			if idx > 0 && ui.Button(c.Key(fmt.Sprintf("ed-st-up-%d", idx)), "↑").Clicked() {
				a.form.steps[idx-1], a.form.steps[idx] = a.form.steps[idx], a.form.steps[idx-1]
			}
			if idx+1 < len(a.form.steps) && ui.Button(c.Key(fmt.Sprintf("ed-st-dn-%d", idx)), "↓").Clicked() {
				a.form.steps[idx], a.form.steps[idx+1] = a.form.steps[idx+1], a.form.steps[idx]
			}
			if ui.Button(c.Key(fmt.Sprintf("ed-st-rm-%d", idx)), "删").Clicked() {
				a.form.steps = slices.Delete(a.form.steps, idx, idx+1)
			}
		})
	}
	ui.Row(c).FillWidth().Gap(6).Children(func() {
		ui.TextInput(c.Key("ed-st-new"), &a.form.newStepText).Placeholder("添加步骤").Grow(1)
		if ui.Button(c.Key("ed-st-add"), "加步骤").Clicked() {
			if a.form.newStepText != "" {
				a.form.steps = append(a.form.steps, shared.TaskStep{Text: a.form.newStepText})
				a.form.newStepText = ""
			}
		}
	})

	ui.Text(c, "附件名").FontSize(12).TextColor(theme.TextMuted)
	for i := range a.form.attachments {
		idx := i
		ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
			ui.TextInput(c.Key(fmt.Sprintf("ed-at-txt-%d", idx)), &a.form.attachments[idx]).Grow(1)
			if idx > 0 && ui.Button(c.Key(fmt.Sprintf("ed-at-up-%d", idx)), "↑").Clicked() {
				a.form.attachments[idx-1], a.form.attachments[idx] = a.form.attachments[idx], a.form.attachments[idx-1]
			}
			if idx+1 < len(a.form.attachments) && ui.Button(c.Key(fmt.Sprintf("ed-at-dn-%d", idx)), "↓").Clicked() {
				a.form.attachments[idx], a.form.attachments[idx+1] = a.form.attachments[idx+1], a.form.attachments[idx]
			}
			if ui.Button(c.Key(fmt.Sprintf("ed-at-rm-%d", idx)), "删").Clicked() {
				a.form.attachments = slices.Delete(a.form.attachments, idx, idx+1)
			}
		})
	}
	ui.Row(c).FillWidth().Gap(6).Children(func() {
		ui.TextInput(c.Key("ed-at-new"), &a.form.newAttachText).Placeholder("添加附件名").Grow(1)
		if ui.Button(c.Key("ed-at-add"), "加附件").Clicked() {
			if a.form.newAttachText != "" {
				a.form.attachments = append(a.form.attachments, a.form.newAttachText)
				a.form.newAttachText = ""
			}
		}
	})
}

func (a *todayApp) renderOtherEditorFields(c *ui.Context, settings shared.Settings) {
	theme := c.Theme()
	ui.Row(c).FillWidth().Gap(8).Children(func() {
		ui.Column(c).Grow(1).Gap(4).Children(func() {
			ui.Text(c, "开始 (YYYY-MM-DDTHH:MM)").FontSize(12).TextColor(theme.TextMuted)
			ui.TextInput(c.Key("ed-oth-start"), &a.form.start).Placeholder("2026-12-01T14:00")
		})
		ui.Column(c).Grow(1).Gap(4).Children(func() {
			ui.Text(c, "结束（留空=点事件）").FontSize(12).TextColor(theme.TextMuted)
			ui.TextInput(c.Key("ed-oth-end"), &a.form.end).Placeholder("2026-12-01T16:00 或 HH:MM")
		})
	})

	a.renderPlaceField(c, settings)

	ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
		ui.TextInput(c.Key("ed-lng"), &a.form.lngText).Grow(1).Placeholder("BD-09 经度 lng")
		ui.TextInput(c.Key("ed-lat"), &a.form.latText).Grow(1).Placeholder("BD-09 纬度 lat")
		if ui.Button(c.Key("ed-query-place"), "查询坐标").Clicked() {
			a.queryPlacesAsync(a.form.place)
		}
	})

	if len(a.form.placeCandidates) > 0 {
		ui.Column(c).FillWidth().Gap(4).Children(func() {
			for i, cand := range a.form.placeCandidates {
				label := cand.Name
				if cand.Address != "" {
					label += " · " + cand.Address
				}
				if ui.Button(c.Key(fmt.Sprintf("ed-cand-%d", i)), label).Clicked() {
					a.form.place = cand.Name
					a.form.placeKind = shared.PlaceOff
					a.form.placeCoord = cand.Coord
					a.form.lngText = formatCoordVal(cand.Coord.Lng)
					a.form.latText = formatCoordVal(cand.Coord.Lat)
					a.form.placeCandidates = nil
				}
			}
		})
	}
}

func (a *todayApp) renderPlaceField(c *ui.Context, settings shared.Settings) {
	theme := c.Theme()
	ui.Text(c, "地点").FontSize(12).TextColor(theme.TextMuted)
	if ui.TextInput(c.Key("ed-place"), &a.form.place).Placeholder("校内楼宇名或校外地点").Label("地点输入").Changed() {
		a.form.placeKind = ""
		a.form.placeCandidates = nil
	}
	if len(settings.CampusBuildings) > 0 {
		ui.Row(c).FillWidth().Wrap().Gap(6).Children(func() {
			for i, b := range settings.CampusBuildings {
				if ui.Button(c.Key(fmt.Sprintf("ed-bld-%d", i)), b).Clicked() {
					a.form.place = b
					a.form.placeKind = shared.PlaceCampus
					a.form.placeCoord = settings.CampusCoord
					a.form.lngText = formatCoordVal(settings.CampusCoord.Lng)
					a.form.latText = formatCoordVal(settings.CampusCoord.Lat)
				}
			}
		})
	}
}

func (a *todayApp) renderICSModal(c *ui.Context, ctx context.Context) {
	theme := c.Theme()
	ui.Column(c).Width(460).Padding(16).Gap(10).Children(func() {
		ui.Text(c, "导入 .ics 课表").FontSize(18).Bold()
		ui.Text(c, "请先在「设置」填好本学期第 1 周周一，再粘贴或选择 .ics 文件").FontSize(12).TextColor(theme.TextMuted)

		if !kotlin.Available() {
			if ui.Button(c.Key("ics-pick-file"), "选择 .ics 文件").Clicked() {
				paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
					Title: "选择课表 .ics 文件",
					Filters: []mygo.FileFilter{
						{Name: "iCalendar", Extensions: []string{"ics"}},
					},
				})
				if err == nil && len(paths) > 0 {
					if data, rerr := os.ReadFile(paths[0]); rerr == nil {
						a.icsText = string(data)
						a.icsError = ""
					} else {
						a.icsError = rerr.Error()
					}
				}
			}
		}

		ui.TextArea(c.Key("ics-text"), &a.icsText).Placeholder("在此粘贴 BEGIN:VCALENDAR ... 内容").Height(180)
		if a.icsError != "" {
			ui.Text(c, a.icsError).FontSize(12).TextColor(ui.Hex("#D92D20"))
		}
		ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
			if ui.Button(c.Key("ics-cancel"), "关闭").Clicked() {
				a.icsOpen = false
			}
			if ui.PrimaryButton(c.Key("ics-import"), "确认导入").Clicked() {
				a.importICS(ctx, a.icsText)
			}
		})
	})
}

func (a *todayApp) renderSettings(c *ui.Context, ctx context.Context) {
	theme := c.Theme()
	ui.Column(c).FillWidth().Gap(10).Children(func() {
		ui.Text(c, "同步与设备配置").FontSize(16).Bold()
		ui.Text(c, "服务器地址").FontSize(12).TextColor(theme.TextMuted)
		ui.TextInput(c.Key("set-srv"), &a.settings.serverURL).Placeholder("https://today.example.com")

		tokenHint := "设备令牌（留空保持不变）"
		if a.store.Token() != "" {
			tokenHint = "已配置设备令牌（输入新值覆盖）"
		}
		ui.Text(c, tokenHint).FontSize(12).TextColor(theme.TextMuted)
		ui.TextInput(c.Key("set-tok"), &a.settings.tokenInput).Placeholder("粘贴命令行生成的设备令牌")

		ui.Checkbox(c.Key("set-notify"), &a.settings.notifyEnabled, "接收提醒")
		ui.Checkbox(c.Key("set-teacher"), &a.settings.showTeacher, "显示任课教师")

		ui.Divider(c)
		ui.Text(c, "学期与校内设定（六端共用）").FontSize(16).Bold()
		ui.Row(c).FillWidth().Gap(8).Children(func() {
			ui.Column(c).Grow(1).Gap(4).Children(func() {
				ui.Text(c, "学期名称").FontSize(12).TextColor(theme.TextMuted)
				ui.TextInput(c.Key("set-tname"), &a.settings.termName).Placeholder("2026 秋")
			})
			ui.Column(c).Grow(1).Gap(4).Children(func() {
				ui.Text(c, "第 1 周周一 (YYYY-MM-DD)").FontSize(12).TextColor(theme.TextMuted)
				ui.TextInput(c.Key("set-tstart"), &a.settings.termStart).Placeholder("2026-09-07")
			})
		})

		ui.Text(c, "校内楼宇列表（逗号分隔）").FontSize(12).TextColor(theme.TextMuted)
		ui.TextInput(c.Key("set-bld"), &a.settings.buildingsText).Placeholder("图书馆, 一教, 二教, 实验楼")

		ui.Text(c, "校区坐标 BD-09（经度 / 纬度）").FontSize(12).TextColor(theme.TextMuted)
		ui.Row(c).FillWidth().Gap(8).Children(func() {
			ui.TextInput(c.Key("set-clng"), &a.settings.campusLng).Grow(1).Placeholder("经度 lng")
			ui.TextInput(c.Key("set-clat"), &a.settings.campusLat).Grow(1).Placeholder("纬度 lat")
		})

		ui.Text(c, "默认起点（如宿舍）与 BD-09 坐标").FontSize(12).TextColor(theme.TextMuted)
		ui.TextInput(c.Key("set-oname"), &a.settings.originName).Placeholder("紫荆 1 号楼")
		ui.Row(c).FillWidth().Gap(8).Children(func() {
			ui.TextInput(c.Key("set-olng"), &a.settings.originLng).Grow(1).Placeholder("经度 lng")
			ui.TextInput(c.Key("set-olat"), &a.settings.originLat).Grow(1).Placeholder("纬度 lat")
		})

		if a.settings.statusMsg != "" {
			ui.Text(c, a.settings.statusMsg).FontSize(12).TextColor(theme.TextMuted)
		}

		ui.Row(c).Gap(8).Children(func() {
			if ui.PrimaryButton(c.Key("set-save"), "保存设置").Clicked() {
				a.saveSettingsForm(ctx)
			}
			if ui.Button(c.Key("set-sync"), "保存并同步").Clicked() {
				if a.saveSettingsForm(ctx) {
					a.triggerSyncAsync()
				}
			}
		})
	})
}
