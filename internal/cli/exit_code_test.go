package cli

import (
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

// failingRendererArgs selects a renderer that always fails, independent of
// any PlantUML installed on the test machine.
func failingRendererArgs(t *testing.T) []string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "intentional render failure", http.StatusInternalServerError)
	}))
	t.Cleanup(server.Close)
	return []string{"--format", "svg", "--renderer", "server", "--server-url", server.URL}
}

func TestIncompleteAnalysisOutranksRenderFailure(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, output string) []string
	}{
		{"sequence", func(t *testing.T, output string) []string {
			root := t.TempDir()
			packageCLIWrite(t, filepath.Join(root, "go.mod"), "module example.test/errors\n\ngo 1.25\n")
			packageCLIWrite(t, filepath.Join(root, "flow.go"), "package flow\nfunc Entry() { Missing() }\n")
			return []string{"sequence", root, "--language=go", "--entry=Entry", "-o", output}
		}},
		{"activity", func(t *testing.T, output string) []string {
			root := t.TempDir()
			activityFixture(t, "go", root)
			packageCLIWrite(t, filepath.Join(root, "broken.go"), "package flow\nfunc Broken( {\n")
			return []string{"activity", root, "--language", "go", "--function", "ProcessOrder", "-o", output}
		}},
		{"state", func(t *testing.T, output string) []string {
			root := t.TempDir()
			definition := stateFixture(t, "go", root)
			packageCLIWrite(t, filepath.Join(root, "broken.go"), "package connection\nfunc Broken( {\n")
			return []string{"state", root, "--language", "go", "--state-config", definition, "-o", output}
		}},
		{"component", func(t *testing.T, output string) []string {
			root := t.TempDir()
			definition := componentFixture(t, "go", root)
			packageCLIWrite(t, filepath.Join(root, "broken.go"), "package broken\nfunc Broken( {\n")
			return []string{"component", root, "--language", "go", "--boundary-config", definition, "-o", output}
		}},
		{"deployment", func(t *testing.T, output string) []string {
			manifest := filepath.Join(t.TempDir(), "compose.yaml")
			packageCLIWrite(t, manifest, "services:\n  api:\n    build: .\n")
			return []string{"deployment", "--manifest", manifest, "-o", output}
		}},
		{"package diff", func(t *testing.T, output string) []string {
			root := packageDiffRepo(t, "go")
			first := packageDiffSource(t, root, "go", "a", "First", "b.Model")
			packageDiffSource(t, root, "go", "b", "Model", "")
			base := packageDiffCommit(t, root, "base")
			packageCLIWrite(t, first, "package a\ntype First struct {\n")
			head := packageDiffCommit(t, root, "unparseable source")
			return []string{"diff", base + ".." + head, "--diagram=package", "--language", "go", "-o", output}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			output := filepath.Join(t.TempDir(), "diagram.puml")
			args := append(tc.setup(t, output), failingRendererArgs(t)...)
			result := packageCLIRun(args...)
			if result.code != exitParse || result.err == nil || !strings.Contains(result.err.Error(), "incomplete") {
				t.Fatalf("render failure hid incomplete analysis: code=%d err=%v stderr=%s", result.code, result.err, result.stderr)
			}
			if !strings.Contains(result.stderr, "SVG rendering failed") {
				t.Fatalf("render failure warning missing: %s", result.stderr)
			}
			if !strings.Contains(packageCLIRead(t, output), "@enduml") {
				t.Fatal("partial PlantUML was not kept")
			}
		})
	}
}

func TestDefinitionConfigReadAndValidationExitCodes(t *testing.T) {
	cases := []struct {
		name, flag string
		args       func(t *testing.T, root string) []string
	}{
		{"component", "--boundary-config", func(t *testing.T, root string) []string {
			componentFixture(t, "go", root)
			return []string{"component", root, "--language", "go"}
		}},
		{"state", "--state-config", func(t *testing.T, root string) []string {
			stateFixture(t, "go", root)
			return []string{"state", root, "--language", "go"}
		}},
		{"deployment", "--boundary-config", func(t *testing.T, root string) []string {
			manifest := filepath.Join(root, "compose.yaml")
			packageCLIWrite(t, manifest, "services:\n  api: {image: api:1}\n")
			return []string{"deployment", "--manifest", manifest}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			output := filepath.Join(t.TempDir(), "diagram.puml")
			packageCLIWrite(t, output, "previous diagram")
			args := append(tc.args(t, root), "-o", output)

			missing := packageCLIRun(append(args, tc.flag, filepath.Join(root, "missing.yaml"))...)
			if missing.code != exitError || !errors.Is(missing.err, fs.ErrNotExist) || !strings.Contains(missing.err.Error(), "read ") {
				t.Fatalf("missing config was not a read error: code=%d err=%v", missing.code, missing.err)
			}
			invalid := filepath.Join(root, "invalid.yaml")
			packageCLIWrite(t, invalid, "version: 2\n")
			rejected := packageCLIRun(append(args, tc.flag, invalid)...)
			if rejected.code != exitArgs || rejected.err == nil {
				t.Fatalf("invalid config was not a validation error: code=%d err=%v", rejected.code, rejected.err)
			}
			if got := packageCLIRead(t, output); got != "previous diagram" {
				t.Fatalf("config failure replaced previous output: %s", got)
			}
		})
	}
}
