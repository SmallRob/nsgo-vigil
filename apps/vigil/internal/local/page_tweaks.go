package local

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo-ui/pkg/nsgoui"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

var tweakCategoryOrder = []string{"性能与电源", "显示与交互", "系统与网络"}

func tweakCategoryIcon(cat string) func() *core.SVG {
	switch cat {
	case "性能与电源":
		return lucide.Zap
	case "显示与交互":
		return lucide.Palette
	case "系统与网络":
		return lucide.Globe
	}
	return lucide.SlidersHorizontal
}

func (s *Store) tweakStats() (total, avail, on, admin int) {
	for _, t := range s.tweaks.Get() {
		total++
		if t.Available {
			avail++
			if t.On {
				on++
			}
		}
		if t.NeedsAdmin {
			admin++
		}
	}
	return
}

func (s *Store) tweaksPage(cx *core.Scope) core.Node {
	head := pageHeader("常用优化", "按当前系统自动识别的优化项；每个开关都先备份原值，关闭即还原",
		core.Dynamic(func(cx *core.Scope) core.Node {
			_, avail, on, _ := s.tweakStats()
			return core.HStack(core.Style{Gap: 8, AlignItems: core.AlignCenter},
				badge(fmt.Sprintf("可用 %d 项", avail), core.ColorAccent),
				badge(fmt.Sprintf("已开启 %d 项", on), core.ColorSuccess),
				core.Dynamic(func(cx *core.Scope) core.Node {
					if s.info.IsAdmin {
						return badge("管理员权限", core.ColorWarning)
					}
					return badge("标准用户", core.ColorTextMuted)
				}),
			)
		}),
	)

	filterBar := core.HStack(core.Style{Gap: 10, AlignItems: core.AlignCenter, Padding: core.Edges{Top: 2}},
		segmentedControl("优化筛选", func() string { return s.tweakFilter.Get() }, func(v string) { s.tweakFilter.Set(v) }, []segItem{
			{"all", "全部"},
			{"on", "已开启"},
			{"off", "未开启"},
			{"admin", "需管理员"},
		}),
		core.Spacer(),
		core.Dynamic(func(cx *core.Scope) core.Node {
			if s.tweakBusy.Get() != "" {
				if v, ok := s.tweakView(s.tweakBusy.Get()); ok {
					return core.HStack(core.Style{Gap: 6, AlignItems: core.AlignCenter},
						dot(core.ColorAccent, true, 7),
						core.Text{Content: "正在处理：" + v.Title, Style: core.Style{FontSize: 11.5, Color: core.ColorTextMuted}},
					)
				}
			}
			return core.Text{Content: "改动仅作用于当前用户或当前会话，不调用 sudo / 不破坏系统文件", Style: core.Style{FontSize: 11.5, Color: core.ColorTextMuted}}
		}),
	)

	body := core.Dynamic(func(cx *core.Scope) core.Node {
		views := s.tweaks.Get()
		filter := s.tweakFilter.Get()
		match := func(v TweakView) bool {
			switch filter {
			case "on":
				return v.Available && v.On
			case "off":
				return v.Available && !v.On
			case "admin":
				return v.NeedsAdmin
			}
			return true
		}
		var sections []core.Node
		shown := 0
		seen := map[string]bool{}
		cats := append([]string{}, tweakCategoryOrder...)
		for _, v := range views {
			found := false
			for _, c := range cats {
				if c == v.Category {
					found = true
					break
				}
			}
			if !found {
				cats = append(cats, v.Category)
			}
		}
		for _, cat := range cats {
			var rows []core.Node
			for _, v := range views {
				if v.Category != cat || !match(v) {
					continue
				}
				rows = append(rows, s.tweakRow(cx, v))
				shown++
			}
			if len(rows) == 0 {
				continue
			}
			seen[cat] = true
			sections = append(sections, core.VStack(core.Style{Gap: 8, AlignItems: core.AlignStretch},
				core.HStack(core.Style{Gap: 8, AlignItems: core.AlignCenter},
					core.Icon{SVG: tweakCategoryIcon(cat)(), Style: core.Style{Width: core.Pt(14), Height: core.Pt(14), Color: core.ColorAccent}},
					sectionLabel(cat),
					core.Text{Content: fmt.Sprintf("%d 项", len(rows)), Style: core.Style{FontSize: 11, Color: ui.ColorFaint}},
					core.View{Style: core.Style{Height: core.Pt(1), Background: core.ColorBorder, FlexGrow: 1}},
				),
				core.VStack(core.Style{Gap: 10}, rows...),
			))
		}
		if shown == 0 {
			return emptyState("当前筛选条件下没有优化项")
		}
		return core.VStack(core.Style{Gap: 18}, sections...)
	})

	return core.VStack(core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1)},
		core.View{Style: core.Style{Padding: core.Edges{Top: 18, Right: 22, Bottom: 4, Left: 22}}, Children: []core.Node{head, filterBar}},
		core.Scroll{
			Ref:   &s.pageScroll,
			Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1)},
			Children: []core.Node{
				core.VStack(core.Style{Padding: core.Edges{Top: 10, Right: 22, Bottom: 24, Left: 22}, Gap: 16, AlignItems: core.AlignStretch},
					body,
				),
			},
		},
	)
}

func (s *Store) tweakRow(cx *core.Scope, v TweakView) core.Node {
	view := v
	tint := core.ColorTextMuted
	if view.Available && view.On {
		tint = core.ColorAccent
	}
	busy := s.tweakBusy.Get() == view.ID
	var right core.Node
	if view.Available {
		right = nsgoui.Switch{
			Label: view.Title, TestID: "tw-" + view.ID, Size: ui.SizeDefault,
			Disabled: func() bool { return s.tweakBusy.Get() != "" },
			Checked:  func() bool { o, ok := s.tweakView(view.ID); return ok && o.On },
			OnChange: func(on bool) { s.toggleTweak(view.ID, on) },
		}
	} else {
		right = pill("本机不可用", core.ColorTextMuted, core.ColorTextMuted.WithAlpha(0.12))
	}

	tags := []core.Node{}
	if view.NeedsAdmin {
		tags = append(tags, badge("需管理员", core.ColorWarning))
	}
	if view.Session {
		tags = append(tags, badge("仅当前会话", ui.ColorInfo))
	}
	if view.Available && view.On {
		tags = append(tags, badge("已生效", core.ColorSuccess))
	}
	tags = append(tags, badge(view.Category, core.ColorTextMuted))

	detailColor := core.ColorTextMuted
	if view.Available && view.On {
		detailColor = core.ColorAccent
	}
	detailText := view.Detail
	if detailText == "" {
		detailText = view.Desc
	}

	titleColor := core.ColorText
	if !view.Available {
		titleColor = core.ColorTextMuted
	}

	left := core.HStack(core.Style{Gap: 12, AlignItems: core.AlignCenter, FlexGrow: 1, MinWidth: core.Pt(0)},
		iconBox(tweakCategoryIcon(view.Category), tint, tint.WithAlpha(0.14), 38),
		core.VStack(core.Style{Gap: 4, FlexGrow: 1, MinWidth: core.Pt(0)},
			core.HStack(core.Style{Gap: 8, AlignItems: core.AlignCenter},
				core.Text{Content: view.Title, Style: core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold, Color: titleColor}, MaxLines: 1},
				core.HStack(core.Style{Gap: 6}, tags...),
				core.Dynamic(func(cx *core.Scope) core.Node {
					if busy {
						return core.HStack(core.Style{Gap: 5, AlignItems: core.AlignCenter},
							dot(core.ColorAccent, true, 7),
							core.Text{Content: "处理中…", Style: core.Style{FontSize: 11, Color: core.ColorAccent}},
						)
					}
					return core.View{Style: core.Style{Width: core.Pt(0)}}
				}),
			),
			core.Text{Content: view.Desc, Style: core.Style{FontSize: 12, LineHeight: 17, Color: core.ColorTextMuted}, MaxLines: 2},
			core.HStack(core.Style{Gap: 6, AlignItems: core.AlignCenter},
				core.Icon{SVG: lucide.Info(), Style: core.Style{Width: core.Pt(11), Height: core.Pt(11), Color: detailColor}},
				core.Text{Content: strings.TrimSpace(detailText), Style: core.Style{FontSize: 11.5, Color: detailColor}, MaxLines: 2},
			),
		),
	)
	return core.HStack(core.Style{
		Gap: 14, AlignItems: core.AlignCenter, Padding: core.Symmetric(13, 15),
		Background: core.ColorSurface, BorderWidth: 1, BorderColor: core.ColorBorder, CornerRadius: 14,
	}, left, right)
}

var _ = nsgoui.Switch{}
