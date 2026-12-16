package tui

import (
	"fmt"
	"image"
	"regexp"
	"slices"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"

	"github.com/zigai/kiv/internal/config"
)

var menuANSI = regexp.MustCompile(`\x1b\[[0-9;:?]*[a-zA-Z]`)

func menuStyles() uiStyles {
	return buildStyles(config.DefaultTheme())
}

func plainLines(lines []string) []string {
	plain := make([]string, len(lines))
	for i, line := range lines {
		plain[i] = menuANSI.ReplaceAllString(line, "")
	}

	return plain
}

func galleryPaths(count int) []string {
	paths := make([]string, count)
	for i := range paths {
		paths[i] = fmt.Sprintf("/photos/img%02d.png", i+1)
	}

	return paths
}

func filteredLabels(m *anchoredMenu) []string {
	labels := make([]string, len(m.filtered))
	for i, index := range m.filtered {
		labels[i] = m.entries[index].label
	}

	return labels
}

func sampleDirectoryMenu(parent string, images []string, anchorX int) *anchoredMenu {
	var m anchoredMenu

	m.openDirectory(
		"/home/user/Pictures",
		parent,
		[]menuDirItem{
			{name: ".cache", path: "/home/user/Pictures/.cache", hidden: true},
			{name: "trips", path: "/home/user/Pictures/trips"},
			{name: "wallpapers", path: "/home/user/Pictures/wallpapers"},
		},
		images,
		anchorX,
		"/home/user",
	)

	return &m
}

func TestMenuOpenImagesListsGalleryWithIndicators(t *testing.T) {
	t.Parallel()

	paths := []string{"/photos/a/one.png", "/photos/b/two.png", "/photos/a/three.png"}

	var m anchoredMenu

	m.openImages(paths, 1, 0, "/home/user")

	if got, want := filteredLabels(
		&m,
	), []string{
		"a/one.png",
		"b/two.png",
		"a/three.png",
	}; !slices.Equal(
		got,
		want,
	) {
		t.Fatalf("labels = %q, want %q", got, want)
	}

	if entry, ok := m.selected(); !ok || entry.galleryIndex != 1 || entry.path != paths[1] {
		t.Fatalf("selected = %+v, %v, want gallery index 1", entry, ok)
	}

	card, _ := m.render(80, 20, menuStyles(), map[string]bool{paths[2]: true}, paths[1])
	plain := plainLines(card)

	wantRows := []string{"   [1] a/one.png", "•  [2] b/two.png", " ★ [3] a/three.png"}
	for i, want := range wantRows {
		if row := plain[2+i]; !strings.HasPrefix(row, "│ "+want) {
			t.Errorf("row %d = %q, want prefix %q", i, row, "│ "+want)
		}
	}

	if !strings.Contains(plain[1], "Images (3)") {
		t.Errorf("header = %q, want image count", plain[1])
	}
}

func TestMenuImagesFilter(t *testing.T) {
	t.Parallel()

	paths := []string{
		"/photos/Beach.png", "/photos/forest.png", "/photos/beach-2.png", "/photos/city.png",
	}

	tests := []struct {
		query string
		want  []int
	}{
		{query: "beach", want: []int{0, 2}},
		{query: "BEACH", want: []int{0, 2}},
		{query: "4", want: []int{3}},
		{query: "2", want: []int{1, 2}},
		{query: "9", want: nil},
		{query: "missing", want: nil},
	}

	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			t.Parallel()

			var m anchoredMenu

			m.openImages(paths, 0, 0, "")
			m.setQuery(tt.query)

			got := make([]int, 0, len(m.filtered))
			for _, index := range m.filtered {
				got = append(got, m.entries[index].galleryIndex)
			}

			if !slices.Equal(got, tt.want) {
				t.Fatalf("filter %q = %v, want %v", tt.query, got, tt.want)
			}
		})
	}
}

func TestMenuImagesFilterShowsNoMatches(t *testing.T) {
	t.Parallel()

	var m anchoredMenu

	m.openImages(galleryPaths(3), 0, 0, "")
	m.insertText("zzz")

	if _, ok := m.selected(); ok {
		t.Fatal("selected reported an entry with no matches")
	}

	card, _ := m.render(80, 20, menuStyles(), nil, "")
	plain := plainLines(card)

	if !strings.Contains(plain[1], "/ zzz█") {
		t.Errorf("header = %q, want filter prompt", plain[1])
	}

	if !strings.Contains(plain[2], "no matches") {
		t.Errorf("row = %q, want no matches placeholder", plain[2])
	}
}

func TestMenuQueryEditing(t *testing.T) {
	t.Parallel()

	var m anchoredMenu

	m.openImages(galleryPaths(3), 0, 0, "")
	m.insertText("img 0")
	m.insertText("2")

	if m.query != "img 02" || len(m.filtered) != 0 {
		t.Fatalf("query = %q with %d matches", m.query, len(m.filtered))
	}

	m.eraseWord()

	if m.query != "img " {
		t.Fatalf("after eraseWord query = %q, want %q", m.query, "img ")
	}

	m.eraseRune()

	if m.query != "img" || len(m.filtered) != 3 {
		t.Fatalf("after eraseRune query = %q with %d matches", m.query, len(m.filtered))
	}

	m.eraseWord()
	m.eraseWord()
	m.eraseRune()

	if m.query != "" || len(m.filtered) != 3 {
		t.Fatalf("query = %q with %d matches, want empty query", m.query, len(m.filtered))
	}
}

func TestMenuOpenImagesCentersCurrent(t *testing.T) {
	t.Parallel()

	paths := galleryPaths(40)

	var m anchoredMenu

	m.openImages(paths, 30, 0, "")

	card, _ := m.render(80, 40, menuStyles(), nil, paths[30])
	plain := plainLines(card)

	found := -1

	for row, line := range plain[2 : 2+m.lastListRows] {
		if strings.Contains(line, "img31.png") {
			found = row
		}
	}

	if found < menuMaxRows/2-1 || found > menuMaxRows/2 {
		t.Fatalf(
			"current image at visible row %d, want near the middle of %d rows",
			found,
			menuMaxRows,
		)
	}

	if !strings.Contains(plain[1], fmt.Sprintf("%d/40", m.cursor+1)) {
		t.Errorf("header = %q, want %d/40", plain[1], m.cursor+1)
	}
}

func TestMenuOpenImagesNearEndKeepsFullWindow(t *testing.T) {
	t.Parallel()

	var m anchoredMenu

	m.openImages(galleryPaths(40), 39, 0, "")
	m.render(80, 40, menuStyles(), nil, "")

	if m.scroll != 40-menuMaxRows {
		t.Fatalf("scroll = %d, want %d", m.scroll, 40-menuMaxRows)
	}

	if entry, _, ok := m.entryAtVisibleRow(menuMaxRows - 1); !ok || entry.galleryIndex != 39 {
		t.Fatalf("last visible row = %+v, %v, want last image", entry, ok)
	}
}

func TestMenuOpenDirectoryOrdersEntries(t *testing.T) {
	t.Parallel()

	m := sampleDirectoryMenu("/home/user", []string{
		"/home/user/Pictures/a.png", "/home/user/Pictures/b.jpg",
	}, 0)

	want := []string{"open folder (2)", "../", "trips/", "wallpapers/", "a.png", "b.jpg"}
	if got := filteredLabels(m); !slices.Equal(got, want) {
		t.Fatalf("labels = %q, want %q", got, want)
	}

	kinds := make([]menuEntryKind, 0, len(m.filtered))
	for _, index := range m.filtered {
		kinds = append(kinds, m.entries[index].kind)
	}

	wantKinds := []menuEntryKind{
		menuEntryOpenDir,
		menuEntryParent,
		menuEntryDir,
		menuEntryDir,
		menuEntryImage,
		menuEntryImage,
	}
	if !slices.Equal(kinds, wantKinds) {
		t.Fatalf("kinds = %v, want %v", kinds, wantKinds)
	}

	if entry, ok := m.selected(); !ok || entry.kind != menuEntryOpenDir ||
		entry.path != "/home/user/Pictures" {
		t.Fatalf("selected = %+v, %v, want open folder action", entry, ok)
	}

	if entry := m.entries[m.filtered[1]]; entry.path != "/home/user" {
		t.Errorf("parent path = %q", entry.path)
	}

	if entry := m.entries[m.filtered[4]]; entry.path != "/home/user/Pictures/a.png" ||
		entry.galleryIndex != -1 {
		t.Errorf("image entry = %+v", entry)
	}
}

func TestMenuOpenDirectoryOmitsOptionalRows(t *testing.T) {
	t.Parallel()

	m := sampleDirectoryMenu("", nil, 0)

	if got, want := filteredLabels(m), []string{"trips/", "wallpapers/"}; !slices.Equal(got, want) {
		t.Fatalf("labels = %q, want %q", got, want)
	}
}

func TestMenuDirectoryFilter(t *testing.T) {
	t.Parallel()

	images := []string{"/home/user/Pictures/Trip-1.png", "/home/user/Pictures/sunset.png"}

	tests := []struct {
		query string
		want  []string
	}{
		{query: "trip", want: []string{"trips/", "Trip-1.png"}},
		{query: ".", want: []string{"../", ".cache/", "Trip-1.png", "sunset.png"}},
		{query: "..", want: []string{"../"}},
		{query: ".ca", want: []string{".cache/"}},
		{query: "cache", want: nil},
		{query: "open", want: nil},
	}

	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			t.Parallel()

			m := sampleDirectoryMenu("/home/user", images, 0)
			m.setQuery(tt.query)

			if got := filteredLabels(m); !slices.Equal(got, tt.want) {
				t.Fatalf("filter %q = %q, want %q", tt.query, got, tt.want)
			}
		})
	}
}

func TestMenuDirectoryHeaderAndPlaceholders(t *testing.T) {
	t.Parallel()

	var empty anchoredMenu

	empty.openDirectory(
		"/home/user/Pictures/empty",
		"/home/user/Pictures",
		nil,
		nil,
		0,
		"/home/user",
	)
	empty.setQuery("x")

	card, _ := empty.render(80, 20, menuStyles(), nil, "")
	plain := plainLines(card)

	if !strings.Contains(plain[1], "~/Pictures/empty/  / x█") {
		t.Errorf("header = %q, want compacted directory and filter", plain[1])
	}

	if !strings.Contains(plain[2], "no matches") {
		t.Errorf("row = %q, want no matches", plain[2])
	}

	var bare anchoredMenu

	bare.openDirectory("/", "", nil, nil, 12, "/srv")

	card, rect := bare.render(80, 20, menuStyles(), nil, "")
	plain = plainLines(card)

	if rect.Min.X != 12 || rect.Max.Y != 20 {
		t.Errorf("rect = %v, want anchored at column 12 on the bottom row", rect)
	}

	if !strings.HasPrefix(plain[1], "│ / ") {
		t.Errorf("header = %q, want root directory", plain[1])
	}

	if !strings.Contains(plain[2], "empty directory") {
		t.Errorf("row = %q, want empty directory", plain[2])
	}
}

func TestMenuDirectoryHeaderTruncatesLeft(t *testing.T) {
	t.Parallel()

	var m anchoredMenu

	dir := "/home/user/" + strings.Repeat("deep/", 20) + "leaf"
	m.openDirectory(dir, "/home/user", nil, []string{dir + "/a.png"}, 0, "/home/user")

	card, rect := m.render(80, 20, menuStyles(), nil, "")
	header := plainLines(card)[1]

	if !strings.Contains(header, "…") || !strings.Contains(header, "deep/leaf/") {
		t.Errorf("header = %q, want left-truncated directory", header)
	}

	if rect.Dx() != menuMaxWidth+cardChrome {
		t.Errorf("width = %d, want capped at %d", rect.Dx(), menuMaxWidth+cardChrome)
	}

	m.setQuery("a")

	card, _ = m.render(80, 20, menuStyles(), nil, "")
	if header := plainLines(card)[1]; !strings.Contains(header, "/ a█") {
		t.Errorf("filtered header = %q, want filter visible", header)
	}
}

func TestMenuRenderGeometry(t *testing.T) {
	t.Parallel()

	const cols, rows = 100, 30

	tests := []struct {
		name    string
		anchorX int
		wantX   func(rect image.Rectangle) bool
	}{
		{
			name:    "aligned",
			anchorX: 10,
			wantX:   func(r image.Rectangle) bool { return r.Min.X == 10 },
		},
		{
			name:    "right edge",
			anchorX: 95,
			wantX:   func(r image.Rectangle) bool { return r.Max.X == cols },
		},
		{
			name:    "negative",
			anchorX: -7,
			wantX:   func(r image.Rectangle) bool { return r.Min.X == 0 },
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var m anchoredMenu

			m.openImages(galleryPaths(20), 0, tt.anchorX, "")

			card, rect := m.render(cols, rows, menuStyles(), nil, "")

			if !tt.wantX(rect) {
				t.Errorf("rect = %v for anchor %d", rect, tt.anchorX)
			}

			if rect.Max.Y != rows || rect.Min.X < 0 || rect.Max.X > cols {
				t.Errorf("rect = %v, want bottom-anchored inside %dx%d", rect, cols, rows)
			}

			if len(card) != rect.Dy() || len(card) != menuMaxRows+cardBorderRows+1 {
				t.Errorf("card has %d lines, rect height %d", len(card), rect.Dy())
			}

			for i, line := range card {
				if width := lipgloss.Width(line); width != rect.Dx() {
					t.Errorf("line %d width = %d, want %d", i, width, rect.Dx())
				}
			}

			if m.lastRect != rect || m.lastListStartY != rect.Min.Y+2 ||
				m.lastListRows != menuMaxRows {
				t.Errorf("cached geometry = %v/%d/%d", m.lastRect, m.lastListStartY, m.lastListRows)
			}
		})
	}
}

func TestMenuRenderFitsSmallCanvas(t *testing.T) {
	t.Parallel()

	var m anchoredMenu

	m.openImages(galleryPaths(20), 19, 3, "")

	const cols, rows = 12, 6

	card, rect := m.render(cols, rows, menuStyles(), nil, "")

	if rect.Min.X < 0 || rect.Min.Y < 0 || rect.Max.X > cols || rect.Max.Y != rows {
		t.Fatalf("rect = %v, want inside %dx%d", rect, cols, rows)
	}

	if m.lastListRows != rows-cardBorderRows-1 {
		t.Errorf("list rows = %d, want %d", m.lastListRows, rows-cardBorderRows-1)
	}

	for i, line := range card {
		if width := lipgloss.Width(line); width != rect.Dx() {
			t.Errorf("line %d width = %d, want %d", i, width, rect.Dx())
		}
	}

	if entry, ok := m.selected(); !ok || entry.galleryIndex != 19 {
		t.Fatalf("selected = %+v, %v", entry, ok)
	}

	if entry, _, ok := m.entryAtVisibleRow(m.lastListRows - 1); !ok || entry.galleryIndex != 19 {
		t.Errorf("cursor not visible: last row = %+v, %v", entry, ok)
	}
}

func TestMenuRenderShrinksToContent(t *testing.T) {
	t.Parallel()

	var m anchoredMenu

	m.openImages([]string{"/photos/a.png"}, 0, 0, "")

	card, rect := m.render(80, 20, menuStyles(), nil, "")

	if rect.Dx() != menuMinWidth+cardChrome || len(card) != 1+cardBorderRows+1 {
		t.Fatalf("rect = %v with %d lines, want minimum width and one row", rect, len(card))
	}
}

func TestMenuRenderTinyCanvas(t *testing.T) {
	t.Parallel()

	for _, size := range []image.Point{{X: cardChrome, Y: 20}, {X: 80, Y: cardBorderRows + 1}} {
		var m anchoredMenu

		m.openImages(galleryPaths(3), 0, 0, "")

		card, rect := m.render(size.X, size.Y, menuStyles(), nil, "")
		if card != nil || rect != (image.Rectangle{}) {
			t.Errorf("render(%d, %d) = %d lines, %v, want empty", size.X, size.Y, len(card), rect)
		}
	}
}

func TestMenuHitRowMatchesRenderedRows(t *testing.T) {
	t.Parallel()

	m := sampleDirectoryMenu("/home/user", []string{"/home/user/Pictures/a.png"}, 6)

	card, rect := m.render(80, 20, menuStyles(), nil, "")
	plain := plainLines(card)
	col := rect.Min.X + 2

	for i, index := range m.filtered {
		y := rect.Min.Y + 2 + i

		entry, filteredIndex, ok := m.hitRow(col, y)
		if !ok || filteredIndex != i || entry != m.entries[index] {
			t.Errorf(
				"hitRow(%d, %d) = %+v, %d, %v, want %+v",
				col,
				y,
				entry,
				filteredIndex,
				ok,
				m.entries[index],
			)
		}

		if !strings.Contains(plain[y-rect.Min.Y], strings.TrimSuffix(entry.label, "/")) {
			t.Errorf("row %q does not show %q", plain[y-rect.Min.Y], entry.label)
		}
	}

	misses := []image.Point{
		{X: col, Y: rect.Min.Y},
		{X: col, Y: rect.Min.Y + 1},
		{X: col, Y: rect.Max.Y - 1},
		{X: rect.Min.X, Y: rect.Min.Y + 2},
		{X: rect.Max.X - 1, Y: rect.Min.Y + 2},
	}
	for _, p := range misses {
		if _, _, ok := m.hitRow(p.X, p.Y); ok {
			t.Errorf("hitRow(%d, %d) hit outside the list", p.X, p.Y)
		}
	}
}

func TestMenuContains(t *testing.T) {
	t.Parallel()

	var m anchoredMenu

	m.openImages(galleryPaths(3), 0, 10, "")

	if m.contains(10, 19) {
		t.Fatal("contains reported a hit before the first render")
	}

	_, rect := m.render(80, 20, menuStyles(), nil, "")

	inside := []image.Point{rect.Min, {X: rect.Max.X - 1, Y: rect.Max.Y - 1}}
	for _, p := range inside {
		if !m.contains(p.X, p.Y) {
			t.Errorf("contains(%v) = false inside %v", p, rect)
		}
	}

	outside := []image.Point{
		{X: rect.Min.X - 1, Y: rect.Min.Y},
		{X: rect.Max.X, Y: rect.Min.Y},
		{X: rect.Min.X, Y: rect.Min.Y - 1},
		{X: rect.Min.X, Y: rect.Max.Y},
	}
	for _, p := range outside {
		if m.contains(p.X, p.Y) {
			t.Errorf("contains(%v) = true outside %v", p, rect)
		}
	}
}

func TestMenuScrollByShiftsHitRows(t *testing.T) {
	t.Parallel()

	var m anchoredMenu

	m.openImages(galleryPaths(30), 0, 0, "")
	_, rect := m.render(80, 40, menuStyles(), nil, "")

	col, y := rect.Min.X+2, m.lastListStartY

	if entry, _, ok := m.hitRow(col, y); !ok || entry.galleryIndex != 0 {
		t.Fatalf("first row = %+v, %v", entry, ok)
	}

	m.scrollBy(5)

	if entry, filteredIndex, ok := m.hitRow(
		col,
		y,
	); !ok || entry.galleryIndex != 5 ||
		filteredIndex != 5 {
		t.Fatalf("first row after scroll = %+v, %d, %v", entry, filteredIndex, ok)
	}

	if m.cursor != 5 {
		t.Errorf("cursor = %d, want pulled into view at 5", m.cursor)
	}

	m.scrollBy(100)

	if m.scroll != 30-menuMaxRows {
		t.Errorf("scroll = %d, want clamped to %d", m.scroll, 30-menuMaxRows)
	}

	m.render(80, 40, menuStyles(), nil, "")

	if entry, _, ok := m.hitRow(col, y); !ok || entry.galleryIndex != 30-menuMaxRows {
		t.Errorf("first row after render = %+v, %v; render fought the wheel scroll", entry, ok)
	}

	m.scrollBy(-100)

	if m.scroll != 0 || m.cursor != menuMaxRows-1 {
		t.Errorf("scroll = %d, cursor = %d, want 0 and %d", m.scroll, m.cursor, menuMaxRows-1)
	}
}

func TestMenuMoveKeepsCursorVisible(t *testing.T) {
	t.Parallel()

	var m anchoredMenu

	m.openImages(galleryPaths(30), 0, 0, "")
	m.render(80, 10, menuStyles(), nil, "")

	visible := m.lastListRows

	m.move(visible)

	if m.cursor != visible || m.scroll != 1 {
		t.Fatalf("cursor = %d, scroll = %d after moving past the window", m.cursor, m.scroll)
	}

	m.move(100)

	if m.cursor != 29 || m.scroll != 30-visible {
		t.Fatalf("cursor = %d, scroll = %d, want clamped to the end", m.cursor, m.scroll)
	}

	m.move(-100)

	if m.cursor != 0 || m.scroll != 0 {
		t.Fatalf("cursor = %d, scroll = %d, want clamped to the start", m.cursor, m.scroll)
	}

	m.setQuery("nothing")
	m.move(1)

	if m.cursor != 0 {
		t.Errorf("cursor = %d with no matches", m.cursor)
	}
}

func TestMenuSetHover(t *testing.T) {
	t.Parallel()

	var m anchoredMenu

	m.openImages(galleryPaths(5), 0, 0, "")
	_, rect := m.render(80, 20, menuStyles(), nil, "")

	col, y := rect.Min.X+2, m.lastListStartY+2

	steps := []struct {
		col, row    int
		wantChanged bool
		wantRow     int
	}{
		{col: col, row: y, wantChanged: true, wantRow: 2},
		{col: col + 3, row: y, wantChanged: false, wantRow: 2},
		{col: col, row: y + 1, wantChanged: true, wantRow: 3},
		{col: col, row: rect.Min.Y + 1, wantChanged: true, wantRow: -1},
		{col: rect.Max.X + 5, row: y, wantChanged: false, wantRow: -1},
	}

	for i, step := range steps {
		changed := m.setHover(step.col, step.row)
		if changed != step.wantChanged || m.hoveredRow != step.wantRow {
			t.Errorf("step %d: changed = %v, hoveredRow = %d, want %v, %d",
				i, changed, m.hoveredRow, step.wantChanged, step.wantRow)
		}
	}
}

func TestMenuDirectoryRowsAlignLabels(t *testing.T) {
	t.Parallel()

	images := []string{"/home/user/Pictures/a.png", "/home/user/Pictures/b.jpg"}
	m := sampleDirectoryMenu("/home/user", images, 0)
	card, _ := m.render(80, 20, menuStyles(), map[string]bool{images[1]: true}, images[0])
	rows := plainLines(card)[2 : 2+len(m.filtered)]

	want := -1

	for i, index := range m.filtered {
		label := m.entries[index].label

		column := strings.Index(rows[i], label)
		if column < 0 {
			t.Fatalf("row %d = %q, want label %q", i, rows[i], label)
		}

		if want < 0 {
			want = lipgloss.Width(rows[i][:column])
		}

		if got := lipgloss.Width(rows[i][:column]); got != want {
			t.Errorf("row %q starts its label at column %d, want %d", rows[i], got, want)
		}
	}
}

func TestMenuHoverUnderlinesOnlyHoveredLabel(t *testing.T) {
	t.Parallel()

	images := []string{"/home/user/Pictures/a.png", "/home/user/Pictures/b.jpg"}
	m := sampleDirectoryMenu("/home/user", images, 0)

	underlined := func(line string) string {
		var text strings.Builder

		for _, cell := range footerCells(t, line) {
			if cell.underline {
				text.WriteString(cell.text)
			}
		}

		return strings.TrimSpace(text.String())
	}

	card, _ := m.render(80, 20, menuStyles(), nil, "")
	for _, line := range card {
		if got := underlined(line); got != "" {
			t.Fatalf("unhovered menu underlines %q", got)
		}
	}

	for row := 1; row < len(m.filtered); row++ {
		m.hoveredRow = row
		card, _ := m.render(80, 20, menuStyles(), nil, "")

		for i, line := range card {
			want := ""
			if i == 2+row {
				want = m.entries[m.filtered[row]].label
			}

			if got := underlined(line); got != want {
				t.Errorf("hovering row %d: card line %d underlines %q, want %q", row, i, got, want)
			}
		}
	}

	// The cursor row keeps its highlight when the pointer is over it.
	m.hoveredRow = 0
	card, _ = m.render(80, 20, menuStyles(), nil, "")

	if got := underlined(card[2]); got != "" {
		t.Errorf("hovered cursor row underlines %q", got)
	}
}
