package scanner

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestSourceFilesExcludesLiteralDottedComponents(t *testing.T) {
	root := t.TempDir()
	for _, path := range []string{
		"src/User.java", "src/SuperUser.java", "src/User.java.bak.java",
		"src/.generated/Hidden.java", "src/.generated-copy/Keep.java",
		"src/generated.v1/Nested.java", "src/generated.v10/Keep.java",
	} {
		path = filepath.Join(root, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("class C {}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	files, err := SourceFiles([]string{root}, []string{"User.java", ".generated", "src/generated.v1"}, ".java")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, path := range files {
		relative, err := filepath.Rel(root, path)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, filepath.ToSlash(relative))
	}
	want := []string{"src/.generated-copy/Keep.java", "src/SuperUser.java", "src/User.java.bak.java", "src/generated.v10/Keep.java"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("selected paths = %q, want %q", got, want)
	}
	// Explicit source targets retain the scanner's existing precedence.
	explicit := filepath.Join(root, "src", "User.java")
	selected, err := SourceFiles([]string{explicit}, []string{"User.java"}, ".java")
	if err != nil || !reflect.DeepEqual(selected, []string{explicit}) {
		t.Fatalf("explicit source target changed precedence: paths=%q err=%v", selected, err)
	}
}

// scopeFixture returns a resolved temporary directory outside any Git worktree.
func scopeFixture(t *testing.T, dirs ...string) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range dirs {
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(dir)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestScopeMatchesPatternsBelowTargetRoot(t *testing.T) {
	fixture := scopeFixture(t, "work/target/proj")
	for _, test := range []struct {
		cwd, path, exclude string
		want               bool
	}{
		{"work/target/proj", "src/generated.v1/A.java", "src/generated.v1", true},
		{"work/target/proj", "src/generated.v10/A.java", "src/generated.v1", false},
		{"work/target/proj", "User.java", "User.java", true},
		{"work/target/proj", "src/SuperUser.java", "User.java", false},
		{"work/target/proj", "src/User.java.bak", "User.java", false},
		{"work/target/proj", "src/com.example/A.java", "com.example", true},
		{"work/target/proj", "src/com.example.extra/A.java", "com.example", false},
		{"work/target/proj", "gen/A.java", "./gen", true},
		{"work/target/proj", "gen/A.java", "gen/", true},
		{"work/target/proj", "src/gen/A.java", "./src/gen/", true},
		{"work/target/proj", "src/A.java", ".", false},
		// Ancestors of the target root never match.
		{"work/target/proj", "src/A.java", "target", false},
		{"work", "src/A.java", "target", false},
		{"work", "src/A.java", "target/proj", false},
		// Patterns may start with the target as spelled from the working directory.
		{"work", "src/A.java", "target/proj/src", true},
		{"work", "src/A.java", "proj/src/A.java", true},
		{"work", "srcx/A.java", "proj/src", false},
		// Components above the working directory never match.
		{"work/target", "src/A.java", "target/proj/src", false},
	} {
		t.Chdir(filepath.Join(fixture, filepath.FromSlash(test.cwd)))
		scope := NewScope(filepath.Join(fixture, "work", "target", "proj"), []string{filepath.FromSlash(test.exclude)})
		if got := scope.ExcludedPath(filepath.FromSlash(test.path)); got != test.want {
			t.Errorf("cwd %s: ExcludedPath(%q, %q) = %v, want %v", test.cwd, test.path, test.exclude, got, test.want)
		}
	}
}

func TestScopeMatchesAbsolutePatternsByLocation(t *testing.T) {
	root := scopeFixture(t)
	output := filepath.Join(root, "docs", "diagram.puml")
	scope := NewScope(root, []string{output + string(filepath.Separator)})
	for _, test := range []struct {
		path string
		want bool
	}{
		{"docs/diagram.puml", true},
		{"docs/diagram.puml/A.java", true},
		{"docs/diagram.pumlx", false},
		{"other/docs/diagram.puml", false},
	} {
		if got := scope.ExcludedPath(filepath.FromSlash(test.path)); got != test.want {
			t.Errorf("ExcludedPath(%q, %q) = %v, want %v", test.path, output, got, test.want)
		}
	}
}

func TestScopeKeepsBuildOutputNamesInsideSrc(t *testing.T) {
	fixture := scopeFixture(t, "proj/src/main/java", "checkouts/src/repo/.git", "elsewhere")
	for _, test := range []struct {
		cwd, root, path string
		want            bool
	}{
		{"", "proj", "target", true},
		{"", "proj", "build", true},
		{"", "proj", "out", true},
		{"", "proj", "module-a/target", true},
		{"", "proj", "module/build", true},
		{"", "proj", "internal/out", true}, // Go packages have no src ancestor
		{"", "proj", "src/main/java/com/acme/adapter/out", false},
		{"", "proj", ".git", true},
		{"", "proj", "web/node_modules", true},
		{"", "proj", "src/vendor", true},
		// src above the target root counts, spelled from the working directory.
		{"proj", "proj/src/main/java", "com/acme/adapter/out", false},
		// ...but only below the repository root when inside a Git worktree.
		{"", "checkouts/src/repo", "target", true},
		{"", "checkouts/src/repo", "src/main/java/out", false},
		// Outside the working directory and any repository, the absolute path decides.
		{"elsewhere", "proj/src/main/java", "com/acme/adapter/out", false},
	} {
		t.Chdir(filepath.Join(fixture, filepath.FromSlash(test.cwd)))
		scope := NewScope(filepath.Join(fixture, filepath.FromSlash(test.root)), nil)
		if got := scope.ExcludedDirectory(filepath.FromSlash(test.path)); got != test.want {
			t.Errorf("root %s: ExcludedDirectory(%q) = %v, want %v", test.root, test.path, got, test.want)
		}
	}
}

func TestSourceFilesMatchesExcludesBelowTargetRoot(t *testing.T) {
	// The project lives below a directory named like an excluded build output.
	project := filepath.Join(scopeFixture(t), "target", "proj")
	for _, path := range []string{
		"src/com/acme/adapter/out/Repo.java", "src/com/acme/domain/User.java", "src/generated/Gen.java",
		"target/Generated.java", "build/Built.java", "out/Compiled.java", "module/target/Module.java",
		"gen/Generated.java", "web/node_modules/dep/Dep.java",
	} {
		path = filepath.Join(project, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("class C {}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(project)
	for _, test := range []struct {
		target   string
		excludes []string
		want     []string
	}{
		{".", nil, []string{"gen/Generated.java", "src/com/acme/adapter/out/Repo.java", "src/com/acme/domain/User.java", "src/generated/Gen.java"}},
		{".", []string{"target", filepath.FromSlash("./gen/"), "generated"}, []string{"src/com/acme/adapter/out/Repo.java", "src/com/acme/domain/User.java"}},
		{"src", []string{filepath.FromSlash("src/generated")}, []string{"src/com/acme/adapter/out/Repo.java", "src/com/acme/domain/User.java"}},
	} {
		files, err := SourceFiles([]string{test.target}, test.excludes, ".java")
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, path := range files {
			relative, err := filepath.Rel(project, path)
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, filepath.ToSlash(relative))
		}
		if !reflect.DeepEqual(got, test.want) {
			t.Errorf("target %s excludes %q selected %q, want %q", test.target, test.excludes, got, test.want)
		}
	}
}
