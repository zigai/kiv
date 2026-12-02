package tui_test

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/zigai/kiv/internal/media"
	"github.com/zigai/kiv/internal/tui"
)

func fakeLoader(dims map[string][2]int) func(string) (*media.Image, error) {
	return func(path string) (*media.Image, error) {
		d := dims[path]

		return &media.Image{
			Path:     path,
			Width:    d[0],
			Height:   d[1],
			Format:   "PNG",
			PNGBytes: []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a},
		}, nil
	}
}

func collectRaw(cmd tea.Cmd) string {
	if cmd == nil {
		return ""
	}

	msg := cmd()
	switch m := msg.(type) {
	case tea.RawMsg:
		if s, ok := m.Msg.(string); ok {
			return s
		}
	case tea.BatchMsg:
		var b strings.Builder
		for _, sub := range m {
			b.WriteString(collectRaw(sub))
		}

		return b.String()
	}

	return ""
}

func step(m tea.Model, msg tea.Msg) (tea.Model, string) {
	model, cmd := m.Update(msg)
	var b strings.Builder

	for cmd != nil {
		res := cmd()
		switch r := res.(type) {
		case tea.RawMsg:
			if s, ok := r.Msg.(string); ok {
				b.WriteString(s)
			}

			cmd = nil
		case tea.BatchMsg:
			for _, sub := range r {
				b.WriteString(collectRaw(sub))
			}

			cmd = nil
		default:
			model, cmd = model.Update(res)
		}
	}

	return model, b.String()
}

func TestSingleUploadCachedAcrossZoomPanAndCompare(t *testing.T) {
	paths := []string{"/tmp/before.png", "/tmp/after.png"}
	m := tui.NewModel(tui.Options{
		Paths: paths,
		CellW: 10,
		CellH: 20,
		Loader: fakeLoader(map[string][2]int{
			paths[0]: {1600, 900},
			paths[1]: {1600, 900},
		}),
	})

	// Initial WindowSizeMsg uploads image 1 once and places it after paint tick.
	model, raw := step(m, tea.WindowSizeMsg{Width: 100, Height: 40})
	if strings.Count(raw, "a=t,f=100,i=1") != 1 || strings.Count(raw, "a=p,i=1,p=1") != 1 {
		t.Fatalf("expected 1 upload + 1 placement on init, got %q", raw)
	}

	// Zooming with mouse wheel emits only a=p (zero re-upload).
	model, raw = step(model, tea.MouseWheelMsg{Button: tea.MouseWheelUp, X: 60, Y: 15})
	if strings.Contains(raw, "a=t") || !strings.Contains(raw, "a=p,i=1,p=1") {
		t.Fatalf("expected crop-only a=p on wheel zoom, got %q", raw)
	}

	// Dragging pans without re-uploading.
	model, _ = step(model, tea.MouseClickMsg{Button: tea.MouseLeft, X: 50, Y: 20})
	model, raw = step(model, tea.MouseMotionMsg{X: 40, Y: 15})
	if strings.Contains(raw, "a=t") || !strings.Contains(raw, "a=p,i=1,p=1") {
		t.Fatalf("expected crop-only a=p on drag pan, got %q", raw)
	}

	model, _ = step(model, tea.MouseReleaseMsg{Button: tea.MouseLeft, X: 40, Y: 15})

	// Space toggles to after.png (uploads image 2 once) and preserves zoomed state.
	model, raw = step(model, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	if !strings.Contains(raw, "a=t,f=100,i=2") || !strings.Contains(raw, "a=p,i=2,p=1") {
		t.Fatalf("expected upload+place of image 2 on compare, got %q", raw)
	}

	// Toggling back to before.png reuses cached image 1 with ZERO re-upload.
	model, raw = step(model, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	if strings.Contains(raw, "a=t") || !strings.Contains(raw, "a=p,i=1,p=1") {
		t.Fatalf("expected cached placement of image 1 on toggle back, got %q", raw)
	}

	// Footer still reflects zoomed state (> fit), not reset to fit.
	view := model.View().Content
	if strings.Contains(view, " fit") {
		t.Fatalf("expected compare toggle to preserve zoom instead of resetting to fit: %q", view)
	}
}

func TestHelpOverlayHidesAndRestoresPlacement(t *testing.T) {
	paths := []string{"/tmp/one.png"}
	m := tui.NewModel(tui.Options{
		Paths: paths,
		CellW: 10,
		CellH: 20,
		Loader: fakeLoader(map[string][2]int{
			paths[0]: {800, 600},
		}),
	})

	model, _ := step(m, tea.WindowSizeMsg{Width: 80, Height: 30})
	model, raw := step(model, tea.KeyPressMsg{Code: '?', Text: "?"})
	if !strings.Contains(raw, "a=d,d=i,i=1,p=1") {
		t.Fatalf("expected placement delete when opening help, got %q", raw)
	}

	_, raw = step(model, tea.KeyPressMsg{Code: tea.KeyEscape})
	if !strings.Contains(raw, "a=p,i=1,p=1") {
		t.Fatalf("expected placement restore when closing help with Esc, got %q", raw)
	}
}

func TestGalleryLRUEvictsOldestGPUImage(t *testing.T) {
	paths := []string{"0.png", "1.png", "2.png", "3.png", "4.png", "5.png", "6.png"}
	dims := make(map[string][2]int, len(paths))
	for _, p := range paths {
		dims[p] = [2]int{200, 200}
	}

	m := tui.NewModel(tui.Options{
		Paths:  paths,
		CellW:  10,
		CellH:  20,
		Loader: fakeLoader(dims),
	})

	model, _ := step(m, tea.WindowSizeMsg{Width: 80, Height: 30})
	var sawEvict bool
	for range 6 {
		var raw string
		model, raw = step(model, tea.KeyPressMsg{Code: ']', Text: "]"})
		if strings.Contains(raw, "a=d,d=I,i=1") {
			sawEvict = true
		}
	}

	if !sawEvict {
		t.Fatal("expected 7th image upload to evict oldest cached GPU image id=1")
	}
}
