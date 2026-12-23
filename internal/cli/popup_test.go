package cli

import (
	"context"
	"slices"
	"strconv"
	"testing"
)

func TestTmuxPopupResizerAdaptsAndCenters(t *testing.T) {
	var calls [][]string

	run := func(_ context.Context, args ...string) ([]byte, error) {
		calls = append(calls, slices.Clone(args))
		if len(args) > 0 && args[0] == "display-message" {
			return []byte("1 160x60:10x20 144x22\n"), nil
		}

		return nil, nil
	}

	resizer := newTmuxPopupResizer("%9", 90, run)
	resizer(t.Context(), 1570, 2276, 0, false)

	wantW, wantH, err := fitPopupSize(
		"160x60:10x20",
		1570,
		2276,
		0,
		0,
		popupChromeCols,
		popupChromeRows,
	)
	if err != nil {
		t.Fatalf("fitPopupSize: %v", err)
	}

	if len(calls) != 2 {
		t.Fatalf("calls = %d, want 2: %v", len(calls), calls)
	}

	wantResize := []string{
		"resize-pane", "-t", "%9",
		"-x", strconv.Itoa(wantW),
		"-y", strconv.Itoa(wantH),
		";",
		"move-pane", "-t", "%9", "-P", "center",
	}
	if !slices.Equal(calls[1], wantResize) {
		t.Fatalf("resize args = %v, want %v", calls[1], wantResize)
	}
}

func TestFitPopupSizeFollowsZoom(t *testing.T) {
	// A wide strip in a 200x60 terminal of 10x20 cells: popups cap at 180x54.
	for name, tc := range map[string]struct {
		zoom         float64
		zoomHeight   int
		wantW, wantH int
	}{
		"fitted":                     {zoom: 0, wantW: 180, wantH: 12},
		"zoomed out keeps fit size":  {zoom: 0.1, wantW: 180, wantH: 12},
		"zoomed in jumps to the cap": {zoom: 2, zoomHeight: 90, wantW: 180, wantH: 54},
		"further zoom stays there":   {zoom: 12, zoomHeight: 90, wantW: 180, wantH: 54},
		"configured zoomed height":   {zoom: 2, zoomHeight: 50, wantW: 180, wantH: 30},
		"never shorter than fitted":  {zoom: 2, zoomHeight: 1, wantW: 180, wantH: 12},
		"full height stays capped":   {zoom: 2, zoomHeight: 100, wantW: 180, wantH: 54},
		"over full height is capped": {zoom: 2, zoomHeight: 120, wantW: 180, wantH: 54},
	} {
		w, h, err := fitPopupSize("200x60:10x20", 2000, 200, tc.zoom, tc.zoomHeight, 0, 3)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}

		if w != tc.wantW || h != tc.wantH {
			t.Errorf("%s = %dx%d, want %dx%d", name, w, h, tc.wantW, tc.wantH)
		}
	}
}

func TestTmuxPopupResizerSkipsNoOpsAndNonModalPanes(t *testing.T) {
	t.Run("same size skips resize", func(t *testing.T) {
		wantW, wantH, err := fitPopupSize("160x60:10x20", 1600, 800, 0, 0, 0, 0)
		if err != nil {
			t.Fatalf("fitPopupSize: %v", err)
		}

		var calls int

		resizer := newTmuxPopupResizer(
			"%9",
			90,
			func(_ context.Context, args ...string) ([]byte, error) {
				calls++

				if args[0] == "display-message" {
					return []byte(
						"1 160x60:10x20 " + strconv.Itoa(wantW) + "x" + strconv.Itoa(wantH) + "\n",
					), nil
				}

				return nil, nil
			},
		)
		resizer(t.Context(), 1600, 800, 0, true)

		if calls != 1 {
			t.Fatalf("calls = %d, want 1 (query only)", calls)
		}
	})

	t.Run("non-modal pane skips resize", func(t *testing.T) {
		var calls int

		resizer := newTmuxPopupResizer(
			"%9",
			90,
			func(_ context.Context, _ ...string) ([]byte, error) {
				calls++

				return []byte("0 160x60:10x20 80x24\n"), nil
			},
		)
		resizer(t.Context(), 1570, 2276, 0, false)

		if calls != 1 {
			t.Fatalf("calls = %d, want 1 (query only)", calls)
		}
	})

	t.Run("canceled context skips resize", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		var calls int

		resizer := newTmuxPopupResizer(
			"%9",
			90,
			func(_ context.Context, _ ...string) ([]byte, error) {
				calls++

				return []byte("1 160x60:10x20 80x24\n"), nil
			},
		)
		resizer(ctx, 1570, 2276, 0, false)

		if calls != 0 {
			t.Fatalf("calls = %d, want 0", calls)
		}
	})
}
