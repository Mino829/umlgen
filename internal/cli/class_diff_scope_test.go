package cli

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Mino829/umlgen/internal/gitdiff"
)

func TestClassDiffScopesDeletedSourcesAndAutoLanguage(t *testing.T) {
	for _, language := range []string{"java", "go"} {
		t.Run(language, func(t *testing.T) {
			root := packageDiffRepo(t, language)
			var extension, live, deleted, outside string
			if language == "java" {
				extension = ".java"
				live = "package review; class Context {}\n"
				deleted = "package review; class Removed { Context historical; }\n"
				outside = "outside/other.go"
			} else {
				extension = ".go"
				live = "package review\ntype Context struct{}\n"
				deleted = "package review\ntype Removed struct { Historical Context }\n"
				outside = "outside/Other.java"
			}
			file := func(dir, name string) string { return dir + "/" + name + extension }
			wanted := file("watched", "Removed")
			gone := file("gone", "EntirelyDeleted")
			ignored := file("watched/ignored", "Ignored")
			generated := file("watched/vendor", "Generated")
			neighbor := file("watched-extra", "Neighbor")
			for name, content := range map[string]string{
				file("watched", "Context"): live, wanted: deleted,
				gone:      strings.ReplaceAll(deleted, "Removed", "EntirelyDeleted"),
				ignored:   strings.ReplaceAll(deleted, "Removed", "Ignored"),
				generated: strings.ReplaceAll(deleted, "Removed", "Generated"),
				neighbor:  strings.ReplaceAll(deleted, "Removed", "Neighbor"),
				outside:   "",
			} {
				packageCLIWrite(t, filepath.Join(root, name), content)
			}
			base := packageDiffCommit(t, root, "before deletion")
			runGit(t, root, "rm", "--", wanted, gone, ignored, generated, neighbor, outside)
			head := packageDiffCommit(t, root, "after deletion")
			packageCLIWrite(t, filepath.Join(root, "outside", "new"+filepath.Ext(outside)), "")
			output := filepath.Join(t.TempDir(), "change.puml")
			run := func(target string) (int, error, string) {
				var stdout, stderr bytes.Buffer
				code, err := Run([]string{"diff", base + ".." + head, target, "--exclude", "ignored", "--explain", "--quiet", "-o", output}, &stdout, &stderr)
				return code, err, stdout.String() + stderr.String()
			}
			code, err, explanation := run("watched")
			if code != exitOK || err != nil {
				t.Fatalf("selected scope: %d %v\n%s", code, err, explanation)
			}
			diagram := packageCLIRead(t, output)
			for _, want := range []string{`"Removed"`, `"Context"`, "#lightcoral"} {
				if !strings.Contains(diagram, want) {
					t.Errorf("diagram missing %q:\n%s", want, diagram)
				}
			}
			for _, want := range []string{"Git base", "Context"} {
				if !strings.Contains(explanation, want) {
					t.Errorf("explanation missing %q:\n%s", want, explanation)
				}
			}
			for _, unwanted := range []string{"EntirelyDeleted", "Ignored", "Generated", "Neighbor", "other.go", "Other.java"} {
				if strings.Contains(diagram, unwanted) || strings.Contains(explanation, unwanted) {
					t.Errorf("out-of-scope %q leaked:\n%s\n%s", unwanted, diagram, explanation)
				}
			}
			for _, target := range []string{"gone", gone} {
				code, err, explanation := run(target)
				if code != exitOK || err != nil {
					t.Fatalf("deleted target %q: %d %v\n%s", target, code, err, explanation)
				}
				if got := packageCLIRead(t, output); !strings.Contains(got, `"EntirelyDeleted"`) || !strings.Contains(got, "#lightcoral") || strings.Contains(got, `"Removed"`) {
					t.Errorf("deleted target %q:\n%s", target, got)
				}
			}
			before := packageCLIRead(t, output)
			if code, err, _ := run("missing"); code != exitError || err == nil || !strings.Contains(err.Error(), "target does not exist") || packageCLIRead(t, output) != before {
				t.Errorf("unknown target did not fail and preserve prior output: %d %v", code, err)
			}
		})
	}
}

func TestClassDiffScopesRenames(t *testing.T) {
	for _, language := range []string{"java", "go"} {
		t.Run(language, func(t *testing.T) {
			root := packageDiffRepo(t, language)
			ext := "." + strings.ToUpper(language)
			source := func(name string) string {
				if language == "java" {
					return "package review; class " + name + " { int historical; }\n"
				}
				return "package review\ntype " + name + " struct { Historical int }\n"
			}
			type move struct{ name, from, to string }
			moves := []move{
				{"MovedOut", "watched/MovedOut", "outside/MovedOut"},
				{"MovedIn", "outside/MovedIn", "watched/MovedIn"},
				{"MovedInside", "watched/OldPath", "watched/NewPath"},
				{"IgnoredDestination", "watched/IgnoredDestination", "watched/ignored/IgnoredDestination"},
				{"IgnoredSource", "watched/ignored/IgnoredSource", "watched/IgnoredSource"},
				{"MovedOutside", "outside/OtherOld", "outside/OtherNew"},
			}
			for _, m := range moves {
				packageCLIWrite(t, filepath.Join(root, m.from+ext), source(m.name))
			}
			base := packageDiffCommit(t, root, "before rename")
			for _, m := range moves {
				runGit(t, root, "mv", "--", m.from+ext, m.to+ext)
			}
			head := packageDiffCommit(t, root, "after rename")
			packageCLIWrite(t, filepath.Join(root, moves[0].to+ext), source("DirtyOutside"))
			output := filepath.Join(t.TempDir(), "change.puml")
			render := func(target string) string {
				t.Helper()
				var stdout, stderr bytes.Buffer
				code, err := Run([]string{"diff", base + ".." + head, target, "--exclude", "ignored", "--no-cache", "--quiet", "-o", output}, &stdout, &stderr)
				if code != exitOK || err != nil {
					t.Fatalf("diff %q: %d %v\n%s\n%s", target, code, err, &stdout, &stderr)
				}
				return packageCLIRead(t, output)
			}
			checkColor := func(diagram, name, color string) {
				t.Helper()
				found := 0
				for line := range strings.SplitSeq(diagram, "\n") {
					if strings.Contains(line, `"`+name+`" as `) {
						found++
						if !strings.Contains(line, color) {
							t.Errorf("%s: expected %s in %q", name, color, line)
						}
					}
				}
				if found != 1 {
					t.Errorf("expected one declaration of %s, got %d:\n%s", name, found, diagram)
				}
			}
			diagram := render("watched")
			checkColor(diagram, "MovedOut", "#lightcoral")
			checkColor(diagram, "MovedIn", "#palegreen")
			checkColor(diagram, "MovedInside", "#lightyellow")
			checkColor(diagram, "IgnoredDestination", "#lightcoral")
			checkColor(diagram, "IgnoredSource", "#palegreen")
			if strings.Contains(diagram, "MovedOutside") || strings.Contains(diagram, "DirtyOutside") {
				t.Fatalf("out-of-scope sources in diagram:\n%s", diagram)
			}
			diagram = render(moves[0].from + ext)
			checkColor(diagram, "MovedOut", "#lightcoral")
			if !strings.Contains(strings.ToLower(diagram), "historical") {
				t.Errorf("base declaration missing for moved file:\n%s", diagram)
			}
		})
	}
}

func TestClassDiffReconcilesMovedDeclarations(t *testing.T) {
	// Pad sources so Git's similarity check pairs the renamed files.
	padding := func(language string) string {
		var b strings.Builder
		for i := range 12 {
			if language == "java" {
				fmt.Fprintf(&b, "    int helper%d() { return %d; }\n", i, i)
			} else {
				fmt.Fprintf(&b, "func helper%d() int { return %d }\n", i, i)
			}
		}
		return b.String()
	}
	type step struct {
		write  map[string]string
		move   [2]string
		remove string
	}
	tests := []struct {
		name, language string
		before         map[string]string
		after          step
		renamed        bool
		want           map[string]string
		absent         []string
	}{
		{
			name: "go type moved between files", language: "go",
			before: map[string]string{"review/a.go": "package review\n\ntype Server struct{ Old int }\n"},
			after: step{remove: "review/a.go", write: map[string]string{
				"review/b.go": "package review\n\ntype Server struct {\n\tNew  string\n\tPort int\n}\n\nfunc (s *Server) Start() error { return nil }\n",
			}},
			want:   map[string]string{"Server": "#lightyellow"},
			absent: []string{"Old"},
		},
		{
			name: "go rename drops type", language: "go",
			before: map[string]string{"review/a.go": "package review\n\ntype Keep struct{ Kept int }\n\ntype Gone struct{ Lost int }\n\n" + padding("go")},
			after: step{move: [2]string{"review/a.go", "review/b.go"}, write: map[string]string{
				"review/b.go": "package review\n\ntype Keep struct{ Kept int }\n\ntype Fresh struct{ Born int }\n\n" + padding("go"),
			}},
			renamed: true,
			want:    map[string]string{"Keep": "#lightyellow", "Gone": "#lightcoral", "Fresh": "#palegreen"},
		},
		{
			name: "java move changes package", language: "java",
			before: map[string]string{"src/a/Foo.java": "package a;\n\nclass Foo {\n" + padding("java") + "}\n"},
			after: step{move: [2]string{"src/a/Foo.java", "src/b/Foo.java"}, write: map[string]string{
				"src/b/Foo.java": "package b;\n\nclass Foo {\n" + padding("java") + "}\n",
			}},
			renamed: true,
			want:    map[string]string{"a.Foo": "#lightcoral", "b.Foo": "#palegreen"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := packageDiffRepo(t, tt.language)
			for name, content := range tt.before {
				packageCLIWrite(t, filepath.Join(root, name), content)
			}
			base := packageDiffCommit(t, root, "before move")
			if tt.after.move[0] != "" {
				packageCLIWrite(t, filepath.Join(root, tt.after.move[1]), "")
				runGit(t, root, "mv", "-f", "--", tt.after.move[0], tt.after.move[1])
			}
			if tt.after.remove != "" {
				runGit(t, root, "rm", "--", tt.after.remove)
			}
			for name, content := range tt.after.write {
				packageCLIWrite(t, filepath.Join(root, name), content)
			}
			head := packageDiffCommit(t, root, "after move")
			selection, err := gitdiff.AnalyzeCommits(root, base+".."+head, base, head)
			if err != nil {
				t.Fatal(err)
			}
			if renamed := len(selection.RenamedFrom) != 0; renamed != tt.renamed {
				t.Fatalf("Git rename detected = %v; want %v (%v)", renamed, tt.renamed, selection.RenamedFrom)
			}
			output := filepath.Join(t.TempDir(), "change.puml")
			var stdout, stderr bytes.Buffer
			code, err := Run([]string{"diff", base + ".." + head, "--no-cache", "--quiet", "-o", output}, &stdout, &stderr)
			if code != exitOK || err != nil {
				t.Fatalf("diff: %d %v\n%s\n%s", code, err, &stdout, &stderr)
			}
			diagram := packageCLIRead(t, output)
			for name, color := range tt.want {
				pkg, simple, qualified := strings.Cut(name, ".")
				if !qualified {
					simple = pkg
				}
				var matches []string
				for line := range strings.SplitSeq(diagram, "\n") {
					if strings.Contains(line, `"`+simple+`" as `) && (!qualified || strings.Contains(line, " as T_"+pkg+"_"+simple+" ")) {
						matches = append(matches, line)
					}
				}
				if len(matches) != 1 || !strings.Contains(matches[0], color) {
					t.Errorf("%s: want one declaration colored %s, got %q:\n%s", name, color, matches, diagram)
				}
			}
			for _, unwanted := range tt.absent {
				if strings.Contains(diagram, unwanted) {
					t.Errorf("stale member %q in diagram:\n%s", unwanted, diagram)
				}
			}
		})
	}
}

func TestClassDiffFocusKeepsDeclarationsSharingQualifiedName(t *testing.T) {
	root := packageDiffRepo(t, "java")
	for name, content := range map[string]string{
		"m1/com/x/Foo.java":       "package com.x;\nimport com.y.Alpha;\npublic class Foo { Alpha a; }\n",
		"m1/com/y/Alpha.java":     "package com.y;\npublic class Alpha {}\n",
		"m1/com/y/Beta.java":      "package com.y;\npublic class Beta {}\n",
		"m1/com/y/Unrelated.java": "package com.y;\npublic class Unrelated {}\n",
	} {
		packageCLIWrite(t, filepath.Join(root, name), content)
	}
	base := packageDiffCommit(t, root, "before copy")
	packageCLIWrite(t, filepath.Join(root, "m2/com/x/Foo.java"), "package com.x;\nimport com.y.Beta;\npublic class Foo { Beta b; }\n")
	head := packageDiffCommit(t, root, "add second Foo")

	requireBothFoo := func(t *testing.T, args ...string) {
		t.Helper()
		output := filepath.Join(t.TempDir(), "out.puml")
		packageCLISuccess(t, append(args, "--no-cache", "--quiet", "-o", output)...)
		diagram := packageCLIRead(t, output)
		for _, want := range []string{
			`class "Foo" as T_com_x_Foo {`, `class "Foo" as T_com_x_Foo_2 `,
			`T_com_x_Foo --> "1" T_com_y_Alpha`, `T_com_x_Foo_2 --> "1" T_com_y_Beta`,
		} {
			if !strings.Contains(diagram, want) {
				t.Fatalf("%q: want both com.x.Foo declarations with their own edges, missing %q:\n%s", args, want, diagram)
			}
		}
		if strings.Contains(diagram, "Unrelated") {
			t.Fatalf("%q: focus leaked an unrelated type:\n%s", args, diagram)
		}
	}
	requireBothFoo(t, "diff", base+".."+head)
	requireBothFoo(t, "class", "--focus", "com.x.Foo", ".")
	requireBothFoo(t, "class", "--focus", "Foo", ".")

	if _, err := exec.LookPath("plantuml"); err != nil {
		t.Skip("real PlantUML command is not installed")
	}
	svg := filepath.Join(t.TempDir(), "out.svg")
	packageCLISuccess(t, "diff", base+".."+head, "--format", "svg", "--renderer", "local", "--no-cache", "--quiet", "-o", svg)
	labels := readSVGLabels(t, svg)
	boxes := 0
	for _, label := range labels {
		if label == "Foo" {
			boxes++
		}
	}
	if boxes != 2 {
		t.Fatalf("PlantUML drew %d Foo boxes, want 2; labels: %q", boxes, labels)
	}
}

func TestDiffFollowsGitSpellingOnCaseInsensitiveCheckouts(t *testing.T) {
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root, variant := filepath.Join(parent, "Repo"), filepath.Join(parent, "repo")
	packageCLIWrite(t, filepath.Join(root, "src", "review", "A.java"), "package review; class A {}\n")
	if _, err := os.Stat(variant); err != nil {
		t.Skip("filesystem is case-sensitive")
	}
	runGit(t, root, "init")
	runGit(t, root, "config", "user.email", "umlgen@example.test")
	runGit(t, root, "config", "user.name", "umlgen test")
	t.Setenv("UMLGEN_CACHE_DIR", filepath.Join(t.TempDir(), "cache"))
	base := packageDiffCommit(t, root, "base")
	packageCLIWrite(t, filepath.Join(root, "src", "review", "B.java"), "package review; class B { A a; }\n")
	head := packageDiffCommit(t, root, "add B")
	output := filepath.Join(t.TempDir(), "diff.puml")
	run := func(args ...string) (int, error, string) {
		var stdout, stderr bytes.Buffer
		code, err := Run(append([]string{"diff", base + ".." + head, "--quiet", "-o", output}, args...), &stdout, &stderr)
		return code, err, stdout.String() + stderr.String()
	}
	classDiagram := func(args ...string) string {
		t.Helper()
		if code, err, log := run(args...); code != exitOK || err != nil {
			t.Fatalf("diff %q: %d %v\n%s", args, code, err, log)
		}
		return packageCLIRead(t, output)
	}

	// Windows paths are case-insensitive regardless of core.ignorecase.
	if runtime.GOOS != "windows" {
		runGit(t, root, "config", "core.ignorecase", "false")
		t.Chdir(root)
		if code, err, _ := run("Src"); code == exitOK || err == nil || !strings.Contains(err.Error(), "does not exist in either Git snapshot") {
			t.Fatalf("case-sensitive checkout matched another target spelling: %d %v", code, err)
		}
		t.Chdir(variant)
		if code, err, _ := run("--diagram", "package"); code == exitOK || err == nil || !strings.Contains(err.Error(), "outside the Git repository") {
			t.Fatalf("case-sensitive checkout accepted another invocation spelling: %d %v", code, err)
		}
	}

	runGit(t, root, "config", "core.ignorecase", "true")
	for _, dir := range []string{root, variant} {
		t.Chdir(dir)
		for _, args := range [][]string{{"Src"}, {}, {"SRC/REVIEW/b.java"}} {
			if got := classDiagram(args...); !strings.Contains(got, `"B"`) {
				t.Errorf("class diff %q from %s lost the change:\n%s", args, dir, got)
			}
		}
		if got := classDiagram("Src", "--diagram", "package"); !strings.Contains(got, "review") {
			t.Errorf("package diff from %s:\n%s", dir, got)
		}
		var stdout, stderr bytes.Buffer
		code, err := Run([]string{"diff", base + ".." + head, "Src", "--report", "relationships", "--relations", "field"}, &stdout, &stderr)
		if code != exitOK || err != nil || !strings.Contains(stdout.String(), "B") {
			t.Errorf("relationship report from %s: %d %v\n%s%s", dir, code, err, stdout.String(), stderr.String())
		}
	}

	// A case variant only in Git leaves the spelling ambiguous. Windows resolves
	// an existing target to its on-disk spelling, an exact Git path; the lexical
	// ambiguity is covered by the gitdiff tests.
	if runtime.GOOS == "windows" {
		return
	}
	runGit(t, root, "config", "core.ignorecase", "false")
	runGit(t, root, "update-index", "--add", "--cacheinfo", "100644,"+gitBlob(t, root, "package review; class C {}\n")+",SRC/review/C.java")
	runGit(t, root, "commit", "-m", "case variant")
	runGit(t, root, "config", "core.ignorecase", "true")
	var stdout, stderr bytes.Buffer
	if code, err := Run([]string{"diff", base + "..HEAD", "Src", "--quiet", "-o", output}, &stdout, &stderr); code == exitOK || err == nil || !strings.Contains(err.Error(), "differing only in case") {
		t.Fatalf("ambiguous case variants were not rejected: %d %v", code, err)
	}
}

func gitBlob(t *testing.T, dir, content string) string {
	t.Helper()
	command := exec.Command("git", "hash-object", "-w", "--stdin")
	command.Dir = dir
	command.Stdin = strings.NewReader(content)
	output, err := command.Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(output))
}

func TestClassDiffCommitRangesIgnoreCheckoutIndexAndWorkingTree(t *testing.T) {
	for _, language := range []string{"java", "go"} {
		t.Run(language, func(t *testing.T) {
			root := packageDiffRepo(t, language)
			ext := "." + strings.ToUpper(language)
			write := func(name, member, memberType string) {
				t.Helper()
				text := "package review; class " + name + " { " + memberType + " " + member + "; }\n"
				if language == "go" {
					text = "package review\ntype " + name + " struct { " + member + " " + memberType + " }\n"
				}
				packageCLIWrite(t, filepath.Join(root, "src", name+ext), text)
			}
			write("Stable", "BaseField", "int")
			write("Context", "HeadContext", "int")
			write("Removed", "BaseOnly", "int")
			base := packageDiffCommit(t, root, "base")
			runGit(t, root, "switch", "-c", "review-head")
			write("Stable", "CommitField", "Context")
			runGit(t, root, "rm", "--", "src/Removed"+ext)
			if language == "go" {
				packageCLIWrite(t, filepath.Join(root, "go.mod"), "module example.test/review-head\n\ngo 1.25\n")
			}
			head := packageDiffCommit(t, root, "review")
			output := filepath.Join(t.TempDir(), "diff.puml")
			render := func(revision string) (string, string) {
				t.Helper()
				var stdout, stderr bytes.Buffer
				code, err := Run([]string{"diff", revision, "src", "--explain", "--quiet", "--no-cache", "-o", output}, &stdout, &stderr)
				if code != exitOK || err != nil {
					t.Fatalf("diff %q: %d %v\n%s\n%s", revision, code, err, &stdout, &stderr)
				}
				return packageCLIRead(t, output), stdout.String()
			}
			want, explanation := render(base + ".." + head)
			for _, expected := range []string{"CommitField", "Context", "BaseOnly", "#lightcoral"} {
				if !strings.Contains(want, expected) {
					t.Fatalf("missing %q in committed diagram:\n%s", expected, want)
				}
			}
			if language == "go" && (!strings.Contains(want, " as T_example_test_review_head_src_Stable ") || !strings.Contains(want, " as T_example_test_diff_src_Removed ")) {
				t.Fatalf("expected both committed Go module identities:\n%s", want)
			}
			if !strings.Contains(explanation, "Git head "+head) || !strings.Contains(explanation, "CommitField") {
				t.Fatalf("missing pinned source evidence:\n%s", explanation)
			}

			// Diverge the checkout, stage, edit, add and remove sources, and
			// change the Go module: none of it may reach a commit range.
			runGit(t, root, "switch", "--detach", base)
			write("Stable", "DifferentCheckout", "int")
			local := packageDiffCommit(t, root, "divergent checkout")
			write("Stable", "StagedField", "int")
			runGit(t, root, "add", "--", "src/Stable"+ext)
			write("Stable", "WorkingField", "int")
			write("Untracked", "LocalOnly", "int")
			runGit(t, root, "rm", "--", "src/Context"+ext)
			if language == "go" {
				packageCLIWrite(t, filepath.Join(root, "go.mod"), "module example.test/dirty\n\ngo 1.25\n")
			}
			for _, spec := range []string{base + ".." + head, local + "..." + head, "...review-head", "..review-head"} {
				got, gotExplanation := render(spec)
				if got != want {
					t.Errorf("diff %q changed with the checkout:\n%s\nwant:\n%s", spec, got, want)
				}
				if !strings.Contains(gotExplanation, "Git head "+head) || strings.Contains(gotExplanation, "WorkingField") {
					t.Errorf("diff %q did not keep pinned evidence:\n%s", spec, gotExplanation)
				}
			}
			working, _ := render(base)
			if !strings.Contains(working, "WorkingField") || !strings.Contains(working, "Untracked") || strings.Contains(working, "CommitField") {
				t.Errorf("a single revision should compare with the working tree:\n%s", working)
			}
		})
	}
}
