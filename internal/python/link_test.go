package python

import (
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/relations"
)

// Link binds imports through the modules that re-export them, and aliases of
// classes to the classes; references to other aliases and to type variables
// are reported apart from unresolved ones.
func TestLinkFollowsReexportsAndAliases(t *testing.T) {
	root := t.TempDir()
	write(t, root, "pyproject.toml", "shop/__init__.py", "shop/domain.py", "shop/extra.py", "shop/service.py")
	sources := map[string]string{
		"shop/__init__.py": `from .domain import Order as Order
from .domain import Item as Thing
from .extra import *
from external.lib import Remote as Remote
`,
		"shop/domain.py": `from typing import TypeVar
class Order: pass
class Item: pass
T = TypeVar("T")
Status = int | str
Alias = Order
`,
		"shop/extra.py": "class Extra: pass\nclass _Private: pass\n",
		"shop/service.py": `from typing import ParamSpec
from shop import Order, Thing, Extra, Remote, _Private
from shop.domain import T, Alias
from . import domain as d
P = ParamSpec("P")
Local = Order

class Service:
    order: Order
    thing: Thing
    extra: Extra
    private: _Private
    remote: Remote
    status: d.Status
    alias: Alias
    local: Local
    def run(self, value: T, *args: P.args, **kwargs: P.kwargs) -> None: ...
`,
	}
	var units []*model.SourceUnit
	for name, source := range sources {
		unit, err := ParseSource(filepath.Join(root, filepath.FromSlash(name)), []byte(source))
		if err != nil {
			t.Fatal(err)
		}
		BindContext(unit, root)
		units = append(units, unit)
	}
	Link(units)
	var known []model.Type
	for _, unit := range units {
		if unit.Package.Name == "shop.service" && unit.Imports[1].Name != "shop.Order" {
			t.Errorf("Link rewrote the module's own imports: %+v", unit.Imports)
		}
		known = append(known, unit.Types...)
	}
	analysis := relations.Analyze(relations.Input{Types: Finalize(known), Known: known}, true)
	var got []string
	for _, relation := range analysis.Relations {
		got = append(got, relation.From+" "+relation.To+" "+relation.Label)
	}
	sort.Strings(got)
	want := []string{
		"shop.service.Service shop.domain.Item thing",
		"shop.service.Service shop.domain.Order alias",
		"shop.service.Service shop.domain.Order local",
		"shop.service.Service shop.domain.Order order",
		"shop.service.Service shop.extra.Extra extra",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("relations =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	diagnostics := map[string]string{}
	for _, diagnostic := range analysis.Diagnostics {
		diagnostics[diagnostic.Reference] = string(diagnostic.Status) + " " + diagnostic.Target
	}
	// A star import binds no private name, and P.args is a ParamSpec's.
	wantDiagnostics := map[string]string{
		"Remote":   "unresolved ",
		"_Private": "unresolved ",
		"d.Status": "type-alias shop.domain.Status",
		"T":        "type-alias shop.domain.T",
	}
	if !reflect.DeepEqual(diagnostics, wantDiagnostics) {
		t.Errorf("diagnostics = %v, want %v", diagnostics, wantDiagnostics)
	}
}
