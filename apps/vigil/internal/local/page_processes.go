package local

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo-ui/pkg/nsgoui"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/nsgo-dev/nsgo-vigil/apps/vigil/internal/platform"
)

func (s *Store) processesPage(cx *core.Scope) core.Node {
	head := pageHeader("进程管理", "按内存占用降序展示；系统关键进程与当前程序受保护，支持排除名单",
		core.HStack(core.Style{Gap: 8, AlignItems: core.AlignCenter},
			core.Text{ContentFunc: func() string {
				return fmt.Sprintf("共 %d 个进程", len(s.procs.Get()))
			}, Style: core.Style{FontSize: 12, Color: core.ColorTextMuted}},
			core.Dynamic(func(cx *core.Scope) core.Node {
				if n := len(s.excludes.Get()); n > 0 {
					return badge(fmt.Sprintf("排除名单 %d", n), core.ColorWarning)
				}
				return badge("排除名单为空", core.ColorTextMuted)
			}),
		),
	)

	toolbar := core.HStack(core.Style{Gap: 10, AlignItems: core.AlignCenter},
		core.View{Style: core.Style{Width: core.Pt(280)}, Children: []core.Node{nsgoui.Input{
			Label: "筛选进程", TestID: "proc-filter", Placeholder: "筛选进程名、PID 或用户…",
			Value: s.procFilter.Get, OnChange: s.procFilter.Set,
			Style: core.Style{Height: core.Pt(32), FontSize: 12.5},
		}}},
		core.Spacer(),
		core.Text{Content: "按内存占用降序 · 最多显示前 60 个", Style: core.Style{FontSize: 11.5, Color: core.ColorTextMuted}},
		iconButton(lucide.RefreshCw, "刷新进程列表", s.loadProcs, "proc-refresh", nil),
	)

	listCard := card("", "", nil,
		// table header
		core.HStack(core.Style{Gap: 10, Padding: core.Symmetric(4, 10)},
			core.Text{Content: "进程 / 说明", Style: tableHeadStyle().Merge(core.Style{FlexGrow: 1})},
			core.Text{Content: "PID", Style: tableHeadStyle().Merge(core.Style{Width: core.Pt(64), TextAlign: core.TextAlignEnd})},
			core.Text{Content: "内存占用", Style: tableHeadStyle().Merge(core.Style{Width: core.Pt(86), TextAlign: core.TextAlignEnd})},
			core.Text{Content: "相对占比", Style: tableHeadStyle().Merge(core.Style{Width: core.Pt(120)})},
			core.Text{Content: "操作", Style: tableHeadStyle().Merge(core.Style{Width: core.Pt(168), TextAlign: core.TextAlignEnd})},
		),
		divider(),
		core.Dynamic(func(cx *core.Scope) core.Node {
			all := s.procs.Get()
			if !s.procLoaded.Get() && len(all) == 0 {
				return core.VStack(core.Style{Gap: 8, Padding: core.Symmetric(16, 0)},
					core.Text{Content: "正在读取进程列表…", Style: core.Style{FontSize: 12.5, Color: core.ColorTextMuted}},
				)
			}
			filter := strings.ToLower(strings.TrimSpace(s.procFilter.Get()))
			var list []platform.ProcInfo
			for _, p := range all {
				if filter != "" {
					pidStr := fmt.Sprintf("%d", p.PID)
					if !strings.Contains(strings.ToLower(p.Name), filter) &&
						!strings.Contains(strings.ToLower(p.Cmd), filter) &&
						!strings.Contains(strings.ToLower(p.User), filter) &&
						!strings.Contains(pidStr, filter) {
						continue
					}
				}
				list = append(list, p)
			}
			if len(list) == 0 {
				if filter != "" {
					return emptyState("没有匹配「" + s.procFilter.Get() + "」的进程")
				}
				return emptyState("没有可显示的进程")
			}
			if len(list) > 60 {
				list = list[:60]
			}
			var maxMem int64
			for _, p := range list {
				if p.Mem > maxMem {
					maxMem = p.Mem
				}
			}
			rows := make([]core.Node, 0, len(list))
			for _, p := range list {
				rows = append(rows, s.procRow(cx, p, maxMem))
			}
			return core.VStack(core.Style{Gap: 6, Padding: core.Edges{Top: 6}}, rows...)
		}),
	)

	// exclude chips
	excludeCard := card("排除名单", "名单内的进程名不会被本工具结束（不区分大小写）；进程行点击「排除」即可加入", nil,
		core.Dynamic(func(cx *core.Scope) core.Node {
			ex := s.excludes.Get()
			if len(ex) == 0 {
				return core.Text{Content: "暂无排除名单。", Style: core.Style{FontSize: 12, Color: core.ColorTextMuted}}
			}
			chips := make([]core.Node, 0, len(ex))
			for _, name := range ex {
				n := name
				chips = append(chips, core.HStack(core.Style{
					Gap: 6, AlignItems: core.AlignCenter, Padding: core.Symmetric(4, 10), CornerRadius: 999,
					Background: core.ColorWarning.WithAlpha(0.12), BorderWidth: 1, BorderColor: core.ColorWarning.WithAlpha(0.3),
				},
					core.Text{Content: n, Style: core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, Color: core.ColorText}},
					core.View{
						Role: core.RoleButton, Label: "移除 " + n, TestID: "excl-remove-" + n,
						OnPress:  func(core.PressEvent) { s.removeExclude(n) },
						Style:    core.Style{Padding: core.All(2), CornerRadius: 6, Hover: &core.Style{Background: core.ColorWarning.WithAlpha(0.2)}},
						Children: []core.Node{core.Icon{SVG: lucide.X(), Style: core.Style{Width: core.Pt(12), Height: core.Pt(12), Color: core.ColorText}}},
					},
				))
			}
			return core.HStack(core.Style{Gap: 8, Wrap: core.Wrap, AlignItems: core.AlignCenter}, chips...)
		}),
	)

	return s.scrollPage(head, toolbar, listCard, excludeCard)
}

func tableHeadStyle() core.Style {
	return core.Style{FontSize: 11, FontWeight: core.FontWeightSemibold, Color: core.ColorTextMuted, LetterSpacing: 0.3}
}

func (s *Store) procRow(cx *core.Scope, p platform.ProcInfo, maxMem int64) core.Node {
	proc := p
	frac := 0.0
	if maxMem > 0 {
		frac = float64(proc.Mem) / float64(maxMem)
	}
	barColor := seriesColor(cx, 0)
	if proc.Mem > 512<<20 {
		barColor = seriesColor(cx, 3)
	}
	var sub string
	if proc.Reason != "" {
		sub = proc.Reason
	} else if proc.Cmd != "" && proc.Cmd != proc.Name {
		sub = proc.Cmd
	} else if proc.User != "" {
		sub = proc.User
	}
	tags := []core.Node{}
	if proc.Protected {
		tags = append(tags, badge("受保护", core.ColorTextMuted))
	}
	if proc.Excluded {
		tags = append(tags, badge("已排除", core.ColorWarning))
	}

	var actions core.Node
	switch {
	case proc.Protected && !proc.Excluded:
		actions = core.HStack(core.Style{Width: core.Pt(168), JustifyContent: core.JustifyEnd, Gap: 6, AlignItems: core.AlignCenter},
			pill("不可结束", core.ColorTextMuted, core.ColorTextMuted.WithAlpha(0.10)),
		)
	case proc.Excluded:
		actions = core.HStack(core.Style{Width: core.Pt(168), JustifyContent: core.JustifyEnd, Gap: 6, AlignItems: core.AlignCenter},
			nsgoui.Button{
				Text: "移出排除", Variant: ui.ButtonSecondary, Size: ui.SizeSmall, TestID: fmt.Sprintf("proc-unexclude-%d", proc.PID),
				OnPress: func() { s.removeExclude(proc.Name) },
			},
		)
	default:
		busy := s.procBusy.Get() == proc.PID
		needsForce := s.forcePID.Get() == proc.PID
		var killBtn core.Node
		if needsForce {
			killBtn = nsgoui.Button{
				Text: "强制结束", Variant: ui.ButtonPrimary, Size: ui.SizeSmall, TestID: fmt.Sprintf("proc-force-%d", proc.PID),
				Busy: func() bool { return busy }, BusyLabel: "结束中…",
				Tint:    func() core.Color { return core.ColorDanger },
				OnPress: func() { s.askKill(proc) },
			}
		} else {
			killBtn = nsgoui.Button{
				Text: "结束", Variant: ui.ButtonSecondary, Size: ui.SizeSmall, TestID: fmt.Sprintf("proc-kill-%d", proc.PID),
				Busy: func() bool { return busy }, BusyLabel: "结束中…",
				OnPress: func() { s.askKill(proc) },
			}
		}
		actions = core.HStack(core.Style{Width: core.Pt(168), JustifyContent: core.JustifyEnd, Gap: 6, AlignItems: core.AlignCenter},
			nsgoui.Button{
				Text: "排除", Variant: ui.ButtonGhost, Size: ui.SizeSmall, TestID: fmt.Sprintf("proc-exclude-%d", proc.PID),
				OnPress: func() { s.addExclude(proc.Name) },
			},
			killBtn,
		)
	}
	return core.HStack(core.Style{
		Gap: 10, AlignItems: core.AlignCenter, Padding: core.Symmetric(8, 10), CornerRadius: 10,
		Hover: &core.Style{Background: ui.ColorInset},
	},
		core.VStack(core.Style{Gap: 2, FlexGrow: 1, MinWidth: core.Pt(0)},
			core.HStack(core.Style{Gap: 7, AlignItems: core.AlignCenter},
				core.Text{Content: proc.Name, Style: core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, Color: core.ColorText}, MaxLines: 1},
				core.HStack(core.Style{Gap: 5}, tags...),
			),
			core.Text{Content: sub, Style: core.Style{FontSize: 11, Color: core.ColorTextMuted}, MaxLines: 1},
		),
		core.Text{Content: fmt.Sprintf("%d", proc.PID), Style: core.Style{Width: core.Pt(64), FontSize: 12, Color: core.ColorTextMuted, FontVariant: core.FontTabularNums, TextAlign: core.TextAlignEnd}},
		core.Text{Content: fmtBytes(proc.Mem), Style: core.Style{Width: core.Pt(86), FontSize: 12.5, FontWeight: core.FontWeightSemibold, Color: core.ColorText, FontVariant: core.FontTabularNums, TextAlign: core.TextAlignEnd}},
		core.View{Style: core.Style{Width: core.Pt(120)}, Children: []core.Node{bar(frac, barColor, 6)}},
		actions,
	)
}
