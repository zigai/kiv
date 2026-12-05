package tui

import (
	"fmt"
	"image"
	"path/filepath"
	"slices"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/zigai/kiv/internal/halfblock"
	"github.com/zigai/kiv/internal/kitty"
	"github.com/zigai/kiv/internal/media"
	"github.com/zigai/kiv/internal/viewport"
)

const (
	footerPadding   = 1
	footerGap       = 2
	footerTextShare = 2 // status text may claim up to 1/2 of the footer
	footerPathShare = 4 // the file name may claim up to 1/4 of the footer
)

type frameKey struct {
	img       *media.Image // a reload produces a new image for the same path
	frame     int
	transform media.Transform
	bg        media.Background
}

type halfblockKey struct {
	frame     frameKey
	placement viewport.Placement
	cols      int
	rows      int
}

//exhaustruct:optional
type halfblockCache struct {
	frame  frameKey
	pixels image.Image
	key    halfblockKey
	lines  []string
}

func (v *viewer) render() string {
	if v.borderless {
		return v.renderBorderless()
	}

	if v.width < minFrameWidth || v.height < minFrameHeight {
		return ""
	}

	padding := v.styles.spaces(footerPadding)
	footerWidth := max(v.canvasCols()-2*footerPadding, 1)
	footer := fitLine(v.renderFooter(footerWidth), footerWidth, v.styles.base)

	return v.styles.renderFrame(v.renderCanvas(), padding+footer+padding)
}

func (v *viewer) renderBorderless() string {
	if v.width <= 0 || v.height <= 0 {
		return ""
	}

	lines := v.renderCanvas()
	if v.trashTarget != "" {
		lines = append(lines, fitLine(v.renderTrashPrompt(v.width), v.width, v.styles.base))
	}

	return strings.Join(lines, "\n")
}

func (v *viewer) renderCanvas() []string {
	cols, rows := v.canvasCols(), v.canvasRows()
	fill := v.styles.base

	var lines []string

	switch {
	case v.overlay == overlayHelp:
		lines = v.renderHelpLines(cols, rows)
	case v.overlay == overlayInfo:
		if v.active != nil && v.loadErr == "" {
			fill = fill.Background(canvasColor(v.bg))
		}

		lines = v.renderInfoOverlay(cols, rows, fill)
	case v.overlay == overlayPicker:
		lines = v.renderPickerLines(cols, rows)
	case v.loadErr != "":
		lines = v.renderErrorLines(cols, rows)
	default:
		fill = fill.Background(canvasColor(v.bg))
		lines = v.renderImageLines(cols, rows, fill)
	}

	return v.fillCanvasLines(lines, cols, rows, fill)
}

func (v *viewer) renderImageLines(cols int, rows int, fill lipgloss.Style) []string {
	switch {
	case v.loading && v.showLoading && rows > 0:
		text := fill.Foreground(lipgloss.Color(colorDim)).Render("loading…")
		indent := centerOffset(cols, lipgloss.Width(text))
		lines := make([]string, rows)
		lines[rows/2] = fill.Render(strings.Repeat(" ", indent)) + text

		return lines
	case v.active != nil && v.protocol == kitty.ProtocolHalfblock:
		return v.renderHalfblock(cols, rows, fill)
	case v.framing == kitty.FramingTmuxPassthrough && v.hasActiveView():
		return v.renderPlaceholders(cols, rows, fill)
	default:
		return nil
	}
}

func (v *viewer) renderInfoOverlay(cols int, rows int, fill lipgloss.Style) []string {
	card, rect := v.infoCard(cols, rows)
	if len(card) == 0 {
		return nil
	}

	switch {
	case v.active != nil && v.loadErr == "" && v.protocol == kitty.ProtocolHalfblock:
		base := v.fillCanvasLines(v.renderHalfblock(cols, rows, fill), cols, rows, fill)
		comp := lipgloss.NewCompositor(
			lipgloss.NewLayer(strings.Join(base, "\n")).Z(0),
			lipgloss.NewLayer(strings.Join(card, "\n")).X(rect.Min.X).Y(rect.Min.Y).Z(1),
		)

		return strings.Split(comp.Render(), "\n")
	case v.framing == kitty.FramingTmuxPassthrough && v.hasActiveView():
		return v.renderPlaceholdersWithCard(cols, rows, fill, card, rect)
	default:
		lines := make([]string, rows)
		prefix := fill.Render(strings.Repeat(" ", rect.Min.X))

		for i, line := range card {
			lines[rect.Min.Y+i] = prefix + line
		}

		return lines
	}
}

func (v *viewer) fillCanvasLines(lines []string, cols int, rows int, fill lipgloss.Style) []string {
	blank := fitLine("", cols, fill)
	out := make([]string, rows)

	for i := range out {
		if i >= len(lines) || lines[i] == "" {
			out[i] = blank
		} else {
			out[i] = fitLine(lines[i], cols, fill)
		}
	}

	return out
}

func (v *viewer) renderPlaceholdersWithCard(
	cols int,
	rows int,
	fill lipgloss.Style,
	card []string,
	rect image.Rectangle,
) []string {
	p := v.vp.Placement()
	bg := canvasColor(v.bg)
	lines := v.renderPlaceholders(cols, rows, fill)
	imgLeft := max(p.DstCol, 0)
	imgRight := min(p.DstCol+p.DstCols, cols)

	for i, cardLine := range card {
		row := rect.Min.Y + i
		if row < 0 || row >= rows {
			continue
		}

		rowLeft, rowRight := imgLeft, imgRight
		if row < p.DstRow || row >= p.DstRow+p.DstRows {
			rowLeft, rowRight = 0, 0
		}

		leftStart := min(rowLeft, rect.Min.X)
		leftEnd := min(max(rowRight, leftStart), rect.Min.X)
		rightStart := min(max(rowLeft, rect.Max.X), cols)
		rightEnd := min(max(rowRight, rightStart), cols)

		var b strings.Builder
		if leftStart > 0 {
			b.WriteString(fill.Render(strings.Repeat(" ", leftStart)))
		}

		if leftEnd > leftStart {
			if span := kitty.PlaceholderSpan(
				v.activeID,
				p,
				row,
				leftStart,
				leftEnd,
				bg,
			); span != "" {
				b.WriteString(span)
			} else {
				b.WriteString(fill.Render(strings.Repeat(" ", leftEnd-leftStart)))
			}
		}

		if gap := rect.Min.X - leftEnd; gap > 0 {
			b.WriteString(fill.Render(strings.Repeat(" ", gap)))
		}

		b.WriteString(cardLine)

		if gap := rightStart - rect.Max.X; gap > 0 {
			b.WriteString(fill.Render(strings.Repeat(" ", gap)))
		}

		if rightEnd > rightStart {
			b.WriteString(kitty.PlaceholderSpan(v.activeID, p, row, rightStart, rightEnd, bg))
		}

		lines[row] = b.String()
	}

	return lines
}

func (v *viewer) renderPlaceholders(cols int, rows int, fill lipgloss.Style) []string {
	placement := v.vp.Placement()
	lines := kitty.Placeholders(v.activeID, placement, cols, rows, canvasColor(v.bg))
	indent := strings.Repeat(" ", max(placement.DstCol, 0))

	for i, line := range lines {
		if rest, ok := strings.CutPrefix(line, indent); ok && indent != "" {
			lines[i] = fill.Render(indent) + rest
		}
	}

	return lines
}

func (v *viewer) renderHalfblock(cols int, rows int, fill lipgloss.Style) []string {
	upload := v.currentUploadKey()
	cache := &v.halfblock
	frame := frameKey{
		img:       v.active,
		frame:     upload.frame,
		transform: upload.transform,
		bg:        upload.bg,
	}
	key := halfblockKey{frame: frame, placement: v.vp.Placement(), cols: cols, rows: rows}

	if cache.key == key {
		return cache.lines
	}

	if cache.frame != frame {
		cache.frame = frame
		cache.pixels = v.active.RenderImage(frame.frame, frame.transform, frame.bg)
	}

	lines := halfblock.Render(cache.pixels, key.placement, cols, rows, canvasColor(v.bg))
	indent := strings.Repeat(" ", max(key.placement.DstCol, 0))

	for i, line := range lines {
		if rest, ok := strings.CutPrefix(line, indent); ok && indent != "" {
			lines[i] = fill.Render(indent) + rest
		}
	}

	cache.key = key
	cache.lines = lines

	return lines
}

func (v *viewer) renderErrorLines(cols int, rows int) []string {
	lines := make([]string, rows)
	if rows == 0 {
		return lines
	}

	label := v.styles.bright.Render("load failed: ")
	budget := max(cols-lipgloss.Width(label), 1)
	message := label + v.styles.muted.Render(truncateRight(v.loadErr, budget))
	lines[rows/2] = v.styles.center(message, cols)

	return lines
}

func (v *viewer) renderFooter(width int) string {
	if v.trashTarget != "" {
		return v.renderTrashPrompt(width)
	}

	separator := v.styles.spaces(footerGap)
	parts := v.footerParts()
	rightBudget := width - footerGap - v.footerTextReserve(width)

	// Parts are ordered from least to most important.
	for len(parts) > 1 && lipgloss.Width(strings.Join(parts, separator)) > rightBudget {
		parts = parts[1:]
	}

	right := strings.Join(parts, separator)
	left := v.renderFooterText(max(width-lipgloss.Width(right)-footerGap, 0))
	gap := max(width-lipgloss.Width(left)-lipgloss.Width(right), 0)

	return left + v.styles.spaces(gap) + right
}

func (v *viewer) footerTextReserve(width int) int {
	if v.statusText != "" {
		return min(lipgloss.Width(printable(v.statusText)), width/footerTextShare)
	}

	return min(
		lipgloss.Width(printable(filepath.Base(v.currentPath()))),
		width/footerPathShare,
	)
}

func (v *viewer) renderFooterText(budget int) string {
	if v.statusText != "" {
		return v.styles.bright.Render(truncateRight(v.statusText, budget))
	}

	if len(v.paths) == 0 {
		return ""
	}

	path := truncateLeft(compactPath(v.currentPath(), v.homeDir), budget)
	dir, name := filepath.Split(path)

	return v.styles.dim.Render(dir) + v.styles.bright.Render(name)
}

func (v *viewer) renderTrashPrompt(width int) string {
	const before, after = "trash ", "? [y/N]"

	budget := width - lipgloss.Width(before+after)
	name := truncateRight(filepath.Base(v.trashTarget), budget)

	return v.styles.bright.Render(before + name + after)
}

func (v *viewer) footerParts() []string {
	switch v.overlay {
	case overlayHelp:
		return []string{v.styles.pill.Render(" HELP ")}
	case overlayInfo:
		return []string{v.styles.pill.Render(" INFO ")}
	case overlayPicker:
		return []string{v.styles.pill.Render(" JUMP ")}
	case overlayNone:
	}

	return slices.DeleteFunc(
		slices.Concat(v.modeParts(), v.galleryParts(), v.imageParts()),
		func(part string) bool { return lipgloss.Width(part) == 0 },
	)
}

func (v *viewer) modeParts() []string {
	var parts []string

	if v.watching {
		parts = append(parts, v.styles.pill.Render(" WATCH "))
	}

	if v.anchorPath() != "" {
		parts = append(parts, v.styles.pill.Render(" CMP "))
	}

	return parts
}

func (v *viewer) galleryParts() []string {
	var parts []string

	if len(v.marked) > 0 {
		parts = append(parts, v.styles.bright.Render(fmt.Sprintf("★%d", len(v.marked))))
	}

	if v.marked[v.currentPath()] {
		parts = append(parts, v.styles.pill.Render(" SEL "))
	}

	if len(v.paths) > 1 {
		position := fmt.Sprintf("%d/%d", v.index+1, len(v.paths))
		parts = append(parts, v.styles.dim.Render(position))
	}

	return parts
}

func (v *viewer) imageParts() []string {
	if v.active == nil {
		return nil
	}

	fitBadge := ""
	if v.vp.FitMode == viewport.FitWidth || v.vp.FitMode == viewport.FitHeight {
		fitBadge = v.vp.FitMode.String()
	}

	zoomStyle := v.styles.bright
	if v.vp.IsFitted() {
		zoomStyle = v.styles.dim
	}

	return []string{
		v.styles.muted.Render(v.transforms[v.currentPath()].Label()),
		v.styles.bright.Render(v.frameLabel()),
		v.styles.bright.Render(fitBadge),
		v.styles.muted.Render(fmt.Sprintf("%d×%d", v.vp.ImageW, v.vp.ImageH)),
		zoomStyle.Render(fmt.Sprintf("%d%%", v.vp.ZoomPercent())),
	}
}
