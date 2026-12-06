package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Mino829/umlgen/internal/config"
)

func selectionFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for i := range 3 {
		packageCLIWrite(t, filepath.Join(dir, fmt.Sprintf("f%d.go", i)), "package p\n// "+strings.Repeat("x", 100)+"\n")
	}
	return dir
}

func TestReadSelectedSourcesBoundsTotalBytes(t *testing.T) {
	dir := selectionFixture(t)
	previous := maxSelectedSourceBytes
	t.Cleanup(func() { maxSelectedSourceBytes = previous })
	// Every file is far below the per-file limit; together they exceed 250 bytes.
	maxSelectedSourceBytes = 250
	selected, code, err := readSelectedSources(context.Background(), "sequence", config.Config{Language: "go"}, []string{dir}, false, false, false, io.Discard)
	if err == nil || code != exitError || !strings.Contains(err.Error(), "in total") || len(selected.sources) != 0 {
		t.Fatalf("sources=%d code=%d err=%v", len(selected.sources), code, err)
	}
	maxSelectedSourceBytes = 1 << 20
	selected, _, err = readSelectedSources(context.Background(), "sequence", config.Config{Language: "go"}, []string{dir}, false, false, false, io.Discard)
	if err != nil || len(selected.sources) != 3 {
		t.Fatalf("sources=%d err=%v", len(selected.sources), err)
	}
}

func TestReadSelectedSourcesBoundsFileCount(t *testing.T) {
	dir := selectionFixture(t)
	previous := maxSelectedSources
	t.Cleanup(func() { maxSelectedSources = previous })
	maxSelectedSources = 2
	if _, code, err := readSelectedSources(context.Background(), "sequence", config.Config{Language: "go"}, []string{dir}, false, false, false, io.Discard); err == nil || code != exitError {
		t.Fatalf("code=%d err=%v", code, err)
	}
}

// cancelOnWrite cancels the collection when it reports its first file.
type cancelOnWrite struct{ cancel context.CancelFunc }

func (w cancelOnWrite) Write(p []byte) (int, error) {
	w.cancel()
	return len(p), nil
}

func TestReadSelectedSourcesStopsWhenCancelled(t *testing.T) {
	dir := selectionFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	selected, code, err := readSelectedSources(ctx, "sequence", config.Config{Language: "go"}, []string{dir}, false, true, false, cancelOnWrite{cancel})
	if !errors.Is(err, context.Canceled) || code != exitError || len(selected.sources) != 0 {
		t.Fatalf("sources=%d code=%d err=%v", len(selected.sources), code, err)
	}
}
