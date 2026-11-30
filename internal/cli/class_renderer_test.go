package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClassRejectsInvalidRendererBeforeWriting(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "src")
	packageCLIWrite(t, filepath.Join(source, "item.go"), "package item\ntype Item struct{}\n")
	t.Setenv("PLANTUML_SERVER", "")
	t.Setenv("UMLGEN_CACHE_DIR", filepath.Join(root, "cache"))
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"unknown plain renderer", []string{"--renderer", "bogus"}, "unsupported renderer"},
		{"unknown svg renderer", []string{"--renderer", "bogus", "--format", "svg"}, "unsupported renderer"},
		{"server without url", []string{"--renderer", "server", "--format", "svg"}, "requires a server_url"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "class.puml")
			args := append([]string{"class", source, "--language", "go", "--output", path}, tc.args...)
			var stdout, stderr bytes.Buffer
			code, err := Run(args, &stdout, &stderr)
			if code != exitArgs || err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("wanted exitArgs and %q, got %d (%v); stderr %s", tc.want, code, err, stderr.String())
			}
			if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("should not create diagram for invalid renderer: %v", err)
			}
		})
	}
}
