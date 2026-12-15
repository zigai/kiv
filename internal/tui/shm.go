package tui

import (
	"errors"
	"fmt"
	"image"
	"os"
	"sync"

	"github.com/zigai/kiv/internal/kitty"
)

var errSharedPixelsClosed = errors.New("viewer is closed")

// sharedPixels tracks the shared memory objects handed to the terminal, which
// unlinks an object only once it has read the upload that names it.
//
//exhaustruct:optional
type sharedPixels struct {
	// createMu is held for reading while an object is named, so that close can
	// wait for names in progress without stalling anything else.
	createMu sync.RWMutex
	closed   bool

	pathsMu sync.Mutex
	paths   map[string]struct{}
}

func (s *sharedPixels) upload(id uint32, img image.Image) (frameUpload, error) {
	// The conversion runs unlocked so that close never waits for it. An object
	// that is never published has no name, so closing it frees it.
	prepared, err := kitty.PrepareSHMRGBA(img)
	if err != nil {
		return frameUpload{}, fmt.Errorf("share pixels: %w", err)
	}

	defer func() { _ = prepared.Close() }()

	s.createMu.RLock()
	defer s.createMu.RUnlock()

	if s.closed {
		return frameUpload{}, errSharedPixelsClosed
	}

	published, err := prepared.Publish(id)
	if err != nil {
		return frameUpload{}, fmt.Errorf("share pixels: %w", err)
	}

	s.track(published.Path)

	return frameUpload{seq: published.Sequence, shmPath: published.Path}, nil
}

func (s *sharedPixels) track(path string) {
	s.pathsMu.Lock()
	defer s.pathsMu.Unlock()

	for known := range s.paths {
		if _, err := os.Stat(known); errors.Is(err, os.ErrNotExist) {
			delete(s.paths, known)
		}
	}

	s.paths[path] = struct{}{}
}

func (s *sharedPixels) discard(path string) {
	if path == "" {
		return
	}

	s.pathsMu.Lock()
	defer s.pathsMu.Unlock()

	_ = os.Remove(path) // the terminal may have unlinked it already
	delete(s.paths, path)
}

func (s *sharedPixels) close() {
	s.createMu.Lock()
	defer s.createMu.Unlock()

	s.closed = true

	s.pathsMu.Lock()
	defer s.pathsMu.Unlock()

	for path := range s.paths {
		_ = os.Remove(path) // the terminal may have unlinked it already
	}

	clear(s.paths)
}
