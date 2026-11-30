package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWatchRootRelativeOutputCollisionUsesItsOwnRoot(t *testing.T) {
	root := watchTestRoot(t)
	packageCLIWrite(t, filepath.Join(root, "src", "A.java"), "class A {}")
	if err := os.Mkdir(filepath.Join(root, "work"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(filepath.Join(root, "work"))
	// \dir\src\A.java names the source on the current drive, not work\dir\src.
	output := root[len(filepath.VolumeName(root)):] + `\src\A.java`
	if _, err := resolveWatchPlan(watchTestRequest(t, `..\src`, "--language", "java", "--output", output)); err == nil || !strings.Contains(err.Error(), "collides") {
		t.Fatalf("expected root-relative output %s to collide with the source, got %v", output, err)
	}
	if got := packageCLIRead(t, filepath.Join(root, "src", "A.java")); got != "class A {}" {
		t.Fatal("planning modified the Java source")
	}
}
