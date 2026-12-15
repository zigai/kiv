package sys

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"
)

const (
	clipboardTimeout = 5 * time.Second
	darwinOS         = "darwin"
	pngMIME          = "image/png"
)

var (
	ErrEmptyImage      = errors.New("image data is empty")
	ErrNoClipboardTool = errors.New(
		"no clipboard tool found: install wl-copy (wl-clipboard) or xclip",
	)
)

type clipboardSystem struct {
	goos     string
	getenv   func(key string) string
	lookPath func(file string) (string, error)
	cacheDir func() (string, error)
	run      func(ctx context.Context, stdin []byte, bin string, args ...string) error
}

// CopyImagePNG places PNG-encoded data on the system clipboard.
func CopyImagePNG(ctx context.Context, data []byte) error {
	system := clipboardSystem{
		goos:     runtime.GOOS,
		getenv:   os.Getenv,
		lookPath: exec.LookPath,
		cacheDir: os.UserCacheDir,
		run:      runClipboardTool,
	}

	return system.copyImagePNG(ctx, data)
}

func (s clipboardSystem) copyImagePNG(ctx context.Context, data []byte) error {
	if len(data) == 0 {
		return ErrEmptyImage
	}

	if s.goos == darwinOS {
		return s.copyDarwin(ctx, data)
	}

	wlCopy, wlErr := s.lookPath("wl-copy")
	if wlErr == nil && s.getenv("WAYLAND_DISPLAY") != "" {
		return s.run(ctx, data, wlCopy, "--type", pngMIME)
	}

	if xclip, err := s.lookPath("xclip"); err == nil {
		return s.run(ctx, data, xclip, "-selection", "clipboard", "-t", pngMIME, "-i")
	}

	if wlErr == nil {
		return s.run(ctx, data, wlCopy, "--type", pngMIME)
	}

	return ErrNoClipboardTool
}

func (s clipboardSystem) copyDarwin(ctx context.Context, data []byte) error {
	osascript, err := s.lookPath("osascript")
	if err != nil {
		return fmt.Errorf("find osascript: %w", err)
	}

	cacheDir, err := s.cacheDir()
	if err != nil {
		return fmt.Errorf("locate cache directory: %w", err)
	}

	dir := filepath.Join(cacheDir, "kiv")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create cache directory: %w", err)
	}

	file, err := os.CreateTemp(dir, "clipboard-*.png")
	if err != nil {
		return fmt.Errorf("create clipboard file: %w", err)
	}

	_, writeErr := file.Write(data)

	err = errors.Join(writeErr, file.Close())
	if err == nil {
		err = s.run(
			ctx,
			nil,
			osascript,
			"-e", "on run argv",
			"-e", "set the clipboard to (read (POSIX file (item 1 of argv)) as «class PNGf»)",
			"-e", "end run",
			file.Name(),
		)
	}

	if err := errors.Join(err, os.Remove(file.Name())); err != nil {
		return fmt.Errorf("copy image through osascript: %w", err)
	}

	return nil
}

func runClipboardTool(ctx context.Context, stdin []byte, bin string, args ...string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("run %s: %w", filepath.Base(bin), err)
	}

	toolCtx, cancel := context.WithTimeout(ctx, clipboardTimeout)
	defer cancel()

	cmd := exec.CommandContext(toolCtx, bin, args...)
	cmd.Stdin = bytes.NewReader(stdin)
	// wl-copy and xclip leave a background process serving the clipboard. An
	// output pipe would be inherited by it and block Run until it exits.
	cmd.Stdout = nil
	cmd.Stderr = nil
	cmd.WaitDelay = time.Second

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("run %s: %w", filepath.Base(bin), errors.Join(err, toolCtx.Err()))
	}

	return nil
}
