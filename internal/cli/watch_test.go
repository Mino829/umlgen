package cli

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type watchLog struct {
	mu   sync.Mutex
	text strings.Builder
}

func (w *watchLog) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.text.Write(p)
}
func (w *watchLog) contains(s string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return strings.Contains(w.text.String(), s)
}
func awaitWatch(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		if condition() {
			return
		}
		select {
		case <-deadline.C:
			t.Fatal("watch did not reach the expected source/output state")
		case <-tick.C:
		}
	}
}

func TestWatchPreservesSuccessfulDiagramThroughPartialParseAndDeletion(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "app.go")
	broken := filepath.Join(root, "broken.go")
	output := filepath.Join(root, "model.puml")
	packageCLIWrite(t, source, "package app\ntype Original struct{}\n")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var logs watchLog
	finished := make(chan packageCLIResult, 1)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		code, err := runWatch([]string{"class", root, "--language", "go", "--interval", "5ms", "--debounce", "15ms", "--quiet", "-o", output}, commonOptions{ctx: ctx}, io.Discard, &logs)
		finished <- packageCLIResult{code: code, err: err}
	}()
	defer func() {
		cancel()
		select {
		case <-stopped:
		case <-time.After(10 * time.Second):
			t.Error("watch did not stop after cancellation")
		}
	}()
	readOutput := func() string { content, _ := os.ReadFile(output); return string(content) }
	awaitWatch(t, func() bool { return strings.Contains(readOutput(), "Original") })
	previous := readOutput()
	packageCLIWrite(t, source, "package app\ntype Updated struct{}\n")
	packageCLIWrite(t, broken, "package app\nfunc Broken( {\n")
	awaitWatch(t, func() bool { return logs.contains(broken) })
	if readOutput() != previous {
		t.Fatal("partial parse replaced the last successful diagram")
	}
	packageCLIWrite(t, broken, "package app\ntype Repaired struct{}\n")
	awaitWatch(t, func() bool {
		out := readOutput()
		return strings.Contains(out, "Updated") && strings.Contains(out, "Repaired") && !strings.Contains(out, "Original")
	})
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(broken); err != nil {
		t.Fatal(err)
	}
	awaitWatch(t, func() bool {
		out := readOutput()
		return !strings.Contains(out, "Updated") && !strings.Contains(out, "Repaired") && strings.Contains(out, "@enduml")
	})
	cancel()
	select {
	case result := <-finished:
		if result.code != exitOK || result.err != nil {
			t.Fatalf("cancel did not stop cleanly: %+v", result)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("watch remained running")
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".umlgen-watch-") {
			t.Fatal("watch leaked unfinished staging")
		}
	}
}

func TestParseCacheIsSharedAcrossScanScopeOutputAndWatch(t *testing.T) {
	cache := filepath.Join(t.TempDir(), "cache")
	t.Setenv("UMLGEN_CACHE_DIR", cache)
	root := t.TempDir()
	writeJava(t, root, "Type.java", "package sample; public class Type {}")
	requireEntries := func() {
		t.Helper()
		entries, err := filepath.Glob(filepath.Join(cache, "java", "*.json"))
		if err != nil || len(entries) != 1 {
			t.Fatalf("cache entries=%v err=%v", entries, err)
		}
	}
	runClass := func(wantStats string, extra ...string) {
		t.Helper()
		var stdout, stderr strings.Builder
		args := append([]string{"class", root, "--verbose"}, extra...)
		code, err := Run(args, &stdout, &stderr)
		if err != nil || code != exitOK || stderr.Len() != 0 || !strings.Contains(stdout.String(), wantStats) {
			t.Fatalf("%v: code=%d err=%v stdout=%s stderr=%s", extra, code, err, stdout.String(), stderr.String())
		}
		requireEntries()
	}
	runClass("Cache hits: 0, misses: 1", "-o", filepath.Join(root, "first.puml"))
	runClass("Cache hits: 1, misses: 0", "-o", filepath.Join(t.TempDir(), "second.puml"), "--exclude", "**/vendor/**")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var logs watchLog
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		_, _ = runWatch([]string{"class", root, "--interval", "5ms", "--debounce", "15ms", "--verbose", "-o", filepath.Join(root, "watch.puml")}, commonOptions{ctx: ctx}, &logs, &logs)
	}()
	awaitWatch(t, func() bool { return logs.contains("Cache hits:") })
	cancel()
	select {
	case <-stopped:
	case <-time.After(10 * time.Second):
		t.Fatal("watch did not stop after cancellation")
	}
	if !logs.contains("Cache hits: 1, misses: 0") || logs.contains("misses: 1") {
		logs.mu.Lock()
		defer logs.mu.Unlock()
		t.Fatalf("watch missed the cache warmed by class:\n%s", logs.text.String())
	}
	requireEntries()
}
