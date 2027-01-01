package fleet

import (
	"fmt"
	"slices"

	"github.com/nsgo-dev/nsgo-ui/pkg/nsgoui"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

func (s *Store) trendsPage(cx *core.Scope) core.Node {
	day := func() string { return s.trendDay.Get() }
	metric := func() string { return s.trendMetric.Get() }
	return s.scrollPage(
		core.HStack(core.Style{Gap: 8, AlignItems: core.AlignCenter},
			ui.IconButton{Icon: lucide.ChevronLeft, Label: "前一天", Size: 30, IconSize: 16, TestID: "trend-prev",
				OnPress: func() { s.trendDay.Set(shiftDay(s.trendDay.GetUntracked(), -1)) }},
			core.VStack(core.Style{Gap: 0, AlignItems: core.AlignCenter, Width: core.Pt(120)},
				core.Text{ContentFunc: func() string { return dayLabel(day()) }, Style: core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold, Color: core.ColorText}},
				core.Text{ContentFunc: func() string {
					if day() == todayStr() {
						return weekdayLabel(day()) + " · 今天"
					}
					return weekdayLabel(day())
				}, Style: core.Style{FontSize: 11, Color: core.ColorTextMuted}},
			),
			ui.IconButton{Icon: lucide.ChevronRight, Label: "后一天", Size: 30, IconSize: 16, TestID: "trend-next",
				Disabled: func() bool { return day() >= todayStr() },
				OnPress: func() {
					next := shiftDay(s.trendDay.GetUntracked(), 1)
					if next > todayStr() {
						next = todayStr()
					}
					s.trendDay.Set(next)
				}},
			nsgoui.Button{Text: "回到今天", Variant: ui.ButtonGhost, Size: ui.SizeSmall, TestID: "trend-today",
				Disabled: func() bool { return day() == todayStr() },
				OnPress:  func() { s.trendDay.Set(todayStr()) }},
			core.Spacer(),
			core.Text{ContentFunc: func() string {
				pk := s.peaks.Get()
				return fmt.Sprintf("%d 个活跃分钟 · %d 个快照", pk.Count, pk.SnapshotTotal)
			}, Style: core.Style{FontSize: 12, Color: core.ColorTextMuted}},
			segmentedControl("回溯指标", metric, func(v string) { s.trendMetric.Set(v) },
				[]segItem{{"cpu", "CPU"}, {"mem", "内存"}}),
		),
		s.trendMinutesCard(cx),
		core.HStack(core.Style{Gap: 16, AlignItems: core.AlignStretch},
			flexGrow(s.peakMinutesCard(), 1),
			flexGrow(s.snapshotsCard(), 1.1),
		),
	)
}

func (s *Store) trendMinutesCard(cx *core.Scope) core.Node {
	avgPoints := func() [][2]float64 {
		ms := s.peaks.Get().Minutes
		out := make([][2]float64, 0, len(ms))
		for _, m := range ms {
			v := m.CPUAvg
			if s.trendMetric.Get() == "mem" {
				v = m.MemAvg
			}
			out = append(out, [2]float64{m.Ts, v})
		}
		return out
	}
	maxPoints := func() [][2]float64 {
		ms := s.peaks.Get().Minutes
		out := make([][2]float64, 0, len(ms))
		for _, m := range ms {
			v := m.CPUMax
			if s.trendMetric.Get() == "mem" {
				v = m.MemMax
			}
			out = append(out, [2]float64{m.Ts, v})
		}
		return out
	}
	legend := func(label string, alpha float32, width core.Points, color core.Color) core.Node {
		return core.HStack(core.Style{Gap: 6},
			core.View{Style: core.Style{Width: core.Pt(14), Height: core.Pt(width), CornerRadius: 2, Background: color.WithAlpha(alpha)}},
			core.Text{Content: label, Style: core.Style{FontSize: 11.5, Color: core.ColorTextMuted}},
		)
	}
	return cardRaw(
		core.HStack(core.Style{Gap: 12, AlignItems: core.AlignCenter},
			core.VStack(core.Style{Gap: 2, FlexGrow: 1},
				core.Text{Content: "分钟聚合曲线", Style: core.Style{FontSize: 14.5, FontWeight: core.FontWeightSemibold, Color: core.ColorText}},
				core.Text{ContentFunc: func() string {
					m := "CPU 占用"
					if s.trendMetric.Get() == "mem" {
						m = "内存占用"
					}
					return dayLabel(s.trendDay.Get()) + " · " + m + " · 每分钟均值与峰值"
				}, Style: core.Style{FontSize: 12, Color: core.ColorTextMuted}},
			),
			core.HStack(core.Style{Gap: 14},
				legend("分钟均值", 1, 2.5, seriesColor(cx, 0)),
				legend("分钟峰值", 0.65, 1.5, seriesColor(cx, 1)),
			),
		),
		core.Show{
			When: func() bool { return len(s.peaks.Get().Minutes) > 0 },
			Then: func(*core.Scope) core.Node {
				return core.View{Style: core.Style{Height: core.Pt(268)}, Children: []core.Node{
					lineChart(cx, lineChartCfg{
						TestID:    "trend-minutes-plot",
						Label:     "分钟聚合曲线",
						Points:    avgPoints,
						MaxPoints: maxPoints,
						Color:     func() core.Color { return seriesColor(cx, 0) },
						MaxColor:  func() core.Color { return seriesColor(cx, 1) },
						YMax:      func() float64 { return 100 },
						YMaxIsPct: true,
						FmtVal:    func(v float64) string { return fmt.Sprintf("%.1f%%", v) },
						FmtMax:    func(v float64) string { return fmt.Sprintf("%.1f%%", v) },
						TitleOf:   func(ts float64) string { return fmtDateTime(ts) },
						Height:    260,
						XTicks:    7,
						Area:      true,
						Smooth:    false,
					}),
				}}
			},
			Else: func(*core.Scope) core.Node {
				return core.View{Style: core.Style{Height: core.Pt(220), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, Children: []core.Node{
					core.Text{ContentFunc: func() string {
						if s.peaksLoading.Get() {
							return "正在加载分钟聚合数据…"
						}
						return dayLabel(s.trendDay.Get()) + " 没有采样记录（该日无数据或超出保留期）"
					}, Style: core.Style{FontSize: 12.5, Color: core.ColorTextMuted}},
				}}
			},
		},
	)
}

func (s *Store) peakMinutesCard() core.Node {
	items := func() []MinuteStat {
		pk := s.peaks.Get()
		list := pk.Peaks.CPU
		if s.trendMetric.Get() == "mem" {
			list = pk.Peaks.Mem
		}
		out := slices.Clone(list)
		if len(out) > 8 {
			out = out[:8]
		}
		return out
	}
	valOf := func(m MinuteStat) (avg, peak float64) {
		if s.trendMetric.Get() == "mem" {
			return m.MemAvg, m.MemMax
		}
		return m.CPUAvg, m.CPUMax
	}
	return card("峰值分钟 Top 8", "按峰值排序 · 点击查看附近快照", nil,
		core.Each(items, func(m MinuteStat) int { return int(m.Ts) }, func(cx *core.Scope, item func() MinuteStat, index func() int) core.Node {
			return core.View{
				Role:   core.RoleButton,
				Label:  "查看该分钟附近快照",
				TestID: fmt.Sprintf("peak-%d", index()),
				OnPress: func(core.PressEvent) {
					s.loadNearSnapshots(item().Ts)
				},
				Style: core.Style{
					Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10,
					Padding: core.Symmetric(7, 8), CornerRadius: 8,
					Hover: &core.Style{Background: core.ColorSurfaceHover},
				},
				Children: []core.Node{
					core.Text{ContentFunc: func() string { return fmt.Sprint(index() + 1) }, Style: core.Style{Width: core.Pt(16), FontSize: 11, FontFamily: ui.Mono, Color: ui.ColorFaint}},
					core.Text{ContentFunc: func() string { return fmtHM(item().Ts) }, Style: core.Style{Width: core.Pt(46), FontSize: 12.5, FontFamily: ui.Mono, FontWeight: core.FontWeightMedium, Color: core.ColorText}},
					core.View{Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)}, Children: []core.Node{
						barReactive(func() float64 {
							_, peak := valOf(item())
							return peak / 100
						}, func() core.Color {
							_, peak := valOf(item())
							switch {
							case peak >= 95:
								return core.ColorDanger
							case peak >= 85:
								return core.ColorWarning
							default:
								return seriesColor(s.cx, 0)
							}
						}, 6),
					}},
					core.Text{ContentFunc: func() string {
						_, peak := valOf(item())
						return fmt.Sprintf("%.1f%%", peak)
					}, Style: core.Style{Width: core.Pt(56), FontSize: 12, FontFamily: ui.Mono, FontVariant: core.FontTabularNums, TextAlign: core.TextAlignEnd, Color: core.ColorText}},
					core.Text{ContentFunc: func() string {
						avg, _ := valOf(item())
						return fmt.Sprintf("均 %.1f%%", avg)
					}, Style: core.Style{Width: core.Pt(72), FontSize: 11, FontFamily: ui.Mono, TextAlign: core.TextAlignEnd, Color: core.ColorTextMuted}},
					core.View{Style: core.Style{Width: core.Pt(34), AlignItems: core.AlignEnd}, Children: []core.Node{
						core.Show{When: func() bool { return item().Snapshots > 0 }, Then: func(*core.Scope) core.Node {
							return core.View{Style: core.Style{Padding: core.Symmetric(2, 6), CornerRadius: 999, Background: core.ColorAccent.WithAlpha(0.14)}, Children: []core.Node{
								core.Text{ContentFunc: func() string { return fmt.Sprintf("%d", item().Snapshots) }, Style: core.Style{FontSize: 10.5, FontWeight: core.FontWeightMedium, Color: core.ColorAccent}},
							}}
						}},
					}},
				},
			}
		}),
		core.Show{When: func() bool { return len(items()) == 0 }, Then: func(*core.Scope) core.Node { return emptyState("当日没有峰值记录") }},
	)
}

func (s *Store) snapshotsCard() core.Node {
	items := func() []SnapshotSummary {
		list := s.snapshots.Get()
		if len(list) > 40 {
			list = list[:40]
		}
		return list
	}
	return card("回溯快照", "周期 / 高负载 / 手动留存 · 点击查看明细", nil,
		core.Show{
			When: func() bool { return len(items()) > 0 },
			Then: func(*core.Scope) core.Node {
				return core.Scroll{
					Style: core.Style{Height: core.Pt(360)},
					Children: []core.Node{
						core.Each(items, func(sn SnapshotSummary) int { return sn.ID }, func(cx *core.Scope, item func() SnapshotSummary, index func() int) core.Node {
							return core.View{
								Role:   core.RoleButton,
								Label:  "查看快照明细",
								TestID: fmt.Sprintf("snap-%d", index()),
								OnPress: func(core.PressEvent) {
									s.openSnapshot(item().ID)
								},
								Style: core.Style{
									Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10,
									Padding: core.Symmetric(8, 8), CornerRadius: 9,
									Hover: &core.Style{Background: core.ColorSurfaceHover},
								},
								Children: []core.Node{
									core.VStack(core.Style{Gap: 2, Width: core.Pt(52)},
										core.Text{ContentFunc: func() string { return fmtHM(item().Ts) }, Style: core.Style{FontSize: 13, FontFamily: ui.Mono, FontWeight: core.FontWeightMedium, Color: core.ColorText}},
										core.Text{ContentFunc: func() string { return fmt.Sprintf("#%d", item().ID) }, Style: core.Style{FontSize: 10, FontFamily: ui.Mono, Color: ui.ColorFaint}},
									),
									core.View{Style: core.Style{Width: core.Pt(48)}, Children: []core.Node{
										core.View{Style: core.Style{Padding: core.Symmetric(2, 7), CornerRadius: 999, AlignSelf: core.AlignStart}, StyleFunc: func() core.Style {
											col := core.ColorAccent
											if item().Trigger == "high" {
												col = core.ColorWarning
											}
											return core.Style{Padding: core.Symmetric(2, 7), CornerRadius: 999, Background: col.WithAlpha(0.14), AlignSelf: core.AlignStart}
										}, Children: []core.Node{
											core.Text{ContentFunc: func() string { return snapshotTriggerLabel(item().Trigger) }, StyleFunc: func() core.Style {
												col := core.ColorAccent
												if item().Trigger == "high" {
													col = core.ColorWarning
												}
												return core.Style{FontSize: 10.5, FontWeight: core.FontWeightMedium, Color: col}
											}},
										}},
									}},
									core.VStack(core.Style{Gap: 2, FlexGrow: 1, MinWidth: core.Pt(0)},
										core.Text{ContentFunc: func() string {
											if item().TopProc == "" {
												return fmt.Sprintf("%d 个进程", item().ProcCount)
											}
											return fmt.Sprintf("Top: %s · %d 个进程", item().TopProc, item().ProcCount)
										}, Style: core.Style{FontSize: 12, Color: core.ColorText}, MaxLines: 1},
										core.Text{ContentFunc: func() string {
											return fmt.Sprintf("CPU %.1f%% · 内存 %.1f%%", item().CPUPct, item().MemPct)
										}, Style: core.Style{FontSize: 11, FontFamily: ui.Mono, Color: core.ColorTextMuted}},
									),
									core.Icon{SVG: lucide.ChevronRight(), Style: core.Style{Width: core.Pt(14), Height: core.Pt(14), Color: ui.ColorFaint}},
								},
							}
						}),
					},
				}
			},
			Else: func(*core.Scope) core.Node {
				return emptyState("当日暂无回溯快照")
			},
		},
	)
}
