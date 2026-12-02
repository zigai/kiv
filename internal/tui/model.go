package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/zigai/kiv/internal/kitty"
	"github.com/zigai/kiv/internal/media"
	"github.com/zigai/kiv/internal/viewport"
)

const (
	maxCachedUploads = 6
	placementID      = uint32(1)
	wheelZoomIn      = 1.25
	wheelZoomOut     = 0.8
	keyZoomIn        = 1.25
	keyZoomOut       = 0.8
	panStepCells     = 6.0
	finePanStepCells = 1.0
	statusDuration   = 2200 * time.Millisecond

	frameMarginX = 2 // left border (1) + right border (1)
	frameMarginY = 3 // top border (1) + footer (1) + bottom border (1)
	canvasInsetX = 1 // 0-based col where canvas begins
	canvasInsetY = 1 // 0-based row where canvas begins
)

// Options configures the Bubble Tea viewer session.
type Options struct {
	Paths        []string
	InitialIndex int
	StartNative  bool
	StartCompare bool
	Passthrough  bool
	CellW        int
	CellH        int
	Loader       func(string) (*media.Image, error)
	Opener       func(string) error
}

type cachedImage struct {
	img     *media.Image
	kittyID uint32
	lastUse uint64
}

type (
	statusClearMsg struct{ seq int }
	openResultMsg  struct{ err error }
	paintImageMsg  struct{ seq int }
)

// Model implements tea.Model for the interactive Kitty image viewer.
type Model struct {
	paths        []string
	index        int
	compareIndex int
	compareSet   bool

	startNative bool
	passthrough bool
	cellW       int
	cellH       int
	width       int
	height      int
	homeDir     string
	styles      uiStyles

	loader func(string) (*media.Image, error)
	opener func(string) error

	cache       map[int]*cachedImage
	nextKittyID uint32
	useClock    uint64

	activeID   uint32
	vp         viewport.State
	loadErr    string
	showHelp   bool
	dragging   bool
	dragLastX  int
	dragLastY  int
	statusText string
	statusSeq  int
	paintSeq   int
}

func NewModel(opts Options) Model {
	loader := opts.Loader
	if loader == nil {
		loader = media.Load
	}

	opener := opts.Opener
	if opener == nil {
		opener = OpenExternal
	}

	idx := opts.InitialIndex
	if idx < 0 || idx >= len(opts.Paths) {
		idx = 0
	}

	compareIdx := -1
	if len(opts.Paths) >= 2 {
		if idx == 0 {
			compareIdx = 1
		} else {
			compareIdx = idx - 1
		}
	}

	home, _ := os.UserHomeDir()

	return Model{
		paths:        opts.Paths,
		index:        idx,
		compareIndex: compareIdx,
		compareSet:   opts.StartCompare && compareIdx >= 0,
		startNative:  opts.StartNative,
		passthrough:  opts.Passthrough,
		cellW:        opts.CellW,
		cellH:        opts.CellH,
		homeDir:      home,
		styles:       defaultStyles(),
		loader:       loader,
		opener:       opener,
		cache:        make(map[int]*cachedImage),
	}
}

func (m Model) Init() tea.Cmd {
	return nil
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		if m.activeID != 0 {
			m.vp.Resize(m.canvasCols(), m.canvasRows(), m.cellW, m.cellH)
		}

		// Defer image placement one tick so Bubble Tea flushes alt-screen entry
		// and resize clears before Kitty graphics are placed on the canvas.
		return m, m.schedulePaint()

	case paintImageMsg:
		if msg.seq != m.paintSeq || m.showHelp {
			return m, nil
		}

		if m.activeID == 0 {
			return m, m.showCurrentImage(false, viewport.State{})
		}

		return m, m.emitCurrentPlacement()

	case statusClearMsg:
		if msg.seq == m.statusSeq {
			m.statusText = ""
		}

		return m, nil

	case openResultMsg:
		if msg.err != nil {
			return m, m.setStatus("open failed: " + msg.err.Error())
		}

		return m, m.setStatus("opened")

	case tea.MouseWheelMsg:
		if m.showHelp || m.activeID == 0 {
			return m, nil
		}

		cx := msg.X - canvasInsetX
		cy := msg.Y - canvasInsetY
		if cx < 0 || cy < 0 || cx >= m.canvasCols() || cy >= m.canvasRows() {
			return m, nil
		}

		switch msg.Button {
		case tea.MouseWheelUp:
			m.vp.ZoomBy(wheelZoomIn, cx, cy)
		case tea.MouseWheelDown:
			m.vp.ZoomBy(wheelZoomOut, cx, cy)
		default:
			return m, nil
		}

		return m, m.emitCurrentPlacement()

	case tea.MouseClickMsg:
		if m.showHelp || m.activeID == 0 {
			return m, nil
		}

		cx := msg.X - canvasInsetX
		cy := msg.Y - canvasInsetY
		if msg.Button == tea.MouseLeft && cx >= 0 && cy >= 0 && cx < m.canvasCols() && cy < m.canvasRows() {
			m.dragging = true
			m.dragLastX = msg.X
			m.dragLastY = msg.Y
		}

		return m, nil

	case tea.MouseMotionMsg:
		if !m.dragging || m.showHelp || m.activeID == 0 {
			return m, nil
		}

		dx := msg.X - m.dragLastX
		dy := msg.Y - m.dragLastY
		if dx == 0 && dy == 0 {
			return m, nil
		}

		m.dragLastX = msg.X
		m.dragLastY = msg.Y
		m.vp.PanCells(float64(-dx), float64(-dy))

		return m, m.emitCurrentPlacement()

	case tea.MouseReleaseMsg:
		m.dragging = false

		return m, nil

	case tea.KeyPressMsg:
		return m.handleKey(msg)
	}

	return m, nil
}

func (m Model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := msg.String()

	switch key {
	case "q", "esc", "ctrl+c":
		if m.showHelp && key == "esc" {
			m.showHelp = false

			return m, m.schedulePaint()
		}

		return m, tea.Sequence(tea.Raw(kitty.DeleteAll(m.passthrough)), tea.Quit)

	case "?":
		m.showHelp = !m.showHelp
		if m.showHelp {
			if m.activeID != 0 {
				return m, tea.Raw(kitty.DeletePlacement(m.activeID, placementID, m.passthrough))
			}

			return m, nil
		}

		return m, m.schedulePaint()
	}

	if m.showHelp {
		return m, nil
	}

	switch key {
	case "+", "=", "z":
		if m.activeID != 0 {
			m.vp.ZoomCenter(keyZoomIn)

			return m, m.emitCurrentPlacement()
		}

	case "-", "_":
		if m.activeID != 0 {
			m.vp.ZoomCenter(keyZoomOut)

			return m, m.emitCurrentPlacement()
		}

	case "0", "f":
		if m.activeID != 0 {
			m.vp.Fit()

			return m, m.emitCurrentPlacement()
		}

	case "1":
		if m.activeID != 0 {
			m.vp.SetNative()

			return m, m.emitCurrentPlacement()
		}

	case "left", "h":
		if m.activeID != 0 && m.vp.CanPan() {
			m.vp.PanCells(-panStepCells, 0)

			return m, m.emitCurrentPlacement()
		}

		return m.stepImage(-1)

	case "right", "l":
		if m.activeID != 0 && m.vp.CanPan() {
			m.vp.PanCells(panStepCells, 0)

			return m, m.emitCurrentPlacement()
		}

		return m.stepImage(1)

	case "up", "k":
		if m.activeID != 0 && m.vp.CanPan() {
			m.vp.PanCells(0, -panStepCells)

			return m, m.emitCurrentPlacement()
		}

	case "down", "j":
		if m.activeID != 0 && m.vp.CanPan() {
			m.vp.PanCells(0, panStepCells)

			return m, m.emitCurrentPlacement()
		}

	case "H", "shift+left":
		if m.activeID != 0 && m.vp.CanPan() {
			m.vp.PanCells(-finePanStepCells, 0)

			return m, m.emitCurrentPlacement()
		}

	case "L", "shift+right":
		if m.activeID != 0 && m.vp.CanPan() {
			m.vp.PanCells(finePanStepCells, 0)

			return m, m.emitCurrentPlacement()
		}

	case "K", "shift+up":
		if m.activeID != 0 && m.vp.CanPan() {
			m.vp.PanCells(0, -finePanStepCells)

			return m, m.emitCurrentPlacement()
		}

	case "J", "shift+down":
		if m.activeID != 0 && m.vp.CanPan() {
			m.vp.PanCells(0, finePanStepCells)

			return m, m.emitCurrentPlacement()
		}

	case "]", "n", "pgdown":
		return m.stepImage(1)

	case "[", "p", "pgup":
		return m.stepImage(-1)

	case "m":
		if len(m.paths) >= 2 {
			m.compareIndex = m.index
			m.compareSet = true

			return m, m.setStatus("anchor: " + filepath.Base(m.paths[m.index]))
		}

	case "space", " ", "b":
		return m.toggleCompare()

	case "y":
		if len(m.paths) > 0 {
			path := m.paths[m.index]

			return m, tea.Batch(
				tea.Raw(kitty.CopyTextOSC52(path, m.passthrough)),
				m.setStatus("copied path"),
			)
		}

	case "o":
		if len(m.paths) > 0 {
			path := m.paths[m.index]
			opener := m.opener

			return m, func() tea.Msg {
				return openResultMsg{err: opener(path)}
			}
		}
	}

	return m, nil
}

func (m Model) stepImage(delta int) (tea.Model, tea.Cmd) {
	if len(m.paths) <= 1 {
		return m, nil
	}

	prev := m.index
	next := (m.index + delta) % len(m.paths)
	if next < 0 {
		next += len(m.paths)
	}

	if !m.compareSet {
		m.compareIndex = prev
	}

	m.index = next

	return m, m.showCurrentImage(false, viewport.State{})
}

func (m Model) toggleCompare() (tea.Model, tea.Cmd) {
	if len(m.paths) < 2 {
		return m, nil
	}

	target := m.compareIndex
	if target < 0 || target >= len(m.paths) || target == m.index {
		target = (m.index + 1) % len(m.paths)
	}

	prevVP := m.vp
	m.compareIndex = m.index
	m.compareSet = true
	m.index = target

	return m, m.showCurrentImage(true, prevVP)
}

func (m *Model) showCurrentImage(syncVP bool, prevVP viewport.State) tea.Cmd {
	if len(m.paths) == 0 || m.canvasCols() <= 0 || m.canvasRows() <= 0 {
		return nil
	}

	var seq strings.Builder
	if m.activeID != 0 {
		seq.WriteString(kitty.DeletePlacement(m.activeID, placementID, m.passthrough))
	}

	entry, ok := m.cache[m.index]
	if !ok {
		img, err := m.loader(m.paths[m.index])
		if err != nil {
			m.activeID = 0
			m.loadErr = err.Error()
			if seq.Len() > 0 {
				return tea.Raw(seq.String())
			}

			return nil
		}

		m.nextKittyID++
		entry = &cachedImage{
			img:     img,
			kittyID: m.nextKittyID,
		}
		m.cache[m.index] = entry

		if evicted := m.evictOldestUpload(m.index); evicted != 0 {
			seq.WriteString(kitty.DeleteImage(evicted, m.passthrough))
		}

		seq.WriteString(kitty.UploadPNG(entry.kittyID, img.PNGBytes, m.passthrough))
	}

	m.useClock++
	entry.lastUse = m.useClock
	m.loadErr = ""
	m.activeID = entry.kittyID

	m.vp = viewport.New(entry.img.Width, entry.img.Height, m.canvasCols(), m.canvasRows(), m.cellW, m.cellH)
	switch {
	case syncVP:
		m.vp.SyncFrom(prevVP)
	case m.startNative:
		m.vp.SetNative()
	}

	if !m.showHelp {
		seq.WriteString(kitty.Place(m.activeID, placementID, m.offsetPlacement(), m.passthrough))
	}

	if seq.Len() == 0 {
		return nil
	}

	return tea.Raw(seq.String())
}

func (m *Model) evictOldestUpload(keepIdx int) uint32 {
	if len(m.cache) <= maxCachedUploads {
		return 0
	}

	oldestIdx := -1
	var oldestUse uint64
	for idx, entry := range m.cache {
		if idx == keepIdx || (m.compareSet && idx == m.compareIndex) {
			continue
		}

		if oldestIdx == -1 || entry.lastUse < oldestUse {
			oldestIdx = idx
			oldestUse = entry.lastUse
		}
	}

	if oldestIdx == -1 {
		return 0
	}

	evictedID := m.cache[oldestIdx].kittyID
	delete(m.cache, oldestIdx)

	return evictedID
}

func (m Model) offsetPlacement() viewport.Placement {
	p := m.vp.Placement()
	p.DstCol += canvasInsetX
	p.DstRow += canvasInsetY

	return p
}

func (m Model) emitCurrentPlacement() tea.Cmd {
	if m.activeID == 0 || m.showHelp {
		return nil
	}

	seq := kitty.Place(m.activeID, placementID, m.offsetPlacement(), m.passthrough)
	if seq == "" {
		return nil
	}

	return tea.Raw(seq)
}

func (m *Model) schedulePaint() tea.Cmd {
	m.paintSeq++
	seq := m.paintSeq

	return tea.Tick(20*time.Millisecond, func(time.Time) tea.Msg {
		return paintImageMsg{seq: seq}
	})
}

func (m *Model) setStatus(text string) tea.Cmd {
	m.statusSeq++
	seq := m.statusSeq
	m.statusText = text

	return tea.Tick(statusDuration, func(time.Time) tea.Msg {
		return statusClearMsg{seq: seq}
	})
}

func (m Model) canvasCols() int {
	return max(0, m.width-frameMarginX)
}

func (m Model) canvasRows() int {
	return max(0, m.height-frameMarginY)
}

func (m Model) View() tea.View {
	var body string
	if m.width >= 6 && m.height >= 4 {
		canvasW := m.canvasCols()
		canvasH := m.canvasRows()

		var canvasLines []string
		switch {
		case m.showHelp:
			canvasLines = m.renderHelpLines(canvasW, canvasH)
		case m.loadErr != "":
			canvasLines = m.renderErrorLines(canvasW, canvasH)
		default:
			canvasLines = make([]string, canvasH)
		}

		footerW := max(canvasW-2, 1)
		body = m.styles.renderFrame(m.width, canvasLines, m.renderFooter(footerW))
	}

	v := tea.NewView(body)
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion

	return v
}

func (m Model) renderFooter(width int) string {
	var rightParts []string
	if m.showHelp {
		rightParts = append(rightParts, m.styles.pill.Render(" HELP "))
	} else {
		if m.compareSet && len(m.paths) >= 2 {
			rightParts = append(rightParts, m.styles.pill.Render(" CMP "))
		}
		if len(m.paths) > 1 {
			rightParts = append(rightParts, m.styles.dim.Render(fmt.Sprintf("%d/%d", m.index+1, len(m.paths))))
		}
		if entry, ok := m.cache[m.index]; ok {
			rightParts = append(rightParts, m.styles.muted.Render(fmt.Sprintf("%d×%d", entry.img.Width, entry.img.Height)))
			zoomStr := fmt.Sprintf("%d%%", m.vp.ZoomPercent())
			if m.vp.Fitted {
				rightParts = append(rightParts, m.styles.dim.Render(zoomStr))
			} else {
				rightParts = append(rightParts, m.styles.bright.Render(zoomStr))
			}
		}
	}

	right := strings.Join(rightParts, "  ")
	rightW := lipgloss.Width(right)
	if rightW >= width {
		return right
	}

	leftBudget := max(width-rightW-2, 0)
	var left string

	switch {
	case m.statusText != "":
		left = m.styles.bright.Render(truncateRight(m.statusText, leftBudget))
	case len(m.paths) > 0:
		full := compactPath(m.paths[m.index], m.homeDir)
		trimmed := truncateLeft(full, leftBudget)
		// Highlight basename in bright white, keep parent path subtle gray.
		if slash := strings.LastIndex(trimmed, "/"); slash >= 0 {
			left = m.styles.dim.Render(trimmed[:slash+1]) + m.styles.bright.Render(trimmed[slash+1:])
		} else {
			left = m.styles.bright.Render(trimmed)
		}
	}

	leftW := lipgloss.Width(left)
	gap := max(width-leftW-rightW, 1)

	return left + strings.Repeat(" ", gap) + right
}

func (m Model) renderErrorLines(width, height int) []string {
	lines := make([]string, height)
	if height == 0 {
		return lines
	}

	msg := m.styles.bright.Render("load failed: ") + m.styles.muted.Render(truncateRight(m.loadErr, max(width-16, 1)))
	lines[height/2] = centerLine(msg, width)

	return lines
}

func (m Model) renderHelpLines(width, height int) []string {
	type binding struct {
		key  string
		desc string
	}
	type section struct {
		title string
		items []binding
	}

	sections := []section{
		{
			title: "Zoom & Pan",
			items: []binding{
				{"wheel / + / -", "Zoom in/out (wheel at cursor)"},
				{"drag / hjkl / arrows", "Pan zoomed image"},
				{"Shift + hjkl / arrows", "Fine 1-cell pan"},
				{"1", "1:1 native pixels"},
				{"0 / f", "Fit to window"},
			},
		},
		{
			title: "Gallery & Compare",
			items: []binding{
				{"[ / ]  or  p / n", "Previous / next image"},
				{"space / b", "Toggle compare (keeps zoom & pan)"},
				{"m", "Mark compare anchor"},
			},
		},
		{
			title: "Actions",
			items: []binding{
				{"o", "Open externally"},
				{"y", "Copy image path"},
				{"?", "Toggle help"},
				{"q / esc", "Close"},
			},
		},
	}

	const keyColW = 24
	var rows []string
	for si, sec := range sections {
		if si > 0 {
			rows = append(rows, "")
		}
		rows = append(rows, m.styles.bright.Bold(true).Render(sec.title))
		for _, item := range sec.items {
			k := padToWidth(m.styles.helpKey.Render(item.key), keyColW)
			d := m.styles.muted.Render(item.desc)
			rows = append(rows, "  "+k+d)
		}
	}

	out := make([]string, height)
	startRow := max((height-len(rows))/2, 0)
	blockW := 0
	for _, r := range rows {
		blockW = max(blockW, lipgloss.Width(r))
	}

	leftPad := ""
	if pad := (width - blockW) / 2; pad > 0 {
		leftPad = strings.Repeat(" ", pad)
	}

	for i, r := range rows {
		rowIdx := startRow + i
		if rowIdx >= height {
			break
		}
		out[rowIdx] = leftPad + r
	}

	return out
}

func centerLine(line string, width int) string {
	w := lipgloss.Width(line)
	if w >= width {
		return line
	}

	return strings.Repeat(" ", (width-w)/2) + line
}
