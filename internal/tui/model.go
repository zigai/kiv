package tui

import (
	"context"
	"maps"
	"os"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/zigai/kiv/internal/config"
	"github.com/zigai/kiv/internal/keymap"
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
	overlayMenu
)

// Options configures the Bubble Tea viewer session.
//
//exhaustruct:optional
type Options struct {
	Paths              []string
	InitialIndex       int
	Preloaded          map[string]*media.Image // images that are never loaded from disk
	StartNative        bool
	StartCompare       bool
	StartBorderless    bool
	StartWatch         bool
	StartBackground    media.Background
	Keys               *config.KeysConfig
	Theme              *config.ThemeConfig
	ZoomStep           float64
	PanStep            float64
	FinePanStep        float64
	NoAutoplay         bool
	NoConfirmTrash     bool
	Protocol           kitty.Protocol // ProtocolAuto selects ProtocolKitty
	ProtocolFallback   bool           // detection found no Kitty graphics support
	Framing            kitty.Framing
	LocalTransport     bool  // the terminal can read local files directly
	SHMTransport       bool  // the terminal can read shared memory objects
	MaxUploadDimension int   // cap uploaded width and height in pixels; 0 uses kitty.MaxImageDimension
	MaxUploadBytes     int64 // cap uploaded image pixel/PNG budget when > 0 (e.g. tmux image-size-limit)
	CellW              int
	CellH              int
	CellDetector       func() (int, int)
	Loader             func(context.Context, string) (*media.Image, error)
	Opener             func(context.Context, string) error
	ClipboardCopy      func(context.Context, []byte) error
	Trasher            func(context.Context, string) error
	ResizePopup        func(ctx context.Context, imgW int, imgH int, zoom float64, borderless bool)
	Watcher            *sys.Watcher // created on demand when nil; a given watcher is not closed

	// Discover orders the images of a directory opened from the footer, and
	// ListDir lists one; media.ListDirectory is used when it is nil.
	Discover media.DiscoverOptions
	ListDir  func(context.Context, string, media.DiscoverOptions) (media.DirectoryListing, error)

	// Width and Height are the terminal size in cells. When both are set, the
	// session starts without waiting for the first tea.WindowSizeMsg.
	Width  int
	Height int

	// WriteRaw writes escape sequences to the terminal at once, serialized with
	// the program's output. Without it, they go through tea.Raw and images wait
	// for a timer to be placed. With it, no image is placed before the program
	// sends AltScreenEnteredMsg, and later ones wait for FrameFlushedMsg.
	WriteRaw func(string)

	// QuitFast ends the program in place of tea.Quit. The session writes its
	// cleanup with WriteRaw first, so set both or neither.
	QuitFast func()

	// InitialLoad delivers the image at InitialIndex from a load that is
	// already running, which the session uses instead of loading it again.
	InitialLoad <-chan LoadResult

	// SiblingsLoad delivers the gallery of a single image in Paths. The gallery
	// replaces Paths if it holds that image. A closed channel leaves Paths alone.
	SiblingsLoad <-chan []string
}

// LoadResult is the outcome of loading an image.
//
//exhaustruct:optional
type LoadResult struct {
	Image *media.Image
	Err   error
}

// AltScreenEnteredMsg reports that the program has written the switch to the
// alternate screen, along with the first frame drawn on it, to the terminal.
type AltScreenEnteredMsg struct{}

// FrameFlushedMsg reports that the program has written the frame that View
// last returned to the terminal. Send it while [Model.NeedsPaint] reports true.
type FrameFlushedMsg struct{}

// Model implements tea.Model for the interactive image viewer. Copies share the
// same session state.
type Model struct {
	viewer *viewer
}

type overlay int

type (
	statusClearMsg struct{ seq int }
	openResultMsg  struct {
		err  error
		quit bool
	}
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

	paths       []string
	index       int
	anchorIndex int
	anchorSet   bool
	marked      map[string]bool
	markedOrder []string
	transforms  map[string]media.Transform
	bg          media.Background

	startNative      bool
	startWatch       bool
	startCompare     bool
	started          bool
	awaitSizeEcho    bool // the program has yet to report the size the session started with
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
	theme            config.ThemeConfig
	zoomStep         float64
	panStep          float64
	finePanStep      float64
	autoplay         bool
	confirmTrash     bool

	cellDetector  func() (int, int)
	loader        func(context.Context, string) (*media.Image, error)
	opener        func(context.Context, string) error
	clipboardCopy func(context.Context, []byte) error
	trasher       func(context.Context, string) error
	resizePopup   func(context.Context, int, int, float64, bool)
	listDir       func(context.Context, string, media.DiscoverOptions) (media.DirectoryListing, error)
	discover      media.DiscoverOptions
	resizeCancel  context.CancelFunc
	writeRaw      func(string)
	quitFast      func()

	initialLoad  <-chan LoadResult
	initialPath  string
	siblingsLoad <-chan []string

	preloaded   map[string]*media.Image
	decoded     map[string]*decodedEntry
	inFlight    map[string]uint64 // newest load request per path; older results are stale
	loadSeq     uint64
	activeLoads int
	prefetches  int
	useClock    uint64

	encoder      frameEncoder
	encodes      map[encodeTarget]struct{} // frames being prepared for upload
	uploads      map[uploadKey]*gpuUpload
	nextKittyID  uint32
	activeID     uint32
	activeKey    uploadKey // view that activeID shows
	activeW      int       // pixel dimensions of activeID as uploaded
	activeH      int
	placedCount  uint32
	paintSeq     int
	paintPending bool
	painted      bool // the alternate screen is up
	altReported  bool // painted waits for AltScreenEnteredMsg instead of a paint
	halfblock    halfblockCache

	active         *media.Image // displayed image; nil while loading or after an error
	loading        bool
	loadingVisible bool // the load took long enough to show that it is running
	loadingSeq     int
	hasCanvasText  bool // the canvas showed text that an image must not be placed over
	reloading      bool
	loadErr        string
	vp             viewport.State
	vpPath         string // image that vp describes
	pendingSync    *viewport.State

	animPlaying bool
	animFrame   int
	animLoops   int
	animSeq     uint64

	watcher     *sys.Watcher
	ownsWatcher bool
	watching    bool
	listening   bool

	overlay             overlay
	picker              picker
	keys                *keymap.Keymap
	matcher             *keymap.Matcher
	overlayScroll       int
	helpShowUnbound     bool
	helpShowActionNames bool
	helpScopeLines      []int
	prevIndex           int
	suppressOutput      bool
	trashTarget         string // path awaiting trash confirmation
	dragging            bool
	dragLastX           int
	dragLastY           int
	menu                anchoredMenu
	hoverHit            footerHit
	scrubKind           footerHitKind
	scrubLastX          int
	scrubMoved          bool
	scrubAnchorX        int
	lastCanvasClickAt   time.Time
	lastCanvasClickX    int
	lastCanvasClickY    int
	pickerHoverRow      int
	statusText          string
	statusSeq           int
}

func (o overlay) hidesImage() bool {
	return o == overlayHelp || o == overlayPicker
}

// NewModel starts a viewer session whose background work is canceled when ctx
// is done, when the user quits, or by [Model.Close].
func NewModel(ctx context.Context, opts Options) Model {
	index := opts.InitialIndex
	if index < 0 || index >= len(opts.Paths) {
		index = 0
	}

	anchorIndex := defaultAnchorIndex(index, len(opts.Paths))

	// Without a home directory, paths are shown in full instead of starting with ~.
	home, _ := os.UserHomeDir()

	sessionCtx, cancel := context.WithCancel(ctx)

	keys := compileKeys(opts.Keys)

	theme := config.DefaultTheme()
	if opts.Theme != nil {
		theme = *opts.Theme
	}

	zoomStep := opts.ZoomStep
	if zoomStep <= 1.0 {
		zoomStep = defaultZoomStep
	}

	maxUploadDimension := opts.MaxUploadDimension
	if maxUploadDimension <= 0 {
		maxUploadDimension = kitty.MaxImageDimension
	}

	v := &viewer{
		ctx:              sessionCtx,
		cancel:           cancel,
		paths:            slices.Clone(opts.Paths),
		index:            index,
		anchorIndex:      anchorIndex,
		anchorSet:        opts.StartCompare && anchorIndex >= 0,
		marked:           make(map[string]bool),
		transforms:       make(map[string]media.Transform),
		bg:               opts.StartBackground,
		startNative:      opts.StartNative,
		startWatch:       opts.StartWatch,
		startCompare:     opts.StartCompare,
		protocol:         opts.Protocol,
		protocolFallback: opts.ProtocolFallback,
		framing:          opts.Framing,
		borderless:       opts.StartBorderless,
		cellW:            opts.CellW,
		cellH:            opts.CellH,
		homeDir:          home,
		theme:            theme,
		styles:           buildStyles(theme),
		zoomStep:         zoomStep,
		panStep:          positiveOr(opts.PanStep, defaultPanStep),
		finePanStep:      positiveOr(opts.FinePanStep, defaultFinePanStep),
		autoplay:         !opts.NoAutoplay,
		confirmTrash:     !opts.NoConfirmTrash,
		cellDetector:     opts.CellDetector,
		loader:           opts.Loader,
		opener:           opts.Opener,
		clipboardCopy:    opts.ClipboardCopy,
		trasher:          opts.Trasher,
		resizePopup:      opts.ResizePopup,
		listDir:          opts.ListDir,
		discover:         opts.Discover,
		writeRaw:         opts.WriteRaw,
		altReported:      opts.WriteRaw != nil,
		quitFast:         opts.QuitFast,
		siblingsLoad:     opts.SiblingsLoad,
		preloaded:        maps.Clone(opts.Preloaded),
		decoded:          make(map[string]*decodedEntry),
		inFlight:         make(map[string]uint64),
		encoder: frameEncoder{
			framing:            opts.Framing,
			localTransport:     opts.LocalTransport,
			shmTransport:       opts.SHMTransport,
			maxUploadDimension: maxUploadDimension,
			maxUploadBytes:     opts.MaxUploadBytes,
			shared:             &sharedPixels{paths: make(map[string]struct{})},
		},
		encodes:        make(map[encodeTarget]struct{}),
		uploads:        make(map[uploadKey]*gpuUpload),
		watcher:        opts.Watcher,
		keys:           keys,
		matcher:        keymap.NewMatcher(keys),
		prevIndex:      -1,
		pickerHoverRow: -1,
	}
	v.applyDefaults()

	if opts.Width > 0 && opts.Height > 0 {
		v.width, v.height = opts.Width, opts.Height
		v.started = true
		v.awaitSizeEcho = true
	}

	if opts.InitialLoad != nil {
		v.initialLoad = opts.InitialLoad
		v.initialPath = v.currentPath()

		// Half-block views decode pixels before display, which must not happen
		// on the UI goroutine, so startLoad receives their image instead.
		if v.protocol != kitty.ProtocolHalfblock {
			v.adoptFinishedLoad()
		}
	}

	return Model{viewer: v}
}

func (m Model) Init() tea.Cmd {
	v := m.viewer
	cmds := []tea.Cmd{v.waitForSiblings()}

	if v.started {
		cmds = append(cmds, v.schedulePaint(), v.start())
	}

	return tea.Batch(cmds...)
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
	view.MouseMode = tea.MouseModeAllMotion

	return view
}

// MarkedPaths returns the marked images of the gallery in gallery order,
// followed by those marked in other directories in the order they were marked.
func (m Model) MarkedPaths() []string {
	v := m.viewer
	if v.suppressOutput {
		return nil
	}

	var marked []string

	listed := make(map[string]bool, len(v.paths))

	for _, path := range v.paths {
		listed[path] = true

		if v.marked[path] {
			marked = append(marked, path)
		}
	}

	for _, path := range v.markedOrder {
		if v.marked[path] && !listed[path] {
			marked = append(marked, path)
		}
	}

	return marked
}

// NeedsPaint reports whether an image waits for [FrameFlushedMsg], which only
// happens when [Options.WriteRaw] is set.
func (m Model) NeedsPaint() bool {
	return m.viewer.writeRaw != nil && m.viewer.paintPending
}

// Quitting reports whether the user ended the session.
func (m Model) Quitting() bool {
	return m.viewer.quitting
}

// Close cancels background work and releases the file watcher if the model
// created it, along with shared memory that the terminal has not read. It is
// safe to call multiple times.
func (m Model) Close() {
	m.viewer.cancel()
	m.viewer.closeWatcher()
	m.viewer.encoder.shared.close()
	m.viewer.closeDecodedImages()
}

func compileKeys(cfg *config.KeysConfig) *keymap.Keymap {
	if cfg == nil {
		return keymap.Default()
	}

	km, err := cfg.Compile()
	if err != nil {
		panic("invalid keys config: " + err.Error())
	}

	return km
}

func positiveOr(value float64, fallback float64) float64 {
	if value <= 0 {
		return fallback
	}

	return value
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

	if v.listDir == nil {
		v.listDir = media.ListDirectory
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
	default:
		return v.handleRender(msg)
	}
}

func (v *viewer) handleRender(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case AltScreenEnteredMsg:
		return v.handleAltScreenEntered()
	case paintImageMsg:
		return v.handlePaint(msg)
	case FrameFlushedMsg:
		return v.handleFrameFlushed()
	default:
		return v.handleAsync(msg)
	}
}

func (v *viewer) handleAsync(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case imageLoadedMsg:
		return v.handleLoaded(msg)
	case showLoadingMsg:
		return v.handleShowLoading(msg)
	case siblingsLoadedMsg:
		return v.handleSiblingsLoaded(msg)
	case frameEncodedMsg:
		return v.handleFrameEncoded(msg)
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
		if msg.err == nil && msg.quit {
			return v.quit()
		}

		return v.setResultStatus(msg.err, "opened", "open failed: ")
	case copyImageResultMsg:
		return v.setResultStatus(msg.err, "copied image", "copy failed: ")
	}

	return nil
}

func (v *viewer) handleResize(msg tea.WindowSizeMsg) tea.Cmd {
	if v.awaitSizeEcho {
		v.awaitSizeEcho = false

		if msg.Width == v.width && msg.Height == v.height {
			return nil
		}
	}

	v.width = msg.Width
	v.height = msg.Height

	if v.cellDetector != nil {
		if cellW, cellH := v.cellDetector(); cellW > 0 && cellH > 0 {
			v.cellW, v.cellH = cellW, cellH
		}
	}

	// Defer image placement until the program has flushed the resized frame, so
	// its text does not cover Kitty graphics placed on the canvas.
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

	// Kitty keeps the images of each screen apart, and only the alternate screen
	// holds this session's. With WriteRaw, they are gone before QuitFast leaves it.
	var cleanup tea.Cmd
	if v.protocol != kitty.ProtocolHalfblock && v.painted {
		cleanup = v.emit(kitty.DeleteAll(v.framing))
	}

	if v.quitFast == nil {
		return tea.Sequence(cleanup, tea.Quit)
	}

	v.quitFast()

	return cleanup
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
	if !v.anchorSet || v.anchorIndex < 0 || v.anchorIndex >= len(v.paths) {
		return ""
	}

	return v.paths[v.anchorIndex]
}

func (v *viewer) requestPopupResize(imgW int, imgH int) tea.Cmd {
	if v.resizePopup == nil || imgW <= 0 || imgH <= 0 {
		return nil
	}

	if v.resizeCancel != nil {
		v.resizeCancel()
	}

	ctx, cancel := context.WithCancel(v.ctx)
	v.resizeCancel = cancel

	resize := v.resizePopup
	borderless := v.borderless

	// Fit modes derive their scale from the canvas, so only a manual zoom sizes the popup.
	var zoom float64
	if v.vp.FitMode == viewport.FitNone {
		zoom = v.vp.Scale
	}

	return func() tea.Msg {
		defer cancel()

		resize(ctx, imgW, imgH, zoom, borderless)

		return nil
	}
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

func defaultAnchorIndex(index int, count int) int {
	switch {
	case count < minCompareImages:
		return -1
	case index == 0:
		return 1
	default:
		return index - 1
	}
}
