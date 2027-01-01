package fleet

import (
	"fmt"
	"slices"

	"github.com/nsgo-dev/nsgo-ui/pkg/dialog"
	"github.com/nsgo-dev/nsgo-ui/pkg/drawer"
	"github.com/nsgo-dev/nsgo-ui/pkg/primitive"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// snapshotDrawer shows one snapshot's metrics and top processes from the
// right edge.
func (s *Store) snapshotDrawer(cx *core.Scope) core.Node {
	return drawer.Root{
		Label: "快照详情",
		Open:  func() bool { return s.snapOpen.Get() },
		OnOpenChange: func(open bool, _ *primitive.Details) {
			s.snapOpen.Set(open)
		},
		Children: []core.Node{
			drawer.Backdrop{View: core.View{Style: core.Style{Background: core.RGBA(0x020617, 0.5)}}},
			drawer.Content{
				Side: drawer.SideEnd,
				View: core.View{
					TestID: "snapshot-drawer",
					Style: core.Style{
						Width: core.Pt(600), Height: core.Pct(100), Direction: core.Column,
						Background: core.ColorSurface,
						Borders:    core.Edges{Left: 1}, BorderColors: core.EdgeColors{Left: core.ColorBorder},
						Padding: core.Edges{Top: 18, Right: 20, Bottom: 16, Left: 20}, Gap: 14,
					},
					Children: []core.Node{
						core.HStack(core.Style{Gap: 10},
							iconBox(lucide.Clock, core.ColorAccent, core.ColorAccent.WithAlpha(0.14), 34),
							core.VStack(core.Style{Gap: 1, FlexGrow: 1},
								drawer.Title{View: core.View{Children: []core.Node{
									core.Text{Content: "快照明细", Style: core.Style{FontSize: 15.5, FontWeight: core.FontWeightSemibold, Color: core.ColorText}},
								}}},
								core.Text{ContentFunc: func() string {
									d := s.snapDetail.Get()
									if s.snapLoading.Get() || d.Ts == 0 {
										return "正在加载…"
									}
									return fmtDateTime(d.Ts) + " · #" + fmt.Sprint(d.ID)
								}, Style: core.Style{FontSize: 12, Color: core.ColorTextMuted}},
							),
							drawer.Close{View: core.View{
								TestID: "snapshot-close", Role: core.RoleButton, Label: "关闭快照详情",
								Style:    core.Style{Padding: core.All(6), CornerRadius: 8, Hover: &core.Style{Background: core.ColorSurfaceHover}},
								Children: []core.Node{core.Icon{SVG: lucide.X(), Style: core.Style{Width: core.Pt(16), Height: core.Pt(16), Color: core.ColorTextMuted}}},
							}},
						),
						divider(),
						core.Dynamic(func(cx *core.Scope) core.Node {
							if s.snapLoading.Get() {
								return emptyState("正在加载快照…")
							}
							d := s.snapDetail.Get()
							if d.ID == 0 {
								return emptyState("尚未选择快照")
							}
							return s.snapshotDetailBody(cx, d)
						}),
					},
				},
			},
		},
	}
}

func (s *Store) snapshotDetailBody(cx *core.Scope, d SnapshotDetail) core.Node {
	sys := d.System
	stat := func(label, val string, color core.Color) core.Node {
		return core.VStack(core.Style{Gap: 3, FlexGrow: 1, FlexBasis: core.Pt(0), Padding: core.Symmetric(9, 11), CornerRadius: 10, Background: ui.ColorInset},
			core.Text{Content: label, Style: core.Style{FontSize: 11, Color: core.ColorTextMuted}},
			core.Text{Content: val, Style: core.Style{FontSize: 15, FontWeight: core.FontWeightSemibold, Color: color, FontVariant: core.FontTabularNums}},
		)
	}
	procs := slices.Clone(d.Processes)
	slices.SortStableFunc(procs, func(a, b ProcessInfo) int { return cmpFloat(b.MemRss, a.MemRss) })
	if len(procs) > 14 {
		procs = procs[:14]
	}
	rowKV := func(label, value string) core.Node {
		return kvText(label, value)
	}
	return core.Scroll{
		Style: core.Style{FlexGrow: 1},
		Children: []core.Node{
			core.VStack(core.Style{Gap: 14, Padding: core.Edges{Right: 6}},
				// trigger + headline
				core.HStack(core.Style{Gap: 8},
					pill(snapshotTriggerLabel(d.Trigger), core.ColorAccent, core.ColorAccent.WithAlpha(0.14)),
					core.Text{ContentFunc: func() string { return fmt.Sprintf("采样进程 %d 个", d.ProcCount) }, Style: core.Style{FontSize: 12, Color: core.ColorTextMuted}},
				),
				// KPI grid
				core.HStack(core.Style{Gap: 10},
					stat("CPU 占用", fmt.Sprintf("%.1f%%", d.CPUPct), core.ColorText),
					stat("内存占用", fmt.Sprintf("%.1f%%", d.MemPct), core.ColorText),
					stat("提交内存", fmt.Sprintf("%.0f%%", sys.CommitPct), core.ColorText),
				),
				core.HStack(core.Style{Gap: 10},
					stat("磁盘读取", fmtBps(d.DiskReadBps), core.ColorText),
					stat("磁盘写入", fmtBps(d.DiskWriteBps), core.ColorText),
					stat("网络下行", fmtBps(d.NetRecvBps), core.ColorText),
					stat("网络上行", fmtBps(d.NetSentBps), core.ColorText),
				),
				// system detail
				core.VStack(core.Style{Gap: 7, Padding: core.All(12), CornerRadius: 12, Background: ui.ColorInset},
					core.Text{Content: "系统指标", Style: sectionLabelStyle()},
					rowKV("内存使用", fmt.Sprintf("%s / %s", fmtBytes(sys.MemUsed), fmtBytes(sys.MemTotal))),
					rowKV("系统缓存", fmtBytes(sys.CacheBytes)),
					rowKV("系统句柄", fmtCount(sys.HandleCount)),
					rowKV("负载 / 进程", fmt.Sprintf("%.2f · %s 个进程", sys.Load1, fmtCount(sys.ProcsTotal))),
					rowKV("连接数 / 交换区", fmt.Sprintf("%s · %.1f%%", fmtCount(sys.NetConns), sys.SwapPct)),
					rowKV("磁盘剩余", fmt.Sprintf("%s（占用 %.1f%%）", fmtBytes(sys.DiskFree), sys.DiskPct)),
				),
				// processes
				core.VStack(core.Style{Gap: 6},
					core.Text{Content: fmt.Sprintf("进程明细 · Top %d（按内存）", len(procs)), Style: sectionLabelStyle()},
					core.HStack(core.Style{Gap: 8, Padding: core.Symmetric(4, 6)},
						core.Text{Content: "进程", Style: tableHeadStyle().Merge(core.Style{FlexGrow: 1})},
						core.Text{Content: "PID", Style: tableHeadStyle().Merge(core.Style{Width: core.Pt(56)})},
						core.Text{Content: "CPU", Style: tableHeadStyle().Merge(core.Style{Width: core.Pt(54), TextAlign: core.TextAlignEnd})},
						core.Text{Content: "内存", Style: tableHeadStyle().Merge(core.Style{Width: core.Pt(76), TextAlign: core.TextAlignEnd})},
						core.Text{Content: "线程", Style: tableHeadStyle().Merge(core.Style{Width: core.Pt(42), TextAlign: core.TextAlignEnd})},
					),
					core.Each(func() []ProcessInfo { return procs }, func(p ProcessInfo) int { return p.Pid }, func(cx *core.Scope, item func() ProcessInfo, index func() int) core.Node {
						return core.HStack(core.Style{Gap: 8, Padding: core.Symmetric(6, 6), CornerRadius: 7, Hover: &core.Style{Background: core.ColorSurfaceHover}},
							core.Text{ContentFunc: func() string { return item().Name }, Style: core.Style{FlexGrow: 1, FontSize: 12.5, Color: core.ColorText}, MaxLines: 1},
							core.Text{ContentFunc: func() string { return fmt.Sprint(item().Pid) }, Style: core.Style{Width: core.Pt(56), FontSize: 12, FontFamily: ui.Mono, Color: core.ColorTextMuted}},
							core.Text{ContentFunc: func() string { return fmt.Sprintf("%.1f%%", item().CPUPct) }, Style: core.Style{Width: core.Pt(54), FontSize: 12, FontFamily: ui.Mono, TextAlign: core.TextAlignEnd, Color: core.ColorText}},
							core.Text{ContentFunc: func() string { return fmtBytes(item().MemRss) }, Style: core.Style{Width: core.Pt(76), FontSize: 12, FontFamily: ui.Mono, TextAlign: core.TextAlignEnd, Color: core.ColorText}},
							core.Text{ContentFunc: func() string { return fmt.Sprintf("%.0f", item().Threads) }, Style: core.Style{Width: core.Pt(42), FontSize: 12, FontFamily: ui.Mono, TextAlign: core.TextAlignEnd, Color: core.ColorTextMuted}},
						)
					}),
				),
			),
		},
	}
}

func sectionLabelStyle() core.Style {
	return core.Style{FontSize: 11, FontWeight: core.FontWeightSemibold, Color: core.ColorTextMuted, LetterSpacing: 0.4}
}

// nearDialog lists snapshots around an event time and opens one.
func (s *Store) nearDialog(cx *core.Scope) core.Node {
	list := func() []SnapshotSummary {
		l := s.nearSnaps.Get()
		if len(l) > 12 {
			l = l[:12]
		}
		return l
	}
	return dialog.Root{
		Label: "事件附近快照",
		Open:  func() bool { return s.nearOpen.Get() },
		OnOpenChange: func(open bool, _ *primitive.Details) {
			s.nearOpen.Set(open)
		},
		Children: []core.Node{
			dialog.Backdrop{View: core.View{Style: core.Style{Background: core.RGBA(0x020617, 0.55)}}},
			dialog.Content{View: core.View{
				TestID: "near-dialog",
				Style: core.Style{
					Width: core.Pt(540), Padding: core.All(20), Gap: 12, CornerRadius: 16,
					Background: core.ColorSurface, BorderWidth: 1, BorderColor: core.ColorBorder,
					Shadows: []core.BoxShadow{{Color: core.RGBA(0x000000, 0.35), Offset: core.Point{Y: 16}, Blur: 48}},
				},
				Children: []core.Node{
					core.HStack(core.Style{Gap: 10},
						iconBox(lucide.Timer, core.ColorAccent, core.ColorAccent.WithAlpha(0.14), 34),
						core.VStack(core.Style{Gap: 1, FlexGrow: 1},
							dialog.Title{View: core.View{Children: []core.Node{
								core.Text{Content: "事件附近快照", Style: core.Style{FontSize: 15.5, FontWeight: core.FontWeightSemibold, Color: core.ColorText}},
							}}},
							dialog.Description{View: core.View{Children: []core.Node{
								core.Text{ContentFunc: func() string { return s.nearTitle.Get() + " · 前后 8 分钟" }, Style: core.Style{FontSize: 12, Color: core.ColorTextMuted}},
							}}},
						),
						dialog.Close{View: core.View{
							TestID: "near-close", Role: core.RoleButton, Label: "关闭",
							Style:    core.Style{Padding: core.All(6), CornerRadius: 8, Hover: &core.Style{Background: core.ColorSurfaceHover}},
							Children: []core.Node{core.Icon{SVG: lucide.X(), Style: core.Style{Width: core.Pt(16), Height: core.Pt(16), Color: core.ColorTextMuted}}},
						}},
					),
					divider(),
					core.Dynamic(func(cx *core.Scope) core.Node {
						if s.nearLoading.Get() {
							return emptyState("正在查找附近快照…")
						}
						if len(list()) == 0 {
							return emptyState("前后 8 分钟内没有留存快照（快照每 5 分钟一次，高负载时额外留存）")
						}
						return core.Scroll{Style: core.Style{MaxHeight: core.Pt(380)}, Children: []core.Node{
							core.Each(func() []SnapshotSummary { return list() }, func(sn SnapshotSummary) int { return sn.ID }, func(cx *core.Scope, item func() SnapshotSummary, index func() int) core.Node {
								return core.View{
									Role:  core.RoleButton,
									Label: "查看快照明细",
									OnPress: func(core.PressEvent) {
										id := item().ID
										s.nearOpen.Set(false)
										s.openSnapshot(id)
									},
									Style: core.Style{
										Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10,
										Padding: core.Symmetric(8, 8), CornerRadius: 9,
										Hover: &core.Style{Background: core.ColorSurfaceHover},
									},
									Children: []core.Node{
										core.Text{ContentFunc: func() string { return fmtDateTime(item().Ts) }, Style: core.Style{Width: core.Pt(138), FontSize: 12, FontFamily: ui.Mono, Color: core.ColorText}},
										pill(snapshotTriggerLabel(item().Trigger), core.ColorAccent, core.ColorAccent.WithAlpha(0.14)),
										core.Text{ContentFunc: func() string {
											return fmt.Sprintf("CPU %.1f%% · 内存 %.1f%%", item().CPUPct, item().MemPct)
										}, Style: core.Style{FlexGrow: 1, FontSize: 12, FontFamily: ui.Mono, Color: core.ColorTextMuted}},
										core.Icon{SVG: lucide.ChevronRight(), Style: core.Style{Width: core.Pt(14), Height: core.Pt(14), Color: ui.ColorFaint}},
									},
								}
							}),
						}}
					}),
				},
			}},
		},
	}
}
