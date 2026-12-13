package gitsnapshot_test

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Mino829/umlgen/internal/scanner"
)

func TestDottedExclusionsApplyToBothPinnedSnapshots(t *testing.T) {
	root := repository(t)
	put(t, root, "src/User.java", "class User {}")
	put(t, root, "src/SuperUser.java", "class SuperUser {}")
	put(t, root, "src/.generated/Hidden.java", "class Hidden {}")
	before := commit(t, root, "before dotted excludes")
	put(t, root, "src/SuperUser.java", "class SuperUser { int changed; }")
	after := commit(t, root, "after dotted excludes")
	pair := load(t, before+".."+after, []string{"."}, []string{"User.java", ".generated"})
	wantPath := filepath.Join(root, "src", "SuperUser.java")
	if got := files(pair.Before); !reflect.DeepEqual(got, map[string]string{wantPath: "class SuperUser {}"}) {
		t.Fatalf("before snapshot includes excluded paths: %#v", got)
	}
	if got := files(pair.After); !reflect.DeepEqual(got, map[string]string{wantPath: "class SuperUser { int changed; }"}) {
		t.Fatalf("after snapshot includes excluded paths: %#v", got)
	}
	// Explicit files retain their existing precedence in immutable selection.
	explicit := load(t, before, []string{"src/User.java"}, []string{"User.java"})
	if got := files(explicit.Before); !reflect.DeepEqual(got, map[string]string{filepath.Join(root, "src", "User.java"): "class User {}"}) {
		t.Fatalf("explicit target override changed: %#v", got)
	}
}

func TestCSharpMSBuildOutputsMatchScanner(t *testing.T) {
	root := repository(t)
	const bin = "src/MyApp/bin/Generated.cs"
	const obj = "src/MyApp/obj/Generated.cs"
	reviewedAndOtherLanguages := []string{"src/MyApp/Reviewed.cs", "src/MyApp/bin/Tool.java", "src/MyApp/obj/Tool.java"}
	for _, path := range append([]string{bin, obj}, reviewedAndOtherLanguages...) {
		put(t, root, path, "")
	}
	revision := commit(t, root, "C# build outputs and reviewed sources")

	for _, test := range []struct {
		name          string
		targets, want []string
	}{
		{"directory", []string{"."}, reviewedAndOtherLanguages},
		{"explicit files", []string{bin, obj}, []string{bin, obj}},
	} {
		t.Run(test.name, func(t *testing.T) {
			want := make([]string, 0, len(test.want))
			for _, path := range test.want {
				want = append(want, filepath.Join(root, filepath.FromSlash(path)))
			}
			var snapshot []string
			for _, file := range load(t, revision, test.targets, nil).Before.Files {
				snapshot = append(snapshot, file.Path)
			}
			scanned, err := scanner.SourceFiles(test.targets, nil, ".cs", ".java")
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(snapshot, want) || !reflect.DeepEqual(scanned, want) {
				t.Errorf("Git selected %q, scanner selected %q, want %q", snapshot, scanned, want)
			}
		})
	}
}

func TestBuildOutputAndTargetSpelledExclusionsMatchScanner(t *testing.T) {
	root := repository(t)
	for _, path := range []string{
		"src/main/java/com/acme/adapter/out/Repo.java", "src/main/java/gen/Gen.java",
		"target/Root.java", "module/target/Module.java", "module/build/generated/G.java", "internal/out/out.go",
	} {
		put(t, root, path, "package p\n")
	}
	revision := commit(t, root, "build outputs")
	repo := filepath.Join(root, "src", "main", "java", "com", "acme", "adapter", "out", "Repo.java")
	for _, test := range []struct {
		target, exclude string
		want            []string
	}{
		{".", "", []string{repo, filepath.Join(root, "src", "main", "java", "gen", "Gen.java")}},
		{filepath.Join("src", "main", "java"), filepath.Join("src", "main", "java", "gen"), []string{repo}},
	} {
		var excludes []string
		if test.exclude != "" {
			excludes = []string{test.exclude}
		}
		var got []string
		for _, file := range load(t, revision, []string{test.target}, excludes).Before.Files {
			got = append(got, file.Path)
		}
		scanned, err := scanner.SourceFiles([]string{test.target}, excludes, ".java", ".go")
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, test.want) || !reflect.DeepEqual(scanned, test.want) {
			t.Errorf("target %s: Git selected %q, scanner %q, want %q", test.target, got, scanned, test.want)
		}
	}
}
