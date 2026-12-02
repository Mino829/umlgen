package cli

import (
	"os"
	"path/filepath"
	"testing"
)

// Diff's default output follows package diff: unset output.file becomes
// change-diagram.puml resolved relative to the config file's directory,
// while an explicit output.file or -o is respected.
func TestLoadClassConfigurationDiffDefaultOutput(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	unset := write("cfg/u.yaml", "language: java\n")
	explicit := write("cfg/e.yaml", "language: java\noutput:\n  file: class-diagram.puml\n")
	tests := []struct {
		name string
		o    classOptions
		diff bool
		want string
	}{
		{"diff default in config dir", classOptions{commonOptions: commonOptions{configPath: unset}}, true, filepath.Join(dir, "cfg", "change-diagram.puml")},
		{"class default", classOptions{commonOptions: commonOptions{configPath: unset}}, false, filepath.Join(dir, "cfg", "class-diagram.puml")},
		{"diff explicit config file", classOptions{commonOptions: commonOptions{configPath: explicit}}, true, filepath.Join(dir, "cfg", "class-diagram.puml")},
		{"diff -o", classOptions{commonOptions: commonOptions{configPath: unset}, diagramFlags: diagramFlags{output: "out.puml"}, set: map[string]bool{"output": true}}, true, "out.puml"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			settings, err := loadClassConfiguration(tt.o, false, tt.diff)
			if err != nil {
				t.Fatal(err)
			}
			if settings.cfg.Output.File != tt.want {
				t.Fatalf("output = %q, want %q", settings.cfg.Output.File, tt.want)
			}
		})
	}
}
