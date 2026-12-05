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
