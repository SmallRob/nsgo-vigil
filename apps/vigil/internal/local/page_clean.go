package local

import (
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-ui/pkg/nsgoui"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/nsgo-dev/nsgo-vigil/apps/vigil/internal/platform"
)

func autoCleanLabel(min int) string {
	if min <= 0 {
		return "自动清理已关闭"
	}
	return fmt.Sprintf("每 %d 分钟自动整理", min)
}

func (s *Store) cleanPage(cx *core.Scope) core.Node {
	head := pageHeader("系统清理", "内存整理、性能趋势、磁盘卷与白名单垃圾扫描清理",
		core.HStack(core.Style{Gap: 8, AlignItems: core.AlignCenter},
			core.Dynamic(func(cx *core.Scope) core.Node {
				min := s.autoCleanMin.Get()
				if min > 0 {
					return badge(autoCleanLabel(min), core.ColorSuccess)
				}
				return badge("自动清理已关闭", core.ColorTextMuted)
			}),
			core.Dynamic(func(cx *core.Scope) core.Node {
				last := s.lastCleanUnix.Get()
				if last <= 0 {
					return badge("尚未整理过内存", core.ColorTextMuted)
				}
				return badge("上次整理 "+time.Unix(last, 0).Format("15:04:05"), core.ColorTextMuted)
			}),
		),
	)
	return s.scrollPage(
		head,
		core.HStack(core.Style{Gap: 16, AlignItems: core.AlignStretch},
			fixedWidth(s.memCleanCard(), 340),
			flexGrow(s.trendCard(cx), 1),
		),
		s.volumesCard(cx),
		s.junkCard(cx),
	)
}

// ---- memory clean card ----

func (s *Store) memCleanCard() core.Node {
	intervals := []int{5, 15, 30, 60}
	var pills []core.Node
	for _, m := range intervals {
		m := m
		pills = append(pills, core.View{
			Role:   core.RoleButton,
			TestID: fmt.Sprintf("auto-%d", m),
			Label:  fmt.Sprintf("%d 分钟", m),
			OnPress: func(core.PressEvent) {
				if s.autoCleanMin.Get() == m {
					return
				}
				s.toggleAutoClean(m)
			},
			StyleFunc: func() core.Style {
				st := core.Style{Padding: core.Symmetric(4, 10), CornerRadius: 999, BorderWidth: 1, BorderColor: core.ColorBorder, Background: ui.ColorInset}
				if s.autoCleanMin.Get() == m {
					st.Background = core.ColorAccent
					st.BorderColor = core.ColorAccent
				}
				return st
			},
			Children: []core.Node{
				core.View{
					Style: core.Style{},
					StyleFunc: func() core.Style {
						c := core.ColorTextMuted
						if s.autoCleanMin.Get() == m {
							c = core.ColorAccentText
						}
						return core.Style{Color: c}
					},
					Children: []core.Node{
						core.Text{
							Content: fmt.Sprintf("%d 分钟", m),
							StyleFunc: func() core.Style {
								c := core.ColorTextMuted
								if s.autoCleanMin.Get() == m {
									c = core.ColorAccentText
								}
								return core.Style{FontSize: 11.5, FontWeight: core.FontWeightMedium, Color: c}
							},
						},
					},
				},
			},
		})
	}

	return card("内存整理", "整理工作集、释放可回收内存页", nil,
		core.VStack(core.Style{AlignItems: core.AlignCenter, Gap: 8},
			ringGauge(ringGaugeCfg{
				TestID: "clean-mem-gauge",
				Size:   136,
				Value:  func() float64 { return s.mem.Get().UsedFraction() * 100 },
				Color:  func() core.Color { return memLevelColor(s.mem.Get().UsedFraction() * 100) },
				Center: []core.Node{
					core.Text{
						ContentFunc: func() string { return fmt.Sprintf("%.1f%%", s.mem.Get().UsedFraction()*100) },
						Style:       core.Style{FontSize: 24, LineHeight: 28, FontWeight: core.FontWeightSemibold, Color: core.ColorText, FontVariant: core.FontTabularNums},
					},
					core.Text{Content: "已用内存", Style: core.Style{FontSize: 10.5, Color: core.ColorTextMuted}},
				},
			}),
			core.HStack(core.Style{Gap: 10, JustifyContent: core.JustifyCenter},
				core.Text{ContentFunc: func() string { return "可用 " + fmtBytes(s.mem.Get().Available) }, Style: core.Style{FontSize: 12, Color: core.ColorSuccess, FontWeight: core.FontWeightMedium, FontVariant: core.FontTabularNums}},
				core.Text{Content: "·", Style: core.Style{FontSize: 12, Color: ui.ColorFaint}},
				core.Text{ContentFunc: func() string { return "总计 " + fmtBytes(s.mem.Get().Total) }, Style: core.Style{FontSize: 12, Color: core.ColorTextMuted, FontVariant: core.FontTabularNums}},
			),
			core.Text{ContentFunc: func() string {
				m := s.mem.Get()
				if s.info.OS == "windows" && m.CommitMax > 0 {
					return fmt.Sprintf("已提交 %.0f%%（%s / %s）· 系统缓存 %s",
						ratio(float64(m.CommitUsed), float64(m.CommitMax))*100, fmtBytes(m.CommitUsed), fmtBytes(m.CommitMax), fmtBytes(m.Cached))
				}
				if m.SwapTotal > 0 {
					return fmt.Sprintf("换页文件 %.0f%% 已用 · 系统缓存 %s", ratio(float64(m.SwapTotal-m.SwapFree), float64(m.SwapTotal))*100, fmtBytes(m.Cached))
				}
				return fmt.Sprintf("系统缓存 %s", fmtBytes(m.Cached))
			}, Style: core.Style{FontSize: 11, LineHeight: 16, Color: core.ColorTextMuted, FontVariant: core.FontTabularNums}},
		),
		nsgoui.Button{
			Text: "立即整理内存", Variant: ui.ButtonPrimary, Size: ui.SizeSmall, Flex: 1, TestID: "clean-mem-run",
			Busy: func() bool { return s.memBusy.Get() }, BusyLabel: "整理中…",
			OnPress: func() { s.runCleanMemory(false, "手动整理") },
		},
		core.Dynamic(func(cx *core.Scope) core.Node {
			if notice := s.cleanNotice.Get(); notice != "" {
				return core.View{
					Style: core.Style{
						Padding: core.Symmetric(8, 10), CornerRadius: 10,
						Background: core.ColorAccent.WithAlpha(0.10), BorderWidth: 1, BorderColor: core.ColorAccent.WithAlpha(0.25),
					},
					Children: []core.Node{
						core.Text{Content: notice, Style: core.Style{FontSize: 11.5, LineHeight: 16, Color: core.ColorText}, MaxLines: 3},
					},
				}
			}
			return core.View{}
		}),
		divider(),
		core.HStack(core.Style{Gap: 8, AlignItems: core.AlignCenter},
			core.Icon{SVG: lucide.Timer(), Style: core.Style{Width: core.Pt(14), Height: core.Pt(14), Color: core.ColorTextMuted}},
			core.VStack(core.Style{Gap: 1, FlexGrow: 1},
				core.Text{Content: "自动整理内存", Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium, Color: core.ColorText}},
				core.Text{ContentFunc: func() string {
					if s.nextCleanUnix.Get() > 0 && s.autoCleanMin.Get() > 0 {
						return "下次 " + time.Unix(s.nextCleanUnix.Get(), 0).Format("15:04:05")
					}
					return "常驻托盘期间按间隔后台执行"
				}, Style: core.Style{FontSize: 11, Color: core.ColorTextMuted}},
			),
			nsgoui.Switch{
				Label: "自动整理内存", TestID: "auto-clean-switch", Size: ui.SizeSmall,
				Checked: func() bool { return s.autoCleanMin.Get() > 0 },
				OnChange: func(on bool) {
					if on {
						s.toggleAutoClean(15)
					} else {
						s.toggleAutoClean(0)
					}
				},
			},
		),
		core.HStack(core.Style{Gap: 6}, pills...),
	)
}

// ---- volumes card ----

func (s *Store) volumesCard(cx *core.Scope) core.Node {
	return card("磁盘卷", "系统盘与数据卷的容量占用", nil,
		core.Dynamic(func(cx *core.Scope) core.Node {
			vols := s.volumes.Get()
			if len(vols) == 0 {
				return emptyState("未检测到磁盘卷信息")
			}
			var rows []core.Node
			for i, v := range vols {
				pct := ratio(float64(v.Total-v.Free), float64(v.Total))
				col := seriesColor(cx, i)
				if pct >= 0.88 {
					col = core.ColorDanger
				} else if pct >= 0.75 {
					col = core.ColorWarning
				}
				name := v.Label
				if name == "" || name == v.Mount {
					name = "卷 " + v.Mount
				}
				rows = append(rows, core.VStack(core.Style{Gap: 6, FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)},
					core.HStack(core.Style{Gap: 8, AlignItems: core.AlignCenter},
						core.Icon{SVG: lucide.HardDrive(), Style: core.Style{Width: core.Pt(14), Height: core.Pt(14), Color: col}},
						core.Text{Content: name, Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium, Color: core.ColorText}, MaxLines: 1},
						core.Text{Content: v.Mount, Style: core.Style{FontSize: 11, Color: ui.ColorFaint}, MaxLines: 1},
						core.Spacer(),
						core.Text{Content: fmt.Sprintf("%.0f%%", pct*100), Style: core.Style{FontSize: 12, FontWeight: core.FontWeightSemibold, Color: col, FontVariant: core.FontTabularNums}},
						core.Text{Content: fmt.Sprintf("剩余 %s / 共 %s", fmtBytes(v.Free), fmtBytes(v.Total)), Style: core.Style{FontSize: 11, Color: core.ColorTextMuted, FontVariant: core.FontTabularNums}},
					),
					bar(pct, col, 6),
				))
			}
			return core.HStack(core.Style{Gap: 24, AlignItems: core.AlignStretch}, rows...)
		}),
	)
}

// ---- junk card ----

func (s *Store) junkCard(cx *core.Scope) core.Node {
	headerRight := []core.Node{
		core.Dynamic(func(cx *core.Scope) core.Node {
			if s.junkScanning.Get() {
				return badge("扫描中…", core.ColorAccent)
			}
			if at := s.junkAt.Get(); at > 0 {
				return badge("更新于 "+fmtClock(at), core.ColorTextMuted)
			}
			return core.View{Style: core.Style{Height: core.Pt(0)}}
		}),
		nsgoui.Button{
			Text: "扫描", Variant: ui.ButtonSecondary, Size: ui.SizeSmall, TestID: "junk-scan",
			Busy: func() bool { return s.junkScanning.Get() }, BusyLabel: "扫描中…",
			OnPress: func() { s.scanJunk(false) },
		},
		nsgoui.Button{
			Text: "清理所选", Variant: ui.ButtonPrimary, Size: ui.SizeSmall, TestID: "junk-clean",
			Busy: func() bool { return s.junkCleaning.Get() }, BusyLabel: "清理中…",
			OnPress: s.askCleanJunk,
		},
	}
	return card("系统垃圾", "只清理白名单类别（缓存 / 日志 / 缩略图 / 回收站 / 临时文件）；系统级目录需管理员权限", headerRight,
		// progress strip while scanning / cleaning
		core.Dynamic(func(cx *core.Scope) core.Node {
			if !s.junkScanning.Get() && !s.junkCleaning.Get() {
				return core.View{Style: core.Style{Height: core.Pt(0)}}
			}
			return core.VStack(core.Style{Gap: 6, Padding: core.Symmetric(10, 12), CornerRadius: 10, Background: ui.ColorInset, BorderWidth: 1, BorderColor: core.ColorBorder},
				core.HStack(core.Style{Gap: 8, AlignItems: core.AlignCenter},
					dot(core.ColorAccent, true, 7),
					core.Text{ContentFunc: func() string { return s.junkPhase.Get() }, Style: core.Style{FontSize: 12, Color: core.ColorText, FlexGrow: 1}, MaxLines: 1},
					core.Text{ContentFunc: func() string { return fmt.Sprintf("%.0f%%", s.junkProgress.Get()*100) }, Style: core.Style{FontSize: 11.5, FontFamily: ui.Mono, Color: core.ColorTextMuted}},
				),
				barReactive(func() float64 { return s.junkProgress.Get() }, func() core.Color { return core.ColorAccent }, 5),
			)
		}),
		// last result banner
		core.Dynamic(func(cx *core.Scope) core.Node {
			if res := s.junkResult.Get(); res != "" {
				return core.HStack(core.Style{Gap: 8, AlignItems: core.AlignCenter, Padding: core.Symmetric(8, 11), CornerRadius: 10, Background: core.ColorSuccess.WithAlpha(0.10), BorderWidth: 1, BorderColor: core.ColorSuccess.WithAlpha(0.28)},
					core.Icon{SVG: lucide.CircleCheck(), Style: core.Style{Width: core.Pt(15), Height: core.Pt(15), Color: core.ColorSuccess}},
					core.Text{Content: "上次清理：" + res, Style: core.Style{FontSize: 12, Color: core.ColorText}},
				)
			}
			return core.View{Style: core.Style{Height: core.Pt(0)}}
		}),
		// summary + selection controls
		core.Dynamic(func(cx *core.Scope) core.Node {
			cats := s.junk.Get()
			if len(cats) == 0 && !s.junkScanned.Get() {
				if s.junkScanning.Get() {
					return core.Text{Content: "正在扫描磁盘垃圾…", Style: core.Style{FontSize: 12.5, Color: core.ColorTextMuted}}
				}
				return core.HStack(core.Style{Gap: 10, AlignItems: core.AlignCenter},
					core.Text{Content: "尚未扫描。点击「扫描」统计各缓存目录可释放的空间。", Style: core.Style{FontSize: 12.5, Color: core.ColorTextMuted, FlexGrow: 1}},
					btn("开始扫描", ui.ButtonPrimary, func() { s.scanJunk(false) }, "junk-scan-empty"),
				)
			}
			total, cleanable := int64(0), int64(0)
			cleanFiles := 0
			for _, c := range cats {
				total += c.Bytes
				if c.Cleanable {
					cleanable += c.Bytes
					cleanFiles += c.Files
				}
			}
			ids, selBytes, selFiles := s.selectedJunk()
			_ = ids
			return core.VStack(core.Style{Gap: 10},
				core.HStack(core.Style{Gap: 24, AlignItems: core.AlignCenter},
					junkStat("扫描总量", fmtBytes(total), core.ColorText),
					vDivider(),
					junkStat("可清理", fmtBytes(cleanable), core.ColorSuccess),
					vDivider(),
					junkStat("已选择", fmt.Sprintf("%s · %d 个文件", fmtBytes(selBytes), selFiles), core.ColorAccent),
					core.Spacer(),
					core.HStack(core.Style{Gap: 6, AlignItems: core.AlignCenter},
						btn("全选", ui.ButtonGhost, func() { s.setAllJunkSel(true) }, "junk-sel-all"),
						btn("全不选", ui.ButtonGhost, func() { s.setAllJunkSel(false) }, "junk-sel-none"),
					),
				),
				segmentBar(segBarCfg{Height: 12, Segments: func() []segment {
					var segs []segment
					for i, c := range cats {
						if c.Cleanable && c.Bytes > 0 {
							segs = append(segs, segment{Value: float64(c.Bytes), Color: seriesColor(cx, i)})
						}
					}
					return segs
				}}),
			)
		}),
		// category rows
		core.Dynamic(func(cx *core.Scope) core.Node {
			cats := s.junk.Get()
			sel := s.junkSel.Get()
			var totalCleanable int64
			for _, c := range cats {
				if c.Cleanable {
					totalCleanable += c.Bytes
				}
			}
			var rows []core.Node
			for i, c := range cats {
				cidx := i
				cat := c
				col := seriesColor(cx, cidx)
				pct := 0.0
				if totalCleanable > 0 {
					pct = ratio(float64(cat.Bytes), float64(totalCleanable))
				}
				checked := cat.Cleanable && sel[cat.ID]
				note := cat.Note
				var badges []core.Node
				if cat.NeedsAdmin {
					badges = append(badges, badge("需管理员", core.ColorWarning))
				}
				if !cat.Cleanable && !cat.NeedsAdmin {
					badges = append(badges, badge("仅统计", core.ColorTextMuted))
				}
				rightInfo := core.VStack(core.Style{Gap: 2, AlignItems: core.AlignEnd, FlexShrink: core.NoShrink, Width: core.Pt(150)},
					core.Text{Content: fmtBytes(cat.Bytes), Style: core.Style{FontSize: 13.5, FontWeight: core.FontWeightSemibold, Color: core.ColorText, FontVariant: core.FontTabularNums, TextAlign: core.TextAlignEnd}},
					core.Text{Content: fmt.Sprintf("%d 个文件%s", cat.Files, func() string {
						if cat.Cleanable && totalCleanable > 0 {
							return fmt.Sprintf(" · 占 %.0f%%", pct*100)
						}
						return ""
					}()), Style: core.Style{FontSize: 11, Color: core.ColorTextMuted, FontVariant: core.FontTabularNums, TextAlign: core.TextAlignEnd}},
				)
				rowKids := []core.Node{
					core.View{Style: core.Style{Width: core.Pt(18), FlexShrink: core.NoShrink}, Children: []core.Node{
						nsgoui.Checkbox{
							TestID:   "junk-" + cat.ID,
							Label:    cat.Title,
							Checked:  func() bool { cur := s.junkSel.Get(); return cur[cat.ID] && cat.Cleanable },
							Disabled: func() bool { return !cat.Cleanable || s.junkCleaning.Get() || s.junkScanning.Get() },
							OnChange: func(on bool) { s.setJunkSel(cat.ID, on) },
							Style:    core.Style{Padding: core.All(0)},
						},
					}},
					dot(col, false, 8),
					core.VStack(core.Style{Gap: 3, FlexGrow: 1, MinWidth: core.Pt(0)},
						core.HStack(core.Style{Gap: 7, AlignItems: core.AlignCenter},
							core.Text{Content: cat.Title, Style: core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, Color: core.ColorText}, MaxLines: 1},
							core.HStack(core.Style{Gap: 5}, badges...),
						),
						core.Text{Content: cat.Desc, Style: core.Style{FontSize: 11.5, LineHeight: 16, Color: core.ColorTextMuted}, MaxLines: 1},
						core.View{Style: core.Style{Width: core.Pct(100), Padding: core.Edges{Top: 2, Bottom: 2}}, Children: []core.Node{
							core.View{Style: core.Style{Width: core.Pct(100)},
								Children: func() []core.Node {
									if !cat.Cleanable {
										return nil
									}
									return []core.Node{bar(pct, col, 4)}
								}(),
							},
						}},
						func() core.Node {
							if note == "" {
								return core.View{}
							}
							return core.HStack(core.Style{Gap: 5, AlignItems: core.AlignCenter},
								core.Icon{SVG: lucide.Info(), Style: core.Style{Width: core.Pt(11), Height: core.Pt(11), Color: core.ColorWarning}},
								core.Text{Content: note, Style: core.Style{FontSize: 11, Color: core.ColorWarning}, MaxLines: 1},
							)
						}(),
					),
					rightInfo,
				}
				rows = append(rows, core.HStack(core.Style{
					Gap: 11, AlignItems: core.AlignCenter, Padding: core.Symmetric(11, 13),
					Background: ui.ColorInset, BorderWidth: 1, BorderColor: core.ColorBorder, CornerRadius: 12,
				}, rowKids...))
				_ = checked
			}
			if len(rows) == 0 {
				return emptyState("暂无可列出的垃圾类别")
			}
			return core.VStack(core.Style{Gap: 8}, rows...)
		}),
	)
}

func junkStat(label, val string, color core.Color) core.Node {
	return core.VStack(core.Style{Gap: 2},
		core.Text{Content: label, Style: core.Style{FontSize: 11, Color: core.ColorTextMuted}},
		core.Text{Content: val, Style: core.Style{FontSize: 15, FontWeight: core.FontWeightSemibold, Color: color, FontVariant: core.FontTabularNums}},
	)
}

var _ = platform.JunkCategory{}
