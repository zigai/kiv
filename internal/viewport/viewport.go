package viewport

import "math"

const (
	defaultCellW = 10
	defaultCellH = 20
	maxScale     = 32.0
	minAbsScale  = 0.01

	fitTolerancePx = 0.5

	// halfDivisor turns a full extent into the distance from its center to its
	// edge, the symmetric coordinate every center here is expressed in.
	halfDivisor = 2.0

	// cellCenterOffset is the distance in cells from a cell origin to its center.
	cellCenterOffset = 0.5

	// percentPerScale turns a scale factor into its native-pixel percentage.
	percentPerScale = 100.0
)

const (
	FitContain FitMode = iota // default: fit entire image within the canvas
	FitWidth                  // image width matches the canvas; tall images scroll vertically
	FitHeight                 // image height matches the canvas; wide images scroll horizontally
	FitNone                   // manual zoom or 1:1 native
)

// FitMode selects how the scale follows the canvas size.
type FitMode int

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
}

// viewGeometry holds the scaled image extent and canvas extent in display pixels.
type viewGeometry struct {
	scaledW float64
	scaledH float64
	canvasW float64
	canvasH float64
}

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

func New(imageW int, imageH int, canvasCols int, canvasRows int, cellW int, cellH int) State {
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
		Scale:      fitScale(imageW, imageH, canvasCols, canvasRows, cellW, cellH),
		CenterX:    float64(imageW) / halfDivisor,
		CenterY:    float64(imageH) / halfDivisor,
		FitMode:    FitContain,
	}
	s.Clamp()

	return s
}

// SetGeometry updates the image and canvas dimensions while preserving the
// current fit mode, scale (for FitNone), and normalized pan center.
func (s *State) SetGeometry(
	imageW int,
	imageH int,
	canvasCols int,
	canvasRows int,
	cellW int,
	cellH int,
) {
	oldW, oldH := s.ImageW, s.ImageH
	s.ImageW = imageW
	s.ImageH = imageH

	if oldW > 0 && oldH > 0 && imageW > 0 && imageH > 0 {
		s.CenterX = (s.CenterX / float64(oldW)) * float64(imageW)
		s.CenterY = (s.CenterY / float64(oldH)) * float64(imageH)
	}

	s.Resize(canvasCols, canvasRows, cellW, cellH)
}

func (s *State) Resize(canvasCols int, canvasRows int, cellW int, cellH int) {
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

func (s *State) FitScale() float64 {
	return fitScale(s.ImageW, s.ImageH, s.CanvasCols, s.CanvasRows, s.CellW, s.CellH)
}

// FitWidthScale returns the scale at which the image width fills the canvas.
func (s *State) FitWidthScale() float64 {
	return axisFitScale(s.CanvasCols*s.CellW, s.ImageW)
}

// FitHeightScale returns the scale at which the image height fills the canvas.
func (s *State) FitHeightScale() float64 {
	return axisFitScale(s.CanvasRows*s.CellH, s.ImageH)
}

func (s *State) Fit() {
	s.Scale = s.FitScale()
	s.CenterX = float64(s.ImageW) / halfDivisor
	s.CenterY = float64(s.ImageH) / halfDivisor
	s.FitMode = FitContain
	s.Clamp()
}

// FitWidth fills the canvas width and starts at the top of the image.
func (s *State) FitWidth() {
	s.Scale = s.FitWidthScale()
	s.CenterX = float64(s.ImageW) / halfDivisor
	s.CenterY = 0
	s.FitMode = FitWidth
	s.Clamp()
}

// FitHeight fills the canvas height and starts at the left of the image.
func (s *State) FitHeight() {
	s.Scale = s.FitHeightScale()
	s.CenterX = 0
	s.CenterY = float64(s.ImageH) / halfDivisor
	s.FitMode = FitHeight
	s.Clamp()
}

func (s *State) SetNative() {
	s.Scale = 1.0
	s.FitMode = FitNone
	s.Clamp()
}

// SetScale sets a manual zoom, ignoring non-positive and non-finite values.
func (s *State) SetScale(scale float64) {
	if scale <= 0 || math.IsNaN(scale) || math.IsInf(scale, 0) {
		return
	}

	s.Scale = clampScale(scale, minAbsScale)
	s.FitMode = FitNone
	s.Clamp()
}

func (s *State) Center() {
	s.CenterX = float64(s.ImageW) / halfDivisor
	s.CenterY = float64(s.ImageH) / halfDivisor
	s.Clamp()
}

// PanToEdge jumps to the left, right, top, or bottom edge for a negative or
// positive dx or dy, leaving an axis with a zero delta where it is.
func (s *State) PanToEdge(dx int, dy int) {
	switch {
	case dx < 0:
		s.CenterX = 0
	case dx > 0:
		s.CenterX = float64(s.ImageW)
	}

	switch {
	case dy < 0:
		s.CenterY = 0
	case dy > 0:
		s.CenterY = float64(s.ImageH)
	}

	s.Clamp()
}

// ZoomBy multiplies scale by factor while pinning the source pixel under
// (cursorCol, cursorRow) in canvas cell coordinates.
func (s *State) ZoomBy(factor float64, cursorCol int, cursorRow int) {
	if !s.zoomable(factor) {
		return
	}

	oldScale := s.zoomBaseScale()
	fit := s.FitScale()

	if s.snapsToFit(factor, oldScale, fit) {
		s.Fit()

		return
	}

	newScale := clampScale(oldScale*factor, s.minScale(fit))
	canvasPxW := float64(s.CanvasCols * s.CellW)
	canvasPxH := float64(s.CanvasRows * s.CellH)

	// Offset of cursor from canvas center in display pixels.
	dxDisplay := (float64(cursorCol)+cellCenterOffset)*float64(s.CellW) - canvasPxW/halfDivisor
	dyDisplay := (float64(cursorRow)+cellCenterOffset)*float64(s.CellH) - canvasPxH/halfDivisor

	// Source pixel under cursor before zoom.
	anchorX := s.CenterX + dxDisplay/oldScale
	anchorY := s.CenterY + dyDisplay/oldScale

	s.Scale = newScale
	s.CenterX = anchorX - dxDisplay/newScale
	s.CenterY = anchorY - dyDisplay/newScale

	if math.Abs(s.Scale-fit) <= fit*0.005 {
		s.FitMode = FitContain
	} else {
		s.FitMode = FitNone
	}

	s.Clamp()
}

func (s *State) ZoomCenter(factor float64) {
	s.ZoomBy(factor, s.CanvasCols/halfDivisor, s.CanvasRows/halfDivisor)
}

// PanCells shifts the viewport by (dCols, dRows) in terminal cells. Positive
// values move the camera right/down across the image.
func (s *State) PanCells(dCols float64, dRows float64) {
	if s.Scale <= 0 ||
		math.IsNaN(dCols) || math.IsInf(dCols, 0) ||
		math.IsNaN(dRows) || math.IsInf(dRows, 0) {
		return
	}

	s.CenterX += dCols * float64(s.CellW) / s.Scale
	s.CenterY += dRows * float64(s.CellH) / s.Scale
	s.Clamp()
}

// CanPan reports whether the scaled image overflows the canvas on either axis.
func (s *State) CanPan() bool {
	if s.ImageW <= 0 || s.ImageH <= 0 || s.CanvasCols <= 0 || s.CanvasRows <= 0 {
		return false
	}

	canvasPxW := float64(s.CanvasCols * s.CellW)
	canvasPxH := float64(s.CanvasRows * s.CellH)

	return float64(s.ImageW)*s.Scale > canvasPxW+fitTolerancePx ||
		float64(s.ImageH)*s.Scale > canvasPxH+fitTolerancePx
}

// ZoomPercent returns the zoom percentage relative to native 1:1 pixels.
func (s *State) ZoomPercent() int {
	return int(math.Round(s.Scale * percentPerScale))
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
	s.FitMode = other.FitMode
	s.Clamp()
}

func (s *State) Clamp() {
	if s.ImageW <= 0 || s.ImageH <= 0 || s.CanvasCols <= 0 || s.CanvasRows <= 0 {
		return
	}

	if s.Scale <= 0 {
		s.Scale = s.FitScale()
	}

	if s.FitMode == FitNone && s.Scale > maxScale {
		s.Scale = maxScale
	}

	visibleW := float64(s.CanvasCols*s.CellW) / s.Scale
	visibleH := float64(s.CanvasRows*s.CellH) / s.Scale

	s.CenterX = clampCenter(s.CenterX, visibleW, float64(s.ImageW))
	s.CenterY = clampCenter(s.CenterY, visibleH, float64(s.ImageH))
}

// Placement computes the destination cell box and source pixel crop rectangle.
// Destination cells are matched closely to the cropped source aspect ratio so
// both direct Kitty terminals and tmux's GPU-crop fast path render without
// padding or distortion.
func (s *State) Placement() Placement {
	if !s.placeable() {
		return Placement{}
	}

	g := s.geometry()

	dstCols, dstRows := s.fitCellBox(g, axisCellCount(g.scaledW, float64(s.CellW), s.CanvasCols),
		axisCellCount(g.scaledH, float64(s.CellH), s.CanvasRows))
	srcW, srcH := s.sourceCrop(g, dstCols, dstRows)

	return Placement{
		DstCol:  (s.CanvasCols - dstCols) / halfDivisor,
		DstRow:  (s.CanvasRows - dstRows) / halfDivisor,
		DstCols: dstCols,
		DstRows: dstRows,
		SrcX:    clamp(int(math.Round(s.CenterX-float64(srcW)/halfDivisor)), 0, s.ImageW-srcW),
		SrcY:    clamp(int(math.Round(s.CenterY-float64(srcH)/halfDivisor)), 0, s.ImageH-srcH),
		SrcW:    srcW,
		SrcH:    srcH,
	}
}

func (s *State) IsFitContain() bool {
	return s.FitMode == FitContain
}

func (s *State) relativeScale(other State) float64 {
	otherFit := other.FitScale()
	myFit := s.FitScale()

	if otherFit > 0 && myFit > 0 {
		return myFit * (other.Scale / otherFit)
	}

	return other.Scale
}

func (s *State) zoomable(factor float64) bool {
	return factor > 0 && s.ImageW > 0 && s.ImageH > 0 && s.CanvasCols > 0 && s.CanvasRows > 0
}

func (s *State) zoomBaseScale() float64 {
	if s.Scale <= 0 {
		return s.FitScale()
	}

	return s.Scale
}

// snapsToFit reports whether zooming out reaches the fit scale, where the
// viewport snaps back to contain mode instead of an arbitrary smaller scale.
func (s *State) snapsToFit(factor float64, oldScale float64, fit float64) bool {
	if factor >= 1.0 {
		return false
	}

	if fit > 1.0 && oldScale <= fit {
		return false
	}

	return oldScale*factor <= fit*1.01
}

// minScale is the smallest scale zooming out may reach: the fit scale for
// images that fit the canvas, and a fixed floor for images zoomed in past it.
func (s *State) minScale(fit float64) float64 {
	minScale := fit
	if fit > 1.0 {
		minScale = 0.1
	}

	return math.Max(minScale, minAbsScale)
}

func (s *State) placeable() bool {
	return s.ImageW > 0 && s.ImageH > 0 && s.CanvasCols > 0 && s.CanvasRows > 0 && s.Scale > 0
}

func (s *State) geometry() viewGeometry {
	return viewGeometry{
		scaledW: float64(s.ImageW) * s.Scale,
		scaledH: float64(s.ImageH) * s.Scale,
		canvasW: float64(s.CanvasCols * s.CellW),
		canvasH: float64(s.CanvasRows * s.CellH),
	}
}

// fitCellBox narrows the destination cell box to the source aspect ratio when
// the image fits inside the canvas, so the box fills without padding. Axis fit
// modes skip this because it could shrink the axis they must fill.
func (s *State) fitCellBox(g viewGeometry, dstCols int, dstRows int) (int, int) {
	fillsWidth := s.FitMode == FitWidth && g.scaledW >= g.canvasW-fitTolerancePx
	fillsHeight := s.FitMode == FitHeight && g.scaledH >= g.canvasH-fitTolerancePx

	if fillsWidth || fillsHeight ||
		g.scaledW > g.canvasW+fitTolerancePx || g.scaledH > g.canvasH+fitTolerancePx {
		return dstCols, dstRows
	}

	aspect := float64(s.ImageW) / float64(s.ImageH)
	boxW := float64(dstCols * s.CellW)
	boxH := float64(dstRows * s.CellH)

	if boxW/boxH > aspect {
		return clamp(int(math.Round((boxH*aspect)/float64(s.CellW))), 1, s.CanvasCols), dstRows
	}

	return dstCols, clamp(int(math.Round((boxW/aspect)/float64(s.CellH))), 1, s.CanvasRows)
}

// sourceCrop returns the source pixel rectangle covered by the destination cell
// box at the current scale, or the whole image when it fits.
func (s *State) sourceCrop(g viewGeometry, dstCols int, dstRows int) (int, int) {
	if g.scaledW <= g.canvasW+fitTolerancePx && g.scaledH <= g.canvasH+fitTolerancePx {
		return s.ImageW, s.ImageH
	}

	boxW := float64(dstCols * s.CellW)
	boxH := float64(dstRows * s.CellH)
	srcW := clamp(int(math.Round(boxW/s.Scale)), 1, s.ImageW)
	srcH := clamp(int(math.Round(boxH/s.Scale)), 1, s.ImageH)

	// When one axis is uncropped (full image visible), match the cropped axis
	// to the destination cell box aspect ratio to avoid letterboxing.
	switch {
	case srcH == s.ImageH && srcW < s.ImageW:
		srcW = clamp(int(math.Round(float64(srcH)*boxW/boxH)), 1, s.ImageW)
	case srcW == s.ImageW && srcH < s.ImageH:
		srcH = clamp(int(math.Round(float64(srcW)*boxH/boxW)), 1, s.ImageH)
	}

	return srcW, srcH
}

func fitScale(
	imageW int,
	imageH int,
	canvasCols int,
	canvasRows int,
	cellW int,
	cellH int,
) float64 {
	if imageW <= 0 || imageH <= 0 || canvasCols <= 0 || canvasRows <= 0 {
		return 1.0
	}

	canvasPxW := float64(canvasCols * cellW)
	canvasPxH := float64(canvasRows * cellH)

	return math.Min(canvasPxW/float64(imageW), canvasPxH/float64(imageH))
}

func axisFitScale(canvasPx int, imagePx int) float64 {
	if canvasPx <= 0 || imagePx <= 0 {
		return 1.0
	}

	return float64(canvasPx) / float64(imagePx)
}

// axisCellCount is the number of cells the scaled image covers on one axis,
// capped at the canvas cell count.
func axisCellCount(displayPx float64, cellPx float64, canvasCells int) int {
	if displayPx >= cellPx*float64(canvasCells) {
		return canvasCells
	}

	return clamp(int(math.Round(displayPx/cellPx)), 1, canvasCells)
}

func clampScale(scale float64, minScale float64) float64 {
	return math.Min(math.Max(scale, minScale), maxScale)
}

func clampCenter(center float64, visible float64, image float64) float64 {
	if visible >= image {
		return image / halfDivisor
	}

	half := visible / halfDivisor

	return math.Min(math.Max(center, half), image-half)
}

func clamp(v int, lo int, hi int) int {
	if v < lo {
		return lo
	}

	if v > hi {
		return hi
	}

	return v
}
