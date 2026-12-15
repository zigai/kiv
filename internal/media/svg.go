package media

import (
	"bytes"
	"context"
	"encoding/xml"
	"io"
	"math"
	"strconv"
	"strings"
)

const (
	svgMinRasterSize = 1024
	svgMaxRasterSize = 32767 // cairo's surface limit

	cssPixelsPerInch  = 96
	pointsPerInch     = 72
	picasPerInch      = 6
	centimetersInInch = 2.54
	millimetersInInch = 25.4

	viewBoxFields = 4
)

func isSVG(data []byte) bool {
	root, ok := xmlRoot(data)

	return ok && root.Name.Local == "svg"
}

func xmlRoot(data []byte) (xml.StartElement, bool) {
	data = bytes.TrimSpace(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")))
	if !bytes.HasPrefix(data, []byte("<")) {
		return xml.StartElement{}, false
	}

	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = false
	dec.CharsetReader = func(_ string, input io.Reader) (io.Reader, error) { return input, nil }

	for {
		tok, err := dec.Token()
		if err != nil {
			return xml.StartElement{}, false
		}

		if start, ok := tok.(xml.StartElement); ok {
			return start, true
		}
	}
}

func svgDimensions(ctx context.Context, s source) (int, int, error) {
	if w, h, ok := svgRasterSize(s.data); ok {
		return w, h, nil
	}

	pngBytes, err := rasterizeSVG(ctx, s)
	if err != nil {
		return 0, 0, err
	}

	return pngDimensions(bytes.NewReader(pngBytes))
}

func rasterizeSVG(ctx context.Context, s source) ([]byte, error) {
	input := s.file
	if input == "" {
		input = "-"
	}

	w, h, sized := svgRasterSize(s.data)

	resizeSuffix := "!"
	if !sized {
		w, h, resizeSuffix = svgMinRasterSize, svgMinRasterSize, ""
	}

	width, height := strconv.Itoa(w), strconv.Itoa(h)

	rsvgArgs := []string{"-f", "png", "-w", width, "-h", height}
	if !sized {
		rsvgArgs = append(rsvgArgs, "--keep-aspect-ratio")
	}

	size := width + "x" + height

	var out bytes.Buffer

	err := runConverter(
		ctx,
		s,
		&out,
		// A file name lets librsvg resolve images the SVG references.
		converter{name: "rsvg-convert", args: append(rsvgArgs, input)},
		converter{name: "magick", args: []string{
			"-background", "none", "-size", size, magickInput(s.format, ""),
			"-resize", size + resizeSuffix, "png:-",
		}},
	)
	if err != nil {
		return nil, err
	}

	return out.Bytes(), nil
}

// svgRasterSize returns the intrinsic SVG size, enlarged so the longest side is
// at least svgMinRasterSize. It reports false when the document declares no
// usable size.
func svgRasterSize(data []byte) (int, int, bool) {
	root, ok := xmlRoot(data)
	if !ok {
		return 0, 0, false
	}

	w, h := svgIntrinsicSize(root)
	if w <= 0 || h <= 0 {
		return 0, 0, false
	}

	longest := max(w, h)
	scale := min(max(longest, svgMinRasterSize), svgMaxRasterSize) / longest

	return max(1, int(math.Round(w*scale))), max(1, int(math.Round(h*scale))), true
}

func svgIntrinsicSize(root xml.StartElement) (float64, float64) {
	var w, h, boxW, boxH float64

	for _, attr := range root.Attr {
		switch attr.Name.Local {
		case "width":
			w = parseSVGLength(attr.Value)
		case "height":
			h = parseSVGLength(attr.Value)
		case "viewBox":
			boxW, boxH = parseViewBox(attr.Value)
		}
	}

	if boxW <= 0 || boxH <= 0 {
		return w, h
	}

	switch {
	case w <= 0 && h <= 0:
		return boxW, boxH
	case w <= 0:
		return h * boxW / boxH, h
	case h <= 0:
		return w, w * boxH / boxW
	default:
		return w, h
	}
}

func parseViewBox(value string) (float64, float64) {
	fields := strings.FieldsFunc(value, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	})
	if len(fields) != viewBoxFields {
		return 0, 0
	}

	return parsePositive(fields[2]), parsePositive(fields[3])
}

func parseSVGLength(value string) float64 {
	value = strings.TrimSpace(value)

	units := []struct {
		suffix string
		pixels float64
	}{
		{"px", 1},
		{"pt", cssPixelsPerInch / float64(pointsPerInch)},
		{"pc", cssPixelsPerInch / float64(picasPerInch)},
		{"mm", cssPixelsPerInch / millimetersInInch},
		{"cm", cssPixelsPerInch / centimetersInInch},
		{"in", cssPixelsPerInch},
	}
	for _, unit := range units {
		if number, ok := strings.CutSuffix(value, unit.suffix); ok {
			return parsePositive(number) * unit.pixels
		}
	}

	return parsePositive(value)
}

func parsePositive(value string) float64 {
	number, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	if err != nil || math.IsNaN(number) || number > math.MaxInt32 || number < 0 {
		return 0
	}

	return number
}
