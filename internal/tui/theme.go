package tui

import (
	"image/color"
	"strconv"
	"strings"
	"unicode"

	"charm.land/lipgloss/v2"

	"github.com/zigai/kiv/internal/config"
	"github.com/zigai/kiv/internal/media"
)

const (
	lightCanvasLevel = 0xf2
	opaque           = 0xff

	shortHexLen = 4
	longHexLen  = 7
	hexBase     = 16
	nibbleBits  = 4
)

type uiStyles struct {
	base      lipgloss.Style
	border    lipgloss.Style
	bright    lipgloss.Style
	muted     lipgloss.Style
	dim       lipgloss.Style
	pill      lipgloss.Style
	hover     lipgloss.Style
	hoverPill lipgloss.Style
	helpKey   lipgloss.Style
}

func buildStyles(theme config.ThemeConfig) uiStyles {
	terminalBG := config.IsTerminalBG(strings.TrimSpace(theme.BG))
	base := lipgloss.NewStyle()

	if !terminalBG {
		base = base.Background(lipgloss.Color(theme.BG))
	}

	pillFG := lipgloss.Color("#000000")

	switch {
	case strings.TrimSpace(theme.AccentFG) != "":
		pillFG = lipgloss.Color(theme.AccentFG)
	case !terminalBG:
		pillFG = lipgloss.Color(theme.BG)
	}

	pill := lipgloss.NewStyle().
		Foreground(pillFG).
		Background(lipgloss.Color(theme.Accent)).
		Bold(true)

	return uiStyles{
		base:      base,
		border:    base.Foreground(lipgloss.Color(theme.Border)),
		bright:    base.Foreground(lipgloss.Color(theme.FG)),
		muted:     base.Foreground(lipgloss.Color(theme.Muted)),
		dim:       base.Foreground(lipgloss.Color(theme.Dim)),
		pill:      pill,
		hover:     base.Foreground(lipgloss.Color(theme.FG)).Underline(true),
		hoverPill: pill.Underline(true),
		helpKey:   base.Foreground(lipgloss.Color(theme.FG)).Bold(true),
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
// image so its edges remain visible. A terminal background is unknown, so
// pixels blend against black there.
func (v *viewer) canvasColor() color.RGBA {
	if v.bg == media.BackgroundLight {
		return color.RGBA{R: lightCanvasLevel, G: lightCanvasLevel, B: lightCanvasLevel, A: opaque}
	}

	return parseHexColor(v.theme.BG)
}

func (v *viewer) canvasFill() lipgloss.Style {
	if v.bg == media.BackgroundLight {
		return v.styles.base.Background(v.canvasColor())
	}

	return v.styles.base
}

// parseHexColor reads #RGB or #RRGGBB and returns black for anything else,
// such as ANSI palette indexes whose RGB value depends on the terminal.
func parseHexColor(text string) color.RGBA {
	black := color.RGBA{R: 0, G: 0, B: 0, A: opaque}
	text = strings.TrimSpace(text)

	if !strings.HasPrefix(text, "#") {
		return black
	}

	var channels [3]uint8

	switch len(text) {
	case shortHexLen:
		for i := range channels {
			n, err := strconv.ParseUint(text[i+1:i+2], hexBase, 8)
			if err != nil {
				return black
			}

			// A single hex digit is at most 15, so the duplicated nibble fits.
			channels[i] = uint8(n<<nibbleBits | n) //nolint:gosec // G115: n is one hex digit.
		}
	case longHexLen:
		for i := range channels {
			n, err := strconv.ParseUint(text[1+2*i:3+2*i], hexBase, 8)
			if err != nil {
				return black
			}

			channels[i] = uint8(n)
		}
	default:
		return black
	}

	return color.RGBA{R: channels[0], G: channels[1], B: channels[2], A: opaque}
}

func centerOffset(outer int, inner int) int {
	const sides = 2

	return max((outer-inner)/sides, 0)
}

// fitLine pads or cuts a styled line to exactly width cells.
func fitLine(line string, width int, fill lipgloss.Style) string {
	if width <= 0 {
		return ""
	}

	current := lipgloss.Width(line)
	if current > width {
		line = lipgloss.NewStyle().MaxWidth(width).Render(line)
		current = lipgloss.Width(line)

		if current > width {
			line = ""
			current = 0
		}
	}

	if current < width {
		return line + fill.Render(strings.Repeat(" ", width-current))
	}

	return line
}

func compactPath(path string, home string) string {
	if home != "" && (path == home || strings.HasPrefix(path, home+"/")) {
		return "~" + strings.TrimPrefix(path, home)
	}

	return path
}

func truncateLeft(text string, maxWidth int) string {
	runes := []rune(sanitizeControl(text))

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
	runes := []rune(sanitizeControl(text))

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

// sanitizeControl keeps control characters in file names and metadata from reaching
// the terminal as escape sequences or line breaks.
func sanitizeControl(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return unicode.ReplacementChar
		}

		return r
	}, text)
}
