package deployment

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Mino829/umlgen/internal/scanner"
)

func TestLoadManifestBoundsInput(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	large := write("large.yaml", "services: {}\n")
	if err := os.Truncate(large, scanner.MaxManifestBytes+1); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadManifest(large, "auto"); !errors.Is(err, scanner.ErrTooLarge) {
		t.Fatalf("oversized manifest: %v", err)
	}
	if _, err := LoadManifest(dir, "auto"); !errors.Is(err, scanner.ErrNotRegular) {
		t.Fatalf("directory manifest: %v", err)
	}
	for name, tt := range map[string]struct{ content, want string }{
		"documents": {strings.Repeat("---\n{}\n", maxYAMLDocuments+1), "YAML documents"},
		"depth":     {"services:\n  api:\n    labels: " + strings.Repeat("[", maxYAMLDepth) + strings.Repeat("]", maxYAMLDepth) + "\n", "nesting"},
		"nodes":     {"services:\n  api:\n    labels: [" + strings.Repeat("0,", maxYAMLNodes) + "0]\n", "nodes"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := LoadManifest(write(name+".yaml", tt.content), "auto")
			if !errors.Is(err, ErrInput) || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
		})
	}
	// Within the limits, a manifest still loads.
	if _, err := LoadManifest(write("ok.yaml", "services:\n  api:\n    image: example/api:1\n"), "auto"); err != nil {
		t.Fatal(err)
	}
}
