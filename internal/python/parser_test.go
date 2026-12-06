package python

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Mino829/umlgen/internal/language/langspec"
	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/relations"
)

func parse(t *testing.T, source string) *model.SourceUnit {
	t.Helper()
	unit, err := ParseSource("/src/app/models.py", []byte(source))
	if err != nil {
		t.Fatal(err)
	}
	return unit
}

func typeNamed(t *testing.T, unit *model.SourceUnit, name string) model.Type {
	t.Helper()
	for _, typ := range unit.Types {
		if strings.Join(append(append([]string(nil), typ.Enclosing...), typ.Name), ".") == name {
			return typ
		}
	}
	t.Fatalf("type %s not found in %+v", name, unit.Types)
	return model.Type{}
}

func fieldNamed(t *testing.T, typ model.Type, name string) model.Field {
	t.Helper()
	for _, field := range typ.Fields {
		if field.Name == name {
			return field
		}
	}
	t.Fatalf("field %s not found in %s: %+v", name, typ.Name, typ.Fields)
	return model.Field{}
}

func methodNamed(t *testing.T, typ model.Type, name string) model.Method {
	t.Helper()
	for _, method := range typ.Methods {
		if method.Name == name {
			return method
		}
	}
	t.Fatalf("method %s not found in %s: %+v", name, typ.Name, typ.Methods)
	return model.Method{}
}

func TestParseClassKindsAndBases(t *testing.T) {
	unit := parse(t, `
from abc import ABC, ABCMeta, abstractmethod
from enum import Enum
from typing import Generic, Protocol, TypeVar, final
import typing

T = TypeVar("T")

class Base: pass

class Child(Base, typing.Generic[T]): pass

class Reader(Protocol[T]):
    def read(self) -> T: ...

class Closer(Reader[T], Protocol): pass

class Shape(ABC):
    @abstractmethod
    def area(self) -> float: ...

class Legacy(metaclass=ABCMeta): pass

class Color(Enum):
    RED = 1
    GREEN: int = 2
    _ignore_ = ["x"]
    def label(self) -> str: ...

@final
class Box[
    U: Base,  # payload
    *Ts,
    **P,
](Base):
    item: U

class Plain(object): pass
`)
	if got := typeNamed(t, unit, "Child"); got.Kind != model.Class || len(got.Extends) != 1 || got.Extends[0].Name != "Base" || got.TypeParameters != "[T]" {
		t.Errorf("Child = %+v", got)
	}
	if got := typeNamed(t, unit, "Reader"); got.Kind != model.Interface || len(got.Extends) != 0 || got.TypeParameters != "[T]" {
		t.Errorf("Reader = %+v", got)
	}
	if got := typeNamed(t, unit, "Closer"); got.Kind != model.Interface || len(got.Extends) != 1 || got.Extends[0].Name != "Reader[T]" {
		t.Errorf("Closer = %+v", got)
	}
	shape := typeNamed(t, unit, "Shape")
	if shape.Kind != model.Class || !shape.Abstract || len(shape.Extends) != 0 || !methodNamed(t, shape, "area").Abstract {
		t.Errorf("Shape = %+v", shape)
	}
	if got := typeNamed(t, unit, "Legacy"); !got.Abstract {
		t.Errorf("Legacy = %+v", got)
	}
	color := typeNamed(t, unit, "Color")
	if color.Kind != model.Enum || !reflect.DeepEqual(color.EnumValues, []string{"RED", "GREEN"}) || len(color.Extends) != 0 || len(color.Methods) != 1 {
		t.Errorf("Color = %+v", color)
	}
	box := typeNamed(t, unit, "Box")
	if !box.Final || box.TypeParameters != "[U: Base, *Ts, **P]" || !reflect.DeepEqual(box.TypeParameterNames, []string{"T", "U", "Ts", "P"}) {
		t.Errorf("Box = %+v", box)
	}
	if got := typeNamed(t, unit, "Plain"); len(got.Extends) != 0 {
		t.Errorf("Plain = %+v", got)
	}
	if len(unit.Imports) != 9 {
		t.Errorf("imports = %+v", unit.Imports)
	}
}

func TestParseFieldsAndAttributes(t *testing.T) {
	unit := parse(t, `
from dataclasses import InitVar, KW_ONLY, dataclass, field
from typing import ClassVar, Final, Optional

@dataclass
class Order:
    id: int
    items: list["Item"] = field(default_factory=list)
    note: str | None = None
    total: ClassVar[int] = 0
    secret: InitVar[str] = ""
    _: KW_ONLY
    limit: Final[int] = 3
    __slots__ = ("a",)
    registry = Registry()
    plain = 1

class Service:
    def __init__(self, repo: "Repository", clock, name: str = "x") -> None:
        self.repo = repo
        self.clock = clock
        self._cache: dict[str, Order] = {}
        self.__notifier = mail.Notifier()
        self.mixed = Alpha()
        self.factory = make_thing()
        self.later = None
        self.a = self.b = Beta()

    def reset(self) -> None:
        self.mixed = Gamma()
        self.later = Delta()
        self._cache = {}

        def inner(self):
            self.hidden = Hidden()

    def swap(self, left: "Left", right):
        self.p, self.q = Pair(), left
        (self.r, *self.s) = Rest(), Rest()
        self.u, self.v = make_pair()

    @staticmethod
    def build() -> None:
        self.ignored = Ignored()
`)
	order := typeNamed(t, unit, "Order")
	var names []string
	for _, field := range order.Fields {
		names = append(names, field.Name)
	}
	if want := []string{"id", "items", "note", "total", "limit", "registry", "plain"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("Order fields = %v, want %v", names, want)
	}
	if got := fieldNamed(t, order, "items"); got.Type != "list[Item]" || got.Static || got.Visibility != model.Public {
		t.Errorf("items = %+v", got)
	}
	if got := fieldNamed(t, order, "note"); got.Type != "str | None" {
		t.Errorf("note = %+v", got)
	}
	if got := fieldNamed(t, order, "total"); got.Type != "int" || !got.Static {
		t.Errorf("total = %+v", got)
	}
	if got := fieldNamed(t, order, "limit"); got.Type != "int" || got.Static {
		t.Errorf("limit = %+v", got)
	}
	if got := fieldNamed(t, order, "registry"); got.Type != "Registry" || !got.Static || !got.Inferred {
		t.Errorf("registry = %+v", got)
	}
	if got := fieldNamed(t, order, "plain"); got.Type != "" || !got.Static || got.Inferred {
		t.Errorf("plain = %+v", got)
	}

	service := typeNamed(t, unit, "Service")
	want := map[string]model.Field{
		"repo":       {Type: "Repository", Inferred: true, Visibility: model.Public, Line: 20},
		"clock":      {Visibility: model.Public, Line: 21},
		"_cache":     {Type: "dict[str, Order]", Visibility: model.Protected, Line: 22},
		"__notifier": {Type: "mail.Notifier", Inferred: true, Visibility: model.Private, Line: 23},
		"mixed":      {Visibility: model.Public, Line: 24},
		"factory":    {Visibility: model.Public, Line: 25},
		"later":      {Type: "Delta", Inferred: true, Visibility: model.Public, Line: 31},
		"a":          {Type: "Beta", Inferred: true, Visibility: model.Public, Line: 27},
		"b":          {Type: "Beta", Inferred: true, Visibility: model.Public, Line: 27},
		// Unpacking pairs targets with a value sequence of the same length;
		// a starred target or a single value leaves the attributes untyped.
		"p": {Type: "Pair", Inferred: true, Visibility: model.Public, Line: 38},
		"q": {Type: "Left", Inferred: true, Visibility: model.Public, Line: 38},
		"r": {Visibility: model.Public, Line: 39},
		"s": {Visibility: model.Public, Line: 39},
		"u": {Visibility: model.Public, Line: 40},
		"v": {Visibility: model.Public, Line: 40},
	}
	if len(service.Fields) != len(want) {
		t.Fatalf("Service fields = %+v", service.Fields)
	}
	for name, expected := range want {
		got := fieldNamed(t, service, name)
		got.Name, got.Source = "", ""
		if got != expected {
			t.Errorf("%s = %+v, want %+v", name, got, expected)
		}
	}
}

func TestParseMethods(t *testing.T) {
	unit := parse(t, `
from typing import overload

class Repo:
    def __init__(self, url: str) -> None: ...

    @staticmethod
    def create(*args: str, **options: int) -> "Repo": ...

    @classmethod
    def load(cls, path, /, *, strict: bool = False) -> list['Repo']: ...

    @property
    def size(self) -> int: ...

    @size.setter
    def size(self, value: int) -> None: ...

    @overload
    def get(self, key: int) -> int: ...
    def get(self, key):
        return key

    async def _fetch[K](self, key: K) -> K | None: ...

    def __len__(self) -> int: ...

    def __private(self): ...
`)
	repo := typeNamed(t, unit, "Repo")
	var names []string
	for _, method := range repo.Methods {
		names = append(names, method.Name)
	}
	if want := []string{"__init__", "create", "load", "get", "_fetch", "__len__", "__private"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("methods = %v, want %v", names, want)
	}
	if got := methodNamed(t, repo, "__init__"); !got.Constructor || len(got.Parameters) != 1 || got.Parameters[0] != (model.Parameter{Name: "url", Type: "str", Line: 5}) {
		t.Errorf("__init__ = %+v", got)
	}
	create := methodNamed(t, repo, "create")
	if !create.Static || create.ReturnType != "Repo" || !reflect.DeepEqual(create.Parameters, []model.Parameter{{Name: "*args", Type: "str", Line: 8}, {Name: "**options", Type: "int", Line: 8}}) {
		t.Errorf("create = %+v", create)
	}
	load := methodNamed(t, repo, "load")
	if !load.Static || load.ReturnType != "list[Repo]" || !reflect.DeepEqual(load.Parameters, []model.Parameter{{Name: "path", Line: 11}, {Name: "strict", Type: "bool", Line: 11}}) {
		t.Errorf("load = %+v", load)
	}
	if got := fieldNamed(t, repo, "size"); got.Type != "int" || got.Static {
		t.Errorf("size = %+v", got)
	}
	if got := methodNamed(t, repo, "get"); len(got.Parameters) != 1 || got.Parameters[0].Type != "" {
		t.Errorf("get = %+v", got)
	}
	fetch := methodNamed(t, repo, "_fetch")
	if fetch.Visibility != model.Protected || fetch.ReturnType != "K | None" || !reflect.DeepEqual(fetch.TypeParameterNames, []string{"K"}) {
		t.Errorf("_fetch = %+v", fetch)
	}
	if got := methodNamed(t, repo, "__len__"); got.Visibility != model.Public {
		t.Errorf("__len__ = %+v", got)
	}
	if got := methodNamed(t, repo, "__private"); got.Visibility != model.Private {
		t.Errorf("__private = %+v", got)
	}
}

func TestParseTypeText(t *testing.T) {
	unit := parse(t, `
class Holder:
    a: Optional[  "Item" ]
    b: typing.Optional[x.Item]
    c: Callable[[int], "Item"]
    d: Annotated[Item, Field(gt=0)]
    e: Literal["Item", "b"]
    f: "list[Item] | None"
    g: "not a type()"
    h: tuple[Item, ...]
    i: dict[str,
            list[Item]]
`)
	holder := typeNamed(t, unit, "Holder")
	for name, want := range map[string]string{
		"a": "Optional[Item]", "b": "typing.Optional[x.Item]", "c": "Callable[[int], Item]",
		"d": "Item", "e": `Literal["Item", "b"]`, "f": "list[Item] | None", "g": `"not a type()"`,
		"h": "tuple[Item, ...]", "i": "dict[str, list[Item]]",
	} {
		if got := fieldNamed(t, holder, name).Type; got != want {
			t.Errorf("%s type = %q, want %q", name, got, want)
		}
	}
}

func TestTupleAndCollectionViewMultiplicities(t *testing.T) {
	unit := parse(t, `
from collections import ChainMap
from collections.abc import KeysView
from typing import Tuple, ValuesView, ItemsView

class Scope: pass
class Route: pass
class Counter: pass
class Holder:
    fixed: tuple[Scope, Route | None]
    qualified: typing.Tuple[Scope, list[Route]]
    single: tuple[Scope,]
    variadic: Tuple[Route, ...]
    builtin_variadic: tuple[Scope, ...]
    keys: KeysView[Scope]
    values: ValuesView[Route]
    items: ItemsView[Scope, Route]
    chain: ChainMap[str, Route]
    counter: Counter[Scope]
`)
	got := map[string]string{}
	for _, relation := range relations.Analyze(relations.Input{Types: Finalize(unit.Types)}, false).Relations {
		if relation.Kind == relations.Field {
			got[relation.Label+"->"+relation.To] = relation.Multiplicity
		}
	}
	scope := typeNamed(t, unit, "Scope").QualifiedName()
	route := typeNamed(t, unit, "Route").QualifiedName()
	counter := typeNamed(t, unit, "Counter").QualifiedName()
	want := map[string]string{
		"fixed->" + scope: "1", "fixed->" + route: "0..1",
		"qualified->" + scope: "1", "qualified->" + route: "*",
		"single->" + scope: "1", "variadic->" + route: "*", "builtin_variadic->" + scope: "*",
		"keys->" + scope: "*", "values->" + route: "*", "items->" + scope: "*", "items->" + route: "*", "chain->" + route: "*",
		"counter->" + counter: "1", "counter->" + scope: "1",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("field relations = %v, want %v", got, want)
	}
}

func TestMultiplicity(t *testing.T) {
	for text, want := range map[string]string{
		"Item": "1", "Optional[Item]": "0..1", "Item | None": "0..1", "None | Item": "0..1",
		"list[Item]": "*", "List[Item]": "*", "Sequence[Item]": "*", "dict[str, Item]": "*",
		"list[Item] | None": "*", "Item | Other": "1", "Item | Other | None": "0..1",
		"typing.Optional[Item]": "0..1", "tuple[Item, ...]": "*",
	} {
		if got := relations.Multiplicity(langspec.Python, text); got != want {
			t.Errorf("Multiplicity(%q) = %s, want %s", text, got, want)
		}
	}
}

func TestParseNestedClassesAndImports(t *testing.T) {
	unit := parse(t, `
from __future__ import annotations
import os.path, json as j
from . import sibling
from ..core.base import Base as CoreBase, Mixin
from .helpers import *
from typing import TYPE_CHECKING
if TYPE_CHECKING:
    from app.repo import Repository
try:
    import ujson
except ImportError:
    ujson = None

def function():
    import hidden

class Outer:
    class Inner:
        class Leaf: pass
`)
	var got []string
	for _, imported := range unit.Imports {
		text := imported.Name
		if imported.Alias != "" {
			text += " as " + imported.Alias
		}
		if imported.Wildcard {
			text += ".*"
		}
		got = append(got, text)
	}
	want := []string{"os.path", "json as j", ".sibling", "..core.base.Base as CoreBase", "..core.base.Mixin", ".helpers.*", "typing.TYPE_CHECKING", "app.repo.Repository", "ujson"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("imports = %v, want %v", got, want)
	}
	if leaf := typeNamed(t, unit, "Outer.Inner.Leaf"); !reflect.DeepEqual(leaf.Enclosing, []string{"Outer", "Inner"}) {
		t.Errorf("Leaf = %+v", leaf)
	}
	if len(unit.Types) != 3 {
		t.Errorf("types = %+v", unit.Types)
	}
}

func TestParseSyntaxError(t *testing.T) {
	unit, err := ParseSource("broken.py", []byte("class Broken(:\n    pass\n"))
	if err == nil || !strings.HasPrefix(err.Error(), "Python syntax error at line 1") {
		t.Fatalf("err = %v", err)
	}
	if len(unit.Diagnostics) != 1 || unit.Diagnostics[0].Code != "syntax-error" {
		t.Fatalf("diagnostics = %+v", unit.Diagnostics)
	}
}

func write(t *testing.T, root string, files ...string) {
	t.Helper()
	for _, name := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestModuleNames(t *testing.T) {
	root := t.TempDir()
	write(t, root,
		"regular/proj/app/__init__.py", "regular/proj/app/models/__init__.py", "regular/proj/app/models/user.py",
		"marked/pyproject.toml", "marked/ns/sub/mod.py", "marked/main.py", "marked/pkg/__init__.py", "marked/pkg/core.py",
		"layout/setup.cfg", "layout/src/ns/tool.py",
		"loose/scripts/run.py",
	)
	for path, want := range map[string]string{
		"regular/proj/app/models/user.py":     "app.models.user",
		"regular/proj/app/models/__init__.py": "app.models",
		"regular/proj/app/__init__.py":        "app",
		"marked/ns/sub/mod.py":                "ns.sub.mod",
		"marked/main.py":                      "main",
		"marked/pkg/core.py":                  "pkg.core",
		"layout/src/ns/tool.py":               "ns.tool",
		"loose/scripts/run.py":                "run",
	} {
		unit, err := ParseSource(filepath.Join(root, filepath.FromSlash(path)), []byte("class A: pass\n"))
		if err != nil {
			t.Fatal(err)
		}
		BindContext(unit, root)
		if unit.Package.Name != want || unit.PackagePath != want || unit.Types[0].Package != want {
			t.Errorf("%s: module = %q, want %q", path, unit.Package.Name, want)
		}
	}
	if got := DeclaredName("a/b/__init__.py"); got != "b" {
		t.Errorf("DeclaredName(__init__.py) = %q", got)
	}
	if got := DeclaredName("a/b/c.py"); got != "c" {
		t.Errorf("DeclaredName(c.py) = %q", got)
	}
}

func TestBindResolvesRelativeImports(t *testing.T) {
	exists := func(path string) bool {
		return strings.HasSuffix(path, filepath.Join("app", "__init__.py")) || strings.HasSuffix(path, filepath.Join("app", "models", "__init__.py"))
	}
	source := []byte("from . import x\nfrom .. import y\nfrom ..core import Base\nfrom ... import beyond\nclass A: pass\n")
	for path, want := range map[string][]string{
		filepath.FromSlash("/r/app/models/user.py"):     {"app.models.x", "app.y", "app.core.Base", "...beyond"},
		filepath.FromSlash("/r/app/models/__init__.py"): {"app.models.x", "app.y", "app.core.Base", "...beyond"},
	} {
		unit, err := ParseSource(path, source)
		if err != nil {
			t.Fatal(err)
		}
		Bind(unit, exists, "")
		var got []string
		for _, imported := range unit.Imports {
			got = append(got, imported.Name)
		}
		if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(unit.Types[0].Imports, unit.Imports) {
			t.Errorf("%s imports = %v, want %v", path, got, want)
		}
	}
}

func TestClassRelationsResolveModules(t *testing.T) {
	root := t.TempDir()
	write(t, root, "pyproject.toml", "shop/__init__.py", "shop/domain.py", "shop/service.py")
	sources := map[string]string{
		"shop/domain.py": "class Item: pass\nclass Order:\n    items: list[Item]\n    class Line: pass\n",
		"shop/service.py": `from .domain import Order as O
from shop import domain
import shop.domain
from external.lib import Thing

class Service:
    def __init__(self, order: O | None) -> None:
        self.order = order
        self.line = domain.Order.Line()
        self.thing = Thing()

    def items(self) -> list[shop.domain.Item]: ...
`,
	}
	var types []model.Type
	for name, source := range sources {
		unit, err := ParseSource(filepath.Join(root, filepath.FromSlash(name)), []byte(source))
		if err != nil {
			t.Fatal(err)
		}
		BindContext(unit, root)
		types = append(types, unit.Types...)
	}
	types = Finalize(types)
	analysis := relations.Analyze(relations.Input{Types: types}, true)
	var got []string
	for _, relation := range analysis.Relations {
		inferred := relation.Evidence[0].Inferred
		got = append(got, strings.Join([]string{relation.From, relation.To, string(relation.Kind), relation.Label, relation.Multiplicity}, " ")+map[bool]string{true: " inferred"}[inferred])
	}
	want := []string{
		"shop.domain.Order shop.domain.Item field items *",
		"shop.service.Service shop.domain.Item return items *",
		"shop.service.Service shop.domain.Order field order 0..1 inferred",
		"shop.service.Service shop.domain.Order parameter __init__(order) 0..1",
		"shop.service.Service shop.domain.Order.Line field line 1 inferred",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("relations =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	var unresolved []string
	for _, diagnostic := range analysis.Diagnostics {
		unresolved = append(unresolved, diagnostic.Reference)
	}
	if !reflect.DeepEqual(unresolved, []string{"Thing"}) {
		t.Errorf("diagnostics = %v", unresolved)
	}
}

func TestWorkingTreeModuleSearchIsBounded(t *testing.T) {
	outer := t.TempDir()
	write(t, outer,
		"pyproject.toml", "__init__.py",
		"plain/__init__.py", "plain/target/__init__.py", "plain/target/pkg/__init__.py", "plain/target/pkg/mod.py", "plain/target/ns/tool.py",
		"repo/.git/HEAD", "repo/pyproject.toml", "repo/services/api/ns/tool.py", "repo/services/api/pkg/__init__.py", "repo/services/api/pkg/mod.py",
		"top/.git/HEAD", "top/__init__.py", "top/pkg/__init__.py", "top/pkg/mod.py", "top/ns/tool.py",
	)
	for _, test := range []struct{ file, target, module string }{
		// Outside a repository neither search leaves the scan target.
		{"plain/target/pkg/mod.py", "plain/target", "target.pkg.mod"},
		{"plain/target/pkg/mod.py", "plain/target/pkg", "pkg.mod"},
		{"plain/target/ns/tool.py", "plain/target", "tool"},
		// Inside one both stop at the repository root, above the target.
		{"repo/services/api/ns/tool.py", "repo/services/api/ns", "services.api.ns.tool"},
		{"repo/services/api/pkg/mod.py", "repo/services/api", "pkg.mod"},
		{"top/pkg/mod.py", "top/pkg", "top.pkg.mod"},
		{"top/ns/tool.py", "top/ns", "tool"},
	} {
		unit, err := ParseSource(filepath.Join(outer, filepath.FromSlash(test.file)), []byte("class A: pass\n"))
		if err != nil {
			t.Fatal(err)
		}
		BindContext(unit, filepath.Join(outer, filepath.FromSlash(test.target)))
		if unit.Package.Name != test.module {
			t.Errorf("%s in target %s: module %q, want %q", test.file, test.target, unit.Package.Name, test.module)
		}
	}
}

func TestWorkingTreeMarkersAreRegularFiles(t *testing.T) {
	root := t.TempDir()
	write(t, root, "elsewhere/marker", "proj/pkg/mod.py", "proj/ns/tool.py")
	for _, marker := range []string{"proj/pkg/__init__.py", "proj/pyproject.toml"} {
		if err := os.Symlink(filepath.Join(root, "elsewhere", "marker"), filepath.Join(root, filepath.FromSlash(marker))); err != nil {
			t.Skipf("symbolic links are unavailable: %v", err)
		}
	}
	for file, want := range map[string]string{"proj/pkg/mod.py": "mod", "proj/ns/tool.py": "tool"} {
		unit, err := ParseSource(filepath.Join(root, filepath.FromSlash(file)), []byte("class A: pass\n"))
		if err != nil {
			t.Fatal(err)
		}
		BindContext(unit, root)
		if unit.Package.Name != want {
			t.Errorf("%s: module %q, want %q: linked markers are not project files", file, unit.Package.Name, want)
		}
	}
}

func TestFinalizeClassifiesProtocolBases(t *testing.T) {
	unit := parse(t, `
from typing import Protocol

class Repo(Protocol):
    def get(self) -> int: ...

class Base:
    pass

class SqlRepo(Base, Repo):
    pass

class Sub(Repo, Protocol):
    pass
`)
	types := Finalize(unit.Types)
	find := func(name string) model.Type {
		for _, typ := range types {
			if typ.Name == name {
				return typ
			}
		}
		t.Fatalf("missing %s", name)
		return model.Type{}
	}
	if sql := find("SqlRepo"); len(sql.Extends) != 1 || sql.Extends[0].Name != "Base" || len(sql.Implements) != 1 || sql.Implements[0].Name != "Repo" {
		t.Errorf("SqlRepo extends %+v implements %+v", sql.Extends, sql.Implements)
	}
	if sub := find("Sub"); len(sub.Extends) != 1 || len(sub.Implements) != 0 {
		t.Errorf("Sub extends %+v implements %+v", sub.Extends, sub.Implements)
	}
	if original := typeNamed(t, unit, "SqlRepo"); len(original.Implements) != 0 {
		t.Errorf("Finalize modified the source unit: %+v", original)
	}
}

// Module-level aliases, type variables and NewType types are alias
// declarations, which name no class; classes in module-level blocks such as
// "if TYPE_CHECKING:" are declarations as well.
func TestParseAliasesAndConditionalClasses(t *testing.T) {
	unit := parse(t, `
from typing import TYPE_CHECKING, NewType, TypeAlias, TypeVar
import typing

Hook: TypeAlias = Callable[["Response"], Any]
Plain: typing.TypeAlias = "Base"
Pair = tuple[int, int]
Id = int | str | None
Same = Base
Qualified = models.Base
T = TypeVar("T")
UserId = NewType("UserId", int)
type Tree[N] = list[Tree[N]] | N
counter: int = 0
flag = None
name = "text"
made = Base()

if TYPE_CHECKING:
    class Hidden: pass
    Pair = dict[str, str]
try:
    from fast import Codec
except ImportError:
    class Codec: pass
else:
    class Codec(Base): pass

class Base: pass
Hidden = Base
`)
	got := map[string]string{}
	for _, typ := range unit.Types {
		text := string(typ.Kind)
		if len(typ.Extends) != 0 {
			text += " -> " + typ.Extends[0].Name
		}
		got[typ.Name] = text
	}
	want := map[string]string{
		"Hook": "alias", "Plain": "alias -> Base", "Pair": "alias", "Id": "alias",
		"Same": "alias -> Base", "Qualified": "alias -> models.Base", "T": "alias",
		"UserId": "alias", "Tree": "alias", "Hidden": "class", "Codec": "class", "Base": "class",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("declarations = %v, want %v", got, want)
	}
	if codec := typeNamed(t, unit, "Codec"); len(codec.Extends) != 0 {
		t.Errorf("Codec = %+v, want the first definition", codec)
	}
	var finalized []string
	for _, typ := range Finalize(unit.Types) {
		finalized = append(finalized, typ.Name)
	}
	if want := []string{"Base", "Codec", "Hidden"}; !reflect.DeepEqual(finalized, want) {
		t.Errorf("finalized = %v, want %v", finalized, want)
	}
}
