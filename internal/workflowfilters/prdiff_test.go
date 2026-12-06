package workflowfilters_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/Mino829/umlgen/internal/language/langspec"
)

// The tests below run the shell steps of the shipped workflows as written,
// with stand-ins for the released CLI and the network.

type workflowStep struct {
	ID   string            `yaml:"id"`
	Name string            `yaml:"name"`
	Uses string            `yaml:"uses"`
	Run  string            `yaml:"run"`
	Env  map[string]string `yaml:"env"`
	With map[string]any    `yaml:"with"`
}

type workflowJob struct {
	Uses        string            `yaml:"uses"`
	Env         map[string]string `yaml:"env"`
	Permissions map[string]string `yaml:"permissions"`
	With        map[string]any    `yaml:"with"`
	Steps       []workflowStep    `yaml:"steps"`
}

type workflowDocument struct {
	On struct {
		WorkflowCall struct {
			Inputs map[string]struct {
				Default any `yaml:"default"`
			} `yaml:"inputs"`
		} `yaml:"workflow_call"`
	} `yaml:"on"`
	Jobs map[string]workflowJob `yaml:"jobs"`
}

func repositoryRoot(t *testing.T) string {
	t.Helper()
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate workflow test source")
	}
	return filepath.Join(filepath.Dir(source), "..", "..")
}

func readWorkflow(t *testing.T, name string) workflowDocument {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repositoryRoot(t), ".github", "workflows", name))
	if err != nil {
		t.Fatal(err)
	}
	var document workflowDocument
	if err := yaml.Unmarshal(data, &document); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return document
}

// step returns the step of job whose id or name is key.
func (w workflowDocument) step(t *testing.T, job, key string) workflowStep {
	t.Helper()
	for _, step := range w.Jobs[job].Steps {
		if step.ID == key || step.Name == key {
			return step
		}
	}
	t.Fatalf("job %q has no step %q", job, key)
	return workflowStep{}
}

// stepRunner runs "shell: bash" steps the way the Actions runner does and
// resolves the expressions in their env from inputs and earlier step outputs.
type stepRunner struct {
	bash    string
	temp    string // RUNNER_TEMP
	workDir string // GITHUB_WORKSPACE and the working directory
	bin     string // first PATH entry, for stand-in commands
	jobEnv  map[string]string
	context map[string]string            // other expressions, by their text
	inputs  map[string]string            // inputs.<name>
	outputs map[string]map[string]string // steps.<id>.outputs.<name>
}

type stepResult struct {
	stdout, stderr string
	err            error
}

func newStepRunner(t *testing.T) *stepRunner {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the workflow steps run on Linux runners; their shell is not exercised on Windows")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skipf("bash is required to execute the workflow steps: %v", err)
	}
	root := t.TempDir()
	r := &stepRunner{
		bash: bash, temp: filepath.Join(root, "temp"), workDir: filepath.Join(root, "work"), bin: filepath.Join(root, "bin"),
		context: map[string]string{"runner.temp": filepath.Join(root, "temp"), "github.token": "test-token"},
		inputs:  map[string]string{}, outputs: map[string]map[string]string{},
	}
	for _, dir := range []string{r.temp, r.workDir, r.bin} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

var workflowExpression = regexp.MustCompile(`\$\{\{\s*(.*?)\s*\}\}`)

func (r *stepRunner) evaluate(t *testing.T, text string) string {
	t.Helper()
	return workflowExpression.ReplaceAllStringFunc(text, func(match string) string {
		expression := workflowExpression.FindStringSubmatch(match)[1]
		if value, ok := r.context[expression]; ok {
			return value
		}
		parts := strings.Split(expression, ".")
		switch {
		case len(parts) == 2 && parts[0] == "inputs":
			value, ok := r.inputs[parts[1]]
			if !ok {
				t.Fatalf("workflow input %q has no test value", parts[1])
			}
			return value
		case len(parts) == 4 && parts[0] == "steps" && parts[2] == "outputs":
			outputs, ok := r.outputs[parts[1]]
			if !ok {
				t.Fatalf("expression %q reads a step that has not run", expression)
			}
			return outputs[parts[3]]
		}
		t.Fatalf("unsupported workflow expression %q", expression)
		return ""
	})
}

func (r *stepRunner) run(t *testing.T, step workflowStep, extraEnv ...string) stepResult {
	t.Helper()
	if step.Run == "" {
		t.Fatalf("step %q has no shell script", step.Name)
	}
	state := t.TempDir()
	script := filepath.Join(state, "step.sh")
	output := filepath.Join(state, "output")
	for path, data := range map[string]string{script: step.Run, output: ""} {
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	// The runner's command line for "shell: bash".
	cmd := exec.CommandContext(ctx, r.bash, "--noprofile", "--norc", "-eo", "pipefail", script)
	cmd.Dir = r.workDir
	cmd.Env = []string{
		"PATH=" + r.bin + string(os.PathListSeparator) + os.Getenv("PATH"),
		"HOME=" + state, "TMPDIR=" + state,
		"GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"RUNNER_TEMP=" + r.temp, "GITHUB_WORKSPACE=" + r.workDir,
		"GITHUB_OUTPUT=" + output, "GITHUB_ENV=" + filepath.Join(state, "env"),
	}
	for _, env := range []map[string]string{r.jobEnv, step.Env} {
		for key, value := range env {
			cmd.Env = append(cmd.Env, key+"="+r.evaluate(t, value))
		}
	}
	cmd.Env = append(cmd.Env, extraEnv...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		t.Fatalf("step %q did not finish: %v", step.Name, ctx.Err())
	}
	data, readErr := os.ReadFile(output)
	if readErr != nil {
		t.Fatal(readErr)
	}
	outputs := map[string]string{}
	for _, line := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
		if key, value, ok := strings.Cut(line, "="); ok {
			outputs[key] = value
		}
	}
	if step.ID != "" {
		r.outputs[step.ID] = outputs
	}
	return stepResult{stdout: stdout.String(), stderr: stderr.String(), err: err}
}

func (r *stepRunner) writeExecutable(t *testing.T, path, script string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

// standInCLI is installed where the workflow keeps the released binary. It
// records the configuration it is given and replays the files stdout, stderr
// and exit of its "replay" directory.
const standInCLI = `#!/usr/bin/env bash
replay="${0%/*}/replay"
previous=
for argument in "$@"; do
  if [[ "$previous" == --config ]]; then
    printf '%s\n' "$argument" >> "$replay/config-paths"
    cat -- "$argument" >> "$replay/config-contents"
    printf '\n--\n' >> "$replay/config-contents"
  fi
  previous="$argument"
done
if [[ -f "$replay/stdout" ]]; then cat "$replay/stdout"; fi
if [[ -f "$replay/stderr" ]]; then cat "$replay/stderr" >&2; fi
if [[ -f "$replay/exit" ]]; then exit "$(cat "$replay/exit")"; fi
`

// preparePRDiff installs the workflow's own output guard, the stand-in CLI
// and a no-op java, and resolves the Java language row.
func preparePRDiff(t *testing.T) (workflowDocument, *stepRunner) {
	t.Helper()
	workflow := readWorkflow(t, "umlgen-pr-diff.yml")
	r := newStepRunner(t)
	// Later steps read the JAR location that the PlantUML step adds to the job environment.
	r.jobEnv = map[string]string{"PLANTUML_JAR": filepath.Join(r.temp, "plantuml.jar")}
	for key, value := range workflow.Jobs["generate"].Env {
		r.jobEnv[key] = value
	}
	r.inputs = map[string]string{
		"source": ".", "language": "java", "umlgen-version": "v9.9.9", "umlgen-sha256": "",
		"base-sha": "", "head-sha": "", "relationship-report": "true",
	}
	r.context["github.event.pull_request.base.sha"] = ""
	r.context["github.event.pull_request.head.sha"] = ""
	if result := r.run(t, workflow.step(t, "generate", "guard")); result.err != nil {
		t.Fatalf("guard step: %v\n%s", result.err, result.stderr)
	}
	r.writeExecutable(t, filepath.Join(r.temp, "umlgen", "umlgen-linux-amd64"), standInCLI)
	r.writeExecutable(t, filepath.Join(r.bin, "java"), "#!/bin/sh\nexit 0\n")
	if result := r.run(t, workflow.step(t, "generate", "language")); result.err != nil {
		t.Fatalf("language step: %v\n%s", result.err, result.stdout)
	}
	files := map[string]string{
		filepath.Join(r.temp, "umlgen-review-args"):       "--depth\x001\x00--direction\x00both\x00",
		filepath.Join(r.temp, "umlgen-pr-diff", "keep"):   "",
		filepath.Join(r.temp, "umlgen", "replay", "keep"): "",
	}
	for path, data := range files {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return workflow, r
}

func (r *stepRunner) replay(t *testing.T, stdout, stderr string, exit int) {
	t.Helper()
	dir := filepath.Join(r.temp, "umlgen", "replay")
	for name, data := range map[string]string{"stdout": stdout, "stderr": stderr, "exit": fmt.Sprint(exit)} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// processedCommands returns the log lines that the Actions runner acts on as
// workflow commands: "::name::" lines and the older "##[name]" form, unless
// "::stop-commands::<token>" suspended processing until "::<token>::". open
// reports that processing was still suspended at the end of the log.
func processedCommands(log string) (commands []string, open bool) {
	token := ""
	for _, line := range strings.Split(log, "\n") {
		line = strings.TrimLeft(strings.TrimSuffix(line, "\r"), " \t")
		if token != "" {
			if line == "::"+token+"::" {
				token = ""
			}
			continue
		}
		if stop, ok := strings.CutPrefix(line, "::stop-commands::"); ok && stop != "" {
			token = stop
		} else if strings.HasPrefix(line, "::") || strings.Contains(line, "##[") {
			commands = append(commands, line)
		}
	}
	return commands, token != ""
}

func exitCode(err error) int {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	if err != nil {
		return -1
	}
	return 0
}

func TestPRDiffSuspendsWorkflowCommandsForCLIOutput(t *testing.T) {
	workflow, r := preparePRDiff(t)
	r.outputs["revisions"] = map[string]string{
		"base-sha": strings.Repeat("a", 40), "head-sha": strings.Repeat("b", 40),
		"comparison-base-sha": strings.Repeat("a", 40),
	}
	r.outputs["sources"] = map[string]string{"no-source-changes": "false", "head-has-source": "true"}
	r.outputs["config"] = map[string]string{"path": filepath.Join(r.workDir, "review-config")}
	if err := os.WriteFile(r.outputs["config"]["path"], []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// An unknown, inert marker has command-like syntax but no runner action.
	const marker = "::fixture::CLI-TEXT"
	const diagnostics = "Error: cannot parse src/Order\n" + marker
	const report = "No relationship changes detected in the analyzed scope.\nREPORT-TEXT\n"

	for _, tc := range []struct {
		name, step     string
		stdout, stderr string
		exit, wantExit int
		wantCommand    string
	}{
		{name: "change diagram", step: "diagram", stderr: diagnostics + "\n"},
		{name: "change diagram without final newline", step: "diagram", stderr: diagnostics},
		{name: "change diagram standard output", step: "diagram", stdout: diagnostics + "\n"},
		{name: "change diagram failure", step: "diagram", stderr: diagnostics, exit: 4, wantExit: 4},
		{name: "change diagram placeholder", step: "diagram", stderr: "Error: no Java files found\n" + diagnostics, exit: 1,
			wantCommand: "::notice::All Java files were excluded in the selected path."},
		{name: "full diagram", step: "full", stderr: diagnostics + "\n"},
		{name: "full diagram failure", step: "full", stderr: diagnostics, exit: 3, wantExit: 3},
		{name: "full diagram placeholder", step: "full", stderr: "Error: no Java files found\n" + diagnostics, exit: 1,
			wantCommand: "::notice::umlgen class exited with code 1 (All Java files excluded in the selected path at PR head)."},
		{name: "relationship report", step: "relationships", stdout: report, stderr: diagnostics + "\n"},
		{name: "relationship report failure", step: "relationships", stdout: report, stderr: diagnostics, exit: 4, wantExit: 4,
			wantCommand: "::error::umlgen relationship report failed (exit 4)."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r.replay(t, tc.stdout, tc.stderr, tc.exit)
			result := r.run(t, workflow.step(t, "generate", tc.step))
			if got := exitCode(result.err); got != tc.wantExit {
				t.Fatalf("step exit = %d, want %d\nstdout:\n%s\nstderr:\n%s", got, tc.wantExit, result.stdout, result.stderr)
			}
			// The runner reads the two streams independently, so CLI text is
			// only covered by markers that travel on the same stream.
			if strings.Contains(result.stderr, marker) {
				t.Errorf("CLI output reached standard error, outside the stop-commands markers:\n%s", result.stderr)
			}
			commands, open := processedCommands(result.stdout)
			if open {
				t.Errorf("workflow commands stay suspended after the step:\n%s", result.stdout)
			}
			for _, command := range commands {
				if strings.Contains(command, marker) {
					t.Errorf("CLI output is processed as a workflow command: %q", command)
				}
			}
			if tc.wantCommand != "" && !slices.Contains(commands, tc.wantCommand) {
				t.Errorf("workflow command %q is not processed; got %q", tc.wantCommand, commands)
			}
			if !strings.Contains(result.stdout, marker) {
				t.Errorf("CLI diagnostics are missing from the log:\n%s", result.stdout)
			}
			if strings.Contains(result.stdout, "REPORT-TEXT") {
				t.Errorf("the relationship report was written to the log:\n%s", result.stdout)
			}
		})
	}
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.invalid",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.invalid")
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, output)
	}
	return strings.TrimSpace(string(output))
}

// commitConfig commits the repository configuration in the given state: nil
// removes it, a "-> " prefix makes it a symbolic link to the rest.
func commitConfig(t *testing.T, dir, message string, config *string) string {
	t.Helper()
	path := filepath.Join(dir, ".umlgen.yaml")
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if config != nil {
		var err error
		if target, link := strings.CutPrefix(*config, "-> "); link {
			err = os.Symlink(target, path)
		} else {
			err = os.WriteFile(path, []byte(*config), 0o644)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "Revision.java"), []byte("class Revision { /* "+message+" */ }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", message)
	return git(t, dir, "rev-parse", "HEAD")
}

func TestPRDiffReadsRepositoryConfigurationFromMergeBase(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skipf("git is required: %v", err)
	}
	const trusted = "exclude:\n  - generated\nrelations:\n  field_dependency: true\n"
	const proposed = "exclude:\n  - src\nrelations:\n  field_dependency: false\nrenderer:\n  timeout: 1ms\n"
	for _, tc := range []struct {
		name        string
		base, head  *string
		want        string
		wantChanged string
	}{
		{name: "changed in the pull request", base: text(trusted), head: text(proposed), want: trusted, wantChanged: "true"},
		{name: "added in the pull request", head: text(proposed), want: "{}\n", wantChanged: "true"},
		{name: "deleted in the pull request", base: text(trusted), want: trusted, wantChanged: "true"},
		{name: "replaced by a link in the pull request", base: text(trusted), head: text("-> settings.yaml"), want: trusted, wantChanged: "true"},
		{name: "unchanged", base: text(trusted), head: text(trusted), want: trusted, wantChanged: "false"},
		{name: "absent", want: "{}\n", wantChanged: "false"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			workflow, r := preparePRDiff(t)
			git(t, r.workDir, "init", "-q", "-b", "main")
			mergeBase := commitConfig(t, r.workDir, "merge base", tc.base)
			r.inputs["base-sha"] = commitConfig(t, r.workDir, "base tip", text("exclude:\n  - base-tip-only\n"))
			git(t, r.workDir, "checkout", "-q", "--detach", mergeBase)
			r.inputs["head-sha"] = commitConfig(t, r.workDir, "head", tc.head)
			for _, step := range []string{"revisions", "Check out PR head for diagrams", "config"} {
				if result := r.run(t, workflow.step(t, "generate", step)); result.err != nil {
					t.Fatalf("step %q: %v\n%s\n%s", step, result.err, result.stdout, result.stderr)
				}
			}
			if got := r.outputs["revisions"]["comparison-base-sha"]; got != mergeBase {
				t.Fatalf("comparison base = %q, want %q", got, mergeBase)
			}
			if got := r.outputs["revisions"]["config-changed"]; got != tc.wantChanged {
				t.Errorf("config-changed = %q, want %q", got, tc.wantChanged)
			}
			config := r.outputs["config"]["path"]
			// Paths inside the configuration resolve against its directory.
			if filepath.Dir(config) != r.workDir || filepath.Base(config) == ".umlgen.yaml" {
				t.Errorf("review configuration %q is not a separate file in the repository root %q", config, r.workDir)
			}
			r.outputs["sources"] = map[string]string{"no-source-changes": "false", "head-has-source": "true"}
			r.replay(t, "No relationship changes detected in the analyzed scope.\n", "", 0)
			for _, step := range []string{"diagram", "full", "relationships"} {
				if result := r.run(t, workflow.step(t, "generate", step)); result.err != nil {
					t.Fatalf("step %q: %v\n%s\n%s", step, result.err, result.stdout, result.stderr)
				}
			}
			replay := filepath.Join(r.temp, "umlgen", "replay")
			paths, err := os.ReadFile(filepath.Join(replay, "config-paths"))
			if err != nil {
				t.Fatalf("no CLI run received --config: %v", err)
			}
			if want := strings.Repeat(config+"\n", 3); string(paths) != want {
				t.Errorf("--config arguments = %q, want %q", paths, want)
			}
			contents, err := os.ReadFile(filepath.Join(replay, "config-contents"))
			if err != nil {
				t.Fatal(err)
			}
			if want := strings.Repeat(tc.want+"\n--\n", 3); string(contents) != want {
				t.Errorf("configuration read by the CLI = %q, want the merge-base version %q three times", contents, tc.want)
			}
		})
	}

	t.Run("link at the merge base", func(t *testing.T) {
		workflow, r := preparePRDiff(t)
		git(t, r.workDir, "init", "-q", "-b", "main")
		r.inputs["base-sha"] = commitConfig(t, r.workDir, "base", text("-> settings.yaml"))
		r.inputs["head-sha"] = commitConfig(t, r.workDir, "head", text("-> settings.yaml"))
		if result := r.run(t, workflow.step(t, "generate", "revisions")); result.err != nil {
			t.Fatalf("revisions step: %v\n%s", result.err, result.stderr)
		}
		result := r.run(t, workflow.step(t, "generate", "config"))
		if result.err == nil || !strings.Contains(result.stdout, "::error::") {
			t.Fatalf("a configuration that is not a regular file was accepted: %v\n%s", result.err, result.stdout)
		}
	})
}

func TestPRDiffLanguageRowsMatchLangspec(t *testing.T) {
	workflow := readWorkflow(t, "umlgen-pr-diff.yml")
	step := workflow.step(t, "generate", "language")
	var rows, names []string
	for _, match := range regexp.MustCompile(`(?m)^ *([a-z]+)\)`).FindAllStringSubmatch(step.Run, -1) {
		rows = append(rows, match[1])
	}
	specs := slices.Concat(langspec.All(), langspec.Groups())
	for _, spec := range specs {
		names = append(names, spec.Name)
	}
	if !slices.Equal(rows, names) {
		t.Errorf("workflow language rows = %q, want the langspec languages %q", rows, names)
	}

	filters := loadWorkflow(t)
	r := newStepRunner(t)
	for _, spec := range specs {
		t.Run(spec.Name, func(t *testing.T) {
			r.inputs = map[string]string{"language": spec.Name, "umlgen-version": "v999.0.0"}
			if result := r.run(t, step); result.err != nil {
				t.Fatalf("language step: %v\n%s\n%s", result.err, result.stdout, result.stderr)
			}
			want := map[string]string{
				"display-name":      spec.DisplayName,
				"extensions":        strings.Join(spec.Extensions, " "),
				"excluded-suffixes": strings.Join(spec.ExcludedSuffixes, " "),
			}
			if got := r.outputs["language"]; !maps.Equal(got, want) {
				t.Errorf("workflow row = %v, want %v", got, want)
			}
			filters.language = spec.Name
			requireSuccess(t, filters.run(t, prEvent(""), "1", "both", ""), "", "workflow-defaults", 1, "both", nil, nil)
		})
	}
	t.Run("unknown language", func(t *testing.T) {
		r.inputs = map[string]string{"language": "auto", "umlgen-version": "v999.0.0"}
		if result := r.run(t, step); result.err == nil {
			t.Error("the workflow accepted a language without a row")
		}
	})
}

func TestPRDiffNamesTheReleaseANewLanguageNeeds(t *testing.T) {
	workflow := readWorkflow(t, "umlgen-pr-diff.yml")
	step := workflow.step(t, "generate", "language")
	r := newStepRunner(t)
	for _, tc := range []struct {
		language, version string
		supported         bool
	}{
		{"java", "v0.7.2", true}, {"java", "v0.4.0", true}, {"go", "v0.7.2", true},
		{"csharp", "v0.7.2", false}, {"typescript", "v0.7.1", false}, {"kotlin", "v0.7.2", false},
		{"python", "v0.7.2", false}, {"python", "v0.6.10", false}, {"python", "v0.7.2-rc.1", false},
		{"python", "v0.7.3", true}, {"python", "v0.7.10", true}, {"python", "v0.8.0-rc.1", true},
		{"python", "v0.10.0", true}, {"python", "v1.0.0", true},
		// Left to the download step, which reports a tag that does not exist.
		{"python", "nightly", true},
	} {
		t.Run(tc.language+" "+tc.version, func(t *testing.T) {
			r.inputs = map[string]string{"language": tc.language, "umlgen-version": tc.version}
			result := r.run(t, step)
			if tc.supported {
				if result.err != nil {
					t.Fatalf("a supported combination was rejected: %v\n%s", result.err, result.stdout)
				}
				return
			}
			if result.err == nil {
				t.Fatal("a release without the language was accepted")
			}
			if !strings.Contains(result.stdout, "::error::") || !strings.Contains(result.stdout, "newer than v0.7.2") ||
				!strings.Contains(result.stdout, tc.version) {
				t.Errorf("the error does not name the required and the selected release:\n%s", result.stdout)
			}
			if len(r.outputs["language"]) != 0 {
				t.Errorf("a rejected language produced outputs: %v", r.outputs["language"])
			}
		})
	}
}

func TestPRDiffJVMNeedsARecentRelease(t *testing.T) {
	workflow := readWorkflow(t, "umlgen-pr-diff.yml")
	step := workflow.step(t, "generate", "language")
	r := newStepRunner(t)
	r.inputs = map[string]string{"language": "jvm", "umlgen-version": "v0.9.0"}
	result := r.run(t, step)
	if result.err == nil || !strings.Contains(result.stdout, "newer than v0.9.0") {
		t.Fatalf("v0.9.0 was accepted for jvm: %v\n%s", result.err, result.stdout)
	}
	r.inputs = map[string]string{"language": "jvm", "umlgen-version": "v0.9.1"}
	if result := r.run(t, step); result.err != nil {
		t.Fatalf("v0.9.1 was rejected for jvm: %v\n%s", result.err, result.stdout)
	}
}

func TestPRDiffVerifiesTheArchiveDigest(t *testing.T) {
	workflow := readWorkflow(t, "umlgen-pr-diff.yml")
	step := workflow.step(t, "generate", "download")
	pinnedVersion, pinnedDigest := step.Env["PINNED_UMLGEN_VERSION"], step.Env["PINNED_UMLGEN_SHA256"]
	if defaultVersion := workflow.On.WorkflowCall.Inputs["umlgen-version"].Default; defaultVersion != pinnedVersion {
		t.Errorf("the recorded digest belongs to %q, but umlgen-version defaults to %q", pinnedVersion, defaultVersion)
	}
	if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(pinnedDigest) {
		t.Errorf("recorded digest %q is not a SHA-256", pinnedDigest)
	}

	for _, tool := range []string{"sha256sum", "tar"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is required to execute the download step: %v", tool, err)
		}
	}
	var archive bytes.Buffer
	compressed := gzip.NewWriter(&archive)
	member := tar.NewWriter(compressed)
	const binary = "#!/bin/sh\n"
	if err := member.WriteHeader(&tar.Header{Name: "umlgen-linux-amd64", Mode: 0o755, Size: int64(len(binary))}); err != nil {
		t.Fatal(err)
	}
	if _, err := member.Write([]byte(binary)); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(member.Close(), compressed.Close()); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(archive.Bytes())
	digest := hex.EncodeToString(sum[:])
	other := strings.Repeat("0", 64)

	for _, tc := range []struct {
		name            string
		version, input  string
		manifest        string
		duplicate       bool
		useFixturePin   bool
		wantInstalled   bool
		wantOnlyRelease bool // the notice that nothing but the release vouches for the archive
	}{
		{name: "release without a recorded digest", version: "v9.9.9", manifest: digest, wantInstalled: true, wantOnlyRelease: true},
		{name: "matching digest", version: "v9.9.9", input: digest, manifest: digest, wantInstalled: true},
		{name: "matching upper-case digest", version: "v9.9.9", input: strings.ToUpper(digest), manifest: digest, wantInstalled: true},
		{name: "other digest", version: "v9.9.9", input: other, manifest: digest},
		{name: "malformed digest", version: "v9.9.9", input: digest[:63], manifest: digest},
		{name: "digest with extra text", version: "v9.9.9", input: digest + " checksum", manifest: digest},
		{name: "manifest of the release disagrees", version: "v9.9.9", input: digest, manifest: other},
		{name: "repeated manifest entry", version: "v9.9.9", manifest: digest, duplicate: true},
		{name: "default release is held to its recorded digest", version: pinnedVersion, manifest: digest},
		{name: "caller digest cannot override the default pin", version: pinnedVersion, input: digest, manifest: digest},
		{name: "matching recorded digest", version: pinnedVersion, manifest: digest, useFixturePin: true, wantInstalled: true},
		{name: "the caller digest must also match", version: pinnedVersion, input: other, manifest: digest, useFixturePin: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newStepRunner(t)
			release := t.TempDir()
			manifest := tc.manifest + "  umlgen-linux-amd64.tar.gz\n" + other + "  umlgen-windows-amd64.zip\n"
			if tc.duplicate {
				manifest += tc.manifest + "  umlgen-linux-amd64.tar.gz\n"
			}
			for name, data := range map[string][]byte{"umlgen-linux-amd64.tar.gz": archive.Bytes(), "SHA256SUMS.txt": []byte(manifest)} {
				if err := os.WriteFile(filepath.Join(release, name), data, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			// Stands in for "gh release download ... --dir <directory>".
			r.writeExecutable(t, filepath.Join(r.bin, "gh"), `#!/usr/bin/env bash
while (($#)); do
  if [[ "$1" == --dir ]]; then cp "$FAKE_RELEASE"/* "$2"/; fi
  shift
done
`)
			r.inputs = map[string]string{"umlgen-version": tc.version, "umlgen-sha256": tc.input}
			env := []string{"FAKE_RELEASE=" + release}
			if tc.useFixturePin {
				env = append(env, "PINNED_UMLGEN_SHA256="+digest)
			}
			result := r.run(t, step, env...)
			_, statErr := os.Stat(filepath.Join(r.temp, "umlgen", "umlgen-linux-amd64"))
			if installed := result.err == nil && statErr == nil; installed != tc.wantInstalled {
				t.Fatalf("installed = %v (step: %v, binary: %v), want %v\n%s\n%s",
					installed, result.err, statErr, tc.wantInstalled, result.stdout, result.stderr)
			}
			if !tc.wantInstalled && statErr == nil {
				t.Error("the archive was unpacked although its verification failed")
			}
			if notice := strings.Contains(result.stdout, "::notice::"); notice != tc.wantOnlyRelease {
				t.Errorf("notice about a release-only check = %v, want %v\n%s", notice, tc.wantOnlyRelease, result.stdout)
			}
		})
	}
}

func TestPRDiffRendersWithPlantUMLSandboxProfile(t *testing.T) {
	workflow := readWorkflow(t, "umlgen-pr-diff.yml")
	if got := workflow.Jobs["generate"].Env["PLANTUML_SECURITY_PROFILE"]; got != "SANDBOX" {
		t.Errorf("PLANTUML_SECURITY_PROFILE of the rendering job = %q, want SANDBOX", got)
	}
}

func TestPinnedPlantUMLReleasesAgree(t *testing.T) {
	root := repositoryRoot(t)
	versions := map[string]string{}
	for file, pattern := range map[string]string{
		".github/workflows/umlgen-pr-diff.yml": `plantuml/([0-9.]+)/plantuml-([0-9.]+)\.jar`,
		"scripts/install-windows.ps1":          `\$pinnedPlantUMLVersion = '([0-9.]+)'\n\$pinnedPlantUMLSha256 = '[0-9a-f]{64}'\n`,
	} {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(file)))
		if err != nil {
			t.Fatal(err)
		}
		match := regexp.MustCompile(pattern).FindStringSubmatch(strings.ReplaceAll(string(data), "\r\n", "\n"))
		if match == nil {
			t.Fatalf("%s does not pin a PlantUML release with a SHA-256", file)
		}
		versions[file] = match[1]
	}
	if versions[".github/workflows/umlgen-pr-diff.yml"] != versions["scripts/install-windows.ps1"] {
		t.Errorf("pinned PlantUML releases differ: %v", versions)
	}
}

func TestReleaseTagMustBeOnMain(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skipf("git is required: %v", err)
	}
	step := readWorkflow(t, "release.yml").step(t, "validate", "ancestry")
	r := newStepRunner(t)
	git(t, r.workDir, "init", "-q", "-b", "main")
	first := commitConfig(t, r.workDir, "first", nil)
	merged := commitConfig(t, r.workDir, "merged", nil)
	git(t, r.workDir, "checkout", "-q", "-b", "unreviewed")
	unreviewed := commitConfig(t, r.workDir, "unreviewed", nil)
	git(t, r.workDir, "update-ref", "refs/remotes/origin/main", merged)
	git(t, r.workDir, "update-ref", "refs/remotes/origin/unreviewed", unreviewed)

	for _, tc := range []struct {
		name, commit string
		accepted     bool
	}{
		{"tip of the default branch", merged, true},
		{"earlier commit of the default branch", first, true},
		{"commit that is only on another branch", unreviewed, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			git(t, r.workDir, "checkout", "-q", "--detach", tc.commit)
			result := r.run(t, step)
			if accepted := result.err == nil; accepted != tc.accepted {
				t.Fatalf("accepted = %v, want %v\n%s\n%s", accepted, tc.accepted, result.stdout, result.stderr)
			}
			if !tc.accepted && !strings.Contains(result.stdout, "::error::") {
				t.Errorf("the rejection does not explain itself:\n%s", result.stdout)
			}
		})
	}
}

func TestWorkflowsPinActionsAndDropCheckoutCredentials(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(repositoryRoot(t), ".github", "workflows", "*.yml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no workflows found: %v", err)
	}
	pinned := regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_./-]+@[0-9a-f]{40}$`)
	// The only job that pushes with the checkout's credentials.
	pushes := map[string]bool{"package-managers.yml/propose": true}
	for _, file := range files {
		name := filepath.Base(file)
		for jobName, job := range readWorkflow(t, name).Jobs {
			uses := []string{job.Uses}
			for _, step := range job.Steps {
				uses = append(uses, step.Uses)
				if strings.HasPrefix(step.Uses, "actions/checkout@") && !pushes[name+"/"+jobName] &&
					step.With["persist-credentials"] != false {
					t.Errorf("%s: job %s keeps the checkout credentials", name, jobName)
				}
			}
			for _, action := range uses {
				if action != "" && !strings.HasPrefix(action, "./") && !pinned.MatchString(action) {
					t.Errorf("%s: job %s uses %q, which is not pinned to a commit", name, jobName, action)
				}
			}
		}
	}
}

func TestReleaseBuildsWithoutSharedCacheAndAttestsArchives(t *testing.T) {
	release := readWorkflow(t, "release.yml")
	if got := release.Jobs["build"].With["cache"]; got != false {
		t.Errorf("release build cache = %v, want false", got)
	}
	var setupGo workflowStep
	for _, step := range readWorkflow(t, "release-build.yml").Jobs["build"].Steps {
		if strings.HasPrefix(step.Uses, "actions/setup-go@") {
			setupGo = step
		}
	}
	if got := setupGo.With["cache"]; got != "${{ inputs.cache }}" {
		t.Errorf("setup-go cache = %v, want the cache input", got)
	}

	publish := release.Jobs["publish"]
	for _, permission := range []string{"id-token", "attestations"} {
		if publish.Permissions[permission] != "write" {
			t.Errorf("publish job lacks %s: write", permission)
		}
	}
	attested, published := -1, -1
	for index, step := range publish.Steps {
		if strings.HasPrefix(step.Uses, "actions/attest-build-provenance@") && step.With["subject-checksums"] == "dist/SHA256SUMS.txt" {
			attested = index
		}
		if strings.Contains(step.Run, "gh release create") {
			published = index
		}
	}
	if attested < 0 || published < attested {
		t.Errorf("the release archives are not attested before they are published (attest step %d, publish step %d)", attested, published)
	}
}
