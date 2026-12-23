package tui

import (
	"path/filepath"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/zigai/kiv/internal/kitty"
	"github.com/zigai/kiv/internal/media"
	"github.com/zigai/kiv/internal/viewport"
)

const minCompareImages = 2

func (v *viewer) stepImage(delta int) tea.Cmd {
	count := len(v.paths)
	if count <= 1 {
		return nil
	}

	return v.jumpTo(((v.index+delta)%count + count) % count)
}

func (v *viewer) jumpTo(index int) tea.Cmd {
	if index < 0 || index >= len(v.paths) || index == v.index {
		return nil
	}

	if !v.anchorSet {
		v.anchorIndex = v.index
	}

	v.prevIndex = v.index
	v.index = index

	return v.showCurrent(nil)
}

func (v *viewer) jumpToMarked(direction int) tea.Cmd {
	count := len(v.paths)

	for offset := 1; offset < count; offset++ {
		index := ((v.index+direction*offset)%count + count) % count
		if v.marked[v.paths[index]] {
			return v.jumpTo(index)
		}
	}

	return nil
}

func (v *viewer) setAnchor() tea.Cmd {
	if len(v.paths) < minCompareImages {
		return nil
	}

	v.anchorIndex = v.index
	v.anchorSet = true

	return v.setStatus("anchor: " + filepath.Base(v.currentPath()))
}

func (v *viewer) toggleCompare() tea.Cmd {
	if len(v.paths) < minCompareImages {
		return nil
	}

	target := v.anchorIndex
	if target < 0 || target >= len(v.paths) || target == v.index {
		target = (v.index + 1) % len(v.paths)
	}

	syncVP := v.pendingSync
	if syncVP == nil && v.vpPath != "" {
		current := v.vp
		syncVP = &current
	}

	v.anchorIndex = v.index
	v.anchorSet = true
	v.index = target

	return v.showCurrent(syncVP)
}

func (v *viewer) clearAnchor() tea.Cmd {
	if !v.anchorSet {
		return nil
	}

	v.anchorSet = false
	v.anchorIndex = -1

	return v.setStatus("anchor cleared")
}

func (v *viewer) cycleBackground(step int) tea.Cmd {
	order := []media.Background{
		media.BackgroundDark,
		media.BackgroundLight,
		media.BackgroundChecker,
	}

	return v.setBackground(order[(slices.Index(order, v.bg)+step+len(order))%len(order)])
}

func (v *viewer) setBackground(bg media.Background) tea.Cmd {
	changed := v.bg != bg
	v.bg = bg

	status := v.setStatus("bg: " + bg.String())
	if !changed {
		return status
	}

	return tea.Batch(status, v.schedulePaint(), v.showFrame())
}

func (v *viewer) applyTransform(change func(media.Transform) media.Transform) tea.Cmd {
	if v.active == nil {
		return nil
	}

	path := v.currentPath()
	tr := change(v.transforms[path])
	v.transforms[path] = tr

	width, height := tr.Dimensions(v.active.Width, v.active.Height)
	v.vp.SetGeometry(width, height, v.canvasCols(), v.canvasRows(), v.cellW, v.cellH)

	return tea.Batch(v.requestPopupResize(width, height), v.showFrame())
}

func (v *viewer) resetTransform() tea.Cmd {
	if v.transforms[v.currentPath()].IsIdentity() {
		return nil
	}

	return v.applyTransform(func(media.Transform) media.Transform { return media.Transform{} })
}

func (v *viewer) resetView() tea.Cmd {
	if v.active == nil {
		return nil
	}

	delete(v.transforms, v.currentPath())

	width, height := v.active.Width, v.active.Height
	v.vp = viewport.New(width, height, v.canvasCols(), v.canvasRows(), v.cellW, v.cellH)

	return tea.Batch(v.requestPopupResize(width, height), v.showFrame())
}

func (v *viewer) redraw() tea.Cmd {
	v.hasCanvasText = true
	v.halfblock = halfblockCache{}

	return tea.Batch(tea.ClearScreen, v.hidePlacement(), v.relayout())
}

func (v *viewer) setBorderless(on bool) tea.Cmd {
	if v.borderless == on {
		return nil
	}

	return v.toggleBorderless()
}

func (v *viewer) toggleBorderless() tea.Cmd {
	v.borderless = !v.borderless

	if v.active != nil {
		width, height := v.transforms[v.currentPath()].Dimensions(v.active.Width, v.active.Height)

		return tea.Batch(v.requestPopupResize(width, height), v.relayout())
	}

	return v.relayout()
}

func (v *viewer) toggleMark() tea.Cmd {
	return v.toggleMarkOf(v.currentPath())
}

func (v *viewer) toggleMarkOf(path string) tea.Cmd {
	return v.setMarked(path, !v.marked[path])
}

func (v *viewer) setMark(on bool) tea.Cmd {
	return v.setMarked(v.currentPath(), on)
}

func (v *viewer) setMarked(path string, on bool) tea.Cmd {
	switch {
	case path == "" || v.marked[path] == on:
		return nil
	case on:
		if reason := markRefusal(path); reason != "" {
			return v.setStatus(reason)
		}

		v.marked[path] = true
		v.markedOrder = append(v.markedOrder, path)
	default:
		delete(v.marked, path)
		v.markedOrder = slices.DeleteFunc(v.markedOrder, func(p string) bool { return p == path })
	}

	return nil
}

func markRefusal(path string) string {
	switch {
	case path == StdinPath:
		return "cannot mark stdin"
	case strings.ContainsAny(path, "\r\n"):
		return "cannot mark path with newline"
	default:
		return ""
	}
}

func (v *viewer) clearMarks() {
	clear(v.marked)
	v.markedOrder = nil
}

func (v *viewer) markAll() {
	for _, path := range v.paths {
		if markRefusal(path) == "" {
			v.setMarked(path, true)
		}
	}
}

func (v *viewer) invertMarks() {
	for _, path := range v.paths {
		if v.marked[path] || markRefusal(path) == "" {
			v.toggleMarkOf(path)
		}
	}
}

func (v *viewer) copyText(text string, status string) tea.Cmd {
	return tea.Batch(v.emit(kitty.CopyTextOSC52(text, v.framing)), v.setStatus(status))
}

func (v *viewer) copyPath() tea.Cmd {
	path := v.currentPath()
	if path == "" {
		return nil
	}

	return v.copyText(path, "copied path")
}

func (v *viewer) copyFilename() tea.Cmd {
	path := v.currentPath()
	if path == "" {
		return nil
	}

	return v.copyText(filepath.Base(path), "copied filename")
}

func (v *viewer) copyDir() tea.Cmd {
	path := v.currentPath()
	if path == "" || path == StdinPath {
		return nil
	}

	return v.copyText(filepath.Dir(path), "copied directory")
}

func (v *viewer) copyInfo() tea.Cmd {
	rows := v.imageInfo()
	if v.active != nil {
		rows = append(rows, exifInfo(v.active.EXIF)...)
	}

	var text strings.Builder

	for _, row := range rows {
		text.WriteString(row.label + ": " + row.value + "\n")
	}

	return v.copyText(text.String(), "copied info")
}

func (v *viewer) copyImage() tea.Cmd {
	if v.active == nil {
		return nil
	}

	ctx, clipboardCopy := v.ctx, v.clipboardCopy
	img, key := v.active, v.currentUploadKey()

	return func() tea.Msg {
		_, pngBytes, err := img.Render(key.frame, key.transform, key.bg)
		if err == nil {
			err = clipboardCopy(ctx, pngBytes)
		}

		return copyImageResultMsg{err: err}
	}
}

func (v *viewer) openExternally(quitOnSuccess bool) tea.Cmd {
	ctx, path, opener := v.ctx, v.currentPath(), v.opener

	switch path {
	case "":
		return nil
	case StdinPath:
		return v.setStatus("cannot open stdin")
	}

	return func() tea.Msg {
		return openResultMsg{err: opener(ctx, path), quit: quitOnSuccess}
	}
}

func (v *viewer) trashTargetPath() (string, tea.Cmd) {
	switch path := v.currentPath(); path {
	case "":
		return "", nil
	case StdinPath:
		return "", v.setStatus("cannot trash stdin")
	default:
		return path, nil
	}
}

func (v *viewer) trashPath(path string) tea.Cmd {
	ctx, trasher := v.ctx, v.trasher

	return func() tea.Msg {
		return trashResultMsg{path: path, err: trasher(ctx, path)}
	}
}

func (v *viewer) trashNow() tea.Cmd {
	path, refusal := v.trashTargetPath()
	if path == "" {
		return refusal
	}

	return v.trashPath(path)
}

func (v *viewer) askTrash() tea.Cmd {
	if !v.confirmTrash {
		return v.trashNow()
	}

	path, refusal := v.trashTargetPath()
	if path == "" {
		return refusal
	}

	v.trashTarget = path
	v.matcher.Reset()

	return v.relayoutPrompt()
}

func (v *viewer) answerTrash(confirmed bool) tea.Cmd {
	path := v.trashTarget
	v.trashTarget = ""
	v.matcher.Reset()

	redraw := v.relayoutPrompt()
	if !confirmed {
		return redraw
	}

	return tea.Batch(redraw, v.trashPath(path))
}

func (v *viewer) relayoutPrompt() tea.Cmd {
	if !v.borderless {
		return nil
	}

	return v.relayout()
}

func (v *viewer) handleTrashResult(msg trashResultMsg) tea.Cmd {
	if msg.err != nil {
		return v.setStatus("trash failed: " + msg.err.Error())
	}

	// The gallery may have moved to another directory while the trash ran.
	index := slices.Index(v.paths, msg.path)
	if index >= 0 {
		v.removeFromGallery(index)
	}

	// The trashed image is no longer shown, which lets forgetFile close it.
	if entry, ok := v.decoded[msg.path]; ok && entry.img == v.active {
		v.active = nil
	}

	forget := v.forgetFile(msg.path)

	if len(v.paths) == 0 {
		return v.quit()
	}

	cmds := []tea.Cmd{forget, v.setStatus("trashed " + filepath.Base(msg.path))}

	if v.overlay == overlayMenu {
		before := v.menu.lastRect
		if v.menu.removeImage(msg.path) {
			cmds = append(cmds, v.menuChanged(before))
		}
	}

	if index < 0 {
		return tea.Batch(cmds...)
	}

	current := index == v.index

	switch {
	case current:
		v.index = min(v.index, len(v.paths)-1)
	case index < v.index:
		v.index--
	}

	if v.overlay == overlayPicker {
		v.picker.refresh(v.paths)
	}

	if current {
		cmds = append(cmds, v.showCurrent(nil))
	}

	return tea.Batch(cmds...)
}

func (v *viewer) forgetFile(path string) tea.Cmd {
	v.setMarked(path, false)
	delete(v.preloaded, path)

	if entry, ok := v.decoded[path]; ok {
		delete(v.decoded, path)
		v.closeImageIfIdle(entry.img)
	}

	delete(v.inFlight, path)
	delete(v.transforms, path)

	return v.deleteUploads(path)
}

func (v *viewer) removeFromGallery(index int) {
	v.paths = slices.Delete(v.paths, index, index+1)

	switch {
	case index == v.prevIndex:
		v.prevIndex = -1
	case index < v.prevIndex:
		v.prevIndex--
	}

	switch {
	case index == v.anchorIndex:
		v.anchorSet = false
		v.anchorIndex = -1
	case index < v.anchorIndex:
		v.anchorIndex--
	}

	if len(v.paths) < minCompareImages {
		v.anchorSet = false
		v.anchorIndex = -1
	}
}
