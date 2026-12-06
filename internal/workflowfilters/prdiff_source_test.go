package workflowfilters_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// PR head controls every component of source. Each one is checked right after
// PR head is checked out, whether or not it exists, and a source removed at PR
// head is then recreated as an empty target inside the checkout.
func TestPRDiffSourceStaysInsideWorkspace(t *testing.T) {
	workflow, r := preparePRDiff(t)
	r.outputs["revisions"] = map[string]string{
		"base-sha": strings.Repeat("a", 40), "head-sha": strings.Repeat("b", 40),
		"comparison-base-sha": strings.Repeat("a", 40),
	}
	r.outputs["sources"] = map[string]string{"no-source-changes": "false", "head-has-source": "false"}
	r.outputs["config"] = map[string]string{"path": filepath.Join(r.workDir, "review-config")}
	if err := os.WriteFile(r.outputs["config"]["path"], []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.replay(t, "", "", 0)
	outside := t.TempDir()
	if err := os.MkdirAll(filepath.Join(outside, "existing", "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "existing", "src", "Secret.java"), []byte("class Secret {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(r.workDir, "linked")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Symlink(filepath.Join(outside, "dangling"), filepath.Join(r.workDir, "dangling")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "existing"), filepath.Join(r.workDir, "target")); err != nil {
		t.Fatal(err)
	}
	validate := workflow.step(t, "generate", "source-path")
	for _, source := range []string{
		"linked", "linked/existing", "linked/existing/src", "target", "target/src", "./target/",
		"linked/removed/src", "dangling", "../escape/src", "a/../../escape", "missing/../../escape", outside + "/abs",
	} {
		t.Run(source, func(t *testing.T) {
			r.inputs["source"] = source
			if result := r.run(t, validate); result.err == nil {
				t.Fatalf("step accepted source %q\n%s", source, result.stdout)
			}
		})
	}
	for _, source := range []string{".", "removed/./deep/"} {
		r.inputs["source"] = source
		if result := r.run(t, validate); result.err != nil {
			t.Fatalf("source %q: %v\n%s", source, result.err, result.stdout)
		}
	}
	if result := r.run(t, workflow.step(t, "generate", "diagram")); result.err != nil {
		t.Fatalf("removed source: %v\n%s\n%s", result.err, result.stdout, result.stderr)
	}
	if info, err := os.Lstat(filepath.Join(r.workDir, "removed", "deep")); err != nil || !info.IsDir() {
		t.Fatalf("removed source was not recreated: %v, %v", info, err)
	}
	if entries, err := os.ReadDir(outside); err != nil || len(entries) != 1 {
		t.Fatalf("created outside the workspace: %v, %v", entries, err)
	}
}
