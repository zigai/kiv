package cli

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zigai/kiv/internal/tui"
)

func TestRootCommandShowsHelpByDefault(t *testing.T) {
	stdout, stderr, err := executeRootCommand()
	if err != nil {
		t.Fatalf("execute root command: %v", err)
	}

	if stderr != "" {
		t.Fatalf("stderr = %q, want empty", stderr)
	}

	if !strings.Contains(stdout, "Usage:") {
		t.Fatalf("stdout = %q, want Usage section", stdout)
	}

	if !strings.Contains(stdout, "kiv [flags]") {
		t.Fatalf("stdout = %q, want command usage", stdout)
	}
}

func TestRootCommandShowsVersion(t *testing.T) {
	stdout, stderr, err := executeRootCommand("--version")
	if err != nil {
		t.Fatalf("execute root command: %v", err)
	}

	if stderr != "" {
		t.Fatalf("stderr = %q, want empty", stderr)
	}

	pattern := regexp.MustCompile(`^kiv \S+ \([^(),\s]+(?:, dirty)?\)\n$`)
	if !pattern.MatchString(stdout) {
		t.Fatalf("unexpected version: %q", stdout)
	}
}

func executeRootCommand(args ...string) (string, string, error) {
	return executeRootCommandWithInput(nil, args...)
}

func executeRootCommandWithInput(stdin io.Reader, args ...string) (string, string, error) {
	var (
		stdout bytes.Buffer
		stderr bytes.Buffer
	)

	rootCommand := newRootCommand()
	rootCommand.SetIn(stdin)
	rootCommand.SetOut(&stdout)
	rootCommand.SetErr(&stderr)
	rootCommand.SetArgs(args)

	err := rootCommand.Execute()

	return stdout.String(), stderr.String(), err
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

func TestInvalidChoicesAreRejected(t *testing.T) {
	for _, arg := range []string{"--sort=bogus", "--protocol=bogus", "--bg=bogus"} {
		_, _, err := executeRootCommand(arg, "missing.png")
		if err == nil || !strings.Contains(err.Error(), "bogus") {
			t.Errorf("%s: err = %v, want the rejected value named", arg, err)
		}
	}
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
		{[]string{"--recursive", "--sort", "mtime"}, []string{"b.png", "sub/c.png", "a.png"}},
		{[]string{"-r", "--sort=size", "--reverse"}, []string{"b.png", "a.png", "sub/c.png"}},
	} {
		var (
			options rootOptions
			viewer  tui.Options
		)

		cmd := options.command()
		if err := cmd.ParseFlags(test.flags); err != nil {
			t.Fatalf("%v: parse flags: %v", test.flags, err)
		}

		settings, err := options.viewerSettings()
		if err != nil {
			t.Fatalf("%v: settings: %v", test.flags, err)
		}

		err = options.selectImages(&viewer, cmd, []string{dir}, nil, settings.sort)
		if err != nil {
			t.Fatalf("%v: select images: %v", test.flags, err)
		}

		var got []string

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

func TestEmptyAndMixedStdin(t *testing.T) {
	stdout, _, err := executeRootCommandWithInput(strings.NewReader(""))
	if err != nil || !strings.Contains(stdout, "Usage:") {
		t.Errorf("empty implicit stdin: stdout = %q, err = %v, want help", stdout, err)
	}

	if _, _, err := executeRootCommandWithInput(strings.NewReader(""), "-"); err == nil {
		t.Error("empty explicit stdin: expected an error")
	}

	data := bytes.NewReader(pngBytes(t, 10, 10))
	if _, _, err := executeRootCommandWithInput(data, "-", "other.png"); err == nil {
		t.Error("stdin combined with a path: expected an error")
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
