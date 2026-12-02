package viewport

import "math"

const (
	defaultCellW = 10
	defaultCellH = 20
	maxScale     = 32.0
	minAbsScale  = 0.01

	fitTolerancePx = 0.5
)

// FitMode selects how the scale follows the canvas size.
type FitMode int

const (
	FitContain FitMode = iota // entire image within the canvas
	FitWidth                  // image width matches the canvas; tall images scroll vertically
	FitHeight                 // image height matches the canvas; wide images scroll horizontally
	FitNone                   // manual zoom or 1:1 native
)

// String returns the short footer badge label, empty for FitNone.
func (m FitMode) String() string {
	switch m {
	case FitContain:
		return "fit"
	case FitWidth:
		return "fit-w"
	case FitHeight:
		return "fit-h"
	case FitNone:
		return ""
	}

	return ""
}

// Placement describes the destination cell box and source pixel crop rectangle
// for a Kitty graphics a=p command.
type Placement struct {
	DstCol  int
	DstRow  int
	DstCols int
	DstRows int
	SrcX    int
	SrcY    int
	SrcW    int
	SrcH    int
}

// State holds the image viewport geometry, zoom factor, and pan center.
type State struct {
	ImageW     int
	ImageH     int
	CanvasCols int
	CanvasRows int
	CellW      int
	CellH      int
	Scale      float64 // display pixels per source pixel
	CenterX    float64 // source pixel X at canvas center
	CenterY    float64 // source pixel Y at canvas center
	FitMode    FitMode
	Fitted     bool // always FitMode == FitContain
}

func New(imageW, imageH, canvasCols, canvasRows, cellW, cellH int) State {
	if cellW <= 0 {
		cellW = defaultCellW
	}

	if cellH <= 0 {
		cellH = defaultCellH
	}

	s := State{
		ImageW:     imageW,
		ImageH:     imageH,
		CanvasCols: canvasCols,
		CanvasRows: canvasRows,
		CellW:      cellW,
		CellH:      cellH,
	}
	s.Fit()

	return s
}

func (s *State) Resize(canvasCols, canvasRows, cellW, cellH int) {
	s.CanvasCols = canvasCols
	s.CanvasRows = canvasRows

	if cellW > 0 {
		s.CellW = cellW
	}

	if cellH > 0 {
		s.CellH = cellH
	}

	switch s.FitMode {
	case FitContain:
		s.Fit()

		return
	case FitWidth:
		s.Scale = s.FitWidthScale()
	case FitHeight:
		s.Scale = s.FitHeightScale()
	case FitNone:
	}

	s.Clamp()
}

func (s State) FitScale() float64 {
	if s.ImageW <= 0 || s.ImageH <= 0 || s.CanvasCols <= 0 || s.CanvasRows <= 0 {
		return 1.0
	}

	canvasPxW := float64(s.CanvasCols * s.CellW)
	canvasPxH := float64(s.CanvasRows * s.CellH)

	return math.Min(canvasPxW/float64(s.ImageW), canvasPxH/float64(s.ImageH))
}

// FitWidthScale returns the scale at which the image width fills the canvas.
func (s State) FitWidthScale() float64 {
	return axisFitScale(s.CanvasCols*s.CellW, s.ImageW)
}

// FitHeightScale returns the scale at which the image height fills the canvas.
func (s State) FitHeightScale() float64 {
	return axisFitScale(s.CanvasRows*s.CellH, s.ImageH)
}

func (s *State) Fit() {
	s.Scale = s.FitScale()
	s.CenterX = float64(s.ImageW) / 2.0
	s.CenterY = float64(s.ImageH) / 2.0
	s.setFitMode(FitContain)
	s.Clamp()
}

// FitWidth fills the canvas width and starts at the top of the image.
func (s *State) FitWidth() {
	s.Scale = s.FitWidthScale()
	s.CenterX = float64(s.ImageW) / 2.0
	s.CenterY = 0
	s.setFitMode(FitWidth)
	s.Clamp()
}

// FitHeight fills the canvas height and starts at the left of the image.
func (s *State) FitHeight() {
	s.Scale = s.FitHeightScale()
	s.CenterX = 0
	s.CenterY = float64(s.ImageH) / 2.0
	s.setFitMode(FitHeight)
	s.Clamp()
}

func (s *State) SetNative() {
	s.Scale = 1.0
	s.setFitMode(FitNone)
	s.Clamp()
}

// ZoomBy multiplies scale by factor while pinning the source pixel under
// (cursorCol, cursorRow) in canvas cell coordinates.
func (s *State) ZoomBy(factor float64, cursorCol, cursorRow int) {
	if factor <= 0 || s.ImageW <= 0 || s.ImageH <= 0 || s.CanvasCols <= 0 || s.CanvasRows <= 0 {
		return
	}

	oldScale := s.Scale
	if oldScale <= 0 {
		oldScale = s.FitScale()
	}

	fit := s.FitScale()
	minScale := fit
	if fit > 1.0 {
		minScale = 0.1
	}
	if minScale < minAbsScale {
		minScale = minAbsScale
	}

	newScale := oldScale * factor

	if factor < 1.0 && (fit <= 1.0 || oldScale > fit) && newScale <= fit*1.01 {
		s.Fit()

		return
	}

	if newScale < minScale {
		newScale = minScale
	}

	if newScale > maxScale {
		newScale = maxScale
	}

	canvasPxW := float64(s.CanvasCols * s.CellW)
	canvasPxH := float64(s.CanvasRows * s.CellH)

	// Offset of cursor from canvas center in display pixels.
	dxDisp := (float64(cursorCol)+0.5)*float64(s.CellW) - canvasPxW/2.0
	dyDisp := (float64(cursorRow)+0.5)*float64(s.CellH) - canvasPxH/2.0

	// Source pixel under cursor before zoom.
	anchorX := s.CenterX + dxDisp/oldScale
	anchorY := s.CenterY + dyDisp/oldScale

	s.Scale = newScale
	s.CenterX = anchorX - dxDisp/newScale
	s.CenterY = anchorY - dyDisp/newScale

	if math.Abs(s.Scale-fit) <= fit*0.005 {
		s.setFitMode(FitContain)
	} else {
		s.setFitMode(FitNone)
	}

	s.Clamp()
}

func (s *State) ZoomCenter(factor float64) {
	s.ZoomBy(factor, s.CanvasCols/2, s.CanvasRows/2)
}

// PanCells shifts the viewport by (dCols, dRows) in terminal cells. Positive
// values move the camera right/down across the image.
func (s *State) PanCells(dCols, dRows float64) {
	if s.Scale <= 0 {
		return
	}

	s.CenterX += dCols * float64(s.CellW) / s.Scale
	s.CenterY += dRows * float64(s.CellH) / s.Scale
	s.Clamp()
}

// CanPan reports whether the scaled image overflows the canvas on either axis.
func (s State) CanPan() bool {
	if s.ImageW <= 0 || s.ImageH <= 0 || s.CanvasCols <= 0 || s.CanvasRows <= 0 {
		return false
	}

	canvasPxW := float64(s.CanvasCols * s.CellW)
	canvasPxH := float64(s.CanvasRows * s.CellH)

	return float64(s.ImageW)*s.Scale > canvasPxW+fitTolerancePx ||
		float64(s.ImageH)*s.Scale > canvasPxH+fitTolerancePx
}

// ZoomPercent returns the zoom percentage relative to native 1:1 pixels.
func (s State) ZoomPercent() int {
	return int(math.Round(s.Scale * 100.0))
}

// SyncFrom copies fit mode, normalized pan center, and relative zoom from another
// viewport so before/after comparison preserves focus on the exact same region.
func (s *State) SyncFrom(other State) {
	if other.ImageW <= 0 || other.ImageH <= 0 || s.ImageW <= 0 || s.ImageH <= 0 {
		s.Fit()

		return
	}

	switch other.FitMode {
	case FitContain:
		s.Fit()

		return
	case FitWidth:
		s.Scale = s.FitWidthScale()
	case FitHeight:
		s.Scale = s.FitHeightScale()
	case FitNone:
		s.Scale = s.relativeScale(other)
	}

	s.CenterX = (other.CenterX / float64(other.ImageW)) * float64(s.ImageW)
	s.CenterY = (other.CenterY / float64(other.ImageH)) * float64(s.ImageH)
	s.setFitMode(other.FitMode)
	s.Clamp()
}

func (s *State) Clamp() {
	if s.ImageW <= 0 || s.ImageH <= 0 || s.CanvasCols <= 0 || s.CanvasRows <= 0 {
		return
	}

	if s.Scale <= 0 {
		s.Scale = s.FitScale()
	}

	if s.Scale > maxScale {
		s.Scale = maxScale
	}

	visibleW := float64(s.CanvasCols*s.CellW) / s.Scale
	visibleH := float64(s.CanvasRows*s.CellH) / s.Scale

	if visibleW >= float64(s.ImageW) {
		s.CenterX = float64(s.ImageW) / 2.0
	} else {
		halfW := visibleW / 2.0
		if s.CenterX < halfW {
			s.CenterX = halfW
		}

		if s.CenterX > float64(s.ImageW)-halfW {
			s.CenterX = float64(s.ImageW) - halfW
		}
	}

	if visibleH >= float64(s.ImageH) {
		s.CenterY = float64(s.ImageH) / 2.0
	} else {
		halfH := visibleH / 2.0
		if s.CenterY < halfH {
			s.CenterY = halfH
		}

		if s.CenterY > float64(s.ImageH)-halfH {
			s.CenterY = float64(s.ImageH) - halfH
		}
	}
}

// Placement computes the destination cell box and source pixel crop rectangle.
// Destination cells are matched closely to the cropped source aspect ratio so
// both direct Kitty terminals and tmux's GPU-crop fast path render without
// padding or distortion.
func (s State) Placement() Placement {
	if s.ImageW <= 0 || s.ImageH <= 0 || s.CanvasCols <= 0 || s.CanvasRows <= 0 || s.Scale <= 0 {
		return Placement{}
	}

	dispW := float64(s.ImageW) * s.Scale
	dispH := float64(s.ImageH) * s.Scale
	canvasPxW := float64(s.CanvasCols * s.CellW)
	canvasPxH := float64(s.CanvasRows * s.CellH)

	var dstCols, dstRows int
	if dispW >= canvasPxW {
		dstCols = s.CanvasCols
	} else {
		dstCols = max(1, min(s.CanvasCols, int(math.Round(dispW/float64(s.CellW)))))
	}

	if dispH >= canvasPxH {
		dstRows = s.CanvasRows
	} else {
		dstRows = max(1, min(s.CanvasRows, int(math.Round(dispH/float64(s.CellH)))))
	}

	fillsWidth := s.FitMode == FitWidth && dispW >= canvasPxW-fitTolerancePx
	fillsHeight := s.FitMode == FitHeight && dispH >= canvasPxH-fitTolerancePx

	// Preserve source aspect ratio when fitting inside the canvas so the
	// destination cell box fills cleanly without horizontal/vertical padding.
	// Axis fit modes skip this because it could shrink the axis they must fill.
	if !fillsWidth && !fillsHeight && dispW <= canvasPxW+fitTolerancePx &&
		dispH <= canvasPxH+fitTolerancePx {
		aspect := float64(s.ImageW) / float64(s.ImageH)
		boxW := float64(dstCols * s.CellW)
		boxH := float64(dstRows * s.CellH)

		if boxW/boxH > aspect {
			dstCols = max(1, min(s.CanvasCols, int(math.Round((boxH*aspect)/float64(s.CellW)))))
		} else {
			dstRows = max(1, min(s.CanvasRows, int(math.Round((boxW/aspect)/float64(s.CellH)))))
		}
	}

	dstCol := (s.CanvasCols - dstCols) / 2
	dstRow := (s.CanvasRows - dstRows) / 2

	// Source crop covers the visible portion of the image matching the
	// destination cell box pixel area at current scale.
	var srcW, srcH int
	if dispW <= canvasPxW+fitTolerancePx && dispH <= canvasPxH+fitTolerancePx {
		srcW = s.ImageW
		srcH = s.ImageH
	} else {
		boxW := float64(dstCols * s.CellW)
		boxH := float64(dstRows * s.CellH)
		srcW = clampInt(int(math.Round(boxW/s.Scale)), 1, s.ImageW)
		srcH = clampInt(int(math.Round(boxH/s.Scale)), 1, s.ImageH)

		// When one axis is uncropped (full image visible), match the cropped
		// axis to the destination cell box aspect ratio to avoid letterboxing.
		if srcH == s.ImageH && srcW < s.ImageW {
			srcW = clampInt(int(math.Round(float64(srcH)*boxW/boxH)), 1, s.ImageW)
		} else if srcW == s.ImageW && srcH < s.ImageH {
			srcH = clampInt(int(math.Round(float64(srcW)*boxH/boxW)), 1, s.ImageH)
		}
	}

	srcX := clampInt(int(math.Round(s.CenterX-float64(srcW)/2.0)), 0, s.ImageW-srcW)
	srcY := clampInt(int(math.Round(s.CenterY-float64(srcH)/2.0)), 0, s.ImageH-srcH)

	return Placement{
		DstCol:  dstCol,
		DstRow:  dstRow,
		DstCols: dstCols,
		DstRows: dstRows,
		SrcX:    srcX,
		SrcY:    srcY,
		SrcW:    srcW,
		SrcH:    srcH,
	}
}

func (s *State) setFitMode(mode FitMode) {
	s.FitMode = mode
	s.Fitted = mode == FitContain
}

func (s State) relativeScale(other State) float64 {
	otherFit := other.FitScale()
	myFit := s.FitScale()

	if otherFit > 0 && myFit > 0 {
		return myFit * (other.Scale / otherFit)
	}

	return other.Scale
}

func axisFitScale(canvasPx, imagePx int) float64 {
	if canvasPx <= 0 || imagePx <= 0 {
		return 1.0
	}

	return float64(canvasPx) / float64(imagePx)
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}

	if v > hi {
		return hi
	}

	return v
}
