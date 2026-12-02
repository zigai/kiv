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
		t.Fatalf("fit crop = (%d,%d,%d,%d), want full image (0,0,1920,1080)", p.SrcX, p.SrcY, p.SrcW, p.SrcH)
	}

	if p.DstCols != 100 {
		t.Fatalf("dstCols = %d, want 100 (width-limited)", p.DstCols)
	}

	// 1000 / (1920/1080) = 562.5 px -> ~28 rows at 20px/row, centered vertically.
	if p.DstRows < 27 || p.DstRows > 29 {
		t.Fatalf("dstRows = %d, want ~28", p.DstRows)
	}

	if p.DstRow != (40-p.DstRows)/2 || p.DstCol != 0 {
		t.Fatalf("unexpected centering col=%d row=%d for %dx%d", p.DstCol, p.DstRow, p.DstCols, p.DstRows)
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
		t.Fatalf("cursor anchor drifted: before=(%.2f,%.2f) after=(%.2f,%.2f)", beforeX, beforeY, afterX, afterY)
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
		t.Fatalf("bottom-right clamp failed: got (%d+%d,%d+%d), want (2000,1200)", p.SrcX, p.SrcW, p.SrcY, p.SrcH)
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
		t.Fatalf("expected small image zoom-out below native to stay < 1.0, got scale=%f fitted=%v", vp.Scale, vp.Fitted)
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
		t.Fatalf("normalized center = (%.3f,%.3f), want (%.3f,%.3f)", gotRatioX, gotRatioY, wantRatioX, wantRatioY)
	}
}

func TestDegenerateCanvasDoesNotPanic(t *testing.T) {
	vp := viewport.New(100, 100, 0, 0, 0, 0)
	p := vp.Placement()
	if p.DstCols != 0 || p.DstRows != 0 {
		t.Fatalf("expected empty placement for zero canvas, got %+v", p)
	}
}
