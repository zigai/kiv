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
	settings viewerSettings,
) error {
	opts := tui.Options{
		StartNative:     o.native,
		StartCompare:    o.compare,
		StartBorderless: o.borderless,
		StartWatch:      o.watch,
		StartBackground: settings.background,
		Protocol:        settings.protocol,
		Passthrough:     kitty.ShouldPassthrough(),
	}

	err := o.selectImages(&opts, cmd, args, stdinData, settings.sort)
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
		opts.Protocol = kitty.DetectProtocol(fd, opts.Passthrough)
		opts.ProtocolFallback = opts.Protocol == kitty.ProtocolHalfblock
	}

	if opts.Protocol == kitty.ProtocolKitty && !opts.Passthrough {
		opts.LocalTransport = kitty.ProbeLocalTransport(fd)
	}

	// A closed terminal window must not skip the cleanup in model.Close.
	ctx, stop := signal.NotifyContext(cmd.Context(), unix.SIGHUP)
	defer stop()

	model := tui.NewModel(opts)
	defer model.Close()

	programOptions = append(programOptions, tea.WithContext(ctx))

	final, err := tea.NewProgram(model, programOptions...).Run()
	if errors.Is(err, tea.ErrProgramKilled) {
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
	sortMode media.SortMode,
) error {
	if stdinData != nil {
		img, err := media.LoadBytes(tui.StdinPath, stdinData)
		if err != nil {
			return fmt.Errorf("load standard input: %w", err)
		}

		opts.Paths = []string{tui.StdinPath}
		opts.Preloaded = map[string]*media.Image{tui.StdinPath: img}

		return nil
	}

	paths, initialIndex, err := media.Discover(args, media.DiscoverOptions{
		IncludeSiblings: !o.noGallery,
		Recursive:       o.recursive,
		Sort:            sortMode,
		Reverse:         o.reverse,
	})
	if err != nil {
		return fmt.Errorf("discover images: %w", err)
	}

	if cmd.Flags().Changed("index") && o.startIndex >= 0 && o.startIndex < len(paths) {
		initialIndex = o.startIndex
	}

	opts.Paths = paths
	opts.InitialIndex = initialIndex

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
