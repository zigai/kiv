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

	resizer := newTmuxPopupResizer("%9", run)
	resizer(t.Context(), 1570, 2276, false)

	wantW, wantH, err := fitPopupSize("160x60:10x20", 1570, 2276, popupChromeCols, popupChromeRows)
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

func TestTmuxPopupResizerSkipsNoOpsAndNonModalPanes(t *testing.T) {
	t.Run("same size skips resize", func(t *testing.T) {
		wantW, wantH, err := fitPopupSize("160x60:10x20", 1600, 800, 0, 0)
		if err != nil {
			t.Fatalf("fitPopupSize: %v", err)
		}

		var calls int

		resizer := newTmuxPopupResizer(
			"%9",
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
		resizer(t.Context(), 1600, 800, true)

		if calls != 1 {
			t.Fatalf("calls = %d, want 1 (query only)", calls)
		}
	})

	t.Run("non-modal pane skips resize", func(t *testing.T) {
		var calls int

		resizer := newTmuxPopupResizer("%9", func(_ context.Context, _ ...string) ([]byte, error) {
			calls++

			return []byte("0 160x60:10x20 80x24\n"), nil
		})
		resizer(t.Context(), 1570, 2276, false)

		if calls != 1 {
			t.Fatalf("calls = %d, want 1 (query only)", calls)
		}
	})

	t.Run("canceled context skips resize", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		var calls int

		resizer := newTmuxPopupResizer("%9", func(_ context.Context, _ ...string) ([]byte, error) {
			calls++

			return []byte("1 160x60:10x20 80x24\n"), nil
		})
		resizer(ctx, 1570, 2276, false)

		if calls != 0 {
			t.Fatalf("calls = %d, want 0", calls)
		}
	})
}
