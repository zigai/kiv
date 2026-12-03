package tui

import (
	"image/color"
	"strings"
	"unicode"

	"charm.land/lipgloss/v2"

	"github.com/zigai/kiv/internal/media"
)

const (
	colorBg      = "#000000"
	colorBorder  = "#3a3a3a"
	colorDim     = "#6e6e6e"
	colorMuted   = "#9a9a9a"
	colorBright  = "#f2f2f2"
	colorInverse = "#e5e5e5"

	lightCanvasLevel = 0xf2
	opaque           = 0xff
)

type uiStyles struct {
	base    lipgloss.Style
	border  lipgloss.Style
	bright  lipgloss.Style
	muted   lipgloss.Style
	dim     lipgloss.Style
	pill    lipgloss.Style
	helpKey lipgloss.Style
}

func defaultStyles() uiStyles {
	bg := lipgloss.Color(colorBg)
	base := lipgloss.NewStyle().Background(bg)

	return uiStyles{
		base:    base,
		border:  base.Foreground(lipgloss.Color(colorBorder)),
		bright:  base.Foreground(lipgloss.Color(colorBright)),
		muted:   base.Foreground(lipgloss.Color(colorMuted)),
		dim:     base.Foreground(lipgloss.Color(colorDim)),
		helpKey: base.Foreground(lipgloss.Color(colorBright)).Bold(true),
		pill: lipgloss.NewStyle().
			Foreground(bg).
			Background(lipgloss.Color(colorInverse)).
			Bold(true),
	}
}

// renderFrame draws the border around canvas lines and the footer, all of which
// must already span the inner width.
func (s uiStyles) renderFrame(canvasLines []string, footerLine string) string {
	horizontal := strings.Repeat("─", lipgloss.Width(footerLine))
	vbar := s.border.Render("│")

	var out strings.Builder

	out.WriteString(s.border.Render("┌" + horizontal + "┐"))

	for _, line := range canvasLines {
		out.WriteByte('\n')
		out.WriteString(vbar)
		out.WriteString(line)
		out.WriteString(vbar)
	}

	out.WriteByte('\n')
	out.WriteString(vbar)
	out.WriteString(footerLine)
	out.WriteString(vbar)
	out.WriteByte('\n')
	out.WriteString(s.border.Render("└" + horizontal + "┘"))

	return out.String()
}

func (s uiStyles) spaces(count int) string {
	if count <= 0 {
		return ""
	}

	return s.base.Render(strings.Repeat(" ", count))
}

func (s uiStyles) center(line string, width int) string {
	return s.spaces(centerOffset(width, lipgloss.Width(line))) + line
}

// canvasColor is the margin around the image. The checkerboard stays within the
// image so its edges remain visible.
func canvasColor(bg media.Background) color.RGBA {
	if bg == media.BackgroundLight {
		return color.RGBA{R: lightCanvasLevel, G: lightCanvasLevel, B: lightCanvasLevel, A: opaque}
	}

	return color.RGBA{R: 0, G: 0, B: 0, A: opaque}
}

func centerOffset(outer int, inner int) int {
	const sides = 2

	return max((outer-inner)/sides, 0)
}

// fitLine pads or cuts a styled line to exactly width cells.
func fitLine(line string, width int, fill lipgloss.Style) string {
	current := lipgloss.Width(line)

	switch {
	case current > width:
		return fitLine(lipgloss.NewStyle().MaxWidth(width).Render(line), width, fill)
	case current < width:
		return line + fill.Render(strings.Repeat(" ", width-current))
	default:
		return line
	}
}

func compactPath(path string, home string) string {
	if home != "" && (path == home || strings.HasPrefix(path, home+"/")) {
		return "~" + strings.TrimPrefix(path, home)
	}

	return path
}

func truncateLeft(text string, maxWidth int) string {
	runes := []rune(printable(text))

	if lipgloss.Width(string(runes)) <= maxWidth {
		return string(runes)
	}

	if maxWidth <= 0 {
		return ""
	}

	for len(runes) > 0 && lipgloss.Width(string(runes)) >= maxWidth {
		runes = runes[1:]
	}

	return "…" + string(runes)
}

func truncateRight(text string, maxWidth int) string {
	runes := []rune(printable(text))

	if lipgloss.Width(string(runes)) <= maxWidth {
		return string(runes)
	}

	if maxWidth <= 0 {
		return ""
	}

	for len(runes) > 0 && lipgloss.Width(string(runes)) >= maxWidth {
		runes = runes[:len(runes)-1]
	}

	return string(runes) + "…"
}

// printable keeps control characters in file names and metadata from reaching
// the terminal as escape sequences or line breaks.
func printable(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return unicode.ReplacementChar
		}

		return r
	}, text)
}
