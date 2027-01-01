package fleet

import (
	"fmt"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-ui/pkg/nsgoui"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

type coreVal struct {
	I int
	V float64
}

func (s *Store) realtimePage(cx *core.Scope) core.Node {
	return s.scrollPage(
		// control strip
		core.HStack(core.Style{Gap: 12, AlignItems: core.AlignCenter},
			pill("最近 60 秒", core.ColorAccent, core.ColorAccent.WithAlpha(0.14)),
			core.Text{ContentFunc: func() string {
				rt := s.rt.Get()
				if s.hostID.Get() != "" {
					return fmt.Sprintf("SSH 采集 · %d 个采样点 · 最近更新 %s", len(rt.Points), fmtClock(rt.Ts))
				}
				return fmt.Sprintf("每 2 秒刷新 · %d 个采样点 · 最近更新 %s", len(rt.Points), fmtClock(rt.Ts))
			}, Style: core.Style{FontSize: 12, Color: core.ColorTextMuted}},
			core.Spacer(),
			nsgoui.Switch{
				Label:    "暂停刷新",
				TestID:   "rt-pause",
				Size:     ui.SizeSmall,
				Checked:  func() bool { return s.rtPaused.Get() },
				OnChange: func(v bool) { s.rtPaused.Set(v) },
			},
			core.Text{ContentFunc: func() string {
				if s.rtPaused.Get() {
					return "已暂停"
				}
				return "实时刷新中"
			}, Style: core.Style{FontSize: 12, Color: core.ColorTextMuted}},
			nsgoui.Button{Text: "立即刷新", Variant: ui.ButtonSecondary, Size: ui.SizeSmall, TestID: "rt-refresh",
				OnPress: func() { s.loadRealtime() }},
		),
		// live charts
		core.HStack(core.Style{Gap: 16, AlignItems: core.AlignStretch},
			flexGrow(s.rtChartCard(cx, "CPU 占用", "最近 60 秒逐秒采样", func(p RealtimePoint) float64 { return p.CPUPct }, func() core.Color { return seriesColor(cx, 1) }, true), 1),
			flexGrow(s.rtChartCard(cx, "内存占用", "物理内存水位", func(p RealtimePoint) float64 { return p.MemPct }, func() core.Color { return seriesColor(cx, 0) }, false), 1),
		),
		// cpu + system
		core.HStack(core.Style{Gap: 16, AlignItems: core.AlignStretch},
			flexGrow(s.coresCard(), 1.5),
			flexGrow(s.rtSystemCard(), 1),
		),
		// live process table
		s.rtProcessCard(),
	)
}

func (s *Store) rtChartCard(cx *core.Scope, title, desc string, pick func(RealtimePoint) float64, color func() core.Color, area bool) core.Node {
	points := func() [][2]float64 {
		pts := s.rt.Get().Points
		out := make([][2]float64, 0, len(pts))
		for _, p := range pts {
			out = append(out, [2]float64{p.Ts, pick(p)})
		}
		return out
	}
	stat := func(kind int) float64 {
		pts := s.rt.Get().Points
		if len(pts) == 0 {
			return 0
		}
		switch kind {
		case 0:
			return pick(pts[len(pts)-1])
		case 1:
			sum := 0.0
			for _, p := range pts {
				sum += pick(p)
			}
			return sum / float64(len(pts))
		default:
			m := 0.0
			for _, p := range pts {
				m = max(m, pick(p))
			}
			return m
		}
	}
	return cardRaw(
		core.HStack(core.Style{Gap: 12, AlignItems: core.AlignCenter},
			core.VStack(core.Style{Gap: 2, FlexGrow: 1},
				core.Text{Content: title, Style: core.Style{FontSize: 14.5, FontWeight: core.FontWeightSemibold, Color: core.ColorText}},
				core.Text{Content: desc, Style: core.Style{FontSize: 12, Color: core.ColorTextMuted}},
			),
			core.HStack(core.Style{Gap: 20},
				s.chartStat("当前", func() string { return fmt.Sprintf("%.1f%%", stat(0)) }),
				s.chartStat("均值", func() string { return fmt.Sprintf("%.1f%%", stat(1)) }),
				s.chartStat("峰值", func() string { return fmt.Sprintf("%.1f%%", stat(2)) }),
			),
		),
		core.View{Style: core.Style{Height: core.Pt(200)}, Children: []core.Node{
			lineChart(cx, lineChartCfg{
				TestID:    "rt-plot-" + title,
				Label:     title + "实时曲线",
				Points:    points,
				Color:     color,
				YMax:      func() float64 { return 100 },
				YMaxIsPct: true,
				FmtVal:    func(v float64) string { return fmt.Sprintf("%.1f%%", v) },
				TitleOf:   func(ts float64) string { return fmtClock(ts) },
				Height:    192,
				XTicks:    5,
				Area:      area,
				Smooth:    true,
			}),
		}},
	)
}

func (s *Store) coresCard() core.Node {
	cores := func() []coreVal {
		sys := s.rt.Get().System
		list := sys.CPUCores
		if len(list) == 0 {
			list = s.overview.Get().System.CPUCores
		}
		out := make([]coreVal, len(list))
		for i, v := range list {
			out[i] = coreVal{I: i, V: v}
		}
		return out
	}
	return card("处理器核心", "逐核利用率（实时）", nil,
		core.HStack(core.Style{Gap: 18, AlignItems: core.AlignCenter},
			core.Text{ContentFunc: func() string {
				sys := s.rt.Get().System
				temp := "温度 —"
				if sys.TempCPU != nil && *sys.TempCPU > 0 {
					temp = fmt.Sprintf("温度 %.0f°C", *sys.TempCPU)
				}
				freq := "频率 —"
				if sys.CPUFreq > 0 {
					f := sys.CPUFreq
					if f > 100 {
						f /= 1000
					}
					freq = fmt.Sprintf("频率 %.2f GHz", f)
				}
				return temp + " · " + freq
			}, Style: core.Style{FontSize: 12, Color: core.ColorTextMuted}},
			core.Spacer(),
			core.Text{ContentFunc: func() string {
				return fmt.Sprintf("%d 核 · 负载 %.2f", len(cores()), s.rt.Get().System.Load1)
			}, Style: core.Style{FontSize: 12, FontFamily: ui.Mono, Color: core.ColorTextMuted}},
		),
		core.Show{
			When: func() bool { return len(cores()) > 0 },
			Then: func(*core.Scope) core.Node {
				return core.View{
					Style: core.Style{Direction: core.Row, Wrap: core.Wrap, ColumnGap: 22, RowGap: 9},
					Children: []core.Node{
						core.Each(cores, func(c coreVal) int { return c.I }, func(cx *core.Scope, item func() coreVal, index func() int) core.Node {
							return core.HStack(core.Style{Gap: 9, Width: core.Pct(46), MinWidth: core.Pt(150)},
								core.Text{ContentFunc: func() string { return fmt.Sprintf("核 %d", item().I) }, Style: core.Style{Width: core.Pt(36), FontSize: 11.5, FontFamily: ui.Mono, Color: core.ColorTextMuted}},
								core.View{Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)}, Children: []core.Node{
									barReactive(func() float64 { return item().V / 100 }, func() core.Color {
										v := item().V
										switch {
										case v >= 90:
											return core.ColorDanger
										case v >= 70:
											return core.ColorWarning
										default:
											return seriesColor(s.cx, 1)
										}
									}, 6),
								}},
								core.Text{ContentFunc: func() string { return fmt.Sprintf("%.0f%%", item().V) }, Style: core.Style{Width: core.Pt(38), FontSize: 11.5, FontFamily: ui.Mono, FontVariant: core.FontTabularNums, TextAlign: core.TextAlignEnd, Color: core.ColorText}},
							)
						}),
					},
				}
			},
			Else: func(*core.Scope) core.Node {
				return emptyState("该主机未上报逐核利用率（远程主机或虚拟化环境）")
			},
		},
	)
}

func (s *Store) rtSystemCard() core.Node {
	sys := func() SystemStats {
		rt := s.rt.Get().System
		if rt.Ts == 0 {
			return s.overview.Get().System
		}
		return rt
	}
	val := func(fn func() string) core.Node {
		return core.Text{ContentFunc: fn, Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium, Color: core.ColorText, FontVariant: core.FontTabularNums}}
	}
	return card("系统状态", "实时采样快照", nil,
		core.VStack(core.Style{Gap: 8},
			kvRow("CPU 占用", val(func() string { return fmt.Sprintf("%.1f%%", sys().CPUPct) })),
			kvRow("内存占用", val(func() string {
				return fmt.Sprintf("%.1f%% · %s / %s", sys().MemPct, fmtBytes(sys().MemUsed), fmtBytes(sys().MemTotal))
			})),
			core.Show{
				When: func() bool { return s.hostID.Get() != "" },
				Then: func(*core.Scope) core.Node {
					return kvRow("交换区占用", val(func() string { return fmt.Sprintf("%.1f%%", sys().SwapPct) }))
				},
				Else: func(*core.Scope) core.Node {
					return kvRow("提交内存", val(func() string { return fmt.Sprintf("%.0f%%", sys().CommitPct) }))
				},
			},
			kvRow("系统缓存", val(func() string { return fmtBytes(sys().CacheBytes) })),
			kvRow("磁盘读写", val(func() string { return fmtBps(sys().DiskReadBps) + " / " + fmtBps(sys().DiskWriteBps) })),
			kvRow("网络收发", val(func() string { return fmtBps(sys().NetRecvBps) + " / " + fmtBps(sys().NetSentBps) })),
			kvRow("进程 / 连接", val(func() string { return fmt.Sprintf("%s / %s", fmtCount(sys().ProcsTotal), fmtCount(sys().NetConns)) })),
			core.Show{
				When: func() bool { return s.hostID.Get() != "" },
				Then: func(*core.Scope) core.Node {
					return kvRow("运行进程", val(func() string { return fmtCount(sys().ProcsRunning) }))
				},
				Else: func(*core.Scope) core.Node {
					return kvRow("系统句柄", val(func() string { return fmtCount(sys().HandleCount) }))
				},
			},
		),
	)
}

func (s *Store) rtProcessCard() core.Node {
	procs := func() []ProcessInfo {
		list := s.rt.Get().Processes
		q := strings.ToLower(strings.TrimSpace(s.rtFilter.Get()))
		out := make([]ProcessInfo, 0, len(list))
		for _, p := range list {
			if q != "" && !strings.Contains(strings.ToLower(p.Name), q) && !strings.Contains(fmt.Sprint(p.Pid), q) {
				continue
			}
			out = append(out, p)
		}
		sort := s.rtSort.Get()
		slices.SortStableFunc(out, func(a, b ProcessInfo) int {
			key := func(p ProcessInfo) float64 {
				switch sort {
				case "mem":
					return p.MemRss
				case "io_read":
					return p.IoReadBps
				case "io_write":
					return p.IoWriteBps
				case "io":
					return p.IoReadBps + p.IoWriteBps
				default:
					return p.CPUPct
				}
			}
			return cmpFloat(key(b), key(a))
		})
		if len(out) > 60 {
			out = out[:60]
		}
		return out
	}
	totalMem := func() float64 {
		if t := s.rt.Get().System.MemTotal; t > 0 {
			return t
		}
		return s.overview.Get().System.MemTotal
	}
	return cardRaw(
		core.HStack(core.Style{Gap: 12, AlignItems: core.AlignCenter},
			core.VStack(core.Style{Gap: 2, FlexGrow: 1},
				core.Text{Content: "进程实时排行", Style: core.Style{FontSize: 14.5, FontWeight: core.FontWeightSemibold, Color: core.ColorText}},
				core.Text{ContentFunc: func() string {
					if s.hostID.Get() != "" {
						return fmt.Sprintf("Top 60 · 当前显示 %d 项 · SSH 采集", len(procs()))
					}
					return fmt.Sprintf("Top 60 · 当前显示 %d 项 · 每 2 秒刷新", len(procs()))
				}, Style: core.Style{FontSize: 12, Color: core.ColorTextMuted}},
			),
			core.View{Style: core.Style{Width: core.Pt(210)}, Children: []core.Node{nsgoui.Input{
				Label: "筛选实时进程", TestID: "rt-filter", Placeholder: "筛选进程名或 PID…",
				Value: s.rtFilter.Get, OnChange: s.rtFilter.Set,
				Style: core.Style{Height: core.Pt(30), FontSize: 12.5},
			}}},
			segmentedControl("实时排序", func() string { return s.rtSort.Get() }, func(v string) { s.rtSort.Set(v) },
				[]segItem{{"cpu", "CPU"}, {"mem", "内存"}, {"io_read", "读取"}, {"io_write", "写入"}, {"io", "综合 IO"}}),
		),
		core.HStack(core.Style{Gap: 8, Padding: core.Symmetric(4, 8)},
			core.Text{Content: "进程", Style: tableHeadStyle().Merge(core.Style{FlexGrow: 1.5, FlexBasis: core.Pt(0)})},
			core.Text{Content: "PID", Style: tableHeadStyle().Merge(core.Style{Width: core.Pt(58)})},
			core.Text{Content: "CPU", Style: tableHeadStyle().Merge(core.Style{Width: core.Pt(56), TextAlign: core.TextAlignEnd})},
			core.Text{Content: "内存", Style: tableHeadStyle().Merge(core.Style{Width: core.Pt(78), TextAlign: core.TextAlignEnd})},
			core.Text{Content: "内存占比", Style: tableHeadStyle().Merge(core.Style{Width: core.Pt(96)})},
			core.Text{Content: "线程", Style: tableHeadStyle().Merge(core.Style{Width: core.Pt(44), TextAlign: core.TextAlignEnd})},
			core.Text{Content: "句柄", Style: tableHeadStyle().Merge(core.Style{Width: core.Pt(56), TextAlign: core.TextAlignEnd})},
			core.Text{Content: "读取", Style: tableHeadStyle().Merge(core.Style{Width: core.Pt(78), TextAlign: core.TextAlignEnd})},
			core.Text{Content: "写入", Style: tableHeadStyle().Merge(core.Style{Width: core.Pt(78), TextAlign: core.TextAlignEnd})},
			core.Text{Content: "用户", Style: tableHeadStyle().Merge(core.Style{Width: core.Pt(104)})},
		),
		core.Each(procs, func(p ProcessInfo) int { return p.Pid }, func(cx *core.Scope, item func() ProcessInfo, index func() int) core.Node {
			return core.View{
				Style: core.Style{
					Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8,
					Padding: core.Symmetric(7, 8), CornerRadius: 8,
					Hover: &core.Style{Background: core.ColorSurfaceHover},
				},
				Children: []core.Node{
					core.HStack(core.Style{Gap: 8, FlexGrow: 1.5, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)},
						core.Text{ContentFunc: func() string { return fmt.Sprint(index() + 1) }, Style: core.Style{Width: core.Pt(18), FontSize: 11, FontFamily: ui.Mono, Color: ui.ColorFaint}},
						core.Text{ContentFunc: func() string { return item().Name }, Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium, Color: core.ColorText}, MaxLines: 1},
					),
					core.Text{ContentFunc: func() string { return fmt.Sprint(item().Pid) }, Style: core.Style{Width: core.Pt(58), FontSize: 12, FontFamily: ui.Mono, Color: core.ColorTextMuted}},
					core.Text{ContentFunc: func() string { return fmt.Sprintf("%.1f%%", item().CPUPct) }, Style: core.Style{Width: core.Pt(56), FontSize: 12, FontFamily: ui.Mono, FontVariant: core.FontTabularNums, TextAlign: core.TextAlignEnd, Color: core.ColorText}},
					core.Text{ContentFunc: func() string { return fmtBytes(item().MemRss) }, Style: core.Style{Width: core.Pt(78), FontSize: 12, FontFamily: ui.Mono, FontVariant: core.FontTabularNums, TextAlign: core.TextAlignEnd, Color: core.ColorText}},
					core.View{Style: core.Style{Width: core.Pt(96)}, Children: []core.Node{
						barReactive(func() float64 { return ratio(item().MemRss, totalMem()) }, func() core.Color { return seriesColor(s.cx, 0) }, 6),
					}},
					core.Text{ContentFunc: func() string { return fmt.Sprintf("%.0f", item().Threads) }, Style: core.Style{Width: core.Pt(44), FontSize: 12, FontFamily: ui.Mono, TextAlign: core.TextAlignEnd, Color: core.ColorTextMuted}},
					core.Text{ContentFunc: func() string { return fmtCount(item().Handles) }, Style: core.Style{Width: core.Pt(56), FontSize: 12, FontFamily: ui.Mono, TextAlign: core.TextAlignEnd, Color: core.ColorTextMuted}},
					core.Text{ContentFunc: func() string { return fmtBps(item().IoReadBps) }, Style: core.Style{Width: core.Pt(78), FontSize: 11.5, FontFamily: ui.Mono, TextAlign: core.TextAlignEnd, Color: core.ColorTextMuted}},
					core.Text{ContentFunc: func() string { return fmtBps(item().IoWriteBps) }, Style: core.Style{Width: core.Pt(78), FontSize: 11.5, FontFamily: ui.Mono, TextAlign: core.TextAlignEnd, Color: core.ColorTextMuted}},
					core.Text{ContentFunc: func() string {
						u := item().Username
						if i := strings.LastIndexAny(u, "\\/"); i >= 0 && i+1 < len(u) {
							u = u[i+1:]
						}
						if u == "" {
							return "—"
						}
						return u
					}, Style: core.Style{Width: core.Pt(104), FontSize: 11.5, Color: core.ColorTextMuted}, MaxLines: 1},
				},
			}
		}),
		core.Show{When: func() bool { return len(procs()) == 0 }, Then: func(*core.Scope) core.Node { return emptyState("暂无进程数据") }},
	)
}

var _ = lucide.Activity
