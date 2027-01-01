package fleet

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-ui/pkg/accordion"
	"github.com/nsgo-dev/nsgo-ui/pkg/nsgoui"
	"github.com/nsgo-dev/nsgo-ui/pkg/primitive"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

func (s *Store) diagPage(cx *core.Scope) core.Node {
	return s.scrollPage(
		core.HStack(core.Style{Gap: 12, AlignItems: core.AlignCenter},
			segmentedControl("诊断范围", func() string { return fmt.Sprint(s.diagDays.Get()) }, func(v string) {
				switch v {
				case "14":
					s.diagDays.Set(14)
				case "30":
					s.diagDays.Set(30)
				default:
					s.diagDays.Set(7)
				}
			}, []segItem{{"7", "近 7 天"}, {"14", "近 14 天"}, {"30", "近 30 天"}}),
			core.Text{ContentFunc: func() string {
				d := s.diag.Get()
				if d.Boot.UptimeSec <= 0 {
					return ""
				}
				return fmt.Sprintf("开机 %s · 已运行 %s", fmtDateTime(d.Boot.BootTime), fmtDur(d.Boot.UptimeSec))
			}, Style: core.Style{FontSize: 12, Color: core.ColorTextMuted}},
			core.Spacer(),
			core.Show{When: func() bool { return s.diagLoading.Get() }, Then: func(*core.Scope) core.Node {
				return core.Text{Content: "正在读取系统事件日志（约 2 秒）…", Style: core.Style{FontSize: 12, Color: core.ColorTextMuted}}
			}},
			nsgoui.Button{Text: "重新采集", Icon: lucide.RefreshCw, Variant: ui.ButtonSecondary, Size: ui.SizeSmall, TestID: "diag-refresh",
				OnPress: func() { s.loadDiag() }},
		),
		// error banner
		core.Show{
			When: func() bool { return s.diag.Get().Error != "" },
			Then: func(*core.Scope) core.Node {
				return core.View{
					Style: core.Style{
						Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10,
						Padding: core.Symmetric(10, 14), CornerRadius: 12,
						Background: core.ColorDanger.WithAlpha(0.10), BorderWidth: 1, BorderColor: core.ColorDanger.WithAlpha(0.35),
					},
					Children: []core.Node{
						core.Icon{SVG: lucide.TriangleAlert(), Style: core.Style{Width: core.Pt(16), Height: core.Pt(16), Color: core.ColorDanger}},
						core.Text{ContentFunc: func() string { return "诊断数据读取失败：" + s.diag.Get().Error }, Style: core.Style{FontSize: 12.5, Color: core.ColorDanger}},
					},
				}
			},
		},
		core.HStack(core.Style{Gap: 16, AlignItems: core.AlignStretch},
			flexGrow(s.diagErrorsCard(), 1),
			flexGrow(s.diagTimelineCard(), 1.15),
		),
	)
}

func (s *Store) diagErrorsCard() core.Node {
	errs := func() []DiagAppError {
		list := s.diag.Get().AppErrors
		if len(list) > 20 {
			list = list[:20]
		}
		return list
	}
	open := core.NewSignalFunc[[]string](s.cx, []string{}, nil)
	return card("异常应用排行", "应用崩溃 / 无响应聚合 · 点击展开事件", nil,
		core.Show{
			When: func() bool { return len(errs()) > 0 },
			Then: func(cx *core.Scope) core.Node {
				var items []core.Node
				for i, e := range errs() {
					e := e
					val := fmt.Sprintf("%d:%s", i, e.App)
					var evRows []core.Node
					for _, ev := range e.Events {
						ev := ev
						evRows = append(evRows, core.VStack(core.Style{Gap: 2, Padding: core.Symmetric(6, 8), CornerRadius: 8, Background: ui.ColorInset},
							core.HStack(core.Style{Gap: 8},
								core.Text{Content: fmtDateTime(ev.Ts), Style: core.Style{FontSize: 11, FontFamily: ui.Mono, Color: core.ColorTextMuted}},
								core.Text{Content: ev.Provider, Style: core.Style{FontSize: 11, Color: core.ColorAccent}},
								core.Text{ContentFunc: func() string { return fmt.Sprintf("#%d", ev.EventID) }, Style: core.Style{FontSize: 10.5, FontFamily: ui.Mono, Color: ui.ColorFaint}},
							),
							core.Text{Content: ev.Message, Style: core.Style{FontSize: 11.5, LineHeight: 17, Color: core.ColorText}, MaxLines: 4},
						))
					}
					items = append(items, accordion.Item{
						Value: val,
						View: core.View{Children: []core.Node{
							accordion.Header{View: core.View{Children: []core.Node{
								accordion.Trigger{View: core.View{
									Label:  e.App,
									TestID: "diag-app-" + fmt.Sprint(i),
									Style: core.Style{
										Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10,
										Padding: core.Symmetric(9, 10), CornerRadius: 10,
										Hover: &core.Style{Background: core.ColorSurfaceHover},
									},
									Children: []core.Node{
										core.VStack(core.Style{Gap: 2, FlexGrow: 1, MinWidth: core.Pt(0)},
											core.Text{Content: e.App, Style: core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, Color: core.ColorText}, MaxLines: 1},
											core.Text{Content: fmt.Sprintf("最近 %s · %d 类事件源", fmtDayClock(e.LastTs), len(e.Providers)), Style: core.Style{FontSize: 11, Color: core.ColorTextMuted}},
										),
										pill(fmt.Sprintf("%d 次", e.Count), core.ColorDanger, core.ColorDanger.WithAlpha(0.13)),
										core.Icon{SVG: lucide.ChevronRight(), Style: core.Style{Width: core.Pt(14), Height: core.Pt(14), Color: ui.ColorFaint}},
									},
								}},
							}}},
							accordion.Content{View: core.View{Style: core.Style{Padding: core.Edges{Top: 4, Bottom: 8, Left: 10, Right: 10}}, Children: []core.Node{
								core.VStack(core.Style{Gap: 6}, evRows...),
							}}},
						}},
					})
				}
				return accordion.Root{
					Value:         func() []string { return open.Get() },
					OnValueChange: func(v []string, _ *primitive.Details) { open.Set(v) },
					Multiple:      true,
					Collapsible:   true,
					View:          core.View{Label: "异常应用", Style: core.Style{Direction: core.Column, Gap: 4}, Children: items},
				}
			},
			Else: func(*core.Scope) core.Node {
				return core.VStack(core.Style{Gap: 10, Padding: core.Symmetric(20, 10), AlignItems: core.AlignCenter},
					iconBox(lucide.CircleCheck, core.ColorSuccess, core.ColorSuccess.WithAlpha(0.14), 40),
					core.Text{ContentFunc: func() string {
						d := s.diag.Get()
						if !d.Available && d.GeneratedAt == 0 {
							return "正在采集系统事件日志…"
						}
						if s.hostID.Get() != "" {
							return "远程 Linux 主机不采集 Windows 应用崩溃事件"
						}
						if !d.Available {
							return "未读取到 Windows 应用事件日志（服务器可能未启用相关日志）"
						}
						return fmt.Sprintf("近 %d 天未发现应用崩溃或无响应记录", d.Days)
					}, Style: core.Style{FontSize: 12.5, Color: core.ColorTextMuted}},
				)
			},
		},
	)
}

func (s *Store) diagTimelineCard() core.Node {
	events := func() []DiagTimelineEvent {
		list := s.diag.Get().Timeline
		if len(list) > 60 {
			list = list[:60]
		}
		return list
	}
	return card("系统时间线", "开关机 / 睡眠唤醒 / 更新 / Vigil 动作 · 点击查看附近快照", nil,
		core.Show{
			When: func() bool { return len(events()) > 0 },
			Then: func(*core.Scope) core.Node {
				return core.Scroll{
					Style: core.Style{Height: core.Pt(520)},
					Children: []core.Node{
						core.Each(events, func(e DiagTimelineEvent) string { return fmt.Sprintf("%d:%s:%s", int64(e.Ts), e.Kind, e.Title) }, func(cx *core.Scope, item func() DiagTimelineEvent, index func() int) core.Node {
							return core.View{
								Role:   core.RoleButton,
								Label:  "查看事件附近快照",
								TestID: fmt.Sprintf("timeline-%d", index()),
								OnPress: func(core.PressEvent) {
									s.loadNearSnapshots(item().Ts)
								},
								Style: core.Style{
									Direction: core.Row, AlignItems: core.AlignStart, Gap: 10,
									Padding: core.Symmetric(7, 8), CornerRadius: 9,
									Hover: &core.Style{Background: core.ColorSurfaceHover},
								},
								Children: []core.Node{
									core.Text{ContentFunc: func() string { return fmtDayClock(item().Ts) }, Style: core.Style{Width: core.Pt(78), FontSize: 11, FontFamily: ui.Mono, Color: core.ColorTextMuted}},
									core.View{Style: core.Style{Width: core.Pt(10), Padding: core.Edges{Top: 5}, AlignItems: core.AlignCenter},
										Children: []core.Node{core.View{StyleFunc: func() core.Style {
											return core.Style{Width: core.Pt(8), Height: core.Pt(8), CornerRadius: 4, Background: timelineDotColor(item().Source, item().Level)}
										}}},
									},
									core.VStack(core.Style{Gap: 2, FlexGrow: 1, MinWidth: core.Pt(0)},
										core.HStack(core.Style{Gap: 7},
											core.Text{ContentFunc: func() string {
												if item().Title != "" {
													return item().Title
												}
												return item().Kind
											}, Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium, Color: core.ColorText}, MaxLines: 1},
											core.Show{When: func() bool { return item().Source == "vigil" }, Then: func(*core.Scope) core.Node {
												return pill("Vigil", core.ColorAccent, core.ColorAccent.WithAlpha(0.14))
											}},
										),
										core.Show{When: func() bool { return item().Detail != "" }, Then: func(*core.Scope) core.Node {
											return core.Text{ContentFunc: func() string { return item().Detail }, Style: core.Style{FontSize: 11.5, LineHeight: 16, Color: core.ColorTextMuted}, MaxLines: 2}
										}},
									),
								},
							}
						}),
					},
				}
			},
			Else: func(*core.Scope) core.Node {
				return emptyState("暂无系统事件时间线数据")
			},
		},
	)
}

func timelineDotColor(source, level string) core.Color {
	if source == "vigil" {
		return eventLevelColor(level)
	}
	switch level {
	case "错误", "Error", "Critical", "严重", "error":
		return core.ColorDanger
	case "警告", "Warning", "warn":
		return core.ColorWarning
	default:
		return core.RGB(0x60a5fa)
	}
}
