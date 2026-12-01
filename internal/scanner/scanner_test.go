package scanner

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestJavaFilesRecursesAndExcludes(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{
		"src/main/User.java",
		"src/main/readme.txt",
		"src/test/UserTest.java",
		"target/Generated.java",
	} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("class X {}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	files, err := JavaFiles([]string{root}, []string{"src/test"})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || filepath.Base(files[0]) != "User.java" {
		t.Fatalf("unexpected files: %#v", files)
	}
}

func TestSourceFilesSupportsGo(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"main.go", "service_test.go", "User.java", "vendor/dependency.go"} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("package sample"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	files, err := SourceFiles([]string{root}, nil, ".go")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 {
		t.Fatalf("files = %#v", files)
	}
}

// Like the go tool, Go sources below testdata and files or directories whose
// names start with "_" or "." are skipped; Java sources there remain, and an
// explicitly selected root keeps its own name.
func TestSourceFilesSkipsGoToolIgnoredPaths(t *testing.T) {
	root := filepath.Join(t.TempDir(), "_root")
	for _, name := range []string{
		"main.go", "testdata.go", "pkg/testdata/x.go", "testdata/state/go/y.go", "_hidden/h.go",
		".cache/c.go", "pkg/_generated.go", "pkg/.swap.go", "testdata/Fixture.java", "_hidden/Hidden.java",
	} {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	files, err := SourceFiles([]string{root}, nil, ".java", ".go")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, file := range files {
		relative, err := filepath.Rel(root, file)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, filepath.ToSlash(relative))
	}
	want := []string{"_hidden/Hidden.java", "main.go", "testdata.go", "testdata/Fixture.java"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("files = %q, want %q", got, want)
	}
	scope := NewScope(root, nil)
	if !scope.ExcludedPath(filepath.FromSlash("testdata/state/go/y.go")) || scope.ExcludedDirectory("testdata") {
		t.Fatal("Git and watch scopes must apply the same Go-only skip")
	}
}

func TestSourceFilesReportsPathResolutionErrors(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows uses a different absolute-path implementation")
	}
	const helperTargetEnv = "UMLGEN_SCANNER_CWD_TARGET"
	if target := os.Getenv(helperTargetEnv); target != "" {
		t.Setenv("PWD", "")
		// Darwin can still resolve a deleted cwd. A sufficiently deep cwd
		// instead exceeds Getwd's path lookup limits while relative I/O works.
		component := strings.Repeat("d", 32)
		depth := 0
		defer func() {
			_ = os.Remove("Source.java")
			for ; depth > 0; depth-- {
				if err := os.Chdir(".."); err != nil {
					t.Error(err)
					return
				}
				if err := os.Remove(component); err != nil {
					t.Error(err)
					return
				}
			}
		}()
		var lookupErr error
		for depth < 512 {
			if err := os.Mkdir(component, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chdir(component); err != nil {
				t.Fatal(err)
			}
			depth++
			if depth%32 == 0 {
				if _, lookupErr = filepath.Abs("Source.java"); lookupErr != nil {
					break
				}
			}
		}
		if lookupErr == nil {
			t.Fatal("fixture did not reach an absolute-path lookup failure")
		}
		if err := os.WriteFile("Source.java", []byte("class Source {}"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(target); err != nil {
			t.Fatalf("relative target must remain accessible: %v", err)
		}
		files, err := SourceFiles([]string{target}, nil, ".java")
		if err == nil || errors.Unwrap(err) == nil {
			t.Fatalf("files = %#v, error = %v; want a wrapped path resolution error", files, err)
		}
		if files != nil {
			t.Fatalf("failed scan returned source paths: %#v", files)
		}
		return
	}

	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"Source.java", "."} {
		t.Run(target, func(t *testing.T) {
			cmd := exec.Command(executable, "-test.run=^TestSourceFilesReportsPathResolutionErrors$")
			cmd.Dir = t.TempDir()
			cmd.Env = append(os.Environ(), helperTargetEnv+"="+target)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("scanner helper failed: %v\n%s", err, output)
			}
		})
	}
}

func TestSourceFilesFollowsSymlinkedTargetDirectory(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	for _, name := range []string{"src/A.java", "src/generated/G.java", "src/skip/S.java", "src/target/T.java"} {
		path := filepath.FromSlash(name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("class C {}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("src", "srclink"); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	files, err := JavaFiles([]string{"srclink"}, []string{"generated", "srclink/skip"})
	if err != nil {
		t.Fatal(err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(cwd, "srclink", "A.java")}
	if !reflect.DeepEqual(files, want) {
		t.Fatalf("files = %#v, want %#v", files, want)
	}
}

// Python tool directories such as virtualenvs hold no Python inputs, but other
// languages keep their files there.
func TestSourceFilesSkipsPythonToolDirectories(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{
		"app/main.py", "app/__pycache__/x.py", ".venv/lib/site.py", "venv/bin/tool.py",
		"lib/site-packages/dep/mod.py", "venv/Venv.java", "app/stub.pyi",
	} {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	relative := func(files []string) []string {
		var got []string
		for _, file := range files {
			name, err := filepath.Rel(root, file)
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, filepath.ToSlash(name))
		}
		return got
	}
	files, err := SourceFiles([]string{root}, nil, ".py")
	if err != nil {
		t.Fatal(err)
	}
	if got := relative(files); !reflect.DeepEqual(got, []string{"app/main.py"}) {
		t.Fatalf("Python files = %q", got)
	}
	files, err = SourceFiles([]string{root}, nil, ".java", ".py")
	if err != nil {
		t.Fatal(err)
	}
	if got := relative(files); !reflect.DeepEqual(got, []string{"app/main.py", "venv/Venv.java"}) {
		t.Fatalf("mixed files = %q", got)
	}
	scope := NewScope(root, nil)
	if !scope.ExcludedPath(filepath.FromSlash("venv/bin/tool.py")) || scope.ExcludedPath(filepath.FromSlash("venv/Venv.java")) || scope.ExcludedDirectory("venv") {
		t.Fatal("Git and watch scopes must apply the same Python-only skip")
	}
}
