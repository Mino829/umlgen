package cli

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// File names and identifiers come from the analysed repository; progress
// lines, warnings and reports must keep each of them on its own line and
// free of terminal control sequences.
func TestClassOutputEscapesControlCharactersInSourceNames(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("file names cannot contain control characters")
	}
	root := t.TempDir()
	packageCLIWrite(t, filepath.Join(root, "注文", "Ok.java"), "package demo;\nclass Ok { Missing m; }\n")
	packageCLIWrite(t, filepath.Join(root, "bad\n::marker::example \x1b[31m.java"), "package demo;\nclass {{{\n")
	packageCLIWrite(t, filepath.Join(root, "k.kt"), "package demo\nclass `Evil\x1b[2J`\n")
	for _, language := range []string{"java", "kotlin"} {
		result := packageCLIRun("class", root, "--language", language, "--verbose", "--explain", "--no-cache", "-o", filepath.Join(t.TempDir(), "out.puml"))
		if result.code != exitOK || result.err != nil {
			t.Fatalf("%s: code=%d err=%v stderr=%s", language, result.code, result.err, result.stderr)
		}
		for name, text := range map[string]string{"stdout": result.stdout, "stderr": result.stderr} {
			if strings.ContainsAny(text, "\x1b\r") {
				t.Errorf("%s %s contains a raw control character:\n%q", language, name, text)
			}
			for _, line := range strings.Split(text, "\n") {
				if strings.HasPrefix(line, "::") {
					t.Errorf("%s %s starts a line with source-derived text: %q", language, name, line)
				}
			}
		}
		if language == "java" {
			for _, want := range []string{`bad\n::marker::example \x1b[31m.java: Java syntax error`, filepath.Join("注文", "Ok.java")} {
				if !strings.Contains(result.stdout+result.stderr, want) {
					t.Errorf("java output lacks %q:\nstdout=%s\nstderr=%s", want, result.stdout, result.stderr)
				}
			}
		} else if want := "Detected class: demo.`Evil\\x1b[2J`"; !strings.Contains(result.stdout, want) {
			t.Errorf("kotlin stdout lacks %q:\n%s", want, result.stdout)
		}
	}
}
