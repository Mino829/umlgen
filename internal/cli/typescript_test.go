package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func typeScriptFixture() string {
	return filepath.Join("..", "..", "testdata", "typescript", "compatibility")
}

func TestTypeScriptFixtureGoldenDiagrams(t *testing.T) {
	root := typeScriptFixture()
	for _, test := range []struct {
		golden string
		args   []string
		stdout []string
	}{
		{"class-diagram.puml", []string{"class", "--hide-fields", "--hide-methods", "--show-relation-labels"},
			[]string{"Found 10 TypeScript files", "Detected 8 classes and 5 interfaces"}},
		{"package-diagram.puml", []string{"package", "--dependency-source", "both"},
			[]string{"Found 10 TypeScript files", "Selected 6 packages and 7 dependencies"}},
	} {
		t.Run(test.golden, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), test.golden)
			result := packageCLISuccess(t, append(test.args, filepath.Join(root, "project"), "--no-cache", "-o", out)...)
			if result.stderr != "" {
				t.Fatalf("stderr = %s", result.stderr)
			}
			for _, want := range test.stdout {
				if !strings.Contains(result.stdout, want) {
					t.Fatalf("stdout lacks %q:\n%s", want, result.stdout)
				}
			}
			want := strings.ReplaceAll(packageCLIRead(t, filepath.Join(root, "expected", test.golden)), "\r\n", "\n")
			if got := packageCLIRead(t, out); got != want {
				t.Fatalf("diagram does not match golden file\n--- got ---\n%s\n--- want ---\n%s", got, want)
			}
		})
	}
}

func TestTypeScriptLiteralTypesDoNotCreateRelationships(t *testing.T) {
	root := t.TempDir()
	t.Setenv("UMLGEN_CACHE_DIR", filepath.Join(t.TempDir(), "cache"))
	packageCLIWrite(t, filepath.Join(root, "package.json"), `{"name":"app"}`)
	packageCLIWrite(t, filepath.Join(root, "models", "types.ts"), `
export class Customer {}
export class Address {}
export class Actual { id: string }
`)
	packageCLIWrite(t, filepath.Join(root, "service", "events.ts"), `
import { Customer, Address, Actual } from "../models/types";
declare const UnknownKey: unique symbol;
export interface Events {
    tag: "Customer" | 'UnknownTag';
    meta: { Customer?: Actual; "Address": Actual; [UnknownKey]: number };
    path: `+"`Address/${Actual['id']}/Customer`"+`;
    transform(value: "Customer" | Actual): 'Address' | Actual;
}
`)

	for _, mode := range []struct {
		name  string
		flags []string
	}{
		{"cold", nil},
		{"warm", nil},
		{"uncached", []string{"--no-cache"}},
	} {
		t.Run(mode.name, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "class.puml")
			args := []string{"class", root, "--language", "typescript", "--explain", "-o", out}
			class := packageCLISuccess(t, append(args, mode.flags...)...)
			for _, want := range []string{
				`app/service/events.Events -> app/models/types.Actual [field, label="meta"`,
				`app/service/events.Events -> app/models/types.Actual [field, label="path"`,
				`app/service/events.Events -> app/models/types.Actual [parameter, label="transform(value)"`,
				`app/service/events.Events -> app/models/types.Actual [return, label="transform"`,
			} {
				if !strings.Contains(class.stdout, want) {
					t.Errorf("explanation lacks %q:\n%s", want, class.stdout)
				}
			}
			diagram := packageCLIRead(t, out)
			if !strings.Contains(diagram, "tag: <U+0022>Customer<U+0022>") {
				t.Errorf("literal value disappeared from the displayed type:\n%s", diagram)
			}
			if strings.Contains(class.stdout, "Events -> app/models/types.Customer") ||
				strings.Contains(class.stdout, "Events -> app/models/types.Address") ||
				strings.Contains(class.stdout, "Events [field, unresolved]") {
				t.Errorf("literal text became a relationship or diagnostic:\n%s", class.stdout)
			}
		})
	}

	out := filepath.Join(t.TempDir(), "package.puml")
	packageCLISuccess(t, "package", root, "--language", "typescript", "--dependency-source", "declared-types", "-o", out)
	packageCLIRequireEdge(t, packageCLIRead(t, out), "app/service", "app/models", 4, 0)
}

// Type-only star exports, enum member types, names that only label function
// parameters, mapped type keys, tuple members or type predicates, and names
// declared in a namespace resolve as TypeScript scopes them.
func TestTypeScriptStarTypeExportsEnumMembersAndNamespaceScopes(t *testing.T) {
	root := t.TempDir()
	packageCLIWrite(t, filepath.Join(root, "package.json"), `{"name":"app"}`)
	packageCLIWrite(t, filepath.Join(root, "types", "model.ts"), `
export class HttpClient {}
export class Item {}
export enum ActionType { Add, Remove }
export class Real {}
`)
	packageCLIWrite(t, filepath.Join(root, "types", "index.ts"), `
export type * from "./model";
export /* types only */ type * as M from "./model";
`)
	packageCLIWrite(t, filepath.Join(root, "src", "use.ts"), `
import { HttpClient, Item, ActionType } from "../types/index";
import type { M } from "../types/index";
import * as A from "../types/model";
const text = "export type * from './missing'";
enum Local { X }
export class Svc {
    callback: (http: number, ...Item: string[]) => void;
    renamed: (HttpClient: number) => void;
    keys: { [Item in keyof Svc]: Item };
    pair: [Item: number];
    check(value: unknown): value is Svc { return true; }
    client: M.HttpClient;
}
export interface AddAction { type: ActionType.Add; local: Local.X; remove: A.ActionType.Remove }
namespace NS {
    export class Item {}
    type R = Real;
    class Real {}
    class Holder { item: Item; r: R }
}
type Outer = NS.Item;
class User { o: Outer }
`)
	out := filepath.Join(t.TempDir(), "class.puml")
	class := packageCLISuccess(t, "class", root, "--language", "typescript", "--explain", "--no-cache", "-o", out)
	var got []string
	for _, line := range strings.Split(class.stdout, "\n") {
		if strings.Contains(line, " -> ") || strings.Contains(line, "unresolved") {
			got = append(got, line)
		}
	}
	want := []string{
		`app/src/use.AddAction -> app/src/use.Local [field, label="local", multiplicity=1]`,
		`app/src/use.AddAction -> app/types/model.ActionType [field, label="remove", multiplicity=1]`,
		`app/src/use.AddAction -> app/types/model.ActionType [field, label="type", multiplicity=1]`,
		`app/src/use.NS.Holder -> app/src/use.NS.Item [field, label="item", multiplicity=1]`,
		`app/src/use.NS.Holder -> app/src/use.NS.Real [field, label="r", multiplicity=1]`,
		// keyof Svc and the predicate value is Svc name Svc itself: drawn as
		// self-associations, while the mapped key and tuple label stay names.
		`app/src/use.Svc -> app/src/use.Svc [field, label="keys", multiplicity=1]`,
		`app/src/use.Svc -> app/src/use.Svc [return, label="check", multiplicity=1]`,
		`app/src/use.Svc -> app/types/model.HttpClient [field, label="client", multiplicity=1]`,
		`app/src/use.User -> app/src/use.NS.Item [field, label="o", multiplicity=1]`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("relations =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	out = filepath.Join(t.TempDir(), "package.puml")
	packageCLISuccess(t, "package", root, "--language", "typescript", "--dependency-source", "declared-types", "--no-cache", "-o", out)
	packageCLIRequireEdge(t, packageCLIRead(t, out), "app/src", "app/types", 3, 0)
}

func TestTypeScriptAutoDetectionAndExcludedFiles(t *testing.T) {
	root := t.TempDir()
	packageCLIWrite(t, filepath.Join(root, "tsconfig.json"), "{}")
	packageCLIWrite(t, filepath.Join(root, "src", "a.ts"), "export class A {}")
	packageCLIWrite(t, filepath.Join(root, "src", "b.tsx"), "export class B { a?: import('./a').A }")
	packageCLIWrite(t, filepath.Join(root, "src", "types.d.ts"), "declare class Ambient {}")
	packageCLIWrite(t, filepath.Join(root, "src", "a.test.ts"), "class ATest {}")
	packageCLIWrite(t, filepath.Join(root, "src", "b.spec.tsx"), "class BSpec {}")
	out := filepath.Join(t.TempDir(), "class.puml")
	result := packageCLISuccess(t, "class", root, "--no-cache", "-o", out)
	if !strings.Contains(result.stdout, "Found 2 TypeScript files") {
		t.Fatalf("stdout = %s", result.stdout)
	}
	diagram := packageCLIRead(t, out)
	for _, unwanted := range []string{"Ambient", "ATest", "BSpec"} {
		if strings.Contains(diagram, unwanted) {
			t.Fatalf("excluded declaration %s was drawn:\n%s", unwanted, diagram)
		}
	}
	if !strings.Contains(diagram, `package "`+filepath.Base(root)+`<U+002F>src"`) {
		t.Fatalf("directory package missing:\n%s", diagram)
	}
}

func TestTypeScriptComponentDiagram(t *testing.T) {
	definition := filepath.Join(t.TempDir(), "architecture.yaml")
	packageCLIWrite(t, definition, `version: 1
components:
  - name: Domain
    match:
      - language: typescript
        package_prefix: shop/src/domain
  - name: Application
    match:
      - language: typescript
        package_prefix: shop/src/services
  - name: Shared
    match:
      - language: typescript
        package_prefix: shop/src/shared
`)
	out := filepath.Join(t.TempDir(), "component.puml")
	result := packageCLISuccess(t, "component", filepath.Join(typeScriptFixture(), "project"), "--boundary-config", definition, "--no-cache", "-o", out)
	if !strings.Contains(result.stdout, "Configured components: 3") {
		t.Fatalf("stdout = %s", result.stdout)
	}
	diagram := packageCLIRead(t, out)
	for _, want := range []string{
		`component "Application\n1 source packages" as C0`,
		`component "Domain\n1 source packages" as C1`,
		`component "Shared\n1 source packages" as C2`,
		"C0 --> C1 : source package dependencies\\ntype records 5; import declarations 2",
		"C1 --> C2 : source package dependencies\\ntype records 3; import declarations 2",
	} {
		if !strings.Contains(diagram, want) {
			t.Fatalf("component diagram lacks %q:\n%s", want, diagram)
		}
	}
}

func TestTypeScriptGitDiffs(t *testing.T) {
	root := t.TempDir()
	runGit(t, root, "init")
	runGit(t, root, "config", "user.email", "umlgen@example.test")
	runGit(t, root, "config", "user.name", "umlgen test")
	packageCLIWrite(t, filepath.Join(root, "package.json"), `{"name": "app"}`)
	// Snapshots read tsconfig.json and the configuration it extends from Git.
	packageCLIWrite(t, filepath.Join(root, "tsconfig.json"), `{"extends": "./config/base"}`)
	packageCLIWrite(t, filepath.Join(root, "config", "base.json"), `{"compilerOptions": {"paths": {"@model/*": ["../model/*"]}}}`)
	packageCLIWrite(t, filepath.Join(root, "model", "user.ts"), "export class User {}")
	packageCLIWrite(t, filepath.Join(root, "model", "legacy.ts"), "export class Legacy {}")
	packageCLIWrite(t, filepath.Join(root, "model", "index.ts"), "export * from './user';\nexport * from './legacy';")
	packageCLIWrite(t, filepath.Join(root, "service", "service.ts"), "import { User, Legacy } from '../model';\nexport class Service { user: User; legacy?: Legacy; }")
	runGit(t, root, "add", ".")
	runGit(t, root, "commit", "-m", "base")
	if err := os.Remove(filepath.Join(root, "model", "legacy.ts")); err != nil {
		t.Fatal(err)
	}
	packageCLIWrite(t, filepath.Join(root, "model", "index.ts"), "export * from './user';")
	packageCLIWrite(t, filepath.Join(root, "model", "order.ts"), "import { User } from '@model/user';\nexport class Order { owner: User; }")
	packageCLIWrite(t, filepath.Join(root, "service", "service.ts"), "import { User } from '../model';\nimport { Order } from '@model/order';\nexport class Service { user: User; orders: Order[]; }")
	t.Chdir(root)

	out := filepath.Join(root, "changes.puml")
	packageCLISuccess(t, "diff", "HEAD", "--no-cache", "-o", out)
	diagram := packageCLIRead(t, out)
	for _, want := range []string{
		`class "Legacy" as T_app_model_legacy_Legacy #lightcoral`,
		`class "Order" as T_app_model_order_Order #palegreen`,
		`class "Service" as T_app_service_service_Service #lightyellow`,
		`T_app_model_order_Order --> "1" T_app_model_user_User`,
		`T_app_service_service_Service --> "*" T_app_model_order_Order`,
	} {
		if !strings.Contains(diagram, want) {
			t.Fatalf("class diff lacks %q:\n%s", want, diagram)
		}
	}

	runGit(t, root, "add", ".")
	runGit(t, root, "commit", "-m", "change")
	packageOut := filepath.Join(root, "package-changes.puml")
	packageCLISuccess(t, "diff", "HEAD~1", "--diagram", "package", "--dependency-source", "both", "--no-cache", "-o", packageOut)
	if diagram := packageCLIRead(t, packageOut); !strings.Contains(diagram, `app<U+002F>service\n[unchanged context]`) ||
		!strings.Contains(diagram, "[modified evidence; edge retained]") {
		t.Fatalf("package diff:\n%s", diagram)
	}
	report := packageCLISuccess(t, "diff", "HEAD~1", "--report", "relationships", "--no-cache")
	for _, want := range []string{
		"Class relationship changes (TypeScript)",
		"added app/model/order.Order -> app/model/user.User [field]",
		"added app/service/service.Service -> app/model/order.Order [field]",
		"removed app/service/service.Service -> app/model/legacy.Legacy [field]",
	} {
		if !strings.Contains(report.stdout, want) {
			t.Fatalf("relationship report lacks %q:\n%s", want, report.stdout)
		}
	}
}

// Bare imports of the repository's own packages bind to their sources, in the
// working tree and in Git snapshots; absent build output named by the
// manifest maps back through the package's tsconfig.
func TestTypeScriptWorkspacePackages(t *testing.T) {
	root := t.TempDir()
	runGit(t, root, "init")
	runGit(t, root, "config", "user.email", "umlgen@example.test")
	runGit(t, root, "config", "user.name", "umlgen test")
	packageCLIWrite(t, filepath.Join(root, "package.json"), `{"name": "mono", "private": true}`)
	packageCLIWrite(t, filepath.Join(root, "packages", "model", "package.json"), `{"name": "@acme/model", "types": "./dist/index.d.ts"}`)
	packageCLIWrite(t, filepath.Join(root, "packages", "model", "tsconfig.json"), `{"compilerOptions": {"outDir": "dist"}, "include": ["src"]}`)
	packageCLIWrite(t, filepath.Join(root, "packages", "model", "src", "index.ts"), "export * from './user';")
	packageCLIWrite(t, filepath.Join(root, "packages", "model", "src", "user.ts"), "export class User {}")
	packageCLIWrite(t, filepath.Join(root, "packages", "app", "package.json"), `{"name": "@acme/app"}`)
	packageCLIWrite(t, filepath.Join(root, "packages", "app", "src", "service.ts"), "import { User } from '@acme/model';\nexport class Service { user: User; }")
	runGit(t, root, "add", ".")
	runGit(t, root, "commit", "-m", "base")
	t.Chdir(root)

	class := packageCLISuccess(t, "class", "packages", "--language", "typescript", "--explain", "--no-cache", "-o", filepath.Join(t.TempDir(), "class.puml"))
	if want := `@acme/app/src/service.Service -> @acme/model/src/user.User [field, label="user", multiplicity=1]`; !strings.Contains(class.stdout, want) {
		t.Fatalf("class explanation lacks %q:\n%s", want, class.stdout)
	}
	out := filepath.Join(t.TempDir(), "package.puml")
	packageCLISuccess(t, "package", "packages", "--language", "typescript", "--dependency-source", "both", "--no-cache", "-o", out)
	packageCLIRequireEdge(t, packageCLIRead(t, out), "@acme/app/src", "@acme/model/src", 1, 1)

	packageCLIWrite(t, filepath.Join(root, "packages", "model", "src", "owner.ts"), "export class Owner {}")
	packageCLIWrite(t, filepath.Join(root, "packages", "model", "src", "index.ts"), "export * from './user';\nexport * from './owner';")
	packageCLIWrite(t, filepath.Join(root, "packages", "app", "src", "service.ts"), "import { User, Owner } from '@acme/model';\nexport class Service { user: User; owner: Owner; }")
	runGit(t, root, "add", ".")
	runGit(t, root, "commit", "-m", "owner")
	report := packageCLISuccess(t, "diff", "HEAD~1", "--report", "relationships", "--no-cache")
	if want := "added @acme/app/src/service.Service -> @acme/model/src/owner.Owner [field]"; !strings.Contains(report.stdout, want) || strings.Contains(report.stdout, "user.User") {
		t.Fatalf("relationship report should add only %q:\n%s", want, report.stdout)
	}
}

func TestTypeScriptSemanticDiagramsAreUnsupported(t *testing.T) {
	root := t.TempDir()
	packageCLIWrite(t, filepath.Join(root, "flow.ts"), "export function run() {}")
	definition := filepath.Join(root, "machine.yaml")
	packageCLIWrite(t, definition, "version: 1\ntype: Connection\nfield: phase\ninitial: closed\nstates:\n  - name: closed\n    value: CLOSED\n  - name: open\n    value: OPEN\ntransitions:\n  - from: closed\n    to: open\n    event: Connect\n")
	for _, args := range [][]string{
		{"sequence", root, "--entry=run"},
		{"activity", root, "--function=run"},
		{"state", root, "--state-config", definition},
	} {
		for _, selection := range []string{"--language=typescript", "--language=auto"} {
			result := packageCLIRun(append(args, selection, "-o", filepath.Join(t.TempDir(), "out.puml"))...)
			want := args[0] + " diagrams do not support TypeScript sources; supported languages: java and go"
			if result.code != exitArgs || result.err == nil || result.err.Error() != want {
				t.Fatalf("%s %s: code=%d err=%v, want exit %d and %q", args[0], selection, result.code, result.err, exitArgs, want)
			}
		}
	}
}

func TestWatchTypeScriptScopeAndProjectFiles(t *testing.T) {
	root := watchTestRoot(t)
	t.Chdir(root)
	packageCLIWrite(t, "src/a.ts", "export class A {}")
	packageCLIWrite(t, "src/b.tsx", "export class B {}")
	packageCLIWrite(t, "src/types.d.ts", "declare class Ambient {}")
	packageCLIWrite(t, "src/a.test.ts", "class ATest {}")
	plan := watchTestPlan(t, watchTestRequest(t, "src", "--language", "typescript"))
	for path, want := range map[string]bool{
		"src/a.ts": true, "src/b.tsx": true, "src/types.d.ts": false, "src/a.test.ts": false,
		"tsconfig.json": true, "package.json": true, "src/tsconfig.json": true,
	} {
		if _, observed := plan.snapshot[filepath.Join(root, path)]; observed != want {
			t.Errorf("watch observes %s = %v, want %v", path, observed, want)
		}
	}
	packageCLIWrite(t, "tsconfig.json", `{"compilerOptions": {"baseUrl": "."}}`)
	if changed := watchTestPlan(t, watchTestRequest(t, "src", "--language", "typescript")); changed.snapshot[filepath.Join(root, "tsconfig.json")] == plan.snapshot[filepath.Join(root, "tsconfig.json")] {
		t.Fatal("tsconfig.json changes were not observed")
	}
}
