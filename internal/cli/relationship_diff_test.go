package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestRelationshipDiffComparesCommittedDeclarationEvidence(t *testing.T) {
	for _, language := range []string{"java", "go"} {
		t.Run(language, func(t *testing.T) {
			root := packageDiffRepo(t, language)
			var path, oldSource, newSource, owner string
			if language == "java" {
				path = "Owner.java"
				oldSource = "package review;\nclass Owner {\n    Target first;\n    Target retained;\n    Gone remove;\n}\n"
				newSource = "package review;\n\nclass Owner {\n    Target retained;\n    New add;\n}\n"
				owner = "review.Owner"
				packageCLIWrite(t, filepath.Join(root, "Targets.java"), "package review; class Target {} class Gone {} class New {}\n")
			} else {
				path = "owner.go"
				oldSource = "package review\ntype Owner struct {\n    First Target\n    Retained Target\n    Remove Gone\n}\n"
				newSource = "package review\n\ntype Owner struct {\n    Retained Target\n    Add New\n}\n"
				owner = "example.test/diff.Owner"
				packageCLIWrite(t, filepath.Join(root, "targets.go"), "package review\ntype Target struct{}\ntype Gone struct{}\ntype New struct{}\n")
			}
			file := filepath.Join(root, path)
			packageCLIWrite(t, file, oldSource)
			base := packageDiffCommit(t, root, "before")
			packageCLIWrite(t, file, "\n"+oldSource)
			moved := packageDiffCommit(t, root, "pure line movement")
			packageCLIWrite(t, file, newSource)
			head := packageDiffCommit(t, root, "evidence and edge changes")
			packageCLIWrite(t, file, "dirty checkout must not be parsed")
			runGit(t, root, "add", path)
			packageCLIWrite(t, filepath.Join(root, "go.mod"), "module example.test/dirty\n")

			run := func(left, right string, flags ...string) string {
				t.Helper()
				args := append([]string{"diff", left + ".." + right, "--report", "relationships", "--language", language, "--relations", "field", "--explain"}, flags...)
				code, err, stdout, stderr := runRelationshipCLI(args...)
				if code != exitOK || err != nil {
					t.Fatalf("relationship report failed: %d %v\n%s", code, err, stderr)
				}
				return stdout
			}
			if got := run(base, moved); !strings.Contains(got, "No relationship changes detected") {
				t.Fatalf("line movement reported as a change:\n%s", got)
			}
			got := run(moved, head)
			prefix := strings.TrimSuffix(owner, "Owner")
			for _, want := range []string{
				"removed " + owner + " -> " + prefix + "Gone [field] (evidence: 1 -> 0)",
				"added " + owner + " -> " + prefix + "New [field] (evidence: 0 -> 1)",
				"evidence-changed " + owner + " -> " + prefix + "Target [field] (evidence: 2 -> 1)",
				"Before: " + moved, "After: " + head, `before "` + path + `":4`, `after "` + path + `":4`,
			} {
				if !strings.Contains(got, want) {
					t.Errorf("missing %q:\n%s", want, got)
				}
			}
			if !strings.Contains(got, "4 |     "+strings.Split(oldSource, "\n")[2][4:]) || strings.Contains(got, "dirty") {
				t.Errorf("wrong captured snapshot snippets:\n%s", got)
			}
			if warm, uncached := run(moved, head), run(moved, head, "--no-cache"); warm != got || uncached != got {
				t.Fatalf("cache state changed report\ncold:\n%s\nwarm:\n%s\nuncached:\n%s", got, warm, uncached)
			}
		})
	}
}

func TestSupertypeArgumentReportsAndFilters(t *testing.T) {
	root := packageDiffRepo(t, "java")
	path := filepath.Join(root, "Handler.java")
	packageCLIWrite(t, path, "package review; interface IHandler<T> {} class Cmd {}\n")
	base := packageDiffCommit(t, root, "without handler")
	packageCLIWrite(t, path, "package review; interface IHandler<T> {} class Cmd {}\nclass Handler implements IHandler<Cmd> {}\n")
	head := packageDiffCommit(t, root, "add handler")

	flags := []string{"--language", "java", "--relations", "supertype-argument"}
	class := append([]string{"class", root, "--explain", "--output", filepath.Join(t.TempDir(), "class.puml")}, flags...)
	code, err, report, stderr := runRelationshipCLI(class...)
	if code != exitOK || err != nil {
		t.Fatalf("class explain: %d %v\n%s", code, err, stderr)
	}
	for _, want := range []string{
		"review.Handler -> review.Cmd [supertype-argument, label=\"IHandler\"]\n",
		"Supertype IHandler of review.Handler takes a type argument that references review.Cmd (declared supertype IHandler<Cmd>).",
	} {
		if !strings.Contains(report, want) {
			t.Errorf("missing %q:\n%s", want, report)
		}
	}

	args := []string{"diff", base + ".." + head, "--report", "relationships"}
	code, err, report, stderr = runRelationshipCLI(append(args, flags...)...)
	if code != exitOK || err != nil || !strings.Contains(report, "added review.Handler -> review.Cmd [supertype-argument] (evidence: 0 -> 1)") || strings.Contains(report, "[implementation]") {
		t.Fatalf("filtered relationship report: %d %v\n%s\n%s", code, err, stderr, report)
	}

	config := filepath.Join(t.TempDir(), "umlgen.yml")
	packageCLIWrite(t, config, "relations:\n  supertype_argument_dependency: false\n")
	code, err, report, stderr = runRelationshipCLI(append(args, "--language", "java", "--config", config)...)
	if code != exitOK || err != nil || !strings.Contains(report, "[implementation]") || strings.Contains(report, "[supertype-argument]") {
		t.Fatalf("YAML-filtered relationship report: %d %v\n%s\n%s", code, err, stderr, report)
	}
}

func TestRelationshipDiffDoesNotAssertUncertainRemovals(t *testing.T) {
	root := packageDiffRepo(t, "java")
	file := filepath.Join(root, "Owner.java")
	packageCLIWrite(t, file, "package p; class Owner { Target member; }\n")
	packageCLIWrite(t, filepath.Join(root, "Target.java"), "package p; class Target {}\n")
	base := packageDiffCommit(t, root, "base")
	packageCLIWrite(t, file, "package p; class Owner { Unknown member; }\n")
	unresolved := packageDiffCommit(t, root, "unresolved")
	packageCLIWrite(t, file, "package p; class Owner {\n")
	broken := packageDiffCommit(t, root, "parse failure")
	packageCLIWrite(t, file, "package p; class Owner {}\n")
	packageCLIWrite(t, filepath.Join(root, "Duplicate.java"), "package p; class Owner {}\n")
	duplicate := packageDiffCommit(t, root, "ambiguous")

	for _, tc := range []struct {
		revision string
		code     int
	}{{unresolved, exitOK}, {broken, exitParse}} {
		code, err, report, _ := runRelationshipCLI("diff", base+".."+tc.revision, "--report=relationships")
		if code != tc.code || (err != nil) != (tc.code != exitOK) || !strings.Contains(report, "uncertain p.Owner -> p.Target [field]") || strings.Contains(report, "removed p.Owner") {
			t.Errorf("false certain removal: code %d, error %v\n%s", code, err, report)
		}
	}
	code, err, report, _ := runRelationshipCLI("diff", base+".."+duplicate, "--report", "relationships")
	if code != exitParse || err == nil || !strings.Contains(err.Error(), `ambiguous type "p.Owner"`) || report != "" {
		t.Fatalf("ambiguous type joined snapshots: code %d, error %v\n%s", code, err, report)
	}
}

func TestRelationshipDiffMergesGoMethodsFromOtherFiles(t *testing.T) {
	root := packageDiffRepo(t, "go")
	packageCLIWrite(t, filepath.Join(root, "a.go"), "package review\ntype Owner struct { First Target }\ntype Target struct{}\ntype Gone struct{}\ntype New struct{}\n")
	methods := filepath.Join(root, "b.go")
	packageCLIWrite(t, methods, "package review\nfunc (o *Owner) Use(value Gone) {}\n")
	base := packageDiffCommit(t, root, "methods in another file")
	packageCLIWrite(t, methods, "package review\nfunc (o *Owner) Use(value New) {}\n")
	head := packageDiffCommit(t, root, "change method file")
	packageCLIWrite(t, filepath.Join(root, "c.go"), "package review\ntype Owner struct{}\n")
	duplicate := packageDiffCommit(t, root, "duplicate declaration")

	code, err, report, stderr := runRelationshipCLI("diff", base+".."+head, "--report", "relationships", "--language", "go", "--explain")
	if code != exitOK || err != nil {
		t.Fatalf("receiver-only methods treated as a duplicate: code %d, error %v\n%s", code, err, stderr)
	}
	for _, want := range []string{
		"removed example.test/diff.Owner -> example.test/diff.Gone [parameter] (evidence: 1 -> 0)",
		"added example.test/diff.Owner -> example.test/diff.New [parameter] (evidence: 0 -> 1)",
		`before "b.go":2`, `after "b.go":2`,
	} {
		if !strings.Contains(report, want) {
			t.Errorf("missing %q:\n%s", want, report)
		}
	}
	if strings.Contains(report, "example.test/diff.Target") {
		t.Errorf("unchanged field relationship reported:\n%s", report)
	}
	code, err, report, _ = runRelationshipCLI("diff", head+".."+duplicate, "--report", "relationships", "--language", "go")
	wantDuplicate := `ambiguous type "example.test/diff.Owner" in ` + strconv.Quote(filepath.Join(root, "a.go")) + " and " + strconv.Quote(filepath.Join(root, "c.go"))
	if code != exitParse || err == nil || !strings.Contains(err.Error(), wantDuplicate) || report != "" {
		t.Fatalf("duplicate Go declaration joined snapshots: code %d, error %v\n%s", code, err, report)
	}
}

func TestRelationshipDiffExplainsUncertainty(t *testing.T) {
	for _, language := range []string{"java", "go"} {
		t.Run(language, func(t *testing.T) {
			root := packageDiffRepo(t, language)
			write := func(path, source string) {
				t.Helper()
				packageCLIWrite(t, filepath.Join(root, path), source)
			}
			var pkg, path, beforeBroken, afterBroken, broken string
			var beforeSource, afterSource string
			if language == "java" {
				pkg, path = "review", "review/Owner.java"
				beforeBroken, afterBroken = "broken/Before.java", "broken/After.java"
				broken = "package broken; class Broken {\n"
				write("review/Targets.java", "package review; class Target {} class Other { UnknownOwner field; }\n")
				write("outside/Hidden.java", "package outside; public class Hidden {}\n")
				beforeSource = "package review;\nimport outside.Hidden;\nclass Owner {\n    Target first;\n    UnknownBefore missing;\n    Hidden external;\n    void wrongKind(UnknownKind value) {}\n}\nclass Certain { Target first; }\n"
				afterSource = strings.NewReplacer("Target first", "Target second", "    UnknownBefore", "\n    UnknownAfter").Replace(beforeSource)
			} else {
				pkg, path = "example.test/diff/review", "review/owner.go"
				beforeBroken, afterBroken = "broken/before.go", "broken/after.go"
				broken = "package broken\ntype Broken struct {\n"
				write("review/targets.go", "package review\ntype Target struct{}\ntype Other struct { Field UnknownOwner }\n")
				write("outside/hidden.go", "package outside\ntype Hidden struct{}\n")
				beforeSource = "package review\nimport \"example.test/diff/outside\"\ntype Owner struct {\n    First Target\n    Missing UnknownBefore\n    External outside.Hidden\n}\nfunc (Owner) wrongKind(value UnknownKind) {}\ntype Certain struct { First Target }\n"
				afterSource = strings.NewReplacer("First Target", "Second Target", "    Missing UnknownBefore", "\n    Missing UnknownAfter").Replace(beforeSource)
			}
			write(path, beforeSource)
			write(beforeBroken, broken)
			base := packageDiffCommit(t, root, "before")
			runGit(t, root, "rm", beforeBroken)
			write(path, afterSource)
			write(afterBroken, broken)
			head := packageDiffCommit(t, root, "after")

			args := []string{"diff", base + ".." + head, "--report", "relationships", "--language", language, "--relations", "field,parameter"}
			run := func(wantCode int, flags ...string) string {
				t.Helper()
				code, err, report, stderr := runRelationshipCLI(append(args, flags...)...)
				if code != wantCode || (err != nil) != (wantCode != exitOK) {
					t.Fatalf("exit=%d error=%v, want exit=%d\n%s\n%s", code, err, wantCode, report, stderr)
				}
				return report
			}
			explained := run(exitOK, "--include", pkg, "--exclude", "broken", "--explain")
			plain := run(exitOK, "--include", pkg, "--exclude", "broken")
			ownerEdge := "uncertain " + pkg + ".Owner -> " + pkg + ".Target [field] (evidence: 1 -> 1)"
			certainEdge := "evidence-changed " + pkg + ".Certain -> " + pkg + ".Target [field] (evidence: 1 -> 1)"
			for _, want := range []string{ownerEdge, certainEdge} {
				if !strings.Contains(explained, want) || !strings.Contains(plain, want) {
					t.Errorf("missing %q:\n%s\n%s", want, explained, plain)
				}
			}
			_, ownerSection, _ := strings.Cut(explained, ownerEdge)
			for _, want := range []string{
				`before unresolved reference "UnknownBefore" at "` + path + `":5`,
				`after unresolved reference "UnknownAfter" at "` + path + `":6`,
			} {
				if strings.Count(explained, want) != 1 || !strings.Contains(ownerSection, want) {
					t.Errorf("expected %q only under the Owner edge:\n%s", want, explained)
				}
			}
			if strings.Count(explained, " unresolved reference ") != 2 || strings.Contains(explained, root) {
				t.Errorf("unrelated diagnostics or absolute paths leaked:\n%s", explained)
			}
			if strings.Contains(plain, " unresolved reference ") || strings.Contains(plain, path) || strings.Contains(plain, " | ") {
				t.Errorf("plain report exposed explanation details:\n%s", plain)
			}

			partial := run(exitParse, "--explain")
			failures := []string{`before failed to parse "` + beforeBroken + `"`, `after failed to parse "` + afterBroken + `"`}
			header, _, _ := strings.Cut(partial, "uncertain "+pkg+".Certain")
			if header == partial || !strings.Contains(header, "Parse failures affecting the entire comparison:") {
				t.Errorf("missing global uncertainty for the otherwise certain edge:\n%s", partial)
			}
			for _, want := range failures {
				if strings.Count(partial, want) != 1 || !strings.Contains(header, want) {
					t.Errorf("expected %q once, above the edges:\n%s", want, partial)
				}
			}
			if got := run(exitParse); strings.Contains(got, beforeBroken) || strings.Contains(got, afterBroken) {
				t.Errorf("plain report exposed failure paths:\n%s", got)
			}
			unusable := run(exitParse, "broken", "--explain")
			for _, want := range append(failures, "No comparison:") {
				if !strings.Contains(unusable, want) {
					t.Errorf("missing %q for all-failed comparison:\n%s", want, unusable)
				}
			}
		})
	}
}

func TestRelationshipDiffScopesParseFailuresByDeclaredPackage(t *testing.T) {
	for _, variant := range []string{"java", "go-module", "go-no-module"} {
		t.Run(variant, func(t *testing.T) {
			language := "go"
			if variant == "java" {
				language = "java"
			}
			root := packageDiffRepo(t, language)
			write := func(path, source string) {
				t.Helper()
				packageCLIWrite(t, filepath.Join(root, path), source)
			}
			type failure struct {
				path, source string
			}
			pkg := "chosen"
			var source, oldDeclaration, newDeclaration string
			var beforeOutside, afterOutside failure
			var blocking []failure
			if language == "java" {
				source = "chosen/Owner.java"
				oldDeclaration = "package chosen;\nclass Target {}\nclass Owner {}\n"
				newDeclaration = "package chosen;\nclass Target {}\nclass Owner {\n    Target added;\n}\n"
				beforeOutside = failure{"chosen/Before.java", "/* package chosen; */\npackage chosenSuffix;\nclass Broken \x93\xfa {\n"}
				afterOutside = failure{"chosen/After.java", "@Marker package outside /* comment */ . qualified;\nclass Broken {\n"}
				blocking = []failure{
					{"outside/Selected.java", "package chosen;\nclass Broken {\n"},
					{"outside/Missing.java", "// package outside;\nclass Broken {\n"},
					{"outside/Malformed.java", "package outside\nclass Broken {\n"},
					{"outside/Ambiguous.java", "package outside;\npackage chosen;\nclass Broken {\n"},
					{"outside/InvalidEncoding.java", "package outside\x93\xfa;\nclass Broken {}\n"},
				}
			} else {
				source = "chosen/owner.go"
				oldDeclaration = "package chosen\ntype Target struct{}\ntype Owner struct{}\n"
				newDeclaration = "package chosen\ntype Target struct{}\ntype Owner struct {\n    Added Target\n}\n"
				outsideName, selectedName, selectedDir := "chosen", "different", "chosen"
				if variant == "go-module" {
					pkg = "example.test/diff/chosen"
				} else {
					if err := os.Remove(filepath.Join(root, "go.mod")); err != nil {
						t.Fatal(err)
					}
					outsideName, selectedName, selectedDir = "chosenSuffix", "chosen", "outside"
				}
				beforeOutside = failure{"outside/before.go", "// package chosen\npackage " + outsideName + "\ntype Broken struct {\n"}
				afterOutside = failure{"outside/after.go", "package " + outsideName + "; type Broken struct {\n"}
				blocking = []failure{
					{selectedDir + "/selected.go", "package " + selectedName + "\ntype Broken struct {\n"},
					{"outside/missing.go", "// package outside\ntype Broken struct {\n"},
					{"outside/malformed.go", "package outside.extra\ntype Broken struct {\n"},
					{"outside/blank.go", "package _\ntype Broken struct {\n"},
				}
			}
			write(source, oldDeclaration)
			write(beforeOutside.path, beforeOutside.source)
			base := packageDiffCommit(t, root, "before with outside failure")
			runGit(t, root, "rm", "--", beforeOutside.path)
			write(source, newDeclaration)
			write(afterOutside.path, afterOutside.source)
			head := packageDiffCommit(t, root, "after with outside failure")
			revisions := make([]string, len(blocking))
			for i, bad := range blocking {
				if i > 0 {
					runGit(t, root, "rm", "--", blocking[i-1].path)
				}
				write(bad.path, bad.source)
				revisions[i] = packageDiffCommit(t, root, bad.path)
			}
			// Mutating the worktree must not affect either the package clause or
			// module identity used to classify committed failures.
			write(afterOutside.path, "worktree only, with no package clause")
			if language == "go" {
				write("go.mod", "module example.test/dirty\n")
				write("outside/go.mod", "module "+pkg+"\n")
			}

			run := func(right string, wantCode int, explain bool) string {
				t.Helper()
				args := []string{"diff", base + ".." + right, "--report", "relationships", "--language", language, "--include", pkg, "--relations", "field"}
				if explain {
					args = append(args, "--explain")
				}
				code, err, report, stderr := runRelationshipCLI(args...)
				if code != wantCode || (err != nil) != (wantCode != exitOK) {
					t.Fatalf("exit=%d error=%v, want exit=%d\n%s\n%s", code, err, wantCode, report, stderr)
				}
				for _, path := range []string{beforeOutside.path, afterOutside.path} {
					if !strings.Contains(stderr, strconv.Quote(filepath.Join(root, path))) {
						t.Errorf("missing stderr diagnostic for %s:\n%s", path, stderr)
					}
				}
				return report
			}
			wantOutside := "Parse failures outside the package selection: before=1, after=1."
			wantBefore := `before failed to parse "` + beforeOutside.path + `"`
			wantAfter := `after failed to parse "` + afterOutside.path + `"`
			edge := pkg + ".Owner -> " + pkg + ".Target [field]"
			explained := run(head, exitOK, true)
			for _, want := range []string{wantOutside, wantBefore, wantAfter, "added " + edge} {
				if !strings.Contains(explained, want) {
					t.Errorf("missing %q:\n%s", want, explained)
				}
			}
			if strings.Contains(explained, root) || strings.Contains(explained, "Incomplete analysis:") {
				t.Errorf("outside failures made the report incomplete or leaked absolute paths:\n%s", explained)
			}
			plain := run(head, exitOK, false)
			if !strings.Contains(plain, "added "+edge) || !strings.Contains(plain, wantOutside) ||
				strings.Contains(plain, beforeOutside.path) || strings.Contains(plain, afterOutside.path) || strings.Contains(plain, " | ") {
				t.Errorf("unexpected plain report:\n%s", plain)
			}
			for i, right := range revisions {
				mixed := run(right, exitParse, true)
				global, outside, _ := strings.Cut(mixed, wantOutside)
				wantBlocking := `after failed to parse "` + blocking[i].path + `"`
				if !strings.Contains(global, "Parse failures affecting the entire comparison:") ||
					!strings.Contains(global, wantBlocking) || strings.Contains(global, wantBefore) ||
					!strings.Contains(outside, wantBefore) || !strings.Contains(outside, wantAfter) ||
					strings.Contains(outside, wantBlocking) || !strings.Contains(mixed, "uncertain "+edge) {
					t.Errorf("incorrectly scoped failures or confidence for %s:\n%s", blocking[i].path, mixed)
				}
			}
		})
	}
}

func runRelationshipCLI(args ...string) (int, error, string, string) {
	var stdout, stderr bytes.Buffer
	code, err := Run(args, &stdout, &stderr)
	return code, err, stdout.String(), stderr.String()
}
