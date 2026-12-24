package cli

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/zigai/naja"
	"golang.org/x/sys/unix"

	"github.com/zigai/kiv/internal/config"
	"github.com/zigai/kiv/internal/keymap"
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

const (
	exitOK          = 0
	exitFailure     = 1
	exitUsage       = 2
	exitInterrupted = 130
)

const (
	flagCompletion = "completion"
	flagConfig     = "config"
	flagFitSize    = "fit-size"
	flagIndex      = "index"
	flagInitConfig = "init-config"
	flagListKeys   = "list-keys"
	flagNoConfig   = "no-config"
	flagThumb      = "thumb"

	shellBash = "bash"
	shellZsh  = "zsh"
	shellFish = "fish"
)

const (
	styleError = "\x1b[1;31m"
	styleDim   = "\x1b[2m"
	styleReset = "\x1b[0m"
)

const longDescription = `Interactive terminal image viewer for the Kitty graphics protocol.

Opens a full-screen viewer on the terminal for the given images and directories.
Terminals without Kitty graphics support get half-block rendering automatically.

Pass - or pipe image data to view an image from standard input. With -o, the
marked image paths are printed to standard output as plain text on exit, so they
can be piped while the viewer stays on the terminal.`

var (
	version = "dev"
	commit  = "none"
	dirty   = ""
)

var (
	errInvalidTerminalSize  = errors.New("invalid terminal size")
	errInvalidDimensionPair = errors.New("expected WxH")
	errIndexOutOfRange      = errors.New("image index out of range")
	errMissingInput         = errors.New("missing required argument <image-or-dir>")
	errTooManyInputs        = errors.New("expected a single image argument")
	errInvalidShell         = errors.New("unsupported shell")
	errValueTooSmall        = errors.New("value too small")
	errUnknownHelpShorthand = errors.New("unknown shorthand flag: 'h' in -h")
)

// usageError marks an invalid invocation, as opposed to a failure while running.
type usageError struct{ err error }

//exhaustruct:optional
type rootOptions struct {
	showVersion bool
	noGallery   bool
	recursive   bool
	sort        string
	reverse     bool
	compare     bool
	native      bool
	watch       bool
	printMarked bool
	borderless  bool
	resizePopup bool
	protocol    string
	background  string
	fitSize     string
	thumbMaxPx  int
	startIndex  int
	configPath  string
	noConfig    bool
	initConfig  bool
	listKeys    bool

	completionShell string

	settings viewerSettings // set once config and flags are resolved
	cfg      config.Config  // loaded from config before starting the viewer
	helpErr  error          // captures write errors from cobra's void HelpFunc
}

// Execute runs kiv with the process arguments and returns its exit code.
func Execute() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, unix.SIGTERM)
	defer stop()

	// Work that cannot be canceled must still yield to a second signal.
	context.AfterFunc(ctx, stop)

	brokenPipe := make(chan os.Signal, 1)

	signal.Notify(brokenPipe, unix.SIGPIPE)
	defer signal.Stop(brokenPipe)

	opts := new(rootOptions)

	cmd, err := opts.command().ExecuteContextC(ctx)
	if err == nil {
		err = opts.helpErr
	}

	return renderError(cmd.ErrOrStderr(), cmd, err, colorEnabled(os.Stderr))
}

func (e usageError) Error() string { return e.err.Error() }

func (e usageError) Unwrap() error { return e.err }

func newRootCommand() *cobra.Command {
	return new(rootOptions).command()
}

func (o *rootOptions) command() *cobra.Command {
	rootCommand := &cobra.Command{
		Use:           "kiv [flags] <image-or-dir>...",
		Short:         "Interactive terminal image viewer for the Kitty graphics protocol",
		Long:          longDescription,
		SilenceUsage:  true,
		SilenceErrors: true,
		CompletionOptions: cobra.CompletionOptions{
			DisableDefaultCmd: true,
		},
		PreRunE: func(cmd *cobra.Command, args []string) error {
			if err := o.validate(cmd, args); err != nil {
				return usageError{err: err}
			}

			return nil
		},
		RunE: o.run,
	}

	// Cobra would otherwise bind -h on every command.
	rootCommand.PersistentFlags().Bool("help", false, "Show help")

	o.addViewerFlags(rootCommand.Flags())
	o.addConfigFlags(rootCommand.Flags())
	o.addActionFlags(rootCommand.Flags())
	rootCommand.MarkFlagsMutuallyExclusive(flagFitSize, flagThumb)
	naja.SetFlagGroupOrder(rootCommand, "Viewer", "Gallery", "Config", "Actions")
	naja.Apply(rootCommand)
	naja.SetFlagGroup(rootCommand.PersistentFlags().Lookup("help"), "Actions")
	renderHelp := rootCommand.HelpFunc()
	rootCommand.SetHelpFunc(func(cmd *cobra.Command, args []string) {
		var buf bytes.Buffer

		orig := cmd.OutOrStdout()
		cmd.SetOut(&buf)
		renderHelp(cmd, args)
		cmd.SetOut(orig)

		if _, err := io.WriteString(orig, buf.String()); err != nil {
			o.helpErr = fmt.Errorf("print help: %w", err)
		}
	})
	rootCommand.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		if errors.Is(err, pflag.ErrHelp) {
			return usageError{err: errUnknownHelpShorthand}
		}

		return usageError{err: err}
	})

	for name, values := range map[string][]string{
		"sort":         {"name", "mtime", "size", "none"},
		"protocol":     {"auto", "kitty", "halfblock"},
		"bg":           {"dark", "light", "checker"},
		flagCompletion: {shellBash, shellZsh, shellFish},
	} {
		complete := cobra.FixedCompletions(values, cobra.ShellCompDirectiveNoFileComp)
		if err := rootCommand.RegisterFlagCompletionFunc(name, complete); err != nil {
			panic(fmt.Sprintf("register completion for --%s: %v", name, err))
		}
	}

	return rootCommand
}

func (o *rootOptions) addViewerFlags(flags *pflag.FlagSet) {
	flags.BoolVarP(&o.watch, "watch", "w", false, "Reload image when file changes")
	flags.BoolVarP(&o.printMarked, "output", "o", false, "Print marked paths to stdout on exit")
	flags.BoolVar(&o.borderless, "borderless", false, "Hide border and footer on startup")
	flags.BoolVar(
		&o.resizePopup,
		"resize-popup",
		true,
		"Resize tmux popup to match each image and zoom",
	)
	flags.BoolVar(&o.native, "native", false, "Start at 1:1 native pixel zoom")
	flags.BoolVarP(&o.compare, "compare", "c", false, "Start with before/after compare armed")
	flags.StringVar(&o.background, "bg", "dark", "Set background")
	flags.StringVar(&o.protocol, "protocol", "auto", "Set graphics protocol")
	flags.BoolVarP(&o.recursive, "recursive", "r", false, "Discover images in subdirectories")
	flags.StringVarP(&o.sort, "sort", "s", "name", "Sort discovered images")
	flags.BoolVar(&o.reverse, "reverse", false, "Reverse discovered sort order")
	flags.IntVarP(&o.startIndex, flagIndex, "i", 0, "Start at image index (>= 0)")
	flags.BoolVar(&o.noGallery, "no-gallery", false, "Disable sibling image discovery")

	setMetavar(flags, "bg", "<dark|light|checker>")
	setMetavar(flags, "protocol", "<auto|kitty|halfblock>")
	setMetavar(flags, "sort", "<name|mtime|size|none>")
	setMetavar(flags, flagIndex, "<n>")
	setFlagGroup(flags, "Viewer",
		"watch", "output", "borderless", "resize-popup", "native", "compare", "bg", "protocol")
	setFlagGroup(flags, "Gallery", "recursive", "sort", "reverse", flagIndex, "no-gallery")
}

func (o *rootOptions) addConfigFlags(flags *pflag.FlagSet) {
	flags.StringVar(&o.configPath, flagConfig, "", "Load extra config file")
	flags.BoolVar(&o.noConfig, flagNoConfig, false, "Ignore config files on disk")
	flags.BoolVar(&o.initConfig, flagInitConfig, false, "Write default config file")
	flags.BoolVar(&o.listKeys, flagListKeys, false, "List all keybinding actions and active keys")

	setMetavar(flags, flagConfig, "<path>")
	setFlagGroup(flags, "Config", flagConfig, flagNoConfig, flagInitConfig, flagListKeys)
}

func (o *rootOptions) addActionFlags(flags *pflag.FlagSet) {
	flags.StringVar(
		&o.fitSize,
		flagFitSize,
		"",
		"Print popup dimensions for terminal",
	)
	flags.IntVar(
		&o.thumbMaxPx,
		flagThumb,
		0,
		"Print '<w> <h> <base64-png>' (>= 1)",
	)
	flags.StringVar(&o.completionShell, flagCompletion, "", "Print shell completion script")
	flags.BoolVarP(&o.showVersion, "version", "V", false, "Print version")

	setMetavar(flags, flagFitSize, "<cols>x<rows>")
	setMetavar(flags, flagThumb, "<px>")
	setMetavar(flags, flagCompletion, "<bash|zsh|fish>")
	setFlagGroup(flags, "Actions", flagFitSize, flagThumb, flagCompletion, "version")
}

func setMetavar(flags *pflag.FlagSet, name string, metavar string) {
	flag := flags.Lookup(name)
	if flag == nil {
		panic("unknown flag --" + name)
	}

	naja.SetMetavar(flag, metavar)
}

func setFlagGroup(flags *pflag.FlagSet, group string, names ...string) {
	for _, name := range names {
		naja.SetFlagGroup(flags.Lookup(name), group)
	}
}

// validate rejects every invalid invocation before any input is read.
func (o *rootOptions) validate(cmd *cobra.Command, args []string) error {
	if err := cmd.ValidateRequiredFlags(); err != nil {
		return fmt.Errorf("missing flags: %w", err)
	}

	if err := cmd.ValidateFlagGroups(); err != nil {
		return fmt.Errorf("conflicting flags: %w", err)
	}

	if cmd.Flags().Changed(flagCompletion) {
		switch o.completionShell {
		case shellBash, shellZsh, shellFish:
		default:
			return fmt.Errorf("%w %q (want bash, zsh, or fish)", errInvalidShell, o.completionShell)
		}
	}

	if o.showVersion || o.completionShell != "" || o.initConfig || o.listKeys {
		return nil
	}

	settings, err := o.viewerSettings()
	if err != nil {
		return err
	}

	o.settings = settings

	if err := o.validateBounds(cmd.Flags()); err != nil {
		return err
	}

	return validateArgs(cmd.Flags(), args)
}

func (o *rootOptions) validateBounds(flags *pflag.FlagSet) error {
	if flags.Changed(flagThumb) && o.thumbMaxPx < 1 {
		return fmt.Errorf("%w for --%s: %d (want >= 1)", errValueTooSmall, flagThumb, o.thumbMaxPx)
	}

	if flags.Changed(flagIndex) && o.startIndex < 0 {
		return fmt.Errorf("%w for --%s: %d (want >= 0)", errValueTooSmall, flagIndex, o.startIndex)
	}

	if flags.Changed(flagFitSize) {
		_, _, err := parseGrid(o.fitSize)

		return err
	}

	return nil
}

func validateArgs(flags *pflag.FlagSet, args []string) error {
	if len(args) <= 1 {
		return nil
	}

	if slices.Contains(args, stdinArg) {
		return errStdinMixed
	}

	if flags.Changed(flagFitSize) || flags.Changed(flagThumb) {
		return fmt.Errorf("%w, got %d", errTooManyInputs, len(args))
	}

	return nil
}

func (o *rootOptions) run(cmd *cobra.Command, args []string) error {
	// Without a handler, writing to a closed pipe kills the process instead of
	// returning EPIPE. Child processes would inherit an ignored signal, but not this.
	brokenPipe := make(chan os.Signal, 1)

	signal.Notify(brokenPipe, unix.SIGPIPE)
	defer signal.Stop(brokenPipe)

	if o.showVersion {
		if _, err := fmt.Fprintln(cmd.OutOrStdout(), versionText()); err != nil {
			return fmt.Errorf("print version: %w", err)
		}

		return nil
	}

	if o.completionShell != "" {
		return o.printCompletion(cmd)
	}

	if o.initConfig {
		return o.writeDefaultConfig(cmd)
	}

	if o.listKeys {
		return o.printKeys(cmd)
	}

	if err := o.loadConfig(cmd); err != nil {
		return err
	}

	stdinData, err := readStdinImage(cmd.Context(), cmd.InOrStdin(), args)
	if err != nil {
		return err
	}

	switch {
	case len(args) == 0 && stdinData == nil:
		return usageError{err: errMissingInput}
	case cmd.Flags().Changed(flagFitSize):
		return o.printFitSize(cmd, args, stdinData)
	case cmd.Flags().Changed(flagThumb):
		return o.printThumbnail(cmd, args, stdinData)
	default:
		return o.runViewer(cmd, args, stdinData)
	}
}

func (o *rootOptions) writeDefaultConfig(cmd *cobra.Command) error {
	path, err := config.Init(config.Options{Path: o.configPath, NoConfig: o.noConfig})
	if err != nil {
		// config.Init names the failing step already.
		return err //nolint:wrapcheck // wrapped at the config boundary
	}

	if _, err := fmt.Fprintln(cmd.OutOrStdout(), path); err != nil {
		return fmt.Errorf("print config path: %w", err)
	}

	return nil
}

func (o *rootOptions) printKeys(cmd *cobra.Command) error {
	cfg, err := config.Load(config.Options{Path: o.configPath, NoConfig: o.noConfig})
	if err != nil {
		// config.Load names the failing step already.
		return err //nolint:wrapcheck // wrapped at the config boundary
	}

	km, err := cfg.Keys.Compile()
	if err != nil {
		// Compile names the failing step already.
		return err //nolint:wrapcheck // wrapped at the config boundary
	}

	type keyRow struct{ name, keys, desc string }

	scopes := keyListScopes()
	sections := make([][]keyRow, len(scopes))

	var nameWidth, keysWidth int

	for i, scope := range scopes {
		for _, spec := range keymap.ScopeSpecs(scope) {
			row := keyRow{
				name: spec.Name,
				keys: km.FormatBindings(scope, spec.Action),
				desc: spec.Description,
			}
			nameWidth = max(nameWidth, len(row.name))
			keysWidth = max(keysWidth, utf8.RuneCountInString(row.keys))
			sections[i] = append(sections[i], row)
		}
	}

	var b strings.Builder

	for i, scope := range scopes {
		if i > 0 {
			b.WriteByte('\n')
		}

		fmt.Fprintf(&b, "[keys.%s]\n", scope)

		for _, row := range sections[i] {
			keysPad := strings.Repeat(" ", keysWidth-utf8.RuneCountInString(row.keys))
			fmt.Fprintf(&b, "  %-*s  %s%s  %s\n", nameWidth, row.name, row.keys, keysPad, row.desc)
		}
	}

	if _, err := io.WriteString(cmd.OutOrStdout(), b.String()); err != nil {
		return fmt.Errorf("print keys: %w", err)
	}

	return nil
}

// keyListScopes puts the global fallback scope after the scopes it backs up.
func keyListScopes() []keymap.Scope {
	scopes := slices.DeleteFunc(keymap.AllScopes(), func(s keymap.Scope) bool {
		return s == keymap.ScopeGlobal
	})

	return append(scopes, keymap.ScopeGlobal)
}

func (o *rootOptions) loadConfig(cmd *cobra.Command) error {
	cfg, err := config.Load(config.Options{
		Path:     o.configPath,
		NoConfig: o.noConfig,
	})
	if err != nil {
		// config.Load names the failing step already.
		return err //nolint:wrapcheck // wrapped at the config boundary
	}

	o.cfg = cfg
	o.applyConfig(cmd.Flags(), cfg)

	settings, err := o.viewerSettings()
	if err != nil {
		return err
	}

	o.settings = settings

	return nil
}

func (o *rootOptions) applyConfig(flags *pflag.FlagSet, cfg config.Config) {
	if !flags.Changed("watch") {
		o.watch = cfg.Viewer.Watch
	}

	if !flags.Changed("borderless") {
		o.borderless = cfg.Viewer.Borderless
	}

	if !flags.Changed("resize-popup") {
		o.resizePopup = cfg.Viewer.ResizePopup
	}

	if !flags.Changed("native") {
		o.native = cfg.Viewer.Native
	}

	if !flags.Changed("compare") {
		o.compare = cfg.Viewer.Compare
	}

	if !flags.Changed("bg") {
		o.background = cfg.Viewer.BG
	}

	if !flags.Changed("protocol") {
		o.protocol = cfg.Viewer.Protocol
	}

	if !flags.Changed("recursive") {
		o.recursive = cfg.Gallery.Recursive
	}

	if !flags.Changed("sort") {
		o.sort = cfg.Gallery.Sort
	}

	if !flags.Changed("reverse") {
		o.reverse = cfg.Gallery.Reverse
	}

	if !flags.Changed("no-gallery") {
		o.noGallery = cfg.Gallery.NoGallery
	}
}

func (o *rootOptions) printCompletion(cmd *cobra.Command) error {
	var err error

	switch out := cmd.OutOrStdout(); o.completionShell {
	case shellBash:
		err = cmd.GenBashCompletionV2(out, true)
	case shellZsh:
		err = cmd.GenZshCompletion(out)
	case shellFish:
		err = cmd.GenFishCompletion(out, true)
	}

	if err != nil {
		return fmt.Errorf("print %s completion: %w", o.completionShell, err)
	}

	return nil
}

func (o *rootOptions) printFitSize(cmd *cobra.Command, args []string, stdinData []byte) error {
	chromeCols, chromeRows := popupChromeCols, popupChromeRows
	if o.borderless {
		chromeCols, chromeRows = 0, 0
	}

	var (
		imgW, imgH int
		err        error
	)

	if stdinData != nil {
		imgW, imgH, err = media.DimensionsBytes(cmd.Context(), stdinData)
	} else {
		imgW, imgH, err = media.Dimensions(cmd.Context(), args[0])
	}

	if err != nil {
		return fmt.Errorf("read image dimensions: %w", err)
	}

	w, h, err := fitPopupSize(o.fitSize, imgW, imgH, 0, 0, chromeCols, chromeRows)
	if err != nil {
		return err
	}

	if _, err := fmt.Fprintf(cmd.OutOrStdout(), "%d %d\n", w, h); err != nil {
		return fmt.Errorf("print popup size: %w", err)
	}

	return nil
}

func (o *rootOptions) printThumbnail(
	cmd *cobra.Command,
	args []string,
	stdinData []byte,
) error {
	var (
		ctx        = cmd.Context()
		imgW, imgH int
		pngBytes   []byte
		err        error
	)

	if stdinData != nil {
		imgW, imgH, pngBytes, err = media.ThumbnailBytes(ctx, stdinData, o.thumbMaxPx)
	} else {
		imgW, imgH, pngBytes, err = media.Thumbnail(ctx, args[0], o.thumbMaxPx)
	}

	if err != nil {
		return fmt.Errorf("create thumbnail: %w", err)
	}

	encoded := base64.StdEncoding.EncodeToString(pngBytes)

	if _, err := fmt.Fprintf(cmd.OutOrStdout(), "%d %d %s\n", imgW, imgH, encoded); err != nil {
		return fmt.Errorf("print thumbnail: %w", err)
	}

	return nil
}

func fitPopupSize(
	spec string,
	imgW int,
	imgH int,
	zoom float64,
	zoomHeight int,
	chromeCols int,
	chromeRows int,
) (int, int, error) {
	termCols, termRows, err := parseGrid(spec)
	if err != nil {
		return 0, 0, err
	}

	cellW, cellH := fallbackCellW, fallbackCellH

	_, cellPart, _ := strings.Cut(spec, ":")
	if cw, ch, err := parsePair(cellPart); err == nil && cw > 0 && ch > 0 {
		cellW, cellH = cw, ch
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

	popupW := max(min(maxW, minPopupCols), canvasW+chromeCols)
	popupH := max(min(maxH, minPopupRows), canvasH+chromeRows)

	// Zooming past the fitted canvas jumps straight to the zoomed size, so
	// further zoom steps do not resize the popup again.
	if float64(imgW)*zoom > float64(canvasW*cellW) || float64(imgH)*zoom > float64(canvasH*cellH) {
		return maxW, min(maxH, max(popupH, termRows*zoomHeight/100)), nil
	}

	return min(maxW, popupW), min(maxH, popupH), nil
}

func parseGrid(spec string) (int, int, error) {
	gridPart, _, _ := strings.Cut(spec, ":")

	cols, rows, err := parsePair(gridPart)
	if err != nil {
		return 0, 0, fmt.Errorf("%w %q: %w", errInvalidTerminalSize, spec, err)
	}

	if cols <= 0 || rows <= 0 {
		return 0, 0, fmt.Errorf("%w %q: want positive numbers", errInvalidTerminalSize, spec)
	}

	return cols, rows, nil
}

func parsePair(s string) (int, int, error) {
	a, b, ok := strings.Cut(s, "x")
	if !ok {
		return 0, 0, fmt.Errorf("%w, got %q", errInvalidDimensionPair, s)
	}

	w, err := strconv.Atoi(a)
	if err != nil {
		return 0, 0, fmt.Errorf("%w %q: %w", errInvalidDimensionPair, s, err)
	}

	h, err := strconv.Atoi(b)
	if err != nil {
		return 0, 0, fmt.Errorf("%w %q: %w", errInvalidDimensionPair, s, err)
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

// renderError reports err on errOut and returns the exit code for it.
func renderError(errOut io.Writer, cmd *cobra.Command, err error, useColor bool) int {
	switch {
	case err == nil, errors.Is(err, syscall.EPIPE):
		return exitOK
	case errors.Is(err, context.Canceled) && cmd.Context().Err() != nil:
		return exitInterrupted
	}

	prefix := "kiv:"
	if useColor {
		prefix = styleError + prefix + styleReset
	}

	usageErr, ok := errors.AsType[usageError](err)
	if !ok {
		_, _ = fmt.Fprintf(errOut, "%s %v\n", prefix, err) // there is nowhere left to report to

		return exitFailure
	}

	hint := fmt.Sprintf("Run '%s --help' for details.", cmd.CommandPath())
	if useColor {
		hint = styleDim + hint + styleReset
	}

	_, _ = fmt.Fprintf(errOut, "%s %v\n\nUsage: %s\n\n%s\n", prefix, usageErr, cmd.UseLine(), hint)

	return exitUsage
}

func colorEnabled(file *os.File) bool {
	return isTerminal(file) && os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb"
}
