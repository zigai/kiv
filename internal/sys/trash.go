package sys

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
	"time"
)

const (
	trashInfoSuffix    = ".trashinfo"
	trashDateLayout    = "2006-01-02T15:04:05"
	firstTrashSequence = 2
)

const trashToolTimeout = 10 * time.Second

var errUnsupportedFileType = errors.New("cannot move this file type across filesystems")

type renameFunc func(oldPath string, newPath string) error

// TrashFile moves path to the user's trash. Symbolic links are trashed
// themselves, not their targets.
func TrashFile(ctx context.Context, path string) error {
	absPath, err := existingAbsPath(path)
	if err != nil {
		return err
	}

	if err := ctx.Err(); err != nil {
		return fmt.Errorf("trash file: %w", err)
	}

	if runtime.GOOS == darwinOS {
		home, err := os.UserHomeDir()
		if err != nil {
			return fmt.Errorf("locate home directory: %w", err)
		}

		return trashDarwin(absPath, filepath.Join(home, ".Trash"))
	}

	return trashFreeDesktop(ctx, absPath)
}

// TrashXDG moves path into trashRoot following the FreeDesktop.org Trash
// specification, creating the trash directories when needed.
func TrashXDG(path string, trashRoot string) error {
	return trashXDGWithRename(path, trashRoot, os.Rename)
}

func existingAbsPath(path string) (string, error) {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("resolve %q: %w", path, err)
	}

	if _, err := os.Lstat(absPath); err != nil {
		return "", fmt.Errorf("trash file: %w", err)
	}

	return absPath, nil
}

func trashFreeDesktop(ctx context.Context, absPath string) error {
	var toolErr error

	for _, tool := range []struct {
		name string
		args []string
	}{
		{name: "gio", args: []string{"trash", "--", absPath}},
		{name: "trash-put", args: []string{"--", absPath}},
	} {
		bin, err := exec.LookPath(tool.name)
		if err != nil {
			continue
		}

		toolErr = runTrashTool(ctx, bin, tool.args...)
		if toolErr == nil {
			return nil
		}

		if ctx.Err() != nil {
			return toolErr
		}

		if _, statErr := os.Lstat(absPath); errors.Is(statErr, os.ErrNotExist) {
			return toolErr
		}
	}

	trashRoot, err := defaultTrashRoot()
	if err != nil {
		return errors.Join(toolErr, err)
	}

	if err := TrashXDG(absPath, trashRoot); err != nil {
		return errors.Join(toolErr, err)
	}

	return nil
}

func runTrashTool(ctx context.Context, bin string, args ...string) error {
	toolCtx, cancel := context.WithTimeout(ctx, trashToolTimeout)
	defer cancel()

	cmd := exec.CommandContext(toolCtx, bin, args...)
	// A surviving child of a killed tool would otherwise hold the output pipe
	// open and block past the timeout.
	cmd.WaitDelay = time.Second

	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf(
			"run %s: %w: %s",
			filepath.Base(bin),
			errors.Join(err, toolCtx.Err()),
			bytes.TrimSpace(output),
		)
	}

	return nil
}

func defaultTrashRoot() (string, error) {
	// The XDG Base Directory specification requires ignoring relative paths.
	if dataHome := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(dataHome) {
		return filepath.Join(dataHome, "Trash"), nil
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("locate home directory: %w", err)
	}

	return filepath.Join(home, ".local", "share", "Trash"), nil
}

func trashXDGWithRename(path string, trashRoot string, rename renameFunc) error {
	absPath, err := existingAbsPath(path)
	if err != nil {
		return err
	}

	filesDir := filepath.Join(trashRoot, "files")
	infoDir := filepath.Join(trashRoot, "info")

	for _, dir := range []string{filesDir, infoDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("create trash directory: %w", err)
		}
	}

	name, err := reserveTrashName(absPath, filesDir, infoDir)
	if err != nil {
		return err
	}

	if err := moveFile(absPath, filepath.Join(filesDir, name), rename); err != nil {
		return errors.Join(err, os.Remove(filepath.Join(infoDir, name+trashInfoSuffix)))
	}

	return nil
}

func reserveTrashName(absPath string, filesDir string, infoDir string) (string, error) {
	location := url.URL{Path: absPath}
	info := fmt.Sprintf(
		"[Trash Info]\nPath=%s\nDeletionDate=%s\n",
		location.EscapedPath(),
		time.Now().Format(trashDateLayout),
	)

	base := filepath.Base(absPath)
	for sequence := firstTrashSequence - 1; ; sequence++ {
		name, next, err := availableName(filesDir, base, sequence)
		if err != nil {
			return "", err
		}

		sequence = next

		err = writeExclusive(filepath.Join(infoDir, name+trashInfoSuffix), info)
		if errors.Is(err, fs.ErrExist) {
			continue
		}

		if err != nil {
			return "", fmt.Errorf("write trash info: %w", err)
		}

		return name, nil
	}
}

func availableName(dir string, base string, start int) (string, int, error) {
	for sequence := start; ; sequence++ {
		name := base
		if sequence >= firstTrashSequence {
			name += "." + strconv.Itoa(sequence)
		}

		_, err := os.Lstat(filepath.Join(dir, name))
		if errors.Is(err, fs.ErrNotExist) {
			return name, sequence, nil
		}

		if err != nil {
			return "", 0, fmt.Errorf("check trash entry: %w", err)
		}
	}
}

func writeExclusive(path string, content string) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("create file: %w", err)
	}

	_, writeErr := file.WriteString(content)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return errors.Join(err, os.Remove(path))
	}

	return nil
}

func trashDarwin(absPath string, trashDir string) error {
	if err := os.MkdirAll(trashDir, 0o700); err != nil {
		return fmt.Errorf("create trash directory: %w", err)
	}

	name, _, err := availableName(trashDir, filepath.Base(absPath), firstTrashSequence-1)
	if err != nil {
		return err
	}

	return moveFile(absPath, filepath.Join(trashDir, name), os.Rename)
}

func moveFile(src string, dst string, rename renameFunc) error {
	err := rename(src, dst)
	if errors.Is(err, syscall.EXDEV) {
		err = copyAndRemove(src, dst)
	}

	if err != nil {
		return fmt.Errorf("move to trash: %w", err)
	}

	return nil
}

func copyAndRemove(src string, dst string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return fmt.Errorf("inspect source: %w", err)
	}

	switch {
	case info.Mode().IsRegular():
		err = copyRegular(src, dst, info)
	case info.Mode()&fs.ModeSymlink != 0:
		err = copySymlink(src, dst)
	default:
		err = fmt.Errorf("%w: %s", errUnsupportedFileType, info.Mode().Type())
	}

	if err != nil {
		return err
	}

	if err := os.Remove(src); err != nil {
		return errors.Join(fmt.Errorf("remove source: %w", err), os.Remove(dst))
	}

	return nil
}

func copySymlink(src string, dst string) error {
	target, err := os.Readlink(src)
	if err != nil {
		return fmt.Errorf("read link: %w", err)
	}

	if err := os.Symlink(target, dst); err != nil {
		return fmt.Errorf("create link: %w", err)
	}

	return nil
}

func copyRegular(src string, dst string, info fs.FileInfo) error {
	source, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("open source: %w", err)
	}
	defer func() { _ = source.Close() }()

	destination, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("create destination: %w", err)
	}

	_, err = io.Copy(destination, source)
	if err == nil {
		err = destination.Chmod(info.Mode().Perm())
	}

	if err == nil {
		// The source is deleted next, so the copy has to be on disk first.
		err = destination.Sync()
	}

	err = errors.Join(err, destination.Close())
	if err == nil {
		err = os.Chtimes(dst, time.Time{}, info.ModTime())
	}

	if err != nil {
		return errors.Join(fmt.Errorf("copy contents: %w", err), os.Remove(dst))
	}

	return nil
}
