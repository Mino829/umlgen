package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// smokeBinaryEnv makes the test executable act as umlgen, so the E2E smoke
// script runs the real CLI without a separate go build.
const smokeBinaryEnv = "UMLGEN_E2E_SMOKE_BINARY"

func TestMain(m *testing.M) {
	if os.Getenv(smokeBinaryEnv) == "1" {
		main()
	}
	os.Exit(m.Run())
}

// TestE2ESmokeScript is the acceptance run: all 58 combinations of the matrix
// must execute and pass, so it needs the JDK that Java semantic diagrams use.
func TestE2ESmokeScript(t *testing.T) {
	if jdk17Bin() == "" {
		t.Skip("the full E2E smoke matrix requires an installed JDK >=17")
	}
	out, err := runSmoke(t)
	if err != nil {
		t.Fatalf("e2e-smoke.py failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "E2E smoke OK: all 58 combinations passed") || strings.Contains(out, "| FAIL") || strings.Contains(out, "| SKIP") {
		t.Fatalf("unexpected e2e-smoke.py output:\n%s", out)
	}
	t.Log(out)
}

// TestE2ESmokeScriptPartialWithoutJDK is the developer run on hosts without a
// JDK 17+: the Java semantic diagrams are skipped and reported as such.
func TestE2ESmokeScriptPartialWithoutJDK(t *testing.T) {
	if jdk17Bin() != "" {
		t.Skip("TestE2ESmokeScript runs the full matrix with the installed JDK")
	}
	out, err := runSmoke(t, "--skip-jdk")
	if err != nil {
		t.Fatalf("e2e-smoke.py failed: %v\n%s", err, out)
	}
	if strings.Contains(out, "| FAIL") || strings.Count(out, "| SKIP ") != 3 ||
		!strings.Contains(out, "E2E smoke PARTIAL: 55 combinations passed, 3 skipped") {
		t.Fatalf("unexpected e2e-smoke.py output:\n%s", out)
	}
	t.Log(out)
}

func TestE2ESmokeScriptFailsWhenReadmeDrifts(t *testing.T) {
	// C# sequence is implemented; a table claiming otherwise must fail.
	out, err := runSmokeWithDriftedReadme(t,
		"| `sequence` | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ | — |",
		"| `sequence` | ✓ | ✓ | — | ✓ | ✓ | ✓ | — |")
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 1 {
		t.Fatalf("err = %v, want exit 1\n%s", err, out)
	}
	if !regexp.MustCompile(`\| sequence\s+\| csharp\s+\| exit 2\s+\| FAIL `).MatchString(out) {
		t.Fatalf("drifted C# sequence did not fail:\n%s", out)
	}
	if strings.Count(out, "| FAIL ") != 1 {
		t.Fatalf("want only the drifted combination to fail:\n%s", out)
	}
}

func TestE2ESmokeScriptFailsWhenUnsupportedErrorHasExtraSuffix(t *testing.T) {
	// Go activity is implemented, so the CLI reports "supported languages: java
	// and go"; README then documents only "supported languages: java", a prefix
	// of the actual diagnostic, which must not pass for C# activity.
	out, err := runSmokeWithDriftedReadme(t,
		"| `activity` | ✓ | ✓ | — | — | — | — | — |",
		"| `activity` | ✓ | — | — | — | — | — | — |")
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 1 {
		t.Fatalf("err = %v, want exit 1\n%s", err, out)
	}
	if !regexp.MustCompile(`\| activity\s+\| csharp\s+\| exit 2\s+\| FAIL `).MatchString(out) ||
		!strings.Contains(out, "expected 'Error: activity diagrams do not support C# sources; supported languages: java'") {
		t.Fatalf("C# activity with an extra diagnostic suffix did not fail:\n%s", out)
	}
	if strings.Count(out, "| FAIL ") != 1 {
		t.Fatalf("want only the drifted combination to fail:\n%s", out)
	}
}

// TestE2ESmokeScriptIgnoresInheritedGitEnvironment runs the smoke as a Git
// hook would: GIT_DIR, GIT_WORK_TREE, GIT_INDEX_FILE and a hooks path point at
// the caller's repository, which must stay untouched.
func TestE2ESmokeScriptIgnoresInheritedGitEnvironment(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	caller := t.TempDir()
	if err := os.WriteFile(filepath.Join(caller, "kept.txt"), []byte("kept\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	callerGit(t, caller, "init", "--quiet")
	callerGit(t, caller, "add", "--all")
	callerGit(t, caller, "commit", "--quiet", "-m", "caller")
	hooks := t.TempDir()
	ran := filepath.Join(t.TempDir(), "hook-ran")
	if err := os.WriteFile(filepath.Join(hooks, "pre-commit"), []byte("#!/bin/sh\ntouch '"+ran+"'\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := runSmokeWithEnv(t, []string{
		"GIT_DIR=" + filepath.Join(caller, ".git"),
		"GIT_WORK_TREE=" + caller,
		"GIT_INDEX_FILE=" + filepath.Join(caller, ".git", "index"),
		"GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=core.hooksPath",
		"GIT_CONFIG_VALUE_0=" + hooks,
	}, "--language", "go")
	if err != nil || strings.Contains(out, "| FAIL") {
		t.Fatalf("e2e-smoke.py failed: %v\n%s", err, out)
	}
	if count := callerGit(t, caller, "rev-list", "--count", "HEAD"); count != "1" {
		t.Fatalf("caller repository has %s commits, want 1", count)
	}
	if status := callerGit(t, caller, "status", "--porcelain", "--untracked-files=all"); status != "" {
		t.Fatalf("caller repository changed:\n%s", status)
	}
	if _, err := os.Stat(ran); !os.IsNotExist(err) {
		t.Fatalf("inherited pre-commit hook ran (stat err = %v)", err)
	}
}

// TestE2ESmokeScriptIgnoresCheckoutConfiguration runs the smoke from a
// checkout whose .umlgen.yaml requests SVG: a run without --render must not
// start PlantUML.
func TestE2ESmokeScriptIgnoresCheckoutConfiguration(t *testing.T) {
	checkout := t.TempDir()
	for _, dir := range []string{"testdata/go/compatibility", "testdata/package/go", "testdata/component/go",
		"testdata/sequence/go", "testdata/activity/go", "testdata/state/go"} {
		if err := os.CopyFS(filepath.Join(checkout, dir), os.DirFS(filepath.Join("..", "..", dir))); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []string{"README.md", "scripts/e2e-smoke.py"} {
		data, err := os.ReadFile(filepath.Join("..", "..", file))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(filepath.Join(checkout, file)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(checkout, file), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(checkout, ".umlgen.yaml"), []byte("output:\n  format: svg\nrenderer:\n  type: local\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	ran := filepath.Join(t.TempDir(), "plantuml-ran")
	if err := os.WriteFile(filepath.Join(bin, "plantuml"), []byte("#!/bin/sh\ntouch '"+ran+"'\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := runSmokeScript(t, filepath.Join(checkout, "scripts", "e2e-smoke.py"),
		[]string{"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH")}, "--language", "go")
	if err != nil || strings.Contains(out, "| FAIL") || !strings.Contains(out, "E2E smoke OK: all 8 combinations passed") {
		t.Fatalf("e2e-smoke.py failed: %v\n%s", err, out)
	}
	if _, err := os.Stat(ran); !os.IsNotExist(err) {
		t.Fatalf("checkout configuration started PlantUML without --render (stat err = %v)", err)
	}
}

func TestE2ESmokeScriptRejectsTruncatedImages(t *testing.T) {
	out, err := runSmoke(t, "--binary", fakeUmlgen(t, "truncated"), "--language", "go", "--render")
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 1 {
		t.Fatalf("err = %v, want exit 1\n%s", err, out)
	}
	if strings.Count(out, "| FAIL ") != 9 || strings.Count(out, "is not a complete SVG document") != 8 ||
		strings.Count(out, "is not a complete PNG image: truncated after 2 chunks") != 1 {
		t.Fatalf("truncated SVG and PNG images did not fail every rendered combination:\n%s", out)
	}

	out, err = runSmoke(t, "--binary", fakeUmlgen(t, "valid"), "--language", "go", "--render")
	if err != nil || !strings.Contains(out, "E2E smoke OK: all 9 combinations passed") {
		t.Fatalf("complete SVG and PNG images did not pass: %v\n%s", err, out)
	}
}

func TestE2ESmokeScriptReportsMalformedPlantUMLAsRowFailure(t *testing.T) {
	out, err := runSmoke(t, "--binary", fakeUmlgen(t, "invalid-utf8"), "--language", "go")
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 1 {
		t.Fatalf("err = %v, want exit 1\n%s", err, out)
	}
	if !strings.Contains(out, "| Diagram ") || strings.Count(out, "| FAIL ") != 8 ||
		strings.Count(out, "is not valid UTF-8") != 8 || !strings.Contains(out, "8 of 8 executed combinations failed") {
		t.Fatalf("invalid UTF-8 output did not fail each row of a complete table:\n%s", out)
	}
}

// fakeUmlgen writes a stand-in for umlgen that writes a .puml the smoke
// accepts, prints every --explain heading and, for --format, writes a complete
// ("valid") or "truncated" image; "invalid-utf8" writes a .puml that is not UTF-8.
func fakeUmlgen(t *testing.T, mode string) string {
	t.Helper()
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not installed")
	}
	script, err := filepath.Abs(filepath.Join("..", "..", "scripts", "e2e-smoke.py"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "umlgen")
	source := fmt.Sprintf(`#!%s
import importlib.util, pathlib, struct, sys, zlib
spec = importlib.util.spec_from_file_location("smoke", %q)
smoke = importlib.util.module_from_spec(spec)
spec.loader.exec_module(smoke)
mode, args = %q, sys.argv[1:]
out = pathlib.Path(args[args.index("--output") + 1])
if mode == "invalid-utf8":
    out.write_bytes(b"@startuml\n\xff\n@enduml\n")
    sys.exit(0)
out.write_text("@startuml\n" + smoke.MARKER + "\nclass AddedType #palegreen\n@enduml\n", encoding="utf-8")
print("\n".join(sorted(set(smoke.EXPLANATIONS.values()))))
fmt = args[args.index("--format") + 1] if "--format" in args else None
def chunk(kind, data):
    return struct.pack(">I", len(data)) + kind + data + struct.pack(">I", zlib.crc32(kind + data))
if fmt == "svg":
    svg = b'<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"><g><rect/></g></svg>'
    out.with_suffix(".svg").write_bytes(svg if mode == "valid" else svg[:-6])
elif fmt == "png":
    png = (smoke.PNG_SIGNATURE + chunk(b"IHDR", struct.pack(">IIBBBBB", 1, 1, 8, 0, 0, 0, 0))
           + chunk(b"IDAT", zlib.compress(b"\x00\x00")) + chunk(b"IEND", b""))
    out.with_suffix(".png").write_bytes(png if mode == "valid" else png[:-12])
`, python, script, mode)
	if err := os.WriteFile(path, []byte(source), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// callerGit runs git in dir without any Git environment of the test process.
func callerGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "init.templateDir=", "-c", "user.name=Caller",
		"-c", "user.email=caller@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	for _, item := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(item), "GIT_") {
			cmd.Env = append(cmd.Env, item)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// runSmokeWithDriftedReadme runs the C# smoke against README.md with row
// replaced by drifted.
func runSmokeWithDriftedReadme(t *testing.T, row, drifted string) (string, error) {
	t.Helper()
	readme, err := os.ReadFile(filepath.Join("..", "..", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(readme), row) {
		t.Fatalf("README.md lacks the support table row %q", row)
	}
	path := filepath.Join(t.TempDir(), "README.md")
	if err := os.WriteFile(path, []byte(strings.Replace(string(readme), row, drifted, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	return runSmoke(t, "--readme", path, "--language", "csharp")
}

func runSmoke(t *testing.T, args ...string) (string, error) {
	t.Helper()
	return runSmokeWithEnv(t, nil, args...)
}

// runSmokeWithEnv runs scripts/e2e-smoke.py with the located JDK first on PATH
// and extra appended to the environment.
func runSmokeWithEnv(t *testing.T, extra []string, args ...string) (string, error) {
	t.Helper()
	return runSmokeScript(t, filepath.Join("..", "..", "scripts", "e2e-smoke.py"), extra, args...)
}

// runSmokeScript runs the smoke script at script like runSmokeWithEnv.
func runSmokeScript(t *testing.T, script string, extra []string, args ...string) (string, error) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the E2E smoke runs on POSIX CI runners")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not installed")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := []string{script, "--binary", binary, "--work-dir", t.TempDir()}
	cmd := exec.Command(python, append(command, args...)...)
	cmd.Env = append(os.Environ(), smokeBinaryEnv+"=1")
	if bin := jdk17Bin(); bin != "" {
		cmd.Env = append(cmd.Env, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	cmd.Env = append(cmd.Env, extra...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// jdk17Bin returns the bin directory of a JDK >=17 that Java sequence, activity
// and state analysis can run, or "". Besides JAVA_HOME and PATH it looks where
// macOS and Homebrew (keg-only, so not on PATH) and Linux packages install JDKs.
var jdk17Bin = sync.OnceValue(func() string {
	var candidates []string
	if home := os.Getenv("JAVA_HOME"); home != "" {
		candidates = append(candidates, filepath.Join(home, "bin"))
	}
	if javac, err := exec.LookPath("javac"); err == nil {
		candidates = append(candidates, filepath.Dir(javac))
	}
	if out, err := exec.Command("/usr/libexec/java_home", "-v", "17+").Output(); err == nil {
		candidates = append(candidates, filepath.Join(strings.TrimSpace(string(out)), "bin"))
	}
	for _, pattern := range []string{"/opt/homebrew/opt/openjdk*/bin", "/usr/local/opt/openjdk*/bin", "/usr/lib/jvm/*/bin"} {
		matches, _ := filepath.Glob(pattern)
		candidates = append(candidates, matches...)
	}
	for _, bin := range candidates {
		if isJDK17(bin) {
			return bin
		}
	}
	return ""
})

func isJDK17(bin string) bool {
	if _, err := os.Stat(filepath.Join(bin, "java")); err != nil {
		return false
	}
	out, err := exec.Command(filepath.Join(bin, "javac"), "-version").CombinedOutput()
	if err != nil {
		return false
	}
	match := regexp.MustCompile(`javac (\d+)`).FindSubmatch(out)
	if match == nil {
		return false
	}
	major, _ := strconv.Atoi(string(match[1]))
	return major >= 17
}
