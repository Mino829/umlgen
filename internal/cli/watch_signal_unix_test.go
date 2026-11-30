//go:build unix

package cli

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestWatchSIGTERMCancelsRendererAndRemovesStage(t *testing.T) {
	const helper = "UMLGEN_WATCH_SIGTERM_HELPER"
	if os.Getenv(helper) == "1" {
		at := slices.Index(os.Args, "--")
		if at < 0 {
			t.Fatal("missing CLI arguments")
		}
		var stdout, stderr bytes.Buffer
		code, err := Run(os.Args[at+1:], &stdout, &stderr)
		fmt.Print(stdout.String())
		if code != exitOK || err != nil {
			t.Fatalf("code=%d err=%v stderr=%s", code, err, stderr.String())
		}
		return
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := watchTestRoot(t)
	packageCLIWrite(t, filepath.Join(root, "src", "app.go"), "package app\ntype App struct{}\n")
	// The renderer records its PID and then blocks, so SIGTERM arrives while
	// the generation is staged and a renderer child is running.
	bin := t.TempDir()
	pidFile := filepath.Join(root, "renderer.pid")
	script := fmt.Sprintf("#!/bin/sh\necho $$ > %q\nexec sleep 30\n", pidFile)
	if err := os.WriteFile(filepath.Join(bin, "plantuml"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	outputDir := filepath.Join(root, "out")
	command := exec.Command(executable, "-test.run=^TestWatchSIGTERMCancelsRendererAndRemovesStage$", "--",
		"watch", "class", filepath.Join(root, "src"), "--language", "go", "--format", "svg", "--renderer", "local",
		"-o", filepath.Join(outputDir, "model.puml"))
	command.Dir = root
	command.Env = append(os.Environ(), helper+"=1", "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	var logs watchLog
	command.Stdout, command.Stderr = &logs, &logs
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- command.Wait() }()
	t.Cleanup(func() {
		_ = command.Process.Kill()
		<-done
	})
	var pid int
	awaitWatch(t, func() bool {
		data, _ := os.ReadFile(pidFile)
		pid, err = strconv.Atoi(strings.TrimSpace(string(data)))
		return err == nil && pid > 0
	})
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	if stages, _ := filepath.Glob(filepath.Join(outputDir, ".umlgen-watch-*")); len(stages) != 1 {
		t.Fatalf("rendering was not staged: %v", stages)
	}
	if err := command.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		done <- err
		if err != nil {
			t.Fatalf("watch did not stop cleanly on SIGTERM: %v\n%s", err, logs.text.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("watch did not stop after SIGTERM")
	}
	if stages, _ := filepath.Glob(filepath.Join(outputDir, ".umlgen-watch-*")); len(stages) != 0 {
		t.Fatalf("SIGTERM left staging directories: %v", stages)
	}
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("SIGTERM left renderer child %d running: %v", pid, err)
	}
}
