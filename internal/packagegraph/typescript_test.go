package packagegraph

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/typescript"
)

func TestTypeScriptPackageGraphResolvesModulesAndExternals(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"package.json":              `{"name": "shop"}`,
		"tsconfig.json":             `{"compilerOptions": {"paths": {"@models/*": ["src/models/*"]}}}`,
		"src/models/user.ts":        "export class User {}\nexport class Props {}",
		"src/models/index.ts":       "export * from './user';\nexport { Local };\nclass Local {}",
		"src/services/service.ts":   "import { User } from '../models';\nimport { Props } from '@models/user';\nimport React from 'react';\nimport { Missing } from './missing';\nimport './styles.css';\nexport class Service extends React.Component { user: User; props?: Props; other: Missing; }",
		"src/services/sibling.ts":   "export class Sibling { props: Props }",
		"src/services/unrelated.ts": "export class Props {}",
	}
	var sources []Source
	var units []*model.SourceUnit
	for relative, content := range files {
		path := filepath.Join(root, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for relative, content := range files {
		if filepath.Ext(relative) != ".ts" {
			continue
		}
		unit, err := typescript.ParseSource(filepath.Join(root, filepath.FromSlash(relative)), []byte(content))
		if err != nil {
			t.Fatal(err)
		}
		typescript.BindContext(unit, typescript.WorkingTree{Root: root}, nil)
		units = append(units, unit)
		sources = append(sources, Source{Context: unit.PackageContext, Unit: unit})
	}
	typescript.Link(units)
	graph, err := Build(sources, Both)
	if err != nil {
		t.Fatal(err)
	}
	services := PackageID{Language: "typescript", Context: root, Name: "shop/src/services"}
	models := PackageID{Language: "typescript", Context: root, Name: "shop/src/models"}
	react := PackageID{Language: "typescript", Context: root, Name: "react"}
	internal := goDependency(t, graph, services, models)
	if len(internal.Imports) != 2 || len(internal.TypeRelations) != 2 {
		t.Fatalf("services -> models = %d imports, relations %#v", len(internal.Imports), internal.TypeRelations)
	}
	for _, relation := range internal.TypeRelations {
		if relation.To != "shop/src/models/user.User" && relation.To != "shop/src/models/user.Props" {
			t.Fatalf("relation target = %q", relation.To)
		}
	}
	external := goDependency(t, graph, services, react)
	if len(external.TypeRelations) != 1 || external.TypeRelations[0].To != "react.Component" {
		t.Fatalf("services -> react = %#v", external)
	}
	service := filepath.Join(root, "src", "services", "service.ts")
	goDiagnostic(t, graph, service, "./missing", Unresolved)
	goDiagnostic(t, graph, service, "./styles.css", Unresolved)
	// Sibling's Props is neither declared nor imported in its own file; the
	// same-directory declaration in unrelated.ts must not bind it.
	goDiagnostic(t, graph, filepath.Join(root, "src", "services", "sibling.ts"), "Props", Unresolved)
	for _, dependency := range graph.Dependencies {
		if dependency.From == models {
			t.Fatalf("local export lists must not create dependencies: %#v", dependency)
		}
	}
}

// References to type aliases of unions, object and primitive types bind the
// alias's package: they are dependencies, not unresolved names.
func TestTypeScriptPackageGraphBindsStructuralAliases(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"package.json":         `{"name": "app"}`,
		"src/domain/task.ts":   "export type Status = 'todo' | 'done';\nexport type Id = string;\nexport interface Task { id: Id; status: Status; }",
		"src/ui/badge.ts":      "import { Status } from '../domain/task';\nexport class Badge { status: Status; missing: Gone; }",
		"src/ui/namespaced.ts": "export namespace NS { export type Shape = { x: number }; export class Box { shape: Shape } }",
	}
	var sources []Source
	var units []*model.SourceUnit
	for relative, content := range files {
		path := filepath.Join(root, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if filepath.Ext(relative) != ".ts" {
			continue
		}
		unit, err := typescript.ParseSource(path, []byte(content))
		if err != nil {
			t.Fatal(err)
		}
		units = append(units, unit)
	}
	for _, unit := range units {
		typescript.BindContext(unit, typescript.WorkingTree{Root: root}, nil)
		sources = append(sources, Source{Context: unit.PackageContext, Unit: unit})
	}
	typescript.Link(units)
	graph, err := Build(sources, DeclaredTypes)
	if err != nil {
		t.Fatal(err)
	}
	ui := PackageID{Language: "typescript", Context: root, Name: "app/src/ui"}
	domain := PackageID{Language: "typescript", Context: root, Name: "app/src/domain"}
	if edge := goDependency(t, graph, ui, domain); len(edge.TypeRelations) != 1 || edge.TypeRelations[0].To != "app/src/domain/task.Status" {
		t.Fatalf("ui -> domain = %#v", edge.TypeRelations)
	}
	if len(graph.Diagnostics) != 1 || graph.Diagnostics[0].Reference != "Gone" {
		t.Fatalf("diagnostics = %+v", graph.Diagnostics)
	}
}
