package packagegraph

import (
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/python"
)

func pythonSource(t *testing.T, root, path, text string, packages ...string) Source {
	t.Helper()
	unit, err := python.ParseSource(filepath.Join(root, filepath.FromSlash(path)), []byte(text))
	if err != nil {
		t.Fatal(err)
	}
	python.Bind(unit, func(candidate string) bool {
		for _, pkg := range packages {
			// A listed file (such as pyproject.toml) exists itself; a listed
			// directory is a regular package.
			if candidate == filepath.Join(root, filepath.FromSlash(pkg)) || candidate == filepath.Join(root, filepath.FromSlash(pkg), "__init__.py") {
				return true
			}
		}
		return false
	}, root)
	return Source{Context: root, Unit: unit}
}

func TestPythonPackageGraphUsesModules(t *testing.T) {
	root := filepath.FromSlash("/repo")
	packages := []string{"shop", "shop/domain"}
	sources := []Source{
		pythonSource(t, root, "shop/__init__.py", "", packages...),
		pythonSource(t, root, "shop/domain/__init__.py", "from .order import Order\n", packages...),
		pythonSource(t, root, "shop/domain/order.py", "class Order:\n    pass\nStatus = int | str\n", packages...),
		pythonSource(t, root, "shop/service.py", `import requests
import shop.domain.order as orders
from .domain import Order as Exported
from .domain.order import Order
from .domain.order import Status
from shop.missing import Gone
from datetime import datetime
from ... import beyond

class Service:
    def __init__(self, order: Order, other: orders.Order, stamp: datetime, gone: Gone, again: Exported, state: Status) -> None: ...
`, packages...),
	}
	units := make([]*model.SourceUnit, len(sources))
	for i, source := range sources {
		units[i] = source.Unit
	}
	python.Link(units)
	graph, err := Build(sources, Both)
	if err != nil {
		t.Fatal(err)
	}
	var packageNames []string
	for _, pkg := range graph.Packages {
		packageNames = append(packageNames, pkg.ID.Name+":"+string(pkg.Kind))
	}
	want := []string{"datetime:external", "requests:external", "shop:internal", "shop.domain:internal", "shop.domain.order:internal", "shop.service:internal"}
	if !reflect.DeepEqual(packageNames, want) {
		t.Fatalf("packages = %v, want %v", packageNames, want)
	}
	id := func(name string) PackageID { return PackageID{Language: "python", Context: root, Name: name} }
	service := goDependency(t, graph, id("shop.service"), id("shop.domain.order"))
	var relations []string
	for _, relation := range service.TypeRelations {
		relations = append(relations, relation.To+" "+relation.Label)
	}
	// A re-export through __init__.py binds the declaration it re-exports;
	// a type alias binds as itself, a dependency on its module.
	if want := []string{"shop.domain.order.Order __init__(again)", "shop.domain.order.Order __init__(order)", "shop.domain.order.Order __init__(other)", "shop.domain.order.Status __init__(state)"}; !reflect.DeepEqual(relations, want) {
		t.Errorf("type relations = %v, want %v", relations, want)
	}
	if len(service.Imports) != 3 {
		t.Errorf("imports = %+v", service.Imports)
	}
	if dependency := goDependency(t, graph, id("shop.service"), id("shop.domain")); len(dependency.Imports) != 1 || len(dependency.TypeRelations) != 0 {
		t.Errorf("package import = %+v", dependency)
	}
	goDependency(t, graph, id("shop.domain"), id("shop.domain.order"))
	goDependency(t, graph, id("shop.service"), id("shop"))
	goDependency(t, graph, id("shop.service"), id("datetime"))
	var diagnostics []string
	for _, diagnostic := range graph.Diagnostics {
		diagnostics = append(diagnostics, diagnostic.Code+" "+diagnostic.Reference)
	}
	// A missing module of an analyzed package stays unresolved instead of
	// guessing a declaration.
	if want := []string{"unresolved-type Gone", "unresolved-import ...beyond"}; strings.Join(diagnostics, ",") != strings.Join(want, ",") {
		t.Errorf("diagnostics = %v, want %v", diagnostics, want)
	}
}

func TestPythonImportResolutionPrefersAnalyzedPrefix(t *testing.T) {
	root := filepath.FromSlash("/repo")
	index := newResolverIndex([]Source{
		pythonSource(t, root, "app/__init__.py", "", "app"),
		pythonSource(t, root, "app/models.py", "class User: pass\n", "app"),
		pythonSource(t, root, "ns/part.py", "", "app", "pyproject.toml"),
	})
	source := Source{Context: root, Unit: &model.SourceUnit{Language: "python"}}
	for name, want := range map[string]string{
		"app.models.User": "app.models", "app.models": "app.models", "app.other": "app",
		"os.path.join": "os", "ns.missing": "", "ns.part": "ns.part",
	} {
		result := index.resolvePythonImport(source, model.Import{Name: name})
		if got := result.Target.Package.Name; got != want {
			t.Errorf("%s resolved to %q (%s), want %q", name, got, result.Status, want)
		}
	}
}

// A class naming an analysed Protocol as its base implements it, as in class
// diagrams; a Protocol extending another stays inheritance.
func TestPythonProtocolBasesAreImplementations(t *testing.T) {
	root := filepath.FromSlash("/repo")
	packages := []string{"pyproject.toml"}
	api := pythonSource(t, root, "api.py", "from typing import Protocol\n\nclass Repo(Protocol):\n    def get(self) -> int: ...\n\nclass Base:\n    pass\n", packages...)
	app := pythonSource(t, root, "app.py", "from typing import Protocol\nfrom api import Base, Repo\n\nclass SqlRepo(Base, Repo):\n    pass\n\nclass Sub(Repo, Protocol):\n    pass\n", packages...)
	graph, err := Build([]Source{api, app}, DeclaredTypes)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, dependency := range graph.Dependencies {
		for _, relation := range dependency.TypeRelations {
			got = append(got, relation.From+" "+string(relation.Kind)+" "+relation.To)
		}
	}
	sort.Strings(got)
	want := []string{"app.SqlRepo implementation api.Repo", "app.SqlRepo inheritance api.Base", "app.Sub inheritance api.Repo"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("relations = %q, want %q", got, want)
	}
}
