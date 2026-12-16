package tui

import (
	"fmt"
	"image"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"charm.land/lipgloss/v2"
)

const (
	menuMaxWidth = 52
	menuMinWidth = 24
	menuMaxRows  = 12

	menuHeaderRows = 1
	menuHeaderGap  = "  "
	menuDirMinRoom = 12
)

type menuMode int

const (
	menuModeImages menuMode = iota
	menuModeDirectory
)

type menuEntryKind int

const (
	menuEntryImage menuEntryKind = iota
	menuEntryDir
	menuEntryParent
	menuEntryOpenDir
)

//exhaustruct:optional
type menuDirItem struct {
	name   string
	path   string
	hidden bool
}

//exhaustruct:optional
type menuEntry struct {
	kind         menuEntryKind
	label        string
	path         string
	galleryIndex int // >= 0 for menuModeImages entries
	hidden       bool
}

//exhaustruct:optional
type anchoredMenu struct {
	mode       menuMode
	anchorX    int // desired canvas X (left edge of clicked breadcrumb)
	dir        string
	parent     string
	homeDir    string
	query      string
	entries    []menuEntry
	filtered   []int // indexes into entries
	cursor     int   // index into filtered
	scroll     int   // first visible index in filtered
	hoveredRow int   // visible list row hovered (-1 if none)

	// Cached geometry from the most recent render, in canvas coordinates.
	lastRect       image.Rectangle
	lastListStartY int // canvas Y where filtered[scroll] row starts
	lastListRows   int // number of visible list rows rendered
}

func (m *anchoredMenu) openImages(
	paths []string,
	currentIndex int,
	anchorX int,
	homeDir string,
) {
	names := relativeNames(paths)
	entries := make([]menuEntry, len(paths))

	for i, path := range paths {
		entries[i] = menuEntry{kind: menuEntryImage, label: names[i], path: path, galleryIndex: i}
	}

	*m = anchoredMenu{
		mode:       menuModeImages,
		anchorX:    anchorX,
		homeDir:    homeDir,
		entries:    entries,
		hoveredRow: -1,
	}
	m.filter()

	for i, index := range m.filtered {
		if m.entries[index].galleryIndex == currentIndex {
			m.cursor = i

			break
		}
	}

	visible := m.visibleRows()
	m.scroll = max(min(m.cursor-visible/2, len(m.filtered)-visible), 0)
}

func (m *anchoredMenu) openDirectory(
	dir string,
	parent string,
	subdirs []menuDirItem,
	images []string,
	anchorX int,
	homeDir string,
) {
	entries := make([]menuEntry, 0, 2+len(subdirs)+len(images))

	if len(images) > 0 {
		entries = append(entries, menuEntry{
			kind:  menuEntryOpenDir,
			label: openFolderLabel(len(images)),
			path:  dir,
		})
	}

	if parent != "" {
		entries = append(entries, menuEntry{kind: menuEntryParent, label: "../", path: parent})
	}

	for _, subdir := range subdirs {
		entries = append(entries, menuEntry{
			kind:   menuEntryDir,
			label:  subdir.name + "/",
			path:   subdir.path,
			hidden: subdir.hidden,
		})
	}

	for _, img := range images {
		entries = append(entries, menuEntry{
			kind:         menuEntryImage,
			label:        filepath.Base(img),
			path:         img,
			galleryIndex: -1,
		})
	}

	*m = anchoredMenu{
		mode:       menuModeDirectory,
		anchorX:    anchorX,
		dir:        dir,
		parent:     parent,
		homeDir:    homeDir,
		entries:    entries,
		hoveredRow: -1,
	}
	m.filter()
}

func (m *anchoredMenu) filter() {
	m.filtered = nil
	query := strings.ToLower(m.query)

	numbered := m.numberedEntry()
	if numbered >= 0 {
		m.filtered = append(m.filtered, numbered)
	}

	for i, entry := range m.entries {
		if i != numbered && entry.matches(query) {
			m.filtered = append(m.filtered, i)
		}
	}
}

func (m *anchoredMenu) numberedEntry() int {
	if m.mode != menuModeImages {
		return -1
	}

	number, err := strconv.Atoi(m.query)
	if err != nil || number < 1 || number > len(m.entries) {
		return -1
	}

	return number - 1
}

func (e menuEntry) matches(query string) bool {
	switch e.kind {
	case menuEntryOpenDir:
		return query == ""
	case menuEntryParent:
		return strings.HasPrefix(e.label, query)
	case menuEntryDir:
		if e.hidden && !strings.HasPrefix(query, ".") {
			return false
		}
	case menuEntryImage:
	}

	return strings.Contains(strings.ToLower(e.label), query)
}

func (m *anchoredMenu) setQuery(query string) {
	m.query = query
	m.filter()
	m.cursor = 0
	m.scroll = 0
}

func (m *anchoredMenu) insertText(text string) {
	m.setQuery(m.query + text)
}

func (m *anchoredMenu) eraseRune() {
	if runes := []rune(m.query); len(runes) > 0 {
		m.setQuery(string(runes[:len(runes)-1]))
	}
}

func (m *anchoredMenu) eraseWord() {
	if m.query == "" {
		return
	}

	rest := strings.TrimRightFunc(m.query, unicode.IsSpace)
	m.setQuery(strings.TrimRightFunc(rest, func(r rune) bool { return !unicode.IsSpace(r) }))
}

func (m *anchoredMenu) visibleRows() int {
	if m.lastListRows > 0 {
		return m.lastListRows
	}

	return menuMaxRows
}

func (m *anchoredMenu) move(delta int) {
	if len(m.filtered) == 0 {
		return
	}

	m.cursor = max(min(m.cursor+delta, len(m.filtered)-1), 0)
	m.revealCursor(m.visibleRows())
}

func (m *anchoredMenu) wrap(delta int) {
	if count := len(m.filtered); count > 0 {
		m.cursor = ((m.cursor+delta)%count + count) % count
		m.revealCursor(m.visibleRows())
	}
}

func (m *anchoredMenu) scrollBy(delta int) {
	visible := m.visibleRows()
	m.scroll = max(min(m.scroll+delta, len(m.filtered)-visible), 0)

	if len(m.filtered) > 0 {
		last := min(m.scroll+visible, len(m.filtered)) - 1
		m.cursor = max(min(m.cursor, last), m.scroll)
	}
}

func (m *anchoredMenu) revealCursor(visible int) {
	m.scroll = max(min(m.scroll, len(m.filtered)-visible), 0)

	switch {
	case len(m.filtered) == 0:
		m.scroll = 0
	case m.cursor < m.scroll:
		m.scroll = m.cursor
	case m.cursor >= m.scroll+visible:
		m.scroll = m.cursor - visible + 1
	}
}

func (m *anchoredMenu) selected() (menuEntry, bool) {
	if m.cursor < 0 || m.cursor >= len(m.filtered) {
		return menuEntry{}, false
	}

	return m.entries[m.filtered[m.cursor]], true
}

func (m *anchoredMenu) entryAtVisibleRow(row int) (menuEntry, int, bool) {
	index := m.scroll + row
	if row < 0 || row >= m.lastListRows || index >= len(m.filtered) {
		return menuEntry{}, 0, false
	}

	return m.entries[m.filtered[index]], index, true
}

func (m *anchoredMenu) render(
	cols int,
	rows int,
	styles uiStyles,
	marked map[string]bool,
	currentPath string,
) ([]string, image.Rectangle) {
	if cols < cardChrome+1 || rows < cardBorderRows+2 {
		return nil, image.Rectangle{}
	}

	listRows := min(
		max(len(m.filtered), 1),
		menuMaxRows,
		max(rows-cardBorderRows-menuHeaderRows, 1),
	)
	m.revealCursor(listRows)

	position := m.scrollPosition(listRows)
	natural := max(m.headerWidth(position), m.labelsWidth())
	inner := min(max(natural, min(menuMinWidth, cols-cardChrome)), menuMaxWidth, cols-cardChrome)

	content := make([]string, 0, menuHeaderRows+listRows)
	content = append(content, m.renderHeader(inner, position, styles))
	content = append(content, m.renderRows(listRows, inner, styles, marked, currentPath)...)
	card := menuBox(content, inner, styles)

	width := inner + cardChrome
	col := min(max(m.anchorX, 0), max(cols-width, 0))
	row := max(rows-len(card), 0)

	m.lastRect = image.Rect(col, row, col+width, row+len(card))
	m.lastListStartY = row + 1 + menuHeaderRows
	m.lastListRows = listRows

	return card, m.lastRect
}

func menuBox(content []string, inner int, styles uiStyles) []string {
	horizontal := strings.Repeat("─", inner+cardPadding)
	card := make([]string, 0, len(content)+cardBorderRows)
	card = append(card, styles.border.Render("┌"+horizontal+"┐"))

	for _, line := range content {
		card = append(card, styles.border.Render("│ ")+
			fitLine(line, inner, styles.base)+styles.border.Render(" │"))
	}

	return append(card, styles.border.Render("└"+horizontal+"┘"))
}

func (m *anchoredMenu) scrollPosition(listRows int) string {
	if len(m.filtered) <= listRows {
		return ""
	}

	return fmt.Sprintf("%d/%d", m.cursor+1, len(m.filtered))
}

func (m *anchoredMenu) title() string {
	if m.mode == menuModeImages {
		return fmt.Sprintf("Images (%d)", len(m.entries))
	}

	title := compactPath(m.dir, m.homeDir)
	if !strings.HasSuffix(title, "/") {
		title += "/"
	}

	return title
}

func (m *anchoredMenu) prompt() string {
	return "/ " + m.query + "█"
}

func (m *anchoredMenu) headerWidth(position string) int {
	width := lipgloss.Width(sanitizeControl(m.title()))

	switch {
	case m.mode == menuModeImages && m.query != "":
		width = lipgloss.Width(sanitizeControl(m.prompt()))
	case m.query != "":
		width += lipgloss.Width(menuHeaderGap + sanitizeControl(m.prompt()))
	}

	if position != "" {
		widest := fmt.Sprintf("%d/%d", len(m.filtered), len(m.filtered))
		width += lipgloss.Width(menuHeaderGap + widest)
	}

	return width
}

func (m *anchoredMenu) renderHeader(inner int, position string, styles uiStyles) string {
	budget := inner

	var suffix string

	if position != "" && lipgloss.Width(menuHeaderGap+position) < inner {
		suffix = styles.dim.Render(position)
		budget -= lipgloss.Width(menuHeaderGap + position)
	}

	left := m.renderHeaderLeft(budget, styles)
	if suffix == "" {
		return left
	}

	return fitLine(left, inner-lipgloss.Width(suffix), styles.base) + suffix
}

func (m *anchoredMenu) renderHeaderLeft(budget int, styles uiStyles) string {
	if m.query == "" {
		if m.mode == menuModeImages {
			return styles.helpKey.Render("Images") +
				styles.dim.Render(fmt.Sprintf(" (%d)", len(m.entries)))
		}

		return styles.helpKey.Render(truncateLeft(m.title(), budget))
	}

	if m.mode == menuModeImages {
		return renderPrompt(m.query, budget, styles)
	}

	dirWidth := lipgloss.Width(sanitizeControl(m.title())) + lipgloss.Width(menuHeaderGap)
	promptBudget := budget - min(dirWidth, menuDirMinRoom, budget/2)
	prompt := renderPrompt(m.query, promptBudget, styles)

	dirBudget := budget - lipgloss.Width(prompt) - lipgloss.Width(menuHeaderGap)
	if dirBudget <= 0 {
		return prompt
	}

	return styles.helpKey.Render(truncateLeft(m.title(), dirBudget)) +
		styles.spaces(lipgloss.Width(menuHeaderGap)) + prompt
}

func renderPrompt(query string, budget int, styles uiStyles) string {
	cursor := styles.bright.Render("█")
	prompt := styles.helpKey.Render("/ ")
	text := truncateLeft(query, budget-lipgloss.Width(prompt+cursor))

	return prompt + styles.bright.Render(text) + cursor
}

func (m *anchoredMenu) labelsWidth() int {
	width := 0

	for _, entry := range m.entries {
		width = max(
			width,
			lipgloss.Width(m.prefix(entry, nil, ""))+lipgloss.Width(sanitizeControl(entry.label)),
		)
	}

	return width
}

func (m *anchoredMenu) prefix(entry menuEntry, marked map[string]bool, currentPath string) string {
	switch entry.kind {
	case menuEntryOpenDir:
		return "▸  "
	case menuEntryDir, menuEntryParent:
		return "   "
	case menuEntryImage:
	}

	current, mark := " ", " "

	if entry.path == currentPath {
		current = "•"
	}

	if marked[entry.path] {
		mark = "★"
	}

	if m.mode == menuModeImages {
		return current + mark + " " + fmt.Sprintf("[%d] ", entry.galleryIndex+1)
	}

	return current + mark + " "
}

func (m *anchoredMenu) renderRows(
	listRows int,
	inner int,
	styles uiStyles,
	marked map[string]bool,
	currentPath string,
) []string {
	lines := make([]string, listRows)

	if len(m.filtered) == 0 {
		lines[0] = styles.muted.Render(m.placeholder())

		return lines
	}

	end := min(m.scroll+listRows, len(m.filtered))

	for row, index := range m.filtered[m.scroll:end] {
		entry := m.entries[index]
		prefix := m.prefix(entry, marked, currentPath)
		label := entryLabel(entry, inner-lipgloss.Width(prefix))

		switch {
		case m.scroll+row == m.cursor:
			lines[row] = fitLine(styles.pill.Render(prefix+label), inner, styles.pill)
		case row == m.hoveredRow:
			lines[row] = styles.bright.Render(prefix) + styles.hover.Render(label)
		default:
			lines[row] = entryStyle(entry, styles).Render(prefix + label)
		}
	}

	return lines
}

// removeImage drops the entry of an image that no longer exists and reports
// whether the menu listed it.
func (m *anchoredMenu) removeImage(path string) bool {
	index := slices.IndexFunc(m.entries, func(entry menuEntry) bool {
		return entry.kind == menuEntryImage && entry.path == path
	})
	if index < 0 {
		return false
	}

	removed := m.entries[index].galleryIndex
	m.entries = slices.Delete(m.entries, index, index+1)
	images := 0

	for i := range m.entries {
		if entry := &m.entries[i]; entry.kind == menuEntryImage {
			images++

			if removed >= 0 && entry.galleryIndex > removed {
				entry.galleryIndex--
			}
		}
	}

	m.entries = slices.DeleteFunc(m.entries, func(entry menuEntry) bool {
		return entry.kind == menuEntryOpenDir && images == 0
	})

	for i := range m.entries {
		if m.entries[i].kind == menuEntryOpenDir {
			m.entries[i].label = openFolderLabel(images)
		}
	}

	m.filter()
	m.cursor = max(min(m.cursor, len(m.filtered)-1), 0)

	return true
}

func openFolderLabel(images int) string {
	return fmt.Sprintf("open folder (%d)", images)
}

func (m *anchoredMenu) placeholder() string {
	switch {
	case m.query != "":
		return "no matches"
	case m.mode == menuModeDirectory:
		return "empty directory"
	default:
		return "no images"
	}
}

func entryStyle(entry menuEntry, styles uiStyles) lipgloss.Style {
	switch entry.kind {
	case menuEntryOpenDir, menuEntryDir:
		return styles.bright
	case menuEntryParent, menuEntryImage:
	}

	return styles.muted
}

func entryLabel(entry menuEntry, budget int) string {
	switch entry.kind {
	case menuEntryDir, menuEntryParent:
		name := strings.TrimSuffix(entry.label, "/")

		return truncateRight(name, budget-1) + "/"
	case menuEntryOpenDir:
		return truncateRight(entry.label, budget)
	case menuEntryImage:
	}

	return truncateLeft(entry.label, budget)
}

func (m *anchoredMenu) contains(col int, row int) bool {
	return image.Pt(col, row).In(m.lastRect)
}

func (m *anchoredMenu) hitRow(col int, row int) (menuEntry, int, bool) {
	insideX := col >= m.lastRect.Min.X+1 && col < m.lastRect.Max.X-1
	insideY := row >= m.lastListStartY && row < m.lastListStartY+m.lastListRows

	if !insideX || !insideY {
		return menuEntry{}, 0, false
	}

	return m.entryAtVisibleRow(row - m.lastListStartY)
}

func (m *anchoredMenu) setHover(col int, row int) bool {
	hovered := -1
	if _, _, ok := m.hitRow(col, row); ok {
		hovered = row - m.lastListStartY
	}

	changed := hovered != m.hoveredRow
	m.hoveredRow = hovered

	return changed
}
