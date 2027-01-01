package fleet

import "github.com/nsgo-dev/nsgo/core"

// fleetTheme returns the client's theme: a deep-navy dark palette with a
// teal accent, and a soft blue-white light palette. It starts from NSGo's
// default theme so the ui package's tokens (inset, raised, field, track…)
// stay present.
func seriesColor(cx *core.Scope, i int) core.Color {
	dark := []core.Color{
		core.RGB(0x2dd4bf), core.RGB(0x60a5fa), core.RGB(0xfbbf24),
		core.RGB(0xc084fc), core.RGB(0xfb7185), core.RGB(0x38bdf8),
	}
	light := []core.Color{
		core.RGB(0x0d9488), core.RGB(0x2563eb), core.RGB(0xd97706),
		core.RGB(0x7c3aed), core.RGB(0xe11d48), core.RGB(0x0284c7),
	}
	if cx.Dark() {
		return dark[((i%len(dark))+len(dark))%len(dark)]
	}
	return light[((i%len(light))+len(light))%len(light)]
}

// levelColors maps a gauge level to its tone.
func levelColor(level string) core.Color {
	switch level {
	case "idle":
		return core.ColorTextMuted
	case "danger":
		return core.ColorDanger
	case "warn":
		return core.ColorWarning
	case "watch":
		return core.RGB(0x60a5fa)
	default:
		return core.ColorSuccess
	}
}

// levelTint returns a soft background for a level badge.
func levelTint(cx *core.Scope, level string) core.Color {
	c := levelColor(level)
	if cx.Dark() {
		return c.WithAlpha(0.16)
	}
	return c.WithAlpha(0.10)
}

// eventLevelColor maps an event level to its tone.
func eventLevelColor(level string) core.Color {
	switch level {
	case "error", "danger":
		return core.ColorDanger
	case "warn", "warning":
		return core.ColorWarning
	case "success":
		return core.ColorSuccess
	case "info":
		return core.RGB(0x38bdf8)
	default:
		return core.ColorTextMuted
	}
}
