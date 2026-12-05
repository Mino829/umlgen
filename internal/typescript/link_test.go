package typescript

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Mino829/umlgen/internal/model"
)

// memoryFiles is a Git-snapshot-like project: paths are absolute and only
// configuration files have content.
type memoryFiles struct {
	root    string
	files   map[string]string
	boundry string
}

func (m memoryFiles) IsFile(path string) bool { _, ok := m.files[path]; return ok }
func (m memoryFiles) ReadFile(path string) ([]byte, bool) {
	content, ok := m.files[path]
	return []byte(content), ok
}
func (m memoryFiles) Boundary(string) string { return m.boundry }
func (m memoryFiles) Manifests(directory string) []string {
	var result []string
	for path := range m.files {
		if relative, err := filepath.Rel(directory, path); err == nil && within(directory, path) && IsWorkspaceManifest(filepath.ToSlash(relative)) {
			result = append(result, path)
		}
	}
	sort.Strings(result)
	return result
}

func newProject(root string, files map[string]string) memoryFiles {
	project := memoryFiles{root: root, files: map[string]string{}, boundry: root}
	for path, content := range files {
		project.files[filepath.Join(root, filepath.FromSlash(path))] = content
	}
	return project
}

// bindAll parses, binds and links every .ts/.tsx file of project.
func bindAll(t *testing.T, project memoryFiles) map[string]*model.SourceUnit {
	t.Helper()
	units := map[string]*model.SourceUnit{}
	var all []*model.SourceUnit
	var paths []string
	for path := range project.files {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	for _, path := range paths {
		if ext := extension(path); ext != ".ts" && ext != ".tsx" {
			continue
		}
		unit := parse(t, path, project.files[path])
		BindContext(unit, project, nil)
		relative, _ := filepath.Rel(project.root, path)
		units[filepath.ToSlash(relative)] = unit
		all = append(all, unit)
	}
	Link(all)
	return units
}

func bindings(typ model.Type) map[string]string {
	result := map[string]string{}
	for _, binding := range typ.Imports {
		target := binding.Name
		if binding.Path == "" {
			target = "external:" + binding.Name + "#" + binding.Symbol
		}
		result[binding.Alias] = target
	}
	return result
}

func TestBindContextPackagesModulesAndImportPaths(t *testing.T) {
	root := filepath.FromSlash("/repo/web")
	project := newProject(root, map[string]string{
		"package.json":                  `{"name": "@acme/web"}`,
		"tsconfig.json":                 "{\n // base\n \"extends\": \"./config/base\",\n \"compilerOptions\": {\"strict\": true,},\n}",
		"config/base.json":              `{"compilerOptions": {"baseUrl": "../src", "paths": {"@app/*": ["app/*", "fallback/*"], "@core": ["core/index.ts"]}}}`,
		"src/app/user.ts":               "export class User {}",
		"src/app/view.tsx":              "export class View {}",
		"src/app/widgets/index.ts":      "export class Widget {}",
		"src/core/index.ts":             "export class Core {}",
		"src/shared.ts":                 "export class Shared {}",
		"src/app/main.ts":               "import { User } from './user';\nimport { View } from './view.js';\nimport { Widget } from './widgets';\nimport { A } from '@app/user';\nimport { B } from '@app/missing';\nimport { C } from '@core';\nimport { D } from 'shared';\nimport React from 'react';\nimport { E } from '../../outside';\nexport class Main {}",
		"src/app/nested/package.json":   `{"name": "nested"}`,
		"src/app/nested/lib/thing.ts":   "export class Thing {}",
		"src/app/nested/lib/sibling.ts": "import { Core } from '@core';",
	})
	units := bindAll(t, project)
	main := units["src/app/main.ts"]
	if main.PackagePath != "@acme/web/src/app" || main.PackageContext != root {
		t.Fatalf("package = %q in %q", main.PackagePath, main.PackageContext)
	}
	if typ := main.Types[0]; typ.Package != "@acme/web/src/app" || typ.Module != "@acme/web/src/app/main" || typ.QualifiedName() != "@acme/web/src/app/main.Main" {
		t.Fatalf("type identity = %+v", typ)
	}
	join := func(path string) string { return filepath.Join(root, filepath.FromSlash(path)) }
	want := []string{
		join("src/app/user.ts"),
		join("src/app/view.tsx"),
		join("src/app/widgets/index.ts"),
		join("src/app/user.ts"),
		"", // no paths substitution exists: baseUrl, then an external package
		join("src/core/index.ts"),
		join("src/shared.ts"), // baseUrl
		"",                    // package
		join("outside"),
	}
	var got []string
	for _, imported := range main.Imports {
		got = append(got, imported.Path)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("import paths =\n%q\nwant\n%q", got, want)
	}
	if thing := units["src/app/nested/lib/thing.ts"]; thing.PackagePath != "nested/lib" || thing.PackageContext != join("src/app/nested") {
		t.Fatalf("nested project = %q in %q", thing.PackagePath, thing.PackageContext)
	}
	// The nearest tsconfig.json above a nested package still governs it.
	if sibling := units["src/app/nested/lib/sibling.ts"]; sibling.Imports[0].Path != join("src/core/index.ts") {
		t.Fatalf("nested paths import = %q", sibling.Imports[0].Path)
	}
}

// A catch-all paths pattern names project files only where they exist; other
// packages stay external and other modules still reach baseUrl.
func TestBindContextCatchAllPathsKeepsPackagesExternal(t *testing.T) {
	root := filepath.FromSlash("/repo/web")
	project := newProject(root, map[string]string{
		"tsconfig.json":      `{"compilerOptions": {"baseUrl": ".", "paths": {"*": ["node_modules/*", "src/types/*"]}}}`,
		"src/types/extra.ts": "export class Extra {}",
		"src/shared.ts":      "export class Shared {}",
		"src/main.ts":        "import React from 'react';\nimport { z } from 'zod';\nimport { Extra } from 'extra';\nimport { Shared } from 'src/shared';\nexport class Main { e: Extra; s: Shared; }",
	})
	main := bindAll(t, project)["src/main.ts"]
	want := []string{"", "", filepath.Join(root, "src", "types", "extra.ts"), filepath.Join(root, "src", "shared.ts")}
	var got []string
	for _, imported := range main.Imports {
		got = append(got, imported.Path)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("import paths =\n%q\nwant\n%q", got, want)
	}
	if got := bindings(main.Types[0]); got["React"] != "external:react#default" || got["z"] != "external:zod#z" {
		t.Fatalf("package bindings = %q", got)
	}
}

func TestBindContextNeverLeavesTheRepositoryForConfiguration(t *testing.T) {
	root := filepath.FromSlash("/repo/app")
	project := newProject(filepath.Dir(root), map[string]string{
		"app/tsconfig.json":       `{"extends": ["../../shared/tsconfig.json", "@tsconfig/node20/tsconfig.json"]}`,
		"app/src/a.ts":            "import { X } from 'x';",
		"../shared/tsconfig.json": `{"compilerOptions": {"baseUrl": "."}}`,
		"../shared/x.ts":          "",
	})
	project.boundry = filepath.FromSlash("/repo")
	unit := parse(t, filepath.Join(root, "src", "a.ts"), "import { X } from 'x';")
	BindContext(unit, project, nil)
	if unit.PackagePath != "app/src" || unit.Imports[0].Path != "" {
		t.Fatalf("package %q, path %q: configuration outside the repository must be ignored", unit.PackagePath, unit.Imports[0].Path)
	}
}

// A bare specifier naming a package.json of the repository resolves to that
// package's source like a workspace link would, never through node_modules.
func TestBindContextResolvesWorkspacePackages(t *testing.T) {
	root := filepath.FromSlash("/repo")
	units := bindAll(t, newProject(root, map[string]string{
		"package.json":               `{"name": "mono", "private": true}`,
		"packages/tsconfig.json":     `{"compilerOptions": {"customConditions": ["source"]}}`,
		"packages/app/tsconfig.json": `{"extends": "../tsconfig.json"}`,
		"packages/app/package.json":  `{"name": "@acme/app"}`,
		"packages/app/src/main.ts": `import { User } from '@acme/model';
import { Shape } from '@acme/model/types';
import { Util } from '@acme/util';
import { Legacy } from 'legacy';
import { Dup } from 'dup';
import { Hidden } from '@acme/hidden';
import React from 'react';
export class Main { user: User; shape: Shape; util: Util; legacy: Legacy; dup: Dup; hidden: Hidden }`,
		// Exports conditions apply in key order; custom ones only where the
		// importing project's tsconfig enables them.
		"packages/model/package.json": `{"name": "@acme/model", "exports": {
  ".": {"source": "./src/index.ts", "types": "./dist/index.d.ts", "default": "./dist/index.js"},
  "./*": {"source": "./src/*.js", "types": "./dist/*.d.ts"}}}`,
		"packages/model/src/index.ts": "export * from './user';",
		"packages/model/src/user.ts":  "export class User {}",
		"packages/model/src/types.ts": "export interface Shape {}",
		// Absent build output maps back through tsconfig outDir/rootDir.
		"packages/util/package.json":   `{"name": "@acme/util", "types": "dist/index.d.ts", "main": "dist/index.js"}`,
		"packages/util/tsconfig.json":  `{"compilerOptions": {"outDir": "dist", "rootDir": "src"}}`,
		"packages/util/src/index.ts":   "export class Util {}",
		"packages/legacy/package.json": `{"name": "legacy", "main": "lib/main.js"}`,
		"packages/legacy/lib/main.ts":  "export class Legacy {}",
		// A name two manifests claim, or a manifest in node_modules, is no
		// workspace package.
		"packages/dup-a/package.json":            `{"name": "dup"}`,
		"packages/dup-a/index.ts":                "export class Dup {}",
		"packages/dup-b/package.json":            `{"name": "dup"}`,
		"packages/dup-b/index.ts":                "export class Dup {}",
		"node_modules/@acme/hidden/package.json": `{"name": "@acme/hidden"}`,
		"node_modules/@acme/hidden/index.ts":     "export class Hidden {}",
		"tools/script.ts":                        "import { User } from '@acme/model';\nexport class Script { user: User }",
	}))
	got := bindings(units["packages/app/src/main.ts"].Types[0])
	want := map[string]string{
		"User":   "@acme/model/src/user.User",
		"Shape":  "@acme/model/src/types.Shape",
		"Util":   "@acme/util/src/index.Util",
		"Legacy": "legacy/lib/main.Legacy",
		"Dup":    "external:dup#Dup",
		"Hidden": "external:@acme/hidden#Hidden",
		"React":  "external:react#default",
	}
	if !maps.Equal(got, want) {
		t.Errorf("bindings = %v, want %v", got, want)
	}
	// Without the source condition the package's types and default targets
	// are absent build output, which no tsconfig maps back.
	if got := bindings(units["tools/script.ts"].Types[0]); got["User"] != "external:@acme/model#User" {
		t.Errorf("tools binding = %q, want the external package", got["User"])
	}
}

func TestBindContextWithoutProjectMarker(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "loose.ts")
	if err := os.WriteFile(path, []byte("export class Loose {}"), 0o644); err != nil {
		t.Fatal(err)
	}
	unit, err := ParseFile(path)
	if err != nil {
		t.Fatal(err)
	}
	BindContext(unit, WorkingTree{}, nil)
	if unit.PackageContext != directory || unit.PackagePath != filepath.Base(directory) || unit.Types[0].Module != filepath.Base(directory)+"/loose" {
		t.Fatalf("loose file bound to %q in %q (%+v)", unit.PackagePath, unit.PackageContext, unit.Types[0])
	}
}

func TestLinkBindsImportsReExportsAndAliases(t *testing.T) {
	root := filepath.FromSlash("/repo")
	units := bindAll(t, newProject(root, map[string]string{
		"package.json":      `{"name": "shop"}`,
		"models/user.ts":    "export class User {}\nexport interface Props {}\nclass Hidden {}\nexport type UserRef = User;",
		"models/address.ts": "export interface Address {}\nexport default class Geo {}",
		"models/role.ts":    "export enum Role { Admin }\nexport class Props {}",
		"models/index.ts":   "export * from './user';\nexport * from './role';\nexport { Address as Location } from './address';\nexport { default as Geo } from './address';\nexport * as roles from './role';",
		"models/cycle-a.ts": "export * from './cycle-b';\nexport class A {}",
		"models/cycle-b.ts": "export * from './cycle-a';\nexport class B {}",
		"services/local.ts": "import { User as Member } from '../models/user';\nexport { Member as Exported };\nexport default Member;",
		"services/service.ts": `import { Geo, User, Location, Props, roles, Hidden } from '../models';
import * as models from '../models';
import Default, { Exported } from './local';
import { B } from '../models/cycle-a';
import React from 'react';
import * as path from 'node:path';
type Alias = models.UserRef;
type Structural = { id: string };
type Chain = Alias;
export class Service {}`,
	}))
	service := units["services/service.ts"].Types[0]
	if service.Name != "Service" {
		service = units["services/service.ts"].Types[len(units["services/service.ts"].Types)-1]
	}
	got := bindings(service)
	want := map[string]string{
		"Geo":               "shop/models/address.Geo",
		"User":              "shop/models/user.User",
		"Location":          "shop/models/address.Address",
		"roles.Role":        "shop/models/role.Role",
		"roles.Props":       "shop/models/role.Props",
		"models.User":       "shop/models/user.User",
		"models.UserRef":    "shop/models/user.User",
		"models.Role":       "shop/models/role.Role",
		"models.Address":    "",
		"models.Location":   "shop/models/address.Address",
		"models.Geo":        "shop/models/address.Geo",
		"Default":           "shop/models/user.User",
		"Exported":          "shop/models/user.User",
		"B":                 "shop/models/cycle-b.B",
		"React":             "external:react#default",
		"path":              "external:node:path#",
		"Alias":             "shop/models/user.User",
		"Chain":             "shop/models/user.User",
		"roles":             "",
		"Props":             "",
		"Hidden":            "",
		"Structural":        "shop/services/service.Structural", // the alias itself
		"models.roles":      "",
		"models.roles.Role": "",
	}
	for alias, target := range want {
		if got[alias] != target {
			t.Errorf("binding %q = %q, want %q", alias, got[alias], target)
		}
	}
	// Props is exported by two export * modules: ambiguous, so unbound.
	if _, ok := got["models.Props"]; ok {
		t.Errorf("ambiguous export * name was bound: %q", got["models.Props"])
	}
	for _, unit := range units {
		for _, imported := range unit.Imports {
			if imported.Path != "" && !strings.HasPrefix(imported.Path, root) {
				t.Fatalf("unit import path escaped the project: %+v", imported)
			}
		}
	}
	if user := units["models/user.ts"]; len(user.Imports) != 0 {
		t.Fatalf("Link must keep unit imports: %+v", user.Imports)
	}
}

func TestLinkBindsExportedNamespacesAcrossFiles(t *testing.T) {
	units := bindAll(t, newProject(filepath.FromSlash("/repo"), map[string]string{
		"package.json": `{"name": "shop"}`,
		"order.ts": `export namespace NS {
  export class Inner {}
  export namespace Deep { export class D {} }
}
export namespace A.B { export class C {} }
export declare namespace Ambient { class Implicit {} }
export class Merged {}
export namespace Merged { export class Part {} }
namespace Hidden { export class X {} }
namespace Local { export class Y {} }
export { Local as Shown };`,
		"index.ts": "export * from './order';",
		"service.ts": `import { NS, A, Ambient, Merged, Shown, Hidden } from './index';
import * as order from './order';
type Ref = NS.Deep.D;
type ViaModule = order.NS.Inner;
export class Service {}`,
	}))
	var service model.Type
	for _, typ := range units["service.ts"].Types {
		if typ.Name == "Service" {
			service = typ
		}
	}
	got := bindings(service)
	want := map[string]string{
		"NS.Inner":          "shop/order.NS.Inner",
		"NS.Deep.D":         "shop/order.NS.Deep.D",
		"A.B.C":             "shop/order.A.B.C",
		"Ambient.Implicit":  "shop/order.Ambient.Implicit",
		"Merged":            "shop/order.Merged",
		"Merged.Part":       "shop/order.Merged.Part",
		"Shown.Y":           "shop/order.Local.Y",
		"order.NS.Inner":    "shop/order.NS.Inner",
		"order.NS.Deep.D":   "shop/order.NS.Deep.D",
		"order.Merged.Part": "shop/order.Merged.Part",
		"Ref":               "shop/order.NS.Deep.D",
		"ViaModule":         "shop/order.NS.Inner",
		"NS":                "",
		"Hidden.X":          "",
		"order.Hidden.X":    "",
	}
	for alias, target := range want {
		if got[alias] != target {
			t.Errorf("binding %q = %q, want %q", alias, got[alias], target)
		}
	}
}

// An enum member (E.Member) binds its enum, and an alias resolves its target
// from its own namespace outward before imports.
func TestLinkBindsEnumMembersAndScopesAliasesToTheirNamespace(t *testing.T) {
	units := bindAll(t, newProject(filepath.FromSlash("/repo"), map[string]string{
		"package.json": `{"name": "shop"}`,
		"action.ts":    "export enum ActionType { Add, Remove }\nexport class Real {}",
		"service.ts": `import { ActionType, Real } from './action';
import * as A from './action';
enum Local { X }
namespace NS {
  export enum Inner { Y }
  class Real {}
  export type R = Real;
  export type Member = ActionType.Add;
}
type Outer = Real;
export class Service {}`,
	}))
	got := bindings(typeNamed(t, units["service.ts"], "Service"))
	want := map[string]string{
		"ActionType.Add":      "shop/action.ActionType",
		"A.ActionType.Remove": "shop/action.ActionType",
		"Local.X":             "shop/service.Local",
		"NS.Inner.Y":          "shop/service.NS.Inner",
		"NS.R":                "shop/service.NS.Real",
		"NS.Member":           "shop/action.ActionType",
		"Outer":               "shop/action.Real",
		"ActionType.Missing":  "",
	}
	for alias, target := range want {
		if got[alias] != target {
			t.Errorf("binding %q = %q, want %q", alias, got[alias], target)
		}
	}
}

func TestLookupInfersExtensionsOfMissingModules(t *testing.T) {
	files := map[string]*model.SourceUnit{
		filepath.FromSlash("/p/a.tsx"):        {Path: "a"},
		filepath.FromSlash("/p/dir/index.ts"): {Path: "dir"},
	}
	for path, want := range map[string]string{"/p/a": "a", "/p/dir": "dir", "/p/a.tsx": "a", "/p/b": "", "": ""} {
		unit := Lookup(files, filepath.FromSlash(path))
		got := ""
		if unit != nil {
			got = unit.Path
		}
		if got != want {
			t.Errorf("Lookup(%q) = %q, want %q", path, got, want)
		}
	}
}

// layeredReExports is a project whose two modules per layer both re-export
// both modules of the next layer, so the paths from the first layer to the
// last double with every layer. extra adds or replaces files.
func layeredReExports(depth int, extra map[string]string) map[string]string {
	files := map[string]string{"package.json": `{"name": "layers"}`}
	for layer := range depth {
		for _, side := range []string{"a", "b"} {
			source := fmt.Sprintf("export class L%d%s {}\n", layer, strings.ToUpper(side))
			if layer+1 < depth {
				source += fmt.Sprintf("export * from './l%da';\nexport * from './l%db';\n", layer+1, layer+1)
			}
			files[fmt.Sprintf("l%d%s.ts", layer, side)] = source
		}
	}
	maps.Copy(files, extra)
	return files
}

func linkWithin(t *testing.T, limit time.Duration, files map[string]string) map[string]*model.SourceUnit {
	t.Helper()
	done := make(chan map[string]*model.SourceUnit, 1)
	go func() { done <- bindAll(t, newProject(filepath.FromSlash("/repo"), files)) }()
	select {
	case units := <-done:
		return units
	case <-time.After(limit):
		t.Fatalf("linking %d files did not finish within %v", len(files), limit)
		return nil
	}
}

func TestLinkCostDoesNotGrowWithTheNumberOfReExportPaths(t *testing.T) {
	const depth = 60
	last := fmt.Sprintf("L%dB", depth-1)
	entry := fmt.Sprintf("import { L0B, L30A, %s } from './l0a';\nexport class Entry {}", last)
	t.Run("acyclic", func(t *testing.T) {
		units := linkWithin(t, 10*time.Second, layeredReExports(depth, map[string]string{"entry.ts": entry}))
		got := bindings(units["entry.ts"].Types[0])
		for alias, want := range map[string]string{"L30A": "layers/l30a.L30A", last: fmt.Sprintf("layers/l%db.%s", depth-1, last)} {
			if got[alias] != want {
				t.Errorf("binding %q = %q, want %q", alias, got[alias], want)
			}
		}
		if _, bound := got["L0B"]; bound {
			t.Errorf("l0a does not export L0B, got %q", got["L0B"])
		}
	})
	t.Run("cyclic", func(t *testing.T) {
		// The last layer re-exports the first, which makes every module part
		// of one cycle that exports every name.
		closing := "export * from './l0a';\nexport * from './l0b';\n"
		units := linkWithin(t, 10*time.Second, layeredReExports(depth, map[string]string{
			"entry.ts":                      entry,
			fmt.Sprintf("l%da.ts", depth-1): fmt.Sprintf("export class L%dA {}\n", depth-1) + closing,
			fmt.Sprintf("l%db.ts", depth-1): fmt.Sprintf("export class %s {}\n", last) + closing,
			"other.ts":                      fmt.Sprintf("import { L0A, L1B } from './l%db';\nexport class Other {}", depth-1),
		}))
		got := bindings(units["entry.ts"].Types[0])
		for alias, want := range map[string]string{"L0B": "layers/l0b.L0B", "L30A": "layers/l30a.L30A", last: fmt.Sprintf("layers/l%db.%s", depth-1, last)} {
			if got[alias] != want {
				t.Errorf("binding %q = %q, want %q", alias, got[alias], want)
			}
		}
		got = bindings(units["other.ts"].Types[0])
		for alias, want := range map[string]string{"L0A": "layers/l0a.L0A", "L1B": "layers/l1b.L1B"} {
			if got[alias] != want {
				t.Errorf("binding %q = %q through the cycle, want %q", alias, got[alias], want)
			}
		}
	})
	t.Run("every module re-exports every other", func(t *testing.T) {
		const modules = 40
		files := map[string]string{"package.json": `{"name": "dense"}`, "entry.ts": "import { M0, M39 } from './m20';\nexport class Entry {}"}
		for i := range modules {
			source := fmt.Sprintf("export class M%d {}\n", i)
			for j := range modules {
				if j != i {
					source += fmt.Sprintf("export * from './m%d';\n", j)
				}
			}
			files[fmt.Sprintf("m%d.ts", i)] = source
		}
		got := bindings(linkWithin(t, 10*time.Second, files)["entry.ts"].Types[0])
		for alias, want := range map[string]string{"M0": "dense/m0.M0", "M39": "dense/m39.M39"} {
			if got[alias] != want {
				t.Errorf("binding %q = %q, want %q", alias, got[alias], want)
			}
		}
	})
}

func TestLinkBindsNamedReExportsThroughCycles(t *testing.T) {
	units := bindAll(t, newProject(filepath.FromSlash("/repo"), map[string]string{
		"package.json": `{"name": "ring"}`,
		"a.ts":         "export { B } from './b';\nexport class A {}",
		"b.ts":         "export { A } from './a';\nexport class B {}",
		// X is declared in hub, which star-exports spoke, which star-exports
		// hub and top; top reaches spoke again through a named re-export.
		"top.ts":    "export * from './hub';\nexport { X as Y } from './named';",
		"hub.ts":    "export * from './spoke';\nexport class X {}",
		"spoke.ts":  "export * from './hub';\nexport * from './top';\nexport * from './self';",
		"named.ts":  "export { X } from './spoke';",
		"self.ts":   "export * from './self';\nexport class Self {}",
		"entry.ts":  "import { A } from './b';\nimport { B } from './a';\nimport { X, Y, Self } from './top';\nexport class Entry {}",
		"unused.ts": "export { Missing } from './a';",
	}))
	got := bindings(units["entry.ts"].Types[0])
	for alias, want := range map[string]string{"A": "ring/a.A", "B": "ring/b.B", "X": "ring/hub.X", "Y": "ring/hub.X", "Self": "ring/self.Self"} {
		if got[alias] != want {
			t.Errorf("binding %q = %q, want %q", alias, got[alias], want)
		}
	}
}
