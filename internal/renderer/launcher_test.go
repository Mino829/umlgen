package renderer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// renderWithRecordingHelper renders name from inside its directory and returns
// the arguments and security profile the PlantUML launcher received.
func renderWithRecordingHelper(t *testing.T, kind Type, name string) (args []string, profile string) {
	t.Helper()
	launcher := "plantuml"
	if kind == TypeJar {
		launcher = "java"
		t.Setenv("PLANTUML_JAR", "plantuml.jar")
	}
	t.Setenv("PATH", installRendererHelpers(t, launcher))
	t.Setenv("UMLGEN_RENDERER_HELPER", "1")
	t.Setenv("UMLGEN_RENDERER_HELPER_"+strings.ToUpper(launcher), "success")
	record := filepath.Join(t.TempDir(), "invocation")
	t.Setenv("UMLGEN_RENDERER_HELPER_RECORD", record)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	if err := os.WriteFile(name, []byte("@startuml\nclass A\n@enduml\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := Render("svg", name, Config{Type: kind, Timeout: 10 * time.Second})
	if err != nil || out != outputPath(name, "svg") {
		t.Fatalf("Render(%q) = %q, %v", name, out, err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, out)); err != nil || string(data) != "mock image" {
		t.Fatalf("image beside %q: data=%q err=%v", name, data, err)
	}
	data, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	last := len(lines) - 1
	if input := lines[last-1]; input != filepath.Join(dir, name) {
		t.Fatalf("launcher input = %q, want the absolute path of %q", input, name)
	}
	return lines[:last], strings.TrimPrefix(lines[last], "profile=")
}

func TestLauncherReceivesInputAsAbsolutePath(t *testing.T) {
	for _, kind := range []Type{TypeLocal, TypeJar} {
		for _, name := range []string{"diagram.puml", "-tpng.puml", "-o.puml", "--help.puml", "-Dname=value.puml"} {
			t.Run(string(kind)+"/"+name, func(t *testing.T) {
				args, _ := renderWithRecordingHelper(t, kind, name)
				want := []string{"-tsvg"}
				if kind == TypeJar {
					want = []string{"-jar", "plantuml.jar", "-tsvg"}
				}
				if got := args[:len(args)-1]; strings.Join(got, "\n") != strings.Join(want, "\n") {
					t.Fatalf("launcher options = %q, want %q", got, want)
				}
			})
		}
	}
}

func TestLauncherSecurityProfile(t *testing.T) {
	for _, kind := range []Type{TypeLocal, TypeJar, TypeAuto} {
		t.Run(string(kind)+"/default", func(t *testing.T) {
			// t.Setenv registers the restore; the variable itself must be absent.
			t.Setenv("PLANTUML_SECURITY_PROFILE", "")
			if err := os.Unsetenv("PLANTUML_SECURITY_PROFILE"); err != nil {
				t.Fatal(err)
			}
			if _, profile := renderWithRecordingHelper(t, kind, "diagram.puml"); profile != "SANDBOX" {
				t.Fatalf("security profile = %q, want SANDBOX", profile)
			}
		})
		for _, chosen := range []string{"LEGACY", "ALLOWLIST", ""} {
			t.Run(string(kind)+"/user="+chosen, func(t *testing.T) {
				t.Setenv("PLANTUML_SECURITY_PROFILE", chosen)
				if _, profile := renderWithRecordingHelper(t, kind, "diagram.puml"); profile != chosen {
					t.Fatalf("security profile = %q, want the user's %q", profile, chosen)
				}
			})
		}
	}
}
