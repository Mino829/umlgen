package cli

import (
	"path/filepath"
	"strings"
	"testing"
)

// A go.mod above the analysed target, outside any Git work tree, belongs to
// another project: its module name must not reach either diagram.
func TestGoModuleAboveTargetIsNotRead(t *testing.T) {
	outer := t.TempDir()
	t.Chdir(t.TempDir())
	target := filepath.Join(outer, "target")
	packageCLIWrite(t, filepath.Join(outer, "go.mod"), "module example.com/outer\n")
	packageCLIWrite(t, filepath.Join(target, "p", "flow.go"), "package p\n\ntype Service struct{}\n\nfunc (Service) Run() {}\n\nfunc Entry() { Service{}.Run() }\n")
	generate := func() (string, string) {
		packageCLISuccess(t, "class", target, "--language=go", "-o", "class.puml", "--quiet")
		packageCLISuccess(t, "sequence", target, "--language=go", "--entry=Entry", "-o", "sequence.puml", "--quiet")
		return packageCLIRead(t, "class.puml"), packageCLIRead(t, "sequence.puml")
	}
	class, sequence := generate()
	// Diagram text escapes punctuation, so only the module's last segment is matched.
	if strings.Contains(class, "outer") || strings.Contains(sequence, "outer") {
		t.Fatalf("module outside the target was read:\nclass:\n%s\nsequence:\n%s", class, sequence)
	}
	// The same module inside the target is used.
	packageCLIWrite(t, filepath.Join(target, "go.mod"), "module example.com/inner\n")
	class, sequence = generate()
	if !strings.Contains(class, "inner") || !strings.Contains(sequence, "inner") {
		t.Fatalf("module inside the target was not used:\nclass:\n%s\nsequence:\n%s", class, sequence)
	}
}
