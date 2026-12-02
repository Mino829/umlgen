package gitcmd

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func plainGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = dir
	if out, err := command.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

// marker returns a program that records that it ran, and the record's path.
func marker(t *testing.T) (program, record string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("marker shell script is not executable on Windows")
	}
	dir := t.TempDir()
	program, record = filepath.Join(dir, "program"), filepath.Join(dir, "ran")
	if err := os.WriteFile(program, []byte("#!/bin/sh\necho ran >> '"+record+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return program, record
}

func ran(t *testing.T, record string) bool {
	t.Helper()
	_, err := os.Stat(record)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return err == nil
}

func repository(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	plainGit(t, root, "init", "-q")
	plainGit(t, root, "config", "user.email", "umlgen@example.test")
	plainGit(t, root, "config", "user.name", "umlgen test")
	for _, content := range []string{"one\n", "two\n"} {
		if err := os.WriteFile(filepath.Join(root, "tracked.txt"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		plainGit(t, root, "add", ".")
		plainGit(t, root, "commit", "-q", "-m", strings.TrimSpace(content))
	}
	return root
}

func TestCommandKeepsCallerEnvironmentAndDirectory(t *testing.T) {
	t.Setenv("UMLGEN_GITCMD_TEST", "kept")
	command := Command("some/dir", "rev-parse", "HEAD")
	if command.Dir != "some/dir" || !slices.Contains(command.Env, "UMLGEN_GITCMD_TEST=kept") {
		t.Fatalf("dir=%q env lost caller variables", command.Dir)
	}
	if args := command.Args; len(args) < 3 || !slices.Equal(args[len(args)-2:], []string{"rev-parse", "HEAD"}) {
		t.Fatalf("arguments = %q", command.Args)
	}
	for _, setting := range []string{"GIT_NO_LAZY_FETCH=1", "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0"} {
		if !slices.Contains(command.Env, setting) {
			t.Errorf("environment lacks %s", setting)
		}
	}
}

func TestCommandReadsRepositoryLikeGit(t *testing.T) {
	root := repository(t)
	out, err := Command(root, "show", "HEAD~1:tracked.txt").Output()
	if err != nil || string(out) != "one\n" {
		t.Fatalf("show = %q, %v", out, err)
	}
	if err := os.WriteFile(filepath.Join(root, "tracked.txt"), []byte("three\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err = Command(root, "diff", "--name-status", "HEAD").Output()
	if err != nil || string(out) != "M\ttracked.txt\n" {
		t.Fatalf("diff = %q, %v", out, err)
	}
	// A work tree attached to a bare repository is still a work tree.
	bare := filepath.Join(t.TempDir(), "bare.git")
	plainGit(t, root, "clone", "-q", "--bare", root, bare)
	linked := filepath.Join(t.TempDir(), "linked")
	plainGit(t, bare, "worktree", "add", "-q", linked, "HEAD")
	out, err = Command(linked, "show", "HEAD:tracked.txt").Output()
	if err != nil || string(out) != "two\n" {
		t.Fatalf("linked work tree show = %q, %v", out, err)
	}
}

func TestCommandDoesNotRunFilesystemMonitor(t *testing.T) {
	program, record := marker(t)
	root := repository(t)
	plainGit(t, root, "config", "core.fsmonitor", program)
	for _, args := range [][]string{
		{"diff", "--name-status", "HEAD"},
		{"ls-files", "--others", "--exclude-standard"},
		{"status", "--porcelain"},
	} {
		if out, err := Command(root, args...).CombinedOutput(); err != nil {
			t.Fatalf("git %q: %v\n%s", args, err, out)
		}
		if ran(t, record) {
			t.Fatalf("git %q ran the repository's filesystem monitor", args)
		}
	}
}

func TestCommandDoesNotFetchMissingObjects(t *testing.T) {
	program, record := marker(t)
	origin := repository(t)
	plainGit(t, origin, "config", "uploadpack.allowFilter", "true")
	clone := filepath.Join(t.TempDir(), "clone")
	plainGit(t, origin, "clone", "-q", "--filter=blob:none", "file://"+filepath.ToSlash(origin), clone)
	plainGit(t, clone, "config", "remote.origin.url", "ssh://umlgen.invalid/repository.git")
	plainGit(t, clone, "config", "core.sshCommand", program)

	// The previous commit's blob was never downloaded.
	read := []string{"cat-file", "-p", "HEAD~1:tracked.txt"}
	for _, drop := range []string{"", "GIT_NO_LAZY_FETCH=1"} {
		// The protocol allow-list must also suffice for older Git that
		// doesn't understand GIT_NO_LAZY_FETCH.
		command := Command(clone, read...)
		command.Env = slices.DeleteFunc(command.Env, func(entry string) bool { return entry == drop })
		if out, err := command.CombinedOutput(); err == nil {
			t.Fatalf("without %q: missing object was read: %s", drop, out)
		}
		if ran(t, record) {
			t.Fatalf("without %q: reading a missing object ran the repository's transport command", drop)
		}
	}
	// Objects that are present stay readable.
	if out, err := Command(clone, "cat-file", "-p", "HEAD:tracked.txt").Output(); err != nil || string(out) != "two\n" {
		t.Fatalf("present object = %q, %v", out, err)
	}
}

func TestCommandIgnoresBareRepositoryInsideTree(t *testing.T) {
	version, err := exec.Command("git", "version").Output()
	var major, minor int
	if _, scanErr := fmt.Sscanf(string(version), "git version %d.%d", &major, &minor); err != nil || scanErr != nil {
		t.Fatalf("git version = %q: %v %v", version, err, scanErr)
	}
	if major < 2 || major == 2 && minor < 38 {
		t.Skip("safe.bareRepository needs Git 2.38")
	}
	embedded := filepath.Join(t.TempDir(), "docs", "fixture.git")
	plainGit(t, t.TempDir(), "init", "-q", "--bare", embedded)
	if out, err := Command(embedded, "rev-parse", "--git-dir").CombinedOutput(); err == nil {
		t.Fatalf("bare repository below the working directory was adopted: %s", out)
	}
}
