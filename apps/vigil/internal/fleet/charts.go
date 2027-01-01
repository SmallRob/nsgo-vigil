package fleet

import (
	"fmt"
	"math"
	"time"

	"github.com/nsgo-dev/nsgo/base/plot"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

// ---- shared chart styles ----

var (
	gridStroke   = core.Style{Stroke: core.PaintColor(ui.ColorLine)}
	refStroke    = core.Style{Stroke: core.PaintColor(ui.Alpha(core.ColorText, 0.26)), StrokeDash: []core.Points{3, 4}}
	hoverDotBase = core.Style{Width: core.Pt(10), Height: core.Pt(10), CornerRadius: 5, BorderWidth: 2}
	hiddenStyle  = core.Style{Display: core.DisplayNone}
)

func axisTextStyle() core.Style {
	return core.Style{FontSize: 10.5, FontFamily: ui.Mono, FontVariant: core.FontTabularNums, Color: ui.ColorFaint}
}

func axisBelowStyle() core.Style {
	return axisTextStyle().Merge(core.Style{LineHeight: 13, Padding: core.Edges{Top: 8}})
}

func axisLeftStyle() core.Style {
	return axisTextStyle().Merge(core.Style{Padding: core.Edges{Right: 8}})
}

func wash(c core.Color, top float32) core.Style {
	return core.Style{Gradients: []core.Gradient{{Angle: 180, Stops: []core.ColorStop{{Color: ui.Alpha(c, top)}, {Color: ui.Alpha(c, 0)}}}}}
}

func tipCard(cx *core.Scope, children ...core.Node) core.Node {
	fin := ui.FinOf(cx)
	return core.View{
		Style:     core.Style{CornerRadius: 10, Padding: core.Symmetric(8, 10), Gap: 4, BorderWidth: 1},
		StyleFunc: func() core.Style { return fin.Menu().Style() },
		Children:  children,
	}
}

func tipTitle(cx *core.Scope, text func() string) core.Node {
	return core.Text{
		ContentFunc: text,
		Style:       core.Style{FontSize: 10.5, FontFamily: ui.Mono, LetterSpacing: 0.4, Color: ui.ColorFaint},
	}
}

func tipValue(text func() string) core.Node {
	return core.Text{
		ContentFunc: text,
		Style:       core.Style{FontSize: 13.5, FontWeight: core.FontWeightSemibold, FontVariant: core.FontTabularNums, Color: core.ColorText},
	}
}

func niceTicks(lo, hi float64, n int) []float64 {
	if n < 2 {
		n = 4
	}
	if hi <= lo {
		hi = lo + 1
	}
	raw := (hi - lo) / float64(n)
	mag := math.Pow(10, math.Floor(math.Log10(raw)))
	step := raw
	for _, m := range []float64{1, 2, 2.5, 5, 10} {
		if m*mag >= raw {
			step = m * mag
			break
		}
	}
	var out []float64
	for v := math.Ceil(lo/step) * step; v <= hi+step*0.001; v += step {
		out = append(out, math.Round(v/step)*step)
	}
	return out
}

// niceScale returns a rounded upper bound >= hi and the tick values from 0 to
// that bound, so the top grid line always carries a label.
func niceScale(hi float64, n int) (float64, []float64) {
	if hi <= 0 {
		hi = 1
	}
	if n < 2 {
		n = 4
	}
	raw := hi / float64(n)
	mag := math.Pow(10, math.Floor(math.Log10(raw)))
	step := raw
	for _, m := range []float64{1, 2, 2.5, 5, 10} {
		if m*mag >= raw {
			step = m * mag
			break
		}
	}
	top := math.Ceil(hi/step-1e-9) * step
	var out []float64
	for v := 0.0; v <= top+step*1e-3; v += step {
		out = append(out, math.Round(v/step)*step)
	}
	return top, out
}

func chartTimeLabel(ts, span float64) string {
	if ts <= 0 {
		return ""
	}
	t := time.Unix(int64(ts), 0)
	switch {
	case span >= 86400*2:
		return t.Format("01-02")
	case span <= 600:
		return t.Format("15:04:05")
	default:
		return t.Format("15:04")
	}
}

// ---- line / area chart ----

type lineChartCfg struct {
	TestID    string
	Label     string
	Points    func() [][2]float64 // [ts, value]
	Color     func() core.Color
	YMax      func() float64 // fixed 0..YMax when > 0
	FmtVal    func(float64) string
	TitleOf   func(float64) string
	Height    core.Points
	Rules     []float64
	XTicks    int
	Area      bool
	Smooth    bool
	YMaxIsPct bool
	// MaxPoints is an optional second series (e.g. per-minute peak) drawn as
	// a thin line; FmtMax formats it in the tooltip.
	MaxPoints func() [][2]float64
	MaxColor  func() core.Color
	FmtMax    func(float64) string
}

// lineChart draws a time series with an area wash, grid, hover cross-line,
// tooltip and optional dashed threshold rules.
func lineChart(cx *core.Scope, cfg lineChartCfg) core.Node {
	if cfg.Height == 0 {
		cfg.Height = 220
	}
	if cfg.FmtVal == nil {
		cfg.FmtVal = func(v float64) string { return fmt.Sprintf("%.1f", v) }
	}
	if cfg.TitleOf == nil {
		cfg.TitleOf = func(ts float64) string { return fmt.Sprint(ts) }
	}
	if cfg.Color == nil {
		cfg.Color = func() core.Color { return core.ColorAccent }
	}
	hover := core.NewSignal(cx, -1)
	tip := core.NewSignal(cx, 0)

	xs := func() []float64 {
		pts := cfg.Points()
		out := make([]float64, len(pts))
		for i, p := range pts {
			out[i] = p[0]
		}
		return out
	}
	ys := func() []float64 {
		pts := cfg.Points()
		out := make([]float64, len(pts))
		for i, p := range pts {
			out[i] = p[1]
		}
		return out
	}
	yMax := func() float64 {
		if cfg.YMax != nil {
			return cfg.YMax()
		}
		return 0
	}
	yDomain := func() (float64, float64) {
		if m := yMax(); m > 0 {
			return 0, m
		}
		vals := ys()
		if len(vals) == 0 {
			return 0, 1
		}
		lo, hi := vals[0], vals[0]
		for _, v := range vals {
			lo = min(lo, v)
			hi = max(hi, v)
		}
		if hi-lo < 1e-9 {
			hi = lo + 1
		}
		span := hi - lo
		return lo - span*0.10, hi + span*0.16
	}
	xDomain := func() (float64, float64) {
		s := xs()
		if len(s) == 0 {
			return 0, 1
		}
		if len(s) == 1 {
			return s[0] - 1, s[0] + 1
		}
		return s[0], s[len(s)-1]
	}
	xTicks := func() []float64 {
		lo, hi := xDomain()
		n := cfg.XTicks
		if n == 0 {
			n = 5
		}
		if n < 2 {
			n = 2
		}
		out := make([]float64, n)
		for i := range out {
			out[i] = lo + (hi-lo)*float64(i)/float64(n-1)
		}
		return out
	}
	gridTicks := func() []float64 {
		if m := yMax(); m > 0 {
			return []float64{0, m * 0.25, m * 0.5, m * 0.75, m}
		}
		lo, hi := yDomain()
		return niceTicks(lo, hi, 4)
	}
	// Labels only on interior ticks: a label on the top or bottom edge gets
	// nudged inward and overlaps its neighbour at the same edge.
	axisTicks := func() []float64 {
		t := gridTicks()
		if len(t) > 2 {
			return t[1 : len(t)-1]
		}
		return t
	}
	rulesInView := func() []float64 {
		lo, hi := yDomain()
		var out []float64
		for _, r := range cfg.Rules {
			if r > lo && r < hi {
				out = append(out, r)
			}
		}
		return out
	}

	grid := plot.Grid{
		Y:     gridTicks,
		Style: gridStroke,
	}
	ruleGrid := plot.Grid{
		Y:     rulesInView,
		Style: refStroke,
	}

	marks := []core.Node{grid, ruleGrid}
	if cfg.Area {
		marks = append(marks, plot.Area{
			BackgroundStyleFunc: func() core.Style { return wash(cfg.Color(), 0.14) },
			HoverDotStyle:       hiddenStyle,
			Curve:               curveOf(cfg.Smooth),
		})
	}
	marks = append(marks, plot.Line{
		Curve: curveOf(cfg.Smooth),
		StyleFunc: func() core.Style {
			return core.Style{Stroke: core.PaintColor(cfg.Color()), StrokeWidth: 2}
		},
		HoverDotStyleFunc: func() core.Style {
			s := hoverDotBase
			s.Background = cfg.Color()
			s.BorderColor = ui.ColorInset
			return s
		},
	})
	if cfg.MaxPoints != nil {
		maxColor := cfg.MaxColor
		if maxColor == nil {
			maxColor = cfg.Color
		}
		marks = append(marks, plot.Line{
			Y: func() []float64 {
				pts := cfg.MaxPoints()
				out := make([]float64, len(pts))
				for i, p := range pts {
					out[i] = p[1]
				}
				return out
			},
			X: func() []float64 {
				pts := cfg.MaxPoints()
				out := make([]float64, len(pts))
				for i, p := range pts {
					out[i] = p[0]
				}
				return out
			},
			Curve: curveOf(cfg.Smooth),
			StyleFunc: func() core.Style {
				return core.Style{Stroke: core.PaintColor(maxColor().WithAlpha(0.55)), StrokeWidth: 1.4}
			},
			HoverDotStyle: hiddenStyle,
		})
	}
	marks = append(marks,
		plot.Axis{
			Placement:  plot.AxisLeft,
			TickValues: axisTicks,
			Format: func(v float64, _ int) string {
				if yMax() > 0 && cfg.YMaxIsPct {
					return fmt.Sprintf("%.0f%%", v)
				}
				return cfg.FmtVal(v)
			},
			LabelStyle: axisLeftStyle(),
		},
		plot.Axis{
			Placement:  plot.AxisBottom,
			TickValues: xTicks,
			Format: func(v float64, _ int) string {
				lo, hi := xDomain()
				return chartTimeLabel(v, hi-lo)
			},
			LabelStyle: axisBelowStyle(),
		},
	)

	tipChildren := []core.Node{
		tipTitle(cx, func() string {
			pts := cfg.Points()
			if tip.Get() < 0 || tip.Get() >= len(pts) {
				return ""
			}
			return cfg.TitleOf(pts[tip.Get()][0])
		}),
		tipValue(func() string {
			pts := cfg.Points()
			if tip.Get() < 0 || tip.Get() >= len(pts) {
				return ""
			}
			return cfg.FmtVal(pts[tip.Get()][1])
		}),
	}
	if cfg.MaxPoints != nil {
		tipChildren = append(tipChildren, core.Text{ContentFunc: func() string {
			pts := cfg.MaxPoints()
			if tip.Get() < 0 || tip.Get() >= len(pts) {
				return ""
			}
			f := cfg.FmtMax
			if f == nil {
				f = cfg.FmtVal
			}
			return "峰值 " + f(pts[tip.Get()][1])
		}, Style: core.Style{FontSize: 11.5, Color: core.ColorTextMuted, FontVariant: core.FontTabularNums}})
	}

	// gutter keeps y-axis labels inside the card: they render past the
	// plot's left edge, so the wrapper reserves room for them.
	plotNode := plot.Plot{
		TestID:           cfg.TestID,
		Label:            cfg.Label,
		Count:            func() int { return len(cfg.Points()) },
		X:                xs,
		Y:                ys,
		XScale:           func() plot.Scale { lo, hi := xDomain(); return plot.LinearScale(lo, hi) },
		YScale:           func() plot.Scale { lo, hi := yDomain(); return plot.LinearScale(lo, hi) },
		Motion:           plot.Motion{Enter: &core.TimingConfig{Duration: 120 * time.Millisecond}},
		CrossLineStyle:   core.Style{Width: core.Pt(1), Background: core.ColorText.Faded(0.22)},
		DotStyle:         hoverDotBase,
		TooltipPlacement: plot.TooltipPointer,
		TooltipOffset:    12,
		Tooltip:          tipCard(cx, tipChildren...),
		OnHoverChange: func(i int) {
			hover.Set(i)
			if i >= 0 {
				tip.Set(i)
			}
		},
		Style:    core.Style{Height: core.Pt(cfg.Height), Margin: core.Edges{Bottom: 4}},
		Children: marks,
	}
	return core.View{Style: core.Style{Padding: core.Edges{Left: 48}}, Children: []core.Node{plotNode}}
}

func curveOf(smooth bool) plot.Curve {
	if smooth {
		return plot.CurveDefault
	}
	return plot.CurveLinear
}

// ---- ring gauge ----

type ringGaugeCfg struct {
	Size   core.Points
	Value  func() float64 // 0..100
	Color  func() core.Color
	Center []core.Node
}

func ringGauge(cfg ringGaugeCfg) core.Node {
	if cfg.Size == 0 {
		cfg.Size = 176
	}
	width := core.Points(12)
	outer := cfg.Size/2 - 4
	in := func() core.Length { return core.Pt(outer - width) }
	out := func() core.Length { return core.Pt(outer) }
	track := plot.Arc{
		StartAngle:  func() float32 { return 0 },
		EndAngle:    func() float32 { return 2 * math.Pi },
		InnerRadius: in, OuterRadius: out,
		StyleFunc: func() core.Style { return core.Style{Fill: core.PaintColor(cfg.Color().WithAlpha(0.14))} },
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
		NoHover: true,
		Motion: plot.Motion{
			Appear: &core.TimingConfig{Duration: 700 * time.Millisecond, Easing: core.Easing{Kind: core.EasingQuad, Mode: core.EaseModeOut}},
			Update: &core.TimingConfig{Duration: 500 * time.Millisecond, Easing: core.Easing{Kind: core.EasingQuad, Mode: core.EaseModeInOut}},
		},
		Style:    core.Style{Width: core.Pt(cfg.Size), Height: core.Pt(cfg.Size)},
		Children: []core.Node{track, load, center},
	}
}

// ---- bar chart ----

type barChartCfg struct {
	TestID    string
	Label     string
	Values    func() []float64
	Labels    func() []string // band category per row
	FmtVal    func(float64) string
	TitleOf   func(int) string
	Color     func() core.Color
	YMax      float64
	Height    core.Points
	MaxBand   core.Points
	PadInner  float32
	ShowLabel bool
}

func barChart(cx *core.Scope, cfg barChartCfg) core.Node {
	if cfg.Height == 0 {
		cfg.Height = 180
	}
	if cfg.FmtVal == nil {
		cfg.FmtVal = func(v float64) string { return fmt.Sprintf("%.0f", v) }
	}
	if cfg.Color == nil {
		cfg.Color = func() core.Color { return core.ColorAccent }
	}
	if cfg.TitleOf == nil {
		cfg.TitleOf = func(i int) string {
			l := cfg.Labels()
			if i >= 0 && i < len(l) {
				return l[i]
			}
			return fmt.Sprint(i)
		}
	}
	if cfg.PadInner == 0 {
		cfg.PadInner = 0.35
	}
	tip := core.NewSignal(cx, 0)

	yScale := func() (float64, []float64) {
		if cfg.YMax > 0 {
			return cfg.YMax, niceTicks(0, cfg.YMax, 3)
		}
		vals := cfg.Values()
		hi := 0.0
		for _, v := range vals {
			hi = max(hi, v)
		}
		if hi <= 0 {
			hi = 1
		}
		return niceScale(hi*1.08, 3)
	}
	yDomain := func() (float64, float64) {
		top, _ := yScale()
		return 0, top
	}
	ticks := func() []float64 {
		_, t := yScale()
		return t
	}
	marks := []core.Node{
		plot.Grid{Y: ticks, Style: gridStroke},
		plot.Bar{
			Value:    cfg.Values,
			Corners:  plot.Corners{TopLeft: 4, TopRight: 4},
			Stagger:  0.25,
			HoverDim: 0.55,
			StyleFunc: func() core.Style {
				return core.Style{Fill: core.PaintColor(cfg.Color())}
			},
		},
		plot.Axis{
			Placement:  plot.AxisLeft,
			TickValues: ticks,
			Format:     func(v float64, _ int) string { return cfg.FmtVal(v) },
			LabelStyle: axisLeftStyle(),
		},
	}
	if cfg.ShowLabel {
		marks = append(marks, plot.Axis{
			Placement: plot.AxisBottom,
			Format: func(_ float64, i int) string {
				l := cfg.Labels()
				if i >= 0 && i < len(l) {
					return l[i]
				}
				return ""
			},
			LabelStyle: axisBelowStyle(),
		})
	}
	plotNode := plot.Plot{
		TestID: cfg.TestID,
		Label:  cfg.Label,
		Count:  func() int { return len(cfg.Values()) },
		XScale: func() plot.Scale {
			return plot.BandScale(plot.Band{PaddingInner: cfg.PadInner, PaddingOuter: 0.12, MaxBandWidth: cfg.MaxBand})
		},
		YScale:           func() plot.Scale { lo, hi := yDomain(); return plot.LinearScale(lo, hi) },
		Motion:           plot.Motion{Enter: &core.TimingConfig{Duration: 120 * time.Millisecond}},
		CrossLineStyle:   core.Style{Width: core.Pct(100), Height: core.Pct(100), CornerRadius: 6, Background: core.ColorText.Faded(0.05)},
		TooltipPlacement: plot.TooltipPointer,
		TooltipOffset:    12,
		Tooltip: tipCard(cx,
			tipTitle(cx, func() string { return cfg.TitleOf(tip.Get()) }),
			tipValue(func() string {
				vals := cfg.Values()
				if tip.Get() < 0 || tip.Get() >= len(vals) {
					return ""
				}
				return cfg.FmtVal(vals[tip.Get()])
			}),
		),
		OnHoverChange: func(i int) {
			if i >= 0 {
				tip.Set(i)
			}
		},
		Style:    core.Style{Height: core.Pt(cfg.Height), Margin: core.Edges{Bottom: 4}},
		Children: marks,
	}
	return core.View{Style: core.Style{Padding: core.Edges{Left: 54}}, Children: []core.Node{plotNode}}
}

// ---- calendar heatmap ----

// calendarHeatmap draws a 52-week activity calendar: columns are weeks,
// rows are weekdays, cell intensity is the day's total seconds.
func calendarHeatmap(cx *core.Scope, days func() []DaySeconds, weeks int, height core.Points) core.Node {
	if weeks <= 0 {
		weeks = 53
	}
	if height == 0 {
		height = 150
	}
	type cell struct {
		Week int
		Day  int
		Date string
		Sec  float64
	}
	tip := core.NewSignal(cx, -1)
	cells := func() []cell {
		list := days()
		if len(list) == 0 {
			return nil
		}
		byDate := map[string]float64{}
		for _, d := range list {
			byDate[d.Day] = d.Seconds
		}
		// Anchor the grid on today and walk back whole weeks so the calendar
		// always shows the full 53-week span, with empty days left dark.
		now := time.Now()
		today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
		offset := (int(today.Weekday()) + 6) % 7
		start := today.AddDate(0, 0, -offset-(weeks-1)*7)
		var out []cell
		for d := start; !d.After(today); d = d.AddDate(0, 0, 1) {
			daysSince := int(d.Sub(start).Hours() / 24)
			week := daysSince / 7
			if week >= weeks {
				break
			}
			key := d.Format("2006-01-02")
			out = append(out, cell{Week: week, Day: (int(d.Weekday()) + 6) % 7, Date: key, Sec: byDate[key]})
		}
		return out
	}
	maxSec := func() float64 {
		m := 0.0
		for _, c := range cells() {
			m = max(m, c.Sec)
		}
		if m <= 0 {
			return 1
		}
		return m
	}
	weekLabels := make([]string, weeks)
	for i := range weekLabels {
		weekLabels[i] = fmt.Sprint(i)
	}
	dayLabels := []string{"一", "二", "三", "四", "五", "六", "日"}
	// buckets for tooltip
	weekIdx := func() []string {
		cs := cells()
		out := make([]string, len(cs))
		for i, c := range cs {
			out[i] = fmt.Sprint(c.Week)
		}
		return out
	}
	dayIdx := func() []string {
		cs := cells()
		out := make([]string, len(cs))
		for i, c := range cs {
			out[i] = dayLabels[c.Day]
		}
		return out
	}
	vals := func() []float64 {
		cs := cells()
		out := make([]float64, len(cs))
		for i, c := range cs {
			out[i] = c.Sec
		}
		return out
	}
	cs := cells()
	_ = cs
	ramp := func() plot.ColorScale {
		base := cx.ResolveColor(core.ColorBorder)
		accent := seriesColor(cx, 0)
		return plot.SequentialColors(
			base.WithAlpha(0.45),
			accent.WithAlpha(0.22),
			accent.WithAlpha(0.42),
			accent.WithAlpha(0.66),
			accent.WithAlpha(0.95),
		).Over(0, maxSec())
	}
	return plot.Plot{
		TestID: "apps-calendar",
		Label:  "52 周活跃日历",
		Count:  func() int { return len(cells()) },
		XScale: func() plot.Scale {
			return plot.BandScale(plot.Band{Domain: weekLabels, PaddingInner: 0.18, PaddingOuter: 0.05})
		},
		YScale: func() plot.Scale {
			return plot.BandScale(plot.Band{Domain: dayLabels, PaddingInner: 0.18, PaddingOuter: 0.05})
		},
		ColorScale:       ramp,
		Motion:           plot.Motion{Enter: &core.TimingConfig{Duration: 120 * time.Millisecond}},
		CrossLineStyle:   core.Style{Width: core.Pct(100), Height: core.Pct(100), CornerRadius: 4, OutlineWidth: 1.5, OutlineOffset: 1, OutlineColor: core.ColorText},
		TooltipPlacement: plot.TooltipPointer,
		TooltipOffset:    12,
		Tooltip: tipCard(cx,
			tipTitle(cx, func() string {
				cs := cells()
				if tip.Get() < 0 || tip.Get() >= len(cs) {
					return ""
				}
				return cs[tip.Get()].Date
			}),
			tipValue(func() string {
				cs := cells()
				if tip.Get() < 0 || tip.Get() >= len(cs) {
					return ""
				}
				if cs[tip.Get()].Sec <= 0 {
					return "无记录"
				}
				return fmtDur(cs[tip.Get()].Sec)
			}),
		),
		OnHoverChange: func(i int) { tip.Set(i) },
		Style:         core.Style{Height: core.Pt(height)},
		Children: []core.Node{
			plot.Cell{
				X:       weekIdx,
				Y:       dayIdx,
				Value:   vals,
				Corners: plot.AllCorners(3),
			},
			plot.Axis{
				Placement: plot.AxisLeft,
				Format: func(_ float64, i int) string {
					if i >= 0 && i < len(dayLabels) {
						return dayLabels[i]
					}
					return ""
				},
				LabelStyle: axisLeftStyle(),
			},
		},
	}
}
