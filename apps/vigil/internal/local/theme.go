package local

import "github.com/nsgo-dev/nsgo/core"

// localTheme returns the app theme: a deep ink-blue dark palette with an
// electric-blue accent plus a soft blue-white light palette. It starts from
// NSGo's default theme so ui package tokens (inset, raised, track…) exist.
func seriesColor(cx *core.Scope, i int) core.Color {
	dark := []core.Color{
		core.RGB(0x4d9fff), core.RGB(0x22d3ee), core.RGB(0xa78bfa),
		core.RGB(0xfbbf24), core.RGB(0xfb7185), core.RGB(0x34d399),
	}
	light := []core.Color{
		core.RGB(0x1f6feb), core.RGB(0x0891b2), core.RGB(0x7c3aed),
		core.RGB(0xd97706), core.RGB(0xe11d48), core.RGB(0x059669),
	}
	if cx.Dark() {
		return dark[((i%len(dark))+len(dark))%len(dark)]
	}
	return light[((i%len(light))+len(light))%len(light)]
}

// memLevelColor maps a memory usage percentage to its tone.
func memLevelColor(pct float64) core.Color {
	switch {
	case pct >= 85:
		return core.ColorDanger
	case pct >= 70:
		return core.ColorWarning
	default:
		return core.ColorSuccess
	}
}

// memLevelLabel describes memory usage in a short phrase.
func memLevelLabel(pct float64) string {
	switch {
	case pct >= 90:
		return "内存紧张"
	case pct >= 78:
		return "偏高"
	case pct >= 60:
		return "适中"
	default:
		return "充裕"
	}
}
