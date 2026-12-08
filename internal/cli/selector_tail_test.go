package cli

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestEntrySelectorQualifiedTails covers type-qualified tails of canonical
// names, which every language resolves through the shared sequence.Select.
func TestEntrySelectorQualifiedTails(t *testing.T) {
	gin := t.TempDir()
	packageCLIWrite(t, filepath.Join(gin, "go.mod"), "module github.com/gin-gonic/gin\n\ngo 1.25\n")
	packageCLIWrite(t, filepath.Join(gin, "gin.go"), "package gin\ntype Engine struct{}\nfunc (e *Engine) Run() { e.serve() }\nfunc (e *Engine) serve() {}\ntype Other struct{}\nfunc (Other) Run() {}\n")
	for _, tc := range []struct{ language, dir, entry string }{
		{"typescript", typeScriptSequenceFixture, "Checkout.check"},
		{"kotlin", kotlinSequenceFixture, "Audit.constructor"},
		{"csharp", filepath.Join("..", "..", "testdata", "sequence", "csharp"), "Base.Hook"},
		{"python", pythonSequenceFixture, "app.main"},
		{"go", gin, "Engine.Run"},
		{"go", gin, "(*Engine).Run"},
		{"go", gin, "(Engine).Run"},
		{"go", gin, "gin.Engine.Run"},
		{"go", gin, "gin.(*Engine).Run"},
	} {
		result := packageCLIRun("sequence", tc.dir, "--language", tc.language, "--entry", tc.entry, "-o", filepath.Join(t.TempDir(), "out.puml"))
		if result.code != exitOK || result.err != nil {
			t.Errorf("%s sequence --entry %q: code=%d err=%v", tc.language, tc.entry, result.code, result.err)
		}
	}
	for _, function := range []string{"Engine.Run", "(*Engine).Run", "gin.(Engine).Run"} {
		result := packageCLIRun("activity", gin, "--language", "go", "--function", function, "-o", filepath.Join(t.TempDir(), "out.puml"))
		if result.code != exitOK || result.err != nil {
			t.Errorf("go activity --function %q: code=%d err=%v", function, result.code, result.err)
		}
	}

	ts := t.TempDir()
	packageCLIWrite(t, filepath.Join(ts, "package.json"), `{"name": "amb"}`)
	packageCLIWrite(t, filepath.Join(ts, "Checkout.ts"), "export class Checkout {\n  check() { this.audit() }\n  audit() {}\n}\n")
	packageCLIWrite(t, filepath.Join(ts, "(Checkout).ts"), "export function check() {}\n")
	output := filepath.Join(t.TempDir(), "out.puml")
	if result := packageCLIRun("sequence", ts, "--language", "typescript", "--entry", "Checkout.check", "-o", output); result.code != exitOK || result.err != nil || !strings.Contains(packageCLIRead(t, output), "audit") {
		t.Errorf("typescript Checkout.check must keep selecting the class method beside (Checkout).ts: code=%d err=%v", result.code, result.err)
	}
	if result := packageCLIRun("sequence", ts, "--language", "typescript", "--entry", "(Checkout).check", "-o", output); result.code != exitOK || result.err != nil || strings.Contains(packageCLIRead(t, output), "audit") {
		t.Errorf("typescript (Checkout).check must select the function of (Checkout).ts: code=%d err=%v", result.code, result.err)
	}
	if result := packageCLIRun("sequence", ts, "--language", "typescript", "--entry", "(Checkout).check()", "-o", output); result.code == exitOK || result.err == nil || !strings.Contains(result.err.Error(), "not found") {
		t.Errorf("typescript (Checkout).check() is a short signature and must not be found: code=%d err=%v", result.code, result.err)
	}

	packageCLIWrite(t, filepath.Join(gin, "render", "render.go"), "package render\ntype Engine struct{}\nfunc (e Engine) Run() {}\n")
	for _, command := range [][]string{{"sequence", "--entry"}, {"activity", "--function"}} {
		result := packageCLIRun(command[0], gin, "--language", "go", command[1], "Engine.Run", "-o", filepath.Join(t.TempDir(), "out.puml"))
		if result.code != exitArgs || result.err == nil || !strings.Contains(result.err.Error(), "gin.(*Engine).Run()") || !strings.Contains(result.err.Error(), "render.(Engine).Run()") {
			t.Errorf("%s: an ambiguous tail must exit 2 listing both candidates: code=%d err=%v", command[0], result.code, result.err)
		}
		result = packageCLIRun(command[0], gin, "--language", "go", command[1], "render.Engine.Run", "-o", filepath.Join(t.TempDir(), "out.puml"))
		if result.code != exitOK || result.err != nil {
			t.Errorf("%s: a longer tail disambiguates: code=%d err=%v", command[0], result.code, result.err)
		}
	}
}
