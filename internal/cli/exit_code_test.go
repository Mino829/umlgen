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

func TestGoUnloadedImportsAreNotIncompleteAnalysis(t *testing.T) {
	root := t.TempDir()
	definition := stateFixture(t, "go", root)
	packageCLIWrite(t, filepath.Join(root, "serve.go"), `package connection
import (
	"context"
	"fmt"
	"net/http"

	"github.com/acme/kit"
	"github.com/charmbracelet/bubbletea"
	. "strings"
)
// Writer promotes the methods of an unloaded standard-library interface.
type Writer interface{ http.ResponseWriter }
func (c *Connection) Serve(ctx context.Context, client *http.Client, log kit.Logger, w Writer) error {
	resp, err := client.Get("http://example.test")
	if err != nil {
		return fmt.Errorf("get: %w", err)
	}
	defer resp.Body.Close()
	select {
	case <-ctx.Done():
		c.phase = Closed
		return ctx.Err()
	default:
	}
	log.Info("served")
	w.Header().Set("X-Served", ToUpper("yes"))
	_ = tea.NewProgram(nil)
	c.phase = Open
	return nil
}
`)
	// Build variants declare the same names; only the default build's file
	// is selected.
	packageCLIWrite(t, filepath.Join(root, "codec.go"), "//go:build !fast\n\npackage connection\nfunc codec() {}\n")
	packageCLIWrite(t, filepath.Join(root, "codec_fast.go"), "//go:build fast\n\npackage connection\nfunc codec() {}\n")
	runs := func(t *testing.T) (map[string]packageCLIResult, string, string) {
		dir := t.TempDir()
		sequence, activity := filepath.Join(dir, "sequence.puml"), filepath.Join(dir, "activity.puml")
		return map[string]packageCLIResult{
			"sequence": packageCLIRun("sequence", root, "--language", "go", "--entry", "Serve", "--explain", "-o", sequence),
			"activity": packageCLIRun("activity", root, "--language", "go", "--function", "Serve", "--explain", "-o", activity),
			"state":    packageCLIRun("state", root, "--language", "go", "--state-config", definition, "--explain", "-o", filepath.Join(dir, "state.puml")),
		}, sequence, activity
	}
	t.Run("standard library and external modules", func(t *testing.T) {
		results, sequence, activity := runs(t)
		for command, result := range results {
			if result.code != exitOK || result.err != nil || strings.Count(result.stderr, "unloaded-import") > 1 {
				t.Errorf("%s: code=%d err=%v stderr=%s", command, result.code, result.err, result.stderr)
			}
			var boundaries []string
			for _, line := range strings.Split(result.stdout, "\n") {
				if strings.Contains(line, "[unloaded-import]") {
					boundaries = append(boundaries, line)
				}
			}
			if len(boundaries) != 1 || !strings.Contains(boundaries[0], "net/http") || !strings.Contains(boundaries[0], "github.com/acme/kit") || !strings.Contains(boundaries[0], "github.com/charmbracelet/bubbletea") {
				t.Errorf("%s: --explain does not list the unloaded imports once: %q\n%s", command, boundaries, result.stdout)
			}
			if !strings.Contains(result.stdout, "[build-constraints]: Excluded by build constraints") || !strings.Contains(result.stdout, ": 1 file: codec_fast.go") {
				t.Errorf("%s: --explain does not report the excluded build variant:\n%s", command, result.stdout)
			}
		}
		diagram := packageCLIRead(t, sequence)
		for _, call := range []string{"fmt<U+002E>Errorf", "client<U+002E>Get", "w<U+002E>Header<U+0028><U+0029><U+002E>Set", "strings<U+002E>ToUpper", "github<U+002E>com<U+002F>charmbracelet<U+002F>bubbletea<U+002E>NewProgram"} {
			if !strings.Contains(diagram, `"external<U+003A> `+call+`"`) {
				t.Errorf("unloaded-import call %s not drawn as external:\n%s", call, diagram)
			}
		}
		if strings.Contains(diagram, "unresolved<U+003A>") {
			t.Errorf("unloaded-import call left unresolved:\n%s", diagram)
		}
		if diagram := packageCLIRead(t, activity); !strings.Contains(diagram, `"action<U+003A> external<U+003A> fmt<U+002E>Errorf<U+0028>`) || !strings.Contains(diagram, `"action<U+003A> external<U+003A> w<U+002E>Header<U+0028><U+0029><U+002E>Set<U+0028>`) || !strings.Contains(diagram, `external<U+003A> defer resp<U+002E>Body<U+002E>Close<U+0028><U+0029>`) {
			t.Errorf("activity does not label unloaded-import calls as external:\n%s", diagram)
		}
	})
	t.Run("source-spelled signatures", func(t *testing.T) {
		const selector = "example.test/state.(*Connection).Serve(context.Context,*http.Client,kit.Logger,example.test/state.Writer)"
		dir := t.TempDir()
		missing := packageCLIRun("sequence", root, "--language", "go", "--entry", "Missing", "-o", filepath.Join(dir, "missing.puml"))
		if missing.code == exitOK || missing.err == nil {
			t.Fatalf("unknown entry succeeded: code=%d", missing.code)
		}
		if candidates := missing.err.Error() + missing.stderr; !strings.Contains(candidates, selector) || strings.Contains(candidates, "invalid type") {
			t.Errorf("candidates are not source-spelled:\n%s", candidates)
		}
		for command, result := range map[string]packageCLIResult{
			"sequence": packageCLIRun("sequence", root, "--language", "go", "--entry", selector, "--explain", "-o", filepath.Join(dir, "sequence.puml")),
			"activity": packageCLIRun("activity", root, "--language", "go", "--function", selector, "--explain", "-o", filepath.Join(dir, "activity.puml")),
			"state":    packageCLIRun("state", root, "--language", "go", "--state-config", definition, "--explain", "-o", filepath.Join(dir, "state.puml")),
		} {
			if result.code != exitOK || result.err != nil {
				t.Errorf("%s: code=%d err=%v stderr=%s", command, result.code, result.err, result.stderr)
			}
			if !strings.Contains(result.stdout, selector) || strings.Contains(result.stdout+result.stderr, "invalid type") {
				t.Errorf("%s: --explain does not show the source-spelled signature:\n%s", command, result.stdout)
			}
		}
	})
	t.Run("genuine selected-source errors", func(t *testing.T) {
		packageCLIWrite(t, filepath.Join(root, "broken.go"), "package connection\nimport \"strings\"\nfunc Broken() string { return strings.ToUpper(undefinedName) }\n")
		results, _, _ := runs(t)
		for command, result := range results {
			if result.code != exitParse || result.err == nil || !strings.Contains(result.err.Error(), "incomplete") {
				t.Errorf("%s: undefined name not incomplete: code=%d err=%v", command, result.code, result.err)
			}
		}
	})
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
