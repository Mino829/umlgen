package language

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestDetectionStopsWhenCancelled(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "user.go"), []byte("package user\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if selected, err := SelectContext(ctx, "auto", []string{dir}, nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("selected %v, %v; want cancellation", selected, err)
	}
}
