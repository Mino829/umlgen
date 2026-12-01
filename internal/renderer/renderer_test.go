package renderer

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestDefaults(t *testing.T) {
	cfg := Defaults()
	if cfg.Type != TypeAuto {
		t.Fatalf("default type = %q", cfg.Type)
	}
	if cfg.Timeout == 0 {
		t.Fatal("default timeout is zero")
	}
}

func TestValidate(t *testing.T) {
	for _, tc := range []struct {
		cfg    Config
		wantOK bool
	}{
		{Defaults(), true},
		{Config{Type: TypeLocal}, true},
		{Config{Type: TypeJar}, true},
		{Config{Type: TypeServer, ServerURL: "http://example.com"}, true},
		{Config{Type: TypeAuto, Timeout: -time.Second}, false},
		{Config{Type: TypeLocal, Timeout: -time.Second}, false},
		{Config{Type: TypeJar, Timeout: -time.Second}, false},
		{Config{Type: TypeServer, ServerURL: "http://example.com", Timeout: -time.Second}, false},
		{Config{Type: TypeServer}, false},
		{Config{Type: "unknown"}, false},
	} {
		err := tc.cfg.Validate()
		if tc.wantOK && err != nil {
			t.Errorf("%#v: unexpected error: %v", tc.cfg, err)
		}
		if !tc.wantOK && err == nil {
			t.Errorf("%#v: expected error", tc.cfg)
		}
	}
}

func TestRenderUnsupportedFormat(t *testing.T) {
	_, err := Render("gif", "", Defaults())
	if err == nil || !strings.Contains(err.Error(), "unsupported render format") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestEncodePlantUMLCharset(t *testing.T) {
	encoded, err := encodePlantUML([]byte("@startuml\nA -> B\n@enduml"))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < len(encoded); i++ {
		c := encoded[i]
		if !((c >= '0' && c <= '9') || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || c == '-' || c == '_') {
			t.Fatalf("invalid character %q at position %d in %q", c, i, encoded)
		}
	}
}

func TestRenderLocalCommandNotFound(t *testing.T) {
	t.Setenv("PATH", "")
	t.Setenv("PLANTUML_JAR", "")
	_, err := Render("svg", "diagram.puml", Defaults())
	if err == nil || !strings.Contains(err.Error(), "PlantUML renderer was not found") {
		t.Fatalf("unexpected error: %v", err)
	}
	if !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("command lookup cause was lost: %v", err)
	}
	if !strings.Contains(err.Error(), "Install the plantuml command") {
		t.Fatalf("missing installation guidance: %v", err)
	}
}

func TestRenderLocalSVG(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("mock shell script is not executable on Windows")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "plantuml")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho \"mock\" > \""+dir+"/diagram.svg\""), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	pumlPath := filepath.Join(dir, "diagram.puml")
	if err := os.WriteFile(pumlPath, []byte("@startuml\n@enduml"), 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := Render("svg", pumlPath, Defaults())
	if err != nil {
		t.Fatal(err)
	}
	if out != filepath.Join(dir, "diagram.svg") {
		t.Fatalf("output path = %q", out)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(data)) != "mock" {
		t.Fatalf("unexpected output: %s", data)
	}
}

func TestRenderJar(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("mock shell script is not executable on Windows")
	}
	dir := t.TempDir()
	jar := filepath.Join(dir, "plantuml.jar")
	if err := os.WriteFile(jar, []byte("jar"), 0o644); err != nil {
		t.Fatal(err)
	}
	java := filepath.Join(dir, "java")
	if err := os.WriteFile(java, []byte("#!/bin/sh\necho \"mock\" > \""+dir+"/diagram.png\""), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("PLANTUML_JAR", jar)

	pumlPath := filepath.Join(dir, "diagram.puml")
	if err := os.WriteFile(pumlPath, []byte("@startuml\n@enduml"), 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := Render("png", pumlPath, Config{Type: TypeJar})
	if err != nil {
		t.Fatal(err)
	}
	if out != filepath.Join(dir, "diagram.png") {
		t.Fatalf("output path = %q", out)
	}
}

func TestRenderServerRequiresURL(t *testing.T) {
	_, err := Render("svg", "diagram.puml", Config{Type: TypeServer})
	if err == nil || !strings.Contains(err.Error(), "server_url") || strings.Contains(err.Error(), "PLANTUML_SERVER") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRenderLocalMissingOutput(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("mock shell script is not executable on Windows")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "plantuml")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho done"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	pumlPath := filepath.Join(dir, "diagram.puml")
	if err := os.WriteFile(pumlPath, []byte("@startuml\n@enduml"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Render("svg", pumlPath, Defaults())
	if err == nil || !strings.Contains(err.Error(), "did not produce output file") {
		t.Fatalf("expected output file error, got: %v", err)
	}
}

func TestRenderLocalTimeout(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("mock shell script is not executable on Windows")
	}
	for _, kind := range []Type{TypeLocal, TypeJar} {
		t.Run(string(kind), func(t *testing.T) {
			dir := t.TempDir()
			binary := "plantuml"
			if kind == TypeJar {
				binary = "java"
				t.Setenv("PLANTUML_JAR", filepath.Join(dir, "plantuml.jar"))
			}
			// Keep a descendant holding stdout/stderr after the wrapper is killed.
			script := filepath.Join(dir, binary)
			if err := os.WriteFile(script, []byte("#!/bin/sh\n/bin/sleep 5 &\nwait\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir)
			pumlPath := filepath.Join(dir, "diagram.puml")
			if err := os.WriteFile(pumlPath, []byte("@startuml\n@enduml"), 0o644); err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			_, err := Render("svg", pumlPath, Config{Type: kind, Timeout: time.Second})
			elapsed := time.Since(start)
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("expected deadline error, got: %v", err)
			}
			if elapsed >= 3*time.Second {
				t.Fatalf("timeout waited for descendant output: %v", elapsed)
			}
		})
	}
}

func TestRenderEmptyOutput(t *testing.T) {
	for _, kind := range []Type{TypeLocal, TypeJar, TypeServer} {
		for _, format := range []string{"svg", "png"} {
			t.Run(string(kind)+"/"+format, func(t *testing.T) {
				dir := t.TempDir()
				cfg := Config{Type: kind}
				if kind == TypeServer {
					server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						w.WriteHeader(http.StatusOK)
					}))
					defer server.Close()
					cfg.ServerURL = server.URL
				} else {
					if runtime.GOOS == "windows" {
						t.Skip("mock shell script is not executable on Windows")
					}
					binary := "plantuml"
					if kind == TypeJar {
						binary = "java"
						t.Setenv("PLANTUML_JAR", filepath.Join(dir, "plantuml.jar"))
					}
					script := "#!/bin/sh\n: > \"" + filepath.Join(dir, "diagram."+format) + "\"\n"
					if err := os.WriteFile(filepath.Join(dir, binary), []byte(script), 0o755); err != nil {
						t.Fatal(err)
					}
					t.Setenv("PATH", dir)
				}
				pumlPath := filepath.Join(dir, "diagram.puml")
				source := "@startuml\n@enduml"
				if err := os.WriteFile(pumlPath, []byte(source), 0o644); err != nil {
					t.Fatal(err)
				}
				_, err := Render(format, pumlPath, cfg)
				if err == nil || !strings.Contains(err.Error(), "empty output file") {
					t.Fatalf("expected empty output error, got: %v", err)
				}
				data, err := os.ReadFile(pumlPath)
				if err != nil || string(data) != source {
					t.Fatalf("input was not preserved: data=%q err=%v", data, err)
				}
			})
		}
	}
}

func TestRenderDoesNotOverwriteInput(t *testing.T) {
	_, err := Render("png", "diagram.png", Config{Type: TypeLocal, Timeout: 100 * time.Millisecond})
	if err == nil || !strings.Contains(err.Error(), "overwrite the input .puml file") {
		t.Fatalf("expected overwrite error, got: %v", err)
	}
}

func TestRenderRejectsNegativeTimeout(t *testing.T) {
	for _, kind := range []Type{TypeAuto, TypeLocal, TypeJar, TypeServer} {
		t.Run(string(kind), func(t *testing.T) {
			puml, image, source := serverLimitInput(t, true)
			out, err := Render("png", puml, Config{Type: kind, ServerURL: "http://example.com", Timeout: -time.Second})
			if err == nil || out != "" {
				t.Fatalf("negative timeout accepted: output=%q err=%v", out, err)
			}
			assertFailedServerOutput(t, image, true)
			assertServerInputRetained(t, puml, source)
		})
	}
}
