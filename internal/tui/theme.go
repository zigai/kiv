package tui

import (
	"strings"

	"charm.land/lipgloss/v2"
)

const (
	colorBg      = "#000000"
	colorBorder  = "#3a3a3a"
	colorDim     = "#6e6e6e"
	colorMuted   = "#9a9a9a"
	colorBright  = "#f2f2f2"
	colorInverse = "#e5e5e5"
)

type uiStyles struct {
	border  lipgloss.Style
	bright  lipgloss.Style
	muted   lipgloss.Style
	dim     lipgloss.Style
	pill    lipgloss.Style
	helpKey lipgloss.Style
}

func defaultStyles() uiStyles {
	bg := lipgloss.Color(colorBg)

	return uiStyles{
		border:  lipgloss.NewStyle().Foreground(lipgloss.Color(colorBorder)).Background(bg),
		bright:  lipgloss.NewStyle().Foreground(lipgloss.Color(colorBright)).Background(bg),
		muted:   lipgloss.NewStyle().Foreground(lipgloss.Color(colorMuted)).Background(bg),
		dim:     lipgloss.NewStyle().Foreground(lipgloss.Color(colorDim)).Background(bg),
		helpKey: lipgloss.NewStyle().Foreground(lipgloss.Color(colorBright)).Background(bg).Bold(true),
		pill: lipgloss.NewStyle().
			Foreground(lipgloss.Color(colorBg)).
			Background(lipgloss.Color(colorInverse)).
			Bold(true),
	}
}

func (s uiStyles) renderFrame(width int, canvasLines []string, footerLine string) string {
	innerWidth := max(width-2, 1)
	horizontal := strings.Repeat("─", innerWidth)
	top := s.border.Render("┌" + horizontal + "┐")
	bottom := s.border.Render("└" + horizontal + "┘")
	vbar := s.border.Render("│")

	var out strings.Builder
	out.Grow((width + 16) * (len(canvasLines) + 3))
	out.WriteString(top)

	for _, line := range canvasLines {
		out.WriteByte('\n')
		out.WriteString(vbar)
		out.WriteString(padToWidth(line, innerWidth))
		out.WriteString(vbar)
	}

	footerInner := max(innerWidth-2, 1)
	out.WriteByte('\n')
	out.WriteString(vbar)
	out.WriteByte(' ')
	out.WriteString(padToWidth(footerLine, footerInner))
	out.WriteByte(' ')
	out.WriteString(vbar)

	out.WriteByte('\n')
	out.WriteString(bottom)

	return out.String()
}

func padToWidth(line string, width int) string {
	w := lipgloss.Width(line)
	if w >= width {
		return line
	}

	return line + strings.Repeat(" ", width-w)
}

func compactPath(path, home string) string {
	if home != "" && (path == home || strings.HasPrefix(path, home+"/")) {
		return "~" + strings.TrimPrefix(path, home)
	}

	return path
}

func truncateLeft(text string, maxWidth int) string {
	if maxWidth <= 0 {
		return ""
	}

	if lipgloss.Width(text) <= maxWidth {
		return text
	}

	if maxWidth <= 1 {
		return "…"
	}

	runes := []rune(text)
	keep := maxWidth - 1
	if keep >= len(runes) {
		return text
	}

	return "…" + string(runes[len(runes)-keep:])
}

func truncateRight(text string, maxWidth int) string {
	if maxWidth <= 0 {
		return ""
	}

	if lipgloss.Width(text) <= maxWidth {
		return text
	}

	if maxWidth <= 1 {
		return "…"
	}

	runes := []rune(text)
	keep := maxWidth - 1
	if keep >= len(runes) {
		return text
	}

	return string(runes[:keep]) + "…"
}
