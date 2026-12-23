package tui

import (
	"context"
	"fmt"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/zigai/kiv/internal/kitty"
	"github.com/zigai/kiv/internal/media"
	"github.com/zigai/kiv/internal/viewport"
)

const (
	maxDecodedImages   = 12
	maxConcurrentLoads = 4
	maxPrefetches      = 2

	// Loads that finish sooner never show the loading text, so the image
	// appears on a blank canvas without the text flashing first.
	loadingDelay = 80 * time.Millisecond
)

type decodedEntry struct {
	img     *media.Image
	lastUse uint64
}

type imageLoadedMsg struct {
	path     string
	img      *media.Image
	err      error
	seq      uint64
	prefetch bool
}

type showLoadingMsg struct{ seq int }

type siblingsLoadedMsg struct{ paths []string }

// showCurrent switches the canvas to the image at the current index, loading it
// in the background when it is not decoded yet. A non-nil sync viewport carries
// its zoom and pan over to the image.
func (v *viewer) showCurrent(syncVP *viewport.State) tea.Cmd {
	path := v.currentPath()
	if path == "" {
		return nil
	}

	v.dragging = false
	v.loadErr = ""
	v.reloading = false
	v.pendingSync = syncVP
	watch := v.retargetWatcher()

	if entry, ok := v.decoded[path]; ok {
		return tea.Batch(watch, v.display(entry.img))
	}

	v.active = nil
	v.loading = true

	return tea.Batch(watch, v.clearCanvas(), v.startLoad(path, false), v.delayLoadingText())
}

func (v *viewer) delayLoadingText() tea.Cmd {
	if v.loadingVisible {
		return nil
	}

	v.loadingSeq++
	seq := v.loadingSeq

	return tea.Tick(loadingDelay, func(time.Time) tea.Msg {
		return showLoadingMsg{seq: seq}
	})
}

func (v *viewer) handleShowLoading(msg showLoadingMsg) tea.Cmd {
	if msg.seq == v.loadingSeq && v.loading {
		v.loadingVisible = true
		v.hasCanvasText = true
	}

	return nil
}

func (v *viewer) startLoad(path string, prefetch bool) tea.Cmd {
	// Loads cannot be canceled, so holding a navigation key must not start one
	// for every image passed. handleLoaded retries when a slot frees up.
	if _, busy := v.inFlight[path]; busy || v.activeLoads >= maxConcurrentLoads {
		return nil
	}

	v.loadSeq++
	v.activeLoads++

	if prefetch {
		v.prefetches++
	}

	ctx, seq, loader := v.ctx, v.loadSeq, v.loader
	preloaded, isPreloaded := v.preloaded[path]
	initial := v.takeInitialLoad(path)
	needsPixels := v.protocol == kitty.ProtocolHalfblock
	v.inFlight[path] = seq

	return func() tea.Msg {
		img, err := preloaded, error(nil)

		switch {
		case initial != nil:
			img, err = waitForLoad(ctx, initial)
		case !isPreloaded:
			img, err = loader(ctx, path)
		}

		// Half-block views draw from decoded pixels, which PNGs decode on first use.
		if err == nil && needsPixels {
			img.FrameImage(0)
		}

		return imageLoadedMsg{path: path, img: img, err: err, seq: seq, prefetch: prefetch}
	}
}

func (v *viewer) takeInitialLoad(path string) <-chan LoadResult {
	initial := v.initialLoad
	if initial == nil || path != v.initialPath {
		return nil
	}

	v.initialLoad = nil

	return initial
}

func (v *viewer) adoptFinishedLoad() {
	select {
	case result := <-v.initialLoad:
		// startLoad reports the failure like any other.
		if result.Err != nil {
			ready := make(chan LoadResult, 1)
			ready <- result

			v.initialLoad = ready

			return
		}

		v.initialLoad = nil
		v.storeDecoded(v.initialPath, result.Image)
	default:
	}
}

func waitForLoad(ctx context.Context, load <-chan LoadResult) (*media.Image, error) {
	select {
	case result := <-load:
		return result.Image, result.Err
	case <-ctx.Done():
		return nil, fmt.Errorf("wait for load: %w", ctx.Err())
	}
}

func (v *viewer) handleLoaded(msg imageLoadedMsg) tea.Cmd {
	v.activeLoads--

	if msg.prefetch {
		v.prefetches--
	}

	fresh := v.inFlight[msg.path] == msg.seq
	if fresh {
		delete(v.inFlight, msg.path)

		if msg.err == nil {
			v.storeDecoded(msg.path, msg.img)
		}
	} else if msg.err == nil {
		v.closeStaleImage(msg.img)
	}

	switch {
	case fresh && v.loading && msg.path == v.currentPath():
		// A prefetch also lands here when the user navigated to its image.
		if msg.err != nil {
			return v.failDisplay(msg.err)
		}

		return v.display(msg.img)
	case v.loading:
		return v.startLoad(v.currentPath(), false)
	case msg.err == nil:
		return v.prefetchAdjacent()
	default:
		return nil
	}
}

func (v *viewer) display(img *media.Image) tea.Cmd {
	path := v.currentPath()
	reloaded := v.reloading
	replacesText := v.hasCanvasText

	v.loading = false
	v.loadingVisible = false
	v.hasCanvasText = false
	v.reloading = false
	v.active = img
	v.vpPath = path
	v.touchDecoded(path)

	width, height := v.transforms[path].Dimensions(img.Width, img.Height)
	v.vp = viewport.New(width, height, v.canvasCols(), v.canvasRows(), v.cellW, v.cellH)

	synced := v.pendingSync != nil

	switch {
	case v.pendingSync != nil:
		v.vp.SyncFrom(*v.pendingSync)
	case v.startNative:
		v.vp.SetNative()
	}

	v.startNative = false
	v.pendingSync = nil

	var cmds []tea.Cmd

	if !synced {
		cmds = append(cmds, v.requestPopupResize(width, height))
	}

	if replacesText {
		// The message text must be erased before the image is placed over it.
		cmds = append(cmds, v.schedulePaint())
	}

	if reloaded {
		cmds = append(cmds, v.setStatus("reloaded"))
	}

	return tea.Batch(append(cmds, v.resetAnimation(v.autoplay), v.prefetchAdjacent())...)
}

func (v *viewer) failDisplay(err error) tea.Cmd {
	v.active = nil
	v.loading = false
	v.loadingVisible = false
	v.hasCanvasText = true
	v.reloading = false
	v.pendingSync = nil
	v.loadErr = err.Error()

	return v.clearCanvas()
}

func (v *viewer) reload() tea.Cmd {
	path := v.currentPath()

	switch path {
	case "":
		return nil
	case StdinPath:
		return v.setStatus("cannot reload stdin")
	}

	syncVP := v.pendingSync
	if syncVP == nil && v.vpPath == path {
		current := v.vp
		syncVP = &current
	}

	var replaced *media.Image

	if entry, ok := v.decoded[path]; ok {
		delete(v.decoded, path)

		replaced = entry.img
	}

	delete(v.inFlight, path)

	remove := v.deleteUploads(path)
	show := v.showCurrent(syncVP)
	v.reloading = true

	// showCurrent has replaced the active image by now.
	v.closeImageIfIdle(replaced)

	return tea.Batch(remove, show)
}

func (v *viewer) waitForSiblings() tea.Cmd {
	ctx, siblings := v.ctx, v.siblingsLoad
	if siblings == nil {
		return nil
	}

	v.siblingsLoad = nil

	return func() tea.Msg {
		select {
		case paths, ok := <-siblings:
			if !ok {
				return nil
			}

			return siblingsLoadedMsg{paths: paths}
		case <-ctx.Done():
			return nil
		}
	}
}

func (v *viewer) handleSiblingsLoaded(msg siblingsLoadedMsg) tea.Cmd {
	index := slices.Index(msg.paths, v.currentPath())
	if len(v.paths) != 1 || len(msg.paths) < minCompareImages || index < 0 {
		return nil
	}

	v.paths = msg.paths
	v.index = index
	v.prevIndex = -1
	v.anchorIndex = defaultAnchorIndex(index, len(v.paths))
	v.anchorSet = v.startCompare

	if v.overlay == overlayPicker {
		v.picker.refresh(v.paths)
	}

	return v.prefetchAdjacent()
}

func (v *viewer) prefetchAdjacent() tea.Cmd {
	count := len(v.paths)
	if v.active == nil || count <= 1 {
		return nil
	}

	var cmds []tea.Cmd

	for _, index := range []int{(v.index + 1) % count, (v.index - 1 + count) % count} {
		path := v.paths[index]
		if _, ok := v.decoded[path]; ok || v.prefetches >= maxPrefetches {
			continue
		}

		cmds = append(cmds, v.startLoad(path, true))
	}

	return tea.Batch(cmds...)
}

func (v *viewer) storeDecoded(path string, img *media.Image) {
	if prev, ok := v.decoded[path]; ok && prev.img != img {
		v.closeImageIfIdle(prev.img)
	}

	v.decoded[path] = &decodedEntry{img: img, lastUse: 0}
	v.touchDecoded(path)

	for len(v.decoded) > maxDecodedImages {
		oldest := ""

		for candidate, entry := range v.decoded {
			protected := candidate == path ||
				candidate == v.currentPath() || candidate == v.anchorPath()
			if !protected && (oldest == "" || entry.lastUse < v.decoded[oldest].lastUse) {
				oldest = candidate
			}
		}

		if oldest == "" {
			return
		}

		evicted := v.decoded[oldest].img
		delete(v.decoded, oldest)
		v.closeImageIfIdle(evicted)
	}
}

func (v *viewer) closeStaleImage(img *media.Image) {
	for _, entry := range v.decoded {
		if entry.img == img {
			return
		}
	}

	v.closeImageIfIdle(img)
}

func (v *viewer) closeImageIfIdle(img *media.Image) {
	if img == nil || img == v.active {
		return
	}

	for _, preloaded := range v.preloaded {
		if preloaded == img {
			return
		}
	}

	for target := range v.encodes {
		if target.img == img {
			return
		}
	}

	img.Close()
}

func (v *viewer) closeDecodedImages() {
	preloaded := make(map[*media.Image]bool, len(v.preloaded))
	for _, img := range v.preloaded {
		preloaded[img] = true
	}

	for path, entry := range v.decoded {
		if !preloaded[entry.img] {
			entry.img.Close()
		}

		delete(v.decoded, path)
	}
}

func (v *viewer) touchDecoded(path string) {
	v.useClock++
	v.decoded[path].lastUse = v.useClock
}
