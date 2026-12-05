package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func pythonFixture() string {
	return filepath.Join("..", "..", "testdata", "python", "compatibility")
}

func TestPythonFixtureGoldenDiagrams(t *testing.T) {
	t.Setenv("UMLGEN_CACHE_DIR", filepath.Join(t.TempDir(), "cache"))
	project := filepath.Join(pythonFixture(), "project")
	for _, golden := range []struct {
		name string
		args []string
	}{
		{"class-diagram.puml", []string{"class", project, "--show-relation-labels"}},
		{"package-diagram.puml", []string{"package", project, "--dependency-source", "both", "--external", "show"}},
	} {
		t.Run(golden.name, func(t *testing.T) {
			// The second run reads every unit from the syntax cache.
			for _, cache := range []string{"--no-cache", "--quiet"} {
				out := filepath.Join(t.TempDir(), golden.name)
				result := packageCLISuccess(t, append(golden.args, cache, "-o", out)...)
				if result.stderr != "" {
					t.Fatalf("stderr = %s", result.stderr)
				}
				if cache == "--no-cache" && !strings.Contains(result.stdout, "Found 8 Python files") {
					t.Fatalf("stdout = %s", result.stdout)
				}
				want := strings.ReplaceAll(packageCLIRead(t, filepath.Join(pythonFixture(), "expected", golden.name)), "\r\n", "\n")
				if got := packageCLIRead(t, out); got != want {
					t.Fatalf("%s does not match golden file\n--- got ---\n%s\n--- want ---\n%s", golden.name, got, want)
				}
			}
		})
	}
}

func TestPythonClassExplainReportsInferredAndUnresolved(t *testing.T) {
	root := t.TempDir()
	packageCLIWrite(t, filepath.Join(root, "pyproject.toml"), "")
	packageCLIWrite(t, filepath.Join(root, "app", "__init__.py"), "")
	packageCLIWrite(t, filepath.Join(root, "app", "service.py"), `from datetime import datetime
from .store import Store


class Service:
    def __init__(self) -> None:
        self.store = Store()
        self.started: datetime = datetime.now()
`)
	packageCLIWrite(t, filepath.Join(root, "app", "store.py"), "class Store:\n    pass\n")
	result := packageCLISuccess(t, "class", root, "--language", "python", "--no-cache", "--explain", "-o", filepath.Join(root, "out.puml"))
	for _, want := range []string{
		"Language: Python",
		"app.service.Service -> app.store.Store [field, label=\"store\", multiplicity=1]",
		"Inferred attribute store: assigned a Store value",
		`app.service.Service [field, unresolved]: reference="datetime"`,
	} {
		if !strings.Contains(result.stdout, want) {
			t.Errorf("explanation lacks %q:\n%s", want, result.stdout)
		}
	}
}

func TestPythonBaseLookupUsesOuterScope(t *testing.T) {
	root := t.TempDir()
	packageCLIWrite(t, filepath.Join(root, "app", "__init__.py"), "")
	packageCLIWrite(t, filepath.Join(root, "app", "base.py"), "class Config: pass\n")
	packageCLIWrite(t, filepath.Join(root, "app", "service.py"), `from .base import Config

class Service(Config):
    class Config: pass
    options: Config

class Container:
    class Base: pass
    class Child(Base):
        class Base: pass

class Missing(OnlyInner):
    class OnlyInner: pass
    value: OnlyInner
`)

	classOutput := filepath.Join(root, "class.puml")
	class := packageCLISuccess(t, "class", root, "--language", "python", "--no-cache", "--explain", "-o", classOutput)
	diagram := packageCLIRead(t, classOutput)
	for _, want := range []string{
		"T_app_base_Config <|-- T_app_service_Service\n",
		`T_app_service_Service --> "1" T_app_service_Service_Config`,
		"T_app_service_Container_Base <|-- T_app_service_Container_Child\n",
		`T_app_service_Missing --> "1" T_app_service_Missing_OnlyInner`,
	} {
		if !strings.Contains(diagram, want) {
			t.Errorf("class diagram lacks %q:\n%s", want, diagram)
		}
	}
	const unresolved = `app.service.Missing [inheritance, unresolved]: reference="OnlyInner"`
	if !strings.Contains(class.stdout, unresolved) || strings.Contains(diagram, "T_app_service_Missing_OnlyInner <|--") {
		t.Errorf("base present only in the class body was not left unresolved:\n%s\n%s", class.stdout, diagram)
	}

	packageOutput := filepath.Join(root, "package.puml")
	pkg := packageCLISuccess(t, "package", root, "--language", "python", "--no-cache", "--explain", "--dependency-source", "declared-types", "-o", packageOutput)
	diagram = packageCLIRead(t, packageOutput)
	packageCLIRequireEdge(t, diagram, "app.service", "app.base", 1, 0)
	const declared = "Declared-type relation: app.service.Service -> app.base.Config [inheritance]"
	if !strings.Contains(pkg.stdout, declared) || !strings.Contains(diagram, "Selected-scope diagnostics: unresolved=1;") {
		t.Errorf("package diagram did not distinguish base and body references:\n%s\n%s", pkg.stdout, diagram)
	}
}

func TestPythonLiteralValuesDoNotCreateRelationships(t *testing.T) {
	root := t.TempDir()
	packageCLIWrite(t, filepath.Join(root, "app", "__init__.py"), "")
	packageCLIWrite(t, filepath.Join(root, "app", "models.py"), "from enum import Enum\nclass Customer(Enum): VALUE = 1\nclass Actual: pass\n")
	packageCLIWrite(t, filepath.Join(root, "app", "events.py"), `from .models import Customer, Actual
from typing import Literal
from typing_extensions import Literal as L
import typing as t

class Events:
    tag: Literal["Customer", "UnknownTag"]
    other: t.Literal[Customer.VALUE, '''UnknownValue]''']
    payload: L["Customer]\"UnknownValue"] | Actual
    forward: "Actual"
`)
	out := filepath.Join(t.TempDir(), "class.puml")
	class := packageCLISuccess(t, "class", root, "--language", "python", "--no-cache", "--explain", "-o", out)
	for _, label := range []string{"payload", "forward"} {
		want := `app.events.Events -> app.models.Actual [field, label="` + label + `"`
		if !strings.Contains(class.stdout, want) {
			t.Errorf("explanation lacks %q:\n%s", want, class.stdout)
		}
	}
	if strings.Contains(class.stdout, "Events -> app.models.Customer") || strings.Contains(class.stdout, "Events [field, unresolved]") {
		t.Errorf("literal text became a relationship or diagnostic:\n%s", class.stdout)
	}
	if diagram := packageCLIRead(t, out); !strings.Contains(diagram, "tag: Literal<U+005B><U+0022>Customer<U+0022>") {
		t.Errorf("literal value disappeared from the displayed type:\n%s", diagram)
	}

	out = filepath.Join(t.TempDir(), "package.puml")
	packageCLISuccess(t, "package", root, "--language", "python", "--no-cache", "--dependency-source", "declared-types", "-o", out)
	packageCLIRequireEdge(t, packageCLIRead(t, out), "app.events", "app.models", 2, 0)
}

func TestPythonComponentDiagram(t *testing.T) {
	root := t.TempDir()
	packageCLIWrite(t, filepath.Join(root, "pyproject.toml"), "")
	packageCLIWrite(t, filepath.Join(root, "shop", "__init__.py"), "")
	packageCLIWrite(t, filepath.Join(root, "shop", "api", "__init__.py"), "")
	packageCLIWrite(t, filepath.Join(root, "shop", "api", "handlers.py"), "from shop.store.repository import Repository\n\n\nclass Handler:\n    repository: Repository\n")
	packageCLIWrite(t, filepath.Join(root, "shop", "store", "__init__.py"), "")
	packageCLIWrite(t, filepath.Join(root, "shop", "store", "repository.py"), "class Repository:\n    pass\n")
	definition := filepath.Join(root, "architecture.yaml")
	packageCLIWrite(t, definition, `version: 1
components:
  - name: API
    match:
      - language: python
        package_prefix: shop.api
    requires: [Storage]
  - name: Storage
    match:
      - language: python
        package_prefix: shop.store
    provides: [Storage]
`)
	output := filepath.Join(t.TempDir(), "component.puml")
	packageCLISuccess(t, "component", root, "--boundary-config", definition, "--no-cache", "--quiet", "-o", output)
	diagram := packageCLIRead(t, output)
	for _, want := range []string{`component "API\n2 source packages"`, `component "Storage\n2 source packages"`, "C0 --> C1 : source package dependencies\\ntype records 1; import declarations 1"} {
		if !strings.Contains(diagram, want) {
			t.Errorf("component diagram lacks %q:\n%s", want, diagram)
		}
	}
}

func pythonDiffRepository(t *testing.T) (root, base string) {
	t.Helper()
	root = packageDiffRepo(t, "python")
	packageCLIWrite(t, filepath.Join(root, "pyproject.toml"), "")
	packageCLIWrite(t, filepath.Join(root, "app", "__init__.py"), "")
	packageCLIWrite(t, filepath.Join(root, "app", "model.py"), "class Item:\n    pass\n\n\nclass Order:\n    items: list[Item]\n")
	packageCLIWrite(t, filepath.Join(root, "app", "service.py"), "from .model import Order\n\n\nclass Service:\n    order: Order\n")
	return root, packageDiffCommit(t, root, "base")
}

func TestPythonClassDiffAgainstGitBase(t *testing.T) {
	root, base := pythonDiffRepository(t)
	packageCLIWrite(t, filepath.Join(root, "app", "service.py"), "from .model import Order\nfrom .orders import Item\n\n\nclass Service:\n    order: Order\n\n    def first(self) -> Item: ...\n")
	if err := os.Remove(filepath.Join(root, "app", "model.py")); err != nil {
		t.Fatal(err)
	}
	packageCLIWrite(t, filepath.Join(root, "app", "orders.py"), "class Item:\n    pass\n")
	out := filepath.Join(root, "changes.puml")
	packageCLISuccess(t, "diff", "HEAD", "--no-cache", "--quiet", "-o", out)
	diagram := packageCLIRead(t, out)
	for _, want := range []string{
		`class "Service" as T_app_service_Service #lightyellow`,
		`class "Order" as T_app_model_Order #lightcoral`,
		`class "Item" as T_app_orders_Item #palegreen`,
	} {
		if !strings.Contains(diagram, want) {
			t.Errorf("class diff lacks %q:\n%s", want, diagram)
		}
	}

	// The relationship report compares two commits, never the working tree.
	head := packageDiffCommit(t, root, "move Item")
	report := packageCLISuccess(t, "diff", base+".."+head, "--report", "relationships", "--language", "python", "--no-cache")
	if report.stderr != "" {
		t.Fatalf("stderr = %s", report.stderr)
	}
	for _, want := range []string{
		"removed app.model.Order -> app.model.Item [field]",
		"added app.service.Service -> app.orders.Item [return]",
	} {
		if !strings.Contains(report.stdout, want) {
			t.Errorf("relationship report lacks %q:\n%s", want, report.stdout)
		}
	}
}

func TestPythonPackageDiffAgainstGitBase(t *testing.T) {
	root, base := pythonDiffRepository(t)
	packageCLIWrite(t, filepath.Join(root, "app", "model.py"), "from .service import Service\n\n\nclass Item:\n    owner: Service\n\n\nclass Order:\n    items: list[Item]\n")
	head := packageDiffCommit(t, root, "add a cycle")
	out := filepath.Join(root, "packages.puml")
	result := packageCLISuccess(t, "diff", base+".."+head, "--diagram", "package", "--language", "python", "--no-cache", "-o", out)
	diagram := packageCLIRead(t, out)
	nodes := packageCLINodes(diagram)
	if len(nodes) != 3 || !strings.Contains(diagram, "PKG_1 -[#22863A]-> PKG_2 : [added]; before: types=0; imports=0; after: types=1; imports=0") || !strings.Contains(diagram, "Cycle group: declared; added") {
		t.Errorf("package diff nodes=%v stdout=%s\n%s", nodes, result.stdout, diagram)
	}
}

func TestPythonWatchPlanSelectsPythonSources(t *testing.T) {
	root := watchTestRoot(t)
	t.Chdir(root)
	packageCLIWrite(t, filepath.Join(root, "src", "app", "main.py"), "class Main: pass\n")
	packageCLIWrite(t, filepath.Join(root, "src", "app", "types.pyi"), "class Main: ...\n")
	packageCLIWrite(t, filepath.Join(root, "src", ".venv", "lib", "dep.py"), "class Dep: pass\n")
	packageCLIWrite(t, filepath.Join(root, "src", "app", "__pycache__", "cached.py"), "")
	for _, selection := range []string{"python", "auto"} {
		plan := watchTestPlan(t, watchTestRequest(t, "class", "src", "--language", selection))
		var sources []string
		for path := range plan.snapshot {
			if (strings.HasSuffix(path, ".py") || strings.HasSuffix(path, ".pyi")) && filepath.Base(path) != "setup.py" {
				sources = append(sources, path)
			}
		}
		if len(sources) != 1 || sources[0] != filepath.Join(root, "src", "app", "main.py") || plan.empty {
			t.Fatalf("%s: watched sources = %q (empty=%v)", selection, sources, plan.empty)
		}
	}
}

func TestPythonSemanticDiagramsAreUnsupported(t *testing.T) {
	root := t.TempDir()
	packageCLIWrite(t, filepath.Join(root, "flow.py"), "def run():\n    pass\n")
	definition := filepath.Join(root, "machine.yaml")
	packageCLIWrite(t, definition, "version: 1\ntype: Connection\nfield: phase\ninitial: closed\nstates:\n  - name: closed\n    value: CLOSED\n  - name: open\n    value: OPEN\ntransitions:\n  - from: closed\n    to: open\n    event: Connect\n")
	for _, args := range [][]string{
		{"sequence", root, "--entry=run"},
		{"activity", root, "--function=run"},
		{"state", root, "--state-config", definition},
	} {
		for _, selection := range []string{"--language=python", "--language=auto"} {
			result := packageCLIRun(append(args, selection, "-o", filepath.Join(root, "out.puml"))...)
			want := args[0] + " diagrams do not support Python sources; supported languages: java and go"
			if result.code != exitArgs || result.err == nil || result.err.Error() != want {
				t.Errorf("%s %s: code=%d err=%v, want exit %d and %q", args[0], selection, result.code, result.err, exitArgs, want)
			}
		}
	}
}
