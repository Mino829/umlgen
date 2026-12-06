package sequencejava

import (
	"bytes"
	"io"
	"os"
	"testing"
)

func TestBoundedBufferLimitsPipeCopies(t *testing.T) {
	if _, ok := any(&boundedBuffer{}).(io.ReaderFrom); ok {
		t.Fatal("boundedBuffer exposes ReadFrom, which bypasses its limit")
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		_, _ = writer.Write(bytes.Repeat([]byte("x"), 1000))
		writer.Close()
	}()
	b := &boundedBuffer{limit: 16}
	// os/exec copies a child's output from a pipe with io.Copy, as here.
	if _, err := io.Copy(b, reader); err != nil {
		t.Fatal(err)
	}
	reader.Close()
	if len(b.Bytes()) != 16 || !b.overflow {
		t.Fatalf("kept %d bytes, overflow=%v", len(b.Bytes()), b.overflow)
	}
}
