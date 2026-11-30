package cli

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestClassDiffOutputSelection(t *testing.T) {
	const sentinel = "existing full class diagram\n"
	for _, tc := range []struct {
		name, config, yaml, output, override, protect string
	}{
		{"nested default", "cfg/u.yaml", "language: go\n", "cfg/change-diagram.puml", "", "cfg/class-diagram.puml"},
		{"root explicit class name", "u.yaml", "language: go\noutput:\n  file: class-diagram.puml\n", "class-diagram.puml", "", ""},
		{"CLI overrides nested config", "cfg/u.yaml", "language: go\noutput:\n  file: configured.puml\n", "manual.puml", "manual.puml", "cfg/configured.puml"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := packageDiffRepo(t, "go")
			source := filepath.Join(root, "src", "example.go")
			packageCLIWrite(t, source, "package example\ntype Before struct{}\n")
			base := packageDiffCommit(t, root, "initial class")
			packageCLIWrite(t, source, "package example\ntype After struct{}\n")
			head := packageDiffCommit(t, root, "rename class")
			packageCLIWrite(t, filepath.Join(root, tc.config), tc.yaml)
			if tc.protect != "" {
				packageCLIWrite(t, filepath.Join(root, tc.protect), sentinel)
			}
			args := []string{"--config", tc.config, "diff", base + ".." + head, "src", "--quiet"}
			if tc.override != "" {
				args = append(args, "-o", tc.override)
			}
			packageCLISuccess(t, args...)
			if tc.protect != "" && packageCLIRead(t, tc.protect) != sentinel {
				t.Errorf("overwrote %q", tc.protect)
			}
			if got := packageCLIRead(t, tc.output); !strings.Contains(got, "@startuml") {
				t.Fatalf("expected PlantUML in %s, got %s", tc.output, got)
			}
		})
	}
}
