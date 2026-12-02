package main

import (
	"context"
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"

	"today/shared"
)

func mondayOfDate(t time.Time) time.Time {
	d := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
	w := int(d.Weekday())
	if w == 0 {
		w = 7
	}
	return d.AddDate(0, 0, -(w - 1))
}

func (a *todayApp) renderCalendar(c *ui.Context, ctx context.Context, items []shared.Item, settings shared.Settings) {
	theme := c.Theme()
	weekStart := mondayOfDate(a.calAnchor)
	weekEnd := weekStart.AddDate(0, 0, 7)

	byID := make(map[string]shared.Item, len(items))
	for _, it := range items {
		byID[it.ID] = it
	}

	occs := shared.ExpandOccurrences(items, settings, weekStart, weekEnd)

	// Week navigation bar
	ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			if ui.Button(c.Key("cal-prev"), "上一周").Clicked() {
				a.calAnchor = a.calAnchor.AddDate(0, 0, -7)
			}
			if ui.Button(c.Key("cal-today"), "本周").Clicked() {
				a.calAnchor = a.nowFn()
			}
			if ui.Button(c.Key("cal-next"), "下一周").Clicked() {
				a.calAnchor = a.calAnchor.AddDate(0, 0, 7)
			}
		})
		weekLabel := fmt.Sprintf("%s ~ %s", weekStart.Format("01-02"), weekEnd.AddDate(0, 0, -1).Format("01-02"))
		if sem := semesterWeekLabel(settings, weekStart); sem != "" {
			weekLabel += " · " + sem
		}
		ui.Text(c, weekLabel).FontSize(13).Bold()
	})

	// Day columns header + hourly grid (00:00 - 23:00)
	ui.ScrollHorizontal(c.Key("cal-hscroll")).FillWidth().Children(func() {
		ui.Column(c).MinWidth(760).FillWidth().Gap(4).Children(func() {
			// Header row
			ui.Row(c).FillWidth().Gap(4).Children(func() {
				ui.Box(c).Width(48)
				for dayIdx := range 7 {
					d := weekStart.AddDate(0, 0, dayIdx)
					ui.Column(c).Grow(1).Padding(4).Radius(6).Background(theme.Surface).AlignItems(ui.Center).Children(func() {
						ui.Text(c, weekdayLabel(d)).FontSize(12).Bold()
						ui.Text(c, d.Format("01/02")).FontSize(11).TextColor(theme.TextMuted)
					})
				}
			})

			for hour := range 24 {
				h := hour
				ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Stretch).Children(func() {
					ui.Box(c).Width(48).PaddingY(6).Children(func() {
						ui.Textf(c, "%02d:00", h).FontSize(11).TextColor(theme.TextMuted)
					})
					for dayIdx := range 7 {
						d := weekStart.AddDate(0, 0, dayIdx)
						slotStart := time.Date(d.Year(), d.Month(), d.Day(), h, 0, 0, 0, weekStart.Location())
						slotEnd := slotStart.Add(time.Hour)
						dateStr := d.Format(shared.DateLayout)

						var blocks []shared.Occurrence
						var taskDots []shared.Occurrence
						for _, occ := range occs {
							if occ.Type == shared.TypeTask {
								if !occ.Start.Before(slotStart) && occ.Start.Before(slotEnd) {
									taskDots = append(taskDots, occ)
								}
								continue
							}
							occEnd := occ.End
							if occEnd.IsZero() {
								occEnd = occ.Start.Add(30 * time.Minute)
							}
							if occ.Start.Before(slotEnd) && occEnd.After(slotStart) {
								blocks = append(blocks, occ)
							}
						}

						cellKey := fmt.Sprintf("cell-%s-%02d", dateStr, h)
						if len(blocks) > 0 {
							ui.Column(c).Grow(1).MinHeight(36).Gap(2).Children(func() {
								for bi, occ := range blocks {
									bg := ui.Hex("#DBEAFE")
									fg := ui.Hex("#1E3A8A")
									if occ.Type == shared.TypeOther {
										bg = ui.Hex("#CCFBF1")
										fg = ui.Hex("#115E59")
									}
									itemCopy := occ
									ui.ButtonBase(c.Key(fmt.Sprintf("%s-b%d", cellKey, bi))).FillWidth().Padding(4).Radius(6).Background(bg).
										Label(occ.Title).OnClick(func() {
										if src, ok := byID[itemCopy.ItemID]; ok {
											a.openEditEditor(ctx, src)
										}
									}).Children(func() {
										ui.Text(c, occ.Title).FontSize(11).Bold().TextColor(fg).MaxLines(1)
									})
								}
								for _, td := range taskDots {
									ui.Text(c, "• "+td.Title).FontSize(10).TextColor(ui.Hex("#B45309")).MaxLines(1)
								}
							})
						} else {
							slotLabel := fmt.Sprintf("新建 %s %02d:00", dateStr, h)
							ui.ButtonBase(c.Key(cellKey)).Grow(1).MinHeight(36).Padding(4).Radius(6).
								Border(1, theme.Border).Background(theme.Background).
								Label(slotLabel).OnClick(func() {
								a.openNewEditor(ctx, shared.TypeOther, fmt.Sprintf("%sT%02d:00", dateStr, h))
							}).Children(func() {
								ui.Column(c).FillWidth().Gap(2).Children(func() {
									for _, td := range taskDots {
										ui.Text(c, "• "+td.Title).FontSize(10).Bold().TextColor(ui.Hex("#D97706")).MaxLines(1)
									}
								})
							})
						}
					}
				})
			}
		})
	})
}
