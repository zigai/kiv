package tui

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"

	"github.com/zigai/kiv/internal/config"
)

const (
	footerTestOffset = 2
	footerTestHome   = "/home/user"
	footerTestShots  = "/home/user/Pictures/Screenshots"
	footerTestDemo   = footerTestShots + "/demo.png"
)

var footerTestSGR = regexp.MustCompile(`^\x1b\[([0-9;:]*)m`)

type footerTestCell struct {
	text      string
	underline bool
}

type footerTestCrumb struct {
	kind  footerHitKind
	label string
	path  string
}

func footerTestStyles() uiStyles {
	return buildStyles(config.DefaultTheme())
}

func fullFooterSpec(width int) footerSpec {
	return footerSpec{
		width:        width,
		offsetX:      footerTestOffset,
		homeDir:      footerTestHome,
		currentPath:  footerTestHome + "/a.png",
		pendingKeys:  "g",
		watching:     true,
		comparing:    true,
		markedCount:  2,
		isMarked:     true,
		galleryIndex: 2,
		galleryTotal: 42,
		hasImage:     true,
		transform:    "90°",
		frameLabel:   "▶ 1/3",
		fitBadge:     "fit-w",
		imageW:       1920,
		imageH:       1080,
		zoomPercent:  100,
	}
}

func fullRightOrder() []footerHitKind {
	return []footerHitKind{
		footerHitHelpButton,
		footerHitWatch,
		footerHitCompare,
		footerHitMarkedCount,
		footerHitSelected,
		footerHitGalleryPrev,
		footerHitGalleryPos,
		footerHitGalleryNext,
		footerHitTransform,
		footerHitAnimation,
		footerHitFit,
		footerHitDimensions,
		footerHitZoom,
		footerHitPendingKeys,
	}
}

func footerCells(t *testing.T, line string) []footerTestCell {
	t.Helper()

	var cells []footerTestCell

	underline := false

	for line != "" {
		if match := footerTestSGR.FindStringSubmatch(line); match != nil {
			underline = sgrUnderline(match[1], underline)
			line = line[len(match[0]):]

			continue
		}

		if strings.HasPrefix(line, "\x1b") {
			t.Fatalf("unexpected escape sequence in %q", line)
		}

		r := []rune(line)[0]
		cells = append(cells, footerTestCell{text: string(r), underline: underline})

		for range lipgloss.Width(string(r)) - 1 {
			cells = append(cells, footerTestCell{text: "", underline: underline})
		}

		line = line[len(string(r)):]
	}

	return cells
}

func sgrUnderline(params string, underline bool) bool {
	if params == "" {
		return false
	}

	fields := strings.Split(params, ";")

	for i := 0; i < len(fields); i++ {
		switch fields[i] {
		case "0", "24":
			underline = false
		case "4":
			underline = true
		case "38", "48", "58":
			if i+1 < len(fields) && fields[i+1] == "5" {
				i += 2
			} else if i+1 < len(fields) && fields[i+1] == "2" {
				i += 4
			}
		}
	}

	return underline
}

func cellText(cells []footerTestCell) string {
	var out strings.Builder
	for _, cell := range cells {
		out.WriteString(cell.text)
	}

	return out.String()
}

func requireFooterLayout(t *testing.T, spec footerSpec, layout footerLayout) []footerTestCell {
	t.Helper()

	cells := footerCells(t, layout.line)
	if len(cells) != spec.width {
		t.Fatalf("width = %d, want %d: %q", len(cells), spec.width, cellText(cells))
	}

	previousEnd := spec.offsetX

	for _, hit := range layout.hits {
		if hit.minX < previousEnd || hit.maxX <= hit.minX || hit.maxX > spec.offsetX+spec.width {
			t.Fatalf("hit %+v out of order or bounds in %q", hit, cellText(cells))
		}

		previousEnd = hit.maxX

		got := cellText(cells[hit.minX-spec.offsetX : hit.maxX-spec.offsetX])
		if got != hit.label {
			t.Fatalf("hit %+v covers %q in %q", hit, got, cellText(cells))
		}

		for _, x := range []int{hit.minX, hit.maxX - 1} {
			found, ok := hitTestFooter(layout.hits, x)
			if !ok || !sameFooterHit(found, hit) {
				t.Fatalf("hitTestFooter(%d) = %+v, %v; want %+v", x, found, ok, hit)
			}
		}
	}

	return cells
}

func isBreadcrumbHit(hit footerHit) bool {
	return slices.Contains([]footerHitKind{
		footerHitBreadcrumbEllipsis,
		footerHitBreadcrumbDir,
		footerHitBreadcrumbFile,
	}, hit.kind)
}

func breadcrumbHits(hits []footerHit) []footerTestCrumb {
	var crumbs []footerTestCrumb

	for _, hit := range hits {
		if isBreadcrumbHit(hit) {
			crumbs = append(
				crumbs,
				footerTestCrumb{kind: hit.kind, label: hit.label, path: hit.path},
			)
		}
	}

	return crumbs
}

func rightKinds(hits []footerHit) []footerHitKind {
	var kinds []footerHitKind

	for _, hit := range hits {
		if !isBreadcrumbHit(hit) {
			kinds = append(kinds, hit.kind)
		}
	}

	return kinds
}

func columnOf(t *testing.T, plain string, text string) int {
	t.Helper()

	index := strings.Index(plain, text)
	if index < 0 {
		t.Fatalf("missing %q in %q", text, plain)
	}

	return lipgloss.Width(plain[:index])
}

func TestFooterBreadcrumbSegments(t *testing.T) {
	dir := func(label string, path string) footerTestCrumb {
		return footerTestCrumb{kind: footerHitBreadcrumbDir, label: label, path: path}
	}
	file := func(label string, path string) footerTestCrumb {
		return footerTestCrumb{kind: footerHitBreadcrumbFile, label: label, path: path}
	}

	tests := []struct {
		name   string
		path   string
		text   string
		crumbs []footerTestCrumb
	}{
		{
			name: "home",
			path: footerTestDemo,
			text: "~/Pictures/Screenshots/demo.png",
			crumbs: []footerTestCrumb{
				dir("~", footerTestHome),
				dir("Pictures", footerTestHome+"/Pictures"),
				dir("Screenshots", footerTestShots),
				file("demo.png", footerTestDemo),
			},
		},
		{
			name: "home name prefix is not home",
			path: "/home/username/x.png",
			text: "/home/username/x.png",
			crumbs: []footerTestCrumb{
				dir("/", "/"),
				dir("home", "/home"),
				dir("username", "/home/username"),
				file("x.png", "/home/username/x.png"),
			},
		},
		{
			name: "absolute",
			path: "/tmp/a/b.png",
			text: "/tmp/a/b.png",
			crumbs: []footerTestCrumb{
				dir("/", "/"),
				dir("tmp", "/tmp"),
				dir("a", "/tmp/a"),
				file("b.png", "/tmp/a/b.png"),
			},
		},
		{
			name:   "root file",
			path:   "/a.png",
			text:   "/a.png",
			crumbs: []footerTestCrumb{dir("/", "/"), file("a.png", "/a.png")},
		},
		{
			name: "relative",
			path: "photos/2024/c.png",
			text: "photos/2024/c.png",
			crumbs: []footerTestCrumb{
				dir("photos", "photos"),
				dir("2024", "photos/2024"),
				file("c.png", "photos/2024/c.png"),
			},
		},
		{
			name:   "bare file",
			path:   "c.png",
			text:   "c.png",
			crumbs: []footerTestCrumb{file("c.png", "c.png")},
		},
		{
			name: "control characters",
			path: "/tmp/a\nb/c\x1b.png",
			text: "/tmp/a�b/c�.png",
			crumbs: []footerTestCrumb{
				dir("/", "/"),
				dir("tmp", "/tmp"),
				dir("a�b", "/tmp/a\nb"),
				file("c�.png", "/tmp/a\nb/c\x1b.png"),
			},
		},
		{
			name:   "stdin",
			path:   StdinPath,
			text:   StdinPath,
			crumbs: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec := footerSpec{
				width:       80,
				offsetX:     footerTestOffset,
				homeDir:     footerTestHome,
				currentPath: tt.path,
			}
			layout := renderFooterLayout(spec, footerTestStyles())
			cells := requireFooterLayout(t, spec, layout)

			if got := cellText(cells[:lipgloss.Width(tt.text)]); got != tt.text {
				t.Fatalf("left = %q, want %q", got, tt.text)
			}

			if got := breadcrumbHits(layout.hits); !slices.Equal(got, tt.crumbs) {
				t.Fatalf("crumbs = %+v, want %+v", got, tt.crumbs)
			}

			if len(tt.crumbs) > 0 && layout.hits[0].minX != footerTestOffset {
				t.Fatalf("first crumb starts at %d, want %d", layout.hits[0].minX, footerTestOffset)
			}
		})
	}
}

func TestFooterBreadcrumbTruncation(t *testing.T) {
	ellipsis := func(path string) footerTestCrumb {
		return footerTestCrumb{kind: footerHitBreadcrumbEllipsis, label: "…", path: path}
	}
	dir := func(label string, path string) footerTestCrumb {
		return footerTestCrumb{kind: footerHitBreadcrumbDir, label: label, path: path}
	}
	file := func(label string) footerTestCrumb {
		return footerTestCrumb{kind: footerHitBreadcrumbFile, label: label, path: footerTestDemo}
	}

	tests := []struct {
		budget int
		text   string
		crumbs []footerTestCrumb
	}{
		{
			budget: 31,
			text:   "~/Pictures/Screenshots/demo.png",
			crumbs: []footerTestCrumb{
				dir("~", footerTestHome),
				dir("Pictures", footerTestHome+"/Pictures"),
				dir("Screenshots", footerTestShots),
				file("demo.png"),
			},
		},
		{
			budget: 30,
			text:   "…ictures/Screenshots/demo.png",
			crumbs: []footerTestCrumb{
				ellipsis(footerTestHome),
				dir("ictures", footerTestHome+"/Pictures"),
				dir("Screenshots", footerTestShots),
				file("demo.png"),
			},
		},
		{
			budget: 22,
			text:   "…/Screenshots/demo.png",
			crumbs: []footerTestCrumb{
				ellipsis(footerTestHome + "/Pictures"),
				dir("Screenshots", footerTestShots),
				file("demo.png"),
			},
		},
		{
			budget: 15,
			text:   "…shots/demo.png",
			crumbs: []footerTestCrumb{
				ellipsis(footerTestHome + "/Pictures"),
				dir("shots", footerTestShots),
				file("demo.png"),
			},
		},
		{
			budget: 10,
			text:   "…/demo.png",
			crumbs: []footerTestCrumb{ellipsis(footerTestShots), file("demo.png")},
		},
		{budget: 8, text: "demo.png", crumbs: []footerTestCrumb{file("demo.png")}},
		{budget: 5, text: "….png", crumbs: []footerTestCrumb{file("….png")}},
	}

	// A bare "?" is the only right part, so the left side gets width-3 columns.
	const rightReserve = 3

	for _, tt := range tests {
		spec := footerSpec{
			width:       tt.budget + rightReserve,
			offsetX:     footerTestOffset,
			homeDir:     footerTestHome,
			currentPath: footerTestDemo,
		}
		layout := renderFooterLayout(spec, footerTestStyles())
		cells := requireFooterLayout(t, spec, layout)

		if got := cellText(cells[:tt.budget]); strings.TrimRight(got, " ") != tt.text {
			t.Fatalf("budget %d: left = %q, want %q", tt.budget, got, tt.text)
		}

		if got := breadcrumbHits(layout.hits); !slices.Equal(got, tt.crumbs) {
			t.Fatalf("budget %d: crumbs = %+v, want %+v", tt.budget, got, tt.crumbs)
		}
	}
}

func TestFooterBreadcrumbFitsEveryBudget(t *testing.T) {
	paths := []string{
		footerTestDemo,
		"/tmp/a/b.png",
		"/a.png",
		"photos/2024/c.png",
		"/srv/ｐｈｏｔｏｓ/ａｌｂｕｍ/ｉｍａｇｅ.png",
	}

	for _, path := range paths {
		spec := footerSpec{homeDir: footerTestHome, currentPath: path}

		for budget := range 40 {
			left := footerLeftSegments(spec, footerTestStyles(), budget)
			if width := segmentsWidth(left); width > budget {
				t.Fatalf("%s at budget %d: width %d", path, budget, width)
			}

			hasFile := slices.ContainsFunc(left, func(segment footerSegment) bool {
				return segment.kind == footerHitBreadcrumbFile
			})
			if budget > 0 && !hasFile {
				t.Fatalf("%s at budget %d: file segment dropped", path, budget)
			}
		}
	}
}

func TestFooterLayoutFitsEveryWidth(t *testing.T) {
	overlay := fullFooterSpec(0)
	overlay.overlayLabel = " HELP "
	overlay.overlayRange = "1-20/45"

	status := fullFooterSpec(0)
	status.statusText = "bg: checker"

	deep := fullFooterSpec(0)
	deep.currentPath = footerTestDemo

	trash := fullFooterSpec(0)
	trash.trashTarget = footerTestDemo
	trash.trashAccept = "y"
	trash.trashCancel = "n"

	for _, base := range []footerSpec{fullFooterSpec(0), deep, overlay, status, trash} {
		for width := 1; width <= 120; width++ {
			spec := base
			spec.width = width
			layout := renderFooterLayout(spec, footerTestStyles())
			requireFooterLayout(t, spec, layout)

			const flushWidth = 10
			if base.trashTarget == "" && width >= flushWidth {
				last := layout.hits[len(layout.hits)-1]
				if last.maxX != spec.offsetX+width {
					t.Fatalf("width %d: last hit %+v not flush right", width, last)
				}
			}
		}
	}
}

func TestFooterRightHitRegions(t *testing.T) {
	spec := fullFooterSpec(160)
	layout := renderFooterLayout(spec, footerTestStyles())
	cells := requireFooterLayout(t, spec, layout)
	plain := cellText(cells)

	if want := "?   WATCH    CMP   ★2   SEL   ‹ 3/42 ›  90°  ▶ 1/3  fit-w  1920×1080  100%   g … "; !strings.HasSuffix(
		plain,
		want,
	) {
		t.Fatalf("footer = %q, want suffix %q", plain, want)
	}

	targets := []struct {
		text string
		kind footerHitKind
	}{
		{"?", footerHitHelpButton},
		{"WATCH", footerHitWatch},
		{"CMP", footerHitCompare},
		{"★2", footerHitMarkedCount},
		{"SEL", footerHitSelected},
		{"‹", footerHitGalleryPrev},
		{"3/42", footerHitGalleryPos},
		{"›", footerHitGalleryNext},
		{"90°", footerHitTransform},
		{"▶ 1/3", footerHitAnimation},
		{"fit-w", footerHitFit},
		{"1920×1080", footerHitDimensions},
		{"100%", footerHitZoom},
		{"g …", footerHitPendingKeys},
	}

	for _, target := range targets {
		first := spec.offsetX + columnOf(t, plain, target.text)
		last := first + lipgloss.Width(target.text) - 1

		for _, x := range []int{first, last} {
			hit, ok := hitTestFooter(layout.hits, x)
			if !ok || hit.kind != target.kind {
				t.Fatalf(
					"hit at %d (%q) = %+v, %v; want kind %d",
					x,
					target.text,
					hit,
					ok,
					target.kind,
				)
			}
		}
	}

	gaps := []int{
		spec.offsetX - 1,
		spec.offsetX + spec.width,
		spec.offsetX + columnOf(t, plain, "?") + 1,
		spec.offsetX + columnOf(t, plain, "‹") + 1,
	}
	for _, x := range gaps {
		if hit, ok := hitTestFooter(layout.hits, x); ok {
			t.Fatalf("hit at gap %d = %+v", x, hit)
		}
	}
}

func TestFooterOverlayHitRegions(t *testing.T) {
	spec := fullFooterSpec(80)
	spec.overlayLabel = " HELP "
	spec.overlayRange = "1-20/45"

	layout := renderFooterLayout(spec, footerTestStyles())
	plain := cellText(requireFooterLayout(t, spec, layout))

	if want := "1-20/45   HELP    g … "; !strings.HasSuffix(plain, want) {
		t.Fatalf("footer = %q, want suffix %q", plain, want)
	}

	want := []footerHitKind{footerHitOverlayScroll, footerHitOverlayPill, footerHitPendingKeys}
	if got := rightKinds(layout.hits); !slices.Equal(got, want) {
		t.Fatalf("right kinds = %v, want %v", got, want)
	}
}

func TestFooterNarrowWidthDropsLeastImportantFirst(t *testing.T) {
	order := fullRightOrder()
	gallery := []footerHitKind{footerHitGalleryPrev, footerHitGalleryPos, footerHitGalleryNext}
	previous := len(order)
	sawHelpDroppedFirst := false

	for width := 160; width >= 10; width-- {
		spec := fullFooterSpec(width)
		layout := renderFooterLayout(spec, footerTestStyles())
		requireFooterLayout(t, spec, layout)

		kinds := rightKinds(layout.hits)
		if !slices.Equal(kinds, order[len(order)-len(kinds):]) {
			t.Fatalf(
				"width %d: right kinds %v are not the most important of %v",
				width,
				kinds,
				order,
			)
		}

		if len(kinds) > previous {
			t.Fatalf(
				"width %d: %d right parts, more than %d at a wider width",
				width,
				len(kinds),
				previous,
			)
		}

		previous = len(kinds)

		galleryShown := 0

		for _, kind := range gallery {
			if slices.Contains(kinds, kind) {
				galleryShown++
			}
		}

		if galleryShown != 0 && galleryShown != len(gallery) {
			t.Fatalf("width %d: gallery split apart: %v", width, kinds)
		}

		if !slices.Contains(kinds, footerHitHelpButton) && slices.Contains(kinds, footerHitWatch) {
			sawHelpDroppedFirst = true
		}
	}

	if !sawHelpDroppedFirst {
		t.Fatal("no width dropped ? while keeping WATCH")
	}
}

func TestFooterTrashConfirmation(t *testing.T) {
	tests := []struct {
		accept string
		cancel string
		want   string
	}{
		{"y", "n", "trash img03.png? [y/n]"},
		{"c", "v", "trash img03.png? [c/v]"},
		{"y", "", "trash img03.png? [y]"},
		{"", "n", "trash img03.png? [n]"},
		{"", "", "trash img03.png?"},
	}

	for _, tt := range tests {
		spec := fullFooterSpec(40)
		spec.trashTarget = "/home/user/img03.png"
		spec.trashAccept = tt.accept
		spec.trashCancel = tt.cancel

		layout := renderFooterLayout(spec, footerTestStyles())
		plain := cellText(requireFooterLayout(t, spec, layout))

		if got := strings.TrimRight(plain, " "); got != tt.want {
			t.Fatalf("prompt = %q, want %q", got, tt.want)
		}

		var kinds []footerHitKind

		for _, key := range []struct {
			text string
			kind footerHitKind
		}{{tt.accept, footerHitTrashAccept}, {tt.cancel, footerHitTrashCancel}} {
			if key.text == "" {
				continue
			}

			kinds = append(kinds, key.kind)
			x := spec.offsetX + lipgloss.Width(plain[:strings.LastIndex(plain, "[")]) + 1

			if key.kind == footerHitTrashCancel && tt.accept != "" {
				x += lipgloss.Width(tt.accept + "/")
			}

			if hit, ok := hitTestFooter(layout.hits, x); !ok || hit.kind != key.kind {
				t.Fatalf("%q: hit at %d = %+v, %v; want kind %d", tt.want, x, hit, ok, key.kind)
			}
		}

		if got := rightKinds(layout.hits); !slices.Equal(got, kinds) {
			t.Fatalf("%q: hits %v, want %v", tt.want, got, kinds)
		}
	}
}

func TestFooterTrashConfirmationTruncatesName(t *testing.T) {
	spec := footerSpec{
		width:       18,
		offsetX:     footerTestOffset,
		trashTarget: "/home/user/photo.png",
		trashAccept: "y",
		trashCancel: "n",
	}
	layout := renderFooterLayout(spec, footerTestStyles())

	if got, want := cellText(
		requireFooterLayout(t, spec, layout),
	), "trash phot…? [y/n]"; got != want {
		t.Fatalf("prompt = %q, want %q", got, want)
	}
}

func TestFooterNarrowWidthDoesNotSliceTokens(t *testing.T) {
	t.Run("drops overflowing right token", func(t *testing.T) {
		spec := footerSpec{
			width:       2,
			offsetX:     footerTestOffset,
			currentPath: "/home/user/a.png",
			hasImage:    true,
			imageW:      200,
			imageH:      200,
			zoomPercent: 20,
		}
		layout := renderFooterLayout(spec, footerTestStyles())
		plain := cellText(requireFooterLayout(t, spec, layout))

		if strings.Contains(plain, "20") && !strings.Contains(plain, "20%") {
			t.Fatalf("footer sliced zoom token: %q", plain)
		}
	})

	t.Run("narrow trash prompt preserves keys", func(t *testing.T) {
		for _, tc := range []struct {
			width int
			want  string
		}{
			{width: 12, want: "very…? [y/n]"},
			{width: 8, want: "…? [y/n]"},
			{width: 7, want: "? [y/n]"},
			{width: 5, want: "[y/n]"},
			{width: 3, want: "   "},
		} {
			spec := footerSpec{
				width:       tc.width,
				offsetX:     footerTestOffset,
				trashTarget: "/home/user/very-long-name.png",
				trashAccept: "y",
				trashCancel: "n",
			}
			layout := renderFooterLayout(spec, footerTestStyles())
			plain := cellText(requireFooterLayout(t, spec, layout))

			if plain != tc.want {
				t.Fatalf("width %d: prompt = %q, want %q", tc.width, plain, tc.want)
			}
		}
	})
}

func TestFooterHoverUnderlinesOnlyHoveredSegment(t *testing.T) {
	deep := fullFooterSpec(140)
	deep.currentPath = footerTestDemo

	trash := fullFooterSpec(40)
	trash.trashTarget = footerTestDemo
	trash.trashAccept = "y"
	trash.trashCancel = "n"
	specs := []footerSpec{fullFooterSpec(160), fullFooterSpec(36), deep, trash}

	for _, spec := range specs {
		base := renderFooterLayout(spec, footerTestStyles())
		baseCells := requireFooterLayout(t, spec, base)

		if slices.ContainsFunc(
			baseCells,
			func(cell footerTestCell) bool { return cell.underline },
		) {
			t.Fatalf("unhovered footer has underline: %q", cellText(baseCells))
		}

		for _, target := range base.hits {
			spec.hovered = footerHit{kind: target.kind, path: target.path}
			hovered := renderFooterLayout(spec, footerTestStyles())
			cells := requireFooterLayout(t, spec, hovered)

			if got, want := cellText(cells), cellText(baseCells); got != want {
				t.Fatalf("hovering %+v changed text to %q from %q", target, got, want)
			}

			for i, cell := range cells {
				x := spec.offsetX + i
				inside := x >= target.minX && x < target.maxX

				if cell.underline != inside {
					t.Fatalf(
						"hovering %q: column %d underline = %v in %q",
						target.label,
						x,
						cell.underline,
						cellText(cells),
					)
				}
			}
		}
	}
}
