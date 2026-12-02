package tui

import (
	"fmt"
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
	statusDuration   = 2500 * time.Millisecond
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

	return Model{
		paths:        opts.Paths,
		index:        idx,
		compareIndex: compareIdx,
		compareSet:   opts.StartCompare && compareIdx >= 0,
		startNative:  opts.StartNative,
		passthrough:  opts.Passthrough,
		cellW:        opts.CellW,
		cellH:        opts.CellH,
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
			return m, m.setStatus("Open failed: " + msg.err.Error())
		}

		return m, m.setStatus("Opened externally")

	case tea.MouseWheelMsg:
		if m.showHelp || m.activeID == 0 {
			return m, nil
		}

		switch msg.Button {
		case tea.MouseWheelUp:
			m.vp.ZoomBy(wheelZoomIn, msg.X, msg.Y)
		case tea.MouseWheelDown:
			m.vp.ZoomBy(wheelZoomOut, msg.X, msg.Y)
		default:
			return m, nil
		}

		return m, m.emitCurrentPlacement()

	case tea.MouseClickMsg:
		if m.showHelp || m.activeID == 0 {
			return m, nil
		}

		if msg.Button == tea.MouseLeft && msg.Y < m.canvasRows() {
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

			return m, m.setStatus("Compare anchor: " + filepath.Base(m.paths[m.index]))
		}

	case "space", " ", "b":
		return m.toggleCompare()

	case "y":
		if len(m.paths) > 0 {
			path := m.paths[m.index]

			return m, tea.Batch(
				tea.Raw(kitty.CopyTextOSC52(path, m.passthrough)),
				m.setStatus("Copied path"),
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
		seq.WriteString(kitty.Place(m.activeID, placementID, m.vp.Placement(), m.passthrough))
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

func (m Model) emitCurrentPlacement() tea.Cmd {
	if m.activeID == 0 || m.showHelp {
		return nil
	}

	seq := kitty.Place(m.activeID, placementID, m.vp.Placement(), m.passthrough)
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
	return m.width
}

func (m Model) canvasRows() int {
	return max(0, m.height-1)
}

func (m Model) View() tea.View {
	var body string
	switch {
	case m.width <= 0 || m.height <= 0:
		body = ""
	case m.showHelp:
		body = m.renderHelp() + "\n" + m.renderFooter()
	case m.loadErr != "":
		body = m.renderError() + "\n" + m.renderFooter()
	default:
		canvas := strings.Repeat("\n", m.canvasRows())
		body = canvas + m.renderFooter()
	}

	v := tea.NewView(body)
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion

	return v
}

func (m Model) renderFooter() string {
	barStyle := lipgloss.NewStyle().
		Background(lipgloss.Color("236")).
		Foreground(lipgloss.Color("252")).
		Width(m.width)

	badgeStyle := lipgloss.NewStyle().
		Background(lipgloss.Color("62")).
		Foreground(lipgloss.Color("230")).
		Bold(true).
		Padding(0, 1)

	var leftParts []string
	if len(m.paths) > 0 {
		leftParts = append(leftParts, fmt.Sprintf(" %d/%d", m.index+1, len(m.paths)))
		leftParts = append(leftParts, filepath.Base(m.paths[m.index]))
	}

	if entry, ok := m.cache[m.index]; ok {
		leftParts = append(leftParts, fmt.Sprintf("%dx%d", entry.img.Width, entry.img.Height))
		zoomLabel := fmt.Sprintf("%d%%", m.vp.ZoomPercent())
		if m.vp.Fitted {
			zoomLabel += " fit"
		}
		leftParts = append(leftParts, zoomLabel)
	}

	if m.compareSet && len(m.paths) >= 2 {
		leftParts = append(leftParts, badgeStyle.Render("COMPARE"))
	}

	left := strings.Join(leftParts, "  ")

	right := "wheel/+/-:zoom  drag/hjkl:pan  1:100%  0:fit  [/]:nav  Space:cmp  o:open  y:copy  ?:help "
	if m.statusText != "" {
		right = " " + m.statusText + " "
	}

	avail := m.width - lipgloss.Width(left) - lipgloss.Width(right)
	if avail < 1 {
		return barStyle.Render(left)
	}

	return barStyle.Render(left + strings.Repeat(" ", avail) + right)
}

func (m Model) renderError() string {
	box := lipgloss.NewStyle().
		Foreground(lipgloss.Color("203")).
		Padding(1, 2).
		Render("Failed to load image:\n" + m.loadErr)

	return lipgloss.Place(m.width, m.canvasRows(), lipgloss.Center, lipgloss.Center, box)
}

func (m Model) renderHelp() string {
	lines := []string{
		"kiv — Kitty Image Viewer",
		"",
		"Zoom & Pan",
		"  Mouse wheel / + / -      Zoom in/out (wheel anchors at cursor)",
		"  Left-drag / hjkl / Arrows Pan when zoomed",
		"  Shift + hjkl / Arrows    Fine 1-cell pan",
		"  1                        1:1 native pixel view",
		"  0 / f                    Fit to window",
		"",
		"Gallery & Compare",
		"  [ / ]  or  p / n         Previous / next image",
		"  Left / Right (when fit)  Previous / next image",
		"  Space / b                Toggle before/after (preserves zoom & pan)",
		"  m                        Mark current image as compare anchor",
		"",
		"Actions",
		"  o                        Open externally (xdg-open / open)",
		"  y                        Copy image path to clipboard",
		"  ?                        Toggle this help",
		"  q / Esc                  Quit",
	}

	box := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color("63")).
		Padding(1, 3).
		Render(strings.Join(lines, "\n"))

	return lipgloss.Place(m.width, m.canvasRows(), lipgloss.Center, lipgloss.Center, box)
}
