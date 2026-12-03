package sys

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

var errScript = errors.New("script failed")

func TestCopyImagePNGRejectsEmptyData(t *testing.T) {
	system := clipboardSystem{
		run: func(context.Context, []byte, string, ...string) error {
			t.Error("clipboard tool was run for empty data")
			return nil
		},
	}

	for _, data := range [][]byte{nil, {}} {
		if err := copyImageWith(t.Context(), system, data); !errors.Is(err, ErrEmptyImage) {
			t.Errorf("copyImageWith(%v) = %v, want ErrEmptyImage", data, err)
		}
	}
}

func TestCopyImageSelectsClipboardTool(t *testing.T) {
	wlCopy := []string{"/bin/wl-copy", "--type", "image/png"}
	xclip := []string{"/bin/xclip", "-selection", "clipboard", "-t", "image/png", "-i"}

	tests := []struct {
		name      string
		wayland   string
		installed []string
		want      []string
		wantErr   error
	}{
		{"wayland prefers wl-copy", "wayland-1", []string{"wl-copy", "xclip"}, wlCopy, nil},
		{"wayland without wl-copy uses xclip", "wayland-1", []string{"xclip"}, xclip, nil},
		{"x11 prefers xclip", "", []string{"wl-copy", "xclip"}, xclip, nil},
		{"wl-copy is the last resort", "", []string{"wl-copy"}, wlCopy, nil},
		{"no tool", "wayland-1", nil, nil, ErrNoClipboardTool},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			data := []byte("png data")

			var got []string

			system := clipboardSystem{
				goos: "linux",
				getenv: func(key string) string {
					return map[string]string{"WAYLAND_DISPLAY": test.wayland}[key]
				},
				lookPath: func(file string) (string, error) {
					if !slices.Contains(test.installed, file) {
						return "", exec.ErrNotFound
					}

					return "/bin/" + file, nil
				},
				run: func(_ context.Context, stdin []byte, bin string, args ...string) error {
					if !bytes.Equal(stdin, data) {
						t.Errorf("stdin = %q, want %q", stdin, data)
					}

					got = append([]string{bin}, args...)

					return nil
				},
			}

			if err := copyImageWith(t.Context(), system, data); !errors.Is(err, test.wantErr) {
				t.Fatalf("copyImageWith error = %v, want %v", err, test.wantErr)
			}

			if !slices.Equal(got, test.want) {
				t.Errorf("command = %q, want %q", got, test.want)
			}
		})
	}
}

func TestCopyImageCancelled(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "log")
	script := filepath.Join(dir, "xclip")
	writeScript(t, script, "echo run > '"+log+"'\nexec /bin/sleep 60")

	system := clipboardSystem{
		goos:   "linux",
		getenv: func(string) string { return "" },
		lookPath: func(file string) (string, error) {
			if file != "xclip" {
				return "", exec.ErrNotFound
			}

			return script, nil
		},
		run: runClipboardTool,
	}

	t.Run("before start", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		err := copyImageWith(ctx, system, []byte("png data"))
		if !errors.Is(err, context.Canceled) {
			t.Errorf("copyImageWith error = %v, want context.Canceled", err)
		}

		assertMissing(t, log)
	})

	t.Run("while running", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer time.AfterFunc(100*time.Millisecond, cancel).Stop()

		// The tool's own timeout would report DeadlineExceeded instead.
		err := copyImageWith(ctx, system, []byte("png data"))
		if !errors.Is(err, context.Canceled) {
			t.Errorf("copyImageWith error = %v, want context.Canceled", err)
		}
	})
}

func TestCopyImageDarwinRemovesTemporaryFile(t *testing.T) {
	for name, runErr := range map[string]error{"success": nil, "failure": errScript} {
		t.Run(name, func(t *testing.T) {
			cache := t.TempDir()
			data := []byte("png data")

			system := clipboardSystem{
				goos:     "darwin",
				lookPath: func(file string) (string, error) { return "/bin/" + file, nil },
				cacheDir: func() (string, error) { return cache, nil },
				run: func(_ context.Context, _ []byte, bin string, args ...string) error {
					if bin != "/bin/osascript" {
						t.Errorf("binary = %q, want osascript", bin)
					}

					got, err := os.ReadFile(args[len(args)-1])
					if err != nil || !bytes.Equal(got, data) {
						t.Errorf("image file = %q, %v; want %q", got, err, data)
					}

					return runErr
				},
			}

			if err := copyImageWith(t.Context(), system, data); !errors.Is(err, runErr) {
				t.Fatalf("copyImageWith error = %v, want %v", err, runErr)
			}

			entries, err := os.ReadDir(filepath.Join(cache, "kiv"))
			if err != nil || len(entries) != 0 {
				t.Errorf("leftover files = %v, %v; want none", entries, err)
			}
		})
	}
}
