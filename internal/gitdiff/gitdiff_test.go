package gitdiff

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/scanner"
)

func TestAnalyzeAddedModifiedAndDeletedFiles(t *testing.T) {
	root := t.TempDir()
	git(t, root, "init")
	git(t, root, "config", "user.email", "umlgen@example.test")
	git(t, root, "config", "user.name", "umlgen test")
	write(t, root, "Keep.java", "class Keep {}")
	write(t, root, "Delete.java", "class Delete {}")
	git(t, root, "add", ".")
	git(t, root, "commit", "-m", "base")

	write(t, root, "Keep.java", "class Keep { int value; }")
	write(t, root, "Added.java", "class Added {}")
	write(t, root, "Untracked.java", "class Untracked {}")
	if err := os.Remove(filepath.Join(root, "Delete.java")); err != nil {
		t.Fatal(err)
	}
	git(t, root, "add", "-A")
	git(t, root, "reset", "Untracked.java")

	result, err := Analyze(root, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if result.Current["Keep.java"] != model.Modified {
		t.Fatalf("modified = %#v", result.Current)
	}
	if result.Current["Added.java"] != model.Added {
		t.Fatalf("added = %#v", result.Current)
	}
	if result.Current["Untracked.java"] != model.Added {
		t.Fatalf("untracked = %#v", result.Current)
	}
	if change, ok := result.ChangeFor(filepath.Join(root, "Keep.java")); !ok || change != model.Modified {
		t.Fatalf("ChangeFor(Keep.java) = %q, %v", change, ok)
	}
	checkDeleted(t, result, "Delete.java", "class Delete {}")
}

func TestReadDeletedRejectsOversizedSource(t *testing.T) {
	root := t.TempDir()
	git(t, root, "init")
	git(t, root, "config", "user.email", "umlgen@example.test")
	git(t, root, "config", "user.name", "umlgen test")
	write(t, root, "Large.java", "class Large {}")
	if err := os.Truncate(filepath.Join(root, "Large.java"), scanner.MaxSourceBytes+1); err != nil {
		t.Fatal(err)
	}
	git(t, root, "add", "--", "Large.java")
	git(t, root, "commit", "-m", "base")
	git(t, root, "rm", "--", "Large.java")
	result, err := Analyze(root, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := result.ReadDeleted("Large.java"); err == nil || !strings.Contains(err.Error(), "exceeds the 16 MiB limit") {
		t.Fatalf("oversized deleted source: %v", err)
	}
}

func TestAnalyzePreservesGitPathBytes(t *testing.T) {
	modified := "変更.java"
	renamedTo := "新しい.go"
	untracked := " 未追跡.go"
	if runtime.GOOS != "windows" {
		modified = "変更\t.java"
		renamedTo = "新しい\n.go"
		untracked = " 未追跡\n.go"
	}
	const deleted = " 削除.java"
	const added = "追加.java"
	const renameSource = "旧.go"
	const deletedSource = "class Removed {}"

	root := t.TempDir()
	git(t, root, "init")
	git(t, root, "config", "user.email", "umlgen@example.test")
	git(t, root, "config", "user.name", "umlgen test")
	git(t, root, "config", "core.quotePath", "true")
	write(t, root, modified, "class Changed {}")
	write(t, root, deleted, deletedSource)
	write(t, root, renameSource, "package project\n\ntype Moved struct{}\n")
	git(t, root, "add", ".")
	git(t, root, "commit", "-m", "base")
	write(t, root, modified, "class Changed { int value; }")
	write(t, root, added, "class Added {}")
	git(t, root, "add", "--", added)
	git(t, root, "rm", "--", deleted)
	git(t, root, "mv", "--", renameSource, renamedTo)
	write(t, root, untracked, "package project\n\ntype Untracked struct{}\n")

	result, err := Analyze(root, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]model.ChangeKind{
		modified: model.Modified, added: model.Added, renamedTo: model.Modified, untracked: model.Added,
	} {
		if got, ok := result.ChangeFor(filepath.Join(root, path)); !ok || got != want {
			t.Errorf("ChangeFor(%q) = %q, %v; want %q", path, got, ok, want)
		}
	}
	if _, ok := result.ChangeFor(filepath.Join(root, renameSource)); ok {
		t.Errorf("rename source %q should not be a changed current path", renameSource)
	}
	checkDeleted(t, result, deleted, deletedSource)
}

func checkDeleted(t *testing.T, result Result, name, want string) {
	t.Helper()
	if len(result.Deleted) != 1 || result.Deleted[0] != name {
		t.Fatalf("deleted files = %q; want only %q", result.Deleted, name)
	}
	content, err := result.ReadDeleted(result.Deleted[0])
	if err != nil || string(content) != want {
		t.Fatalf("deleted content = %q, %v; want %q", content, err, want)
	}
}

func TestAnalyzeMatchesClassSourceExtensions(t *testing.T) {
	root := t.TempDir()
	git(t, root, "init")
	git(t, root, "config", "user.email", "umlgen@example.test")
	git(t, root, "config", "user.name", "umlgen test")
	const removed = "Removed.gO"
	const historical = "package source; type Historical struct{}"
	write(t, root, "Tracked.JAVA", "class Tracked {}")
	write(t, root, removed, historical)
	write(t, root, "Removed_Test.GO", "package source")
	git(t, root, "add", ".")
	git(t, root, "commit", "-m", "base")

	write(t, root, "Tracked.JAVA", "class Tracked { int changed; }")
	write(t, root, "Untracked.Go", "package source; type Untracked struct{}")
	write(t, root, "Untracked_TEST.Go", "package source")
	git(t, root, "rm", removed, "Removed_Test.GO")

	result, err := Analyze(root, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Current) != 2 || result.Current["Tracked.JAVA"] != model.Modified || result.Current["Untracked.Go"] != model.Added {
		t.Fatalf("unexpected class source changes: %v", result.Current)
	}
	checkDeleted(t, result, removed, historical)
}

func TestAnalyzeCommitsIgnoresCheckoutIndexAndWorkingTree(t *testing.T) {
	root := t.TempDir()
	git(t, root, "init", "-b", "base")
	git(t, root, "config", "user.email", "umlgen@example.test")
	git(t, root, "config", "user.name", "umlgen test")
	const name = "Removed.java"
	write(t, root, name, "class Historical {}")
	git(t, root, "add", ".")
	git(t, root, "commit", "-m", "base")
	git(t, root, "switch", "-c", "without-source")
	git(t, root, "rm", name)
	git(t, root, "commit", "-m", "delete")
	git(t, root, "switch", "base")
	write(t, root, name, "class Diverged {}")
	git(t, root, "commit", "-am", "diverge")
	write(t, root, name, "class Staged {}")
	git(t, root, "add", name)
	write(t, root, name, "class WorkingTree {}")
	write(t, root, "Untracked.java", "class Untracked {}")

	result := analyzeCommits(t, root, "base~1", "without-source")
	if len(result.Current) != 0 {
		t.Fatalf("working-tree sources in a commit comparison: %v", result.Current)
	}
	checkDeleted(t, result, name, "class Historical {}")
}

func TestAnalyzeConcurrentRepositories(t *testing.T) {
	for _, name := range []string{"First", "Second"} {
		root := t.TempDir()
		git(t, root, "init")
		git(t, root, "config", "user.email", "umlgen@example.test")
		git(t, root, "config", "user.name", "umlgen test")
		modified := name + ".java"
		deleted := name + "Deleted.java"
		deletedContent := "class " + name + "Deleted {}"
		write(t, root, modified, "class "+name+" {}")
		write(t, root, deleted, deletedContent)
		git(t, root, "add", ".")
		git(t, root, "commit", "-m", "base")
		write(t, root, modified, "class "+name+" { int revision; }")
		if err := os.Remove(filepath.Join(root, deleted)); err != nil {
			t.Fatal(err)
		}
		nested := filepath.Join(root, "nested")
		if err := os.Mkdir(nested, 0o755); err != nil {
			t.Fatal(err)
		}
		expectedRoot, err := os.Stat(root)
		if err != nil {
			t.Fatal(err)
		}

		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for range 10 {
				result, err := Analyze(nested, "HEAD")
				if err != nil {
					t.Fatal(err)
				}
				actualRoot, err := os.Stat(result.Root)
				if err != nil || !os.SameFile(expectedRoot, actualRoot) {
					t.Fatalf("root %q does not identify repository %q: %v", result.Root, root, err)
				}
				if len(result.Current) != 1 || result.Current[modified] != model.Modified {
					t.Fatalf("current files = %#v, want only %s modified", result.Current, modified)
				}
				checkDeleted(t, result, deleted, deletedContent)
			}
		})
	}
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = dir
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, output)
	}
}

func write(t *testing.T, root, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// analyzeCommits compares two revisions as their exact commit IDs, like the
// snapshot loader that resolves them for AnalyzeCommits.
func analyzeCommits(t *testing.T, root, before, after string) Result {
	t.Helper()
	resolve := func(revision string) string {
		output, err := runGit(root, "rev-parse", "--verify", revision+"^{commit}")
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(output))
	}
	result, err := AnalyzeCommits(root, before+".."+after, resolve(before), resolve(after))
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestCaseInsensitiveCheckoutsMatchGitSpelling(t *testing.T) {
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// Use the physical root Git reports, so lexical spellings are compared.
	root := filepath.Join(parent, "Repo")
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, root, "init")
	git(t, root, "config", "user.email", "umlgen@example.test")
	git(t, root, "config", "user.name", "umlgen test")
	git(t, root, "config", "core.ignorecase", "false")
	write(t, root, "src/A.java", "class A {}")
	git(t, root, "add", ".")
	git(t, root, "commit", "-m", "base")
	write(t, root, "src/A.java", "class A { int value; }")
	git(t, root, "commit", "-am", "modify")
	// Lexical spellings: the folding must not depend on this filesystem.
	variant := filepath.Join(filepath.Dir(root), "repo")
	source := filepath.Join(variant, "Src", "A.java")

	result := analyzeCommits(t, root, "HEAD~1", "HEAD")
	// Windows paths are case-insensitive regardless of core.ignorecase:
	// filepath.Rel and EvalSymlinks fold the spelling there.
	if _, ok := result.ChangeFor(source); ok && runtime.GOOS != "windows" {
		t.Fatal("case-sensitive checkout matched another spelling")
	}
	if got, err := result.Spelling(root, filepath.Join(variant, "Src")); err != nil || got != filepath.Join(variant, "Src") {
		t.Fatalf("case-sensitive Spelling = %q, %v", got, err)
	}

	git(t, root, "config", "core.ignorecase", "true")
	result = analyzeCommits(t, root, "HEAD~1", "HEAD")
	if change, ok := result.ChangeFor(source); !ok || change != model.Modified {
		t.Fatalf("ChangeFor(%q) = %q, %v", source, change, ok)
	}
	for target, want := range map[string]string{
		variant:                                 root,
		filepath.Join(variant, "Src"):           filepath.Join(root, "src"),
		filepath.Join(variant, "SRC", "a.JAVA"): filepath.Join(root, "src", "A.java"),
		filepath.Join(variant, "Other"):         filepath.Join(root, "Other"),
	} {
		if got, err := result.Spelling(root, target); err != nil || got != want {
			t.Errorf("Spelling(%q) = %q, %v; want %q", target, got, err, want)
		}
	}

	// A case variant only in Git: its directory folds into src on disk.
	git(t, root, "config", "core.ignorecase", "false")
	git(t, root, "update-index", "--add", "--cacheinfo", "100644,"+hashObject(t, root, "class B {}")+",SRC/B.java")
	git(t, root, "commit", "-m", "case variant")
	git(t, root, "config", "core.ignorecase", "true")
	result = analyzeCommits(t, root, "HEAD~2", "HEAD")
	if got, err := result.Spelling(root, filepath.Join(root, "src")); err != nil || got != filepath.Join(root, "src") {
		t.Fatalf("exact Git spelling did not win: %q, %v", got, err)
	}
	if _, err := result.Spelling(root, filepath.Join(root, "Src")); err == nil || !strings.Contains(err.Error(), "differing only in case") {
		t.Fatalf("ambiguous case variants were not rejected: %v", err)
	}
	if change, ok := result.ChangeFor(filepath.Join(root, "src", "B.java")); !ok || change != model.Added {
		t.Fatalf("ChangeFor(src/B.java) = %q, %v", change, ok)
	}
}

func hashObject(t *testing.T, dir, content string) string {
	t.Helper()
	command := exec.Command("git", "hash-object", "-w", "--stdin")
	command.Dir = dir
	command.Stdin = strings.NewReader(content)
	output, err := command.Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(output))
}
