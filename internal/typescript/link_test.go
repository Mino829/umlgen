package typescript

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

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
		BindContext(unit, project)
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
		join("src/app/missing"), // a matching paths pattern stays a project path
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
	BindContext(unit, project)
	if unit.PackagePath != "app/src" || unit.Imports[0].Path != "" {
		t.Fatalf("package %q, path %q: configuration outside the repository must be ignored", unit.PackagePath, unit.Imports[0].Path)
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
	BindContext(unit, WorkingTree{})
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
		"Structural":        "",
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
