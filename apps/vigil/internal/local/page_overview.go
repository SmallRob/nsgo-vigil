package local

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-ui/pkg/nsgoui"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/nsgo-dev/nsgo-vigil/apps/vigil/internal/platform"
)

func (s *Store) overviewPage(cx *core.Scope) core.Node {
	return s.scrollPage(
		core.HStack(core.Style{Gap: 16, AlignItems: core.AlignStretch},
			fixedWidth(s.memGaugeCard(), 304),
			flexGrow(s.kpiGrid(cx), 1),
			fixedWidth(s.systemInfoCard(), 310),
		),
		s.trendCard(cx),
		core.HStack(core.Style{Gap: 16, AlignItems: core.AlignStretch},
			flexGrow(s.overviewTweaksCard(cx), 1.35),
			flexGrow(s.overviewJunkCard(cx), 1),
		),
	)
}

// ---- hero: memory gauge ----

func (s *Store) memGaugeCard() core.Node {
	return card("内存占用", "物理内存水位与一键整理", nil,
		core.VStack(core.Style{AlignItems: core.AlignCenter, Gap: 8},
			ringGauge(ringGaugeCfg{
				TestID: "mem-gauge",
				Size:   150,
				Value:  func() float64 { return s.mem.Get().UsedFraction() * 100 },
				Color:  func() core.Color { return memLevelColor(s.mem.Get().UsedFraction() * 100) },
				Center: []core.Node{
					core.Text{
						ContentFunc: func() string { return fmt.Sprintf("%.1f%%", s.mem.Get().UsedFraction()*100) },
						Style:       core.Style{FontSize: 27, LineHeight: 31, FontWeight: core.FontWeightSemibold, Color: core.ColorText, FontVariant: core.FontTabularNums, LetterSpacing: -0.5},
					},
					core.Text{Content: "物理内存", Style: core.Style{FontSize: 10.5, Color: core.ColorTextMuted}},
				},
			}),
			core.HStack(core.Style{Gap: 7, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
				core.Dynamic(func(cx *core.Scope) core.Node {
					pct := s.mem.Get().UsedFraction() * 100
					return pill(memLevelLabel(pct), memLevelColor(pct), memLevelColor(pct).WithAlpha(0.14))
				}),
				core.Text{ContentFunc: func() string {
					return memSubLabel(s.mem.Get(), s.info.OS == "windows")
				}, Style: core.Style{FontSize: 11, Color: core.ColorTextMuted}, MaxLines: 1},
			),
			core.View{Style: core.Style{Width: core.Pct(100)}, Children: []core.Node{
				core.HStack(core.Style{Gap: 4, Padding: core.Symmetric(8, 2), CornerRadius: 10, Background: ui.ColorInset},
					miniStat("已用", func() string { return fmtBytes(s.mem.Get().Used()) }, core.ColorText),
					vDivider(),
					miniStat("可用", func() string { return fmtBytes(s.mem.Get().Available) }, core.ColorSuccess),
					vDivider(),
					miniStat("总计", func() string { return fmtBytes(s.mem.Get().Total) }, core.ColorTextMuted),
				),
			}},
		),
		core.Spacer(),
		nsgoui.Button{
			Text: "整理内存", Variant: ui.ButtonPrimary, Size: ui.SizeSmall, Flex: 1, TestID: "ov-clean-mem",
			Busy: func() bool { return s.memBusy.Get() }, BusyLabel: "整理中…",
			OnPress: func() { s.runCleanMemory(false, "手动整理") },
		},
	)
}

func miniStat(label string, val func() string, color core.Color) core.Node {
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
				s.kpiCard(lucide.Cpu, seriesColor(cx, 1), "CPU 占用",
					func() string { return fmt.Sprintf("%.1f%%", s.cpu.Get()) },
					func() string {
						if s.info.Cores > 0 {
							return fmt.Sprintf("%d 逻辑核心 · 1 秒采样", s.info.Cores)
						}
						return "1 秒采样"
					},
					func() []float64 { return s.histCPU.Get() }, func() core.Color { return seriesColor(s.cx, 1) }, 100),
				s.kpiCard(lucide.HardDrive, seriesColor(cx, 2), "系统盘占用",
					func() string {
						if v := systemVolume(s.volumes.Get()); v != nil {
							return fmt.Sprintf("%.1f%%", ratio(float64(v.Total-v.Free), float64(v.Total))*100)
						}
						return "—"
					},
					func() string {
						if v := systemVolume(s.volumes.Get()); v != nil {
							return "剩余 " + fmtBytes(v.Free) + " / 共 " + fmtBytes(v.Total)
						}
						return "未检测到系统盘"
					},
					nil, nil, 0),
			),
			core.HStack(core.Style{Gap: 12, AlignItems: core.AlignStretch, FlexGrow: 1, FlexBasis: core.Pt(0)},
				s.kpiCard(lucide.BroomSparkles, seriesColor(cx, 3), "可清理垃圾",
					func() string { return fmtBytes(s.cleanableJunkBytes()) },
					func() string {
						if s.junkScanning.Get() {
							return "正在扫描系统垃圾…"
						}
						if !s.junkScanned.Get() {
							return "等待首次扫描"
						}
						return fmt.Sprintf("%d 个文件 · 点此查看明细", s.cleanableJunkFiles())
					},
					nil, nil, 0),
				s.kpiCard(lucide.Sparkles, seriesColor(cx, 0), "已开启优化",
					func() string { return fmt.Sprintf("%d 项", s.enabledTweakCount()) },
					func() string {
						total, avail := 0, 0
						for _, t := range s.tweaks.Get() {
							total++
							if t.Available {
								avail++
							}
						}
						return fmt.Sprintf("本机识别 %d 项 · 共 %d 项", avail, total)
					},
					nil, nil, 0),
			),
		},
	}
}

func (s *Store) kpiCard(icon func() *core.SVG, tint core.Color, label string, value func() string, sub func() string, spark func() []float64, sparkColor func() core.Color, sparkMax float64) core.Node {
	var extraKids []core.Node
	if spark != nil {
		extraKids = append(extraKids, sparkline(spark, sparkColor, 34, sparkMax))
	}
	kids := []core.Node{
		core.HStack(core.Style{Gap: 10, AlignItems: core.AlignCenter},
			iconBox(icon, tint, tint.WithAlpha(0.14), 30),
			core.Text{Content: label, Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium, Color: core.ColorTextMuted}},
			core.Spacer(),
		),
		core.Text{ContentFunc: value, Style: core.Style{FontSize: 24, LineHeight: 28, FontWeight: core.FontWeightSemibold, Color: core.ColorText, FontVariant: core.FontTabularNums, LetterSpacing: -0.3}},
		core.Text{ContentFunc: sub, Style: core.Style{FontSize: 11.5, LineHeight: 16, Color: core.ColorTextMuted}, MaxLines: 1},
	}
	kids = append(kids, extraKids...)
	return core.View{
		Style: core.Style{
			FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0),
			Background: core.ColorSurface, BorderWidth: 1, BorderColor: core.ColorBorder,
			CornerRadius: cRadiusCard, Padding: core.Symmetric(13, 16), Gap: 6, Direction: core.Column,
		},
		Children: kids,
	}
}

// ---- hero: system info ----

func (s *Store) systemInfoCard() core.Node {
	return card("系统信息", "当前设备与运行环境", nil,
		core.VStack(core.Style{Gap: 9, FlexGrow: 1},
			kvText("主机名", s.info.Hostname),
			kvText("操作系统", s.info.OSName),
			kvText("内核版本", s.info.Kernel),
			kvText("处理器", fmt.Sprintf("%s · %d 核", s.info.CPUModel, s.info.Cores)),
			kvText("当前用户", s.info.User),
			kvText("桌面 / 会话", s.info.Desktop),
			kvText("配置目录", s.info.ConfigDir),
		),
	)
}

// ---- trend card ----

func (s *Store) trendCard(cx *core.Scope) core.Node {
	legend := []core.Node{
		core.HStack(core.Style{Gap: 6, AlignItems: core.AlignCenter},
			dot(seriesColor(cx, 0), false, 8),
			core.Text{ContentFunc: func() string { return fmt.Sprintf("内存 %.1f%%", s.mem.Get().UsedFraction()*100) }, Style: core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, Color: core.ColorText, FontVariant: core.FontTabularNums}},
		),
		core.HStack(core.Style{Gap: 6, AlignItems: core.AlignCenter},
			dot(seriesColor(cx, 1), false, 8),
			core.Text{ContentFunc: func() string { return fmt.Sprintf("CPU %.1f%%", s.cpu.Get()) }, Style: core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, Color: core.ColorText, FontVariant: core.FontTabularNums}},
		),
		badge("虚线：70% / 85% 预警线", core.ColorTextMuted),
	}
	axisLabels := func() core.Node {
		col := core.VStack(core.Style{Height: core.Pt(176), JustifyContent: core.JustifySpaceBetween, Width: core.Pt(34), FlexShrink: core.NoShrink},
			core.Text{Content: "100", Style: core.Style{FontSize: 10, FontFamily: ui.Mono, Color: ui.ColorFaint, TextAlign: core.TextAlignEnd}},
			core.Text{Content: "75", Style: core.Style{FontSize: 10, FontFamily: ui.Mono, Color: ui.ColorFaint, TextAlign: core.TextAlignEnd}},
			core.Text{Content: "50", Style: core.Style{FontSize: 10, FontFamily: ui.Mono, Color: ui.ColorFaint, TextAlign: core.TextAlignEnd}},
			core.Text{Content: "25", Style: core.Style{FontSize: 10, FontFamily: ui.Mono, Color: ui.ColorFaint, TextAlign: core.TextAlignEnd}},
			core.Text{Content: "0", Style: core.Style{FontSize: 10, FontFamily: ui.Mono, Color: ui.ColorFaint, TextAlign: core.TextAlignEnd}},
		)
		return col
	}
	return card("性能趋势", "最近 60 秒内存与 CPU 使用率，每秒采样一次", legend,
		core.HStack(core.Style{Gap: 10, AlignItems: core.AlignCenter},
			axisLabels(),
			core.View{Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)}, Children: []core.Node{
				trendChart(cx, trendChartCfg{
					TestID: "trend-chart",
					Mem:    func() []float64 { return s.histMem.Get() },
					CPU:    func() []float64 { return s.histCPU.Get() },
					Height: 176,
				}),
			}},
		),
		core.HStack(core.Style{JustifyContent: core.JustifySpaceBetween, Padding: core.Edges{Left: 44}},
			core.Text{Content: "60 秒前", Style: core.Style{FontSize: 10.5, Color: ui.ColorFaint}},
			core.Text{Content: "30 秒前", Style: core.Style{FontSize: 10.5, Color: ui.ColorFaint}},
			core.Text{Content: "现在", Style: core.Style{FontSize: 10.5, Color: ui.ColorFaint}},
		),
	)
}

// ---- bottom: tweaks preview ----

func (s *Store) overviewTweaksCard(cx *core.Scope) core.Node {
	right := []core.Node{
		badge("自动识别", core.ColorAccent),
	}
	content := core.Dynamic(func(cx *core.Scope) core.Node {
		tweaks := s.tweaks.Get()
		var rows []core.Node
		for _, t := range tweaks {
			if !t.Available {
				continue
			}
			if len(rows) >= 5 {
				break
			}
			tv := t
			rows = append(rows, core.HStack(core.Style{Gap: 10, AlignItems: core.AlignCenter, Padding: core.Symmetric(7, 10), CornerRadius: 10, Background: ui.ColorInset},
				core.Dynamic(func(cx *core.Scope) core.Node {
					// read live view for the switch state
					if cur, ok := s.tweakView(tv.ID); ok && cur.On {
						return dot(core.ColorSuccess, false, 8)
					}
					return dot(core.ColorTextMuted, false, 8)
				}),
				core.VStack(core.Style{Gap: 1, FlexGrow: 1, MinWidth: core.Pt(0)},
					core.Text{Content: tv.Title, Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium, Color: core.ColorText}, MaxLines: 1},
					core.Text{Content: tv.Desc, Style: core.Style{FontSize: 11, Color: core.ColorTextMuted}, MaxLines: 1},
				),
				nsgoui.Switch{
					Label: tv.Title, TestID: "ov-tw-" + tv.ID, Size: ui.SizeSmall,
					Checked:  func() bool { v, ok := s.tweakView(tv.ID); return ok && v.On },
					OnChange: func(on bool) { s.toggleTweak(tv.ID, on) },
				},
			))
		}
		if len(rows) == 0 {
			return emptyState("当前系统没有可用的优化项")
		}
		return core.VStack(core.Style{Gap: 8}, rows...)
	})
	return card("推荐优化", "按当前系统自动识别的安全优化项，点击开关即可生效", right,
		content,
		core.HStack(core.Style{JustifyContent: core.JustifyEnd, Padding: core.Edges{Top: 2}},
			btn("查看全部优化", ui.ButtonGhost, func() { s.setPage("tweaks") }, "ov-all-tweaks"),
		),
	)
}

// ---- bottom: junk preview ----

func junkColor(cx *core.Scope, i int) core.Color {
	return seriesColor(cx, i)
}

func (s *Store) overviewJunkCard(cx *core.Scope) core.Node {
	content := core.Dynamic(func(cx *core.Scope) core.Node {
		cats := s.junk.Get()
		if !s.junkScanned.Get() {
			msg := "正在扫描系统垃圾…"
			if !s.junkScanning.Get() {
				msg = "尚未扫描"
			}
			return core.VStack(core.Style{Gap: 10, Padding: core.Symmetric(12, 0)},
				core.Text{Content: msg, Style: core.Style{FontSize: 13, Color: core.ColorTextMuted}},
				barReactive(func() float64 { return s.junkProgress.Get() }, func() core.Color { return core.ColorAccent }, 6),
			)
		}
		var segs []segment
		var bytes int64
		var files int
		for i, c := range cats {
			if c.Cleanable && c.Bytes > 0 {
				segs = append(segs, segment{Value: float64(c.Bytes), Color: junkColor(cx, i)})
				bytes += c.Bytes
				files += c.Files
			}
		}
		var rows []core.Node
		// top 4 cleanable categories by size
		type catRow struct {
			c   platform.JunkCategory
			idx int
		}
		var sorted []catRow
		for i, c := range cats {
			if c.Cleanable && c.Bytes > 0 {
				sorted = append(sorted, catRow{c, i})
			}
		}
		for i := 0; i < len(sorted); i++ {
			for j := i + 1; j < len(sorted); j++ {
				if sorted[j].c.Bytes > sorted[i].c.Bytes {
					sorted[i], sorted[j] = sorted[j], sorted[i]
				}
			}
		}
		for i, cr := range sorted {
			if i >= 4 {
				break
			}
			pct := 0.0
			if bytes > 0 {
				pct = float64(cr.c.Bytes) / float64(bytes) * 100
			}
			rows = append(rows, core.HStack(core.Style{Gap: 8, AlignItems: core.AlignCenter},
				dot(junkColor(cx, cr.idx), false, 7),
				core.Text{Content: cr.c.Title, Style: core.Style{FontSize: 12, Color: core.ColorText, FlexGrow: 1}, MaxLines: 1},
				core.Text{Content: fmt.Sprintf("%.0f%%", pct), Style: core.Style{FontSize: 11, Color: ui.ColorFaint, FontVariant: core.FontTabularNums}},
				core.Text{Content: fmtBytes(cr.c.Bytes), Style: core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, Color: core.ColorText, FontVariant: core.FontTabularNums}},
			))
		}
		if len(rows) == 0 {
			rows = append(rows, core.Text{Content: "没有发现可清理的垃圾文件，系统很干净。", Style: core.Style{FontSize: 12, Color: core.ColorTextMuted}})
		}
		return core.VStack(core.Style{Gap: 10},
			core.HStack(core.Style{Gap: 10, AlignItems: core.AlignBaseline},
				core.Text{Content: fmtBytes(bytes), Style: core.Style{FontSize: 26, LineHeight: 30, FontWeight: core.FontWeightSemibold, Color: core.ColorText, FontVariant: core.FontTabularNums}},
				core.Text{Content: fmt.Sprintf("可清理 · %d 个文件", files), Style: core.Style{FontSize: 11.5, Color: core.ColorTextMuted}},
			),
			segmentBar(segBarCfg{Height: 12, Segments: func() []segment { return segs }}),
			core.Dynamic(func(cx *core.Scope) core.Node {
				if s.junkScanning.Get() {
					return core.HStack(core.Style{Gap: 6, AlignItems: core.AlignCenter},
						dot(core.ColorAccent, true, 6),
						core.Text{ContentFunc: func() string {
							if ph := s.junkPhase.Get(); ph != "" {
								return ph
							}
							return "正在后台扫描更新…"
						}, Style: core.Style{FontSize: 11, Color: core.ColorAccent}, MaxLines: 1},
					)
				}
				return core.View{Style: core.Style{Height: core.Pt(0)}}
			}),
			core.VStack(core.Style{Gap: 6}, rows...),
		)
	})
	statusBadge := core.Dynamic(func(cx *core.Scope) core.Node {
		if s.junkScanning.Get() {
			return badge("扫描更新中…", core.ColorAccent)
		}
		if at := s.junkAt.Get(); at > 0 {
			return badge("更新于 "+fmtClock(at), core.ColorTextMuted)
		}
		return badge("只读统计", core.ColorTextMuted)
	})
	return card("系统垃圾", "扫描结果来自本机缓存、回收站与临时目录", []core.Node{statusBadge},
		content,
		core.HStack(core.Style{JustifyContent: core.JustifyEnd, Gap: 8},
			btn("重新扫描", ui.ButtonGhost, func() { s.scanJunk(false) }, "ov-scan-junk"),
			btn("去清理", ui.ButtonSecondary, func() { s.setPage("clean") }, "ov-goto-clean"),
		),
	)
}

func (s *Store) cleanableJunkBytes() int64 {
	var sum int64
	for _, c := range s.junk.Get() {
		if c.Cleanable {
			sum += c.Bytes
		}
	}
	return sum
}

func (s *Store) cleanableJunkFiles() int {
	n := 0
	for _, c := range s.junk.Get() {
		if c.Cleanable {
			n += c.Files
		}
	}
	return n
}

func systemVolume(vols []platform.Volume) *platform.Volume {
	for i := range vols {
		if vols[i].Mount == `/` || vols[i].Mount == `C:\` {
			return &vols[i]
		}
	}
	if len(vols) > 0 {
		return &vols[0]
	}
	return nil
}
