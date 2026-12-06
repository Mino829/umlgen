package cli

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Mino829/umlgen/internal/language"
	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/scanner"
)

// boundedInputProject holds one regular source, a link to a source outside
// the project, an oversized source and, where the platform has one, a link
// to an endless device.
func boundedInputProject(t *testing.T) (root string, skipped []string) {
	t.Helper()
	base := t.TempDir()
	root = filepath.Join(base, "project")
	packageCLIWrite(t, filepath.Join(root, "Good.java"), "package app; class Good { Helper helper; }")
	packageCLIWrite(t, filepath.Join(root, "Helper.java"), "package app; class Helper {}")
	packageCLIWrite(t, filepath.Join(base, "outside", "Secret.java"), "package outside; class OutsideSecret {}")
	big := filepath.Join(root, "Big.java")
	packageCLIWrite(t, big, "package app; class Big {}")
	if err := os.Truncate(big, scanner.MaxSourceBytes+1); err != nil {
		t.Fatal(err)
	}
	links := map[string]string{"Leak.java": filepath.Join(base, "outside", "Secret.java")}
	if runtime.GOOS != "windows" {
		links["Endless.java"] = "/dev/zero"
	}
	for name, target := range links {
		if err := os.Symlink(target, filepath.Join(root, name)); err != nil {
			t.Skipf("symbolic links are unavailable: %v", err)
		}
		skipped = append(skipped, name)
	}
	return root, skipped
}

func TestWorkingTreeAnalysisReadsOnlyBoundedRegularSources(t *testing.T) {
	root, links := boundedInputProject(t)
	t.Setenv("UMLGEN_CACHE_DIR", filepath.Join(t.TempDir(), "cache"))
	for name, args := range map[string][]string{
		"class":            {"class", root},
		"class uncached":   {"class", root, "--no-cache"},
		"class explained":  {"class", root, "--explain"},
		"package":          {"package", root},
		"package uncached": {"package", root, "--no-cache", "--explain"},
	} {
		t.Run(name, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "diagram.puml")
			result := packageCLISuccess(t, append(args, "-o", out)...)
			for _, link := range links {
				if want := link + ": skipped: not a regular file"; !strings.Contains(result.stderr, want) {
					t.Errorf("stderr lacks %q:\n%s", want, result.stderr)
				}
			}
			if want := "Big.java: skipped: file is too large (limit 16 MiB)"; !strings.Contains(result.stderr, want) {
				t.Errorf("stderr lacks %q:\n%s", want, result.stderr)
			}
			diagram := packageCLIRead(t, out)
			if all := diagram + result.stdout + result.stderr; strings.Contains(all, "OutsideSecret") || strings.Contains(all, "outside\"") {
				t.Errorf("content of a file outside the project was analysed:\n%s", all)
			}
			if !strings.Contains(diagram, "app") || args[0] == "class" && !(strings.Contains(diagram, "Good") && strings.Contains(diagram, "Helper")) {
				t.Errorf("regular sources are missing:\n%s", diagram)
			}
		})
	}
}

func TestWatchRefusesOversizedSourceBeforeGeneration(t *testing.T) {
	root := watchTestRoot(t)
	t.Chdir(root)
	source := filepath.Join(root, "src", "Large.java")
	packageCLIWrite(t, source, "class Large {}")
	req := watchTestRequest(t, "src", "--language", "java")
	watchTestPlan(t, req)
	if err := os.Truncate(source, scanner.MaxSourceBytes+1); err != nil {
		t.Fatal(err)
	}
	if _, err := resolveWatchPlan(req); err == nil || !strings.Contains(err.Error(), "exceeds the 16 MiB limit") {
		t.Fatalf("oversized source: %v", err)
	}
}

func TestLinkedTargetDirectoryIsStillAnalysed(t *testing.T) {
	base := t.TempDir()
	packageCLIWrite(t, filepath.Join(base, "real", "src", "Good.java"), "package app; class Good {}")
	link := filepath.Join(base, "link")
	if err := os.Symlink(filepath.Join(base, "real"), link); err != nil {
		t.Skipf("symbolic links are unavailable: %v", err)
	}
	out := filepath.Join(t.TempDir(), "class.puml")
	result := packageCLISuccess(t, "class", link, "--no-cache", "-o", out)
	if result.stderr != "" || !strings.Contains(packageCLIRead(t, out), "Good") {
		t.Fatalf("stderr = %q, diagram:\n%s", result.stderr, packageCLIRead(t, out))
	}
}

func TestProjectMarkersAboveTheScanTargetAreNotUsedOutsideARepository(t *testing.T) {
	base := t.TempDir()
	packageCLIWrite(t, filepath.Join(base, "package.json"), `{"name": "parent-secret"}`)
	packageCLIWrite(t, filepath.Join(base, "pyproject.toml"), "")
	packageCLIWrite(t, filepath.Join(base, "__init__.py"), "")
	packageCLIWrite(t, filepath.Join(base, "work", "__init__.py"), "")
	packageCLIWrite(t, filepath.Join(base, "work", "web", "package.json"), `{"name": "web"}`)
	packageCLIWrite(t, filepath.Join(base, "work", "web", "src", "a.ts"), "export class A {}")
	packageCLIWrite(t, filepath.Join(base, "work", "svc", "__init__.py"), "")
	packageCLIWrite(t, filepath.Join(base, "work", "svc", "a.py"), "class A: pass\n")
	for _, test := range []struct {
		target, want string
		language     string
	}{
		{"work/web/src", `package "src"`, "typescript"},
		{"work/web", `package "web<U+002F>src"`, "typescript"},
		{"work/svc", `package "svc<U+002E>a"`, "python"},
	} {
		out := filepath.Join(t.TempDir(), "class.puml")
		packageCLISuccess(t, "class", filepath.Join(base, filepath.FromSlash(test.target)), "--language", test.language, "--no-cache", "-o", out)
		diagram := packageCLIRead(t, out)
		if !strings.Contains(diagram, test.want) || strings.Contains(diagram, "secret") || strings.Contains(diagram, filepath.Base(base)) {
			t.Errorf("%s: want %s and no name from above the target:\n%s", test.target, test.want, diagram)
		}
	}
}

type panickingParser struct{ fakeParser }

func (panickingParser) ParseFile(path string) (*model.SourceUnit, error) {
	return panickingParser{}.ParseSource(path, nil)
}

func (panickingParser) ParseSource(path string, _ []byte) (*model.SourceUnit, error) {
	if strings.Contains(filepath.Base(path), "bad") {
		var unit *model.SourceUnit
		return unit, errors.New(unit.Path) // nil dereference
	}
	return &model.SourceUnit{Language: fakeSpec.Name, Path: path, ContentHash: "hash", Types: []model.Type{{Name: "Kept", Kind: model.Class, Source: path, Line: 1}}}, nil
}

func TestParserFailureFailsOnlyItsFile(t *testing.T) {
	t.Cleanup(language.Register(panickingParser{}))
	root := t.TempDir()
	packageCLIWrite(t, filepath.Join(root, "bad.fake"), "x")
	packageCLIWrite(t, filepath.Join(root, "good.fake"), "x")
	for _, cache := range []string{"--no-cache", "--verbose"} {
		t.Setenv("UMLGEN_CACHE_DIR", filepath.Join(t.TempDir(), "cache"))
		out := filepath.Join(t.TempDir(), "class.puml")
		result := packageCLISuccess(t, "class", root, "--language", "fake", cache, "-o", out)
		if !strings.Contains(result.stderr, "bad.fake: internal parser error: ") || strings.Count(result.stderr, "Warning:") != 1 {
			t.Errorf("%s: stderr = %s", cache, result.stderr)
		}
		if !strings.Contains(packageCLIRead(t, out), "Kept") {
			t.Errorf("%s: the other file was not drawn:\n%s", cache, packageCLIRead(t, out))
		}
	}
}
