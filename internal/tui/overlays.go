package tui

import (
	"cmp"
	"fmt"
	"image"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/zigai/kiv/internal/keymap"
	"github.com/zigai/kiv/internal/kitty"
	"github.com/zigai/kiv/internal/media"
	"github.com/zigai/kiv/internal/viewport"
)

const (
	helpMaxWidth    = 84
	helpMaxKeyWidth = 22
	helpMinDescRoom = 12
	helpGap         = 2
	helpIndent      = 2
	helpRowIndent   = 4
	helpKeyShare    = 3

	cardChrome     = 4 // border and one space of padding on each side
	cardPadding    = 2
	cardBorderRows = 2

	infoLabelWidth = 12
	maxRatioTerm   = 64
	byteUnit       = 1024
	digitGroup     = 3

	helpMouseNote     = "mouse: wheel zooms · drag pans · middle/2×click 1:1 · click footer & breadcrumbs"
	helpHintSeparator = " · "
)

var (
	helpScopeOrder = []keymap.Scope{
		keymap.ScopeViewer, keymap.ScopeOverlay, keymap.ScopeHelp, keymap.ScopeInfo,
		keymap.ScopePicker, keymap.ScopeConfirm, keymap.ScopeGlobal,
	}

	helpViewerCategories = []string{
		"Zoom & Fit", "Panning", "Gallery", "Compare", "Transform", "Appearance",
		"Animation", "Marking", "Files & Clipboard", "Overlays", "Session",
	}
)

type infoRow struct {
	label string
	value string
}

type helpRow struct {
	category string
	keys     string
	desc     string
	name     string
	bound    bool
}

type helpGroup struct {
	scope keymap.Scope
	rows  []helpRow
}

type helpHintTarget int

const (
	helpHintNone helpHintTarget = iota
	helpHintUnbound
	helpHintActionNames
	helpHintClose
)

type helpHintItem struct {
	keys   string
	label  string
	target helpHintTarget
}

type helpWidths struct {
	keys int
	desc int
}

func (v *viewer) helpGroups() []helpGroup {
	groups := make([]helpGroup, 0, len(helpScopeOrder))

	for _, scope := range helpScopeOrder {
		var rows []helpRow

		for _, spec := range keymap.ScopeSpecs(scope) {
			bound := len(v.keys.Bindings(scope, spec.Action)) > 0
			if !bound && !v.helpShowUnbound {
				continue
			}

			rows = append(rows, helpRow{
				category: spec.Category,
				keys:     v.keys.FormatBindings(scope, spec.Action),
				desc:     spec.Description,
				name:     string(scope) + "." + spec.Name,
				bound:    bound,
			})
		}

		if len(rows) == 0 {
			continue
		}

		if scope == keymap.ScopeViewer {
			slices.SortStableFunc(rows, func(a helpRow, b helpRow) int {
				return cmp.Compare(viewerCategoryRank(a.category), viewerCategoryRank(b.category))
			})
		}

		groups = append(groups, helpGroup{scope: scope, rows: rows})
	}

	return groups
}

func viewerCategoryRank(category string) int {
	if rank := slices.Index(helpViewerCategories, category); rank >= 0 {
		return rank
	}

	return len(helpViewerCategories)
}

func (v *viewer) helpWidths(groups []helpGroup, width int) helpWidths {
	var keys, desc, name int

	for _, group := range groups {
		for _, row := range group.rows {
			keys = max(keys, lipgloss.Width(row.keys))
			desc = max(desc, lipgloss.Width(row.desc))
			name = max(name, lipgloss.Width(row.name))
		}
	}

	keys = min(keys, helpMaxKeyWidth, max(width/helpKeyShare, 1))
	room := width - helpRowIndent - keys - helpGap

	if v.helpShowActionNames {
		room -= helpGap + name

		return helpWidths{keys: keys, desc: max(min(desc, room), helpMinDescRoom)}
	}

	return helpWidths{keys: keys, desc: max(min(desc, room), 0)}
}

func (v *viewer) helpContent(cols int) ([]string, []int) {
	width := min(cols, helpMaxWidth)
	if width <= 0 {
		return nil, nil
	}

	groups := v.helpGroups()
	widths := v.helpWidths(groups, width)
	lines := []string{v.helpHint(), ""}

	starts := make([]int, 0, len(groups))

	for i, group := range groups {
		if i > 0 {
			lines = append(lines, "")
		}

		starts = append(starts, len(lines))
		lines = append(lines, v.helpScopeHeader(group.scope))
		lines = append(lines, v.helpGroupLines(group, widths)...)
	}

	for i, line := range lines {
		lines[i] = fitLine(line, width, v.styles.base)
	}

	return lines, starts
}

func (v *viewer) helpHintItems() []helpHintItem {
	first := func(scope keymap.Scope, action keymap.Action) string {
		return v.keys.FirstBinding(scope, action)
	}

	scroll := slices.DeleteFunc(
		[]string{
			first(keymap.ScopeOverlay, keymap.ActionScrollDown),
			first(keymap.ScopeOverlay, keymap.ActionScrollUp),
		},
		func(key string) bool { return key == "" },
	)

	items := []helpHintItem{
		{
			keys:   first(keymap.ScopeHelp, keymap.ActionHelpToggleUnbound),
			label:  "unbound (" + onOff(v.helpShowUnbound) + ")",
			target: helpHintUnbound,
		},
		{
			keys:   first(keymap.ScopeHelp, keymap.ActionHelpToggleActionNames),
			label:  "action names (" + onOff(v.helpShowActionNames) + ")",
			target: helpHintActionNames,
		},
		{keys: strings.Join(scroll, "/"), label: "scroll", target: helpHintNone},
		{
			keys:   first(keymap.ScopeOverlay, keymap.ActionCloseOverlay),
			label:  "close",
			target: helpHintClose,
		},
	}

	return slices.DeleteFunc(items, func(item helpHintItem) bool { return item.keys == "" })
}

func (v *viewer) helpHint() string {
	items := v.helpHintItems()
	hints := make([]string, 0, len(items))

	for _, item := range items {
		hints = append(
			hints,
			v.styles.helpKey.Render(item.keys)+v.styles.dim.Render(" "+item.label),
		)
	}

	return strings.Join(hints, v.styles.dim.Render(helpHintSeparator))
}

func (v *viewer) helpHintAt(col int) helpHintTarget {
	x := 0

	for _, item := range v.helpHintItems() {
		width := lipgloss.Width(item.keys + " " + item.label)
		if col >= x && col < x+width {
			return item.target
		}

		x += width + lipgloss.Width(helpHintSeparator)
	}

	return helpHintNone
}

func (v *viewer) helpHintTargetAt(col int, row int) helpHintTarget {
	cols, rows := v.canvasCols(), v.canvasRows()

	content, _ := v.helpContent(cols)
	if v.overlayScroll != 0 || len(content) == 0 || rows <= 0 {
		return helpHintNone
	}

	visible := min(len(content), rows)
	width := lipgloss.Width(content[0])

	if row != centerOffset(rows, visible) {
		return helpHintNone
	}

	left := centerOffset(cols, width)
	if col < left || col >= left+min(width, cols) {
		return helpHintNone
	}

	return v.helpHintAt(col - left)
}

func onOff(on bool) string {
	if on {
		return "on"
	}

	return "off"
}

func (v *viewer) helpScopeHeader(scope keymap.Scope) string {
	header := v.styles.helpKey.Render(keymap.ScopeTitle(scope))
	if v.helpShowActionNames {
		header += v.styles.dim.Render("  [keys." + string(scope) + "]")
	}

	return header
}

func (v *viewer) helpGroupLines(group helpGroup, widths helpWidths) []string {
	if group.scope != keymap.ScopeViewer {
		lines := make([]string, 0, len(group.rows))
		for _, row := range group.rows {
			lines = append(lines, v.helpRowLine(row, helpIndent, widths))
		}

		return lines
	}

	lines := []string{v.styles.spaces(helpIndent) + v.styles.muted.Render(helpMouseNote)}
	category := ""

	for _, row := range group.rows {
		if row.category != category {
			category = row.category
			lines = append(lines, v.styles.spaces(helpIndent)+v.styles.dim.Render(category))
		}

		lines = append(lines, v.helpRowLine(row, helpRowIndent, widths))
	}

	return lines
}

func (v *viewer) helpRowLine(row helpRow, indent int, widths helpWidths) string {
	keyStyle, descStyle := v.styles.helpKey, v.styles.muted
	if !row.bound {
		keyStyle, descStyle = v.styles.dim, v.styles.dim
	}

	keys := fitLine(
		keyStyle.Render(truncateRight(row.keys, widths.keys)),
		widths.keys,
		v.styles.base,
	)
	desc := fitLine(
		descStyle.Render(truncateRight(row.desc, widths.desc)),
		widths.desc,
		v.styles.base,
	)
	line := v.styles.spaces(indent) + keys + v.styles.spaces(helpGap) + desc

	if v.helpShowActionNames {
		line += v.styles.spaces(helpGap) + v.styles.dim.Render(row.name)
	}

	return line
}

func (v *viewer) renderHelpLines(cols int, rows int) []string {
	content, starts := v.helpContent(cols)
	v.helpScopeLines = starts
	v.overlayScroll = min(max(v.overlayScroll, 0), max(len(content)-rows, 0))
	end := min(v.overlayScroll+rows, len(content))

	return v.centerBlock(content[v.overlayScroll:end], cols, rows)
}

func (v *viewer) infoContent(cols int) []string {
	content := []string{v.styles.helpKey.Render("Image Info")}
	content = append(content, v.renderInfoRows(v.imageInfo(), cols)...)

	if v.active != nil {
		if exifRows := exifInfo(v.active.EXIF); len(exifRows) > 0 {
			content = append(content, "", v.styles.helpKey.Render("EXIF"))
			content = append(content, v.renderInfoRows(exifRows, cols)...)
		}
	}

	return content
}

func (v *viewer) infoCard(cols int, rows int) ([]string, image.Rectangle) {
	content := v.infoContent(cols)
	visible := max(rows-cardBorderRows, 0)
	v.overlayScroll = min(max(v.overlayScroll, 0), max(len(content)-visible, 0))
	end := min(v.overlayScroll+visible, len(content))

	return v.cardBox(content[v.overlayScroll:end], maxLineWidth(content), cols, rows)
}

func maxLineWidth(lines []string) int {
	width := 0
	for _, line := range lines {
		width = max(width, lipgloss.Width(line))
	}

	return width
}

func (v *viewer) overlayContentRows() int {
	switch v.overlay {
	case overlayHelp:
		content, _ := v.helpContent(v.canvasCols())

		return len(content)
	case overlayInfo:
		return len(v.infoContent(v.canvasCols()))
	case overlayNone, overlayPicker, overlayMenu:
	}

	return 0
}

func (v *viewer) overlayPageStep() int {
	if v.overlay == overlayInfo {
		return max(v.canvasRows()-cardBorderRows, 1)
	}

	return max(v.canvasRows(), 1)
}

func (v *viewer) overlayMaxScroll() int {
	return max(v.overlayContentRows()-v.overlayPageStep(), 0)
}

func (v *viewer) clampOverlayScroll() {
	v.overlayScroll = min(max(v.overlayScroll, 0), v.overlayMaxScroll())
}

func (v *viewer) scrollOverlayTo(offset int) tea.Cmd {
	before := v.overlayScroll
	v.overlayScroll = offset
	v.clampOverlayScroll()

	// The info card moves the image's visible strips along with it.
	if v.overlay != overlayInfo || v.overlayScroll == before {
		return nil
	}

	return v.emit(v.placeSequence())
}

func (v *viewer) scrollOverlay(delta int) tea.Cmd {
	return v.scrollOverlayTo(v.overlayScroll + delta)
}

func (v *viewer) scrollOverlayToBottom() tea.Cmd {
	return v.scrollOverlayTo(v.overlayMaxScroll())
}

func (v *viewer) jumpHelpScope(direction int) tea.Cmd {
	if v.overlay != overlayHelp {
		return nil
	}

	_, v.helpScopeLines = v.helpContent(v.canvasCols())
	target := v.overlayScroll

	if direction > 0 {
		if next := slices.IndexFunc(v.helpScopeLines, func(line int) bool {
			return line > v.overlayScroll
		}); next >= 0 {
			target = v.helpScopeLines[next]
		}
	} else {
		for _, line := range slices.Backward(v.helpScopeLines) {
			if line < v.overlayScroll {
				target = line

				break
			}
		}
	}

	return v.scrollOverlayTo(target)
}

func (v *viewer) renderInfoRows(infoRows []infoRow, cols int) []string {
	budget := cols - cardChrome - infoLabelWidth
	lines := make([]string, 0, len(infoRows))

	for _, row := range infoRows {
		label := fitLine(v.styles.dim.Render(row.label), infoLabelWidth, v.styles.base)

		value := truncateRight(row.value, budget)
		if row.label == "File" {
			value = truncateLeft(row.value, budget)
		}

		lines = append(lines, label+v.styles.bright.Render(value))
	}

	return lines
}

func (v *viewer) imageInfo() []infoRow {
	infoRows := []infoRow{{label: "File", value: compactPath(v.currentPath(), v.homeDir)}}

	img := v.active
	if img == nil {
		return infoRows
	}

	tr := v.transforms[v.currentPath()]
	infoRows = append(infoRows,
		infoRow{label: "Format", value: formatLabel(img, tr)},
		infoRow{label: "Size", value: formatFileSize(img.FileSize)},
	)

	if !img.ModTime.IsZero() {
		infoRows = append(infoRows, infoRow{
			label: "Modified",
			value: img.ModTime.Format(time.DateTime),
		})
	}

	alpha := "no"
	if img.HasAlpha {
		alpha = "yes"
	}

	infoRows = append(infoRows, infoRow{
		label: "Color",
		value: cmp.Or(img.ColorModel, "unknown") + " · alpha: " + alpha,
	})

	if img.IsAnimated() {
		infoRows = append(infoRows, infoRow{label: "Animation", value: animationLabel(img)})
	}

	return append(infoRows, infoRow{label: "View", value: v.viewLabel(tr)})
}

func (v *viewer) viewLabel(tr media.Transform) string {
	fit := v.vp.FitMode.String()
	if v.vp.FitMode == viewport.FitNone {
		fit = "manual"
	}

	parts := []string{fmt.Sprintf("%d%%", v.vp.ZoomPercent()), fit}

	if !tr.IsIdentity() {
		parts = append(parts, tr.Label())
	}

	protocol := "kitty"
	if v.protocol == kitty.ProtocolHalfblock {
		protocol = "half-block"
	}

	return strings.Join(append(parts, "bg: "+v.bg.String(), protocol), " · ")
}

func (v *viewer) cardBox(
	content []string,
	natural int,
	cols int,
	rows int,
) ([]string, image.Rectangle) {
	if cols < cardChrome || rows < cardBorderRows {
		return nil, image.Rectangle{}
	}

	visible := content[:min(len(content), max(rows-cardBorderRows, 0))]
	inner := min(natural, max(cols-cardChrome, 0))
	horizontal := strings.Repeat("─", inner+cardPadding)
	card := make([]string, 0, len(visible)+cardBorderRows)
	card = append(card, v.styles.border.Render("┌"+horizontal+"┐"))

	for _, line := range visible {
		card = append(card, v.styles.border.Render("│ ")+
			fitLine(line, inner, v.styles.base)+v.styles.border.Render(" │"))
	}

	card = append(card, v.styles.border.Render("└"+horizontal+"┘"))

	width := inner + cardChrome
	col := centerOffset(cols, width)
	row := centerOffset(rows, len(card))

	return card, image.Rect(col, row, col+width, row+len(card))
}

func (v *viewer) centerBlock(block []string, cols int, rows int) []string {
	lines := make([]string, centerOffset(rows, len(block)), rows+len(block))

	for _, line := range block {
		lines = append(lines, v.styles.center(line, cols))
	}

	return lines[:min(len(lines), rows)]
}

func exifInfo(meta media.EXIF) []infoRow {
	camera := strings.TrimSpace(meta.Make + " " + meta.Model)
	if strings.HasPrefix(strings.ToLower(meta.Model), strings.ToLower(meta.Make)) {
		camera = meta.Model
	}

	all := []infoRow{
		{label: "Camera", value: camera},
		{label: "Lens", value: meta.Lens},
		{label: "Taken", value: meta.DateTime},
		{label: "Exposure", value: meta.Exposure},
		{label: "Aperture", value: meta.FNumber},
		{label: "ISO", value: positiveNumber(meta.ISO)},
		{label: "Focal", value: meta.FocalLength},
		{label: "Orientation", value: positiveNumber(meta.Orientation)},
	}

	var populated []infoRow

	for _, row := range all {
		if row.value != "" {
			populated = append(populated, row)
		}
	}

	return populated
}

func formatLabel(img *media.Image, tr media.Transform) string {
	label := fmt.Sprintf(
		"%s · %d×%d (%s)",
		img.Format, img.Width, img.Height, aspectRatio(img.Width, img.Height),
	)

	width, height := tr.Dimensions(img.Width, img.Height)
	if width != img.Width || height != img.Height {
		label += fmt.Sprintf(" → %d×%d", width, height)
	}

	return label
}

func aspectRatio(width int, height int) string {
	if width <= 0 || height <= 0 {
		return "?"
	}

	decimal := strconv.FormatFloat(float64(width)/float64(height), 'f', 2, 64)

	divisor, rest := width, height
	for rest != 0 {
		divisor, rest = rest, divisor%rest
	}

	ratioW, ratioH := width/divisor, height/divisor
	if max(ratioW, ratioH) > maxRatioTerm {
		return decimal
	}

	return fmt.Sprintf("%d:%d · %s", ratioW, ratioH, decimal)
}

func formatFileSize(size int64) string {
	exact := groupDigits(size) + " B"
	if size < byteUnit {
		return exact
	}

	value := float64(size)
	unit := ""

	for _, unit = range []string{"KiB", "MiB", "GiB", "TiB"} {
		value /= byteUnit
		if value < byteUnit {
			break
		}
	}

	return fmt.Sprintf("%.1f %s (%s)", value, unit, exact)
}

func groupDigits(n int64) string {
	digits := strconv.FormatInt(n, 10)

	var b strings.Builder

	for i, digit := range digits {
		if i > 0 && (len(digits)-i)%digitGroup == 0 {
			b.WriteByte(',')
		}

		b.WriteRune(digit)
	}

	return b.String()
}

func animationLabel(img *media.Image) string {
	loop := "infinite"
	if img.LoopCount > 0 {
		loop = strconv.Itoa(img.LoopCount)
	}

	return fmt.Sprintf("%d frames · loop: %s", len(img.Frames), loop)
}

func positiveNumber(n int) string {
	if n <= 0 {
		return ""
	}

	return strconv.Itoa(n)
}
