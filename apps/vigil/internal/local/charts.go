package local

import (
	"math"
	"time"

	"github.com/nsgo-dev/nsgo/base/plot"
	"github.com/nsgo-dev/nsgo/core"
)

// ---- ring gauge ----

type ringGaugeCfg struct {
	TestID string
	Size   core.Points
	Value  func() float64
	Color  func() core.Color
	Center []core.Node
}

// ringGauge draws a circular progress arc (0..100) with content centered in it.
func ringGauge(cfg ringGaugeCfg) core.Node {
	if cfg.Size == 0 {
		cfg.Size = 150
	}
	width := core.Points(12)
	outer := cfg.Size/2 - 4
	in := func() core.Length { return core.Pt(outer - width) }
	out := func() core.Length { return core.Pt(outer) }
	track := plot.Arc{
		StartAngle:  func() float32 { return 0 },
		EndAngle:    func() float32 { return 2 * math.Pi },
		InnerRadius: in, OuterRadius: out,
		StyleFunc: func() core.Style { return core.Style{Fill: core.PaintColor(cfg.Color().WithAlpha(0.13))} },
	}
	load := plot.Arc{
		StartAngle: func() float32 { return 0 },
		EndAngle: func() float32 {
			v := math.Max(0, math.Min(100, cfg.Value()))
			return float32(v / 100 * 2 * math.Pi)
		},
		InnerRadius: in, OuterRadius: out,
		CornerRadius: width / 2,
		StyleFunc:    func() core.Style { return core.Style{Fill: core.PaintColor(cfg.Color())} },
	}
	center := core.VStack(
		core.Style{
			AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 2,
			Position: core.Absolute, Left: core.Pt(0), Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0),
		},
		cfg.Center...,
	)
	center.PointerEvents = core.PointerEventsNone
	return plot.Plot{
		TestID:  cfg.TestID,
		NoHover: true,
		Motion: plot.Motion{
			Appear: &core.TimingConfig{Duration: 600 * time.Millisecond, Easing: core.Easing{Kind: core.EasingQuad, Mode: core.EaseModeOut}},
			Update: &core.TimingConfig{Duration: 450 * time.Millisecond, Easing: core.Easing{Kind: core.EasingQuad, Mode: core.EaseModeInOut}},
		},
		Style:    core.Style{Width: core.Pt(cfg.Size), Height: core.Pt(cfg.Size)},
		Children: []core.Node{track, load, center},
	}
}

// ---- 60s memory / CPU trend chart ----

type trendChartCfg struct {
	TestID string
	Mem    func() []float64
	CPU    func() []float64
	Height core.Points
}

// trendChart draws the recent memory (area) and CPU (line) history on a
// 0..100% scale with 70% / 85% dashed threshold guides.
func trendChart(cx *core.Scope, cfg trendChartCfg) core.Node {
	if cfg.Height == 0 {
		cfg.Height = 172
	}
	return core.Canvas{
		TestID:         cfg.TestID,
		Style:          core.Style{Width: core.Pct(100), Height: core.Pt(cfg.Height)},
		ElementsHidden: true,
		Draw: func(d *core.Drawing, size core.Size) {
			w, h := float32(size.Width), float32(size.Height)
			if w <= 0 || h <= 0 {
				return
			}
			grid := core.ColorBorder
			for i := 0; i <= 4; i++ {
				y := h * float32(i) / 4
				d.BeginPath().MoveTo(0, y).LineTo(w, y)
				d.SetStrokeColor(grid.WithAlpha(0.7)).SetLineWidth(1).Stroke()
			}
			dashed := func(pct float64, col core.Color) {
				y := h - float32(pct/100)*h
				for x := float32(0); x < w; x += 12 {
					x2 := x + 6
					if x2 > w {
						x2 = w
					}
					d.BeginPath().MoveTo(x, y).LineTo(x2, y)
					d.SetStrokeColor(col.WithAlpha(0.38)).SetLineWidth(1).Stroke()
				}
			}
			dashed(70, core.ColorWarning)
			dashed(85, core.ColorDanger)

			memCol := seriesColor(cx, 0)
			cpuCol := seriesColor(cx, 1)
			drawSeries := func(vals []float64, col core.Color, area bool) {
				n := len(vals)
				if n < 2 {
					return
				}
				step := w / float32(n-1)
				pt := func(i int) (float32, float32) {
					v := vals[i]
					if v < 0 {
						v = 0
					}
					if v > 100 {
						v = 100
					}
					return float32(i) * step, h - float32(v/100)*h
				}
				if area {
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
					d.SetFillColor(col.WithAlpha(0.13)).Fill()
				}
				d.BeginPath()
				x0, y0 := pt(0)
				d.MoveTo(x0, y0)
				for i := 1; i < n; i++ {
					x, y := pt(i)
					d.LineTo(x, y)
				}
				d.SetStrokeColor(col).SetLineWidth(2).SetLineCap(core.CapRound).SetLineJoin(core.JoinRound).Stroke()
				lx, ly := pt(n - 1)
				d.SetFillColor(col).BeginPath().Arc(lx, ly, 3.2, 0, 2*math.Pi, false).Fill()
			}
			drawSeries(cfg.Mem(), memCol, true)
			drawSeries(cfg.CPU(), cpuCol, false)
		},
	}
}

// ---- segmented distribution bar ----

type segment struct {
	Value float64
	Color core.Color
}

type segBarCfg struct {
	Height   core.Points
	Segments func() []segment
}

// segmentBar renders a horizontal stacked bar whose segment widths follow the
// values (used for junk-category distribution and disk composition).
func segmentBar(cfg segBarCfg) core.Node {
	if cfg.Height == 0 {
		cfg.Height = 12
	}
	return core.HStack(
		core.Style{
			Width: core.Pct(100), Height: core.Pt(cfg.Height), CornerRadius: cfg.Height / 2,
			Background: core.ColorBorder.WithAlpha(0.45), Overflow: core.Hidden, Gap: 2, FlexShrink: core.NoShrink,
		},
		core.Dynamic(func(cx *core.Scope) core.Node {
			segs := cfg.Segments()
			total := 0.0
			for _, s := range segs {
				if s.Value > 0 {
					total += s.Value
				}
			}
			if total <= 0 {
				return core.View{Style: core.Style{FlexGrow: 1}}
			}
			var kids []core.Node
			for _, s := range segs {
				if s.Value <= 0 {
					continue
				}
				kids = append(kids, core.View{
					Style: core.Style{
						FlexGrow: float32(s.Value / total), FlexBasis: core.Pt(0), Height: core.Pct(100),
						Background: s.Color, CornerRadius: cfg.Height / 2,
					},
				})
			}
			return core.View{Style: core.Style{Direction: core.Row, FlexGrow: 1, Height: core.Pct(100), Gap: 2}, Children: kids}
		}),
	)
}
