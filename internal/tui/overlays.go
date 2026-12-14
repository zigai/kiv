package tui

import (
	"cmp"
	"fmt"
	"image"
	"strconv"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/zigai/kiv/internal/kitty"
	"github.com/zigai/kiv/internal/media"
	"github.com/zigai/kiv/internal/viewport"
)

const (
	helpKeyWidth   = 13
	helpItemWidth  = 37
	helpColumnGap  = 2
	helpItemIndent = 1

	cardChrome     = 4 // border and one space of padding on each side
	cardPadding    = 2
	cardBorderRows = 2

	infoLabelWidth = 12
	maxRatioTerm   = 64
	byteUnit       = 1024
	digitGroup     = 3
)

type helpItem struct {
	key  string
	desc string
}

type helpSection struct {
	title string
	items []helpItem
}

type infoRow struct {
	label string
	value string
}

func (v *viewer) helpColumns() [][]helpSection {
	k := v.keys

	return [][]helpSection{
		{
			{title: "Zoom & Pan", items: []helpItem{
				{
					key:  "wheel " + pairKeys(k.ZoomIn, k.ZoomOut, " "),
					desc: "Zoom (wheel at cursor)",
				},
				{
					key:  "drag " + dirKeys(k.PanLeft, k.PanDown, k.PanUp, k.PanRight, "arrows"),
					desc: "Pan",
				},
				{
					key: dirKeys(
						k.FinePanLeft,
						k.FinePanDown,
						k.FinePanUp,
						k.FinePanRight,
						"shift+arrows",
					),
					desc: "Fine pan",
				},
				{key: joinKeys(k.Fit), desc: "Fit to window"},
				{key: pairKeys(k.FitWidth, k.FitHeight, " / "), desc: "Fit width / height"},
				{key: joinKeys(k.Native), desc: "1:1 native pixels"},
			}},
			{title: "View & Animation", items: []helpItem{
				{key: pairKeys(k.RotateCW, k.RotateCCW, " / "), desc: "Rotate right / left"},
				{key: pairKeys(k.FlipH, k.FlipV, " / "), desc: "Flip horiz. / vertical"},
				{key: joinKeys(k.CycleBG), desc: "Cycle background"},
				{key: joinKeys(k.TogglePlay), desc: "Play / pause animation"},
				{key: pairKeys(k.PrevFrame, k.NextFrame, " / "), desc: "Previous / next frame"},
				{key: joinKeys(k.Info), desc: "Image info & EXIF"},
				{key: joinKeys(k.Borderless), desc: "Toggle borderless"},
			}},
		},
		{
			{title: "Gallery & Jump", items: []helpItem{
				{key: pairKeys(k.PrevImage, k.NextImage, " / "), desc: "Previous / next image"},
				{key: pairKeys(k.FirstImage, k.LastImage, " / "), desc: "First / last image"},
				{key: joinKeys(k.Jump), desc: "Jump to or filter"},
				{key: joinKeys(k.Compare), desc: "Compare, keeps view"},
				{key: joinKeys(k.SetAnchor), desc: "Set compare anchor"},
			}},
			{title: "Actions", items: []helpItem{
				{key: joinKeys(k.Mark), desc: "Mark / unmark image"},
				{key: joinKeys(k.Trash), desc: "Move to trash"},
				{key: pairKeys(k.CopyPath, k.CopyImage, " / "), desc: "Copy path / image"},
				{
					key:  pairKeys(k.OpenExternal, k.OpenExternalQuit, " / "),
					desc: "Open / open & quit",
				},
				{key: joinKeys(k.Reload), desc: "Reload image"},
				{key: joinKeys(k.Watch), desc: "Toggle live watch"},
				{key: joinKeys(k.Help), desc: "Toggle help"},
				{
					key:  joinKeys(append(append([]string(nil), k.Quit...), "esc")),
					desc: "Quit / close overlay",
				},
			}},
		},
	}
}

func joinKeys(keys []string) string {
	var clean []string

	for _, raw := range keys {
		if key := strings.TrimSpace(raw); key != "" {
			clean = append(clean, key)
		}
	}

	if len(clean) == 0 {
		return "—"
	}

	return strings.Join(clean, " / ")
}

func firstKey(keys []string) string {
	for _, raw := range keys {
		if key := strings.TrimSpace(raw); key != "" {
			return key
		}
	}

	return "—"
}

func pairKeys(a []string, b []string, sep string) string {
	return firstKey(a) + sep + firstKey(b)
}

func dirKeys(left []string, down []string, up []string, right []string, fallback string) string {
	parts := []string{firstKey(left), firstKey(down), firstKey(up), firstKey(right)}
	if strings.Join(parts, ",") == "left,down,up,right" {
		return fallback
	}

	if strings.Join(parts, ",") == "H,J,K,L" {
		return fallback
	}

	return strings.Join(parts, "")
}

func (v *viewer) renderHelpLines(cols int, rows int) []string {
	columns := v.helpColumns()
	left, right := v.renderHelpColumn(columns[0]), v.renderHelpColumn(columns[1])

	var block []string

	if cols >= 2*helpItemWidth+helpColumnGap {
		for i := range max(len(left), len(right)) {
			line := fitLine(lineAt(left, i), helpItemWidth+helpColumnGap, v.styles.base)
			block = append(block, line+fitLine(lineAt(right, i), helpItemWidth, v.styles.base))
		}
	} else {
		block = append(append(left, ""), right...)
		for i, line := range block {
			block[i] = fitLine(line, min(helpItemWidth, cols), v.styles.base)
		}
	}

	return v.centerBlock(block, cols, rows)
}

func (v *viewer) renderHelpColumn(sections []helpSection) []string {
	var lines []string

	for i, section := range sections {
		if i > 0 {
			lines = append(lines, "")
		}

		lines = append(lines, v.styles.helpKey.Render(section.title))

		for _, item := range section.items {
			key := fitLine(v.styles.helpKey.Render(item.key), helpKeyWidth, v.styles.base)
			indent := v.styles.spaces(helpItemIndent)
			lines = append(lines, indent+key+v.styles.muted.Render(item.desc))
		}
	}

	return lines
}

func (v *viewer) infoCard(cols int, rows int) ([]string, image.Rectangle) {
	content := []string{v.styles.helpKey.Render("Image Info")}
	content = append(content, v.renderInfoRows(v.imageInfo(), cols)...)

	if v.active != nil {
		if rowsEXIF := exifInfo(v.active.EXIF); len(rowsEXIF) > 0 {
			content = append(content, "", v.styles.helpKey.Render("EXIF"))
			content = append(content, v.renderInfoRows(rowsEXIF, cols)...)
		}
	}

	return v.cardBox(content, cols, rows)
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

func (v *viewer) renderCard(content []string, cols int, rows int) []string {
	card, _ := v.cardBox(content, cols, rows)

	return v.centerBlock(card, cols, rows)
}

func (v *viewer) cardBox(content []string, cols int, rows int) ([]string, image.Rectangle) {
	if cols < cardChrome || rows < cardBorderRows {
		return nil, image.Rectangle{}
	}

	visible := content[:min(len(content), max(rows-cardBorderRows, 0))]
	inner := 0

	for _, line := range visible {
		inner = max(inner, lipgloss.Width(line))
	}

	inner = min(inner, max(cols-cardChrome, 0))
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

func lineAt(lines []string, index int) string {
	if index >= len(lines) {
		return ""
	}

	return lines[index]
}
