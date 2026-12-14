package tui

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

const (
	pickerMaxWidth  = 76
	pickerMaxRows   = 14
	pickerMarkWidth = 3
)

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

func (p *picker) move(delta int) {
	p.cursor = max(min(p.cursor+delta, len(p.matches)-1), 0)
}

func (v *viewer) openPicker() tea.Cmd {
	v.picker = picker{}
	v.picker.refresh(v.paths)
	v.picker.move(v.index)

	return v.openOverlay(overlayPicker)
}

func (v *viewer) handlePickerKey(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		return v.closeOverlay()
	case "enter":
		return v.acceptPick()
	case "up", "ctrl+p":
		v.picker.move(-1)
	case "down", "ctrl+n":
		v.picker.move(1)
	case "ctrl+u":
		v.picker.setQuery("")
	case "ctrl+w":
		v.picker.eraseWord()
	case "ctrl+d":
		if v.picker.query == "" {
			return v.closeOverlay()
		}
	case "backspace":
		v.picker.eraseRune()
	default:
		if msg.Text != "" {
			v.picker.setQuery(v.picker.query + msg.Text)
		}
	}

	return nil
}

func (v *viewer) acceptPick() tea.Cmd {
	if len(v.picker.matches) == 0 {
		return nil
	}

	target := v.picker.matches[v.picker.cursor]
	closed := v.closeOverlay()

	return tea.Batch(closed, v.jumpTo(target))
}

func (v *viewer) renderPickerLines(cols int, rows int) []string {
	inner := max(min(cols-cardChrome, pickerMaxWidth), 1)

	cursor := v.styles.bright.Render("█")
	prompt := v.styles.helpKey.Render("/ ")
	queryBudget := inner - lipgloss.Width(prompt+cursor)
	query := v.styles.bright.Render(truncateLeft(v.picker.query, queryBudget))

	content := make([]string, 0, 1+len(v.paths))
	content = append(content, fitLine(prompt+query+cursor, inner, v.styles.base))

	for _, hint := range pickerHints(len(v.paths), inner) {
		content = append(content, v.styles.dim.Render(hint))
	}

	listRows := min(len(v.paths), pickerMaxRows, max(rows-cardBorderRows-len(content), 1))
	content = append(content, v.renderMatches(listRows, inner)...)

	return v.renderCard(content, cols, rows)
}

func (v *viewer) renderMatches(listRows int, inner int) []string {
	lines := make([]string, listRows)

	if len(v.picker.matches) == 0 {
		lines[0] = v.styles.muted.Render("no matches")

		return lines
	}

	// Keep the cursor near the middle of the window.
	lastStart := max(len(v.picker.matches)-listRows, 0)
	start := min(max(v.picker.cursor-listRows/2, 0), lastStart)
	end := min(start+listRows, len(v.picker.matches))

	for row, index := range v.picker.matches[start:end] {
		style := v.styles.muted
		if start+row == v.picker.cursor {
			style = v.styles.pill
		}

		lines[row] = fitLine(style.Render(v.matchLabel(index, inner)), inner, style)
	}

	return lines
}

func (v *viewer) matchLabel(index int, inner int) string {
	current, marked := " ", " "

	if index == v.index {
		current = "•"
	}

	if v.marked[v.paths[index]] {
		marked = "★"
	}

	position := fmt.Sprintf("[%d] ", index+1)
	budget := inner - pickerMarkWidth - lipgloss.Width(position)

	return current + marked + " " + position + truncateLeft(v.picker.names[index], budget)
}

func pickerHints(count int, width int) []string {
	typing := fmt.Sprintf("type index (1-%d) or filter filename", count)
	keys := "↑/↓ select · enter jump · esc close"

	if joined := typing + " · " + keys; lipgloss.Width(joined) <= width {
		return []string{joined}
	}

	return []string{truncateRight(typing, width), truncateRight(keys, width)}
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
