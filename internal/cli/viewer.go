package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/sys/unix"

	"github.com/zigai/kiv/internal/kitty"
	"github.com/zigai/kiv/internal/media"
	"github.com/zigai/kiv/internal/tui"
)

const ttyPath = "/dev/tty"

var errMultilineMarkedPath = errors.New("marked path contains newline")

type viewerSettings struct {
	sort       media.SortMode
	protocol   kitty.Protocol
	background media.Background
}

func (o *rootOptions) viewerSettings() (viewerSettings, error) {
	sortMode, err := media.ParseSortMode(o.sort)
	if err != nil {
		return viewerSettings{}, fmt.Errorf("parse --sort: %w", err)
	}

	protocol, err := kitty.ParseProtocol(o.protocol)
	if err != nil {
		return viewerSettings{}, fmt.Errorf("parse --protocol: %w", err)
	}

	background, err := media.ParseBackground(o.background)
	if err != nil {
		return viewerSettings{}, fmt.Errorf("parse --bg: %w", err)
	}

	return viewerSettings{sort: sortMode, protocol: protocol, background: background}, nil
}

func (o *rootOptions) runViewer(
	cmd *cobra.Command,
	args []string,
	stdinData []byte,
) error {
	opts := tui.Options{
		StartNative:     o.native,
		StartCompare:    o.compare,
		StartBorderless: o.borderless,
		StartWatch:      o.watch,
		StartBackground: o.settings.background,
		Keys:            &o.cfg.Keys,
		Theme:           &o.cfg.Theme,
		ZoomStep:        o.cfg.Viewer.ZoomStep,
		PanStep:         o.cfg.Viewer.PanStep,
		FinePanStep:     o.cfg.Viewer.FinePanStep,
		NoAutoplay:      !o.cfg.Viewer.Autoplay,
		NoConfirmTrash:  !o.cfg.Actions.ConfirmTrash,
		Protocol:        o.settings.protocol,
	}

	if len(o.cfg.Actions.Opener) > 0 {
		opts.Opener = tui.NewExternalOpener(o.cfg.Actions.Opener)
	}

	// Images load while the terminal is probed, and nothing needs them after the
	// viewer has closed.
	loadCtx, cancelLoads := context.WithCancel(cmd.Context())
	defer cancelLoads()

	err := o.selectImages(loadCtx, &opts, cmd, args, stdinData)
	if err != nil {
		return err
	}

	needsTTYInput := stdinData != nil || !isTerminal(os.Stdin)
	needsTTYOutput := o.printMarked && !isTerminal(os.Stdout)

	if !needsTTYInput && !needsTTYOutput {
		return o.view(cmd, opts, os.Stdout, os.Stdin, os.Stdout)
	}

	tty, err := os.OpenFile(ttyPath, os.O_RDWR, 0)
	if err != nil {
		return fmt.Errorf("open terminal: %w", err)
	}
	defer func() { _ = tty.Close() }()

	input, output := os.Stdin, os.Stdout

	if needsTTYInput {
		input = tty
	}

	if needsTTYOutput {
		output = tty
	}

	return o.view(cmd, opts, tty, input, output)
}

func (o *rootOptions) view(
	cmd *cobra.Command,
	opts tui.Options,
	terminal *os.File,
	input *os.File,
	output *os.File,
) error {
	// A closed terminal window must not skip the cleanup in model.Close.
	ctx, stop := signal.NotifyContext(cmd.Context(), unix.SIGHUP)
	defer stop()

	fd := int(terminal.Fd())
	size := kitty.DetectWindowSize(fd)
	opts.Width, opts.Height = size.Cols, size.Rows
	opts.CellW, opts.CellH = size.CellW, size.CellH
	opts.CellDetector = func() (int, int) { return kitty.DetectCellPixels(fd) }

	tmux := kitty.DetectTmux(ctx)
	opts.Framing = tmux.Framing
	opts.MaxUploadBytes = tmux.MaxImageBytes

	if o.resizePopup && tmux.PopupPane != "" {
		opts.ResizePopup = newTmuxPopupResizer(tmux.PopupPane, o.cfg.Viewer.ZoomPopupHeight, nil)
	}

	caps := kitty.ProbeTerminal(fd, opts.Protocol, opts.Framing)
	opts.ProtocolFallback = opts.Protocol == kitty.ProtocolAuto &&
		caps.Protocol == kitty.ProtocolHalfblock
	opts.Protocol = caps.Protocol
	opts.LocalTransport = caps.SupportsLocalTransport
	opts.SHMTransport = caps.SupportsSHMTransport
	opts.Loader = func(ctx context.Context, path string) (*media.Image, error) {
		return media.LoadWithOptions(
			ctx,
			path,
			media.LoadOptions{LazyFilePNG: caps.SupportsLocalTransport},
		)
	}

	writer := newTermWriter(output)
	programCtx, cancelProgram := context.WithCancel(ctx)

	defer cancelProgram()

	opts.WriteRaw = writer.writeRaw
	opts.QuitFast = cancelProgram

	model := tui.NewModel(ctx, opts)
	defer model.Close()

	err := runModel(programCtx, model, input, writer, fd)
	if err == nil {
		err = cmd.Context().Err()
	}

	if err != nil {
		return fmt.Errorf("run viewer: %w", err)
	}

	if o.printMarked && model.Quitting() {
		return printPaths(cmd.OutOrStdout(), model.MarkedPaths())
	}

	return nil
}

func (o *rootOptions) selectImages(
	ctx context.Context,
	opts *tui.Options,
	cmd *cobra.Command,
	args []string,
	stdinData []byte,
) error {
	if stdinData != nil {
		img, err := media.LoadBytes(ctx, tui.StdinPath, stdinData)
		if err != nil {
			return fmt.Errorf("load standard input: %w", err)
		}

		opts.Paths = []string{tui.StdinPath}
		opts.Preloaded = map[string]*media.Image{tui.StdinPath: img}

		return o.selectStart(opts, cmd)
	}

	discover := media.DiscoverOptions{
		IncludeSiblings: !o.noGallery,
		Recursive:       o.recursive,
		Sort:            o.settings.sort,
		Reverse:         o.reverse,
	}
	opts.Discover = discover

	// A single image shows up while the rest of its directory is listed.
	if len(args) == 1 && !cmd.Flags().Changed(flagIndex) {
		path, isDir, err := media.ResolvePath(args[0])
		if err != nil {
			return fmt.Errorf("discover images: %w", err)
		}

		if !isDir {
			opts.Paths = []string{path}
			opts.InitialIndex = 0
			opts.InitialLoad = o.startInitialLoad(ctx, path)

			if discover.IncludeSiblings {
				opts.SiblingsLoad = startSiblingDiscovery(ctx, path, discover)
			}

			return nil
		}
	}

	paths, initialIndex, err := media.Discover(ctx, args, discover)
	if err != nil {
		return fmt.Errorf("discover images: %w", err)
	}

	opts.Paths = paths
	opts.InitialIndex = initialIndex

	err = o.selectStart(opts, cmd)
	if err != nil {
		return err
	}

	opts.InitialLoad = o.startInitialLoad(ctx, paths[opts.InitialIndex])

	return nil
}

func (o *rootOptions) startInitialLoad(ctx context.Context, path string) <-chan tui.LoadResult {
	// The terminal is not probed yet. A lazy PNG reads its bytes once something
	// needs them, so the guess costs nothing when the terminal cannot read files.
	lazy := o.settings.protocol != kitty.ProtocolHalfblock &&
		kitty.SupportsLocalTransport(kitty.FramingDirect)
	result := make(chan tui.LoadResult, 1)

	go func() {
		img, err := media.LoadWithOptions(ctx, path, media.LoadOptions{LazyFilePNG: lazy})
		result <- tui.LoadResult{Image: img, Err: err}
	}()

	return result
}

func startSiblingDiscovery(
	ctx context.Context,
	path string,
	opts media.DiscoverOptions,
) <-chan []string {
	siblings := make(chan []string, 1)

	go func() {
		defer close(siblings)

		// Only cancellation fails, and then nothing waits for the result.
		paths, _, err := media.DiscoverSiblings(ctx, path, opts)
		if err == nil {
			siblings <- paths
		}
	}()

	return siblings
}

func (o *rootOptions) selectStart(opts *tui.Options, cmd *cobra.Command) error {
	if !cmd.Flags().Changed(flagIndex) {
		return nil
	}

	if o.startIndex >= len(opts.Paths) {
		return usageError{
			err: fmt.Errorf("%w: %d (found %d)", errIndexOutOfRange, o.startIndex, len(opts.Paths)),
		}
	}

	opts.InitialIndex = o.startIndex

	return nil
}

func printPaths(out io.Writer, paths []string) error {
	for _, path := range paths {
		if strings.ContainsAny(path, "\r\n") {
			return fmt.Errorf("%w: %q", errMultilineMarkedPath, path)
		}

		if _, err := fmt.Fprintln(out, path); err != nil {
			return fmt.Errorf("print marked paths: %w", err)
		}
	}

	return nil
}

func isTerminal(file *os.File) bool {
	_, err := unix.IoctlGetWinsize(int(file.Fd()), unix.TIOCGWINSZ)

	return err == nil
}
