package fleet

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-ui/pkg/nsgoui"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

func (s *Store) overviewPage(cx *core.Scope) core.Node {
	return s.scrollPage(
		// hero: memory gauge | KPI grid | guard policy, all stretched to one
		// row height so no column leaves a hole under its cards.
		core.HStack(core.Style{Gap: 16, AlignItems: core.AlignStretch},
			fixedWidth(s.gaugeCard(), 296),
			flexGrow(s.kpiGrid(cx), 1),
			fixedWidth(s.policyCard(), 316),
		),
		s.trendCard(cx),
		core.HStack(core.Style{Gap: 16, AlignItems: core.AlignStretch},
			flexGrow(s.activityCard(cx), 1.7),
			core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Gap: 16, Direction: core.Column}, Children: []core.Node{
				s.currentAppCard(),
				s.recentEventsCard(),
				s.systemInfoCard(),
			}},
		),
	)
}

// ---- hero: memory gauge ----

func (s *Store) gaugeCard() core.Node {
	ov := func() Overview { return s.overview.Get() }
	return card("内存哨兵", "物理内存水位与清理动作", nil,
		core.VStack(core.Style{AlignItems: core.AlignCenter, Gap: 8},
			ringGauge(ringGaugeCfg{
				Size:  142,
				Value: func() float64 { return ov().Gauge.MemPct },
				Color: func() core.Color { return levelColor(ov().Gauge.Level) },
				Center: []core.Node{
					core.Text{
						ContentFunc: func() string { return fmt.Sprintf("%.1f%%", ov().Gauge.MemPct) },
						Style:       core.Style{FontSize: 26, LineHeight: 30, FontWeight: core.FontWeightSemibold, Color: core.ColorText, FontVariant: core.FontTabularNums, LetterSpacing: -0.5},
					},
					core.Text{Content: "物理内存", Style: core.Style{FontSize: 10.5, Color: core.ColorTextMuted}},
				},
			}),
			core.HStack(core.Style{Gap: 7, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
				core.View{
					StyleFunc: func() core.Style {
						col := levelColor(ov().Gauge.Level)
						return core.Style{
							Background: col.WithAlpha(0.14), CornerRadius: 999, Padding: core.Symmetric(2, 8),
						}
					},
					Children: []core.Node{
						core.Text{ContentFunc: func() string { return levelLabel(ov().Gauge.Level) }, StyleFunc: func() core.Style {
							return core.Style{FontSize: 10.5, FontWeight: core.FontWeightMedium, Color: levelColor(ov().Gauge.Level), WhiteSpace: core.WhiteSpaceNoWrap}
						}},
					},
				},
				core.Text{ContentFunc: func() string { return ov().Gauge.Advice }, Style: core.Style{FontSize: 11, Color: core.ColorTextMuted, FlexShrink: core.Shrink(1)}, MaxLines: 1},
			),
			// used / available / total
			core.View{Style: core.Style{Width: core.Pct(100)}, Children: []core.Node{
				core.HStack(core.Style{Gap: 4, Padding: core.Symmetric(8, 2), CornerRadius: 10, Background: ui.ColorInset},
					s.miniStat("已用", func() string { return fmtBytes(ov().Gauge.MemUsed) }, core.ColorText),
					vDivider(),
					s.miniStat("可用", func() string { return fmtBytes(ov().Gauge.MemAvailable) }, core.ColorSuccess),
					vDivider(),
					s.miniStat("总计", func() string { return fmtBytes(ov().Gauge.MemTotal) }, core.ColorTextMuted),
				),
			}},
		),
		core.Spacer(),
		// quick actions: one compact row pinned to the card's bottom edge
		core.HStack(core.Style{Gap: 6},
			nsgoui.Button{Text: "轻量回收", Variant: ui.ButtonPrimary, Size: ui.SizeSmall, Flex: 1, TestID: "act-light",
				Busy:     func() bool { return s.actionBusy.Get() == "light_recycle" },
				Disabled: func() bool { return s.hostID.Get() != "" },
				OnPress:  func() { s.askAction("light_recycle") }},
			nsgoui.Button{Text: "深度清理", Variant: ui.ButtonSecondary, Size: ui.SizeSmall, Flex: 1, TestID: "act-deep",
				Busy:     func() bool { return s.actionBusy.Get() == "deep_clean" },
				Disabled: func() bool { return s.hostID.Get() != "" },
				OnPress:  func() { s.askAction("deep_clean") }},
			nsgoui.Button{Text: "修剪缓存", Variant: ui.ButtonSecondary, Size: ui.SizeSmall, Flex: 1, TestID: "act-standby",
				Busy:     func() bool { return s.actionBusy.Get() == "standby_purge" },
				Disabled: func() bool { return s.hostID.Get() != "" },
				OnPress:  func() { s.askAction("standby_purge") }},
		),
	)
}

func (s *Store) miniStat(label string, val func() string, color core.Color) core.Node {
	return core.VStack(core.Style{Gap: 2, FlexGrow: 1, FlexBasis: core.Pt(0), AlignItems: core.AlignCenter},
		core.Text{Content: label, Style: core.Style{FontSize: 10.5, Color: core.ColorTextMuted}},
		core.Text{ContentFunc: val, Style: core.Style{FontSize: 11.5, FontWeight: core.FontWeightSemibold, Color: color, FontVariant: core.FontTabularNums, WhiteSpace: core.WhiteSpaceNoWrap}},
	)
}

// ---- hero: KPI grid ----

func (s *Store) kpiGrid(cx *core.Scope) core.Node {
	return core.View{
		Style: core.Style{Direction: core.Column, Gap: 12, AlignItems: core.AlignStretch},
		Children: []core.Node{
			core.HStack(core.Style{Gap: 12, AlignItems: core.AlignStretch, FlexGrow: 1, FlexBasis: core.Pt(0)},
				s.kpiCard(lucide.Cpu, seriesColor(cx, 1), func() string { return "CPU 占用" },
					func() string { return fmt.Sprintf("%.1f%%", s.overview.Get().System.CPUPct) },
					func() string {
						sys := s.overview.Get().System
						return fmt.Sprintf("负载 %.2f · %s 进程", sys.Load1, fmtCount(sys.ProcsTotal))
					},
					func() []float64 { return s.histCPU.Get() }, func() core.Color { return seriesColor(s.cx, 1) }, 100),
				s.kpiCard(lucide.HardDrive, seriesColor(cx, 2), func() string { return "系统盘占用" },
					func() string { return fmt.Sprintf("%.1f%%", s.overview.Get().System.DiskPct) },
					func() string { return "剩余 " + fmtBytes(s.overview.Get().System.DiskFree) },
					func() []float64 { return s.histDisk.Get() }, func() core.Color { return seriesColor(s.cx, 2) }, 100),
			),
			core.HStack(core.Style{Gap: 12, AlignItems: core.AlignStretch, FlexGrow: 1, FlexBasis: core.Pt(0)},
				s.kpiCard(lucide.Network, seriesColor(cx, 0), func() string { return "网络吞吐" },
					func() string { return fmtBps(s.overview.Get().System.NetRecvBps) },
					func() string {
						sys := s.overview.Get().System
						return fmt.Sprintf("↑ %s · 连接 %s", fmtBps(sys.NetSentBps), fmtCount(sys.NetConns))
					},
					func() []float64 { return s.histNet.Get() }, func() core.Color { return seriesColor(s.cx, 0) }, 0),
				s.kpiCard(lucide.Layers, seriesColor(cx, 3), func() string {
					if s.hostID.Get() != "" {
						return "系统缓存"
					}
					return "系统句柄 / 提交"
				},
					func() string {
						sys := s.overview.Get().System
						if s.hostID.Get() != "" {
							return fmtBytes(sys.CacheBytes)
						}
						return fmtCount(sys.HandleCount)
					},
					func() string {
						sys := s.overview.Get().System
						if s.hostID.Get() != "" {
							return fmt.Sprintf("交换区 %.1f%% · 进程 %s", sys.SwapPct, fmtCount(sys.ProcsTotal))
						}
						return fmt.Sprintf("提交 %.0f%% · 缓存 %s", sys.CommitPct, fmtBytes(sys.CacheBytes))
					},
					func() []float64 { return s.histHandle.Get() }, func() core.Color { return seriesColor(s.cx, 3) }, 0),
			),
		},
	}
}

func (s *Store) kpiCard(icon func() *core.SVG, tint core.Color, label func() string, value func() string, sub func() string, spark func() []float64, sparkColor func() core.Color, sparkMax float64) core.Node {
	return core.View{
		Style: core.Style{
			FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0),
			Background: core.ColorSurface, BorderWidth: 1, BorderColor: core.ColorBorder,
			CornerRadius: cRadiusCard, Padding: core.Symmetric(13, 16), Gap: 6, Direction: core.Column,
		},
		Children: []core.Node{
			core.HStack(core.Style{Gap: 9, AlignItems: core.AlignCenter},
				iconBox(icon, tint, tint.WithAlpha(0.14), 28),
				core.Text{ContentFunc: label, Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium, Color: core.ColorTextMuted, FlexGrow: 1}, MaxLines: 1},
			),
			core.Text{ContentFunc: value, Style: core.Style{FontSize: 26, LineHeight: 30, FontWeight: core.FontWeightSemibold, Color: core.ColorText, FontVariant: core.FontTabularNums, LetterSpacing: -0.4, WhiteSpace: core.WhiteSpaceNoWrap}, MaxLines: 1},
			core.Text{ContentFunc: sub, Style: core.Style{FontSize: 11.5, LineHeight: 15, Color: core.ColorTextMuted}, MaxLines: 1},
			core.Spacer(),
			sparkline(spark, sparkColor, 34, sparkMax),
		},
	}
}

// ---- hero: policy ----

func (s *Store) policyCard() core.Node {
	ov := func() Overview { return s.overview.Get() }
	node := card("守护策略", "阈值水位 · 冷却与最近动作", nil,
		// water level bar with threshold markers
		core.VStack(core.Style{Gap: 6},
			core.ZStack(core.Style{Width: core.Pct(100), Height: core.Pt(16), AlignItems: core.AlignCenter},
				core.View{
					Style: core.Style{Width: core.Pct(100), Height: core.Pt(8), CornerRadius: 4, Background: core.ColorBorder.WithAlpha(0.6), Overflow: core.Hidden},
					Children: []core.Node{
						core.View{
							Style: core.Style{Height: core.Pt(8), CornerRadius: 4},
							StyleFunc: func() core.Style {
								o := ov()
								return core.Style{Width: core.Pct(float32(math.Min(100, o.Gauge.MemPct))), Background: levelColor(o.Gauge.Level)}
							},
						},
					},
				},
				s.thresholdMark(func() float64 { return ov().Policy.Settings.PredictThresholdPct }, core.RGB(0x60a5fa)),
				s.thresholdMark(func() float64 { return ov().Policy.Settings.DeepThresholdPct }, core.ColorWarning),
				s.thresholdMark(func() float64 { return ov().Policy.Settings.EmergencyThresholdPct }, core.ColorDanger),
			),
			core.HStack(core.Style{JustifyContent: core.JustifySpaceBetween},
				core.Text{Content: "0%", Style: core.Style{FontSize: 10.5, FontFamily: ui.Mono, Color: ui.ColorFaint}},
				core.Text{ContentFunc: func() string {
					return fmt.Sprintf("当前 %.1f%%", ov().Gauge.MemPct)
				}, Style: core.Style{FontSize: 11, FontWeight: core.FontWeightMedium, FontVariant: core.FontTabularNums, Color: core.ColorText}},
				core.Text{Content: "100%", Style: core.Style{FontSize: 10.5, FontFamily: ui.Mono, Color: ui.ColorFaint}},
			),
		),
		// thresholds
		core.VStack(core.Style{Gap: 7},
			s.thresholdRow("预测预警", "达到后轻量回收", func() string { return fmt.Sprintf("%.0f%%", ov().Policy.Settings.PredictThresholdPct) }, core.RGB(0x60a5fa)),
			s.thresholdRow("深度清理", "工作集压缩 + Standby", func() string { return fmt.Sprintf("%.0f%%", ov().Policy.Settings.DeepThresholdPct) }, core.ColorWarning),
			s.thresholdRow("紧急保护", "忽略冷却立即执行", func() string { return fmt.Sprintf("%.0f%%", ov().Policy.Settings.EmergencyThresholdPct) }, core.ColorDanger),
		),
		divider(),
		// policy state
		core.VStack(core.Style{Gap: 4},
			kvText("策略状态", policyStateLabel(ov().Policy.State.State)),
			core.Text{ContentFunc: func() string {
				st := ov().Policy.State
				reason := st.Reason
				if reason == "" {
					reason = "等待下一次策略评估"
				}
				if st.NextInSec != nil && *st.NextInSec > 0 {
					reason += fmt.Sprintf("（剩余 %s）", fmtDur(*st.NextInSec))
				}
				return reason
			}, Style: core.Style{FontSize: 11.5, LineHeight: 16, Color: core.ColorTextMuted}, MaxLines: 2},
		),
		// last action
		core.VStack(core.Style{Gap: 4, Padding: core.Symmetric(8, 10), CornerRadius: 10, Background: ui.ColorInset},
			core.Text{Content: "最近动作", Style: core.Style{FontSize: 10.5, FontWeight: core.FontWeightSemibold, Color: core.ColorTextMuted, LetterSpacing: 0.4}},
			core.Text{ContentFunc: func() string {
				o := ov()
				if s.hostID.Get() != "" {
					return "远程主机只读监控，不执行清理动作"
				}
				if o.LastAction == nil || o.LastAction.Action == "" {
					return "暂无动作记录"
				}
				la := o.LastAction
				s := fmt.Sprintf("%s · 命中 %d 个进程", actionLabel(la.Action), la.Count)
				if la.Reclaimed > 0 {
					s += " · 预计回收 " + fmtBytes(la.Reclaimed)
				}
				return s
			}, Style: core.Style{FontSize: 12, Color: core.ColorText}, MaxLines: 2},
			core.Text{ContentFunc: func() string {
				if s.hostID.Get() != "" {
					return "SSH 只读采集 · 阈值仅用于水位展示"
				}
				o := ov()
				parts := []string{}
				if o.LastAction != nil && o.LastAction.Ts > 0 {
					parts = append(parts, "动作 "+fmtClock(o.LastAction.Ts))
				}
				if o.LastManualClean != nil && o.LastManualClean.Ts > 0 {
					parts = append(parts, "手动 "+fmtClock(o.LastManualClean.Ts))
				}
				if len(parts) == 0 {
					return "尚未执行过清理"
				}
				return strings.Join(parts, " · ")
			}, Style: core.Style{FontSize: 11, Color: core.ColorTextMuted}},
		),
	)
	return withStyle(node, func(st *core.Style) { st.Gap = 11 })
}

func (s *Store) thresholdMark(pct func() float64, color core.Color) core.Node {
	return core.View{
		Style: core.Style{Position: core.Absolute, Width: core.Pt(2), Height: core.Pt(14), CornerRadius: 1, Background: color},
		StyleFunc: func() core.Style {
			p := math.Max(0, math.Min(100, pct()))
			return core.Style{Position: core.Absolute, Left: core.Pct(float32(p)), Width: core.Pt(2), Height: core.Pt(14), CornerRadius: 1, Background: color}
		},
	}
}

func (s *Store) thresholdRow(label, hint string, val func() string, color core.Color) core.Node {
	return core.HStack(core.Style{Gap: 8},
		core.View{Style: core.Style{Width: core.Pt(8), Height: core.Pt(8), CornerRadius: 4, Background: color}},
		core.Text{Content: label, Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium, Color: core.ColorText}},
		core.Text{Content: hint, Style: core.Style{FontSize: 11.5, Color: core.ColorTextMuted, FlexGrow: 1}, MaxLines: 1},
		core.Text{ContentFunc: val, Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightSemibold, Color: core.ColorText, FontVariant: core.FontTabularNums}},
	)
}

// ---- trend chart ----

type trendMetricDef struct {
	Key, Label, Short string
	IsPct             bool
	IsBytes           bool
}

var trendMetrics = []trendMetricDef{
	{"mem_pct", "内存", "内存占用", true, false},
	{"cpu_pct", "CPU", "CPU 占用", true, false},
	{"disk_pct", "磁盘", "磁盘占用", true, false},
	{"net_recv_bps", "下行", "网络下行", false, true},
	{"net_sent_bps", "上行", "网络上行", false, true},
}

func trendMetricByKey(k string) trendMetricDef {
	for _, m := range trendMetrics {
		if m.Key == k {
			return m
		}
	}
	return trendMetrics[0]
}

func (s *Store) trendCard(cx *core.Scope) core.Node {
	var metricItems []segItem
	for _, m := range trendMetrics {
		metricItems = append(metricItems, segItem{m.Key, m.Label})
	}
	windowItems := []segItem{{"1h", "1 小时"}, {"6h", "6 小时"}, {"24h", "24 小时"}, {"7d", "7 天"}}
	def := func() trendMetricDef { return trendMetricByKey(s.trendMetricKey.Get()) }

	points := func() [][2]float64 {
		pts := s.series.Get().Points
		out := make([][2]float64, 0, len(pts))
		for _, p := range pts {
			if len(p) >= 2 {
				out = append(out, [2]float64{p[0], p[1]})
			}
		}
		return out
	}
	fmtVal := func(v float64) string {
		d := def()
		if d.IsPct {
			return fmt.Sprintf("%.1f%%", v)
		}
		if d.IsBytes {
			return fmtBps(v)
		}
		return fmt.Sprintf("%.0f", v)
	}
	rules := func() []float64 {
		switch s.trendMetricKey.Get() {
		case "mem_pct":
			ps := s.overview.Get().Policy.Settings
			return []float64{ps.PredictThresholdPct, ps.DeepThresholdPct, ps.EmergencyThresholdPct}
		case "cpu_pct":
			if g := s.settings.Get().CleanupCPUGatePct; g > 0 {
				return []float64{g}
			}
		}
		return nil
	}

	stats := func() (latest, avg, peak float64, n int) {
		pts := points()
		if len(pts) == 0 {
			return 0, 0, 0, 0
		}
		latest = pts[len(pts)-1][1]
		sum := 0.0
		for _, p := range pts {
			sum += p[1]
			peak = math.Max(peak, p[1])
		}
		return latest, sum / float64(len(pts)), peak, len(pts)
	}

	return cardRaw(
		core.HStack(core.Style{Gap: 12, AlignItems: core.AlignCenter},
			core.VStack(core.Style{Gap: 2, FlexGrow: 1},
				core.Text{Content: "性能趋势", Style: core.Style{FontSize: 14.5, FontWeight: core.FontWeightSemibold, Color: core.ColorText}},
				core.Text{ContentFunc: func() string {
					w := map[string]string{"1h": "最近 1 小时", "6h": "最近 6 小时", "24h": "最近 24 小时", "7d": "最近 7 天"}[s.trendWindow.Get()]
					return w + " · " + def().Label + " · " + fmt.Sprintf("%d 个采样点", statsN(stats))
				}, Style: core.Style{FontSize: 12, Color: core.ColorTextMuted}},
			),
			segmentedControl("趋势指标", func() string { return s.trendMetricKey.Get() }, func(v string) { s.trendMetricKey.Set(v) }, metricItems),
			segmentedControl("时间窗口", func() string { return s.trendWindow.Get() }, func(v string) { s.trendWindow.Set(v) }, windowItems),
		),
		// stats row + rules legend
		core.HStack(core.Style{Gap: 22, AlignItems: core.AlignCenter},
			s.chartStat("最新", func() string { l, _, _, _ := stats(); return fmtVal(l) }),
			s.chartStat("均值", func() string { _, a, _, _ := stats(); return fmtVal(a) }),
			s.chartStat("峰值", func() string { _, _, p, _ := stats(); return fmtVal(p) }),
			core.Spacer(),
			core.Show{
				When: func() bool { return len(rules()) > 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.HStack(core.Style{Gap: 14},
						core.HStack(core.Style{Gap: 6},
							core.View{Style: core.Style{Width: core.Pt(12), Height: core.Pt(0), BorderWidth: 1.5, BorderColor: core.ColorTextMuted, BorderStyle: core.BorderDashed}},
							core.Text{ContentFunc: func() string {
								rs := rules()
								parts := make([]string, 0, len(rs))
								for _, r := range rs {
									parts = append(parts, fmt.Sprintf("%.0f%%", r))
								}
								return "阈值 " + strings.Join(parts, " / ")
							}, Style: core.Style{FontSize: 11.5, Color: core.ColorTextMuted}},
						),
					)
				},
			},
		),
		core.View{
			Style: core.Style{Height: core.Pt(240)},
			Children: []core.Node{
				lineChart(cx, lineChartCfg{
					TestID: "trend-plot",
					Label:  "性能趋势图",
					Points: points,
					Color:  func() core.Color { return seriesColor(s.cx, 0) },
					YMax: func() float64 {
						if def().IsPct {
							return 100
						}
						return 0
					},
					YMaxIsPct: true,
					FmtVal:    fmtVal,
					TitleOf:   func(ts float64) string { return fmtDateTime(ts) },
					Height:    232,
					Rules:     rules(),
					XTicks:    6,
					Area:      true,
					Smooth:    true,
				}),
			},
		},
	)
}

func statsN(f func() (float64, float64, float64, int)) int {
	_, _, _, n := f()
	return n
}

func (s *Store) chartStat(label string, val func() string) core.Node {
	return core.VStack(core.Style{Gap: 1},
		core.Text{Content: label, Style: core.Style{FontSize: 10.5, Color: core.ColorTextMuted}},
		core.Text{ContentFunc: val, Style: core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold, Color: core.ColorText, FontVariant: core.FontTabularNums}},
	)
}

// ---- activity tabs ----

func (s *Store) activityCard(cx *core.Scope) core.Node {
	tabs := []tabItem{
		{"procs", "进程榜"},
		{"apps", "应用"},
		{"ports", "监听端口"},
		{"events", "事件日志"},
	}
	panels := []core.Node{
		tabPanel("procs", s.procsPanel(cx)),
		tabPanel("apps", s.appsPanel(cx)),
		tabPanel("ports", s.portsPanel(cx)),
		tabPanel("events", s.eventsPanel(cx)),
	}
	return cardRaw(
		tabBar("活动", func() string { return s.overviewTab.Get() }, func(v string) { s.overviewTab.Set(v) }, tabs, panels),
	)
}

func (s *Store) procsPanel(cx *core.Scope) core.Node {
	filtered := func() []ProcessInfo {
		list := s.overview.Get().Processes
		q := strings.ToLower(strings.TrimSpace(s.procFilter.Get()))
		out := make([]ProcessInfo, 0, len(list))
		for _, p := range list {
			if q != "" && !strings.Contains(strings.ToLower(p.Name), q) && !strings.Contains(fmt.Sprint(p.Pid), q) {
				continue
			}
			out = append(out, p)
		}
		sort := s.procSort.Get()
		slices.SortStableFunc(out, func(a, b ProcessInfo) int {
			switch sort {
			case "cpu":
				if a.CPUPct == b.CPUPct {
					return cmpFloat(b.MemRss, a.MemRss)
				}
				return cmpFloat(a.CPUPct, b.CPUPct)
			default:
				return cmpFloat(a.MemRss, b.MemRss)
			}
		})
		if len(out) > 12 {
			out = out[:12]
		}
		return out
	}
	totalMem := func() float64 { return s.overview.Get().System.MemTotal }
	return core.VStack(core.Style{Gap: 10},
		core.HStack(core.Style{Gap: 10},
			core.View{Style: core.Style{Width: core.Pt(210)},
				Children: []core.Node{nsgoui.Input{
					Label: "筛选进程", TestID: "proc-filter", Placeholder: "筛选进程名或 PID…",
					Value: s.procFilter.Get, OnChange: s.procFilter.Set,
					Style: core.Style{Height: core.Pt(30), FontSize: 12.5},
				}},
			},
			core.Spacer(),
			segmentedControl("进程排序", func() string { return s.procSort.Get() }, func(v string) { s.procSort.Set(v) },
				[]segItem{{"mem", "按内存"}, {"cpu", "按 CPU"}}),
		),
		// header
		core.HStack(core.Style{Gap: 8, Padding: core.Symmetric(4, 8)},
			core.View{Style: core.Style{FlexGrow: 1.4}, Children: []core.Node{core.Text{Content: "进程", Style: tableHeadStyle()}}},
			core.Text{Content: "PID", Style: tableHeadStyle().Merge(core.Style{Width: core.Pt(56)})},
			core.Text{Content: "CPU", Style: tableHeadStyle().Merge(core.Style{Width: core.Pt(56), TextAlign: core.TextAlignEnd})},
			core.Text{Content: "内存", Style: tableHeadStyle().Merge(core.Style{Width: core.Pt(76), TextAlign: core.TextAlignEnd})},
			core.Text{Content: "内存占比", Style: tableHeadStyle().Merge(core.Style{Width: core.Pt(104)})},
			core.Text{Content: "线程", Style: tableHeadStyle().Merge(core.Style{Width: core.Pt(44), TextAlign: core.TextAlignEnd})},
			core.Text{Content: "用户", Style: tableHeadStyle().Merge(core.Style{Width: core.Pt(112)})},
		),
		core.Each(filtered, func(p ProcessInfo) int { return p.Pid }, func(cx *core.Scope, item func() ProcessInfo, index func() int) core.Node {
			return s.procRow(cx, item, index, totalMem)
		}),
		core.Show{When: func() bool { return len(filtered()) == 0 }, Then: func(*core.Scope) core.Node { return emptyState("没有匹配的进程") }},
	)
}

func cmpFloat(a, b float64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func tableHeadStyle() core.Style {
	return core.Style{FontSize: 11, FontWeight: core.FontWeightMedium, Color: core.ColorTextMuted, LetterSpacing: 0.3}
}

func (s *Store) procRow(cx *core.Scope, item func() ProcessInfo, index func() int, totalMem func() float64) core.Node {
	return core.View{
		Style: core.Style{
			Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8,
			Padding: core.Symmetric(7, 8), CornerRadius: 8,
			Hover: &core.Style{Background: core.ColorSurfaceHover},
		},
		Children: []core.Node{
			core.HStack(core.Style{Gap: 8, FlexGrow: 1.4, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)},
				core.Text{ContentFunc: func() string { return fmt.Sprint(index() + 1) }, Style: core.Style{Width: core.Pt(16), FontSize: 11, FontFamily: ui.Mono, Color: ui.ColorFaint}},
				core.Text{ContentFunc: func() string { return item().Name }, Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium, Color: core.ColorText}, MaxLines: 1},
			),
			core.Text{ContentFunc: func() string { return fmt.Sprint(item().Pid) }, Style: core.Style{Width: core.Pt(56), FontSize: 12, FontFamily: ui.Mono, Color: core.ColorTextMuted}},
			core.Text{ContentFunc: func() string { return fmt.Sprintf("%.1f%%", item().CPUPct) }, Style: core.Style{Width: core.Pt(56), FontSize: 12, FontFamily: ui.Mono, FontVariant: core.FontTabularNums, TextAlign: core.TextAlignEnd, Color: core.ColorText}},
			core.Text{ContentFunc: func() string { return fmtBytes(item().MemRss) }, Style: core.Style{Width: core.Pt(76), FontSize: 12, FontFamily: ui.Mono, FontVariant: core.FontTabularNums, TextAlign: core.TextAlignEnd, Color: core.ColorText}},
			core.View{Style: core.Style{Width: core.Pt(104)}, Children: []core.Node{
				barReactive(func() float64 {
					tm := totalMem()
					if tm <= 0 {
						return 0
					}
					return item().MemRss / tm
				}, func() core.Color { return seriesColor(s.cx, 0) }, 6),
			}},
			core.Text{ContentFunc: func() string { return fmt.Sprintf("%.0f", item().Threads) }, Style: core.Style{Width: core.Pt(44), FontSize: 12, FontFamily: ui.Mono, TextAlign: core.TextAlignEnd, Color: core.ColorTextMuted}},
			core.Text{ContentFunc: func() string {
				u := item().Username
				if i := strings.LastIndexAny(u, "\\/"); i >= 0 && i+1 < len(u) {
					u = u[i+1:]
				}
				if u == "" {
					return "—"
				}
				return u
			}, Style: core.Style{Width: core.Pt(112), FontSize: 11.5, Color: core.ColorTextMuted}, MaxLines: 1},
		},
	}
}

func (s *Store) appsPanel(cx *core.Scope) core.Node {
	apps := func() []AppToday {
		list := s.overview.Get().Apps.Today
		out := slices.Clone(list)
		slices.SortStableFunc(out, func(a, b AppToday) int { return cmpFloat(b.Seconds, a.Seconds) })
		if len(out) > 10 {
			out = out[:10]
		}
		return out
	}
	total := func() float64 {
		t := 0.0
		for _, a := range s.overview.Get().Apps.Today {
			t += a.Seconds
		}
		return t
	}
	return core.VStack(core.Style{Gap: 9},
		core.HStack(core.Style{Gap: 10},
			core.Text{Content: "今日累计", Style: core.Style{FontSize: 12, Color: core.ColorTextMuted}},
			core.Text{ContentFunc: func() string { return fmtDur(total()) }, Style: core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, Color: core.ColorText, FontVariant: core.FontTabularNums}},
			core.Spacer(),
			core.Text{ContentFunc: func() string {
				cur := s.overview.Get().Apps.Current
				if cur.App == "" {
					return "当前无前台应用"
				}
				return "当前 · " + cur.App
			}, Style: core.Style{FontSize: 12, Color: core.ColorAccent}},
		),
		core.Each(apps, func(a AppToday) string { return a.AppKey }, func(cx *core.Scope, item func() AppToday, index func() int) core.Node {
			return core.VStack(core.Style{Gap: 5, Padding: core.Symmetric(4, 0)},
				core.HStack(core.Style{Gap: 8},
					core.Text{ContentFunc: func() string { return fmt.Sprint(index() + 1) }, Style: core.Style{Width: core.Pt(16), FontSize: 11, FontFamily: ui.Mono, Color: ui.ColorFaint}},
					core.Text{ContentFunc: func() string { return item().AppName }, Style: core.Style{FontSize: 12.5, Color: core.ColorText, FlexGrow: 1}, MaxLines: 1},
					core.Text{ContentFunc: func() string { return fmtDur(item().Seconds) }, Style: core.Style{FontSize: 12, FontFamily: ui.Mono, FontVariant: core.FontTabularNums, Color: core.ColorTextMuted}},
				),
				barReactive(func() float64 { return ratio(item().Seconds, total()) }, func() core.Color { return seriesColor(s.cx, 0) }, 5),
			)
		}),
		core.Show{When: func() bool { return len(apps()) == 0 }, Then: func(*core.Scope) core.Node { return emptyState("今日暂无应用使用数据") }},
	)
}

func (s *Store) portsPanel(cx *core.Scope) core.Node {
	filtered := func() []PortItem {
		list := s.ports.Get()
		q := strings.ToLower(strings.TrimSpace(s.procFilter.Get()))
		out := make([]PortItem, 0, len(list))
		for _, p := range list {
			if q != "" && !strings.Contains(strings.ToLower(p.Name), q) && !strings.Contains(fmt.Sprint(p.Port), q) && !strings.Contains(p.IP, q) {
				continue
			}
			out = append(out, p)
		}
		if len(out) > 14 {
			out = out[:14]
		}
		return out
	}
	return core.VStack(core.Style{Gap: 10},
		core.HStack(core.Style{Gap: 10},
			core.View{Style: core.Style{Width: core.Pt(230)},
				Children: []core.Node{nsgoui.Input{
					Label: "筛选端口", TestID: "port-filter", Placeholder: "筛选端口、进程或地址…",
					Value: s.procFilter.Get, OnChange: s.procFilter.Set,
					Style: core.Style{Height: core.Pt(30), FontSize: 12.5},
				}},
			},
			core.Spacer(),
			core.Text{ContentFunc: func() string { return fmt.Sprintf("共 %d 个监听端口", len(s.ports.Get())) }, Style: core.Style{FontSize: 11.5, Color: core.ColorTextMuted}},
		),
		core.HStack(core.Style{Gap: 8, Padding: core.Symmetric(4, 8)},
			core.Text{Content: "协议", Style: tableHeadStyle().Merge(core.Style{Width: core.Pt(52)})},
			core.Text{Content: "端口", Style: tableHeadStyle().Merge(core.Style{Width: core.Pt(64)})},
			core.Text{Content: "进程", Style: tableHeadStyle().Merge(core.Style{FlexGrow: 1})},
			core.Text{Content: "PID", Style: tableHeadStyle().Merge(core.Style{Width: core.Pt(64), TextAlign: core.TextAlignEnd})},
			core.Text{Content: "监听地址", Style: tableHeadStyle().Merge(core.Style{Width: core.Pt(150), TextAlign: core.TextAlignEnd})},
		),
		core.Each(filtered, func(p PortItem) string { return fmt.Sprintf("%s:%d:%d", p.Proto, p.Port, p.Pid) }, func(cx *core.Scope, item func() PortItem, index func() int) core.Node {
			return core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(7, 8), CornerRadius: 8, Hover: &core.Style{Background: core.ColorSurfaceHover}},
				Children: []core.Node{
					core.Text{ContentFunc: func() string { return strings.ToUpper(item().Proto) }, Style: core.Style{Width: core.Pt(52), FontSize: 11, FontFamily: ui.Mono, Color: core.ColorTextMuted}},
					core.Text{ContentFunc: func() string { return fmt.Sprint(item().Port) }, Style: core.Style{Width: core.Pt(64), FontSize: 12.5, FontFamily: ui.Mono, FontWeight: core.FontWeightMedium, Color: core.ColorText}},
					core.Text{ContentFunc: func() string {
						if item().Name == "" {
							return "—"
						}
						return item().Name
					}, Style: core.Style{FlexGrow: 1, FontSize: 12.5, Color: core.ColorText}, MaxLines: 1},
					core.Text{ContentFunc: func() string { return fmt.Sprint(item().Pid) }, Style: core.Style{Width: core.Pt(64), FontSize: 12, FontFamily: ui.Mono, TextAlign: core.TextAlignEnd, Color: core.ColorTextMuted}},
					core.Text{ContentFunc: func() string { return item().IP }, Style: core.Style{Width: core.Pt(150), FontSize: 12, FontFamily: ui.Mono, TextAlign: core.TextAlignEnd, Color: core.ColorTextMuted}},
				},
			}
		}),
		core.Show{When: func() bool { return len(filtered()) == 0 }, Then: func(*core.Scope) core.Node { return emptyState("暂无监听端口数据") }},
	)
}

func (s *Store) eventsPanel(cx *core.Scope) core.Node {
	list := func() []EventItem {
		ev := s.events.Get()
		if len(ev) > 16 {
			return ev[:16]
		}
		return ev
	}
	return core.VStack(core.Style{Gap: 2},
		core.Each(list, func(e EventItem) string { return fmt.Sprintf("%d:%s:%s", int64(e.Ts), e.Kind, e.Title) }, func(cx *core.Scope, item func() EventItem, index func() int) core.Node {
			return core.HStack(core.Style{Gap: 10, Padding: core.Symmetric(8, 8), CornerRadius: 8, AlignItems: core.AlignStart, Hover: &core.Style{Background: core.ColorSurfaceHover}},
				core.View{Style: core.Style{Padding: core.Edges{Top: 5}},
					Children: []core.Node{core.View{StyleFunc: func() core.Style {
						return core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 4, Background: eventLevelColor(item().Level)}
					}}},
				},
				core.VStack(core.Style{Gap: 2, FlexGrow: 1, MinWidth: core.Pt(0)},
					core.Text{ContentFunc: func() string { return item().Title }, Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium, Color: core.ColorText}, MaxLines: 1},
					core.Show{When: func() bool { return item().Detail != "" }, Then: func(*core.Scope) core.Node {
						return core.Text{ContentFunc: func() string { return item().Detail }, Style: core.Style{FontSize: 11.5, Color: core.ColorTextMuted}, MaxLines: 2}
					}},
				),
				core.Text{ContentFunc: func() string { return fmtClock(item().Ts) }, Style: core.Style{FontSize: 11, FontFamily: ui.Mono, Color: ui.ColorFaint}},
			)
		}),
		core.Show{When: func() bool { return len(list()) == 0 }, Then: func(*core.Scope) core.Node { return emptyState("暂无事件记录") }},
	)
}

// ---- right column ----

func (s *Store) currentAppCard() core.Node {
	cur := func() CurrentApp { return s.overview.Get().Apps.Current }
	return card("当前前台应用", "交互式会话实时采集", nil,
		core.Show{
			When: func() bool { return cur().App != "" },
			Then: func(*core.Scope) core.Node {
				return core.VStack(core.Style{Gap: 8},
					core.HStack(core.Style{Gap: 10},
						iconBox(lucide.AppWindow, core.ColorAccent, core.ColorAccent.WithAlpha(0.14), 34),
						core.VStack(core.Style{Gap: 2, FlexGrow: 1, MinWidth: core.Pt(0)},
							core.Text{ContentFunc: func() string { return cur().App }, Style: core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold, Color: core.ColorText}, MaxLines: 1},
							core.Text{ContentFunc: func() string { return cur().Title }, Style: core.Style{FontSize: 11.5, Color: core.ColorTextMuted}, MaxLines: 1},
						),
					),
					core.HStack(core.Style{Gap: 14},
						s.chartStat("已持续", func() string {
							c := cur()
							if c.Since <= 0 {
								return "—"
							}
							return fmtDur(float64(s.cx.Now().Unix()) - c.Since)
						}),
						s.chartStat("近 10 分钟活跃", func() string { return fmtDur(s.overview.Get().Apps.RecentRuntimeSec) }),
					),
				)
			},
			Else: func(*core.Scope) core.Node {
				msg := "暂无前台应用数据（SYSTEM 会话下由桌面探针采集）"
				if s.hostID.Get() != "" {
					msg = "远程 Linux 主机不采集前台应用（仅统计本机 Windows 交互会话）"
				}
				return core.Text{Content: msg, Style: core.Style{FontSize: 12, LineHeight: 18, Color: core.ColorTextMuted}}
			},
		},
	)
}

func (s *Store) recentEventsCard() core.Node {
	list := func() []EventItem {
		ev := s.events.Get()
		if len(ev) > 5 {
			return ev[:5]
		}
		return ev
	}
	return card("最近事件", "动作、策略与自愈记录", nil,
		core.Each(list, func(e EventItem) string { return fmt.Sprintf("r:%d:%s:%s", int64(e.Ts), e.Kind, e.Title) }, func(cx *core.Scope, item func() EventItem, index func() int) core.Node {
			return core.HStack(core.Style{Gap: 9, AlignItems: core.AlignCenter},
				core.View{Style: core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 4}, StyleFunc: func() core.Style {
					return core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 4, Background: eventLevelColor(item().Level)}
				}},
				core.Text{ContentFunc: func() string { return item().Title }, Style: core.Style{FontSize: 12, Color: core.ColorText, FlexGrow: 1}, MaxLines: 1},
				core.Text{ContentFunc: func() string { return fmtClock(item().Ts) }, Style: core.Style{FontSize: 10.5, FontFamily: ui.Mono, Color: ui.ColorFaint}},
			)
		}),
		core.Show{When: func() bool { return len(list()) == 0 }, Then: func(*core.Scope) core.Node { return emptyState("暂无事件") }},
	)
}

func (s *Store) systemInfoCard() core.Node {
	host := func() HostMeta { return s.overview.Get().Host }
	sys := func() SystemStats { return s.overview.Get().System }
	info := func() HostInfo { return s.overview.Get().Host.Info }
	val := func(fn func() string) core.Node {
		return core.Text{ContentFunc: fn, Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium, Color: core.ColorText, FontVariant: core.FontTabularNums}}
	}
	return card("系统信息", "主机与运行时长", nil,
		core.VStack(core.Style{Gap: 2},
			core.Text{ContentFunc: func() string {
				if n := host().Name; n != "" {
					return n
				}
				return host().ID
			}, Style: core.Style{FontSize: 13.5, FontWeight: core.FontWeightSemibold, Color: core.ColorText}, MaxLines: 1},
			core.Text{ContentFunc: func() string {
				i := info()
				if i.Platform == "" && i.CPUCores == 0 {
					return "等待主机信息"
				}
				return fmt.Sprintf("%s · %d 核 · %s 内存", i.Platform, i.CPUCores, fmtBytes(i.TotalMemory))
			}, Style: core.Style{FontSize: 11.5, Color: core.ColorTextMuted}, MaxLines: 1},
		),
		divider(),
		core.VStack(core.Style{Gap: 7},
			kvRow("运行时长", val(func() string { return fmtDur(sys().UptimeSec) })),
			kvRow("开机时间", val(func() string { return fmtDateTime(info().BootTime) })),
			kvRow("CPU 温度 / 频率", val(func() string {
				s := sys()
				temp := "—"
				if s.TempCPU != nil && *s.TempCPU > 0 {
					temp = fmt.Sprintf("%.0f°C", *s.TempCPU)
				}
				freq := "—"
				if s.CPUFreq > 0 {
					f := s.CPUFreq
					if f > 100 {
						f /= 1000
					}
					freq = fmt.Sprintf("%.2f GHz", f)
				}
				return temp + " · " + freq
			})),
			kvRow("交换区占用", val(func() string { return fmt.Sprintf("%.1f%%", sys().SwapPct) })),
			kvRow("进程 / 连接", val(func() string {
				s := sys()
				return fmt.Sprintf("%s / %s", fmtCount(s.ProcsTotal), fmtCount(s.NetConns))
			})),
		),
	)
}
