package renderer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// The test executable doubles as plantuml/java so command failures are tested
// through Render on every platform without requiring shell scripts or Java.
func TestMain(m *testing.M) {
	if os.Getenv("UMLGEN_RENDERER_HELPER_HOLD") == "1" {
		// A descendant that keeps the renderer's output pipes open.
		time.Sleep(holdDuration)
		os.Exit(0)
	}
	if os.Getenv("UMLGEN_RENDERER_HELPER") == "1" {
		name := strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe")
		mode := os.Getenv("UMLGEN_RENDERER_HELPER_" + strings.ToUpper(name))
		if calls := os.Getenv("UMLGEN_RENDERER_HELPER_CALLS"); calls != "" {
			f, err := os.OpenFile(calls, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
			if err == nil {
				fmt.Fprintln(f, name)
				err = f.Close()
			}
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(13)
			}
		}
		if record := os.Getenv("UMLGEN_RENDERER_HELPER_RECORD"); record != "" {
			invocation := strings.Join(os.Args[1:], "\n") + "\nprofile=" + os.Getenv("PLANTUML_SECURITY_PROFILE") + "\n"
			if err := os.WriteFile(record, []byte(invocation), 0o644); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(13)
			}
		}
		if record := os.Getenv("UMLGEN_RENDERER_HELPER_DIR"); record != "" {
			dir, err := os.Getwd()
			if err == nil {
				err = os.WriteFile(record, []byte(dir), 0o644)
			}
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(13)
			}
		}
		switch mode {
		case "failure":
			fmt.Fprintln(os.Stderr, "Syntax error at line 3")
			os.Exit(7)
		case "missing":
			os.Exit(0)
		case "timeout":
			fmt.Fprintln(os.Stderr, "renderer started")
			time.Sleep(time.Minute)
			os.Exit(0)
		case "success", "empty", "invalid", "syntax", "lingering":
			if mode == "lingering" {
				// The descendant runs the test binary itself from outside the
				// test's directories: Windows cannot remove a running
				// executable or a process's working directory.
				hold := exec.Command(os.Getenv("UMLGEN_RENDERER_HELPER_BINARY"))
				hold.Dir = os.TempDir()
				hold.Env = append(os.Environ(), "UMLGEN_RENDERER_HELPER_HOLD=1")
				hold.Stdout, hold.Stderr = os.Stdout, os.Stderr
				if err := hold.Start(); err != nil {
					fmt.Fprintln(os.Stderr, err)
					os.Exit(14)
				}
			}
			format, image := "svg", helperSVG
			if os.Args[len(os.Args)-2] == "-tpng" {
				format, image = "png", helperPNG
			}
			switch mode {
			case "empty":
				image = ""
			case "invalid":
				image = helperPNG
				if format == "png" {
					image = helperSVG
				}
			}
			input := os.Args[len(os.Args)-1]
			out := outputPath(input, format)
			if len(os.Args) >= 5 && os.Args[len(os.Args)-4] == "-o" {
				out = filepath.Join(os.Args[len(os.Args)-3], filepath.Base(out))
			}
			if err := os.WriteFile(out, []byte(image), 0o644); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(11)
			}
			if mode == "syntax" {
				// PlantUML writes an error image and exits 200 on syntax errors.
				fmt.Fprintln(os.Stderr, "Syntax Error?")
				os.Exit(200)
			}
			os.Exit(0)
		default:
			fmt.Fprintln(os.Stderr, "unexpected renderer helper mode:", mode)
			os.Exit(12)
		}
	}
	os.Exit(m.Run())
}

const (
	helperSVG = `<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"/>`
	helperPNG = "\x89PNG\r\n\x1a\nmock PNG data"
)

func installRendererHelpers(t *testing.T, names ...string) string {
	t.Helper()
	dir := t.TempDir()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		source, err := os.Open(executable)
		if err != nil {
			t.Fatal(err)
		}
		destination, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o755)
		if err != nil {
			source.Close()
			t.Fatal(err)
		}
		_, copyErr := io.Copy(destination, source)
		source.Close()
		closeErr := destination.Close()
		if copyErr != nil {
			t.Fatal(copyErr)
		}
		if closeErr != nil {
			t.Fatal(closeErr)
		}
	}
	return dir
}

func TestRenderAutoAvailableCommandFailure(t *testing.T) {
	dir := installRendererHelpers(t, "plantuml")
	t.Setenv("PATH", dir)
	t.Setenv("PLANTUML_JAR", "")
	t.Setenv("UMLGEN_RENDERER_HELPER", "1")
	for _, tc := range []struct {
		mode string
		want string
	}{
		{"failure", "Syntax error at line 3"},
		{"missing", "did not produce output file"},
		{"empty", "empty output file"},
		{"timeout", "timed out"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			t.Setenv("UMLGEN_RENDERER_HELPER_PLANTUML", tc.mode)
			path := filepath.Join(t.TempDir(), "diagram.puml")
			source := "@startuml\nclass A\n@enduml\n"
			if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
				t.Fatal(err)
			}
			cfg := Config{Type: TypeAuto, Timeout: generousTimeout}
			if tc.mode == "timeout" {
				cfg.Timeout = time.Second
			}
			_, err := Render("svg", path, cfg)
			if err == nil || !strings.Contains(err.Error(), "PlantUML renderer failed") || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected renderer failure containing %q, got: %v", tc.want, err)
			}
			if strings.Contains(err.Error(), "renderer was not found") || strings.Contains(err.Error(), "Install the plantuml command") {
				t.Fatalf("available command failure was reported as unavailable: %v", err)
			}
			switch tc.mode {
			case "failure":
				var exitErr *exec.ExitError
				if !errors.As(err, &exitErr) || exitErr.ExitCode() != 7 {
					t.Fatalf("exit status cause was lost: %v", err)
				}
			case "missing":
				if !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("missing output cause was lost: %v", err)
				}
			case "timeout":
				if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "renderer started") {
					t.Fatalf("timeout cause or stderr was lost: %v", err)
				}
			}
			data, readErr := os.ReadFile(path)
			if readErr != nil || string(data) != source {
				t.Fatalf("input was not preserved: data=%q err=%v", data, readErr)
			}
		})
	}
}

// A renderer that exits successfully while a descendant still holds its
// output pipes (slow console draining on a loaded machine) has rendered: the
// bounded drain must not turn its success into a failure.
func TestRenderAcceptsSuccessWhileOutputDrains(t *testing.T) {
	dir := installRendererHelpers(t, "plantuml")
	t.Setenv("PATH", dir)
	t.Setenv("PLANTUML_JAR", "")
	t.Setenv("UMLGEN_RENDERER_HELPER", "1")
	t.Setenv("UMLGEN_RENDERER_HELPER_PLANTUML", "lingering")
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("UMLGEN_RENDERER_HELPER_BINARY", executable)
	t.Chdir(t.TempDir())
	if err := os.WriteFile("diagram.puml", []byte("@startuml\nclass A\n@enduml\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	// The descendant outlives Render; let it finish before the test binary
	// and its directories are removed.
	t.Cleanup(func() { time.Sleep(time.Until(start.Add(holdDuration + time.Second))) })
	out, err := Render("svg", "diagram.puml", Config{Type: TypeLocal, Timeout: generousTimeout})
	if err != nil || out != "diagram.svg" {
		t.Fatalf("Render = %q, %v", out, err)
	}
	if elapsed := time.Since(start); elapsed >= holdDuration {
		t.Fatalf("Render waited %v for the descendant", elapsed)
	}
}

// holdDuration is how long the lingering helper's descendant holds the
// renderer's output pipes; long enough that a loaded machine still renders
// well within it.
const holdDuration = 8 * time.Second

// generousTimeout bounds renders that must succeed or fail on their own: the
// helpers re-run the test binary, which a loaded machine can start slowly.
const generousTimeout = 60 * time.Second

func TestRenderAutoJarFallback(t *testing.T) {
	available := installRendererHelpers(t, "plantuml", "java")
	missing := installRendererHelpers(t, "java")
	t.Setenv("UMLGEN_RENDERER_HELPER", "1")
	t.Setenv("UMLGEN_RENDERER_HELPER_PLANTUML", "failure")
	for _, local := range []string{"available", "missing"} {
		for _, jar := range []string{"success", "failure"} {
			t.Run(local+"/"+jar, func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "diagram.puml")
				if err := os.WriteFile(path, []byte("@startuml\n@enduml\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				commandDir := available
				if local == "missing" {
					commandDir = missing
				}
				t.Setenv("PATH", commandDir)
				t.Setenv("PLANTUML_JAR", filepath.Join(filepath.Dir(path), "plantuml.jar"))
				t.Setenv("UMLGEN_RENDERER_HELPER_JAVA", jar)
				out, err := Render("png", path, Config{Type: TypeAuto, Timeout: generousTimeout})
				if jar == "success" {
					if err != nil {
						t.Fatal(err)
					}
					data, readErr := os.ReadFile(out)
					if readErr != nil || string(data) != helperPNG {
						t.Fatalf("unexpected fallback output: data=%q err=%v", data, readErr)
					}
					return
				}
				if err == nil || !strings.Contains(err.Error(), "local command:") || !strings.Contains(err.Error(), "PLANTUML_JAR:") || !strings.Contains(err.Error(), "Syntax error at line 3") {
					t.Fatalf("fallback failure lost renderer diagnostics: %v", err)
				}
				var exitErr *exec.ExitError
				if !errors.As(err, &exitErr) || exitErr.ExitCode() != 7 {
					t.Fatalf("fallback exit cause was lost: %v", err)
				}
				if local == "missing" && !errors.Is(err, exec.ErrNotFound) {
					t.Fatalf("local lookup cause was lost: %v", err)
				}
				if strings.Contains(err.Error(), "Install the plantuml command") {
					t.Fatalf("fallback execution failure recommended installation: %v", err)
				}
			})
		}
	}
}

// A diagram error (exit 200) or a timeout must not be retried with the JAR: the
// diagram would fail the same way, or the deadline has already expired.
func TestRenderAutoLocalFailureSkipsJar(t *testing.T) {
	dir := installRendererHelpers(t, "plantuml", "java")
	t.Setenv("PATH", dir)
	t.Setenv("UMLGEN_RENDERER_HELPER", "1")
	t.Setenv("UMLGEN_RENDERER_HELPER_JAVA", "success")
	for _, tc := range []struct {
		mode string
		want string
	}{
		{"syntax", "Syntax Error?"},
		{"timeout", "timed out"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			work := t.TempDir()
			calls := filepath.Join(work, "calls")
			t.Setenv("UMLGEN_RENDERER_HELPER_CALLS", calls)
			t.Setenv("UMLGEN_RENDERER_HELPER_PLANTUML", tc.mode)
			path := filepath.Join(work, "diagram.puml")
			if err := os.WriteFile(path, []byte("@startuml\n@enduml\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PLANTUML_JAR", filepath.Join(work, "plantuml.jar"))
			cfg := Config{Type: TypeAuto, Timeout: generousTimeout}
			if tc.mode == "timeout" {
				cfg.Timeout = time.Second
			}
			_, err := Render("svg", path, cfg)
			if err == nil || !strings.Contains(err.Error(), "PlantUML renderer failed. local command:") || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected local failure containing %q, got: %v", tc.want, err)
			}
			if strings.Contains(err.Error(), "PLANTUML_JAR") {
				t.Fatalf("local failure was retried with the JAR: %v", err)
			}
			switch tc.mode {
			case "syntax":
				var exitErr *exec.ExitError
				if !errors.As(err, &exitErr) || exitErr.ExitCode() != 200 {
					t.Fatalf("exit status cause was lost: %v", err)
				}
				if _, statErr := os.Stat(outputPath(path, "svg")); !errors.Is(statErr, os.ErrNotExist) {
					t.Fatalf("error image was left at the output path: %v", statErr)
				}
			case "timeout":
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("timeout cause was lost: %v", err)
				}
			}
			data, readErr := os.ReadFile(calls)
			if readErr != nil || string(data) != "plantuml\n" {
				t.Fatalf("expected exactly one local render, got calls=%q err=%v", data, readErr)
			}
		})
	}
}
