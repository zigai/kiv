package tui

import (
	"fmt"
	"os/exec"
	"runtime"
)

// OpenExternal launches the system opener for path without blocking the TUI
// event loop.
func OpenExternal(path string) error {
	bin := "xdg-open"
	if runtime.GOOS == "darwin" {
		bin = "open"
	}

	resolved, err := exec.LookPath(bin)
	if err != nil {
		return fmt.Errorf("opener %q not found: %w", bin, err)
	}

	cmd := exec.Command(resolved, path)
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("launch %s: %w", bin, err)
	}

	go func() {
		_ = cmd.Wait()
	}()

	return nil
}
