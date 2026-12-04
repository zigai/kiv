package cli

import (
	"io"
	"os"
	"testing"
)

func TestTermWriterDropsWritesAfterClose(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = r.Close() })

	writer := newTermWriter(w)
	writer.WriteRaw("frame")
	writer.close("exit")
	writer.WriteRaw("\x1b_Ga=d,d=A,q=2\x1b\\")
	writer.close("exit again")

	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	got, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}

	if string(got) != "frameexit" {
		t.Fatalf("wrote %q, want %q", got, "frameexit")
	}
}
