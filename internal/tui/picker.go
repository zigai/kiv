package tui

import (
	"fmt"
	"image"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/zigai/kiv/internal/keymap"
)

const (
	pickerMaxWidth  = 76
	pickerMaxRows   = 14
	pickerMarkWidth = 3
)

type pickerCard struct {
	lines    []string
	rect     image.Rectangle
	listTop  int
	listRows int
	start    int
}

//exhaustruct:optional
type picker struct {
	query   string
	names   []string // per gallery index, relative to the common directory
	matches []int
	cursor  int
}

func (p *picker) refresh(paths []string) {
	p.names = relativeNames(paths)
	p.filter()
}

func (p *picker) filter() {
	p.matches = nil
	p.cursor = 0

	number, err := strconv.Atoi(p.query)
	numbered := err == nil && number >= 1 && number <= len(p.names)

	if numbered {
		p.matches = append(p.matches, number-1)
	}

	query := strings.ToLower(p.query)

	for i, name := range p.names {
		if numbered && i == number-1 {
			continue
		}

		if strings.Contains(strings.ToLower(name), query) {
			p.matches = append(p.matches, i)
		}
	}
}

func (p *picker) setQuery(query string) {
	p.query = query
	p.filter()
}

func (p *picker) eraseRune() {
	if runes := []rune(p.query); len(runes) > 0 {
		p.setQuery(string(runes[:len(runes)-1]))
	}
}

func (p *picker) eraseWord() {
	if p.query == "" {
		return
	}

	rest := strings.TrimRightFunc(p.query, unicode.IsSpace)
	p.setQuery(strings.TrimRightFunc(rest, func(r rune) bool { return !unicode.IsSpace(r) }))
}

func (p *picker) insertText(text string) {
	p.setQuery(p.query + text)
}

func (p *picker) move(delta int) {
	p.cursor = max(min(p.cursor+delta, len(p.matches)-1), 0)
}

func (p *picker) wrap(delta int) {
	if count := len(p.matches); count > 0 {
		p.cursor = ((p.cursor+delta)%count + count) % count
	}
}

func (v *viewer) openPicker() tea.Cmd {
	v.picker = picker{}
	v.picker.refresh(v.paths)
	v.picker.move(v.index)

	return v.openOverlay(overlayPicker)
}

func (v *viewer) acceptPick() tea.Cmd {
	if len(v.picker.matches) == 0 {
		return nil
	}

	target := v.picker.matches[v.picker.cursor]
	closed := v.closeOverlay()

	return tea.Batch(closed, v.jumpTo(target))
}

func (v *viewer) acceptPickKeepOpen() tea.Cmd {
	if len(v.picker.matches) == 0 {
		return nil
	}

	return v.jumpTo(v.picker.matches[v.picker.cursor])
}

func (v *viewer) toggleMarkOfMatch() tea.Cmd {
	if len(v.picker.matches) > 0 {
		return v.toggleMarkOf(v.paths[v.picker.matches[v.picker.cursor]])
	}

	return nil
}

func (v *viewer) pickerPageRows() int {
	hints := v.pickerVisibleHints(v.canvasRows(), pickerInnerWidth(v.canvasCols()))

	return max(v.pickerListRows(v.canvasRows(), 1+len(hints)), 1)
}

func (v *viewer) pickerVisibleHints(rows int, inner int) []string {
	remaining := max(rows-cardBorderRows-1, 0)
	if remaining <= 1 {
		return nil
	}

	hints := v.pickerHints(len(v.paths), inner)
	if hintBudget := remaining - 1; hintBudget < len(hints) {
		return hints[:hintBudget]
	}

	return hints
}

func (v *viewer) pickerListRows(rows int, headerRows int) int {
	return min(max(len(v.paths), 1), pickerMaxRows, max(rows-cardBorderRows-headerRows, 0))
}

func pickerInnerWidth(cols int) int {
	return max(min(cols-cardChrome, pickerMaxWidth), 1)
}

func (v *viewer) renderPickerLines(cols int, rows int) []string {
	return v.centerBlock(v.pickerCard(cols, rows).lines, cols, rows)
}

func (v *viewer) pickerCard(cols int, rows int) pickerCard {
	inner := pickerInnerWidth(cols)

	cursor := v.styles.bright.Render("█")
	prompt := v.styles.helpKey.Render("/ ")
	queryBudget := inner - lipgloss.Width(prompt+cursor)
	query := v.styles.bright.Render(truncateLeft(v.picker.query, queryBudget))

	content := make([]string, 0, 1+len(v.paths))
	content = append(content, fitLine(prompt+query+cursor, inner, v.styles.base))

	for _, hint := range v.pickerVisibleHints(rows, inner) {
		content = append(content, v.styles.dim.Render(hint))
	}

	headerRows := len(content)
	listRows := v.pickerListRows(rows, headerRows)

	if listRows > 0 {
		content = append(content, v.renderMatches(listRows, inner)...)
	}

	card, rect := v.cardBox(content, maxLineWidth(content), cols, rows)

	return pickerCard{
		lines:    card,
		rect:     rect,
		listTop:  rect.Min.Y + 1 + headerRows,
		listRows: min(listRows, max(rect.Dy()-cardBorderRows-headerRows, 0)),
		start:    v.pickerWindow(listRows),
	}
}

func (v *viewer) pickerWindow(listRows int) int {
	// Keep the cursor near the middle of the window.
	lastStart := max(len(v.picker.matches)-listRows, 0)

	return min(max(v.picker.cursor-listRows/2, 0), lastStart)
}

func (v *viewer) pickerRowAt(col int, row int) int {
	return v.pickerCard(v.canvasCols(), v.canvasRows()).rowAt(col, row)
}

func (card pickerCard) rowAt(col int, row int) int {
	insideX := col >= card.rect.Min.X+1 && col < card.rect.Max.X-1
	insideY := row >= card.listTop && row < card.listTop+card.listRows

	if !insideX || !insideY {
		return -1
	}

	return row - card.listTop
}

func (v *viewer) pickerMatchAt(col int, row int) (int, bool) {
	card := v.pickerCard(v.canvasCols(), v.canvasRows())

	visible := card.rowAt(col, row)
	if visible < 0 {
		return 0, false
	}

	index := card.start + visible

	return index, index < len(v.picker.matches)
}

func (v *viewer) renderMatches(listRows int, inner int) []string {
	lines := make([]string, listRows)

	if len(v.picker.matches) == 0 {
		lines[0] = v.styles.muted.Render("no matches")

		return lines
	}

	start := v.pickerWindow(listRows)
	end := min(start+listRows, len(v.picker.matches))

	for row, index := range v.picker.matches[start:end] {
		prefix, name := v.matchLabel(index, inner)

		switch {
		case start+row == v.picker.cursor:
			lines[row] = fitLine(v.styles.pill.Render(prefix+name), inner, v.styles.pill)
		case row == v.pickerHoverRow:
			lines[row] = v.styles.bright.Render(prefix) + v.styles.hover.Render(name)
		default:
			lines[row] = v.styles.muted.Render(prefix + name)
		}
	}

	return lines
}

func (v *viewer) matchLabel(index int, inner int) (string, string) {
	current, marked := " ", " "

	if index == v.index {
		current = "•"
	}

	if v.marked[v.paths[index]] {
		marked = "★"
	}

	position := fmt.Sprintf("[%d] ", index+1)
	budget := inner - pickerMarkWidth - lipgloss.Width(position)

	return current + marked + " " + position, truncateLeft(v.picker.names[index], budget)
}

func (v *viewer) pickerHints(count int, width int) []string {
	typing := fmt.Sprintf("type index (1-%d) or filter filename", count)

	keys := v.pickerKeyHints()
	if keys == "" {
		return []string{truncateRight(typing, width)}
	}

	if joined := typing + " · " + keys; lipgloss.Width(joined) <= width {
		return []string{joined}
	}

	return []string{truncateRight(typing, width), truncateRight(keys, width)}
}

func (v *viewer) pickerKeyHints() string {
	first := func(action keymap.Action) string {
		return hintKeyLabel(v.keys.FirstBinding(keymap.ScopePicker, action))
	}

	var parts []string

	moves := slices.DeleteFunc(
		[]string{first(keymap.ActionPickerMoveUp), first(keymap.ActionPickerMoveDown)},
		func(label string) bool { return label == "" },
	)
	if len(moves) > 0 {
		parts = append(parts, strings.Join(moves, "/")+" select")
	}

	if key := first(keymap.ActionPickerAccept); key != "" {
		parts = append(parts, key+" jump")
	}

	if key := first(keymap.ActionPickerCancel); key != "" {
		parts = append(parts, key+" close")
	}

	return strings.Join(parts, " · ")
}

func hintKeyLabel(binding string) string {
	switch binding {
	case "up":
		return "↑"
	case "down":
		return "↓"
	default:
		return binding
	}
}

func relativeNames(paths []string) []string {
	names := slices.Clone(paths)
	if len(paths) == 0 {
		return names
	}

	root := filepath.Dir(paths[0])
	for _, path := range paths {
		for !isWithin(path, root) {
			parent := filepath.Dir(root)
			if parent == root {
				return names
			}

			root = parent
		}
	}

	for i, path := range paths {
		if rel, err := filepath.Rel(root, path); err == nil {
			names[i] = rel
		}
	}

	return names
}

func isWithin(path string, dir string) bool {
	rel, err := filepath.Rel(dir, path)

	return err == nil && filepath.IsLocal(rel)
}
