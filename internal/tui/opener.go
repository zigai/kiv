package tui

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"
)

// OpenExternal launches the system opener for path without waiting for it. The
// opened application outlives ctx.
func OpenExternal(ctx context.Context, path string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("open %q: %w", path, err)
	}

	bin := "xdg-open"
	if runtime.GOOS == "darwin" {
		bin = "open"
	}

	resolved, err := exec.LookPath(bin)
	if err != nil {
		return fmt.Errorf("opener %q not found: %w", bin, err)
	}

	//nolint:noctx // Quitting kiv must not kill the application it opened.
	cmd := exec.Command(resolved, path)
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("launch %s: %w", bin, err)
	}

	if err := cmd.Process.Release(); err != nil {
		return fmt.Errorf("detach %s: %w", bin, err)
	}

	return nil
}
