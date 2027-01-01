package fleet

import (
	"fmt"
	"slices"

	"github.com/nsgo-dev/nsgo-ui/pkg/nsgoui"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

var appsRanges = []segItem{
	{"today", "今日"}, {"7d", "近 7 天"}, {"30d", "近 30 天"}, {"month", "本月"}, {"year", "今年"},
}

func (s *Store) appsPage(cx *core.Scope) core.Node {
	return s.scrollPage(
		core.HStack(core.Style{Gap: 12, AlignItems: core.AlignCenter},
			segmentedControl("统计区间", func() string { return s.appsRangeKey.Get() }, func(v string) { s.appsRangeKey.Set(v) }, appsRanges),
			core.Text{ContentFunc: func() string {
				r := s.appsRange.Get()
				if r.Start == "" {
					return ""
				}
				if r.Start == r.End {
					return r.Start
				}
				return r.Start + " 至 " + r.End
			}, Style: core.Style{FontSize: 12, FontFamily: ui.Mono, Color: core.ColorTextMuted}},
			core.Spacer(),
			core.Show{When: func() bool { return s.appsLoading.Get() }, Then: func(*core.Scope) core.Node {
				return core.Text{Content: "正在加载…", Style: core.Style{FontSize: 12, Color: core.ColorTextMuted}}
			}},
			nsgoui.Button{Text: "导出 CSV", Icon: lucide.Download, Variant: ui.ButtonSecondary, Size: ui.SizeSmall, TestID: "apps-export",
				OnPress: s.exportAppsCSV},
			nsgoui.Button{Text: "刷新", Variant: ui.ButtonGhost, Size: ui.SizeSmall, TestID: "apps-refresh",
				OnPress: func() { s.loadApps() }},
		),
		// KPI tiles
		core.HStack(core.Style{Gap: 12, AlignItems: core.AlignStretch},
			s.appsStatTile(lucide.Timer, seriesColor(cx, 0), "区间总时长", func() string { return fmtDur(s.appsRange.Get().TotalSeconds) },
				func() string {
					return fmt.Sprintf("%d 个应用 · %d 天有记录", len(s.appsRange.Get().Apps), len(s.appsRange.Get().Days))
				}),
			s.appsStatTile(lucide.Calendar, seriesColor(cx, 1), "日均时长", func() string {
				r := s.appsRange.Get()
				if len(r.Days) == 0 {
					return "—"
				}
				return fmtDur(r.TotalSeconds / float64(len(r.Days)))
			}, func() string {
				r := s.appsRange.Get()
				active := 0
				for _, d := range r.Days {
					if d.Seconds > 0 {
						active++
					}
				}
				return fmt.Sprintf("活跃 %d 天 / 共 %d 天", active, len(r.Days))
			}),
			s.appsStatTile(lucide.AppWindow, seriesColor(cx, 3), "使用最多的应用", func() string {
				apps := s.appsRange.Get().Apps
				if len(apps) == 0 {
					return "—"
				}
				return truncateRunes(apps[0].AppName, 10)
			}, func() string {
				apps := s.appsRange.Get().Apps
				if len(apps) == 0 {
					return "暂无数据"
				}
				return fmtDur(apps[0].Seconds) + " · 占比 " + fmt.Sprintf("%.0f%%", ratio(apps[0].Seconds, s.appsRange.Get().TotalSeconds)*100)
			}),
			s.appsStatTile(lucide.Radio, seriesColor(cx, 4), "当前前台应用", func() string {
				cur := s.appsRange.Get().Current
				if cur.App == "" {
					return "—"
				}
				return truncateRunes(cur.App, 10)
			}, func() string {
				cur := s.appsRange.Get().Current
				if cur.Title == "" {
					return "暂无前台窗口数据"
				}
				return truncateRunes(cur.Title, 26)
			}),
		),
		// ranking + daily trend
		core.HStack(core.Style{Gap: 16, AlignItems: core.AlignStretch},
			flexGrow(s.appsRankCard(), 1.25),
			flexGrow(s.appsDailyCard(cx), 1),
		),
		// hourly + calendar
		core.HStack(core.Style{Gap: 16, AlignItems: core.AlignStretch},
			flexGrow(s.appsHourlyCard(cx), 1),
			flexGrow(s.appsCalendarCard(cx), 1.15),
		),
	)
}

func (s *Store) appsStatTile(icon func() *core.SVG, tint core.Color, label string, value func() string, sub func() string) core.Node {
	return core.View{
		Style: core.Style{
			FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0),
			Background: core.ColorSurface, BorderWidth: 1, BorderColor: core.ColorBorder,
			CornerRadius: cRadiusCard, Padding: core.Symmetric(14, 16), Gap: 7, Direction: core.Column,
		},
		Children: []core.Node{
			core.HStack(core.Style{Gap: 9},
				iconBox(icon, tint, tint.WithAlpha(0.14), 30),
				core.Text{Content: label, Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium, Color: core.ColorTextMuted}},
			),
			core.Text{ContentFunc: value, Style: core.Style{FontSize: 23, LineHeight: 28, FontWeight: core.FontWeightSemibold, Color: core.ColorText, FontVariant: core.FontTabularNums, LetterSpacing: -0.3}, MaxLines: 1},
			core.Text{ContentFunc: sub, Style: core.Style{FontSize: 11.5, Color: core.ColorTextMuted}, MaxLines: 1},
		},
	}
}

func (s *Store) appsRankCard() core.Node {
	rows := func() []AppRangeRow {
		list := slices.Clone(s.appsRange.Get().Apps)
		slices.SortStableFunc(list, func(a, b AppRangeRow) int { return cmpFloat(b.Seconds, a.Seconds) })
		if len(list) > 12 {
			list = list[:12]
		}
		return list
	}
	total := func() float64 { return s.appsRange.Get().TotalSeconds }
	return card("应用排行", "按累计前台使用时长", nil,
		core.Each(rows, func(a AppRangeRow) string { return a.AppKey }, func(cx *core.Scope, item func() AppRangeRow, index func() int) core.Node {
			return core.VStack(core.Style{Gap: 5, Padding: core.Symmetric(5, 2)},
				core.HStack(core.Style{Gap: 8, AlignItems: core.AlignCenter},
					core.Text{ContentFunc: func() string { return fmt.Sprint(index() + 1) }, Style: core.Style{Width: core.Pt(18), FontSize: 11, FontFamily: ui.Mono, Color: ui.ColorFaint}},
					core.Text{ContentFunc: func() string { return item().AppName }, Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium, Color: core.ColorText, FlexGrow: 1}, MaxLines: 1},
					core.Text{ContentFunc: func() string {
						return fmt.Sprintf("%.0f%%", ratio(item().Seconds, total())*100)
					}, Style: core.Style{FontSize: 11.5, FontFamily: ui.Mono, Color: core.ColorTextMuted}},
					core.Text{ContentFunc: func() string { return fmtDur(item().Seconds) }, Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightSemibold, FontFamily: ui.Mono, FontVariant: core.FontTabularNums, Color: core.ColorText}},
				),
				barReactive(func() float64 { return ratio(item().Seconds, total()) }, func() core.Color {
					if index() == 0 {
						return seriesColor(s.cx, 0)
					}
					return seriesColor(s.cx, 1).WithAlpha(0.75)
				}, 5),
			)
		}),
		core.Show{When: func() bool { return len(rows()) == 0 }, Then: func(*core.Scope) core.Node { return emptyState("该区间暂无应用使用记录") }},
	)
}

func (s *Store) appsDailyCard(cx *core.Scope) core.Node {
	days := func() []DaySeconds { return s.appsRange.Get().Days }
	values := func() []float64 {
		ds := days()
		out := make([]float64, len(ds))
		for i, d := range ds {
			out[i] = d.Seconds / 60 // minutes
		}
		return out
	}
	labels := func() []string {
		ds := days()
		out := make([]string, len(ds))
		step := 1
		if len(ds) > 14 {
			step = (len(ds) + 7) / 8
		}
		for i, d := range ds {
			if i%step == 0 || i == len(ds)-1 {
				if len(d.Day) >= 10 {
					out[i] = d.Day[5:]
				} else {
					out[i] = d.Day
				}
			}
		}
		return out
	}
	return cardRaw(
		core.VStack(core.Style{Gap: 2},
			core.Text{Content: "每日使用时长", Style: core.Style{FontSize: 14.5, FontWeight: core.FontWeightSemibold, Color: core.ColorText}},
			core.Text{ContentFunc: func() string {
				ds := days()
				if len(ds) == 0 {
					return "区间内每日累计"
				}
				peak := ds[0]
				for _, d := range ds {
					if d.Seconds > peak.Seconds {
						peak = d
					}
				}
				return fmt.Sprintf("%d 天 · 最高 %s（%s）", len(ds), fmtDur(peak.Seconds), peak.Day[5:])
			}, Style: core.Style{FontSize: 12, Color: core.ColorTextMuted}},
		),
		core.Show{
			When: func() bool { return len(days()) > 0 },
			Then: func(*core.Scope) core.Node {
				return barChart(cx, barChartCfg{
					TestID: "apps-daily-chart",
					Label:  "每日使用时长",
					Values: values,
					Labels: labels,
					FmtVal: func(v float64) string { return fmtDurShort(v * 60) },
					TitleOf: func(i int) string {
						ds := days()
						if i >= 0 && i < len(ds) {
							return ds[i].Day + " · " + fmtDur(ds[i].Seconds)
						}
						return ""
					},
					Color:     func() core.Color { return seriesColor(cx, 1) },
					Height:    230,
					MaxBand:   34,
					PadInner:  0.32,
					ShowLabel: true,
				})
			},
			Else: func(*core.Scope) core.Node {
				return core.View{Style: core.Style{Height: core.Pt(220), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, Children: []core.Node{
					core.Text{Content: "该区间暂无每日记录", Style: core.Style{FontSize: 12.5, Color: core.ColorTextMuted}},
				}}
			},
		},
	)
}

func (s *Store) appsHourlyCard(cx *core.Scope) core.Node {
	hours := func() []HourStat {
		h := s.appsHourly.Get().Hours
		if len(h) == 24 {
			return h
		}
		out := make([]HourStat, 24)
		for i := range out {
			out[i].Hour = i
		}
		return out
	}
	values := func() []float64 {
		hs := hours()
		out := make([]float64, len(hs))
		for i, h := range hs {
			out[i] = h.Seconds / 60
		}
		return out
	}
	labels := func() []string {
		hs := hours()
		out := make([]string, len(hs))
		for i, h := range hs {
			if h.Hour%3 == 0 {
				out[i] = fmt.Sprintf("%02d", h.Hour)
			}
		}
		return out
	}
	return cardRaw(
		core.VStack(core.Style{Gap: 2},
			core.Text{Content: "24 小时分布", Style: core.Style{FontSize: 14.5, FontWeight: core.FontWeightSemibold, Color: core.ColorText}},
			core.Text{ContentFunc: func() string {
				h := s.appsHourly.Get()
				if h.TotalSeconds <= 0 {
					return "当日各小时累计使用时长"
				}
				return fmt.Sprintf("%s · 合计 %s", h.Day, fmtDur(h.TotalSeconds))
			}, Style: core.Style{FontSize: 12, Color: core.ColorTextMuted}},
		),
		barChart(cx, barChartCfg{
			TestID: "apps-hourly-chart",
			Label:  "24 小时应用使用分布",
			Values: values,
			Labels: labels,
			FmtVal: func(v float64) string { return fmtDurShort(v * 60) },
			TitleOf: func(i int) string {
				hs := hours()
				if i >= 0 && i < len(hs) {
					h := hs[i]
					title := fmt.Sprintf("%02d:00–%02d:00 · %s", h.Hour, (h.Hour+1)%24, fmtDur(h.Seconds))
					if len(h.Top) > 0 {
						title += " · " + h.Top[0].AppName
					}
					return title
				}
				return ""
			},
			Color:     func() core.Color { return seriesColor(cx, 3) },
			Height:    210,
			MaxBand:   26,
			PadInner:  0.28,
			ShowLabel: true,
		}),
	)
}

func (s *Store) appsCalendarCard(cx *core.Scope) core.Node {
	days := func() []DaySeconds { return s.appsCalendar.Get() }
	return cardRaw(
		core.VStack(core.Style{Gap: 2},
			core.Text{Content: "52 周活跃日历", Style: core.Style{FontSize: 14.5, FontWeight: core.FontWeightSemibold, Color: core.ColorText}},
			core.Text{ContentFunc: func() string {
				list := days()
				if len(list) == 0 {
					return "过去一年的每日使用强度"
				}
				active, total := 0, 0.0
				for _, d := range list {
					if d.Seconds > 0 {
						active++
						total += d.Seconds
					}
				}
				return fmt.Sprintf("过去一年 · 活跃 %d 天 · 累计 %s", active, fmtDur(total))
			}, Style: core.Style{FontSize: 12, Color: core.ColorTextMuted}},
		),
		core.Show{
			When: func() bool { return len(days()) > 0 },
			Then: func(*core.Scope) core.Node {
				return core.View{Style: core.Style{Height: core.Pt(168)}, Children: []core.Node{
					calendarHeatmap(cx, days, 53, 160),
				}}
			},
			Else: func(*core.Scope) core.Node {
				return core.View{Style: core.Style{Height: core.Pt(140), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, Children: []core.Node{
					core.Text{Content: "暂无日历数据", Style: core.Style{FontSize: 12.5, Color: core.ColorTextMuted}},
				}}
			},
		},
		core.HStack(core.Style{Gap: 6, AlignItems: core.AlignCenter, JustifyContent: core.JustifyEnd},
			core.Text{Content: "少", Style: core.Style{FontSize: 10.5, Color: core.ColorTextMuted}},
			core.View{Style: core.Style{Width: core.Pt(10), Height: core.Pt(10), CornerRadius: 2.5, Background: core.ColorBorder.WithAlpha(0.45)}},
			core.View{Style: core.Style{Width: core.Pt(10), Height: core.Pt(10), CornerRadius: 2.5, Background: seriesColor(cx, 0).WithAlpha(0.28)}},
			core.View{Style: core.Style{Width: core.Pt(10), Height: core.Pt(10), CornerRadius: 2.5, Background: seriesColor(cx, 0).WithAlpha(0.5)}},
			core.View{Style: core.Style{Width: core.Pt(10), Height: core.Pt(10), CornerRadius: 2.5, Background: seriesColor(cx, 0).WithAlpha(0.75)}},
			core.View{Style: core.Style{Width: core.Pt(10), Height: core.Pt(10), CornerRadius: 2.5, Background: seriesColor(cx, 0)}},
			core.Text{Content: "多", Style: core.Style{FontSize: 10.5, Color: core.ColorTextMuted}},
		),
	)
}
