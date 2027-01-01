package fleet

import (
	"fmt"
	"math"
	"strings"

	"github.com/nsgo-dev/nsgo-ui/pkg/primitive"
	"github.com/nsgo-dev/nsgo-ui/pkg/segmented"
	"github.com/nsgo-dev/nsgo-ui/pkg/tabs"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

// ---- 设计系统基元 ----

const (
	cRadiusCard core.Points = 16
	cRadiusCtl  core.Points = 9
)

// cardStyle is the shared surface of every panel.
func cardStyle() core.Style {
	return core.Style{
		Background:   core.ColorSurface,
		BorderWidth:  1,
		BorderColor:  core.ColorBorder,
		CornerRadius: cRadiusCard,
		Padding:      core.All(18),
		Gap:          14,
		Direction:    core.Column,
	}
}

// cardRaw is a panel without a header.
func cardRaw(children ...core.Node) core.Node {
	return core.View{Style: cardStyle(), Children: children}
}

// withStyle returns a view node with its style adjusted. Applying flex sizing
// straight to a card keeps it a direct flex child of its row, which is what
// lets align-items: stretch make every card in the row the same height (a
// wrapper view would keep the stretch to itself).
func withStyle(node core.Node, fn func(*core.Style)) core.Node {
	v, ok := node.(core.View)
	if !ok {
		return node
	}
	fn(&v.Style)
	return v
}

// flexGrow lets a node share the row's free width with the given weight.
func flexGrow(node core.Node, grow float32) core.Node {
	return withStyle(node, func(s *core.Style) {
		s.FlexGrow = grow
		s.FlexBasis = core.Pt(0)
		s.MinWidth = core.Pt(0)
	})
}

// fixedWidth pins a node to a width inside a row.
func fixedWidth(node core.Node, w core.Points) core.Node {
	return withStyle(node, func(s *core.Style) {
		s.Width = core.Pt(w)
		s.FlexShrink = core.NoShrink
	})
}

// cardHead is a panel's header row: title, optional description and right
// accessories.
func cardHead(title, desc string, right ...core.Node) core.Node {
	left := core.VStack(core.Style{Gap: 3, FlexGrow: 1},
		core.Text{Content: title, Style: core.Style{FontSize: 14.5, LineHeight: 20, FontWeight: core.FontWeightSemibold, Color: core.ColorText}},
	)
	if desc != "" {
		left.Children = append(left.Children, core.Text{Content: desc, Style: core.Style{FontSize: 12, LineHeight: 16, Color: core.ColorTextMuted}})
	}
	return core.HStack(core.Style{Gap: 12, AlignItems: core.AlignCenter}, append([]core.Node{left}, right...)...)
}

// card is the base surface: a rounded panel with an optional header row.
func card(title, desc string, right []core.Node, children ...core.Node) core.Node {
	var head []core.Node
	if title != "" {
		head = append(head, cardHead(title, desc, right...))
	}
	body := append(head, children...)
	return core.View{Style: cardStyle(), Children: body}
}

// pageHeader is the title row at the top of a page.
func pageHeader(title, desc string, right ...core.Node) core.Node {
	left := core.VStack(core.Style{Gap: 3, FlexGrow: 1},
		core.Text{Content: title, Style: core.Style{FontSize: 22, LineHeight: 28, FontWeight: core.FontWeightSemibold, Color: core.ColorText, LetterSpacing: -0.2}},
		core.Text{Content: desc, Style: core.Style{FontSize: 12.5, LineHeight: 18, Color: core.ColorTextMuted}},
	)
	return core.HStack(core.Style{Gap: 12, AlignItems: core.AlignCenter}, append([]core.Node{left}, right...)...)
}

// pill is a small capsule label.
func pill(text string, fg, bg core.Color) core.Node {
	return core.View{
		Style: core.Style{
			Background:   bg,
			CornerRadius: 999,
			Padding:      core.Symmetric(4, 9),
			AlignSelf:    core.AlignStart,
		},
		Children: []core.Node{
			core.Text{Content: text, Style: core.Style{FontSize: 11, LineHeight: 15, FontWeight: core.FontWeightMedium, Color: fg}},
		},
	}
}

// dot is a small status dot with an optional pulse halo.
func dot(color core.Color, pulse bool, size core.Points) core.Node {
	if size == 0 {
		size = 8
	}
	inner := core.View{
		Style: core.Style{Width: core.Pt(size), Height: core.Pt(size), CornerRadius: size / 2, Background: color},
	}
	if !pulse {
		return inner
	}
	return core.ZStack(core.Style{Width: core.Pt(size), Height: core.Pt(size)},
		core.View{Class: "animate-ping", Style: core.Style{Width: core.Pt(size), Height: core.Pt(size), CornerRadius: size / 2, Background: color, Opacity: core.Alpha(0.55)}},
		inner,
	)
}

// iconBox is an icon on a rounded tinted tile.
func iconBox(icon func() *core.SVG, fg, bg core.Color, size core.Points) core.Node {
	if size == 0 {
		size = 34
	}
	return core.HStack(
		core.Style{
			Width: core.Pt(size), Height: core.Pt(size), CornerRadius: size * 0.3,
			Background: bg, JustifyContent: core.JustifyCenter, AlignItems: core.AlignCenter,
		},
		core.Icon{SVG: icon(), Style: core.Style{Width: core.Pt(size * 0.5), Height: core.Pt(size * 0.5), Color: fg}},
	)
}

// sectionLabel is a small uppercase-ish caption above groups.
func sectionLabel(text string) core.Node {
	return core.Text{
		Content: text,
		Style: core.Style{
			FontSize: 11, LineHeight: 15, FontWeight: core.FontWeightSemibold,
			Color: core.ColorTextMuted, LetterSpacing: 0.6,
		},
	}
}

// kvRow is a label / value line used in info panels.
func kvRow(label string, value core.Node) core.Node {
	return core.HStack(core.Style{Gap: 10, JustifyContent: core.JustifySpaceBetween, AlignItems: core.AlignCenter},
		core.Text{Content: label, Style: core.Style{FontSize: 12, Color: core.ColorTextMuted}},
		value,
	)
}

func kvText(label, value string) core.Node {
	return kvRow(label, core.Text{Content: value, Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium, Color: core.ColorText, FontVariant: core.FontTabularNums}})
}

// numText is a tabular-figure text node.
func numText(s string, size core.Points, weight core.FontWeight) core.Text {
	return core.Text{
		Content: s,
		Style:   core.Style{FontSize: size, LineHeight: size * 1.2, FontWeight: weight, Color: core.ColorText, FontVariant: core.FontTabularNums},
	}
}

// segItem is one option of a segmented control.
type segItem struct{ Value, Label string }

// segmentedControl wraps nsgo-ui's headless segmented control with the
// client's look: an inset track with a sliding thumb.
func segmentedControl(label string, value func() string, onChange func(string), items []segItem) core.Node {
	var kids []core.Node
	kids = append(kids, segmented.Indicator{
		View: core.View{
			Class: "absolute rounded-[7px] transition-all duration-200",
			Style: core.Style{
				Background:  core.ColorSurface,
				BorderWidth: 1,
				BorderColor: core.ColorBorder,
			},
		},
	})
	for _, it := range items {
		kids = append(kids, segmented.Item{
			Value: it.Value,
			View: core.View{
				TestID: "seg-" + label + "-" + it.Value,
				Label:  it.Label,
				Class:  "relative z-10 px-3 py-1 rounded-[7px] text-[12px] leading-[18px] text-text-muted data-selected:text-text data-selected:font-semibold cursor-pointer",
				Children: []core.Node{
					core.Text{Content: it.Label, Style: core.Style{FontSize: 12, LineHeight: 18, Color: core.ColorText}},
				},
			},
		})
	}
	return segmented.Root{
		Value:         value,
		OnValueChange: func(v string, _ *primitive.Details) { onChange(v) },
		View: core.View{
			Label: label,
			Role:  core.RoleRadioGroup,
			Style: core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          2,
				Padding:      core.All(3),
				Background:   ui.ColorInset,
				BorderWidth:  1,
				BorderColor:  core.ColorBorder,
				CornerRadius: 10,
				Position:     core.Relative,
			},
			Children: kids,
		},
	}
}

// tabItem is one tab of a tab bar.
type tabItem struct{ Value, Label string }

// tabBar wraps nsgo-ui's headless tabs with an underline indicator.
func tabBar(label string, value func() string, onChange func(string), items []tabItem, panels []core.Node) core.Node {
	var tabsNodes []core.Node
	var panelNodes []core.Node
	for _, it := range items {
		it := it
		tabsNodes = append(tabsNodes, tabs.Tab{
			Value: it.Value,
			View: core.View{
				TestID: "tab-" + label + "-" + it.Value,
				Label:  it.Label,
				Class:  "relative px-3 py-1.5 rounded-[8px] cursor-pointer",
				StyleFunc: func() core.Style {
					if value() == it.Value {
						return core.Style{Background: core.ColorAccent.WithAlpha(0.14), Hover: &core.Style{Background: core.ColorAccent.WithAlpha(0.18)}}
					}
					return core.Style{Hover: &core.Style{Background: core.ColorSurfaceHover}}
				},
				Children: []core.Node{
					core.Text{Content: it.Label, StyleFunc: func() core.Style {
						if value() == it.Value {
							return core.Style{FontSize: 12.5, LineHeight: 18, FontWeight: core.FontWeightSemibold, Color: core.ColorAccent}
						}
						return core.Style{FontSize: 12.5, LineHeight: 18, Color: core.ColorTextMuted}
					}},
				},
			},
		})
	}
	panelNodes = panels
	rootChildren := []core.Node{
		tabs.List{
			View: core.View{
				Style: core.Style{
					Direction: core.Row, Gap: 4, AlignItems: core.AlignCenter,
					Borders: core.Edges{Bottom: 1}, BorderColors: core.EdgeColors{Bottom: core.ColorBorder}, Padding: core.Edges{Bottom: 6},
				},
				Children: []core.Node{
					core.View{
						Style:    core.Style{Direction: core.Row, Gap: 2, FlexGrow: 1},
						Children: tabsNodes,
					},
				},
			},
		},
	}
	rootChildren = append(rootChildren, panelNodes...)
	return tabs.Root{
		Value:         value,
		OnValueChange: func(v string, _ *primitive.Details) { onChange(v) },
		View: core.View{
			Label:    label,
			Style:    core.Style{Direction: core.Column, Gap: 10, FlexGrow: 1, FlexShrink: core.Shrink(1)},
			Children: rootChildren,
		},
	}
}

// tabPanel builds a tabs.Panel node.
func tabPanel(value string, children ...core.Node) core.Node {
	return tabs.Panel{Value: value, View: core.View{Style: core.Style{Direction: core.Column, Gap: 10, FlexGrow: 1}, Children: children}}
}

// emptyState is a quiet placeholder.
func emptyState(text string) core.Node {
	return core.View{
		Style: core.Style{Padding: core.Symmetric(22, 12), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
		Children: []core.Node{
			core.Text{Content: text, Style: core.Style{FontSize: 12.5, Color: core.ColorTextMuted}},
		},
	}
}

// divider is a hairline.
func divider() core.Node {
	return core.View{Style: core.Style{Height: core.Pt(1), Background: core.ColorBorder, FlexShrink: core.NoShrink}}
}

// vDivider is a vertical hairline.
func vDivider() core.Node {
	return core.View{Style: core.Style{Width: core.Pt(1), Background: core.ColorBorder, AlignSelf: core.AlignStretch}}
}

// bar is a rounded progress track with a colored fill; pct is 0..1.
func bar(pct float64, color core.Color, height core.Points) core.Node {
	if height == 0 {
		height = 6
	}
	p := math.Max(0, math.Min(1, pct))
	var fill core.Node
	if p <= 0 {
		fill = core.View{Style: core.Style{Width: core.Pt(0), Height: core.Pt(height), CornerRadius: height / 2}}
	} else {
		fill = core.View{Style: core.Style{Width: core.Pct(float32(p * 100)), Height: core.Pt(height), CornerRadius: height / 2, Background: color}}
	}
	return core.View{
		Style: core.Style{
			Width: core.Pct(100), Height: core.Pt(height), CornerRadius: height / 2,
			Background: core.ColorBorder.WithAlpha(0.55),
			Overflow:   core.Hidden,
		},
		Children: []core.Node{fill},
	}
}

// barReactive is a bar whose fraction is read reactively.
func barReactive(pct func() float64, color func() core.Color, height core.Points) core.Node {
	if height == 0 {
		height = 6
	}
	return core.View{
		Style: core.Style{
			Width: core.Pct(100), Height: core.Pt(height), CornerRadius: height / 2,
			Background: core.ColorBorder.WithAlpha(0.55), Overflow: core.Hidden,
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Height: core.Pt(height), CornerRadius: height / 2},
				StyleFunc: func() core.Style {
					p := math.Max(0, math.Min(1, pct()))
					return core.Style{Width: core.Pct(float32(p * 100)), Background: color()}
				},
			},
		},
	}
}

// sparkline draws a compact area line chart on a canvas.
func sparkline(vals func() []float64, color func() core.Color, height core.Points, maxFixed float64) core.Node {
	if height == 0 {
		height = 36
	}
	return core.Canvas{
		Style:          core.Style{Width: core.Pct(100), Height: core.Pt(height)},
		ElementsHidden: true,
		Draw: func(d *core.Drawing, size core.Size) {
			data := vals()
			w, h := float32(size.Width), float32(size.Height)
			if len(data) < 2 || w <= 0 || h <= 0 {
				return
			}
			lo, hi := data[0], data[0]
			for _, v := range data {
				lo = min(lo, v)
				hi = max(hi, v)
			}
			if maxFixed > 0 {
				lo, hi = 0, maxFixed
			}
			if hi-lo < 1e-6 {
				hi = lo + 1
			}
			// headroom
			span := hi - lo
			lo -= span * 0.08
			hi += span * 0.08
			c := color()
			n := len(data)
			pt := func(i int) (float32, float32) {
				x := float32(i) * w / float32(n-1)
				y := h - float32((data[i]-lo)/(hi-lo))*h
				return x, y
			}
			// area fill
			d.BeginPath()
			x0, y0 := pt(0)
			d.MoveTo(x0, h)
			d.LineTo(x0, y0)
			for i := 1; i < n; i++ {
				x, y := pt(i)
				d.LineTo(x, y)
			}
			xn, _ := pt(n - 1)
			d.LineTo(xn, h)
			d.ClosePath()
			d.SetFillColor(c.WithAlpha(0.11)).Fill()

			// line
			d.BeginPath()
			d.MoveTo(x0, y0)
			for i := 1; i < n; i++ {
				x, y := pt(i)
				d.LineTo(x, y)
			}
			d.SetStrokeColor(c).SetLineWidth(1.6).SetLineCap(core.CapRound).SetLineJoin(core.JoinRound).Stroke()

			// last point dot
			lx, ly := pt(n - 1)
			d.SetFillColor(c).BeginPath().Arc(lx, ly, 2.4, 0, 2*math.Pi, false).Fill()
		},
	}
}

// fmtFloat renders a float with up to n decimals, trimming trailing zeros.
func fmtFloat(v float64, n int) string {
	s := fmt.Sprintf("%.*f", n, v)
	if strings.Contains(s, ".") {
		s = strings.TrimRight(s, "0")
		s = strings.TrimRight(s, ".")
	}
	return s
}

// ratio returns a/b clamped to [0,1].
func ratio(a, b float64) float64 {
	if b <= 0 {
		return 0
	}
	r := a / b
	if r < 0 {
		return 0
	}
	if r > 1 {
		return 1
	}
	return r
}

// tooltipButton is an icon button wrapped in nsgo-ui's tooltip.
func iconButton(icon func() *core.SVG, label string, onPress func(), testID string, selected func() bool) core.Node {
	return ui.IconButton{
		Icon:     icon,
		Label:    label,
		Size:     30,
		IconSize: 16,
		Selected: selected,
		OnPress:  onPress,
		TestID:   testID,
		Style:    core.Style{CornerRadius: 8},
	}
}
