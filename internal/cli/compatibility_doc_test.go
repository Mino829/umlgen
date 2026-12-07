package cli

import (
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Mino829/umlgen/internal/config"
	"gopkg.in/yaml.v3"
)

// These tests keep docs/compatibility.md, the stable-scope promise of the
// project, in step with the implementation, reading help output the way
// scripts/check-readme-sync.py does.

var (
	docCommandRow  = regexp.MustCompile(`^  ([a-z]+)\s{2,}\S`)
	docHelpFlag    = regexp.MustCompile(`--[a-z][a-z0-9-]*`)
	docFlagName    = regexp.MustCompile(`^(--?[a-z][a-z0-9-]*)(?:,\s*|\s+|$)`)
	docFlagSpan    = regexp.MustCompile("`(--?[a-z][a-z0-9-]*)`")
	docCodeSpan    = regexp.MustCompile("`([^`]+)`")
	docHeadingLine = regexp.MustCompile(`^(#+)\s+(.*?)\s*$`)
	docUsageChoice = regexp.MustCompile(`(?m)^\s+umlgen [a-z]+ \[([a-z]+(?:\|[a-z]+)+)\]`)
)

// helpParents returns the commands whose flags a command also accepts
// according to its help: the diagram choices of its usage line, as in
// umlgen watch [class|package]. The diff modes accept different subsets and
// are checked one by one.
func helpParents(help string, commands []string) []string {
	match := docUsageChoice.FindStringSubmatch(help)
	if match == nil {
		return nil
	}
	var parents []string
	for _, name := range strings.Split(match[1], "|") {
		if slices.Contains(commands, name) {
			parents = append(parents, name)
		}
	}
	return slices.Sorted(slices.Values(parents))
}

// docParents returns the commands a flag cell names outside its flags, whose
// flags the row says the command also accepts.
func docParents(cell string, commands []string) []string {
	var parents []string
	for _, match := range docCodeSpan.FindAllStringSubmatch(cell, -1) {
		if slices.Contains(commands, match[1]) && !slices.Contains(parents, match[1]) {
			parents = append(parents, match[1])
		}
	}
	return slices.Sorted(slices.Values(parents))
}

// docDiffModes are the rows of the diff modes in docs/compatibility.md, the
// paragraph of umlgen diff --help describing each, the flag selecting it, and
// the command whose flags it builds on (none: the paragraph lists them).
type docDiffMode struct{ row, paragraph, selector, base string }

var docDiffModes = []docDiffMode{
	{"diff <revision-or-range>", "--diagram class", "--diagram", "class"},
	{"diff <revision-or-range> --diagram package", "--diagram package", "--diagram", "package"},
	{"diff <revision-or-range> --report relationships", "--report relationships", "--report", ""},
}

func readRepoFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(path)))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// docSection returns the lines below the heading titled title, up to the next
// heading of the same or a higher level.
func docSection(t *testing.T, name, text, title string) []string {
	t.Helper()
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		match := docHeadingLine.FindStringSubmatch(line)
		if match == nil || match[2] != title {
			continue
		}
		var section []string
		for _, next := range lines[i+1:] {
			if m := docHeadingLine.FindStringSubmatch(next); m != nil && len(m[1]) <= len(match[1]) {
				break
			}
			section = append(section, next)
		}
		return section
	}
	t.Fatalf("%s has no %q section", name, title)
	return nil
}

// docTableRows returns the cells of the first table in lines, without the
// header and separator rows.
func docTableRows(lines []string) [][]string {
	var rows [][]string
	seen := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "|") {
			if seen {
				break
			}
			continue
		}
		cells := strings.Split(strings.Trim(trimmed, "|"), "|")
		for i := range cells {
			cells[i] = strings.TrimSpace(cells[i])
		}
		if !seen || strings.Trim(cells[0], "-: ") == "" {
			seen = true
			continue
		}
		rows = append(rows, cells)
	}
	return rows
}

func docFirstCodeSpan(cell string) string {
	if match := docCodeSpan.FindStringSubmatch(cell); match != nil {
		return match[1]
	}
	return ""
}

// helpText returns the output of umlgen [command] --help, the interface
// scripts/check-readme-sync.py reads.
func helpText(t *testing.T, command ...string) string {
	t.Helper()
	result := packageCLIRun(append(command, "--help")...)
	if result.code != exitOK || result.err != nil {
		t.Fatalf("umlgen %v --help: code=%d err=%v", command, result.code, result.err)
	}
	return result.stdout
}

// helpFlags returns every spelling (-o and --output) of the flags in the flag
// rows of a help text, whichever spelling a row puts first.
func helpFlags(text string) map[string]bool {
	flags := map[string]bool{}
	for _, line := range strings.Split(text, "\n") {
		rest := strings.TrimLeft(line, " ")
		if rest == line {
			continue
		}
		for match := docFlagName.FindStringSubmatch(rest); match != nil; match = docFlagName.FindStringSubmatch(rest) {
			flags[match[1]] = true
			rest = rest[len(match[0]):]
		}
	}
	return flags
}

// docFlags returns the flags written as code spans in a table cell.
func docFlags(cell string) map[string]bool {
	flags := map[string]bool{}
	for _, match := range docFlagSpan.FindAllStringSubmatch(cell, -1) {
		flags[match[1]] = true
	}
	return flags
}

// diffParagraph returns the paragraph of the diff help that starts with prefix.
func diffParagraph(t *testing.T, help, prefix string) []string {
	t.Helper()
	for _, paragraph := range strings.Split(help, "\n\n") {
		if strings.HasPrefix(paragraph, prefix) {
			return strings.Split(paragraph, "\n")
		}
	}
	t.Fatalf("umlgen diff --help has no paragraph starting with %q", prefix)
	return nil
}

func sortedKeys(set map[string]bool) []string {
	return slices.Sorted(maps.Keys(set))
}

func compatibilityDoc(t *testing.T) string {
	return readRepoFile(t, "docs/compatibility.md")
}

// docRootOptions are the options umlgen accepts before a command. Each command
// is probed for which of them it also accepts after its name.
var docRootOptions = []string{"--config", "-h", "--help", "-q", "--quiet", "-v", "--verbose"}

// acceptsAfterCommand reports whether umlgen <command> accepts option after
// the command name. Help options must succeed; other options are followed by
// an undefined flag, so an accepting command fails on that flag before doing
// any work, and a rejecting one fails on option itself.
func acceptsAfterCommand(command, option string) bool {
	args := []string{command}
	if command == "diff" {
		args = append(args, "HEAD")
	}
	if option == "-h" || option == "--help" {
		result := packageCLIRun(append(args, option)...)
		return result.code == exitOK && result.err == nil
	}
	if option == "--config" {
		option = "--config=probe.yaml"
	}
	result := packageCLIRun(append(args, option, "--compat-doc-probe")...)
	return result.code == exitArgs && result.err != nil && strings.Contains(result.err.Error(), "compat-doc-probe")
}

func TestCompatibilityDocCommandsAndFlags(t *testing.T) {
	root := helpText(t)
	var commands []string
	for _, line := range strings.Split(root, "\n") {
		if match := docCommandRow.FindStringSubmatch(line); match != nil {
			commands = append(commands, match[1])
		}
	}
	if len(commands) == 0 {
		t.Fatal("could not read the command list from umlgen help")
	}

	documented := map[string]map[string]bool{}
	documentedParents := map[string][]string{}
	documentedCommands := map[string]bool{}
	for _, row := range docTableRows(docSection(t, "docs/compatibility.md", compatibilityDoc(t), "コマンドとフラグ")) {
		name := docFirstCodeSpan(row[0])
		documented[name] = docFlags(row[1])
		documentedParents[name] = docParents(row[1], commands)
		if name == "umlgen" {
			continue
		}
		if command, _, _ := strings.Cut(name, " "); command == "diff" {
			if !slices.ContainsFunc(docDiffModes, func(mode docDiffMode) bool { return mode.row == name }) {
				t.Errorf("docs/compatibility.md documents an unknown diff mode %q", name)
			}
		}
		documentedCommands[strings.Fields(name)[0]] = true
	}
	rootFlags := helpFlags(root)
	if got, want := sortedKeys(documented["umlgen"]), sortedKeys(rootFlags); !slices.Equal(got, want) {
		t.Errorf("docs/compatibility.md documents options before the command %v, umlgen --help lists %v", got, want)
	}
	if got := sortedKeys(documentedCommands); !slices.Equal(got, slices.Sorted(slices.Values(commands))) {
		t.Fatalf("documented commands %v, umlgen --help lists %v", got, commands)
	}

	own := map[string]map[string]bool{}
	parents := map[string][]string{}
	for _, command := range commands {
		flags := map[string]bool{}
		for _, option := range docRootOptions {
			if acceptsAfterCommand(command, option) {
				flags[option] = true
			}
		}
		if command != "help" && command != "diff" {
			help := helpText(t, command)
			maps.Copy(flags, helpFlags(help))
			parents[command] = helpParents(help, commands)
		}
		own[command] = flags
	}
	// A command with parents (watch class|package) accepts the flags of one
	// chosen parent at a time, so each choice is compared on its own: a
	// package-only flag documented as common fails the class comparison.
	effective := func(flags map[string]map[string]bool, command, parent string) map[string]bool {
		set := maps.Clone(flags[command])
		maps.Copy(set, flags[parent])
		return set
	}
	for command := range own {
		if command == "diff" {
			continue
		}
		if got, want := documentedParents[command], parents[command]; !slices.Equal(got, want) {
			t.Errorf("%s: docs/compatibility.md says it also accepts the flags of %v, umlgen %s --help says %v", command, got, command, want)
			continue
		}
		choices := parents[command]
		if len(choices) == 0 {
			choices = []string{""}
		}
		for _, parent := range choices {
			want := sortedKeys(effective(own, command, parent))
			if got := sortedKeys(effective(documented, command, parent)); !slices.Equal(got, want) {
				t.Errorf("%s %s: docs/compatibility.md documents %v, umlgen accepts %v", command, parent, got, want)
			}
		}
	}

	diffHelp := helpText(t, "diff")
	if !strings.Contains(diffHelp, "umlgen diff <revision-or-range> ") {
		t.Errorf("umlgen diff --help no longer shows the revision-first usage documented in docs/compatibility.md")
	}
	for _, mode := range docDiffModes {
		paragraph := diffParagraph(t, diffHelp, mode.paragraph)
		want := maps.Clone(own["diff"])
		if mode.base != "" {
			maps.Copy(want, own[mode.base])
		} else {
			for _, line := range paragraph {
				if strings.HasPrefix(line, "Flags:") {
					for _, flag := range docHelpFlag.FindAllString(line, -1) {
						want[flag] = true
					}
				}
			}
		}
		for _, line := range paragraph {
			if strings.Contains(line, "not supported") || strings.Contains(line, "cannot be combined") {
				for _, flag := range docHelpFlag.FindAllString(line, -1) {
					delete(want, flag)
				}
			}
		}
		want[mode.selector] = true
		documentedMode, ok := documented[mode.row]
		if !ok {
			t.Errorf("docs/compatibility.md does not document %q", mode.row)
			continue
		}
		if !slices.Equal(sortedKeys(documentedMode), sortedKeys(want)) {
			t.Errorf("%s: docs/compatibility.md documents %v, umlgen accepts %v", mode.row, sortedKeys(documentedMode), sortedKeys(want))
		}
	}
}

func TestCompatibilityDocExitCodes(t *testing.T) {
	want := []int{exitOK, exitError, exitArgs, exitParse, exitOutput, exitRender}
	for _, doc := range []struct{ path, heading string }{
		{"docs/compatibility.md", "終了コード"},
		{"README.md", "終了コード"},
		{"README.en.md", "Exit codes"},
	} {
		var codes []int
		for _, row := range docTableRows(docSection(t, doc.path, readRepoFile(t, doc.path), doc.heading)) {
			code, err := strconv.Atoi(row[0])
			if err != nil {
				t.Fatalf("%s: exit code cell %q is not a number", doc.path, row[0])
			}
			codes = append(codes, code)
		}
		if !slices.Equal(codes, want) {
			t.Errorf("%s lists exit codes %v, the CLI uses %v", doc.path, codes, want)
		}
	}
}

// configKeys lists the dotted YAML keys config.Config decodes.
func configKeys(prefix string, typ reflect.Type, keys map[string]bool) {
	for i := range typ.NumField() {
		field := typ.Field(i)
		name, _, _ := strings.Cut(field.Tag.Get("yaml"), ",")
		if name == "" || name == "-" {
			continue
		}
		if field.Type.Kind() == reflect.Struct {
			configKeys(prefix+name+".", field.Type, keys)
			continue
		}
		keys[prefix+name] = true
	}
}

func TestCompatibilityDocConfigKeys(t *testing.T) {
	want := map[string]bool{}
	configKeys("", reflect.TypeFor[config.Config](), want)
	got := map[string]bool{}
	for _, row := range docTableRows(docSection(t, "docs/compatibility.md", compatibilityDoc(t), "設定ファイルのキー")) {
		got[docFirstCodeSpan(row[0])] = true
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("docs/compatibility.md documents keys %v, config.Config decodes %v", sortedKeys(got), sortedKeys(want))
	}

	// The strict validators run before decoding, so load a file setting every
	// documented key to a valid value.
	path := filepath.Join(t.TempDir(), "umlgen.yaml")
	if err := os.WriteFile(path, []byte(docConfigSample), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := config.Load(path, true); err != nil {
		t.Fatalf("config.Load rejects documented keys: %v", err)
	}
	var sample yaml.Node
	if err := yaml.Unmarshal([]byte(docConfigSample), &sample); err != nil {
		t.Fatal(err)
	}
	loaded := map[string]bool{}
	sampleKeys("", sample.Content[0], want, loaded)
	if !reflect.DeepEqual(loaded, want) {
		t.Fatalf("the sample configuration sets %v, config.Config decodes %v", sortedKeys(loaded), sortedKeys(want))
	}
}

func TestCompatibilityDocDiagramHelpConfigAlternatives(t *testing.T) {
	configRows := docTableRows(docSection(t, "docs/compatibility.md", compatibilityDoc(t), "設定ファイルのキー"))
	for _, tc := range []struct{ command, input string }{
		{"sequence", "entry"},
		{"activity", "function"},
		{"state", "state_config"},
		{"component", "boundary_config"},
		{"deployment", "manifest"},
	} {
		t.Run(tc.command, func(t *testing.T) {
			prefix := "diagrams." + tc.command + "."
			flag := "--" + strings.ReplaceAll(tc.input, "_", "-")
			key := prefix + tc.input
			help := helpText(t, tc.command)
			_, usage, _ := strings.Cut(help, "Usage:\n")
			synopsis, notes, _ := strings.Cut(usage, "\n\n")
			notes, _, _ = strings.Cut(notes, "\n\n")
			if !strings.Contains(synopsis, "umlgen "+tc.command+" ") || strings.Contains(synopsis, flag) {
				t.Errorf("usage should show how to invoke the command without %s: %q", flag, synopsis)
			}
			if !strings.Contains(notes, flag) || !strings.Contains(notes, key) || !strings.Contains(notes, ".umlgen.yaml") {
				t.Errorf("usage should show %s and YAML key %s as alternatives: %q", flag, key, notes)
			}

			keys := map[string]string{
				"--output": "output.file", "--format": "output.format",
				"--renderer": "renderer.type", "--server-url": "renderer.server_url", "--render-timeout": "renderer.timeout",
			}
			if tc.command != "deployment" {
				keys["--language"], keys["--exclude"] = "language", "exclude"
			}
			for _, row := range configRows {
				key := docFirstCodeSpan(row[0])
				if name, ok := strings.CutPrefix(key, prefix); ok {
					if key == "diagrams.state.field" {
						name = "state-field"
					}
					keys["--"+strings.ReplaceAll(name, "_", "-")] = key
				}
			}
			options := map[string]string{}
			for line := range strings.SplitSeq(help, "\n") {
				if line = strings.TrimSpace(line); strings.HasPrefix(line, "-") {
					options[docHelpFlag.FindString(line)] = line
				}
			}
			for flag, key := range keys {
				if line := options[flag]; !strings.Contains(line, key) || strings.Contains(line, "(required)") {
					t.Errorf("%s should list YAML key %s without requiring the flag: %q", flag, key, line)
				}
			}
		})
	}
}

// sampleKeys lists the dotted keys of a YAML mapping, descending into nested
// mappings unless the key is itself a configuration key (layout.skinparams).
func sampleKeys(prefix string, node *yaml.Node, keys, found map[string]bool) {
	for i := 0; i < len(node.Content); i += 2 {
		key, value := prefix+node.Content[i].Value, node.Content[i+1]
		if value.Kind == yaml.MappingNode && !keys[key] {
			sampleKeys(key+".", value, keys, found)
			continue
		}
		found[key] = true
	}
}

const docConfigSample = `language: go
source: [src]
exclude: [generated]
output:
  file: diagram.puml
  format: svg
visibility:
  public: true
  protected: true
  private: false
  package_private: true
members:
  fields: true
  methods: false
relations:
  inheritance: true
  implementation: true
  field_dependency: true
  parameter_dependency: false
  return_dependency: true
  supertype_argument_dependency: true
layout:
  package_grouping: hierarchical
  direction: left-to-right
  skinparams:
    linetype: ortho
renderer:
  type: server
  server_url: https://plantuml.example/plantuml
  timeout: 10s
diagrams:
  package:
    dependency_source: both
    external: show
    cycles: only
  sequence:
    entry: Checkout.placeOrder
    max_call_depth: 2
    max_participants: 20
    max_messages: 100
    java_release: 21
    analysis_timeout: 20s
  activity:
    function: Checkout.placeOrder
    max_nodes: 300
    java_release: 21
    analysis_timeout: 20s
  state:
    state_config: states.yaml
    type: Order
    field: status
    max_nodes: 300
    java_release: 21
    analysis_timeout: 20s
  component:
    boundary_config: components.yaml
    dependency_source: imports
    external: show
  deployment:
    manifest: compose.yaml
    manifest_format: compose
    boundary_config: boundaries.yaml
    mapping_config: mapping.yaml
`

func TestCompatibilityDocWorkflowInputs(t *testing.T) {
	var workflow struct {
		On struct {
			WorkflowCall struct {
				Inputs map[string]yaml.Node `yaml:"inputs"`
			} `yaml:"workflow_call"`
		} `yaml:"on"`
	}
	if err := yaml.Unmarshal([]byte(readRepoFile(t, ".github/workflows/umlgen-pr-diff.yml")), &workflow); err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{}
	for name := range workflow.On.WorkflowCall.Inputs {
		want[name] = true
	}
	got := map[string]bool{}
	for _, row := range docTableRows(docSection(t, "docs/compatibility.md", compatibilityDoc(t), "再利用workflowの入力")) {
		got[docFirstCodeSpan(row[0])] = true
	}
	if len(want) == 0 || !reflect.DeepEqual(got, want) {
		t.Fatalf("docs/compatibility.md documents inputs %v, the workflow declares %v", sortedKeys(got), sortedKeys(want))
	}
}

func TestCompatibilityDocMarkerAndSupportedVersion(t *testing.T) {
	doc := compatibilityDoc(t)
	if !strings.Contains(strings.Join(docSection(t, "docs/compatibility.md", doc, "生成物の目印の行"), "\n"), generatedMarker) {
		t.Errorf("docs/compatibility.md does not show the generated marker %q", generatedMarker)
	}
	var supported []string
	for _, row := range docTableRows(docSection(t, "SECURITY.md", readRepoFile(t, "SECURITY.md"), "Supported Versions")) {
		if strings.Contains(row[1], ":white_check_mark:") {
			supported = append(supported, row[0])
		}
	}
	var documented []string
	for _, row := range docTableRows(docSection(t, "docs/compatibility.md", doc, "サポートする版と動作環境")) {
		if row[1] == "対象" {
			documented = append(documented, row[0])
		}
	}
	if len(supported) == 0 || !slices.Equal(documented, supported) {
		t.Errorf("docs/compatibility.md supports %v, SECURITY.md supports %v", documented, supported)
	}
}
