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

func TestRenderCommandImageReplacement(t *testing.T) {
	t.Setenv("PATH", installRendererHelpers(t, "plantuml", "java"))
	t.Setenv("PLANTUML_JAR", testJar)
	t.Setenv("UMLGEN_RENDERER_HELPER", "1")
	for _, kind := range []Type{TypeLocal, TypeJar} {
		launcher := "PLANTUML"
		if kind == TypeJar {
			launcher = "JAVA"
		}
		for _, format := range []struct {
			name, previous, rendered string
			perm                     os.FileMode
		}{
			{"svg", `<svg id="previous"/>`, helperSVG, 0o600},
			{"png", "\x89PNG\r\n\x1a\nprevious PNG data", helperPNG, 0o640},
		} {
			for _, tc := range []struct {
				mode, diagnostic string
			}{
				{"success", ""},
				{"failure", "exit status 7"},
				{"syntax", "Syntax Error?"},
				{"empty", "empty output file"},
				{"missing", "did not produce output file"},
				{"invalid", "not " + strings.ToUpper(format.name) + " data"},
			} {
				t.Run(string(kind)+"/"+format.name+"/"+tc.mode, func(t *testing.T) {
					t.Setenv("UMLGEN_RENDERER_HELPER_"+launcher, tc.mode)
					dir := t.TempDir()
					puml := filepath.Join(dir, "diagram.puml")
					image := filepath.Join(dir, "diagram."+format.name)
					const source = "@startuml\nclass A\n@enduml\n"
					if err := os.WriteFile(puml, []byte(source), 0o600); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(image, []byte(format.previous), 0o600); err != nil {
						t.Fatal(err)
					}
					if err := os.Chmod(image, format.perm); err != nil {
						t.Fatal(err)
					}
					before, err := os.Stat(image)
					if err != nil {
						t.Fatal(err)
					}

					out, err := Render(format.name, puml, Config{Type: kind, Timeout: generousTimeout})
					want := format.previous
					if tc.diagnostic == "" {
						if err != nil || out != image {
							t.Fatalf("Render = %q, %v; want %q", out, err, image)
						}
						want = format.rendered
					} else if err == nil || !strings.Contains(err.Error(), tc.diagnostic) || out != "" {
						t.Fatalf("Render = %q, %v; want error containing %q", out, err, tc.diagnostic)
					}
					if data, err := os.ReadFile(image); err != nil || string(data) != want {
						t.Fatalf("image = %q, %v; want %q", data, err, want)
					}
					if info, err := os.Stat(image); err != nil {
						t.Fatal(err)
					} else if info.Mode().Perm() != before.Mode().Perm() {
						t.Fatalf("image mode = %04o; want %04o", info.Mode().Perm(), before.Mode().Perm())
					}
					if data, err := os.ReadFile(puml); err != nil || string(data) != source {
						t.Fatalf("input was not preserved: data=%q err=%v", data, err)
					}
					if entries, err := os.ReadDir(dir); err != nil || len(entries) != 2 {
						t.Fatalf("unexpected files in output directory: %v, %v", entries, err)
					}
				})
			}
		}
	}
}

func TestRenderServerRequiresURL(t *testing.T) {
	_, err := Render("svg", "diagram.puml", Config{Type: TypeServer})
	if err == nil || !strings.Contains(err.Error(), "server_url") || strings.Contains(err.Error(), "PLANTUML_SERVER") {
		t.Fatalf("unexpected error: %v", err)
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

func TestRenderServerEmptyOutput(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	for _, format := range []string{"svg", "png"} {
		t.Run(format, func(t *testing.T) {
			pumlPath, _, source := serverLimitInput(t, false)
			_, err := Render(format, pumlPath, Config{Type: TypeServer, ServerURL: server.URL})
			if err == nil || !strings.Contains(err.Error(), "empty output file") {
				t.Fatalf("expected empty output error, got: %v", err)
			}
			assertServerInputRetained(t, pumlPath, source)
		})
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
