package tui

import (
	tea "charm.land/bubbletea/v2"

	"github.com/zigai/kiv/internal/kitty"
	"github.com/zigai/kiv/internal/media"
	"github.com/zigai/kiv/internal/viewport"
)

const (
	maxDecodedImages   = 12
	maxConcurrentLoads = 4
	maxPrefetches      = 2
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

// showCurrent switches the canvas to the image at the current index, loading it
// in the background when it is not decoded yet. A non-nil sync viewport carries
// its zoom and pan over to the image.
func (v *viewer) showCurrent(sync *viewport.State) tea.Cmd {
	path := v.currentPath()
	if path == "" {
		return nil
	}

	v.dragging = false
	v.loadErr = ""
	v.reloading = false
	v.pendingSync = sync
	watch := v.retargetWatcher()

	if entry, ok := v.decoded[path]; ok {
		return tea.Batch(watch, v.display(entry.img))
	}

	v.active = nil
	v.loading = true

	return tea.Batch(watch, v.clearCanvas(), v.startLoad(path, false))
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
	needsPixels := v.protocol == kitty.ProtocolHalfblock
	v.inFlight[path] = seq

	return func() tea.Msg {
		img, err := preloaded, error(nil)
		if !isPreloaded {
			img, err = loader(ctx, path)
		}

		// Half-block views draw from decoded pixels, which PNGs decode on first use.
		if err == nil && needsPixels {
			img.FrameImage(0)
		}

		return imageLoadedMsg{path: path, img: img, err: err, seq: seq, prefetch: prefetch}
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
	replacesText := v.active == nil

	v.loading = false
	v.reloading = false
	v.active = img
	v.vpPath = path
	v.touchDecoded(path)

	width, height := v.transforms[path].Dimensions(img.Width, img.Height)
	v.vp = viewport.New(width, height, v.canvasCols(), v.canvasRows(), v.cellW, v.cellH)

	switch {
	case v.pendingSync != nil:
		v.vp.SyncFrom(*v.pendingSync)
	case v.startNative:
		v.vp.SetNative()
	}

	v.pendingSync = nil

	var cmds []tea.Cmd

	if replacesText {
		// The message text must be erased before the image is placed over it.
		cmds = append(cmds, v.schedulePaint())
	}

	if reloaded {
		cmds = append(cmds, v.setStatus("reloaded"))
	}

	return tea.Batch(append(cmds, v.restartAnimation(), v.prefetchAdjacent())...)
}

func (v *viewer) failDisplay(err error) tea.Cmd {
	v.active = nil
	v.loading = false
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

	sync := v.pendingSync
	if sync == nil && v.vpPath == path {
		current := v.vp
		sync = &current
	}

	delete(v.decoded, path)
	delete(v.inFlight, path)

	remove := v.deleteUploads(path)
	show := v.showCurrent(sync)
	v.reloading = true

	return tea.Batch(remove, show)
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

		delete(v.decoded, oldest)
	}
}

func (v *viewer) touchDecoded(path string) {
	v.useClock++
	v.decoded[path].lastUse = v.useClock
}
