package local

import (
	"runtime"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
)

func (s *Store) diagPage(cx *core.Scope) core.Node {
	head := pageHeader("环境诊断", "运行环境、平台能力探测与适配建议",
		core.HStack(core.Style{Gap: 8, AlignItems: core.AlignCenter},
			badge(s.info.Platform, core.ColorAccent),
			badge("v2.0 · NSGo "+runtime.Version(), core.ColorTextMuted),
			iconButton(lucide.RefreshCw, "重新探测", func() {
				s.diag.Set(s.sys.Diagnostics())
				s.advice.Set(s.sys.Advice())
			}, "diag-refresh", nil),
		),
	)

	envCard := card("运行环境", "当前设备与运行权限", nil,
		core.VStack(core.Style{Gap: 9},
			kvText("平台", s.info.Platform),
			kvText("操作系统", s.info.OSName),
			kvText("内核 / 版本", s.info.Kernel),
			kvText("处理器", s.info.CPUModel),
			kvText("架构 / 核心", s.info.Arch+" · "+itoa(s.info.Cores)+" 核"),
			kvText("主机名", s.info.Hostname),
			kvText("当前用户", s.info.User),
			kvText("运行权限", map[bool]string{true: "管理员（已提权）", false: "标准用户"}[s.info.IsAdmin]),
			kvText("桌面环境", s.info.Desktop),
			kvText("会话类型", s.info.Session),
		),
	)

	capCard := card("可用能力与后端", "每项能力独立探测，做不到的会明确标出原因", nil,
		core.Dynamic(func(cx *core.Scope) core.Node {
			items := s.diag.Get()
			if len(items) == 0 {
				return emptyState("正在探测平台能力…")
			}
			rows := make([]core.Node, 0, len(items))
			for _, it := range items {
				col := core.ColorSuccess
				if !it.OK {
					col = core.ColorTextMuted
				}
				rows = append(rows, core.HStack(core.Style{Gap: 9, AlignItems: core.AlignStart},
					core.View{Style: core.Style{Padding: core.Edges{Top: 5}}, Children: []core.Node{dot(col, false, 7)}},
					core.VStack(core.Style{Gap: 1, FlexGrow: 1, MinWidth: core.Pt(0)},
						core.Text{Content: it.Name, Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium, Color: core.ColorText}},
						core.Text{Content: it.Detail, Style: core.Style{FontSize: 11.5, LineHeight: 16, Color: core.ColorTextMuted}},
					),
					core.Dynamic(func(cx *core.Scope) core.Node {
						if it.OK {
							return badge("可用", core.ColorSuccess)
						}
						return badge("不可用", core.ColorTextMuted)
					}),
				))
			}
			return core.VStack(core.Style{Gap: 10}, rows...)
		}),
	)

	adviceCard := card("适配建议", "针对当前系统的使用建议", nil,
		core.Dynamic(func(cx *core.Scope) core.Node {
			return core.Text{Content: s.advice.Get(), Style: core.Style{FontSize: 12.5, LineHeight: 20, Color: core.ColorText}}
		}),
		divider(),
		core.VStack(core.Style{Gap: 7},
			kvText("配置目录", s.info.ConfigDir),
			kvText("设置文件", s.info.ConfigDir+sep()+"settings.json"),
			kvText("日志文件", s.info.ConfigDir+sep()+"logs"+sep()+"app.log"),
			kvText("平台状态", s.info.ConfigDir+sep()+"platform-state.json"),
		),
	)

	repo := card("", "", nil,
		core.HStack(core.Style{Gap: 8, AlignItems: core.AlignCenter},
			core.Icon{SVG: lucide.Info(), Style: core.Style{Width: core.Pt(14), Height: core.Pt(14), Color: core.ColorTextMuted}},
			core.Text{Content: "Vigil 基于 NSGo 原生渲染与 nsgo-ui 组件库构建，同一套代码支持 Windows、macOS (Apple Silicon / Intel) 与 Linux（统信 UOS / 麒麟 Kylin / 通用发行版），并按系统自动启用对应的优化项与清理能力。", Style: core.Style{FontSize: 11.5, LineHeight: 18, Color: core.ColorTextMuted}},
		),
	)

	return s.scrollPage(head,
		core.HStack(core.Style{Gap: 16, AlignItems: core.AlignStretch},
			flexGrow(envCard, 1),
			flexGrow(capCard, 1.25),
		),
		adviceCard,
		repo,
	)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

func sep() string {
	if runtime.GOOS == "windows" {
		return "\\"
	}
	return "/"
}
