package local

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-ui/pkg/nsgoui"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/nsgo-dev/nsgo-vigil/apps/vigil/internal/platform"
)

func (s *Store) autostartPage(cx *core.Scope) core.Node {
	head := pageHeader("开机自启", "登录时自动运行的项目；关闭后下次登录生效",
		core.HStack(core.Style{Gap: 8, AlignItems: core.AlignCenter},
			core.Dynamic(func(cx *core.Scope) core.Node {
				items := s.autos.Get()
				enabled, admin := 0, 0
				for _, it := range items {
					if it.Enabled {
						enabled++
					}
					if it.NeedsAdmin {
						admin++
					}
				}
				return core.HStack(core.Style{Gap: 8, AlignItems: core.AlignCenter},
					badge(fmt.Sprintf("共 %d 项 · 已启用 %d 项", len(items), enabled), core.ColorAccent),
					core.Dynamic(func(cx *core.Scope) core.Node {
						if admin > 0 {
							return badge(fmt.Sprintf("系统级 %d 项", admin), core.ColorWarning)
						}
						return core.View{Style: core.Style{Height: core.Pt(0)}}
					}),
				)
			}),
			iconButton(lucide.RefreshCw, "刷新开机自启项", s.loadAutos, "auto-refresh", nil),
		),
	)

	list := core.Dynamic(func(cx *core.Scope) core.Node {
		items := s.autos.Get()
		if len(items) == 0 {
			return card("", "", nil, emptyState("没有发现开机自启项（已检查注册表 Run / 启动文件夹，或 LaunchAgents，或 XDG autostart）"))
		}
		rows := make([]core.Node, 0, len(items))
		for _, it := range items {
			rows = append(rows, s.autoRow(cx, it))
		}
		return card("自启项列表", "持久化位置与启动命令一目了然；系统级条目需要管理员权限才能修改", nil,
			core.VStack(core.Style{Gap: 8}, rows...),
		)
	})

	hint := card("", "", nil,
		core.HStack(core.Style{Gap: 8, AlignItems: core.AlignCenter},
			core.Icon{SVG: lucide.Info(), Style: core.Style{Width: core.Pt(14), Height: core.Pt(14), Color: core.ColorTextMuted}},
			core.Text{Content: "提示：普通用户可自由开关自己的自启项；系统级（所有用户）条目需要以管理员身份运行本程序。修改可随时还原。", Style: core.Style{FontSize: 11.5, Color: core.ColorTextMuted}},
		),
	)

	return s.scrollPage(head, list, hint)
}

func (s *Store) autoRow(cx *core.Scope, it platform.AutoItem) core.Node {
	item := it
	busy := s.autoBusy.Get() == item.ID
	locked := !s.info.IsAdmin && item.NeedsAdmin
	tags := []core.Node{badge(item.Source, core.ColorTextMuted)}
	if item.NeedsAdmin {
		tags = append(tags, badge("需管理员", core.ColorWarning))
	}
	if !item.Enabled {
		tags = append(tags, badge("已禁用", core.ColorWarning))
	}
	sub := item.Cmd
	if sub == "" {
		sub = item.Location
	}
	if item.Note != "" {
		sub += " · " + item.Note
	}
	return core.HStack(core.Style{
		Gap: 12, AlignItems: core.AlignCenter, Padding: core.Symmetric(11, 13), CornerRadius: 12,
		Background: ui.ColorInset, BorderWidth: 1, BorderColor: core.ColorBorder,
	},
		iconBox(lucide.Rocket, core.ColorAccent, core.ColorAccent.WithAlpha(0.14), 36),
		core.VStack(core.Style{Gap: 3, FlexGrow: 1, MinWidth: core.Pt(0)},
			core.HStack(core.Style{Gap: 7, AlignItems: core.AlignCenter},
				core.Text{Content: item.Name, Style: core.Style{FontSize: 13.5, FontWeight: core.FontWeightMedium, Color: core.ColorText}, MaxLines: 1},
				core.HStack(core.Style{Gap: 5}, tags...),
			),
			core.Text{Content: sub, Style: core.Style{FontSize: 11.5, Color: core.ColorTextMuted}, MaxLines: 1},
		),
		core.Dynamic(func(cx *core.Scope) core.Node {
			if busy {
				return core.HStack(core.Style{Gap: 6, AlignItems: core.AlignCenter},
					dot(core.ColorAccent, true, 7),
					core.Text{Content: "处理中…", Style: core.Style{FontSize: 11, Color: core.ColorAccent}},
				)
			}
			return core.View{Style: core.Style{Width: core.Pt(0)}}
		}),
		nsgoui.Switch{
			Label: item.Name, TestID: "auto-" + item.ID, Size: ui.SizeDefault,
			Disabled: func() bool { return locked || s.autoBusy.Get() != "" },
			Checked:  func() bool { return item.Enabled },
			OnChange: func(on bool) { s.toggleAuto(item, on) },
		},
	)
}

var _ = fmt.Sprintf
