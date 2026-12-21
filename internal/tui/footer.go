package tui

import (
	"fmt"
	"path/filepath"
	"strings"

	"charm.land/lipgloss/v2"
)

const (
	footerEllipsis  = "…"
	footerSeparator = "/"
	footerRoot      = "/"
	footerHome      = "~"
)

type footerHitKind int

const (
	footerHitNone footerHitKind = iota
	footerHitBreadcrumbEllipsis
	footerHitBreadcrumbDir
	footerHitBreadcrumbFile
	footerHitTrashAccept
	footerHitTrashCancel
	footerHitHelpButton
	footerHitWatch
	footerHitCompare
	footerHitMarkedCount
	footerHitSelected
	footerHitGalleryPrev
	footerHitGalleryPos
	footerHitGalleryNext
	footerHitTransform
	footerHitAnimation
	footerHitFit
	footerHitDimensions
	footerHitZoom
	footerHitOverlayPill
	footerHitOverlayScroll
	footerHitPendingKeys
)

//exhaustruct:optional
type footerHit struct {
	kind  footerHitKind
	minX  int
	maxX  int
	path  string
	label string
}

//exhaustruct:optional
type footerSpec struct {
	width        int
	offsetX      int
	homeDir      string
	currentPath  string
	statusText   string
	trashTarget  string
	trashAccept  string
	trashCancel  string
	overlayLabel string
	overlayRange string
	pendingKeys  string
	watching     bool
	comparing    bool
	markedCount  int
	isMarked     bool
	galleryIndex int
	galleryTotal int
	hasImage     bool
	transform    string
	frameLabel   string
	fitBadge     string
	imageW       int
	imageH       int
	zoomPercent  int
	zoomDim      bool
	hovered      footerHit
}

type footerLayout struct {
	line string
	hits []footerHit
}

//exhaustruct:optional
type footerSegment struct {
	text  string
	style lipgloss.Style
	hover lipgloss.Style
	kind  footerHitKind
	path  string
}

type footerPart []footerSegment

//exhaustruct:optional
type footerCrumb struct {
	label     string
	path      string
	kind      footerHitKind
	separated bool
}

type footerWriter struct {
	hovered footerHit
	x       int
	out     strings.Builder
	hits    []footerHit
}

func renderFooterLayout(spec footerSpec, styles uiStyles) footerLayout {
	if spec.width <= 0 {
		return footerLayout{line: "", hits: nil}
	}

	writer := footerWriter{
		hovered: spec.hovered,
		x:       spec.offsetX,
		out:     strings.Builder{},
		hits:    nil,
	}

	if spec.trashTarget != "" {
		writer.write(trashSegments(spec, styles))
	} else {
		right := fitFooterRight(spec, styles)
		rightWidth := partsWidth(right)

		leftBudget := max(spec.width-rightWidth-footerGap, 0)
		if len(right) == 0 {
			leftBudget = spec.width
		}

		left := footerLeftSegments(spec, styles, leftBudget)
		gap := max(spec.width-segmentsWidth(left)-rightWidth, 0)

		writer.write(left)
		writer.write(footerSpaces(gap, styles))

		for i, part := range right {
			if i > 0 {
				writer.write(footerSpaces(footerGap, styles))
			}

			writer.write(part)
		}
	}

	return writer.finish(spec, styles)
}

func hitTestFooter(hits []footerHit, x int) (footerHit, bool) {
	for _, hit := range hits {
		if x >= hit.minX && x < hit.maxX {
			return hit, true
		}
	}

	return footerHit{}, false
}

func sameFooterHit(a footerHit, b footerHit) bool {
	// Columns are ignored so a hover survives layout shifts such as the zoom
	// percentage gaining a digit.
	return a.kind == b.kind && a.path == b.path
}

func (w *footerWriter) write(segments []footerSegment) {
	for _, segment := range segments {
		width := lipgloss.Width(segment.text)
		if width == 0 {
			continue
		}

		style := segment.style

		if segment.kind != footerHitNone {
			hit := footerHit{
				kind:  segment.kind,
				minX:  w.x,
				maxX:  w.x + width,
				path:  segment.path,
				label: segment.text,
			}

			if sameFooterHit(hit, w.hovered) {
				style = segment.hover
			}

			w.hits = append(w.hits, hit)
		}

		w.out.WriteString(style.Render(segment.text))
		w.x += width
	}
}

func (w *footerWriter) finish(spec footerSpec, styles uiStyles) footerLayout {
	end := spec.offsetX + spec.width
	hits := make([]footerHit, 0, len(w.hits))

	for _, hit := range w.hits {
		if hit.maxX <= end {
			hits = append(hits, hit)
		}
	}

	return footerLayout{line: fitLine(w.out.String(), spec.width, styles.base), hits: hits}
}

func footerSpaces(count int, styles uiStyles) []footerSegment {
	if count <= 0 {
		return nil
	}

	return []footerSegment{{text: strings.Repeat(" ", count), style: styles.base}}
}

func segmentsWidth(segments []footerSegment) int {
	width := 0
	for _, segment := range segments {
		width += lipgloss.Width(segment.text)
	}

	return width
}

func partsWidth(parts []footerPart) int {
	if len(parts) == 0 {
		return 0
	}

	width := footerGap * (len(parts) - 1)
	for _, part := range parts {
		width += segmentsWidth(part)
	}

	return width
}

func trashSegments(spec footerSpec, styles uiStyles) []footerSegment {
	const before = "trash "

	keys := trashKeySegments(spec, styles)
	hint := wrapTrashKeys(keys, " [", styles)
	shortHint := wrapTrashKeys(keys, "[", styles)
	afterWidth := lipgloss.Width("?") + segmentsWidth(hint)

	if spec.width < afterWidth {
		if len(shortHint) > 0 && spec.width >= segmentsWidth(shortHint) {
			return shortHint
		}

		return nil
	}

	base := filepath.Base(spec.trashTarget)
	if spec.width < lipgloss.Width(before)+afterWidth {
		budget := spec.width - afterWidth
		name := truncateRight(base, budget)

		return append([]footerSegment{{text: name + "?", style: styles.bright}}, hint...)
	}

	budget := spec.width - lipgloss.Width(before) - afterWidth
	name := truncateRight(base, budget)

	return append([]footerSegment{{text: before + name + "?", style: styles.bright}}, hint...)
}

func trashKeySegments(spec footerSpec, styles uiStyles) []footerSegment {
	var keys []footerSegment

	if spec.trashAccept != "" {
		keys = append(keys, footerSegment{
			text:  spec.trashAccept,
			style: styles.bright,
			hover: styles.hover,
			kind:  footerHitTrashAccept,
		})
	}

	if spec.trashCancel != "" {
		keys = append(keys, footerSegment{
			text:  spec.trashCancel,
			style: styles.bright,
			hover: styles.hover,
			kind:  footerHitTrashCancel,
		})
	}

	return keys
}

func wrapTrashKeys(keys []footerSegment, open string, styles uiStyles) []footerSegment {
	if len(keys) == 0 {
		return nil
	}

	hint := make([]footerSegment, 0, len(keys)*2+1)
	hint = append(hint, footerSegment{text: open, style: styles.bright})

	for i, key := range keys {
		if i > 0 {
			hint = append(hint, footerSegment{text: "/", style: styles.bright})
		}

		hint = append(hint, key)
	}

	return append(hint, footerSegment{text: "]", style: styles.bright})
}

func footerLeftReserve(spec footerSpec) int {
	if spec.statusText != "" {
		return min(lipgloss.Width(sanitizeControl(spec.statusText)), spec.width/footerTextShare)
	}

	return min(
		lipgloss.Width(sanitizeControl(filepath.Base(spec.currentPath))),
		spec.width/footerPathShare,
	)
}

func footerLeftSegments(spec footerSpec, styles uiStyles, budget int) []footerSegment {
	switch {
	case spec.statusText != "":
		return []footerSegment{{text: truncateRight(spec.statusText, budget), style: styles.bright}}
	case spec.currentPath == "":
		return nil
	case spec.currentPath == StdinPath:
		return []footerSegment{{text: truncateLeft(StdinPath, budget), style: styles.bright}}
	default:
		return breadcrumbSegments(footerCrumbs(spec.currentPath, spec.homeDir), budget, styles)
	}
}

func footerCrumbs(path string, home string) []footerCrumb {
	var crumbs []footerCrumb

	base, rest := "", path

	switch {
	case home != "" && strings.HasPrefix(path, home+"/"):
		crumbs = append(crumbs, footerCrumb{
			label: footerHome, path: home, kind: footerHitBreadcrumbDir, separated: true,
		})
		base, rest = home, strings.TrimPrefix(path, home+"/")
	case strings.HasPrefix(path, footerRoot):
		crumbs = append(
			crumbs,
			footerCrumb{label: footerRoot, path: footerRoot, kind: footerHitBreadcrumbDir},
		)
		base, rest = footerRoot, strings.TrimPrefix(path, footerRoot)
	}

	names := strings.FieldsFunc(rest, func(r rune) bool { return r == '/' })
	if len(names) == 0 {
		return []footerCrumb{
			{label: sanitizeControl(path), path: path, kind: footerHitBreadcrumbFile},
		}
	}

	for i, name := range names[:len(names)-1] {
		crumbs = append(crumbs, footerCrumb{
			label:     sanitizeControl(name),
			path:      filepath.Join(append([]string{base}, names[:i+1]...)...),
			kind:      footerHitBreadcrumbDir,
			separated: true,
		})
	}

	return append(crumbs, footerCrumb{
		label: sanitizeControl(names[len(names)-1]), path: path, kind: footerHitBreadcrumbFile,
	})
}

func breadcrumbSegments(crumbs []footerCrumb, budget int, styles uiStyles) []footerSegment {
	if full := crumbSegments(crumbs, styles); segmentsWidth(full) <= budget {
		return full
	}

	prefixWidth := lipgloss.Width(footerEllipsis + footerSeparator)

	for first := 1; first < len(crumbs); first++ {
		visible := crumbSegments(crumbs[first:], styles)

		room := budget - prefixWidth - segmentsWidth(visible)
		if room < 0 {
			continue
		}

		return append(ellipsisSegments(crumbs[first-1], crumbs[first], room, styles), visible...)
	}

	file := crumbs[len(crumbs)-1]

	return crumbSegments([]footerCrumb{{
		label: truncateLeft(file.label, budget), path: file.path, kind: footerHitBreadcrumbFile,
	}}, styles)
}

func ellipsisSegments(
	dropped footerCrumb,
	visible footerCrumb,
	room int,
	styles uiStyles,
) []footerSegment {
	ellipsis := footerSegment{
		text:  footerEllipsis,
		style: styles.dim,
		hover: styles.hover,
		kind:  footerHitBreadcrumbEllipsis,
		path:  filepath.Dir(visible.path),
	}
	separator := footerSegment{text: footerSeparator, style: styles.dim}

	if dropped.separated {
		tail := keepTail(dropped.label, min(room, lipgloss.Width(dropped.label)-1))
		if tail != "" {
			ellipsis.path = filepath.Dir(dropped.path)
			partial := footerSegment{
				text:  tail,
				style: styles.dim,
				hover: styles.hover,
				kind:  dropped.kind,
				path:  dropped.path,
			}

			return []footerSegment{ellipsis, partial, separator}
		}
	}

	return []footerSegment{ellipsis, separator}
}

func keepTail(text string, maxWidth int) string {
	runes := []rune(text)
	for len(runes) > 0 && lipgloss.Width(string(runes)) > maxWidth {
		runes = runes[1:]
	}

	return string(runes)
}

func crumbSegments(crumbs []footerCrumb, styles uiStyles) []footerSegment {
	segments := make([]footerSegment, 0, len(crumbs)*2)

	for _, crumb := range crumbs {
		style := styles.dim
		if crumb.kind == footerHitBreadcrumbFile {
			style = styles.bright
		}

		segments = append(segments, footerSegment{
			text:  crumb.label,
			style: style,
			hover: styles.hover,
			kind:  crumb.kind,
			path:  crumb.path,
		})

		if crumb.separated {
			segments = append(segments, footerSegment{text: footerSeparator, style: styles.dim})
		}
	}

	return segments
}

func fitFooterRight(spec footerSpec, styles uiStyles) []footerPart {
	parts := footerRightParts(spec, styles)
	budget := spec.width - footerGap - footerLeftReserve(spec)

	// Parts are ordered from least to most important.
	for len(parts) > 1 && partsWidth(parts) > budget {
		parts = parts[1:]
	}

	if len(parts) == 1 && partsWidth(parts) > spec.width {
		return nil
	}

	return parts
}

func footerRightParts(spec footerSpec, styles uiStyles) []footerPart {
	var parts []footerPart

	if spec.overlayLabel != "" {
		if spec.overlayRange != "" {
			parts = append(
				parts,
				footerItem(spec.overlayRange, styles.dim, styles.hover, footerHitOverlayScroll),
			)
		}

		parts = append(
			parts,
			footerItem(spec.overlayLabel, styles.pill, styles.hoverPill, footerHitOverlayPill),
		)
	} else {
		parts = append(parts, footerItem("?", styles.dim, styles.hover, footerHitHelpButton))
		parts = append(parts, footerModeParts(spec, styles)...)
		parts = append(parts, footerGalleryParts(spec, styles)...)
		parts = append(parts, footerImageParts(spec, styles)...)
	}

	if spec.pendingKeys != "" {
		pending := " " + spec.pendingKeys + " " + footerEllipsis + " "
		parts = append(
			parts,
			footerItem(pending, styles.pill, styles.hoverPill, footerHitPendingKeys),
		)
	}

	return parts
}

func footerItem(
	text string,
	style lipgloss.Style,
	hover lipgloss.Style,
	kind footerHitKind,
) footerPart {
	return footerPart{{text: text, style: style, hover: hover, kind: kind}}
}

func footerModeParts(spec footerSpec, styles uiStyles) []footerPart {
	var parts []footerPart

	if spec.watching {
		parts = append(parts, footerItem(" WATCH ", styles.pill, styles.hoverPill, footerHitWatch))
	}

	if spec.comparing {
		parts = append(parts, footerItem(" CMP ", styles.pill, styles.hoverPill, footerHitCompare))
	}

	return parts
}

func footerGalleryParts(spec footerSpec, styles uiStyles) []footerPart {
	var parts []footerPart

	if spec.markedCount > 0 {
		marked := fmt.Sprintf("★%d", spec.markedCount)
		parts = append(parts, footerItem(marked, styles.bright, styles.hover, footerHitMarkedCount))
	}

	if spec.isMarked {
		parts = append(parts, footerItem(" SEL ", styles.pill, styles.hoverPill, footerHitSelected))
	}

	if spec.galleryTotal > 1 {
		space := footerSegment{text: " ", style: styles.base}
		position := fmt.Sprintf("%d/%d", spec.galleryIndex+1, spec.galleryTotal)

		parts = append(parts, footerPart{
			{text: "‹", style: styles.dim, hover: styles.hover, kind: footerHitGalleryPrev},
			space,
			{text: position, style: styles.dim, hover: styles.hover, kind: footerHitGalleryPos},
			space,
			{text: "›", style: styles.dim, hover: styles.hover, kind: footerHitGalleryNext},
		})
	}

	return parts
}

func footerImageParts(spec footerSpec, styles uiStyles) []footerPart {
	if !spec.hasImage {
		return nil
	}

	var parts []footerPart

	if spec.transform != "" {
		parts = append(
			parts,
			footerItem(spec.transform, styles.muted, styles.hover, footerHitTransform),
		)
	}

	if spec.frameLabel != "" {
		parts = append(
			parts,
			footerItem(spec.frameLabel, styles.bright, styles.hover, footerHitAnimation),
		)
	}

	if spec.fitBadge != "" {
		parts = append(parts, footerItem(spec.fitBadge, styles.bright, styles.hover, footerHitFit))
	}

	zoomStyle := styles.bright
	if spec.zoomDim {
		zoomStyle = styles.dim
	}

	dimensions := fmt.Sprintf("%d×%d", spec.imageW, spec.imageH)
	zoom := fmt.Sprintf("%d%%", spec.zoomPercent)

	return append(parts,
		footerItem(dimensions, styles.muted, styles.hover, footerHitDimensions),
		footerItem(zoom, zoomStyle, styles.hover, footerHitZoom),
	)
}
