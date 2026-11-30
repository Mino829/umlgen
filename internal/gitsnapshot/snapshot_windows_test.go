package gitsnapshot_test

import (
	"path/filepath"
	"testing"
)

func TestWindowsTargetSpellingMatchesGitTree(t *testing.T) {
	root := repository(t)
	put(t, root, "Src/Main/App.java", "package Main; class App {}")
	revision := commit(t, root, "mixed-case source")
	want := filepath.Join(root, "Src", "Main", "App.java")
	// Git's own init probe sets core.ignorecase on NTFS; rely on it here.
	rooted := root[len(filepath.VolumeName(root)):] + `\src\main`
	for _, target := range []string{`src\main`, `SRC\MAIN\app.JAVA`, rooted} {
		pair := load(t, revision, []string{target}, nil)
		if got := files(pair.After); len(got) != 1 || got[want] == "" {
			t.Fatalf("target %q did not select the tree spelling %s: %#v", target, want, got)
		}
	}
}
