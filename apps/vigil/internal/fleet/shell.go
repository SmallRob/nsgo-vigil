package fleet

import (
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-ui/pkg/alertdialog"
	"github.com/nsgo-dev/nsgo-ui/pkg/behavior"
	"github.com/nsgo-dev/nsgo-ui/pkg/toast"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

type pageMeta struct {
	ID, Title, Desc string
	Icon            func() *core.SVG
}

var pages = []pageMeta{
	{"overview", "总览", "服务器健康、内存哨兵与实时态势", lucide.LayoutDashboard},
	{"realtime", "实时监控", "最近 60 秒曲线、逐核负载与进程实时排行", lucide.Activity},
	{"trends", "趋势回溯", "按日分钟聚合曲线、峰值分钟与回溯快照", lucide.ChartLine},
	{"apps", "应用时长", "前台应用使用时长统计与活跃日历", lucide.AppWindow},
	{"diag", "系统诊断", "应用崩溃与无响应聚合、系统事件时间线", lucide.Stethoscope},
}

func pageByID(id string) pageMeta {
	for _, p := range pages {
		if p.ID == id {
			return p
		}
	}
	return pages[0]
}

// scrollPage wraps page content in a padded vertical scroll view.
func (s *Store) scrollPage(children ...core.Node) core.Node {
	return core.Scroll{
		Ref:   &s.pageScroll,
		Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1)},
		Children: []core.Node{
			core.VStack(
				core.Style{Padding: core.Edges{Top: 18, Right: 22, Bottom: 24, Left: 22}, Gap: 16, AlignItems: core.AlignStretch},
				children...,
			),
		},
	}
}

func hostNameOf(hosts []HostRow, id string) string {
	for _, h := range hosts {
		if h.ID == id {
			if h.Name != "" {
				return h.Name
			}
			return h.ID
		}
	}
	return "本机"
}

func (s *Store) connColor() core.Color {
	if s.sseOK.Get() {
		return core.ColorSuccess
	}
	if s.connected.Get() {
		return core.ColorWarning
	}
	return core.ColorDanger
}

func (s *Store) connLabel() string {
	if s.sseOK.Get() {
		return fmt.Sprintf("SSE 实时 · %d ms", s.latencyMs.Get())
	}
	if s.connected.Get() {
		return fmt.Sprintf("轮询同步 · %d ms", s.latencyMs.Get())
	}
	return "连接断开"
}

// ---- topbar ----

// ---- toast ----

func (s *Store) toasterNode() core.Node {
	return toast.Toaster{
		Manager:  s.toasts,
		Label:    "通知",
		Limit:    3,
		Duration: 4 * time.Second,
		Side:     behavior.SideBottom,
		Align:    core.AlignEnd,
		Toast: func(cx *core.Scope, msg func() toast.Message) core.Node {
			_ = msg()
			return toast.Toast{
				View: core.View{
					Style: core.Style{
						Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10,
						Padding: core.Symmetric(11, 14), CornerRadius: 12, MinWidth: core.Pt(280), MaxWidth: core.Pt(420),
						Background: core.ColorSurface, BorderWidth: 1, BorderColor: core.ColorBorder,
						Shadows: []core.BoxShadow{{Color: core.RGBA(0x000000, 0.28), Offset: core.Point{Y: 8}, Blur: 24}},
					},
					Children: []core.Node{
						core.Dynamic(func(cx *core.Scope) core.Node {
							m := msg()
							var icon func() *core.SVG
							col := core.ColorAccent
							switch m.Type {
							case toast.TypeSuccess:
								icon, col = lucide.CircleCheck, core.ColorSuccess
							case toast.TypeError:
								icon, col = lucide.TriangleAlert, core.ColorDanger
							case toast.TypeWarning:
								icon, col = lucide.TriangleAlert, core.ColorWarning
							case toast.TypeInfo:
								icon, col = lucide.Info, ui.ColorInfo
							default:
								icon = lucide.Info
							}
							return iconBox(icon, col, col.WithAlpha(0.14), 30)
						}),
						core.VStack(core.Style{Gap: 2, FlexGrow: 1},
							toast.Title{View: core.View{Children: []core.Node{
								core.Text{ContentFunc: func() string { return msg().Title }, Style: core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, Color: core.ColorText}},
							}}},
							toast.Description{View: core.View{Children: []core.Node{
								core.Text{ContentFunc: func() string { return msg().Description }, Style: core.Style{FontSize: 12, Color: core.ColorTextMuted}, MaxLines: 3},
							}}},
						),
						toast.Close{View: core.View{
							Role: core.RoleButton, Label: "关闭通知",
							Style:    core.Style{Padding: core.All(4), CornerRadius: 6},
							Children: []core.Node{core.Icon{SVG: lucide.X(), Style: core.Style{Width: core.Pt(14), Height: core.Pt(14), Color: core.ColorTextMuted}}},
						}},
					},
				},
			}
		},
	}
}

// confirmDialog renders alertdialog confirmations in the client's look.
func (s *Store) confirmDialog(cx *core.Scope, req alertdialog.Request) core.Node {
	return core.Group{
		alertdialog.Backdrop{View: core.View{Style: core.Style{Background: core.RGBA(0x020617, 0.55)}}},
		alertdialog.Content{View: core.View{
			TestID: "confirm-dialog",
			Style: core.Style{
				Width: core.Pt(420), Padding: core.All(22), Gap: 14, CornerRadius: 16,
				Background: core.ColorSurface, BorderWidth: 1, BorderColor: core.ColorBorder,
				Shadows: []core.BoxShadow{{Color: core.RGBA(0x000000, 0.35), Offset: core.Point{Y: 16}, Blur: 48}},
			},
			Children: []core.Node{
				core.HStack(core.Style{Gap: 12},
					iconBox(lucide.TriangleAlert, core.ColorWarning, core.ColorWarning.WithAlpha(0.14), 36),
					core.VStack(core.Style{Gap: 3, FlexGrow: 1},
						alertdialog.Title{View: core.View{Children: []core.Node{
							core.Text{Content: req.Title, Style: core.Style{FontSize: 16, FontWeight: core.FontWeightSemibold, Color: core.ColorText}},
						}}},
						alertdialog.Description{View: core.View{Children: []core.Node{
							core.Text{Content: req.Description, Style: core.Style{FontSize: 12.5, LineHeight: 19, Color: core.ColorTextMuted}},
						}}},
					),
				),
				core.HStack(core.Style{Gap: 10, JustifyContent: core.JustifyEnd, Padding: core.Edges{Top: 4}},
					alertdialog.Cancel{View: core.View{
						TestID: "confirm-cancel", Role: core.RoleButton, Label: req.CancelLabel,
						Style:    core.Style{Padding: core.Symmetric(7, 16), CornerRadius: 9, BorderWidth: 1, BorderColor: core.ColorBorder, Hover: &core.Style{Background: core.ColorSurfaceHover}},
						Children: []core.Node{core.Text{Content: req.CancelLabel, Style: core.Style{FontSize: 13, Color: core.ColorText}}},
					}},
					alertdialog.Action{OnAction: req.OnConfirm, View: core.View{
						TestID: "confirm-action", Role: core.RoleButton, Label: req.ConfirmLabel,
						Style:    core.Style{Padding: core.Symmetric(7, 16), CornerRadius: 9, Background: core.ColorWarning, Hover: &core.Style{Background: core.ColorWarning.WithAlpha(0.85)}},
						Children: []core.Node{core.Text{Content: req.ConfirmLabel, Style: core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, Color: core.RGB(0x1c1300)}}},
					}},
				),
			},
		}},
	}
}
