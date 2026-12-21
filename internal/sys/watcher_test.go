package sys

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

const (
	testDebounce = 20 * time.Millisecond
	quietPeriod  = 200 * time.Millisecond
	eventTimeout = 5 * time.Second
)

func openTestWatcher(t *testing.T, debounce time.Duration, target string) *Watcher {
	t.Helper()

	watcher, err := OpenWatcher(debounce)
	if err != nil {
		t.Fatalf("OpenWatcher: %v", err)
	}

	t.Cleanup(func() {
		if err := watcher.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	setTarget(t, watcher, target)

	return watcher
}

func setTarget(t *testing.T, watcher *Watcher, target string) {
	t.Helper()

	if err := watcher.SetTarget(target); err != nil {
		t.Fatalf("SetTarget(%q): %v", target, err)
	}
}

func expectEvent(t *testing.T, watcher *Watcher, want string) {
	t.Helper()

	select {
	case got := <-watcher.Events():
		if got != want {
			t.Fatalf("event = %q, want %q", got, want)
		}
	case <-time.After(eventTimeout):
		t.Fatalf("no event for %q", want)
	}
}

func expectQuiet(t *testing.T, watcher *Watcher, period time.Duration) {
	t.Helper()

	select {
	case got, ok := <-watcher.Events():
		t.Fatalf("unexpected event %q (open %v)", got, ok)
	case <-time.After(period):
	}
}

func TestWatcherReportsOverwrite(t *testing.T) {
	target := filepath.Join(t.TempDir(), "image.png")
	writeFile(t, target, "old")
	watcher := openTestWatcher(t, testDebounce, target)

	writeFile(t, target, "new")
	expectEvent(t, watcher, target)
}

func TestWatcherReportsEveryAtomicReplacement(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "image.png")
	temporary := filepath.Join(dir, "image.png.tmp")

	writeFile(t, target, "old")
	watcher := openTestWatcher(t, testDebounce, target)

	for _, content := range []string{"first", "second"} {
		writeFile(t, temporary, content)

		if err := os.Rename(temporary, target); err != nil {
			t.Fatalf("rename: %v", err)
		}

		expectEvent(t, watcher, target)
	}
}

func TestWatcherIgnoresSiblings(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "image.png")
	writeFile(t, target, "image")
	watcher := openTestWatcher(t, testDebounce, target)

	writeFile(t, filepath.Join(dir, "other.png"), "other")
	expectQuiet(t, watcher, quietPeriod)
}

func TestWatcherSwitchesTarget(t *testing.T) {
	for name, secondDir := range map[string]string{"same directory": "a", "other directory": "b"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			first := filepath.Join(dir, "a", "first.png")
			second := filepath.Join(dir, secondDir, "second.png")

			writeFile(t, first, "first")
			writeFile(t, second, "second")
			watcher := openTestWatcher(t, testDebounce, first)

			setTarget(t, watcher, second)
			writeFile(t, first, "changed")
			expectQuiet(t, watcher, quietPeriod)

			writeFile(t, second, "changed")
			expectEvent(t, watcher, second)

			setTarget(t, watcher, "")
			writeFile(t, second, "changed again")
			expectQuiet(t, watcher, quietPeriod)
		})
	}
}

func TestWatcherSwitchDropsUndeliveredEvents(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "first.png")
	second := filepath.Join(dir, "second.png")

	writeFile(t, first, "first")
	watcher := openTestWatcher(t, testDebounce, first)

	writeFile(t, first, "changed")

	deadline := time.Now().Add(eventTimeout)
	for len(watcher.Events()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("no event was buffered")
		}

		time.Sleep(time.Millisecond)
	}

	setTarget(t, watcher, second)
	expectQuiet(t, watcher, quietPeriod)
}

func TestWatcherFailedSwitchKeepsTarget(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "image.png")
	writeFile(t, target, "old")
	watcher := openTestWatcher(t, testDebounce, target)

	if err := watcher.SetTarget(filepath.Join(dir, "missing", "image.png")); err == nil {
		t.Fatal("SetTarget in a missing directory succeeded")
	}

	writeFile(t, target, "new")
	expectEvent(t, watcher, target)
}

func TestWatcherDebouncesRapidWrites(t *testing.T) {
	const debounce = 300 * time.Millisecond

	target := filepath.Join(t.TempDir(), "image.png")
	watcher := openTestWatcher(t, debounce, target)

	for range 10 {
		writeFile(t, target, "image")
	}

	expectEvent(t, watcher, target)
	expectQuiet(t, watcher, 2*debounce)
}

func TestWatcherCloseIsIdempotent(t *testing.T) {
	target := filepath.Join(t.TempDir(), "image.png")
	watcher := openTestWatcher(t, time.Hour, target)

	writeFile(t, target, "image")

	for range 2 {
		if err := watcher.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
	}

	if event, ok := <-watcher.Events(); ok {
		t.Errorf("event after Close = %q, want closed channel", event)
	}

	if err := watcher.SetTarget(target); !errors.Is(err, ErrWatcherClosed) {
		t.Errorf("SetTarget after Close = %v, want ErrWatcherClosed", err)
	}
}

func TestWatcherReportsRemove(t *testing.T) {
	target := filepath.Join(t.TempDir(), "image.png")
	writeFile(t, target, "old")
	watcher := openTestWatcher(t, testDebounce, target)

	if err := os.Remove(target); err != nil {
		t.Fatalf("remove: %v", err)
	}

	expectEvent(t, watcher, target)
}

func TestWatcherFollowsSymlinkTarget(t *testing.T) {
	targetDir := t.TempDir()
	linkDir := t.TempDir()
	target := filepath.Join(targetDir, "out.png")
	link := filepath.Join(linkDir, "render.png")

	writeFile(t, target, "one")

	if err := os.Symlink(target, link); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	watcher := openTestWatcher(t, testDebounce, link)

	writeFile(t, target, "two")
	expectEvent(t, watcher, link)
}
