package cli

import (
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"os"
	"runtime/debug"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/spf13/cobra"

	"github.com/zigai/kiv/internal/kitty"
	"github.com/zigai/kiv/internal/media"
	"github.com/zigai/kiv/internal/tui"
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

func Execute() {
	err := newRootCommand().Execute()
	if err != nil {
		os.Exit(1)
	}
}

func newRootCommand() *cobra.Command {
	var (
		showVersion bool
		noGallery   bool
		compare     bool
		native      bool
		fitSize     string
		thumbMaxPx  int
		startIndex  int
	)

	rootCommand := &cobra.Command{
		Use:   "kiv [flags] <image-or-dir>...",
		Short: "Interactive terminal image viewer for the Kitty graphics protocol",
		CompletionOptions: cobra.CompletionOptions{
			HiddenDefaultCmd: true,
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if showVersion {
				_, err := fmt.Fprintf(cmd.OutOrStdout(), "%s\n", versionText())
				if err != nil {
					return fmt.Errorf("print version: %w", err)
				}

				return nil
			}

			if len(args) == 0 {
				if err := cmd.Help(); err != nil {
					return fmt.Errorf("show help: %w", err)
				}

				return nil
			}

			if fitSize != "" {
				w, h, err := computeFitPopupSize(fitSize, args[0])
				if err != nil {
					return err
				}

				_, err = fmt.Fprintf(cmd.OutOrStdout(), "%d %d\n", w, h)
				return err
			}

			if cmd.Flags().Changed("thumb") {
				origW, origH, pngBytes, err := media.Thumbnail(args[0], thumbMaxPx)
				if err != nil {
					return err
				}

				_, err = fmt.Fprintf(
					cmd.OutOrStdout(),
					"%d %d %s\n",
					origW,
					origH,
					base64.StdEncoding.EncodeToString(pngBytes),
				)
				return err
			}

			paths, initialIdx, err := media.Discover(args, !noGallery)
			if err != nil {
				return err
			}

			if cmd.Flags().Changed("index") && startIndex >= 0 && startIndex < len(paths) {
				initialIdx = startIndex
			}

			cellW, cellH := kitty.DetectCellPixels(int(os.Stdout.Fd()))
			passthrough := kitty.ShouldPassthrough()

			model := tui.NewModel(tui.Options{
				Paths:        paths,
				InitialIndex: initialIdx,
				StartNative:  native,
				StartCompare: compare,
				Passthrough:  passthrough,
				CellW:        cellW,
				CellH:        cellH,
			})

			program := tea.NewProgram(model)
			if _, err := program.Run(); err != nil && !errors.Is(err, tea.ErrProgramKilled) {
				return fmt.Errorf("run viewer: %w", err)
			}

			return nil
		},
	}

	rootCommand.Flags().BoolVarP(&showVersion, "version", "v", false, "Print version")
	rootCommand.Flags().BoolVarP(&noGallery, "no-gallery", "G", false, "Do not discover sibling images in directory")
	rootCommand.Flags().BoolVarP(&compare, "compare", "c", false, "Start with before/after compare armed")
	rootCommand.Flags().BoolVarP(&native, "native", "1", false, "Start at 1:1 native pixel zoom")
	rootCommand.Flags().StringVar(&fitSize, "fit-size", "", "Print snug popup W H for <cols>x<rows>[:<cellW>x<cellH>] and exit")
	rootCommand.Flags().IntVar(&thumbMaxPx, "thumb", 0, "Print '<origW> <origH> <base64-png>' thumbnail capped at <maxPx> and exit")
	rootCommand.Flags().IntVarP(&startIndex, "index", "i", 0, "Zero-based starting image index")

	return rootCommand
}

func computeFitPopupSize(spec, imagePath string) (int, int, error) {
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

	imgW, imgH, err := media.Dimensions(imagePath)
	if err != nil {
		return 0, 0, err
	}

	maxW := max(1, min(termCols, int(math.Floor(float64(termCols)*popupMaxRatio))))
	maxH := max(1, min(termRows, int(math.Floor(float64(termRows)*popupMaxRatio))))
	maxCanvasW := max(1, maxW-popupChromeCols)
	maxCanvasH := max(1, maxH-popupChromeRows)

	maxPxW := float64(maxCanvasW * cellW)
	maxPxH := float64(maxCanvasH * cellH)

	// Fill up to ~90% terminal size while preserving the image's aspect ratio so
	// there are no empty bars on either axis.
	scale := math.Min(popupMaxUpscale, math.Min(maxPxW/float64(imgW), maxPxH/float64(imgH)))
	canvasW := max(1, min(maxCanvasW, int(math.Round(float64(imgW)*scale/float64(cellW)))))
	canvasH := max(1, min(maxCanvasH, int(math.Round(float64(imgH)*scale/float64(cellH)))))

	popW := max(min(maxW, minPopupCols), canvasW+popupChromeCols)
	popH := max(min(maxH, minPopupRows), canvasH+popupChromeRows)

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
