package tui

import (
	"context"
	"maps"
	"os"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/zigai/kiv/internal/kitty"
	"github.com/zigai/kiv/internal/media"
	"github.com/zigai/kiv/internal/sys"
	"github.com/zigai/kiv/internal/viewport"
)

// StdinPath is the display path of an image read from standard input. It has no
// file behind it, so it cannot be reloaded, watched, opened, or trashed.
const StdinPath = "<stdin>"

const (
	frameMarginX = 2 // left border (1) + right border (1)
	frameMarginY = 3 // top border (1) + footer (1) + bottom border (1)
	frameInset   = 1 // 0-based col and row where the framed canvas begins

	minFrameWidth  = 6
	minFrameHeight = 4

	statusDuration = 2200 * time.Millisecond
)

const (
	overlayNone overlay = iota
	overlayHelp
	overlayInfo
	overlayPicker
)

// Options configures the Bubble Tea viewer session.
//
//exhaustruct:optional
type Options struct {
	Paths            []string
	InitialIndex     int
	Preloaded        map[string]*media.Image // images that are never loaded from disk
	StartNative      bool
	StartCompare     bool
	StartBorderless  bool
	StartWatch       bool
	StartBackground  media.Background
	Protocol         kitty.Protocol // ProtocolAuto selects ProtocolKitty
	ProtocolFallback bool           // detection found no Kitty graphics support
	Framing          kitty.Framing
	LocalTransport   bool // the terminal can read this machine's files and shared memory
	CellW            int
	CellH            int
	CellDetector     func() (int, int)
	Loader           func(context.Context, string) (*media.Image, error)
	Opener           func(context.Context, string) error
	ClipboardCopy    func(context.Context, []byte) error
	Trasher          func(context.Context, string) error
	Watcher          *sys.Watcher // created on demand when nil; a given watcher is not closed
}

// Model implements tea.Model for the interactive image viewer. Copies share the
// same session state.
type Model struct {
	viewer *viewer
}

type overlay int

type (
	statusClearMsg     struct{ seq int }
	openResultMsg      struct{ err error }
	copyImageResultMsg struct{ err error }
	trashResultMsg     struct {
		path string
		err  error
	}
)

//exhaustruct:optional
type viewer struct {
	//nolint:containedctx // Session lifecycle context, canceled by quit and Close.
	ctx    context.Context
	cancel context.CancelFunc

	paths        []string
	index        int
	compareIndex int
	compareSet   bool
	marked       map[string]bool
	transforms   map[string]media.Transform
	bg           media.Background

	startNative      bool
	startWatch       bool
	started          bool
	quitting         bool
	protocol         kitty.Protocol
	protocolFallback bool
	framing          kitty.Framing
	borderless       bool
	cellW            int
	cellH            int
	width            int
	height           int
	homeDir          string
	styles           uiStyles

	cellDetector  func() (int, int)
	loader        func(context.Context, string) (*media.Image, error)
	opener        func(context.Context, string) error
	clipboardCopy func(context.Context, []byte) error
	trasher       func(context.Context, string) error

	preloaded   map[string]*media.Image
	decoded     map[string]*decodedEntry
	inFlight    map[string]uint64 // newest load request per path; older results are stale
	loadSeq     uint64
	activeLoads int
	prefetches  int
	useClock    uint64

	encoder      frameEncoder
	renders      map[renderTarget]struct{} // frames being prepared for upload
	uploads      map[uploadKey]*gpuUpload
	nextKittyID  uint32
	activeID     uint32
	activeKey    uploadKey // view that activeID shows
	paintSeq     int
	paintPending bool
	painted      bool // the alternate screen is up
	halfblock    halfblockCache

	active      *media.Image // displayed image; nil while loading or after an error
	loading     bool
	reloading   bool
	loadErr     string
	vp          viewport.State
	vpPath      string // image that vp describes
	pendingSync *viewport.State

	animPlaying bool
	animFrame   int
	animLoops   int
	animSeq     uint64

	watcher     *sys.Watcher
	ownsWatcher bool
	watching    bool
	listening   bool

	overlay     overlay
	picker      picker
	trashTarget string // path awaiting trash confirmation
	dragging    bool
	dragLastX   int
	dragLastY   int
	statusText  string
	statusSeq   int
}

// NewModel starts a viewer session whose background work is canceled when ctx
// is done, when the user quits, or by [Model.Close].
func NewModel(ctx context.Context, opts Options) Model {
	index := opts.InitialIndex
	if index < 0 || index >= len(opts.Paths) {
		index = 0
	}

	compareIndex := defaultCompareIndex(index, len(opts.Paths))

	// Without a home directory, paths are shown in full instead of starting with ~.
	home, _ := os.UserHomeDir()

	sessionCtx, cancel := context.WithCancel(ctx)

	v := &viewer{
		ctx:              sessionCtx,
		cancel:           cancel,
		paths:            slices.Clone(opts.Paths),
		index:            index,
		compareIndex:     compareIndex,
		compareSet:       opts.StartCompare && compareIndex >= 0,
		marked:           make(map[string]bool),
		transforms:       make(map[string]media.Transform),
		bg:               opts.StartBackground,
		startNative:      opts.StartNative,
		startWatch:       opts.StartWatch,
		protocol:         opts.Protocol,
		protocolFallback: opts.ProtocolFallback,
		framing:          opts.Framing,
		borderless:       opts.StartBorderless,
		cellW:            opts.CellW,
		cellH:            opts.CellH,
		homeDir:          home,
		styles:           defaultStyles(),
		cellDetector:     opts.CellDetector,
		loader:           opts.Loader,
		opener:           opts.Opener,
		clipboardCopy:    opts.ClipboardCopy,
		trasher:          opts.Trasher,
		preloaded:        maps.Clone(opts.Preloaded),
		decoded:          make(map[string]*decodedEntry),
		inFlight:         make(map[string]uint64),
		encoder: frameEncoder{
			framing:        opts.Framing,
			localTransport: opts.LocalTransport,
			shared:         &sharedPixels{paths: make(map[string]struct{})},
		},
		renders: make(map[renderTarget]struct{}),
		uploads: make(map[uploadKey]*gpuUpload),
		watcher: opts.Watcher,
	}
	v.applyDefaults()

	return Model{viewer: v}
}

func (m Model) Init() tea.Cmd {
	return nil
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	// Background work that finishes after the session ended has nothing to update.
	if m.viewer.quitting || m.viewer.ctx.Err() != nil {
		return m, nil
	}

	return m, m.viewer.handle(msg)
}

func (m Model) View() tea.View {
	view := tea.NewView(m.viewer.render())
	view.AltScreen = true
	view.MouseMode = tea.MouseModeCellMotion

	return view
}

// MarkedPaths returns the marked images in gallery order.
func (m Model) MarkedPaths() []string {
	var marked []string

	for _, path := range m.viewer.paths {
		if m.viewer.marked[path] {
			marked = append(marked, path)
		}
	}

	return marked
}

// Close cancels background work and releases the file watcher if the model
// created it, along with shared memory that the terminal has not read. It is
// safe to call multiple times.
func (m Model) Close() {
	m.viewer.cancel()
	m.viewer.closeWatcher()
	m.viewer.encoder.shared.close()
}

func (v *viewer) applyDefaults() {
	if v.protocol == kitty.ProtocolAuto {
		v.protocol = kitty.ProtocolKitty
	}

	if v.loader == nil {
		v.loader = media.Load
	}

	if v.opener == nil {
		v.opener = OpenExternal
	}

	if v.clipboardCopy == nil {
		v.clipboardCopy = sys.CopyImagePNG
	}

	if v.trasher == nil {
		v.trasher = sys.TrashFile
	}
}

func (v *viewer) handle(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		return v.handleResize(msg)
	case tea.KeyPressMsg:
		return v.handleKey(msg)
	case tea.MouseMsg:
		return v.handleMouse(msg)
	case paintImageMsg:
		return v.handlePaint(msg)
	case imageLoadedMsg:
		return v.handleLoaded(msg)
	case frameUploadedMsg:
		return v.handleFrameUploaded(msg)
	case animTickMsg:
		return v.handleAnimTick(msg)
	case fileChangedMsg:
		return v.handleFileChanged(msg)
	case trashResultMsg:
		return v.handleTrashResult(msg)
	default:
		return v.handleStatus(msg)
	}
}

func (v *viewer) handleStatus(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case statusClearMsg:
		if msg.seq == v.statusSeq {
			v.statusText = ""
		}
	case openResultMsg:
		return v.setResultStatus(msg.err, "opened", "open failed: ")
	case copyImageResultMsg:
		return v.setResultStatus(msg.err, "copied image", "copy failed: ")
	}

	return nil
}

func (v *viewer) handleResize(msg tea.WindowSizeMsg) tea.Cmd {
	v.width = msg.Width
	v.height = msg.Height

	if v.cellDetector != nil {
		if cellW, cellH := v.cellDetector(); cellW > 0 && cellH > 0 {
			v.cellW, v.cellH = cellW, cellH
		}
	}

	// Defer image placement one tick so Bubble Tea flushes alt-screen entry
	// and resize clears before Kitty graphics are placed on the canvas.
	paint := v.relayout()
	if v.started {
		return paint
	}

	v.started = true

	return tea.Batch(paint, v.start())
}

func (v *viewer) start() tea.Cmd {
	var cmds []tea.Cmd

	if v.protocolFallback {
		cmds = append(cmds, v.setStatus("half-block mode (no kitty graphics)"))
	}

	if v.startWatch {
		cmds = append(cmds, v.startWatching())
	}

	return tea.Batch(append(cmds, v.showCurrent(nil))...)
}

func (v *viewer) quit() tea.Cmd {
	v.quitting = true
	v.cancel()
	v.closeWatcher()

	if v.protocol == kitty.ProtocolHalfblock {
		return tea.Quit
	}

	return tea.Sequence(tea.Raw(kitty.DeleteAll(v.framing)), tea.Quit)
}

func (v *viewer) setStatus(text string) tea.Cmd {
	v.statusSeq++
	seq := v.statusSeq
	v.statusText = text

	return tea.Tick(statusDuration, func(time.Time) tea.Msg {
		return statusClearMsg{seq: seq}
	})
}

func (v *viewer) setResultStatus(err error, success string, failurePrefix string) tea.Cmd {
	if err != nil {
		return v.setStatus(failurePrefix + err.Error())
	}

	return v.setStatus(success)
}

func (v *viewer) currentPath() string {
	if len(v.paths) == 0 {
		return ""
	}

	return v.paths[v.index]
}

func (v *viewer) anchorPath() string {
	if !v.compareSet || v.compareIndex < 0 || v.compareIndex >= len(v.paths) {
		return ""
	}

	return v.paths[v.compareIndex]
}

// relayout applies the current canvas geometry to the viewport and redraws.
func (v *viewer) relayout() tea.Cmd {
	if v.active != nil {
		v.vp.Resize(v.canvasCols(), v.canvasRows(), v.cellW, v.cellH)
	}

	return v.schedulePaint()
}

func (v *viewer) canvasInset() int {
	if v.borderless {
		return 0
	}

	return frameInset
}

func (v *viewer) canvasCols() int {
	if v.borderless {
		return v.width
	}

	return max(0, v.width-frameMarginX)
}

func (v *viewer) canvasRows() int {
	if !v.borderless {
		return max(0, v.height-frameMarginY)
	}

	// Kitty images cover text, so the prompt needs a row of its own.
	if v.trashTarget != "" {
		return max(0, v.height-1)
	}

	return v.height
}

func defaultCompareIndex(index int, count int) int {
	switch {
	case count < minCompareImages:
		return -1
	case index == 0:
		return 1
	default:
		return index - 1
	}
}
