package cli

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// Watch observes project metadata only where the analysis reads it: inside
// the Git work tree, and never through a link.
func TestWatchIgnoresMetadataOutsideBoundaryAndLinkTargets(t *testing.T) {
	root := watchTestRoot(t)
	repo := filepath.Join(root, "repo")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	packageCLIWrite(t, filepath.Join(root, "go.mod"), "module example.com/outer\n")
	packageCLIWrite(t, filepath.Join(root, "pyproject.toml"), "[project]\nname = \"outer\"\n")
	packageCLIWrite(t, filepath.Join(root, "elsewhere", "go.mod"), "module example.com/elsewhere\n")
	packageCLIWrite(t, filepath.Join(repo, "src", "a.go"), "package a\n")
	if err := os.Symlink(filepath.Join(root, "elsewhere", "go.mod"), filepath.Join(repo, "src", "go.mod")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	t.Chdir(repo)
	req := watchTestRequest(t, "src")
	before := watchTestPlan(t, req)
	for _, outside := range []string{filepath.Join(root, "go.mod"), filepath.Join(root, "pyproject.toml")} {
		if _, seen := before.snapshot[outside]; seen {
			t.Fatalf("watch observes %s outside the work tree", outside)
		}
	}
	packageCLIWrite(t, filepath.Join(root, "go.mod"), "module example.com/changed\n")
	if err := os.Remove(filepath.Join(root, "pyproject.toml")); err != nil {
		t.Fatal(err)
	}
	packageCLIWrite(t, filepath.Join(root, "elsewhere", "go.mod"), "module example.com/changed\n")
	if after := watchTestPlan(t, req); !reflect.DeepEqual(before.snapshot, after.snapshot) {
		t.Fatal("a change outside the boundary or behind a link was observed")
	}
	// Metadata inside the work tree is still observed.
	packageCLIWrite(t, filepath.Join(repo, "go.mod"), "module example.com/repo\n")
	if after := watchTestPlan(t, req); reflect.DeepEqual(before.snapshot, after.snapshot) {
		t.Fatal("module file inside the work tree was not observed")
	}
}
