package tui

import (
	"fmt"
	"image"
	"image/color"
	"path/filepath"
	"slices"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/zigai/kiv/internal/halfblock"
	"github.com/zigai/kiv/internal/keymap"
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

// cardRow holds the placement, card box, and styles shared by every row of a
// placeholder canvas that shows a card on top.
type cardRow struct {
	cols        int
	id          uint32
	cardRect    image.Rectangle
	place       viewport.Placement
	canvasColor color.RGBA
	fill        lipgloss.Style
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
			fill = v.canvasFill()
		}

		lines = v.renderInfoOverlay(cols, rows, fill)
	case v.overlay == overlayPicker:
		lines = v.renderPickerLines(cols, rows)
	case v.loadErr != "":
		lines = v.renderErrorLines(cols, rows)
	default:
		fill = v.canvasFill()
		lines = v.renderImageLines(cols, rows, fill)
	}

	return v.fillCanvasLines(lines, cols, rows, fill)
}

func (v *viewer) renderImageLines(cols int, rows int, fill lipgloss.Style) []string {
	switch {
	case v.loading && v.loadingVisible && rows > 0:
		text := fill.Foreground(lipgloss.Color(v.theme.Dim)).Render("loading…")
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
	cr := cardRow{
		cols:        cols,
		id:          v.activeID,
		cardRect:    rect,
		place:       v.vp.Placement(),
		canvasColor: v.canvasColor(),
		fill:        fill,
	}
	lines := v.renderPlaceholders(cols, rows, fill)

	for i, cardLine := range card {
		row := rect.Min.Y + i
		if row < 0 || row >= rows {
			continue
		}

		lines[row] = cr.render(row, cardLine)
	}

	return lines
}

// render draws one card row: the spaces before the card, the placeholder bands
// beside it, and the card text itself.
func (c cardRow) render(row int, cardLine string) string {
	imgLeft := max(c.place.DstCol, 0)
	imgRight := min(c.place.DstCol+c.place.DstCols, c.cols)

	rowLeft, rowRight := imgLeft, imgRight
	if row < c.place.DstRow || row >= c.place.DstRow+c.place.DstRows {
		rowLeft, rowRight = 0, 0
	}

	leftStart := min(rowLeft, c.cardRect.Min.X)
	leftEnd := min(max(rowRight, leftStart), c.cardRect.Min.X)
	rightStart := min(max(rowLeft, c.cardRect.Max.X), c.cols)
	rightEnd := min(max(rowRight, rightStart), c.cols)

	var b strings.Builder

	c.writeSpaces(&b, leftStart)

	if leftEnd > leftStart {
		if span := c.span(row, leftStart, leftEnd); span != "" {
			b.WriteString(span)
		} else {
			c.writeSpaces(&b, leftEnd-leftStart)
		}
	}

	c.writeSpaces(&b, c.cardRect.Min.X-leftEnd)

	b.WriteString(cardLine)

	c.writeSpaces(&b, rightStart-c.cardRect.Max.X)

	if rightEnd > rightStart {
		b.WriteString(c.span(row, rightStart, rightEnd))
	}

	return b.String()
}

func (c cardRow) writeSpaces(b *strings.Builder, count int) {
	if count > 0 {
		b.WriteString(c.fill.Render(strings.Repeat(" ", count)))
	}
}

func (c cardRow) span(row int, fromCol int, toCol int) string {
	return kitty.PlaceholderSpan(c.id, c.place, row, fromCol, toCol, c.canvasColor)
}

func (v *viewer) renderPlaceholders(cols int, rows int, fill lipgloss.Style) []string {
	placement := v.vp.Placement()
	lines := kitty.Placeholders(v.activeID, placement, cols, rows, v.canvasColor())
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

	lines := halfblock.Render(cache.pixels, key.placement, cols, rows, v.canvasColor())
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
		return min(lipgloss.Width(sanitizeControl(v.statusText)), width/footerTextShare)
	}

	return min(
		lipgloss.Width(sanitizeControl(filepath.Base(v.currentPath()))),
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
	const before = "trash "

	after := "?"
	if hint := v.trashPromptHint(); hint != "" {
		after += " [" + hint + "]"
	}

	budget := width - lipgloss.Width(before+after)
	name := truncateRight(filepath.Base(v.trashTarget), budget)

	return v.styles.bright.Render(before + name + after)
}

func (v *viewer) trashPromptHint() string {
	var keys []string

	for _, action := range []keymap.Action{keymap.ActionConfirmAccept, keymap.ActionConfirmCancel} {
		if key := v.keys.FirstBinding(keymap.ScopeConfirm, action); key != "" {
			keys = append(keys, key)
		}
	}

	return strings.Join(keys, "/")
}

func (v *viewer) footerParts() []string {
	var parts []string

	switch v.overlay {
	case overlayHelp:
		parts = v.overlayPill(" HELP ")
	case overlayInfo:
		parts = v.overlayPill(" INFO ")
	case overlayPicker:
		parts = []string{v.styles.pill.Render(" JUMP ")}
	case overlayNone:
		parts = slices.DeleteFunc(
			slices.Concat(v.modeParts(), v.galleryParts(), v.imageParts()),
			func(part string) bool { return lipgloss.Width(part) == 0 },
		)
	}

	if pending := v.matcher.Pending(); len(pending) > 0 {
		parts = append(parts, v.styles.pill.Render(" "+strings.Join(pending, " ")+" … "))
	}

	return parts
}

func (v *viewer) overlayPill(label string) []string {
	pill := v.styles.pill.Render(label)

	total, page := v.overlayContentRows(), v.overlayPageStep()
	if total <= page {
		return []string{pill}
	}

	first := min(max(v.overlayScroll, 0), total-page)
	position := fmt.Sprintf("%d-%d/%d", first+1, first+page, total)

	return []string{v.styles.dim.Render(position), pill}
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
	if v.vp.IsFitContain() {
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
