package cli

import (
	"os"
	"strings"
	"testing"

	"github.com/Mino829/umlgen/internal/scanner"
)

func TestDeploymentKeepsDiagramWhenManifestExceedsLimits(t *testing.T) {
	t.Chdir(t.TempDir())
	packageCLIWrite(t, "compose.yaml", trustCompose)
	packageCLISuccess(t, "deployment", "--manifest", "compose.yaml", "-o", "d.puml")
	before := packageCLIRead(t, "d.puml")
	for name, tt := range map[string]struct {
		replace func()
		// Structure over budget is invalid input, as when it was decoded.
		invalidInput bool
	}{
		"bytes": {replace: func() {
			if err := os.Truncate("compose.yaml", scanner.MaxManifestBytes+1); err != nil {
				t.Fatal(err)
			}
		}},
		"depth": {replace: func() {
			packageCLIWrite(t, "compose.yaml", "services:\n  api:\n    labels: "+strings.Repeat("[", 200)+strings.Repeat("]", 200)+"\n")
		}, invalidInput: true},
		"nodes": {replace: func() {
			packageCLIWrite(t, "compose.yaml", "services:\n  api:\n    labels: ["+strings.Repeat("0,", scanner.MaxManifestNodes)+"0]\n")
		}, invalidInput: true},
	} {
		t.Run(name, func(t *testing.T) {
			tt.replace()
			result := packageCLIRun("deployment", "--manifest", "compose.yaml", "-o", "d.puml")
			if result.code == exitOK || result.err == nil || tt.invalidInput && result.code != exitArgs {
				t.Fatalf("code=%d err=%v", result.code, result.err)
			}
			if after := packageCLIRead(t, "d.puml"); after != before {
				t.Fatalf("previous diagram replaced:\n%s", after)
			}
		})
	}
}
