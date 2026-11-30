package fsidentity_test

import (
	"path/filepath"
	"testing"

	"github.com/Mino829/umlgen/internal/fsidentity"
)

func TestAbsoluteKeepsWindowsRootedAndDriveRelativeRoots(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	volume := filepath.VolumeName(root)
	for path, want := range map[string]string{
		`\out\d.puml`:            volume + `\out\d.puml`,
		volume + `out\..\d.puml`: root + `\out\..\d.puml`,
		volume:                   root,
		`out\..\d.puml`:          root + `\out\..\d.puml`,
	} {
		if got, err := fsidentity.Absolute(path); err != nil || got != want {
			t.Errorf("Absolute(%q) = %q, %v; want %q", path, got, err, want)
		}
	}
	rooted := root[len(volume):] + `\future\d.puml`
	if got, err := fsidentity.Resolve(rooted); err != nil || got != filepath.Join(root, "future", "d.puml") {
		t.Errorf("Resolve(%q) = %q, %v; want below %q", rooted, got, err, root)
	}
}
