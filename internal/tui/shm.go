package tui

import (
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/zigai/kiv/internal/kitty"
)

const shmDir = "/dev/shm"

var (
	errSharedPixelsClosed = errors.New("viewer is closed")
	errUploadSequence     = errors.New("unexpected shared memory upload sequence")
)

// sharedPixels tracks the shared memory objects handed to the terminal, which
// unlinks an object only once it has read the upload that names it.
//
//exhaustruct:optional
type sharedPixels struct {
	// createMu is held for reading while an object is created, so that close can
	// wait for creations in progress without stalling anything else.
	createMu sync.RWMutex
	closed   bool

	mu    sync.Mutex
	paths map[string]struct{}
}

func (s *sharedPixels) upload(id uint32, img image.Image) (frameUpload, error) {
	s.createMu.RLock()
	defer s.createMu.RUnlock()

	if s.closed {
		return frameUpload{}, errSharedPixelsClosed
	}

	seq, err := kitty.UploadShmRGBA(id, img)
	if err != nil {
		return frameUpload{}, fmt.Errorf("share pixels: %w", err)
	}

	path, err := sharedPixelsPath(seq)
	if err != nil {
		return frameUpload{}, err
	}

	s.track(path)

	return frameUpload{seq: seq, shmPath: path}, nil
}

func (s *sharedPixels) track(path string) {
	s.mu.Lock()
	defer s.mu.Unlock()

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

	s.mu.Lock()
	defer s.mu.Unlock()

	_ = os.Remove(path) // the terminal may have unlinked it already
	delete(s.paths, path)
}

func (s *sharedPixels) close() {
	s.createMu.Lock()
	defer s.createMu.Unlock()

	s.closed = true

	s.mu.Lock()
	defer s.mu.Unlock()

	for path := range s.paths {
		_ = os.Remove(path) // the terminal may have unlinked it already
	}

	clear(s.paths)
}

func sharedPixelsPath(seq string) (string, error) {
	_, payload, _ := strings.Cut(seq, ";")

	name, err := base64.StdEncoding.DecodeString(strings.TrimSuffix(payload, "\x1b\\"))
	if err != nil || len(name) == 0 {
		return "", fmt.Errorf("%w %q", errUploadSequence, seq)
	}

	return filepath.Join(shmDir, string(name)), nil
}
