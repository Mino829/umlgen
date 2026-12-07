package typescript

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/scanner"
)

func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func bindWorkingTree(t *testing.T, path, target string) *model.SourceUnit {
	t.Helper()
	unit, err := ParseFile(path)
	if err != nil {
		t.Fatal(err)
	}
	BindContext(unit, WorkingTree{Root: target}, nil)
	return unit
}

func TestWorkingTreeProjectMarkerSearchIsBounded(t *testing.T) {
	outer := t.TempDir()
	writeTree(t, outer, map[string]string{
		"package.json":                       `{"name": "outer-secret"}`,
		"tsconfig.json":                      `{"compilerOptions": {"baseUrl": "."}}`,
		"plain/target/src/a.ts":              "import { B } from 'plain/target/src/b';\nexport class A {}",
		"plain/target/src/b.ts":              "export class B {}",
		"marked/package.json":                `{"name": "marked"}`,
		"marked/target/src/a.ts":             "export class A {}",
		"repo/.git/HEAD":                     "ref: refs/heads/main\n",
		"repo/packages/app/src/a.ts":         "export class A {}",
		"mono/.git/HEAD":                     "ref: refs/heads/main\n",
		"mono/package.json":                  `{"name": "mono"}`,
		"mono/tsconfig.json":                 `{"compilerOptions": {"baseUrl": "."}}`,
		"mono/packages/app/src/a.ts":         "import { B } from 'packages/app/src/b';\nexport class A {}",
		"mono/packages/app/src/b.ts":         "export class B {}",
		"mono/packages/lib/package.json":     `{"name": "@mono/lib"}`,
		"mono/packages/lib/src/deep/util.ts": "export class Util {}",
	})
	for _, test := range []struct{ file, target, context, pkg, imported string }{
		// Outside a repository the search stops at the scan target.
		{"plain/target/src/a.ts", "plain/target", "plain/target/src", "src", ""},
		{"marked/target/src/a.ts", "marked/target", "marked/target/src", "src", ""},
		{"marked/target/src/a.ts", "marked", "marked", "marked/target/src", ""},
		// Inside one it stops at the repository root, above the target.
		{"repo/packages/app/src/a.ts", "repo/packages/app", "repo/packages/app/src", "src", ""},
		{"mono/packages/app/src/a.ts", "mono/packages/app/src", "mono", "mono/packages/app/src", "mono/packages/app/src/b.ts"},
		{"mono/packages/lib/src/deep/util.ts", "mono/packages/lib/src/deep", "mono/packages/lib", "@mono/lib/src/deep", ""},
	} {
		unit := bindWorkingTree(t, filepath.Join(outer, filepath.FromSlash(test.file)), filepath.Join(outer, filepath.FromSlash(test.target)))
		if unit.PackageContext != filepath.Join(outer, filepath.FromSlash(test.context)) || unit.PackagePath != test.pkg {
			t.Errorf("%s in target %s: package %q in %q, want %q in %q", test.file, test.target, unit.PackagePath, unit.PackageContext, test.pkg, test.context)
		}
		imported := ""
		if len(unit.Imports) != 0 && unit.Imports[0].Path != "" {
			imported = filepath.Join(outer, filepath.FromSlash(test.imported))
			if unit.Imports[0].Path != imported {
				t.Errorf("%s: import bound to %q, want %q", test.file, unit.Imports[0].Path, imported)
			}
		}
		if (imported != "") != (test.imported != "") {
			t.Errorf("%s in target %s: import path %q, want %q", test.file, test.target, imported, test.imported)
		}
	}
}

// Workspace packages are found below the repository, outside node_modules,
// root build output and directory links, even when the target is one
// package.
func TestWorkingTreeWorkspacePackagesStayInTheRepository(t *testing.T) {
	outer := t.TempDir()
	writeTree(t, outer, map[string]string{
		"outside/package.json":                     `{"name": "@mono/outside", "main": "index.ts"}`,
		"outside/index.ts":                         "export class Outside {}",
		"mono/.git/HEAD":                           "ref: refs/heads/main\n",
		"mono/packages/lib/package.json":           `{"name": "@mono/lib", "main": "src/index.ts"}`,
		"mono/packages/lib/src/index.ts":           "export class Lib {}",
		"mono/build/lib/package.json":              `{"name": "@mono/lib", "main": "index.ts"}`,
		"mono/build/lib/index.ts":                  "export class Lib {}",
		"mono/node_modules/@mono/npm/package.json": `{"name": "@mono/npm", "main": "index.ts"}`,
		"mono/node_modules/@mono/npm/index.ts":     "export class Npm {}",
		"mono/packages/app/src/a.ts":               "import { Lib } from '@mono/lib';\nimport { Npm } from '@mono/npm';\nimport { Outside } from '@mono/outside';\nimport { Linked } from '@mono/linked';\nexport class A {}",
		"linked/package.json":                      `{"name": "@mono/linked", "main": "index.ts"}`,
		"linked/index.ts":                          "export class Linked {}",
	})
	if err := os.Symlink(filepath.Join(outer, "linked"), filepath.Join(outer, "mono", "packages", "linked")); err != nil {
		t.Skipf("symbolic links are unavailable: %v", err)
	}
	target := filepath.Join(outer, "mono", "packages", "app")
	unit := bindWorkingTree(t, filepath.Join(target, "src", "a.ts"), target)
	want := []string{filepath.Join(outer, "mono", "packages", "lib", "src", "index.ts"), "", "", ""}
	for i, imported := range unit.Imports {
		if imported.Path != want[i] {
			t.Errorf("%s bound to %q, want %q", imported.Name, imported.Path, want[i])
		}
	}
}

// Files outside the scan target and its repository are absent to module
// resolution, whether reached through ".." or a linked parent directory, so
// adding or removing them never changes the bindings.
func TestWorkingTreeResolutionIgnoresFilesOutsideTheBoundary(t *testing.T) {
	for _, test := range []struct {
		name, specifier string
		link            bool
	}{
		{"dot-dot", "../../outside/x", false},
		{"linked parent", "../linked/x", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			outer := t.TempDir()
			target := filepath.Join(outer, "project")
			writeTree(t, outer, map[string]string{
				"project/package.json": `{"name": "app"}`,
				"project/src/a.ts":     "import { X } from '" + test.specifier + "';\nimport { B } from './b';\nexport class A {}",
				"project/src/b.ts":     "export class B {}",
				"outside/keep.ts":      "export class Keep {}",
			})
			if test.link {
				if err := os.Symlink(filepath.Join(outer, "outside"), filepath.Join(target, "linked")); err != nil {
					t.Skipf("symbolic links are unavailable: %v", err)
				}
			}
			source := filepath.Join(target, "src", "a.ts")
			candidate := filepath.Join(target, "src", filepath.FromSlash(test.specifier))
			bind := func(bounds *Bounds) []string {
				t.Helper()
				unit, err := ParseFile(source)
				if err != nil {
					t.Fatal(err)
				}
				BindContext(unit, WorkingTree{Root: target, Bounds: bounds}, nil)
				var paths []string
				for _, imported := range unit.Imports {
					paths = append(paths, imported.Path)
				}
				return paths
			}
			want := []string{candidate, filepath.Join(target, "src", "b.ts")}
			check := func(state string) {
				t.Helper()
				for _, bounds := range []*Bounds{nil, NewBounds()} {
					if got := bind(bounds); strings.Join(got, "\n") != strings.Join(want, "\n") {
						t.Errorf("%s (cached %v): imports %q, want %q", state, bounds != nil, got, want)
					}
				}
			}
			check("absent")
			writeTree(t, outer, map[string]string{"outside/x.ts": "export class X {}"})
			check("present")
			if (WorkingTree{Root: target}).IsFile(candidate + ".ts") {
				t.Errorf("%s outside the boundary is a file", candidate+".ts")
			}
			if err := os.Remove(filepath.Join(outer, "outside", "x.ts")); err != nil {
				t.Fatal(err)
			}
			check("removed")
		})
	}
}

// A directory found inside the boundary is checked again on every access, so
// retargeting its link outside during one run hides the files behind it.
func TestWorkingTreeBoundsRecheckRetargetedDirectories(t *testing.T) {
	outer := t.TempDir()
	target := filepath.Join(outer, "project")
	writeTree(t, outer, map[string]string{
		"project/real/package.json": `{"name": "inside"}`,
		"outside/package.json":      `{"name": "outside-secret"}`,
	})
	link := filepath.Join(target, "linked")
	if err := os.Symlink(filepath.Join(target, "real"), link); err != nil {
		t.Skipf("symbolic links are unavailable: %v", err)
	}
	files := WorkingTree{Root: target, Bounds: NewBounds()}
	path := filepath.Join(link, "package.json")
	if !files.IsFile(path) {
		t.Fatalf("%s inside the boundary is not a file", path)
	}
	if content, ok := files.ReadFile(path); !ok || !strings.Contains(string(content), "inside") {
		t.Fatalf("%s inside the boundary read %q, %v", path, content, ok)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outer, "outside"), link); err != nil {
		t.Fatal(err)
	}
	if files.IsFile(path) {
		t.Errorf("%s retargeted outside the boundary is a file", path)
	}
	if content, ok := files.ReadFile(path); ok {
		t.Errorf("%s retargeted outside the boundary read %q", path, content)
	}
}

// A linked parent followed by `..` names the file lexically beside the link,
// as the path is read, so a file next to the link's outside target can
// neither appear nor change the result.
func TestWorkingTreeIsFileCleansLinkedParentDotDot(t *testing.T) {
	outer := t.TempDir()
	target := filepath.Join(outer, "project")
	writeTree(t, outer, map[string]string{
		"project/x.ts":        "export const inside = 1",
		"outside/subdir/a.ts": "export const a = 1",
		"outside/y.ts":        "export const outside = 1",
	})
	link := filepath.Join(target, "link")
	if err := os.Symlink(filepath.Join(outer, "outside", "subdir"), link); err != nil {
		t.Skipf("symbolic links are unavailable: %v", err)
	}
	for _, bounds := range []*Bounds{nil, NewBounds()} {
		files := WorkingTree{Root: target, Bounds: bounds}
		if !files.IsFile(unclean(link, "x.ts")) {
			t.Errorf("bounds %v: link/../x.ts beside the link is not a file", bounds != nil)
		}
		if files.IsFile(unclean(link, "y.ts")) {
			t.Errorf("bounds %v: link/../y.ts resolved to the file beside the outside target", bounds != nil)
		}
	}
	if err := os.WriteFile(filepath.Join(outer, "outside", "x.ts"), []byte("export const shadow = 1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !(WorkingTree{Root: target, Bounds: NewBounds()}).IsFile(unclean(link, "x.ts")) {
		t.Error("adding x.ts beside the outside target changed link/../x.ts")
	}
}

// unclean joins link, "..", and name without cleaning, as an import
// specifier can produce, so the path still passes through link.
func unclean(link, name string) string {
	separator := string(filepath.Separator)
	return link + separator + ".." + separator + name
}

// The scan target's own link is resolved again on every access, so
// retargeting it during one run stops authorizing its former target.
func TestWorkingTreeBoundsRecheckARetargetedScanTarget(t *testing.T) {
	outer := t.TempDir()
	writeTree(t, outer, map[string]string{
		"former/package.json":  `{"name": "former"}`,
		"current/package.json": `{"name": "current"}`,
	})
	target := filepath.Join(outer, "project")
	if err := os.Symlink(filepath.Join(outer, "former"), target); err != nil {
		t.Skipf("symbolic links are unavailable: %v", err)
	}
	files := WorkingTree{Root: target, Bounds: NewBounds()}
	former := filepath.Join(outer, "former", "package.json")
	if !files.IsFile(former) {
		t.Fatalf("%s inside the scan target is not a file", former)
	}
	if _, ok := files.ReadFile(former); !ok {
		t.Fatalf("%s inside the scan target is unreadable", former)
	}
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outer, "current"), target); err != nil {
		t.Fatal(err)
	}
	if files.IsFile(former) {
		t.Errorf("%s of the former scan target is a file", former)
	}
	if content, ok := files.ReadFile(former); ok {
		t.Errorf("%s of the former scan target read %q", former, content)
	}
	current := filepath.Join(target, "package.json")
	if content, ok := files.ReadFile(current); !ok || !strings.Contains(string(content), "current") {
		t.Errorf("%s of the retargeted scan target read %q, %v", current, content, ok)
	}
}

func TestWorkingTreeReadsOnlyBoundedRegularConfiguration(t *testing.T) {
	outer := t.TempDir()
	target := filepath.Join(outer, "project")
	writeTree(t, outer, map[string]string{
		"elsewhere/package.json":  `{"name": "elsewhere-secret"}`,
		"elsewhere/tsconfig.json": `{"compilerOptions": {"baseUrl": ".", "paths": {"@lib/*": ["lib/*"]}}}`,
		"elsewhere/lib/x.ts":      "export class X {}",
		"project/src/a.ts":        "import { X } from '@lib/x';\nexport class A {}",
		"project/lib/x.ts":        "export class X {}",
		"real/package.json":       `{"name": "real"}`,
		"real/tsconfig.json":      `{"compilerOptions": {"paths": {"@lib/*": ["lib/*"]}}}`,
		"real/src/a.ts":           "import { X } from '@lib/x';\nexport class A {}",
		"real/lib/x.ts":           "export class X {}",
	})
	source := filepath.Join(target, "src", "a.ts")
	files := WorkingTree{Root: target}
	check := func(name, pkg, imported string) {
		t.Helper()
		unit := bindWorkingTree(t, source, target)
		if unit.PackagePath != pkg || unit.Imports[0].Path != imported {
			t.Errorf("%s: package %q, import %q; want %q, %q", name, unit.PackagePath, unit.Imports[0].Path, pkg, imported)
		}
	}

	manifest, config := filepath.Join(target, "package.json"), filepath.Join(target, "tsconfig.json")
	writeTree(t, target, map[string]string{"package.json": `{"name": "app"}`, "tsconfig.json": `{"compilerOptions": {"paths": {"@lib/*": ["lib/*"]}}}`})
	check("regular files", "app/src", filepath.Join(target, "lib", "x.ts"))

	// Oversized configuration is ignored: the marker still roots the package.
	for _, path := range []string{manifest, config} {
		if err := os.Truncate(path, scanner.MaxConfigBytes+1); err != nil {
			t.Fatal(err)
		}
	}
	check("oversized files", "project/src", "")

	// A configuration that extends through a linked directory is not followed.
	writeTree(t, target, map[string]string{"package.json": `{"name": "app"}`, "tsconfig.json": `{"extends": "./shared/tsconfig.json"}`})
	if err := os.Symlink(filepath.Join(outer, "elsewhere"), filepath.Join(target, "shared")); err != nil {
		t.Skipf("symbolic links are unavailable: %v", err)
	}
	check("extends through a directory link", "app/src", "")
	if _, ok := files.ReadFile(filepath.Join(target, "shared", "package.json")); ok {
		t.Error("configuration below a directory link that leaves the target was read")
	}

	// Linked markers and configuration are not project files.
	for _, path := range []string{manifest, config} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(outer, "elsewhere", filepath.Base(path)), path); err != nil {
			t.Fatal(err)
		}
		if files.IsFile(path) {
			t.Errorf("%s: a symbolic link is not a regular file", path)
		}
		if _, ok := files.ReadFile(path); ok {
			t.Errorf("%s: a symbolic link was read", path)
		}
	}
	unit := bindWorkingTree(t, source, target)
	if strings.Contains(unit.PackagePath, "secret") || unit.PackagePath != "src" || unit.Imports[0].Path != "" {
		t.Errorf("linked configuration was used: package %q, import %q", unit.PackagePath, unit.Imports[0].Path)
	}

	// A scan target that is itself a directory link stays a project.
	link := filepath.Join(outer, "link")
	if err := os.Symlink(filepath.Join(outer, "real"), link); err != nil {
		t.Fatal(err)
	}
	unit = bindWorkingTree(t, filepath.Join(link, "src", "a.ts"), link)
	if unit.PackagePath != "real/src" || unit.Imports[0].Path != filepath.Join(link, "lib", "x.ts") {
		t.Errorf("linked target: package %q, import %q", unit.PackagePath, unit.Imports[0].Path)
	}
}
