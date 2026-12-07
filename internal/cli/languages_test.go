package cli

import (
	"bytes"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Mino829/umlgen/internal/language"
	"github.com/Mino829/umlgen/internal/language/langspec"
	"github.com/Mino829/umlgen/internal/model"
)

// fakeParser is a registered language with a class parser but no semantic
// (sequence, activity, state) backend.
type fakeParser struct{}

var fakeSpec = &langspec.Spec{Name: "fake", DisplayName: "Fake", Extensions: []string{".fake"}, PackageSeparator: "."}

func (fakeParser) Spec() *langspec.Spec         { return fakeSpec }
func (fakeParser) Name() string                 { return fakeSpec.Name }
func (fakeParser) DisplayName() string          { return fakeSpec.DisplayName }
func (fakeParser) Extensions() []string         { return fakeSpec.Extensions }
func (fakeParser) MatchesPath(path string) bool { return fakeSpec.MatchesPath(path) }
func (fakeParser) CacheSchema() string          { return "fake-test" }
func (fakeParser) ParseFile(string) (*model.SourceUnit, error) {
	return nil, errors.New("fake parser does not parse")
}
func (fakeParser) ParseSource(string, []byte) (*model.SourceUnit, error) {
	return nil, errors.New("fake parser does not parse")
}
func (fakeParser) RecoverDeclaredPackage(string, []byte) string { return "" }
func (fakeParser) BindContext(*model.SourceUnit, string)        {}
func (fakeParser) Link([]*model.SourceUnit)                     {}
func (fakeParser) Finalize(types []model.Type, _ bool) []model.Type {
	return types
}

// supportedSemanticLanguages is the language list of a command's rejection:
// C#, TypeScript, Kotlin and Python implement sequence only.
func supportedSemanticLanguages(command string) string {
	if command == "sequence" {
		return "java, go, csharp, typescript, kotlin, and python"
	}
	return "java and go"
}

func TestSemanticDiagramsRejectLanguageWithoutBackend(t *testing.T) {
	t.Cleanup(language.Register(fakeParser{}))
	root := t.TempDir()
	packageCLIWrite(t, filepath.Join(root, "flow.fake"), "fake source\n")
	definition := filepath.Join(root, "machine.yaml")
	packageCLIWrite(t, definition, "version: 1\ntype: Connection\nfield: phase\ninitial: closed\nstates:\n  - name: closed\n    value: CLOSED\n  - name: open\n    value: OPEN\ntransitions:\n  - from: closed\n    to: open\n    event: Connect\n")
	output := filepath.Join(t.TempDir(), "prior.puml")
	const prior = "unchanged prior output\n"
	packageCLIWrite(t, output, prior)
	for _, args := range [][]string{
		{"sequence", root, "--entry=Run"},
		{"activity", root, "--function=Run"},
		{"state", root, "--state-config", definition},
	} {
		for _, selection := range []string{"--language=fake", "--language=auto"} {
			t.Run(args[0]+selection, func(t *testing.T) {
				result := packageCLIRun(append(args, selection, "-o", output)...)
				want := args[0] + " diagrams do not support Fake sources; supported languages: " + supportedSemanticLanguages(args[0])
				if result.code != exitArgs || result.err == nil || result.err.Error() != want || packageCLIRead(t, output) != prior {
					t.Fatalf("code=%d err=%v, want exit %d and %q with prior output kept", result.code, result.err, exitArgs, want)
				}
			})
		}
	}
}

func TestSemanticLanguageHelp(t *testing.T) {
	for command, want := range map[string]string{
		"sequence": "auto, java, go, csharp, typescript, kotlin, or python",
		"activity": "auto, java, or go",
		"state":    "auto, java, or go",
	} {
		t.Run(command, func(t *testing.T) {
			result := packageCLIRun(command, "--help")
			if result.code != exitOK || result.err != nil {
				t.Fatalf("--help: code=%d err=%v", result.code, result.err)
			}
			for line := range strings.SplitSeq(result.stdout, "\n") {
				if description, ok := strings.CutPrefix(strings.TrimSpace(line), "--language string "); ok {
					choices, _, _ := strings.Cut(description, " (YAML:")
					if got := strings.TrimSpace(choices); got != want {
						t.Errorf("--language choices = %q, want %q", got, want)
					}
					return
				}
			}
			t.Fatalf("--help is missing the --language flag:\n%s", result.stdout)
		})
	}
}

func TestLanguageHelpFollowsRegistry(t *testing.T) {
	t.Cleanup(language.Register(fakeParser{}))
	for command, want := range map[string]string{
		"class":   "source language: auto, java, go, csharp, typescript, kotlin, python, or fake",
		"package": "auto, java, go, csharp, typescript, kotlin, python, or fake",
	} {
		var stdout bytes.Buffer
		if code, err := Run([]string{command, "--help"}, &stdout, &bytes.Buffer{}); code != exitOK || err != nil {
			t.Fatalf("%s --help: code=%d err=%v", command, code, err)
		}
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("%s --help lacks %q:\n%s", command, want, stdout.String())
		}
	}
}
