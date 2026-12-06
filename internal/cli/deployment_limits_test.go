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
	for name, replace := range map[string]func(){
		"bytes": func() {
			if err := os.Truncate("compose.yaml", scanner.MaxManifestBytes+1); err != nil {
				t.Fatal(err)
			}
		},
		"depth": func() {
			packageCLIWrite(t, "compose.yaml", "services:\n  api:\n    labels: "+strings.Repeat("[", 200)+strings.Repeat("]", 200)+"\n")
		},
	} {
		t.Run(name, func(t *testing.T) {
			replace()
			if result := packageCLIRun("deployment", "--manifest", "compose.yaml", "-o", "d.puml"); result.code == exitOK || result.err == nil {
				t.Fatalf("code=%d err=%v", result.code, result.err)
			}
			if after := packageCLIRead(t, "d.puml"); after != before {
				t.Fatalf("previous diagram replaced:\n%s", after)
			}
		})
	}
}
