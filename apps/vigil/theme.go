package main

import "github.com/nsgo-dev/nsgo/core"

// vigilTheme returns the product theme: a deep-navy dark palette with a teal
// accent, and a soft blue-white light palette. It starts from NSGo's default
// theme so the ui package's tokens (inset, raised, field, track…) stay present.
func vigilTheme() *core.Theme {
	t := core.DefaultTheme()

	// ---- Dark ----
	t.Dark.Background = core.RGB(0x070c16)
	t.Dark.Surface = core.RGB(0x0e1626)
	t.Dark.SurfaceHover = core.RGB(0x16213a)
	t.Dark.SurfacePressed = core.RGB(0x1d2b47)
	t.Dark.Border = core.RGB(0x1c2a44)
	t.Dark.Text = core.RGB(0xe8eef9)
	t.Dark.TextMuted = core.RGB(0x8696b0)
	t.Dark.Accent = core.RGB(0x2dd4bf)
	t.Dark.AccentHover = core.RGB(0x5eead4)
	t.Dark.AccentPressed = core.RGB(0x14b8a6)
	t.Dark.AccentText = core.RGB(0x03201c)
	t.Dark.Danger = core.RGB(0xf87171)
	t.Dark.Warning = core.RGB(0xfbbf24)
	t.Dark.Success = core.RGB(0x34d399)
	t.Dark.Selection = core.RGBA(0x2dd4bf, 0.24)
	t.Dark.Focus = core.RGBA(0x2dd4bf, 0.75)
	t.Dark.Scrollbar = core.RGBA(0xe8eef9, 0.22)
	for name, c := range map[string]core.Color{
		"inset":                      core.RGB(0x0a1220),
		"raised":                     core.RGB(0x131e33),
		"field":                      core.RGB(0x0b1424),
		"fieldBorder":                core.RGB(0x223350),
		"line":                       core.RGB(0x1a2740),
		"faint":                      core.RGB(0x66758e),
		"accentFill":                 core.RGB(0x2dd4bf),
		"light":                      core.RGB(0xe8eef9),
		"onLight":                    core.RGB(0x0a1220),
		"track":                      core.RGB(0x1e2d48),
		"knob":                       core.RGB(0xf1f5fb),
		"code":                       core.RGB(0xcbd5e1),
		"info":                       core.RGB(0x38bdf8),
		"down":                       core.RGB(0xfb7185),
		"card":                       core.RGB(0x0e1626),
		"card-foreground":            core.RGB(0xe8eef9),
		"popover":                    core.RGB(0x101b2e),
		"popover-foreground":         core.RGB(0xe8eef9),
		"secondary":                  core.RGB(0x16233b),
		"secondary-foreground":       core.RGB(0xcbd5e1),
		"muted":                      core.RGB(0x16233b),
		"muted-foreground":           core.RGB(0x8696b0),
		"accent-foreground":          core.RGB(0x03201c),
		"destructive":                core.RGB(0xf87171),
		"input":                      core.RGBA(0xffffff, 0.12),
		"ring":                       core.RGB(0x2dd4bf),
		"sidebar":                    core.RGB(0x0a111f),
		"sidebar-foreground":         core.RGB(0xe8eef9),
		"sidebar-primary":            core.RGB(0x2dd4bf),
		"sidebar-primary-foreground": core.RGB(0x03201c),
		"sidebar-accent":             core.RGB(0x14213a),
		"sidebar-accent-foreground":  core.RGB(0xe8eef9),
		"sidebar-border":             core.RGB(0x18253e),
		"sidebar-ring":               core.RGB(0x2dd4bf),
		"chart-1":                    core.RGB(0x2dd4bf),
		"chart-2":                    core.RGB(0x60a5fa),
		"chart-3":                    core.RGB(0xfbbf24),
		"chart-4":                    core.RGB(0xc084fc),
		"chart-5":                    core.RGB(0xfb7185),
	} {
		t.Dark.SetColor(name, c)
	}

	// ---- Light ----
	t.Light.Background = core.RGB(0xf2f6fb)
	t.Light.Surface = core.RGB(0xffffff)
	t.Light.SurfaceHover = core.RGB(0xeef3fa)
	t.Light.SurfacePressed = core.RGB(0xe2eaf5)
	t.Light.Border = core.RGB(0xd9e3f0)
	t.Light.Text = core.RGB(0x0f1b2d)
	t.Light.TextMuted = core.RGB(0x5b6b82)
	t.Light.Accent = core.RGB(0x0d9488)
	t.Light.AccentHover = core.RGB(0x0f766e)
	t.Light.AccentPressed = core.RGB(0x115e59)
	t.Light.AccentText = core.RGB(0xffffff)
	t.Light.Danger = core.RGB(0xdc2626)
	t.Light.Warning = core.RGB(0xb45309)
	t.Light.Success = core.RGB(0x059669)
	t.Light.Selection = core.RGBA(0x0d9488, 0.20)
	t.Light.Focus = core.RGBA(0x0d9488, 0.55)
	t.Light.Scrollbar = core.RGBA(0x0f1b2d, 0.25)
	for name, c := range map[string]core.Color{
		"inset":                      core.RGB(0xeef3f9),
		"raised":                     core.RGB(0xffffff),
		"field":                      core.RGB(0xffffff),
		"fieldBorder":                core.RGB(0xcbd8e8),
		"line":                       core.RGB(0xe4ebf4),
		"faint":                      core.RGB(0x7c8ca3),
		"accentFill":                 core.RGB(0x0d9488),
		"light":                      core.RGB(0x0f1b2d),
		"onLight":                    core.RGB(0xffffff),
		"track":                      core.RGB(0xdbe4ef),
		"knob":                       core.RGB(0xffffff),
		"code":                       core.RGB(0x334155),
		"info":                       core.RGB(0x0284c7),
		"down":                       core.RGB(0xe11d48),
		"card":                       core.RGB(0xffffff),
		"card-foreground":            core.RGB(0x0f1b2d),
		"popover":                    core.RGB(0xffffff),
		"popover-foreground":         core.RGB(0x0f1b2d),
		"secondary":                  core.RGB(0xedf2f9),
		"secondary-foreground":       core.RGB(0x1e293b),
		"muted":                      core.RGB(0xedf2f9),
		"muted-foreground":           core.RGB(0x5b6b82),
		"accent-foreground":          core.RGB(0xffffff),
		"destructive":                core.RGB(0xdc2626),
		"input":                      core.RGB(0xcbd8e8),
		"ring":                       core.RGB(0x0d9488),
		"sidebar":                    core.RGB(0xffffff),
		"sidebar-foreground":         core.RGB(0x0f1b2d),
		"sidebar-primary":            core.RGB(0x0d9488),
		"sidebar-primary-foreground": core.RGB(0xffffff),
		"sidebar-accent":             core.RGB(0xedf3fa),
		"sidebar-accent-foreground":  core.RGB(0x0f1b2d),
		"sidebar-border":             core.RGB(0xe0e8f3),
		"sidebar-ring":               core.RGB(0x0d9488),
		"chart-1":                    core.RGB(0x0d9488),
		"chart-2":                    core.RGB(0x2563eb),
		"chart-3":                    core.RGB(0xd97706),
		"chart-4":                    core.RGB(0x7c3aed),
		"chart-5":                    core.RGB(0xe11d48),
	} {
		t.Light.SetColor(name, c)
	}

	t.Radius = 10
	return t
}
