package tui

import (
	"fmt"
	"image"
	"image/color"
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

	return v.styles.renderFrame(v.renderCanvas(), padding+v.footerLayout().line+padding)
}

func (v *viewer) renderBorderless() string {
	if v.width <= 0 || v.height <= 0 {
		return ""
	}

	lines := v.renderCanvas()
	if v.trashTarget != "" {
		lines = append(lines, v.footerLayout().line)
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
	case v.overlay == overlayInfo || v.overlay == overlayMenu:
		if v.active != nil && v.loadErr == "" {
			fill = v.canvasFill()
		}

		card, rect := v.floatingCard(cols, rows)
		lines = v.renderFloatingCard(cols, rows, fill, card, rect)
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

func (v *viewer) floatingCard(cols int, rows int) ([]string, image.Rectangle) {
	if v.overlay == overlayMenu {
		return v.menu.render(cols, rows, v.styles, v.marked, v.currentPath())
	}

	return v.infoCard(cols, rows)
}

func (v *viewer) floatingCardRect(cols int, rows int) image.Rectangle {
	_, rect := v.floatingCard(cols, rows)

	return rect
}

func (v *viewer) ensureMenuLayout() {
	v.menu.render(v.canvasCols(), v.canvasRows(), v.styles, v.marked, v.currentPath())
}

func (v *viewer) renderFloatingCard(
	cols int,
	rows int,
	fill lipgloss.Style,
	card []string,
	rect image.Rectangle,
) []string {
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

func (v *viewer) footerSpec(width int, offsetX int) footerSpec {
	path := v.currentPath()

	spec := footerSpec{
		width:        width,
		offsetX:      offsetX,
		homeDir:      v.homeDir,
		currentPath:  path,
		statusText:   v.statusText,
		trashTarget:  v.trashTarget,
		trashAccept:  v.keys.FirstBinding(keymap.ScopeConfirm, keymap.ActionConfirmAccept),
		trashCancel:  v.keys.FirstBinding(keymap.ScopeConfirm, keymap.ActionConfirmCancel),
		overlayLabel: v.overlayLabel(),
		overlayRange: v.overlayRange(),
		pendingKeys:  strings.Join(v.matcher.Pending(), " "),
		watching:     v.watching,
		comparing:    v.anchorPath() != "",
		markedCount:  len(v.marked),
		isMarked:     v.marked[path],
		galleryIndex: v.index,
		galleryTotal: len(v.paths),
		hasImage:     v.active != nil,
		hovered:      v.hoverHit,
	}

	if v.active != nil {
		spec.transform = v.transforms[path].Label()
		spec.frameLabel = v.frameLabel()
		spec.imageW, spec.imageH = v.vp.ImageW, v.vp.ImageH
		spec.zoomPercent = v.vp.ZoomPercent()
		spec.zoomDim = v.vp.IsFitContain()

		if v.vp.FitMode == viewport.FitWidth || v.vp.FitMode == viewport.FitHeight {
			spec.fitBadge = v.vp.FitMode.String()
		}
	}

	return spec
}

func (v *viewer) overlayLabel() string {
	switch v.overlay {
	case overlayHelp:
		return " HELP "
	case overlayInfo:
		return " INFO "
	case overlayPicker:
		return " JUMP "
	case overlayMenu:
		if v.menu.mode == menuModeDirectory {
			return " BROWSE "
		}

		return " JUMP "
	case overlayNone:
	}

	return ""
}

func (v *viewer) overlayRange() string {
	if v.overlay != overlayHelp && v.overlay != overlayInfo {
		return ""
	}

	total, page := v.overlayContentRows(), v.overlayPageStep()
	if total <= page {
		return ""
	}

	first := min(max(v.overlayScroll, 0), total-page)

	return fmt.Sprintf("%d-%d/%d", first+1, first+page, total)
}

func (v *viewer) footerBounds() (int, int) {
	switch {
	case !v.borderless:
		if v.width < minFrameWidth || v.height < minFrameHeight {
			return 0, 0
		}

		return max(v.canvasCols()-2*footerPadding, 1), frameInset + footerPadding
	case v.trashTarget != "":
		return v.width, 0
	default:
		return 0, 0
	}
}

func (v *viewer) footerRow() int {
	if width, _ := v.footerBounds(); width <= 0 {
		return -1
	}

	if v.borderless {
		return v.height - 1
	}

	return v.height - frameInset - 1
}

func (v *viewer) footerLayout() footerLayout {
	width, offsetX := v.footerBounds()

	return renderFooterLayout(v.footerSpec(width, offsetX), v.styles)
}

func (v *viewer) footerHits() []footerHit {
	return v.footerLayout().hits
}
