package cli

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/zigai/kiv/internal/tui"
)

var errDecode = errors.New("broken image")

type brokenPipeWriter struct{}

func (brokenPipeWriter) Write([]byte) (int, error) {
	return 0, &os.PathError{Op: "write", Path: "/dev/stdout", Err: syscall.EPIPE}
}

// untouchedReader fails the test when anything reads it.
type untouchedReader struct{ t *testing.T }

func (r untouchedReader) Read([]byte) (int, error) {
	r.t.Error("standard input was read")

	return 0, io.EOF
}

func TestMain(m *testing.M) {
	cobra.EnableCommandSorting = false

	_ = os.Setenv("XDG_CONFIG_HOME", "/nonexistent-kiv-test-xdg")
	_ = os.Setenv("XDG_CONFIG_DIRS", "/nonexistent-kiv-test-xdg")

	os.Exit(m.Run())
}

func TestHelpIsOnlyBoundToTheLongFlag(t *testing.T) {
	stdout, stderr, code := runCLI(t, nil, "--help")
	if code != 0 || stderr != "" {
		t.Fatalf("--help: code = %d, stderr = %q", code, stderr)
	}

	for _, want := range []string{"Usage:", "kiv [flags]", "--help", "Show help"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("--help is missing %q in:\n%s", want, stdout)
		}
	}

	if strings.Contains(stdout, "-h,") {
		t.Errorf("--help binds -h in:\n%s", stdout)
	}

	for _, args := range [][]string{{"-h"}, {"-rh"}, {"completion", "bash", "-h"}} {
		stdout, stderr, code := runCLI(t, nil, args...)
		if code != 2 || stdout != "" || !strings.Contains(stderr, "unknown shorthand flag: 'h'") {
			t.Errorf("%v: code = %d, stdout = %q, stderr = %q", args, code, stdout, stderr)
		}
	}
}

func TestHelpGroupsCoverEveryFlag(t *testing.T) {
	cmd := newRootCommand()
	cmd.InitDefaultHelpFlag()

	grouped := make(map[string]bool)

	for _, group := range rootFlagGroups {
		for _, name := range group.names {
			if grouped[name] {
				t.Errorf("flag --%s listed in multiple help groups", name)
			}

			grouped[name] = true
		}
	}

	visit := func(f *pflag.Flag) {
		if !f.Hidden && !grouped[f.Name] {
			t.Errorf("visible flag --%s is missing from rootFlagGroups", f.Name)
		}
	}
	cmd.Flags().VisitAll(visit)
	cmd.PersistentFlags().VisitAll(visit)

	stdout, stderr, code := runCLI(t, nil, "--help")
	if code != 0 || stderr != "" {
		t.Fatalf("--help: code = %d, stderr = %q", code, stderr)
	}

	prev := -1

	for _, heading := range []string{"\nViewer:\n", "\nGallery:\n", "\nConfig:\n", "\nActions:\n", "--help"} {
		idx := strings.Index(stdout, heading)
		if idx <= prev {
			t.Errorf("expected %q after offset %d in:\n%s", heading, prev, stdout)
		}

		prev = idx
	}

	for _, rawType := range []string{" string ", " int "} {
		if strings.Contains(stdout, rawType) {
			t.Errorf("raw pflag type %q leaked into --help:\n%s", rawType, stdout)
		}
	}
}

func TestInvalidInvocationsAreUsageErrors(t *testing.T) {
	for _, test := range []struct {
		args []string
		want string
	}{
		{[]string{"-v"}, "'v'"},
		{[]string{"-G", "a.png"}, "'G'"},
		{[]string{"-1", "a.png"}, "'1'"},
		{[]string{"--bogus"}, "--bogus"},
		{[]string{"--sort=bogus", "a.png"}, "bogus"},
		{[]string{"--protocol=bogus", "a.png"}, "bogus"},
		{[]string{"--bg=bogus", "a.png"}, "bogus"},
		{[]string{"--thumb", "0", "a.png"}, "--thumb"},
		{[]string{"--thumb", "many", "a.png"}, "many"},
		{[]string{"--index", "-1", "a.png"}, "--index"},
		{[]string{"--fit-size", "80x24", "--thumb", "10", "a.png"}, "fit-size thumb"},
		{[]string{"--version", "--fit-size", "80x24", "--thumb", "10"}, "fit-size thumb"},
		{[]string{"--fit-size", "", "a.png"}, "invalid terminal size"},
		{[]string{"--fit-size", "80", "a.png"}, "invalid terminal size"},
		{[]string{"--fit-size", "80xtall", "a.png"}, "invalid terminal size"},
		{[]string{"--fit-size", "0x24", "-"}, "invalid terminal size"},
		{[]string{"--fit-size", "80x24", "a.png", "b.png"}, "single image"},
		{[]string{"--thumb", "10", "a.png", "b.png"}, "single image"},
		{[]string{"-", "a.png"}, "cannot combine -"},
		{[]string{"--completion", "tcsh"}, "tcsh"},
		{[]string{"--completion", ""}, "unsupported shell"},
	} {
		stdout, stderr, code := runCLI(t, untouchedReader{t: t}, test.args...)
		if code != 2 || stdout != "" {
			t.Errorf("%q: code = %d, stdout = %q, want a usage error", test.args, code, stdout)
		}

		problem, rest, _ := strings.Cut(stderr, "\n")
		if !strings.HasPrefix(problem, "kiv: ") || !strings.Contains(problem, test.want) ||
			!strings.Contains(rest, "Usage: kiv [flags]") {
			t.Errorf("%q: stderr = %q, want %q named first", test.args, stderr, test.want)
		}
	}
}

func TestMissingInputIsAUsageError(t *testing.T) {
	device, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = device.Close() })

	for name, stdin := range map[string]io.Reader{
		"character device": device,
		"empty pipe":       strings.NewReader(""),
	} {
		stdout, stderr, code := runCLI(t, stdin)
		if code != 2 || stdout != "" || !strings.Contains(stderr, "<image-or-dir>") {
			t.Errorf("%s: code = %d, stdout = %q, stderr = %q", name, code, stdout, stderr)
		}
	}
}

func TestGenerateCompletion(t *testing.T) {
	for shell, want := range map[string]string{
		"bash": "__start_kiv",
		"zsh":  "#compdef kiv",
		"fish": "complete -c kiv",
	} {
		stdout, stderr, code := runCLI(t, untouchedReader{t: t}, "--completion", shell)
		if code != 0 || stderr != "" || !strings.Contains(stdout, want) {
			t.Errorf("%s: code = %d, stderr = %q, want %q on stdout", shell, code, stderr, want)
		}
	}
}

func TestFlagValuesAreCompleted(t *testing.T) {
	for flag, want := range map[string]string{
		"--sort":       "name\nmtime\nsize\nnone\n:4\n",
		"--protocol":   "auto\nkitty\nhalfblock\n:4\n",
		"--bg":         "dark\nlight\nchecker\n:4\n",
		"--completion": "bash\nzsh\nfish\n:4\n",
	} {
		stdout, _, code := runCLI(t, nil, "__complete", flag, "")
		if code != 0 || stdout != want {
			t.Errorf("%s: code = %d, stdout = %q, want %q", flag, code, stdout, want)
		}
	}
}

func TestStartIndexMustExist(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a.png", "b.png"} {
		if err := os.WriteFile(filepath.Join(dir, name), pngBytes(t, 4, 4), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	for _, test := range []struct {
		stdin io.Reader
		args  []string
		want  string
	}{
		{nil, []string{"--index", "2", dir}, "kiv: image index out of range: 2 (found 2)"},
		{
			bytes.NewReader(pngBytes(t, 4, 4)),
			[]string{"-i1", "-"},
			"kiv: image index out of range: 1 (found 1)",
		},
	} {
		stdout, stderr, code := runCLI(t, test.stdin, test.args...)
		if code != 2 || stdout != "" || !strings.Contains(stderr, test.want) ||
			!strings.Contains(stderr, "Usage:") {
			t.Errorf("%v: code = %d, stdout = %q, stderr = %q", test.args, code, stdout, stderr)
		}
	}

	var (
		opts   rootOptions
		viewer tui.Options
	)

	cmd := opts.command()
	if err := cmd.ParseFlags([]string{"--index", "1"}); err != nil {
		t.Fatal(err)
	}

	if err := opts.selectImages(t.Context(), &viewer, cmd, []string{dir}, nil); err != nil {
		t.Fatal(err)
	}

	if viewer.InitialIndex != 1 {
		t.Fatalf("initial index = %d, want the last image", viewer.InitialIndex)
	}
}

func TestNoGalleryKeepsOnlyTheNamedImage(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a.png", "b.png"} {
		if err := os.WriteFile(filepath.Join(dir, name), pngBytes(t, 4, 4), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	for _, test := range []struct {
		flags []string
		want  int
	}{{nil, 2}, {[]string{"--no-gallery"}, 1}} {
		var (
			opts   rootOptions
			viewer tui.Options
		)

		cmd := opts.command()
		if err := cmd.ParseFlags(test.flags); err != nil {
			t.Fatal(err)
		}

		imagePath := filepath.Join(dir, "a.png")
		if err := opts.selectImages(
			t.Context(),
			&viewer,
			cmd,
			[]string{imagePath},
			nil,
		); err != nil {
			t.Fatal(err)
		}

		paths := viewer.Paths
		if viewer.SiblingsLoad != nil {
			paths = <-viewer.SiblingsLoad
		}

		if len(paths) != test.want {
			t.Errorf("%v: paths = %v, want %d", test.flags, paths, test.want)
		}
	}
}

func TestRenderError(t *testing.T) {
	const usage = "kiv: broken image\n\nUsage: kiv [flags] <image-or-dir>...\n\n" +
		"Run 'kiv --help' for details.\n"

	const colorUsage = "\x1b[1;31mkiv:\x1b[0m broken image\n\n" +
		"Usage: kiv [flags] <image-or-dir>...\n\n" +
		"\x1b[2mRun 'kiv --help' for details.\x1b[0m\n"

	interrupted := fmt.Errorf("load: %w", context.Canceled)

	for _, test := range []struct {
		name     string
		canceled bool
		err      error
		useColor bool
		code     int
		want     string
	}{
		{"success", false, nil, true, 0, ""},
		{"broken pipe", false, fmt.Errorf("print: %w", syscall.EPIPE), true, 0, ""},
		{"interrupted", true, interrupted, true, 130, ""},
		{"other cancellation", false, interrupted, false, 1, "kiv: load: context canceled\n"},
		{"failure", false, errDecode, false, 1, "kiv: broken image\n"},
		{"color failure", false, errDecode, true, 1, "\x1b[1;31mkiv:\x1b[0m broken image\n"},
		{"usage", false, usageError{err: errDecode}, false, 2, usage},
		{"color usage", false, usageError{err: errDecode}, true, 2, colorUsage},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			if test.canceled {
				cancel()
			}

			var stdout, stderr bytes.Buffer

			cmd := newRootCommand()
			cmd.SetOut(&stdout)
			cmd.SetContext(ctx)

			code := renderError(&stderr, cmd, test.err, test.useColor)
			if code != test.code || stderr.String() != test.want || stdout.Len() != 0 {
				t.Fatalf("code = %d, stderr = %q, stdout = %q", code, &stderr, &stdout)
			}
		})
	}
}

func TestClosedOutputPipeIsNotAnError(t *testing.T) {
	imagePath := filepath.Join(t.TempDir(), "a.png")
	if err := os.WriteFile(imagePath, pngBytes(t, 4, 4), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{
		{"--help"},
		{"--version"},
		{"--completion", "bash"},
		{"--completion", "zsh"},
		{"--completion", "fish"},
		{"--fit-size", "80x24", imagePath},
		{"--thumb", "10", imagePath},
	} {
		var (
			opts   rootOptions
			stderr bytes.Buffer
		)

		cmd := opts.command()
		cmd.SetOut(brokenPipeWriter{})
		cmd.SetErr(&stderr)
		cmd.SetArgs(args)

		failed, err := cmd.ExecuteContextC(t.Context())
		if err == nil {
			err = opts.helpErr
		}

		if err == nil {
			t.Errorf("%v: the write error was dropped", args)
		}

		if code := renderError(&stderr, failed, err, false); code != 0 || stderr.Len() != 0 {
			t.Errorf("%v: code = %d, stderr = %q", args, code, &stderr)
		}
	}

	if err := printPaths(brokenPipeWriter{}, []string{imagePath}); !errors.Is(err, syscall.EPIPE) {
		t.Errorf("print paths: err = %v, want EPIPE", err)
	}
}

func TestInterruptEndsBlockedStandardInput(t *testing.T) {
	stdin, writer := io.Pipe()
	ctx, cancel := context.WithCancel(t.Context())

	t.Cleanup(func() { _ = writer.Close() })
	time.AfterFunc(10*time.Millisecond, cancel)

	cmd := newRootCommand()
	cmd.SetIn(stdin)
	cmd.SetArgs([]string{"--thumb", "10", "-"})

	var stderr bytes.Buffer

	failed, err := cmd.ExecuteContextC(ctx)
	if code := renderError(&stderr, failed, err, false); code != 130 || stderr.Len() != 0 {
		t.Fatalf("code = %d, stderr = %q, want a silent 130", code, &stderr)
	}
}

func TestRootCommandShowsVersion(t *testing.T) {
	pattern := regexp.MustCompile(`^kiv \S+ \([^(),\s]+(?:, dirty)?\)\n$`)

	for _, flag := range []string{"-V", "--version"} {
		stdout, stderr, code := runCLI(t, untouchedReader{t: t}, flag)
		if code != 0 || stderr != "" || !pattern.MatchString(stdout) {
			t.Errorf("%s: code = %d, stdout = %q, stderr = %q", flag, code, stdout, stderr)
		}
	}
}

func executeRootCommand(args ...string) (string, string, error) {
	return executeRootCommandWithInput(nil, args...)
}

func executeRootCommandWithInput(stdin io.Reader, args ...string) (string, string, error) {
	stdout, stderr, _, err := executeCommand(stdin, args...)

	return stdout, stderr, err
}

// runCLI runs the command the way Execute does, with errors rendered to stderr.
func runCLI(t *testing.T, stdin io.Reader, args ...string) (string, string, int) {
	t.Helper()

	stdout, stderr, cmd, err := executeCommand(stdin, args...)

	var rendered bytes.Buffer

	code := renderError(&rendered, cmd, err, false)

	return stdout, stderr + rendered.String(), code
}

func executeCommand(stdin io.Reader, args ...string) (string, string, *cobra.Command, error) {
	var (
		opts   rootOptions
		stdout bytes.Buffer
		stderr bytes.Buffer
	)

	rootCommand := opts.command()
	rootCommand.SetIn(stdin)
	rootCommand.SetOut(&stdout)
	rootCommand.SetErr(&stderr)
	rootCommand.SetArgs(args)

	cmd, err := rootCommand.ExecuteC()
	if err == nil {
		err = opts.helpErr
	}

	return stdout.String(), stderr.String(), cmd, err
}

func TestVersionTextMetadata(t *testing.T) {
	oldVersion, oldCommit, oldDirty := version, commit, dirty

	t.Cleanup(func() {
		version, commit, dirty = oldVersion, oldCommit, oldDirty
	})

	version, commit = "v1.2.3", "abcdef0"

	for _, modified := range []string{"false", "true"} {
		dirty = modified

		want := "kiv v1.2.3 (abcdef0)"
		if modified == "true" {
			want = "kiv v1.2.3 (abcdef0, dirty)"
		}

		if got := versionText(); got != want {
			t.Fatalf("versionText() = %q, want %q", got, want)
		}
	}
}

func TestFitSizeComputesSnugPopupDimensions(t *testing.T) {
	imgPath := filepath.Join(t.TempDir(), "shot.png")

	f, err := os.Create(imgPath)
	if err != nil {
		t.Fatalf("create png: %v", err)
	}

	if err := png.Encode(f, image.NewRGBA(image.Rect(0, 0, 1280, 800))); err != nil {
		t.Fatalf("encode png: %v", err)
	}

	if err := f.Close(); err != nil {
		t.Fatalf("close png: %v", err)
	}

	// Large terminal: scales up to ~90% width preserving aspect ratio (+2 cols border, +3 rows border+footer).
	stdout, stderr, err := executeRootCommand("--fit-size", "179x147:12x26", imgPath)
	if err != nil || stderr != "" {
		t.Fatalf("fit-size large failed: err=%v stderr=%q", err, stderr)
	}

	if got := strings.TrimSpace(stdout); got != "161 49" {
		t.Fatalf("fit-size large = %q, want %q", got, "161 49")
	}

	// Tighter terminal: scales down preserving aspect ratio within 90% bounds.
	stdout, stderr, err = executeRootCommand("--fit-size", "100x30:10x20", imgPath)
	if err != nil || stderr != "" {
		t.Fatalf("fit-size small failed: err=%v stderr=%q", err, stderr)
	}

	if got := strings.TrimSpace(stdout); got != "79 27" {
		t.Fatalf("fit-size small = %q, want %q", got, "79 27")
	}

	// Tiny icon: capped at 4x upscale rather than stretching across 80% of the monitor.
	iconPath := filepath.Join(t.TempDir(), "icon.png")

	iconFile, err := os.Create(iconPath)
	if err != nil {
		t.Fatalf("create icon png: %v", err)
	}

	if err := png.Encode(iconFile, image.NewRGBA(image.Rect(0, 0, 64, 64))); err != nil {
		t.Fatalf("encode icon png: %v", err)
	}

	if err := iconFile.Close(); err != nil {
		t.Fatalf("close icon png: %v", err)
	}

	stdout, stderr, err = executeRootCommand("--fit-size", "179x147:12x26", iconPath)
	if err != nil || stderr != "" {
		t.Fatalf("fit-size icon failed: err=%v stderr=%q", err, stderr)
	}

	if got := strings.TrimSpace(stdout); got != "44 13" {
		t.Fatalf("fit-size icon = %q, want %q", got, "44 13")
	}
}

func TestThumbFlagOutputsDimensionsAndBase64PNG(t *testing.T) {
	imgPath := filepath.Join(t.TempDir(), "wide.png")

	f, err := os.Create(imgPath)
	if err != nil {
		t.Fatalf("create png: %v", err)
	}

	if err := png.Encode(f, image.NewRGBA(image.Rect(0, 0, 1200, 600))); err != nil {
		t.Fatalf("encode png: %v", err)
	}

	if err := f.Close(); err != nil {
		t.Fatalf("close png: %v", err)
	}

	stdout, stderr, err := executeRootCommand("--thumb", "300", imgPath)
	if err != nil || stderr != "" {
		t.Fatalf("thumb failed: err=%v stderr=%q", err, stderr)
	}

	parts := strings.Fields(strings.TrimSpace(stdout))
	if len(parts) != 3 {
		t.Fatalf("thumb output fields = %d, want 3", len(parts))
	}

	if parts[0] != "1200" || parts[1] != "600" {
		t.Fatalf("thumb orig dims = %s %s, want 1200 600", parts[0], parts[1])
	}

	raw, err := base64.StdEncoding.DecodeString(parts[2])
	if err != nil {
		t.Fatalf("decode base64: %v", err)
	}

	cfg, err := png.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("decode thumb png: %v", err)
	}

	if cfg.Width != 300 || cfg.Height != 150 {
		t.Fatalf("thumb png dims = %dx%d, want 300x150", cfg.Width, cfg.Height)
	}
}

func pngBytes(t *testing.T, width int, height int) []byte {
	t.Helper()

	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, width, height))); err != nil {
		t.Fatalf("encode png: %v", err)
	}

	return buf.Bytes()
}

func TestDiscoveryFlagsSelectAndOrderImages(t *testing.T) {
	dir := t.TempDir()
	start := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)

	// Newest first by mtime is b, sub/c, a; largest first by size is sub/c, a, b.
	for _, file := range []struct {
		name string
		age  time.Duration
		size int
	}{
		{"a.png", 3 * time.Hour, 20},
		{"b.png", time.Hour, 10},
		{"sub/c.png", 2 * time.Hour, 30},
	} {
		path := filepath.Join(dir, file.name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatalf("create directory: %v", err)
		}

		if err := os.WriteFile(path, make([]byte, file.size), 0o600); err != nil {
			t.Fatalf("write image: %v", err)
		}

		modTime := start.Add(-file.age)
		if err := os.Chtimes(path, modTime, modTime); err != nil {
			t.Fatalf("set mtime: %v", err)
		}
	}

	for _, test := range []struct {
		flags []string
		want  []string
	}{
		{nil, []string{"a.png", "b.png"}},
		{[]string{"-r"}, []string{"a.png", "b.png", "sub/c.png"}},
		{[]string{"--reverse"}, []string{"b.png", "a.png"}},
		{[]string{"--recursive", "-s", "mtime"}, []string{"b.png", "sub/c.png", "a.png"}},
		{[]string{"-r", "--sort=size", "--reverse"}, []string{"b.png", "a.png", "sub/c.png"}},
	} {
		var (
			opts   rootOptions
			viewer tui.Options
		)

		cmd := opts.command()
		if err := cmd.ParseFlags(test.flags); err != nil {
			t.Fatalf("%v: parse flags: %v", test.flags, err)
		}

		settings, err := opts.viewerSettings()
		if err != nil {
			t.Fatalf("%v: settings: %v", test.flags, err)
		}

		opts.settings = settings

		err = opts.selectImages(t.Context(), &viewer, cmd, []string{dir}, nil)
		if err != nil {
			t.Fatalf("%v: select images: %v", test.flags, err)
		}

		got := make([]string, 0, len(viewer.Paths))

		for _, path := range viewer.Paths {
			rel, err := filepath.Rel(dir, path)
			if err != nil {
				t.Fatalf("relative path: %v", err)
			}

			got = append(got, filepath.ToSlash(rel))
		}

		if !slices.Equal(got, test.want) {
			t.Errorf("%v: paths = %v, want %v", test.flags, got, test.want)
		}
	}
}

func TestStdinImage(t *testing.T) {
	data := pngBytes(t, 1280, 800)

	for _, args := range [][]string{
		{"--fit-size", "100x30:10x20", "-"},
		{"--fit-size", "100x30:10x20"},
	} {
		stdout, _, err := executeRootCommandWithInput(bytes.NewReader(data), args...)
		if err != nil || strings.TrimSpace(stdout) != "79 27" {
			t.Errorf("%v: stdout = %q, err = %v, want 79 27", args, stdout, err)
		}
	}

	stdout, _, err := executeRootCommandWithInput(bytes.NewReader(data), "--thumb", "100", "-")
	if err != nil || !strings.HasPrefix(stdout, "1280 800 ") {
		t.Fatalf("thumb stdout = %q, err = %v", stdout, err)
	}

	raw, err := base64.StdEncoding.DecodeString(strings.Fields(stdout)[2])
	if err != nil {
		t.Fatalf("decode base64: %v", err)
	}

	cfg, err := png.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width != 100 || cfg.Height != 63 {
		t.Fatalf("thumbnail = %dx%d, err = %v, want 100x63", cfg.Width, cfg.Height, err)
	}
}

func TestEmptyExplicitStdinFails(t *testing.T) {
	stdout, stderr, code := runCLI(t, strings.NewReader(""), "-")
	if code != 1 || stdout != "" || strings.Contains(stderr, "Usage:") {
		t.Errorf("code = %d, stdout = %q, stderr = %q, want a plain failure", code, stdout, stderr)
	}
}

func TestBorderlessFitSizeLeavesNoRoomForChrome(t *testing.T) {
	data := bytes.NewReader(pngBytes(t, 1600, 800))

	// 90x27 cells of 10x20 pixels leave 900x540 pixels, limited by width.
	stdout, _, err := executeRootCommandWithInput(
		data, "--fit-size", "100x30:10x20", "--borderless", "-",
	)
	if err != nil || strings.TrimSpace(stdout) != "90 23" {
		t.Fatalf("stdout = %q, err = %v, want 90 23", stdout, err)
	}
}

func TestConfigPrecedenceAndErrors(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("XDG_CONFIG_DIRS", t.TempDir())

	cfgDir := filepath.Join(xdg, "kiv")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", cfgDir, err)
	}

	cfgPath := filepath.Join(cfgDir, "config.toml")
	if err := os.WriteFile(cfgPath, []byte("[viewer]\nborderless = true\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	img := pngBytes(t, 1600, 800)

	// User config sets borderless = true -> 90 23.
	stdout, stderr, code := runCLI(t, bytes.NewReader(img), "--fit-size", "100x30:10x20", "-")
	if code != 0 || stderr != "" || strings.TrimSpace(stdout) != "90 23" {
		t.Fatalf("user config: code=%d stdout=%q stderr=%q, want 90 23", code, stdout, stderr)
	}

	// Explicit --borderless=false overrides config file -> 90 25 (with chrome).
	stdout, stderr, code = runCLI(
		t,
		bytes.NewReader(img),
		"--fit-size",
		"100x30:10x20",
		"--borderless=false",
		"-",
	)
	if code != 0 || stderr != "" || strings.TrimSpace(stdout) != "90 25" {
		t.Fatalf("flag override: code=%d stdout=%q stderr=%q, want 90 25", code, stdout, stderr)
	}

	// --no-config ignores user config file -> 90 25.
	stdout, stderr, code = runCLI(
		t,
		bytes.NewReader(img),
		"--no-config",
		"--fit-size",
		"100x30:10x20",
		"-",
	)
	if code != 0 || stderr != "" || strings.TrimSpace(stdout) != "90 25" {
		t.Fatalf("--no-config: code=%d stdout=%q stderr=%q, want 90 25", code, stdout, stderr)
	}

	// Explicit --config applies on top of --no-config -> 90 23.
	extraPath := filepath.Join(t.TempDir(), "extra.toml")
	if err := os.WriteFile(extraPath, []byte("[viewer]\nborderless = true\n"), 0o600); err != nil {
		t.Fatalf("write extra config: %v", err)
	}

	stdout, stderr, code = runCLI(
		t,
		bytes.NewReader(img),
		"--no-config",
		"--config",
		extraPath,
		"--fit-size",
		"100x30:10x20",
		"-",
	)
	if code != 0 || stderr != "" || strings.TrimSpace(stdout) != "90 23" {
		t.Fatalf("--config: code=%d stdout=%q stderr=%q, want 90 23", code, stdout, stderr)
	}

	// Environment overrides defaults and the config file; flags override the environment.
	if err := os.WriteFile(cfgPath, []byte("[viewer]\nborderless = false\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	t.Setenv("KIV_VIEWER_BORDERLESS", "true")

	stdout, stderr, code = runCLI(t, bytes.NewReader(img), "--fit-size", "100x30:10x20", "-")
	if code != 0 || stderr != "" || strings.TrimSpace(stdout) != "90 23" {
		t.Fatalf("env: code=%d stdout=%q stderr=%q, want 90 23", code, stdout, stderr)
	}

	stdout, stderr, code = runCLI(
		t,
		bytes.NewReader(img),
		"--fit-size",
		"100x30:10x20",
		"--borderless=false",
		"-",
	)
	if code != 0 || stderr != "" || strings.TrimSpace(stdout) != "90 25" {
		t.Fatalf("flag over env: code=%d stdout=%q stderr=%q, want 90 25", code, stdout, stderr)
	}
}

func TestBrokenConfigFailsWithoutUsageError(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("XDG_CONFIG_DIRS", t.TempDir())

	cfgDir := filepath.Join(xdg, "kiv")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", cfgDir, err)
	}

	cfgPath := filepath.Join(cfgDir, "config.toml")
	img := pngBytes(t, 1600, 800)

	for _, test := range []struct {
		name string
		toml string
		want string
	}{
		{"unknown key", "unknown_setting = true\n", "unknown_setting"},
		{"unknown viewer key", "[viewer]\nnope = true\n", "nope"},
		{"invalid viewer value", "[viewer]\nzoom_step = 0.5\n", "zoom_step"},
		{"invalid theme value", "[theme]\naccent = \"not-a-color\"\n", "accent"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := os.WriteFile(cfgPath, []byte(test.toml), 0o600); err != nil {
				t.Fatalf("write config: %v", err)
			}

			_, stderr, code := runCLI(t, bytes.NewReader(img), "--fit-size", "100x30:10x20", "-")
			if code != 1 || strings.Contains(stderr, "Usage:") ||
				!strings.Contains(stderr, test.want) {
				t.Fatalf("code=%d stderr=%q, want exit 1 mentioning %q", code, stderr, test.want)
			}

			stdout, stderr, code := runCLI(t, nil, "--version")
			if code != 0 || stderr != "" || !strings.Contains(stdout, "kiv") {
				t.Fatalf("--version: code=%d stdout=%q stderr=%q", code, stdout, stderr)
			}

			stdout, stderr, code = runCLI(t, nil, "--completion", "bash")
			if code != 0 || stderr != "" || stdout == "" {
				t.Fatalf("--completion: code=%d stderr=%q", code, stderr)
			}
		})
	}
}

func TestInitConfig(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("XDG_CONFIG_DIRS", t.TempDir())

	want := filepath.Join(xdg, "kiv", "config.toml")

	stdout, stderr, code := runCLI(t, untouchedReader{t: t}, "--init-config")
	if code != 0 || stderr != "" || stdout != want+"\n" {
		t.Fatalf("--init-config: code=%d stdout=%q stderr=%q, want %q", code, stdout, stderr, want)
	}

	generated, err := os.ReadFile(want)
	if err != nil {
		t.Fatalf("read generated config: %v", err)
	}

	img := pngBytes(t, 1600, 800)

	stdout, stderr, code = runCLI(t, bytes.NewReader(img), "--fit-size", "100x30:10x20", "-")
	if code != 0 || stderr != "" || strings.TrimSpace(stdout) != "90 25" {
		t.Fatalf("generated config: code=%d stdout=%q stderr=%q, want 90 25", code, stdout, stderr)
	}

	if err := os.WriteFile(want, append(generated, "# edited\n"...), 0o600); err != nil {
		t.Fatalf("edit config: %v", err)
	}

	edited, err := os.ReadFile(want)
	if err != nil {
		t.Fatalf("read edited config: %v", err)
	}

	stdout, stderr, code = runCLI(t, nil, "--init-config")
	if code != 1 || stdout != "" || !strings.Contains(stderr, "already exists") ||
		strings.Contains(stderr, "Usage:") {
		t.Fatalf("second --init-config: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}

	after, err := os.ReadFile(want)
	if err != nil || !bytes.Equal(after, edited) {
		t.Fatalf("existing config was overwritten: err=%v", err)
	}

	custom := filepath.Join(t.TempDir(), "custom.toml")

	stdout, stderr, code = runCLI(t, nil, "--init-config", "--config", custom)
	if code != 0 || stderr != "" || stdout != custom+"\n" {
		t.Fatalf("--init-config --config: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}

	if _, err := os.Stat(custom); err != nil {
		t.Fatalf("custom config not written: %v", err)
	}
}

// keyListLine returns the fields of the action row in a --list-keys section.
func keyListLine(t *testing.T, stdout string, scope string, action string) string {
	t.Helper()

	_, rest, ok := strings.Cut(stdout, "[keys."+scope+"]\n")
	if !ok {
		t.Fatalf("--list-keys is missing [keys.%s] in:\n%s", scope, stdout)
	}

	section, _, _ := strings.Cut(rest, "\n\n")

	for line := range strings.SplitSeq(section, "\n") {
		if fields := strings.Fields(line); len(fields) > 0 && fields[0] == action {
			return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), action))
		}
	}

	t.Fatalf("[keys.%s] is missing action %q in:\n%s", scope, action, section)

	return ""
}

func TestListKeysShowsEveryScopeAndAction(t *testing.T) {
	stdout, stderr, code := runCLI(t, untouchedReader{t: t}, "--list-keys", "--no-config")
	if code != 0 || stderr != "" {
		t.Fatalf("--list-keys: code=%d stderr=%q", code, stderr)
	}

	prev := -1

	for _, scope := range []string{"viewer", "overlay", "help", "info", "picker", "confirm", "global"} {
		idx := strings.Index(stdout, "[keys."+scope+"]\n")
		if idx <= prev {
			t.Errorf("[keys.%s] misplaced after offset %d in:\n%s", scope, prev, stdout)
		}

		prev = idx
	}

	for _, test := range []struct {
		scope, action, wantKeys string
	}{
		{"viewer", "zoom_in", "+ / = / z"},
		{"viewer", "quit", "q / esc"},
		{"global", "quit", "ctrl+c"},
		{"picker", "accept", "enter"},
		{"confirm", "confirm", "y / Y"},
		{"viewer", "pan_edge_top", "—"},
		{"viewer", "zoom_50", "—"},
		{"viewer", "quit_no_output", "—"},
	} {
		line := keyListLine(t, stdout, test.scope, test.action)
		if !strings.HasPrefix(line, test.wantKeys+" ") {
			t.Errorf("[keys.%s] %s = %q, want %q", test.scope, test.action, line, test.wantKeys)
		}
	}
}

func TestListKeysReflectsCustomBindings(t *testing.T) {
	custom := filepath.Join(t.TempDir(), "custom.toml")
	toml := "[keys.viewer]\n" +
		"first_image = [\"g g\", \"home\"]\n" +
		"quit = [\"q\"]\n" +
		"trash = []\n" +
		"\n[keys.global]\n" +
		"quit = [\"ctrl+x\"]\n" +
		"\n[keys.overlay]\n" +
		"close_overlay = [\"ctrl+g\"]\n"

	if err := os.WriteFile(custom, []byte(toml), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	stdout, stderr, code := runCLI(t, nil, "--list-keys", "--no-config", "--config", custom)
	if code != 0 || stderr != "" {
		t.Fatalf("--list-keys --config: code=%d stderr=%q", code, stderr)
	}

	for _, test := range []struct {
		scope, action, wantKeys string
	}{
		{"viewer", "first_image", "g g / home"}, //nolint:dupword // key sequence
		{"viewer", "quit", "q"},
		{"viewer", "trash", "—"},
		{"global", "quit", "ctrl+x"},
		{"overlay", "close_overlay", "ctrl+g"},
		{"viewer", "zoom_in", "+ / = / z"},
	} {
		line := keyListLine(t, stdout, test.scope, test.action)
		if !strings.HasPrefix(line, test.wantKeys+" ") {
			t.Errorf("[keys.%s] %s = %q, want %q", test.scope, test.action, line, test.wantKeys)
		}
	}
}

func TestListKeysRejectsInvalidBindings(t *testing.T) {
	custom := filepath.Join(t.TempDir(), "custom.toml")
	toml := "[keys.viewer]\nquit = [\"q\"]\nfit = [\"q\"]\n"

	if err := os.WriteFile(custom, []byte(toml), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	stdout, stderr, code := runCLI(t, nil, "--list-keys", "--no-config", "--config", custom)
	if code != 1 || stdout != "" || strings.Contains(stderr, "Usage:") {
		t.Fatalf("code=%d stdout=%q stderr=%q, want exit 1 without usage", code, stdout, stderr)
	}
}

func TestHelpListsListKeysUnderConfig(t *testing.T) {
	stdout, stderr, code := runCLI(t, nil, "--help")
	if code != 0 || stderr != "" {
		t.Fatalf("--help: code=%d stderr=%q", code, stderr)
	}

	_, afterConfig, ok := strings.Cut(stdout, "\nConfig:\n")
	if !ok {
		t.Fatalf("--help is missing Config: in:\n%s", stdout)
	}

	configSection, _, _ := strings.Cut(afterConfig, "\n\n")
	if !strings.Contains(configSection, "--list-keys") {
		t.Errorf("--list-keys is not under Config: in:\n%s", configSection)
	}
}

func TestCompletionNamedFileIsNotMisroutedAsSubcommand(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)

	if err := os.WriteFile(
		filepath.Join(dir, "completion"),
		pngBytes(t, 12, 8),
		0o600,
	); err != nil {
		t.Fatal(err)
	}

	stdout, stderr, code := runCLI(t, nil, "--thumb", "8", "completion")
	if code != 0 || stderr != "" || !strings.HasPrefix(stdout, "12 8 ") {
		t.Fatalf("--thumb 8 completion: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}

	if err := os.Remove(filepath.Join(dir, "completion")); err != nil {
		t.Fatal(err)
	}

	stdout, stderr, code = runCLI(t, nil, "completion")
	if code != 1 || stdout != "" || !strings.Contains(stderr, "completion") {
		t.Fatalf("missing completion file: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

type failingWriter struct{ err error }

func (w failingWriter) Write([]byte) (int, error) {
	return 0, w.err
}

func TestHelpWriteFailureExitsOne(t *testing.T) {
	var (
		opts   rootOptions
		stderr bytes.Buffer
	)

	cmd := opts.command()
	cmd.SetOut(failingWriter{err: syscall.ENOSPC})
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"--help"})

	failed, err := cmd.ExecuteContextC(t.Context())
	if err == nil {
		err = opts.helpErr
	}

	code := renderError(&stderr, failed, err, false)
	if code != 1 || !strings.Contains(stderr.String(), "print help:") {
		t.Fatalf("code=%d stderr=%q, want exit 1 with print help error", code, stderr.String())
	}
}

func TestPrintPathsRejectsNewline(t *testing.T) {
	var out bytes.Buffer

	err := printPaths(&out, []string{"/photos/bad\nname.png"})
	if !errors.Is(err, errMultilineMarkedPath) || out.Len() != 0 {
		t.Fatalf(
			"printPaths() err=%v out=%q, want errMultilineMarkedPath and empty out",
			err,
			out.String(),
		)
	}
}
