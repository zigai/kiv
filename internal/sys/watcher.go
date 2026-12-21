package sys

import (
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

const (
	defaultDebounce = 100 * time.Millisecond
	changeOps       = fsnotify.Write | fsnotify.Create | fsnotify.Rename | fsnotify.Remove
)

var ErrWatcherClosed = errors.New("file watcher is closed")

// Watcher reports debounced changes to a single target file.
type Watcher struct {
	fs       *fsnotify.Watcher
	debounce time.Duration
	events   chan string
	switches chan targetSwitch
	wg       sync.WaitGroup

	mu         sync.Mutex // guards target, emitTarget, and closed, and serializes SetTarget with Close
	target     string
	emitTarget string
	closed     bool
}

type targetSwitch struct {
	watchPath string
	emitPath  string
	applied   chan struct{}
}

// OpenWatcher creates a debounced file watcher. Events emits the watched path
// whenever the file is written, created, renamed, or removed. A non-positive
// debounce selects the default of 100ms.
func OpenWatcher(debounce time.Duration) (*Watcher, error) {
	fsWatcher, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, fmt.Errorf("create file watcher: %w", err)
	}

	interval := debounce
	if interval <= 0 {
		interval = defaultDebounce
	}

	w := &Watcher{
		fs:         fsWatcher,
		debounce:   interval,
		events:     make(chan string, 1),
		switches:   make(chan targetSwitch),
		wg:         sync.WaitGroup{},
		mu:         sync.Mutex{},
		target:     "",
		emitTarget: "",
		closed:     false,
	}
	w.wg.Go(w.loop)

	return w, nil
}

// SetTarget switches the watched file. It watches the parent directory so that
// atomic replacements are seen, and drops undelivered events for the previous
// target. An empty path stops watching. On error the previous target is kept.
func (w *Watcher) SetTarget(path string) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.closed {
		return ErrWatcherClosed
	}

	watchTarget := ""
	emitTarget := ""

	if path != "" {
		absPath, err := filepath.Abs(path)
		if err != nil {
			return fmt.Errorf("resolve %q: %w", path, err)
		}

		resolved := resolveWatchTarget(absPath)

		// Repeated even for an unchanged directory: the kernel drops the watch
		// when a directory is deleted, and it may have been recreated since.
		if err := w.fs.Add(filepath.Dir(resolved)); err != nil {
			return fmt.Errorf("watch directory of %q: %w", resolved, err)
		}

		watchTarget = resolved
		emitTarget = absPath
	}

	if watchTarget == w.target && emitTarget == w.emitTarget {
		return nil
	}

	previous := w.target
	w.target = watchTarget
	w.emitTarget = emitTarget

	applied := make(chan struct{})
	w.switches <- targetSwitch{watchPath: watchTarget, emitPath: emitTarget, applied: applied}

	<-applied

	return w.unwatchPrevious(previous, watchTarget)
}

func resolveWatchTarget(absPath string) string {
	if resolved, err := filepath.EvalSymlinks(absPath); err == nil {
		return resolved
	}

	if dirResolved, err := filepath.EvalSymlinks(filepath.Dir(absPath)); err == nil {
		return filepath.Join(dirResolved, filepath.Base(absPath))
	}

	return absPath
}

// Events returns the channel of changed target paths. At most one notification
// is pending at a time, and Close closes the channel.
func (w *Watcher) Events() <-chan string {
	return w.events
}

// Close stops the watcher, waits for its goroutine to exit, and closes the
// Events channel. It is safe to call multiple times.
func (w *Watcher) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.closed {
		return nil
	}

	w.closed = true
	close(w.switches)
	err := w.fs.Close()
	w.wg.Wait()
	close(w.events)

	if err != nil {
		return fmt.Errorf("close file watcher: %w", err)
	}

	return nil
}

func (w *Watcher) unwatchPrevious(previous string, current string) error {
	if previous == "" {
		return nil
	}

	dir := filepath.Dir(previous)
	if current != "" && filepath.Dir(current) == dir {
		return nil
	}

	err := w.fs.Remove(dir)
	if err != nil && !errors.Is(err, fsnotify.ErrNonExistentWatch) {
		return fmt.Errorf("unwatch %q: %w", dir, err)
	}

	return nil
}

func (w *Watcher) loop() {
	timer := time.NewTimer(w.debounce)

	timer.Stop()
	defer timer.Stop()

	watchTarget := ""
	emitTarget := ""
	fsEvents, fsErrors := w.fs.Events, w.fs.Errors

	for {
		select {
		case change, ok := <-w.switches:
			if !ok {
				return
			}

			timer.Stop()
			w.discardPending()

			watchTarget = change.watchPath
			emitTarget = change.emitPath
			close(change.applied)
		case event, ok := <-fsEvents:
			if !ok {
				fsEvents = nil
			} else if isTargetChange(event, watchTarget) {
				timer.Reset(w.debounce)
			}
		case err, ok := <-fsErrors:
			if !ok {
				fsErrors = nil
			} else if watchTarget != "" && errors.Is(err, fsnotify.ErrEventOverflow) {
				// Dropped events may have included the target.
				timer.Reset(w.debounce)
			}
		case <-timer.C:
			w.notify(emitTarget)
		}
	}
}

func (w *Watcher) discardPending() {
	select {
	case <-w.events:
	default:
	}
}

func (w *Watcher) notify(target string) {
	select {
	case w.events <- target:
	default:
	}
}

func isTargetChange(event fsnotify.Event, target string) bool {
	return target != "" && event.Op&changeOps != 0 && filepath.Clean(event.Name) == target
}
