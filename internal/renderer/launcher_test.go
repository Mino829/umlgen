package renderer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// renderWithRecordingHelper renders name from inside its directory and returns
// the arguments and security profile the PlantUML launcher received.
func renderWithRecordingHelper(t *testing.T, kind Type, name string) (args []string, profile string) {
	t.Helper()
	launcher := "plantuml"
	if kind == TypeJar {
		launcher = "java"
		t.Setenv("PLANTUML_JAR", testJar)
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
	out, err := Render("svg", name, Config{Type: kind, Timeout: generousTimeout})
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
					want = []string{"-jar", testJar, "-tsvg"}
				}
				if got := args[:len(args)-1]; strings.Join(got, "\n") != strings.Join(want, "\n") {
					t.Fatalf("launcher options = %q, want %q", got, want)
				}
			})
		}
	}
}

// testJar is an absolute PLANTUML_JAR path; the recording helper never opens it.
var testJar = filepath.Join(os.TempDir(), "umlgen-test", "plantuml.jar")

// The launcher never starts in the working directory, which may be an
// untrusted checkout where a relative JVM option would find code.
func TestLauncherRunsOutsideWorkingDirectory(t *testing.T) {
	for _, kind := range []Type{TypeLocal, TypeJar} {
		t.Run(string(kind), func(t *testing.T) {
			record := filepath.Join(t.TempDir(), "dir")
			t.Setenv("UMLGEN_RENDERER_HELPER_DIR", record)
			renderWithRecordingHelper(t, kind, "diagram.puml")
			data, err := os.ReadFile(record)
			if err != nil {
				t.Fatal(err)
			}
			cwd, err := os.Getwd()
			if err != nil {
				t.Fatal(err)
			}
			if dir := string(data); dir == cwd || strings.HasPrefix(dir, cwd+string(filepath.Separator)) {
				t.Fatalf("launcher ran in %s inside the working directory %s", dir, cwd)
			}
			if _, err := os.Stat(string(data)); !os.IsNotExist(err) {
				t.Fatalf("rendering directory %s outlived the render: %v", data, err)
			}
		})
	}
}

func TestRelativeJarIsNeverRun(t *testing.T) {
	for _, kind := range []Type{TypeJar, TypeAuto} {
		t.Run(string(kind), func(t *testing.T) {
			t.Setenv("PATH", installRendererHelpers(t, "java"))
			t.Setenv("UMLGEN_RENDERER_HELPER", "1")
			t.Setenv("UMLGEN_RENDERER_HELPER_JAVA", "success")
			calls := filepath.Join(t.TempDir(), "calls")
			t.Setenv("UMLGEN_RENDERER_HELPER_CALLS", calls)
			t.Chdir(t.TempDir())
			for _, name := range []string{"plantuml.jar", "diagram.puml"} {
				if err := os.WriteFile(name, []byte("@startuml\n@enduml\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			for _, jar := range []string{"plantuml.jar", "./plantuml.jar"} {
				t.Setenv("PLANTUML_JAR", jar)
				_, err := Render("svg", "diagram.puml", Config{Type: kind, Timeout: generousTimeout})
				if err == nil || !strings.Contains(err.Error(), "absolute path") {
					t.Fatalf("PLANTUML_JAR=%q: err = %v", jar, err)
				}
				if _, err := os.Stat(calls); !os.IsNotExist(err) {
					t.Fatalf("PLANTUML_JAR=%q started java: %v", jar, err)
				}
			}
		})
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
