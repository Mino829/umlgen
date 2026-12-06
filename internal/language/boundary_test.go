package language

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDetectionIgnoresMarkersOutsideBoundary(t *testing.T) {
	outer := t.TempDir()
	target := filepath.Join(outer, "target")
	for name, content := range map[string]string{
		"go.mod":            "module example.com/outer\n",
		"pyproject.toml":    "[project]\nname = \"outer\"\n",
		"target/User.java":  "class User {}\n",
		"target/user.go":    "package user\n",
		"elsewhere/go.mod":  "module example.com/elsewhere\n",
		"empty/placeholder": "",
	} {
		path := filepath.Join(outer, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Mixed sources fall back to markers; the outer ones must not decide.
	if selected, err := Select("auto", []string{target}, nil, nil); err == nil || !strings.Contains(err.Error(), "both Java and Go") {
		t.Fatalf("selected %v, %v; want the mixed-source error", selected, err)
	}
	// A link inside the boundary to an outer marker is not a marker.
	empty := filepath.Join(outer, "empty")
	if err := os.Symlink(filepath.Join(outer, "elsewhere", "go.mod"), filepath.Join(empty, "go.mod")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if selected, err := Select("auto", []string{empty}, nil, nil); err == nil {
		t.Fatalf("linked marker selected %v", selected)
	}
	// A marker inside the boundary still decides.
	if err := os.WriteFile(filepath.Join(target, "go.mod"), []byte("module example.com/target\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if selected, err := Select("auto", []string{target}, nil, nil); err != nil || selected.Name() != "go" {
		t.Fatalf("selected %v, %v; want go", selected, err)
	}
}
