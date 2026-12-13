package cli

import (
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

// These are the CP932 bytes for 日本, used as a Java identifier.
const cp932Java = "package broken; class \x93\xfa\x96\x7b {}\n"

func requireSourceEncodingDiagnostic(t *testing.T, diagnostic, source string) {
	t.Helper()
	if !strings.Contains(diagnostic, source) || !strings.Contains(diagnostic, "invalid UTF-8") ||
		!strings.Contains(diagnostic, "convert the source file to UTF-8") ||
		strings.Contains(diagnostic, "syntax error") || !utf8.ValidString(diagnostic) {
		t.Fatalf("expected actionable encoding diagnostic for %s, got %q", source, diagnostic)
	}
}

func TestClassSourceEncodingWorkingTree(t *testing.T) {
	root := t.TempDir()
	t.Setenv("UMLGEN_CACHE_DIR", filepath.Join(t.TempDir(), "cache"))
	packageCLIWrite(t, filepath.Join(root, "Legacy.java"), cp932Java)
	packageCLIWrite(t, filepath.Join(root, "Valid.java"), "class 日本 {}\n")
	output := filepath.Join(t.TempDir(), "class.puml")
	for _, variant := range []struct {
		name  string
		flags []string
	}{
		{"cached", nil},
		{"warm explained", []string{"--explain"}},
		{"uncached", []string{"--no-cache"}},
		{"uncached explained", []string{"--no-cache", "--explain"}},
	} {
		t.Run(variant.name, func(t *testing.T) {
			args := []string{"class", root, "--language", "java", "--verbose", "-o", output}
			result := packageCLISuccess(t, append(args, variant.flags...)...)
			requireSourceEncodingDiagnostic(t, result.stderr, "Legacy.java")
			if strings.Contains(variant.name, "explained") {
				requireSourceEncodingDiagnostic(t, result.stdout, "Legacy.java")
			}
			if variant.name == "warm explained" && !strings.Contains(result.stdout, "Cache hits: 1, misses: 0") {
				t.Fatalf("valid source did not hit the cache:\n%s", result.stdout)
			}
			if diagram := packageCLIRead(t, output); !strings.Contains(diagram, `class "日本"`) {
				t.Fatalf("valid UTF-8 class is missing:\n%s", diagram)
			}
		})
	}
}

func TestPackageDiffSourceEncodingSnapshots(t *testing.T) {
	root := packageDiffRepo(t, "java")
	baseFile := filepath.Join(root, "Base.java")
	packageCLIWrite(t, baseFile, "package base; class Base {}\n")
	base := packageDiffCommit(t, root, "valid baseline")
	legacy := filepath.Join(root, "Legacy.java")
	packageCLIWrite(t, legacy, cp932Java)
	packageCLIWrite(t, filepath.Join(root, "Valid.java"), "package 日本; class Valid {}\n")
	head := packageDiffCommit(t, root, "add CP932 and UTF-8 sources")
	packageCLIWrite(t, legacy, "package fixed; class Legacy {}\n")

	output := filepath.Join(t.TempDir(), "diff.puml")
	for _, variant := range []struct{ name, cache, stats string }{
		{"cold", "", "Cache hits: 1, misses: 2"},
		{"warm", "", "Cache hits: 3, misses: 0"},
		{"uncached", "--no-cache", "Cache: disabled"},
	} {
		t.Run(variant.name, func(t *testing.T) {
			args := []string{"diff", base + ".." + head, "--diagram=package", "--language", "java", "--verbose", "--explain", "-o", output}
			if variant.cache != "" {
				args = append(args, variant.cache)
			}
			result := packageCLIRun(args...)
			if result.code != exitParse || result.err == nil || !strings.Contains(result.stderr, head) {
				t.Fatalf("committed parse failure: code=%d err=%v stderr=%s", result.code, result.err, result.stderr)
			}
			requireSourceEncodingDiagnostic(t, result.stderr, "Legacy.java")
			requireSourceEncodingDiagnostic(t, result.stdout, "Legacy.java")
			if !strings.Contains(result.stdout, variant.stats) {
				t.Fatalf("expected %q:\n%s", variant.stats, result.stdout)
			}
			diagram := packageCLIRead(t, output)
			if !strings.Contains(diagram, `package "日本`) || strings.Contains(diagram, `package "fixed`) {
				t.Fatalf("partial diagram does not reflect the pinned UTF-8 source:\n%s", diagram)
			}
		})
	}
}

func TestSourceEncodingGoAndJavaSemantic(t *testing.T) {
	root := t.TempDir()
	packageCLIWrite(t, filepath.Join(root, "legacy.go"), "package app\n// \x93\xfa\n")
	packageCLIWrite(t, filepath.Join(root, "valid.go"), "package app\ntype Valid struct{}\nfunc Start() {}\n")
	output := filepath.Join(t.TempDir(), "diagram.puml")
	class := packageCLISuccess(t, "class", root, "--language", "go", "--no-cache", "-o", output)
	requireSourceEncodingDiagnostic(t, class.stderr, "legacy.go")

	sequenceOutput := filepath.Join(t.TempDir(), "sequence.puml")
	goSequence := packageCLIRun("sequence", root, "--language", "go", "--entry", "Start", "--explain", "-o", sequenceOutput)
	if goSequence.code != exitParse || goSequence.err == nil || !strings.Contains(packageCLIRead(t, sequenceOutput), "Start") {
		t.Fatalf("Go sequence partial result: code=%d err=%v stderr=%s", goSequence.code, goSequence.err, goSequence.stderr)
	}
	requireSourceEncodingDiagnostic(t, goSequence.stderr, "legacy.go")

	packageCLIWrite(t, filepath.Join(root, "Legacy.java"), cp932Java)
	javaSequence := packageCLIRun("sequence", root, "--language", "java", "--entry", "start", "--explain", "-o", output)
	if javaSequence.code != exitError || javaSequence.err == nil {
		t.Fatalf("Java sequence invalid input: code=%d err=%v stderr=%s", javaSequence.code, javaSequence.err, javaSequence.stderr)
	}
	requireSourceEncodingDiagnostic(t, javaSequence.err.Error(), "Legacy.java")
}
