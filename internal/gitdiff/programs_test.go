package gitdiff

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Mino829/umlgen/internal/model"
)

// programRepository commits Keep.java and Delete.java, then modifies the first
// and deletes the second. Every program the repository configures appends to
// the returned record when it runs.
func programRepository(t *testing.T) (root, program, record string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("marker shell script is not executable on Windows")
	}
	dir := t.TempDir()
	program, record = filepath.Join(dir, "program"), filepath.Join(dir, "ran")
	if err := os.WriteFile(program, []byte("#!/bin/sh\necho ran >> '"+record+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	root = t.TempDir()
	git(t, root, "init")
	git(t, root, "config", "user.email", "umlgen@example.test")
	git(t, root, "config", "user.name", "umlgen test")
	write(t, root, "Keep.java", "class Keep {}")
	write(t, root, "Delete.java", "class Delete {}")
	git(t, root, "add", ".")
	git(t, root, "commit", "-m", "base")
	write(t, root, "Keep.java", "class Keep { int value; }")
	if err := os.Remove(filepath.Join(root, "Delete.java")); err != nil {
		t.Fatal(err)
	}
	return root, program, record
}

func requireNoProgramRan(t *testing.T, record string) {
	t.Helper()
	if data, err := os.ReadFile(record); err == nil {
		t.Fatalf("inspecting the diff ran a repository-configured program:\n%s", data)
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestAnalyzeDoesNotRunRepositoryPrograms(t *testing.T) {
	root, program, record := programRepository(t)
	write(t, root, ".gitattributes", "*.java filter=convert diff=convert\n")
	git(t, root, "config", "core.fsmonitor", program)
	git(t, root, "config", "diff.external", program)
	git(t, root, "config", "diff.convert.textconv", program)
	git(t, root, "config", "diff.convert.command", program)
	git(t, root, "config", "filter.convert.clean", program)
	git(t, root, "config", "filter.convert.smudge", program)
	git(t, root, "config", "filter.convert.required", "true")

	result, err := Analyze(root, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Current) != 1 || result.Current["Keep.java"] != model.Modified || len(result.Deleted) != 1 || result.Deleted[0] != "Delete.java" {
		t.Fatalf("current=%v deleted=%v", result.Current, result.Deleted)
	}
	content, err := result.ReadDeleted("Delete.java")
	if err != nil || string(content) != "class Delete {}" {
		t.Fatalf("deleted source = %q, %v", content, err)
	}
	requireNoProgramRan(t, record)
}

func TestAnalyzeDisablesLongRunningFilterProcess(t *testing.T) {
	root, program, record := programRepository(t)
	write(t, root, ".gitattributes", "*.java filter=convert\n")
	git(t, root, "config", "filter.convert.process", program)
	git(t, root, "config", "filter.convert.required", "true")
	result, err := Analyze(root, "HEAD")
	if err != nil || result.Current["Keep.java"] != model.Modified {
		t.Fatalf("current=%v err=%v", result.Current, err)
	}
	requireNoProgramRan(t, record)
}

func TestAnalyzeRejectsFilterDriverItCannotDisable(t *testing.T) {
	root, program, record := programRepository(t)
	write(t, root, ".gitattributes", "*.java filter=a=b\n")
	git(t, root, "config", "filter.a=b.clean", program)
	_, err := Analyze(root, "HEAD")
	if err == nil || !strings.Contains(err.Error(), "cannot be disabled") {
		t.Fatalf("expected the comparison to be refused, got %v", err)
	}
	requireNoProgramRan(t, record)
}
