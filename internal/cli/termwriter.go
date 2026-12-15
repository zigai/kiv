package cli

import (
	"io"
	"os"
	"sync"
)

//exhaustruct:optional
type termWriter struct {
	file *os.File

	mu     sync.Mutex
	closed bool
}

func newTermWriter(file *os.File) *termWriter {
	return &termWriter{file: file}
}

func (w *termWriter) writeRaw(seq string) {
	if seq == "" {
		return
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	if w.closed {
		return
	}

	// Output that the terminal refuses is dropped, as nothing could show it.
	_, _ = io.WriteString(w.file, seq)
}

func (w *termWriter) finish(seq string) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.closed {
		return
	}

	w.closed = true
	_, _ = io.WriteString(w.file, seq)
}
