package viewport_test

import (
	"math"
	"testing"

	"github.com/zigai/kiv/internal/viewport"
)

func TestFitLandscapeInNonSquareCells(t *testing.T) {
	// 1920x1080 image in 100x40 canvas with 10x20 cells (1000x800 px canvas).
	vp := viewport.New(1920, 1080, 100, 40, 10, 20)
	p := vp.Placement()

	if p.SrcX != 0 || p.SrcY != 0 || p.SrcW != 1920 || p.SrcH != 1080 {
		t.Fatalf(
			"fit crop = (%d,%d,%d,%d), want full image (0,0,1920,1080)",
			p.SrcX,
			p.SrcY,
			p.SrcW,
			p.SrcH,
		)
	}

	if p.DstCols != 100 {
		t.Fatalf("dstCols = %d, want 100 (width-limited)", p.DstCols)
	}

	// 1000 / (1920/1080) = 562.5 px -> ~28 rows at 20px/row, centered vertically.
	if p.DstRows < 27 || p.DstRows > 29 {
		t.Fatalf("dstRows = %d, want ~28", p.DstRows)
	}

	if p.DstRow != (40-p.DstRows)/2 || p.DstCol != 0 {
		t.Fatalf(
			"unexpected centering col=%d row=%d for %dx%d",
			p.DstCol,
			p.DstRow,
			p.DstCols,
			p.DstRows,
		)
	}
}

func TestZoomByPinsCursorPixel(t *testing.T) {
	vp := viewport.New(2000, 1000, 100, 50, 10, 20)
	cursorCol, cursorRow := 75, 15

	canvasPxW := float64(vp.CanvasCols * vp.CellW)
	canvasPxH := float64(vp.CanvasRows * vp.CellH)
	dxDisp := (float64(cursorCol)+0.5)*float64(vp.CellW) - canvasPxW/2.0
	dyDisp := (float64(cursorRow)+0.5)*float64(vp.CellH) - canvasPxH/2.0

	// First zoom into the center so panning is active and unconstrained by edges.
	vp.ZoomCenter(3.0)
	beforeX := vp.CenterX + dxDisp/vp.Scale
	beforeY := vp.CenterY + dyDisp/vp.Scale

	vp.ZoomBy(1.5, cursorCol, cursorRow)
	afterX := vp.CenterX + dxDisp/vp.Scale
	afterY := vp.CenterY + dyDisp/vp.Scale

	if math.Abs(afterX-beforeX) > 1.0 || math.Abs(afterY-beforeY) > 1.0 {
		t.Fatalf(
			"cursor anchor drifted: before=(%.2f,%.2f) after=(%.2f,%.2f)",
			beforeX,
			beforeY,
			afterX,
			afterY,
		)
	}
}

func TestPanClampsWithinImageBounds(t *testing.T) {
	vp := viewport.New(2000, 1200, 80, 30, 10, 20)
	vp.SetNative()

	vp.PanCells(-1000, -1000)
	p := vp.Placement()
	if p.SrcX != 0 || p.SrcY != 0 {
		t.Fatalf("top-left clamp failed: got (%d,%d), want (0,0)", p.SrcX, p.SrcY)
	}

	vp.PanCells(1000, 1000)
	p = vp.Placement()
	if p.SrcX+p.SrcW != 2000 || p.SrcY+p.SrcH != 1200 {
		t.Fatalf(
			"bottom-right clamp failed: got (%d+%d,%d+%d), want (2000,1200)",
			p.SrcX,
			p.SrcW,
			p.SrcY,
			p.SrcH,
		)
	}
}

func TestExtremeZoomNeverProducesZeroCrop(t *testing.T) {
	vp := viewport.New(100, 100, 80, 40, 10, 20)
	for range 40 {
		vp.ZoomCenter(2.0)
	}

	p := vp.Placement()
	if p.SrcW < 1 || p.SrcH < 1 || p.SrcX+p.SrcW > 100 || p.SrcY+p.SrcH > 100 {
		t.Fatalf("invalid extreme crop: %+v", p)
	}
}

func TestZoomOutBelowFitSnapsToFit(t *testing.T) {
	vp := viewport.New(1600, 900, 80, 30, 10, 20)
	vp.ZoomCenter(2.0)
	if vp.Fitted {
		t.Fatal("expected Fitted=false after zooming in")
	}

	for range 10 {
		vp.ZoomCenter(0.5)
	}

	if !vp.Fitted {
		t.Fatal("expected Fitted=true after zooming back out to fit")
	}

	if math.Abs(vp.Scale-vp.FitScale()) > 1e-6 {
		t.Fatalf("scale = %f, want FitScale %f", vp.Scale, vp.FitScale())
	}
}

func TestSmallImageNativeZoomOutDoesNotSnapUpToFit(t *testing.T) {
	vp := viewport.New(100, 100, 100, 40, 10, 20) // FitScale = 8.0
	vp.SetNative()                                // Scale = 1.0
	vp.ZoomCenter(0.5)                            // Should zoom to 0.5, not snap up to 8.0

	if vp.Fitted || vp.Scale >= 1.0 {
		t.Fatalf(
			"expected small image zoom-out below native to stay < 1.0, got scale=%f fitted=%v",
			vp.Scale,
			vp.Fitted,
		)
	}
}

func TestSyncFromPreservesRelativeZoomAndCenter(t *testing.T) {
	before := viewport.New(1000, 500, 80, 30, 10, 20)
	before.ZoomCenter(4.0)
	before.PanCells(12, -5)

	after := viewport.New(2000, 1000, 80, 30, 10, 20)
	after.SyncFrom(before)

	if after.Fitted {
		t.Fatal("expected synced viewport to stay zoomed")
	}

	wantRatioX := before.CenterX / float64(before.ImageW)
	wantRatioY := before.CenterY / float64(before.ImageH)
	gotRatioX := after.CenterX / float64(after.ImageW)
	gotRatioY := after.CenterY / float64(after.ImageH)

	if math.Abs(gotRatioX-wantRatioX) > 0.01 || math.Abs(gotRatioY-wantRatioY) > 0.01 {
		t.Fatalf(
			"normalized center = (%.3f,%.3f), want (%.3f,%.3f)",
			gotRatioX,
			gotRatioY,
			wantRatioX,
			wantRatioY,
		)
	}
}

func TestDegenerateCanvasDoesNotPanic(t *testing.T) {
	vp := viewport.New(100, 100, 0, 0, 0, 0)
	p := vp.Placement()
	if p.DstCols != 0 || p.DstRows != 0 {
		t.Fatalf("expected empty placement for zero canvas, got %+v", p)
	}
}

func TestFitWidthTallImageScrollsFromTopToBottom(t *testing.T) {
	// Scale 1000/1200 shows 800/(1000/1200) = 960 source rows.
	vp := viewport.New(1200, 4000, 100, 40, 10, 20)
	vp.FitWidth()

	assertFitMode(t, vp, viewport.FitWidth)
	assertPlacement(t, vp, viewport.Placement{DstCols: 100, DstRows: 40, SrcW: 1200, SrcH: 960})

	if !vp.CanPan() {
		t.Fatal("expected tall image to be pannable")
	}

	// Five 20px rows at scale 5/6 are 120 source pixels.
	for _, wantY := range []int{120, 240, 360} {
		vp.PanCells(0, 5)
		assertPlacement(t, vp, viewport.Placement{
			DstCols: 100, DstRows: 40, SrcY: wantY, SrcW: 1200, SrcH: 960,
		})
	}

	vp.PanCells(0, 1000)
	assertFitMode(t, vp, viewport.FitWidth)
	assertPlacement(t, vp, viewport.Placement{
		DstCols: 100, DstRows: 40, SrcY: 3040, SrcW: 1200, SrcH: 960,
	})
}

func TestFitHeightPanoramaScrollsFromLeftToRight(t *testing.T) {
	vp := viewport.New(4000, 800, 100, 40, 10, 20)
	vp.FitHeight()

	assertFitMode(t, vp, viewport.FitHeight)
	assertPlacement(t, vp, viewport.Placement{DstCols: 100, DstRows: 40, SrcW: 1000, SrcH: 800})

	if !vp.CanPan() {
		t.Fatal("expected panorama to be pannable")
	}

	vp.PanCells(1000, 0)
	assertPlacement(t, vp, viewport.Placement{
		DstCols: 100, DstRows: 40, SrcX: 3000, SrcW: 1000, SrcH: 800,
	})
}

func TestAxisFitFillsCanvasWithoutOverflow(t *testing.T) {
	tests := []struct {
		name   string
		imageW int
		imageH int
		fit    func(*viewport.State)
		want   viewport.Placement
	}{
		{
			name:   "width enlarges small image",
			imageW: 500,
			imageH: 200,
			fit:    (*viewport.State).FitWidth,
			want:   viewport.Placement{DstRow: 10, DstCols: 100, DstRows: 20, SrcW: 500, SrcH: 200},
		},
		{
			// 48px display height rounds down to two 20px rows.
			name:   "width with fractional rows",
			imageW: 2000,
			imageH: 96,
			fit:    (*viewport.State).FitWidth,
			want:   viewport.Placement{DstRow: 19, DstCols: 100, DstRows: 2, SrcW: 2000, SrcH: 96},
		},
		{
			name:   "height enlarges small image",
			imageW: 100,
			imageH: 400,
			fit:    (*viewport.State).FitHeight,
			want:   viewport.Placement{DstCol: 40, DstCols: 20, DstRows: 40, SrcW: 100, SrcH: 400},
		},
		{
			// 24px display width rounds down to two 10px columns.
			name:   "height with fractional columns",
			imageW: 48,
			imageH: 1600,
			fit:    (*viewport.State).FitHeight,
			want:   viewport.Placement{DstCol: 49, DstCols: 2, DstRows: 40, SrcW: 48, SrcH: 1600},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			vp := viewport.New(tt.imageW, tt.imageH, 100, 40, 10, 20)
			tt.fit(&vp)
			assertPlacement(t, vp, tt.want)

			if vp.CanPan() {
				t.Fatal("expected image without overflow not to be pannable")
			}
		})
	}
}

func TestResizePreservesAxisFitAndScroll(t *testing.T) {
	t.Run("width", func(t *testing.T) {
		vp := viewport.New(1200, 4000, 100, 40, 10, 20)
		vp.FitWidth()
		vp.PanCells(0, 50) // 1200 source pixels below the initial center of 480.
		vp.Resize(120, 30, 8, 16)

		// 960x480 canvas at scale 0.8 shows 600 rows centered on 1680.
		assertFitMode(t, vp, viewport.FitWidth)
		assertPlacement(t, vp, viewport.Placement{
			DstCols: 120, DstRows: 30, SrcY: 1380, SrcW: 1200, SrcH: 600,
		})
	})

	t.Run("height", func(t *testing.T) {
		vp := viewport.New(4000, 800, 100, 40, 10, 20)
		vp.FitHeight()
		vp.PanCells(100, 0) // 1000 source pixels right of the initial center of 500.
		vp.Resize(80, 25, 8, 16)

		// 640x400 canvas at scale 0.5 shows 1280 columns centered on 1500.
		assertFitMode(t, vp, viewport.FitHeight)
		assertPlacement(t, vp, viewport.Placement{
			DstCols: 80, DstRows: 25, SrcX: 860, SrcW: 1280, SrcH: 800,
		})
	})
}

func TestResizeKeepsNativeScale(t *testing.T) {
	vp := viewport.New(2000, 1200, 80, 30, 10, 20)
	vp.SetNative()
	vp.Resize(100, 40, 8, 16)

	assertFitMode(t, vp, viewport.FitNone)

	if vp.Scale != 1.0 {
		t.Fatalf("scale = %f, want 1", vp.Scale)
	}
}

func TestSyncFromPreservesAxisFit(t *testing.T) {
	t.Run("width", func(t *testing.T) {
		before := viewport.New(1200, 4000, 100, 40, 10, 20)
		before.FitWidth()
		before.PanCells(0, 50) // Center 1680 of 4000 is 0.42.

		after := viewport.New(2000, 10000, 100, 40, 10, 20)
		after.SyncFrom(before)

		assertFitMode(t, after, viewport.FitWidth)
		assertPlacement(t, after, viewport.Placement{
			DstCols: 100, DstRows: 40, SrcY: 3400, SrcW: 2000, SrcH: 1600,
		})
	})

	t.Run("height", func(t *testing.T) {
		before := viewport.New(4000, 800, 100, 40, 10, 20)
		before.FitHeight()
		before.PanCells(100, 0) // Center 1500 of 4000 is 0.375.

		after := viewport.New(10000, 1600, 100, 40, 10, 20)
		after.SyncFrom(before)

		assertFitMode(t, after, viewport.FitHeight)
		assertPlacement(t, after, viewport.Placement{
			DstCols: 100, DstRows: 40, SrcX: 2750, SrcW: 2000, SrcH: 1600,
		})
	})
}

func TestZoomLeavesAxisFitAndSnapsToContain(t *testing.T) {
	vp := viewport.New(1200, 4000, 100, 40, 10, 20)
	vp.FitWidth()
	vp.ZoomCenter(1.5)
	assertFitMode(t, vp, viewport.FitNone)

	vp.ZoomCenter(0.01)
	assertFitMode(t, vp, viewport.FitContain)
}

func TestAxisFitScaleDegenerateDimensions(t *testing.T) {
	for _, vp := range []viewport.State{
		viewport.New(0, 0, 100, 40, 10, 20),
		viewport.New(100, 100, 0, 0, 10, 20),
	} {
		if w, h := vp.FitWidthScale(), vp.FitHeightScale(); w != 1.0 || h != 1.0 {
			t.Fatalf("scales = (%f,%f), want (1,1)", w, h)
		}
	}
}

func TestFitModeBadgeLabels(t *testing.T) {
	for mode, want := range map[viewport.FitMode]string{
		viewport.FitContain: "fit",
		viewport.FitWidth:   "fit-w",
		viewport.FitHeight:  "fit-h",
		viewport.FitNone:    "",
	} {
		if got := mode.String(); got != want {
			t.Errorf("FitMode(%d).String() = %q, want %q", mode, got, want)
		}
	}
}

func assertFitMode(t *testing.T, vp viewport.State, want viewport.FitMode) {
	t.Helper()

	if vp.FitMode != want || vp.Fitted != (want == viewport.FitContain) {
		t.Fatalf("mode = %d fitted = %v, want mode %d", vp.FitMode, vp.Fitted, want)
	}
}

func assertPlacement(t *testing.T, vp viewport.State, want viewport.Placement) {
	t.Helper()

	if got := vp.Placement(); got != want {
		t.Fatalf("placement = %+v, want %+v", got, want)
	}
}
