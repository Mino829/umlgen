package language

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Mino829/umlgen/internal/language/langspec"
)

func TestSelectDetectsGoModule(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.test/app\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	selected, err := Select("auto", []string{root}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if selected.Name() != "go" {
		t.Fatalf("language = %s, want go", selected.Name())
	}
}

func TestSelectRejectsMixedSources(t *testing.T) {
	_, err := Select("auto", []string{"."}, nil, []string{"User.java", "user.go"})
	if err == nil {
		t.Fatal("expected mixed-language error")
	}
}

func TestGoParserIgnoresTests(t *testing.T) {
	selected, err := ForName("go")
	if err != nil {
		t.Fatal(err)
	}
	if selected.MatchesPath("service_test.go") || !selected.MatchesPath("service.go") {
		t.Fatal("unexpected Go file matching")
	}
}

func TestEveryRegisteredLanguageHasParser(t *testing.T) {
	for _, spec := range langspec.All() {
		parser, err := ForName(spec.Name)
		if err != nil {
			t.Fatal(err)
		}
		if parser.Spec() != spec || parser.Name() != spec.Name || parser.DisplayName() != spec.DisplayName {
			t.Errorf("parser for %q reports %q/%q", spec.Name, parser.Name(), parser.DisplayName())
		}
	}
}

func TestDetectionMessagesFollowRegistry(t *testing.T) {
	_, err := Select("auto", []string{"."}, nil, []string{"User.java", "user.go"})
	if err == nil || err.Error() != "both Java and Go sources were found; select one with --language java or --language go" {
		t.Fatalf("two-language error = %v", err)
	}
	_, err = Select("auto", []string{t.TempDir()}, nil, nil)
	if err == nil || err.Error() != "no Java, Go, C#, or TypeScript source files found; select a source directory or set --language" {
		t.Fatalf("no-source error = %v", err)
	}
	_, err = Select("auto", []string{"."}, nil, []string{"User.java", "user.go", "User.cs", "user.ts"})
	if err == nil || err.Error() != "Java, Go, C#, and TypeScript sources were found; select one with --language java, --language go, --language csharp, or --language typescript" {
		t.Fatalf("four-language error = %v", err)
	}
	_, err = ForName("cobol")
	if err == nil || err.Error() != `unsupported language "cobol"; supported languages: auto, java, go, csharp, typescript` {
		t.Fatalf("unsupported error = %v", err)
	}
}

func TestTypeScriptSourceSelection(t *testing.T) {
	selected, err := ForName("TypeScript")
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]bool{
		"user.ts": true, "App.tsx": true, "UPPER.TS": true,
		"types.d.ts": false, "user.test.ts": false, "user.spec.ts": false, "App.test.tsx": false, "App.spec.tsx": false,
		"user.js": false, "user.mts": false,
	} {
		if got := selected.MatchesPath(path); got != want {
			t.Errorf("MatchesPath(%q) = %v, want %v", path, got, want)
		}
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "tsconfig.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if detected, err := Select("auto", []string{root}, nil, nil); err != nil || detected.Name() != "typescript" {
		t.Fatalf("tsconfig.json marker selected %v (%v)", detected, err)
	}
}

func TestCSharpProjectMarkersAndGeneratedFiles(t *testing.T) {
	for _, marker := range []string{"Shop.csproj", "Shop.sln", "Shop.slnx"} {
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, marker), []byte("<Project />\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		nested := filepath.Join(root, "src", "[literal]")
		if err := os.MkdirAll(nested, 0o755); err != nil {
			t.Fatal(err)
		}
		selected, err := Select("auto", []string{nested}, nil, nil)
		if err != nil || selected.Name() != "csharp" {
			t.Fatalf("%s: selected=%v err=%v", marker, selected, err)
		}
	}
	directory := filepath.Join(t.TempDir(), "Shop.csproj")
	if err := os.Mkdir(directory, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Select("auto", []string{filepath.Dir(directory)}, nil, nil); err == nil {
		t.Fatal("a directory named like a project file selected C#")
	}
	parser, err := ForName("CSharp")
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]bool{
		"Order.cs": true, "Order.CS": true, "Order.g.cs": false, "View.g.i.cs": false, "Form1.Designer.cs": false,
		"App.AssemblyInfo.cs": false, ".NETCoreApp,Version=v8.0.AssemblyAttributes.cs": false, "AssemblyInfo.cs": true,
	} {
		if parser.MatchesPath(path) != want {
			t.Errorf("MatchesPath(%q) = %v, want %v", path, !want, want)
		}
	}
}
