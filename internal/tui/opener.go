package tui

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"slices"
)

const pathPlaceholder = "{}"

// OpenExternal launches the system opener for path without waiting for it. The
// opened application outlives ctx.
func OpenExternal(ctx context.Context, path string) error {
	return launchDetached(ctx, platformOpener(), []string{path})
}

// NewExternalOpener returns an opener that runs command, replacing "{}" in its
// arguments with the path or appending the path when there is no "{}". An empty
// command selects the system opener.
func NewExternalOpener(command []string) func(context.Context, string) error {
	if len(command) == 0 {
		return OpenExternal
	}

	return func(ctx context.Context, path string) error {
		bin, args := openerArgs(command, path)

		return launchDetached(ctx, bin, args)
	}
}

func platformOpener() string {
	if runtime.GOOS == "darwin" {
		return "open"
	}

	return "xdg-open"
}

func launchDetached(ctx context.Context, bin string, args []string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("open with %s: %w", bin, err)
	}

	resolved, err := exec.LookPath(bin)
	if err != nil {
		return fmt.Errorf("opener %q not found: %w", bin, err)
	}

	//nolint:noctx // Quitting kiv must not kill the application it opened.
	cmd := exec.Command(resolved, args...)
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	detachProcess(cmd)

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("launch %s: %w", bin, err)
	}

	if err := cmd.Process.Release(); err != nil {
		return fmt.Errorf("detach %s: %w", bin, err)
	}

	return nil
}

func openerArgs(template []string, path string) (string, []string) {
	args := slices.Clone(template[1:])

	if !slices.Contains(args, pathPlaceholder) {
		return template[0], append(args, path)
	}

	for i, arg := range args {
		if arg == pathPlaceholder {
			args[i] = path
		}
	}

	return template[0], args
}
