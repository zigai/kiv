package cli

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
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
	var (
		stdout bytes.Buffer
		stderr bytes.Buffer
	)

	rootCommand := newRootCommand()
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
