package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"

	tea "charm.land/bubbletea/v2"
	"github.com/spf13/cobra"
	"golang.org/x/sys/unix"

	"github.com/zigai/kiv/internal/kitty"
	"github.com/zigai/kiv/internal/media"
	"github.com/zigai/kiv/internal/tui"
)

const ttyPath = "/dev/tty"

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
		Protocol:        o.settings.protocol,
		Framing:         kitty.DetectFraming(cmd.Context()),
	}

	err := o.selectImages(&opts, cmd, args, stdinData)
	if err != nil {
		return err
	}

	needsInput := stdinData != nil || !isTerminal(os.Stdin)
	needsOutput := o.output && !isTerminal(os.Stdout)

	if !needsInput && !needsOutput {
		return o.view(cmd, opts, os.Stdout)
	}

	tty, err := os.OpenFile(ttyPath, os.O_RDWR, 0)
	if err != nil {
		return fmt.Errorf("open terminal: %w", err)
	}
	defer func() { _ = tty.Close() }()

	var programOptions []tea.ProgramOption

	if needsInput {
		programOptions = append(programOptions, tea.WithInput(tty))
	}

	if needsOutput {
		programOptions = append(programOptions, tea.WithOutput(tty))
	}

	return o.view(cmd, opts, tty, programOptions...)
}

func (o *rootOptions) view(
	cmd *cobra.Command,
	opts tui.Options,
	terminal *os.File,
	programOptions ...tea.ProgramOption,
) error {
	fd := int(terminal.Fd())
	opts.CellDetector = func() (int, int) { return kitty.DetectCellPixels(fd) }
	opts.CellW, opts.CellH = opts.CellDetector()

	if opts.Protocol == kitty.ProtocolAuto {
		opts.Protocol = kitty.DetectProtocol(fd, opts.Framing)
		opts.ProtocolFallback = opts.Protocol == kitty.ProtocolHalfblock
	}

	if opts.Protocol == kitty.ProtocolKitty && opts.Framing == kitty.FramingDirect {
		opts.LocalTransport = kitty.ProbeLocalTransport(fd)
	}

	// A closed terminal window must not skip the cleanup in model.Close.
	ctx, stop := signal.NotifyContext(cmd.Context(), unix.SIGHUP)
	defer stop()

	model := tui.NewModel(ctx, opts)
	defer model.Close()

	// Signals arrive through ctx, so Bubble Tea must not race to handle them too.
	programOptions = append(programOptions, tea.WithContext(ctx), tea.WithoutSignalHandler())

	final, err := tea.NewProgram(model, programOptions...).Run()

	closed := ctx.Err() != nil && cmd.Context().Err() == nil
	if closed && errors.Is(err, tea.ErrProgramKilled) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("run viewer: %w", err)
	}

	if finalModel, ok := final.(tui.Model); ok && o.output {
		return printPaths(cmd.OutOrStdout(), finalModel.MarkedPaths())
	}

	return nil
}

func (o *rootOptions) selectImages(
	opts *tui.Options,
	cmd *cobra.Command,
	args []string,
	stdinData []byte,
) error {
	if stdinData != nil {
		img, err := media.LoadBytes(cmd.Context(), tui.StdinPath, stdinData)
		if err != nil {
			return fmt.Errorf("load standard input: %w", err)
		}

		opts.Paths = []string{tui.StdinPath}
		opts.Preloaded = map[string]*media.Image{tui.StdinPath: img}

		return o.selectStart(opts, cmd)
	}

	paths, initialIndex, err := media.Discover(args, media.DiscoverOptions{
		IncludeSiblings: !o.noGallery,
		Recursive:       o.recursive,
		Sort:            o.settings.sort,
		Reverse:         o.reverse,
	})
	if err != nil {
		return fmt.Errorf("discover images: %w", err)
	}

	opts.Paths = paths
	opts.InitialIndex = initialIndex

	return o.selectStart(opts, cmd)
}

func (o *rootOptions) selectStart(opts *tui.Options, cmd *cobra.Command) error {
	if !cmd.Flags().Changed(indexFlag) {
		return nil
	}

	if o.startIndex >= len(opts.Paths) {
		return fmt.Errorf("%w: %d (found %d)", errIndexOutOfRange, o.startIndex, len(opts.Paths))
	}

	opts.InitialIndex = o.startIndex

	return nil
}

func printPaths(out io.Writer, paths []string) error {
	for _, path := range paths {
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
