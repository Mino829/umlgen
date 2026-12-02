package packagegraph

import (
	"path/filepath"
	"reflect"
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
		pythonSource(t, root, "shop/domain/order.py", "class Order:\n    pass\n", packages...),
		pythonSource(t, root, "shop/service.py", `import requests
import shop.domain.order as orders
from .domain import Order as Exported
from .domain.order import Order
from shop.missing import Gone
from datetime import datetime
from ... import beyond

class Service:
    def __init__(self, order: Order, other: orders.Order, stamp: datetime, gone: Gone, again: Exported) -> None: ...
`, packages...),
	}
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
	if want := []string{"shop.domain.order.Order __init__(order)", "shop.domain.order.Order __init__(other)"}; !reflect.DeepEqual(relations, want) {
		t.Errorf("type relations = %v, want %v", relations, want)
	}
	if len(service.Imports) != 2 {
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
	// A re-export through __init__.py and a missing module of an analyzed
	// package stay unresolved instead of guessing a declaration.
	if want := []string{"unresolved-type Exported", "unresolved-type Gone", "unresolved-import ...beyond"}; strings.Join(diagnostics, ",") != strings.Join(want, ",") {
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
