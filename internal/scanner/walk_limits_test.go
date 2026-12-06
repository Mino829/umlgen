package scanner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func manySources(t *testing.T, n int) string {
	t.Helper()
	dir := t.TempDir()
	for i := range n {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%03d.go", i)), []byte("package p\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// The walk stops at the first entry after cancellation, not after it.
func TestWalkSourceFilesStopsWhenCancelled(t *testing.T) {
	dir := manySources(t, 50)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	visited := 0
	err := WalkSourceFiles(ctx, []string{dir}, nil, func(string) error {
		visited++
		cancel()
		return nil
	}, ".go")
	if !errors.Is(err, context.Canceled) || visited != 1 {
		t.Fatalf("visited %d files, err = %v", visited, err)
	}
	if _, err := SourceFilesContext(ctx, 0, []string{dir}, nil, ".go"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled collection: %v", err)
	}
}

func TestSourceFilesContextStopsAtLimit(t *testing.T) {
	dir := manySources(t, 50)
	files, err := SourceFilesContext(context.Background(), 10, []string{dir}, nil, ".go")
	if !errors.Is(err, ErrTooManyFiles) || files != nil {
		t.Fatalf("files = %d, err = %v", len(files), err)
	}
	// Overlapping targets select a file once, so they do not reach the limit.
	files, err = SourceFilesContext(context.Background(), 50, []string{dir, dir}, nil, ".go")
	if err != nil || len(files) != 50 {
		t.Fatalf("files = %d, err = %v", len(files), err)
	}
}
