package main

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
)

// iconTile renders an icon on a rounded tinted tile.
func iconTile(icon func() *core.SVG, fg, bg core.Color, size core.Points) core.Node {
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

// sectionTitle is the small caption above a navigation group.
func sectionTitle(text string) core.Node {
	return core.Text{
		Content: text,
		Style: core.Style{
			FontSize: 10.5, LineHeight: 14, FontWeight: core.FontWeightSemibold,
			Color: core.ColorTextMuted, LetterSpacing: 0.8,
			Padding: core.Edges{Left: 4, Top: 4},
		},
	}
}

// pillLabel is a compact capsule label.
func pillLabel(text string, fg, bg core.Color) core.Node {
	return core.View{
		Style: core.Style{
			Background: bg, CornerRadius: 999, Padding: core.Symmetric(3, 8),
			AlignSelf: core.AlignCenter,
		},
		Children: []core.Node{
			core.Text{Content: text, Style: core.Style{FontSize: 11, LineHeight: 15, FontWeight: core.FontWeightMedium, Color: fg}},
		},
	}
}

// statusDot is a small colored indicator.
func statusDot(color core.Color) core.Node {
	return core.View{
		Style: core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 4, Background: color},
	}
}

func navTestID(fullID string) string {
	return "nav-" + strings.ReplaceAll(fullID, ":", "-")
}
