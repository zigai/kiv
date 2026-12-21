package sys

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func writeFile(t *testing.T, path string, content string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("create parent: %v", err)
	}

	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}
}

func writeScript(t *testing.T, path string, command string) {
	t.Helper()

	writeFile(t, path, "#!/bin/sh\n"+command+"\n")

	if err := os.Chmod(path, 0o700); err != nil {
		t.Fatalf("chmod: %v", err)
	}
}

func assertContent(t *testing.T, path string, want string) {
	t.Helper()

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read file: %v", err)
	}

	if string(got) != want {
		t.Errorf("%s = %q, want %q", path, got, want)
	}
}

func assertMissing(t *testing.T, path string) {
	t.Helper()

	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("lstat %s = %v, want not exist", path, err)
	}
}

func assertEntries(t *testing.T, dir string, want ...string) {
	t.Helper()

	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("read directory: %v", err)
	}

	got := make([]string, 0, len(entries))
	for _, entry := range entries {
		got = append(got, entry.Name())
	}

	if !slices.Equal(got, want) {
		t.Errorf("entries of %s = %q, want %q", dir, got, want)
	}
}

func TestTrashXDGMovesFileAndRecordsOrigin(t *testing.T) {
	const (
		name       = "100% é\n.png"
		dateLayout = "2006-01-02T15:04:05\n"
	)

	dir := t.TempDir()
	root := filepath.Join(dir, "Trash")
	source := filepath.Join(dir, "my pics", name)
	writeFile(t, source, "image")

	before := time.Now().Format(dateLayout)

	if err := TrashXDG(source, root); err != nil {
		t.Fatalf("TrashXDG: %v", err)
	}

	after := time.Now().Format(dateLayout)

	assertMissing(t, source)
	assertContent(t, filepath.Join(root, "files", name), "image")

	info, err := os.ReadFile(filepath.Join(root, "info", name+".trashinfo"))
	if err != nil {
		t.Fatalf("read trash info: %v", err)
	}

	prefix := "[Trash Info]\nPath=" + dir + "/my%20pics/100%25%20%C3%A9%0A.png\nDeletionDate="

	date, found := strings.CutPrefix(string(info), prefix)
	if !found {
		t.Fatalf("trash info = %q, want prefix %q", info, prefix)
	}

	if _, err := time.Parse(dateLayout, date); err != nil {
		t.Errorf("parse deletion date: %v", err)
	}

	if date < before || date > after {
		t.Errorf("deletion date = %q, want between %q and %q", date, before, after)
	}
}

func TestTrashXDGKeepsFilesWithSameName(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "Trash")

	for _, name := range []string{"a", "b", "c"} {
		source := filepath.Join(dir, name, "image.png")
		writeFile(t, source, name)

		if err := TrashXDG(source, root); err != nil {
			t.Fatalf("TrashXDG(%s): %v", source, err)
		}
	}

	assertContent(t, filepath.Join(root, "files", "image.png"), "a")
	assertContent(t, filepath.Join(root, "files", "image.png.2"), "b")
	assertContent(t, filepath.Join(root, "files", "image.png.3"), "c")
	assertEntries(t, filepath.Join(root, "info"),
		"image.png.2.trashinfo", "image.png.3.trashinfo", "image.png.trashinfo")
}

func TestTrashXDGSkipsNamesTakenByOrphans(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "Trash")
	source := filepath.Join(dir, "image.png")
	writeFile(t, source, "new")
	writeFile(t, filepath.Join(root, "files", "image.png"), "orphan file")
	writeFile(t, filepath.Join(root, "info", "image.png.2.trashinfo"), "orphan info")

	if err := TrashXDG(source, root); err != nil {
		t.Fatalf("TrashXDG: %v", err)
	}

	assertContent(t, filepath.Join(root, "files", "image.png"), "orphan file")
	assertContent(t, filepath.Join(root, "info", "image.png.2.trashinfo"), "orphan info")
	assertContent(t, filepath.Join(root, "files", "image.png.3"), "new")
}

func TestTrashMissingFileLeavesNoTrashInfo(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "Trash")
	missing := filepath.Join(dir, "missing.png")

	if err := TrashXDG(missing, root); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("TrashXDG error = %v, want not exist", err)
	}

	assertEntries(t, filepath.Join(root, "info"))

	if err := TrashFile(t.Context(), missing); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("TrashFile error = %v, want not exist", err)
	}
}

func TestTrashXDGFailedMoveKeepsSourceAndRemovesInfo(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "Trash")
	source := filepath.Join(dir, "image.png")
	writeFile(t, source, "image")

	err := trashXDGWithRename(source, root, func(string, string) error { return syscall.EACCES })
	if !errors.Is(err, syscall.EACCES) {
		t.Errorf("error = %v, want EACCES", err)
	}

	assertContent(t, source, "image")
	assertEntries(t, filepath.Join(root, "files"))
	assertEntries(t, filepath.Join(root, "info"))
}

func TestTrashXDGCopiesAcrossDevices(t *testing.T) {
	crossDevice := func(string, string) error { return syscall.EXDEV }

	t.Run("regular file", func(t *testing.T) {
		dir := t.TempDir()
		root := filepath.Join(dir, "Trash")
		source := filepath.Join(dir, "image.png")
		modified := time.Date(2020, time.March, 4, 5, 6, 7, 0, time.UTC)

		writeFile(t, source, "image")

		if err := errors.Join(
			os.Chmod(source, 0o640),
			os.Chtimes(source, modified, modified),
		); err != nil {
			t.Fatalf("set metadata: %v", err)
		}

		if err := trashXDGWithRename(source, root, crossDevice); err != nil {
			t.Fatalf("trash: %v", err)
		}

		assertMissing(t, source)

		trashed := filepath.Join(root, "files", "image.png")
		assertContent(t, trashed, "image")

		info, err := os.Stat(trashed)
		if err != nil {
			t.Fatalf("stat: %v", err)
		}

		if info.Mode().Perm() != 0o640 || !info.ModTime().Equal(modified) {
			t.Errorf("metadata = %v %v, want 0640 %v", info.Mode(), info.ModTime(), modified)
		}
	})

	t.Run("symlink", func(t *testing.T) {
		dir := t.TempDir()
		root := filepath.Join(dir, "Trash")
		target := filepath.Join(dir, "target.png")
		source := filepath.Join(dir, "link.png")

		writeFile(t, target, "image")

		if err := os.Symlink(target, source); err != nil {
			t.Fatalf("symlink: %v", err)
		}

		if err := trashXDGWithRename(source, root, crossDevice); err != nil {
			t.Fatalf("trash: %v", err)
		}

		assertMissing(t, source)
		assertContent(t, target, "image")

		got, err := os.Readlink(filepath.Join(root, "files", "link.png"))
		if err != nil || got != target {
			t.Errorf("trashed link = %q, %v; want %q", got, err, target)
		}
	})

	t.Run("directory is rejected", func(t *testing.T) {
		dir := t.TempDir()
		root := filepath.Join(dir, "Trash")
		source := filepath.Join(dir, "album")
		writeFile(t, filepath.Join(source, "image.png"), "image")

		if err := trashXDGWithRename(
			source,
			root,
			crossDevice,
		); !errors.Is(
			err,
			errUnsupportedFileType,
		) {
			t.Errorf("error = %v, want errUnsupportedFileType", err)
		}

		assertContent(t, filepath.Join(source, "image.png"), "image")
		assertEntries(t, filepath.Join(root, "info"))
	})
}

func TestTrashFreeDesktopSelectsTool(t *testing.T) {
	tests := []struct {
		name      string
		installed []string
		want      string
	}{
		{"prefers gio", []string{"gio", "trash-put"}, "gio trash -- "},
		{"uses trash-put without gio", []string{"trash-put"}, "trash-put -- "},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			bin := filepath.Join(dir, "bin")
			log := filepath.Join(dir, "log")
			source := filepath.Join(dir, "image.png")
			writeFile(t, source, "image")

			for _, tool := range test.installed {
				writeScript(t, filepath.Join(bin, tool), "echo \"${0##*/} $*\" >> '"+log+"'")
			}

			t.Setenv("PATH", bin)
			t.Setenv("XDG_DATA_HOME", dir)

			if err := trashFreeDesktop(t.Context(), source); err != nil {
				t.Fatalf("trash: %v", err)
			}

			assertContent(t, log, test.want+source+"\n")
		})
	}
}

func TestTrashFreeDesktopWithoutToolsUsesDataHome(t *testing.T) {
	for _, dataHome := range []string{"data", ""} {
		t.Run("data home "+dataHome, func(t *testing.T) {
			dir := t.TempDir()
			source := filepath.Join(dir, "image.png")
			writeFile(t, source, "image")
			t.Setenv("PATH", filepath.Join(dir, "bin"))
			t.Setenv("HOME", dir)
			t.Setenv("XDG_DATA_HOME", "")

			want := filepath.Join(dir, ".local", "share", "Trash", "files", "image.png")

			if dataHome != "" {
				t.Setenv("XDG_DATA_HOME", filepath.Join(dir, dataHome))
				want = filepath.Join(dir, dataHome, "Trash", "files", "image.png")
			}

			if err := trashFreeDesktop(t.Context(), source); err != nil {
				t.Fatalf("trash: %v", err)
			}

			assertMissing(t, source)
			assertContent(t, want, "image")
		})
	}
}

func TestTrashFileCancelledBeforeStartKeepsFile(t *testing.T) {
	for _, withTool := range []bool{true, false} {
		t.Run("tool installed "+strconv.FormatBool(withTool), func(t *testing.T) {
			dir := t.TempDir()
			bin := filepath.Join(dir, "bin")
			log := filepath.Join(dir, "log")
			source := filepath.Join(dir, "image.png")
			writeFile(t, source, "image")

			if withTool {
				writeScript(t, filepath.Join(bin, "gio"), "echo run > '"+log+"'")
			}

			t.Setenv("PATH", bin)
			t.Setenv("HOME", dir)
			t.Setenv("XDG_DATA_HOME", dir)

			ctx, cancel := context.WithCancel(t.Context())
			cancel()

			if err := TrashFile(ctx, source); !errors.Is(err, context.Canceled) {
				t.Errorf("TrashFile error = %v, want context.Canceled", err)
			}

			assertContent(t, source, "image")
			assertMissing(t, log)
		})
	}
}

func TestTrashFreeDesktopCancelStopsRunningTool(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	source := filepath.Join(dir, "image.png")
	writeFile(t, source, "image")
	writeScript(t, filepath.Join(bin, "gio"), "exec /bin/sleep 60")
	t.Setenv("PATH", bin)
	t.Setenv("XDG_DATA_HOME", dir)

	ctx, cancel := context.WithCancel(t.Context())
	defer time.AfterFunc(100*time.Millisecond, cancel).Stop()

	// The tool's own timeout would report DeadlineExceeded instead.
	if err := trashFreeDesktop(ctx, source); !errors.Is(err, context.Canceled) {
		t.Errorf("trash error = %v, want context.Canceled", err)
	}
}

func TestTrashDarwinKeepsFilesWithSameName(t *testing.T) {
	dir := t.TempDir()
	trash := filepath.Join(dir, ".Trash")

	for _, name := range []string{"a", "b"} {
		source := filepath.Join(dir, name, "image.png")
		writeFile(t, source, name)

		if err := trashDarwin(source, trash); err != nil {
			t.Fatalf("trash: %v", err)
		}

		assertMissing(t, source)
	}

	assertContent(t, filepath.Join(trash, "image.png"), "a")
	assertContent(t, filepath.Join(trash, "image.png.2"), "b")
}

func TestTrashFreeDesktopFallsBackWhenToolFails(t *testing.T) {
	t.Run("gio fails and leaves file", func(t *testing.T) {
		dir := t.TempDir()
		bin := filepath.Join(dir, "bin")
		source := filepath.Join(dir, "image.png")
		writeFile(t, source, "image")
		writeScript(t, filepath.Join(bin, "gio"), "exit 1")
		writeScript(t, filepath.Join(bin, "trash-put"), "exit 1")

		t.Setenv("PATH", bin)
		t.Setenv("XDG_DATA_HOME", dir)

		if err := trashFreeDesktop(t.Context(), source); err != nil {
			t.Fatalf("trashFreeDesktop() error = %v, want nil via XDG fallback", err)
		}

		assertMissing(t, source)
		assertContent(t, filepath.Join(dir, "Trash", "files", "image.png"), "image")
	})

	t.Run("gio removes file before failing does not run second tool", func(t *testing.T) {
		dir := t.TempDir()
		bin := filepath.Join(dir, "bin")
		log := filepath.Join(dir, "trash-put.log")
		source := filepath.Join(dir, "image.png")
		writeFile(t, source, "image")
		writeScript(t, filepath.Join(bin, "gio"), "/bin/rm -f \"$3\"\nexit 1")
		writeScript(t, filepath.Join(bin, "trash-put"), "echo ran > '"+log+"'\nexit 0")

		t.Setenv("PATH", bin)
		t.Setenv("XDG_DATA_HOME", dir)

		if err := trashFreeDesktop(t.Context(), source); err == nil {
			t.Fatal("trashFreeDesktop() succeeded after gio exited 1")
		}

		assertMissing(t, log)
	})
}
