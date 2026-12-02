package cli

import (
	"encoding/base64"
	"fmt"
	"io"
	"math"
	"os"
	"runtime/debug"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/zigai/kiv/internal/media"
)

const (
	shortCommitLen  = 7
	popupChromeCols = 2
	popupChromeRows = 3
	popupMaxRatio   = 0.90
	popupMaxUpscale = 4.0
	minPopupCols    = 44
	minPopupRows    = 8
	fallbackCellW   = 10
	fallbackCellH   = 20
)

var (
	version = "dev"
	commit  = "none"
	dirty   = ""
)

type rootOptions struct {
	showVersion bool
	noGallery   bool
	recursive   bool
	sort        string
	reverse     bool
	compare     bool
	native      bool
	watch       bool
	output      bool
	borderless  bool
	protocol    string
	background  string
	fitSize     string
	thumbMaxPx  int
	startIndex  int
}

func Execute() {
	err := newRootCommand().Execute()
	if err != nil {
		os.Exit(1)
	}
}

func newRootCommand() *cobra.Command {
	return new(rootOptions).command()
}

func (o *rootOptions) command() *cobra.Command {
	rootCommand := &cobra.Command{
		Use:   "kiv [flags] <image-or-dir>...",
		Short: "Interactive terminal image viewer for the Kitty graphics protocol",
		CompletionOptions: cobra.CompletionOptions{
			HiddenDefaultCmd: true,
		},
		RunE: o.run,
	}

	flags := rootCommand.Flags()
	flags.BoolVarP(&o.showVersion, "version", "v", false, "Print version")
	flags.BoolVarP(
		&o.noGallery,
		"no-gallery",
		"G",
		false,
		"Do not discover sibling images in directory",
	)
	flags.BoolVarP(
		&o.recursive,
		"recursive",
		"r",
		false,
		"Recursively discover images in subdirectories",
	)
	flags.StringVar(
		&o.sort,
		"sort",
		"name",
		"Sort discovered directory images: name, mtime, size, none",
	)
	flags.BoolVar(&o.reverse, "reverse", false, "Reverse discovered image sort order")
	flags.BoolVarP(&o.compare, "compare", "c", false, "Start with before/after compare armed")
	flags.BoolVarP(&o.native, "native", "1", false, "Start at 1:1 native pixel zoom")
	flags.BoolVarP(
		&o.watch,
		"watch",
		"w",
		false,
		"Watch current image for file changes and auto-reload",
	)
	flags.BoolVarP(
		&o.output,
		"output",
		"o",
		false,
		"Print selected/marked image paths to stdout on exit (one per line)",
	)
	flags.BoolVar(&o.borderless, "borderless", false, "Start with border and footer hidden")
	flags.StringVar(&o.protocol, "protocol", "auto", "Graphics protocol: auto, kitty, halfblock")
	flags.StringVar(&o.background, "bg", "dark", "Transparency background: dark, light, checker")
	flags.StringVar(
		&o.fitSize,
		"fit-size",
		"",
		"Print snug popup W H for <cols>x<rows>[:<cellW>x<cellH>] and exit",
	)
	flags.IntVar(
		&o.thumbMaxPx,
		"thumb",
		0,
		"Print '<origW> <origH> <base64-png>' thumbnail capped at <maxPx> and exit",
	)
	flags.IntVarP(&o.startIndex, "index", "i", 0, "Zero-based starting image index")

	return rootCommand
}

func (o *rootOptions) run(cmd *cobra.Command, args []string) error {
	if o.showVersion {
		_, err := fmt.Fprintf(cmd.OutOrStdout(), "%s\n", versionText())
		if err != nil {
			return fmt.Errorf("print version: %w", err)
		}

		return nil
	}

	settings, err := o.viewerSettings()
	if err != nil {
		return err
	}

	stdinData, err := readStdinImage(cmd.InOrStdin(), args)
	if err != nil {
		return err
	}

	switch {
	case len(args) == 0 && stdinData == nil:
		if err := cmd.Help(); err != nil {
			return fmt.Errorf("show help: %w", err)
		}

		return nil
	case o.fitSize != "":
		return o.printFitSize(cmd.OutOrStdout(), args, stdinData)
	case cmd.Flags().Changed("thumb"):
		return o.printThumbnail(cmd.OutOrStdout(), args, stdinData)
	default:
		return o.runViewer(cmd, args, stdinData, settings)
	}
}

func (o *rootOptions) printFitSize(out io.Writer, args []string, stdinData []byte) error {
	chromeCols, chromeRows := popupChromeCols, popupChromeRows
	if o.borderless {
		chromeCols, chromeRows = 0, 0
	}

	var (
		imgW, imgH int
		err        error
	)

	if stdinData != nil {
		imgW, imgH, err = media.DimensionsBytes(stdinData)
	} else {
		imgW, imgH, err = media.Dimensions(args[0])
	}

	if err != nil {
		return fmt.Errorf("read image dimensions: %w", err)
	}

	w, h, err := computeFitPopupSize(o.fitSize, imgW, imgH, chromeCols, chromeRows)
	if err != nil {
		return err
	}

	if _, err := fmt.Fprintf(out, "%d %d\n", w, h); err != nil {
		return fmt.Errorf("print popup size: %w", err)
	}

	return nil
}

func (o *rootOptions) printThumbnail(out io.Writer, args []string, stdinData []byte) error {
	var (
		origW, origH int
		pngBytes     []byte
		err          error
	)

	if stdinData != nil {
		origW, origH, pngBytes, err = media.ThumbnailBytes(stdinData, o.thumbMaxPx)
	} else {
		origW, origH, pngBytes, err = media.Thumbnail(args[0], o.thumbMaxPx)
	}

	if err != nil {
		return fmt.Errorf("create thumbnail: %w", err)
	}

	encoded := base64.StdEncoding.EncodeToString(pngBytes)
	if _, err := fmt.Fprintf(out, "%d %d %s\n", origW, origH, encoded); err != nil {
		return fmt.Errorf("print thumbnail: %w", err)
	}

	return nil
}

func computeFitPopupSize(
	spec string,
	imgW int,
	imgH int,
	chromeCols int,
	chromeRows int,
) (int, int, error) {
	gridPart, cellPart, hasCell := strings.Cut(spec, ":")
	termCols, termRows, err := parsePair(gridPart)
	if err != nil || termCols <= 0 || termRows <= 0 {
		return 0, 0, fmt.Errorf("invalid terminal size %q", spec)
	}

	cellW, cellH := fallbackCellW, fallbackCellH
	if hasCell && cellPart != "" {
		if cw, ch, err := parsePair(cellPart); err == nil && cw > 0 && ch > 0 {
			cellW, cellH = cw, ch
		}
	}

	maxW := max(1, min(termCols, int(math.Floor(float64(termCols)*popupMaxRatio))))
	maxH := max(1, min(termRows, int(math.Floor(float64(termRows)*popupMaxRatio))))
	maxCanvasW := max(1, maxW-chromeCols)
	maxCanvasH := max(1, maxH-chromeRows)

	maxPxW := float64(maxCanvasW * cellW)
	maxPxH := float64(maxCanvasH * cellH)

	// Fill up to ~90% terminal size while preserving the image's aspect ratio so
	// there are no empty bars on either axis.
	scale := math.Min(popupMaxUpscale, math.Min(maxPxW/float64(imgW), maxPxH/float64(imgH)))
	canvasW := max(1, min(maxCanvasW, int(math.Round(float64(imgW)*scale/float64(cellW)))))
	canvasH := max(1, min(maxCanvasH, int(math.Round(float64(imgH)*scale/float64(cellH)))))

	popW := max(min(maxW, minPopupCols), canvasW+chromeCols)
	popH := max(min(maxH, minPopupRows), canvasH+chromeRows)

	return min(maxW, popW), min(maxH, popH), nil
}

func parsePair(s string) (int, int, error) {
	a, b, ok := strings.Cut(s, "x")
	if !ok {
		return 0, 0, fmt.Errorf("expected WxH, got %q", s)
	}

	w, err := strconv.Atoi(a)
	if err != nil {
		return 0, 0, err
	}

	h, err := strconv.Atoi(b)
	if err != nil {
		return 0, 0, err
	}

	return w, h, nil
}

func versionText() string {
	v, c, modified := version, commit, dirty

	if info, ok := debug.ReadBuildInfo(); ok {
		if v == "dev" && info.Main.Version != "" && info.Main.Version != "(devel)" {
			v = info.Main.Version
		}

		for _, setting := range info.Settings {
			switch {
			case setting.Key == "vcs.revision" && c == "none":
				c = setting.Value[:min(shortCommitLen, len(setting.Value))]
			case setting.Key == "vcs.modified" && modified == "":
				modified = setting.Value
			}
		}
	}

	if modified == "true" {
		c += ", dirty"
	}

	return fmt.Sprintf("kiv %s (%s)", v, c)
}
