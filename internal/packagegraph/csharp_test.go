package packagegraph

import (
	"slices"
	"testing"

	"github.com/Mino829/umlgen/internal/csharp"
	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/relations"
)

func csharpSource(t *testing.T, path, text string) Source {
	t.Helper()
	unit, err := csharp.ParseSource(path, []byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return Source{Context: "root", Unit: unit}
}

func csharpID(name string) PackageID {
	return PackageID{Language: "csharp", Context: "root", Name: name}
}

func csharpEdges(graph Graph) []string {
	var edges []string
	for _, dependency := range graph.Dependencies {
		edge := dependency.From.Name + " -> " + dependency.To.Name
		for _, relation := range dependency.TypeRelations {
			edge += " " + string(relation.Kind) + ":" + relation.To
		}
		edges = append(edges, edge)
	}
	return edges
}

func TestCSharpFileWithSeveralNamespacesSplitsPackages(t *testing.T) {
	ports := csharpSource(t, "Ports.cs", `using Shop.Domain;
namespace Shop.Application.Ports
{
    using Shop.Catalog;
    public interface IOrderRepository { Order Find(Product product); }
}
namespace Shop.Application
{
    public class Service { Order order; }
}`)
	domain := csharpSource(t, "Domain.cs", "namespace Shop.Domain; public class Order { }")
	catalog := csharpSource(t, "Catalog.cs", "namespace Shop.Catalog { public class Product { } }")
	graph := javaBuild(t, []Source{ports, domain, catalog}, Both)
	var packages []string
	for _, pkg := range graph.Packages {
		packages = append(packages, pkg.ID.Name)
		if pkg.ID.Name == "Shop.Application" || pkg.ID.Name == "Shop.Application.Ports" {
			if len(pkg.Files) != 1 || pkg.Files[0].Path != "Ports.cs" {
				t.Fatalf("%s files = %+v", pkg.ID.Name, pkg.Files)
			}
		}
	}
	if !slices.Equal(packages, []string{"Shop.Application", "Shop.Application.Ports", "Shop.Catalog", "Shop.Domain"}) {
		t.Fatalf("packages = %q", packages)
	}
	want := []string{
		"Shop.Application -> Shop.Domain field:Shop.Domain.Order",
		"Shop.Application.Ports -> Shop.Catalog parameter:Shop.Catalog.Product",
		"Shop.Application.Ports -> Shop.Domain return:Shop.Domain.Order",
	}
	if got := csharpEdges(graph); !slices.Equal(got, want) {
		t.Fatalf("edges = %q", got)
	}
	// The namespace declaration's using directive is not evidence for the
	// sibling namespace; the file's using directive is evidence for both.
	if imports := javaDependency(t, graph, csharpID("Shop.Application"), csharpID("Shop.Domain")).Imports; len(imports) != 1 {
		t.Fatalf("Shop.Application imports = %+v", imports)
	}
	if imports := javaDependency(t, graph, csharpID("Shop.Application.Ports"), csharpID("Shop.Catalog")).Imports; len(imports) != 1 || imports[0].Import.Scope != "Shop.Application.Ports" {
		t.Fatalf("Ports imports = %+v", imports)
	}
}

func TestCSharpUsingDirectivesAndExternalNamespaces(t *testing.T) {
	app := csharpSource(t, "App.cs", `using System.Text;
using Shop;
using static Shop.Domain.Events;
using Store = Shop.Domain.Store;
using Lost = Shop.Domain.Missing;
namespace Shop.App { public class App { Placed placed; Store store; } }`)
	domain := csharpSource(t, "Domain.cs", "namespace Shop.Domain { public static class Events { public class Placed { } } public class Store { } }")
	graph := javaBuild(t, []Source{app, domain}, Both)
	if got := csharpEdges(graph); !slices.Equal(got, []string{
		"Shop.App -> Shop.Domain field:Shop.Domain.Events.Placed field:Shop.Domain.Store",
		"Shop.App -> System.Text",
	}) {
		t.Fatalf("edges = %q", got)
	}
	external := javaDependency(t, graph, csharpID("Shop.App"), csharpID("System.Text"))
	if len(external.Imports) != 1 || graph.Packages[len(graph.Packages)-1].Kind != ExternalPackage {
		t.Fatalf("external = %+v packages=%+v", external, graph.Packages)
	}
	diagnostics := map[string]Diagnostic{}
	for _, diagnostic := range graph.Diagnostics {
		diagnostics[diagnostic.Reference] = diagnostic
	}
	// Shop is a namespace prefix without types; Shop.Domain.Missing is below an
	// analysed namespace and may denote a declaration that is not analysed.
	if prefix := diagnostics["Shop"]; prefix.Code != "unresolved-import" || !prefix.Exhaustive {
		t.Fatalf("prefix diagnostic = %+v", prefix)
	}
	if missing := diagnostics["Shop.Domain.Missing"]; missing.Code != "unresolved-import" || missing.Exhaustive {
		t.Fatalf("missing alias diagnostic = %+v", missing)
	}
}

func TestCSharpAliasToClosedGenericTypeDependsOnTypeArguments(t *testing.T) {
	web := csharpSource(t, "Web.cs", `using Lookup = System.Collections.Generic.Dictionary<string, Shop.Domain.Missing>;
namespace Shop.Web
{
    using Orders = System.Collections.Generic.List<Domain.Order>;
    public class Holder { Orders orders; }
}`)
	domain := csharpSource(t, "Domain.cs", "namespace Shop.Domain { public class Order { } }")
	graph := javaBuild(t, []Source{web, domain}, Both)
	if got := csharpEdges(graph); !slices.Equal(got, []string{"Shop.Web -> Shop.Domain field:Shop.Domain.Order"}) {
		t.Fatalf("edges = %q", got)
	}
	// The type argument binds in the directive's namespace declaration, and
	// the directive is import evidence of the argument's namespace.
	if imports := javaDependency(t, graph, csharpID("Shop.Web"), csharpID("Shop.Domain")).Imports; len(imports) != 1 || imports[0].Import.Alias != "Orders" {
		t.Fatalf("Shop.Web imports = %+v", imports)
	}
	found := false
	for _, diagnostic := range graph.Diagnostics {
		if diagnostic.Reference == "Shop.Domain.Missing" {
			found = diagnostic.Code == "unresolved-import" && !diagnostic.Exhaustive
		}
	}
	if !found {
		t.Fatalf("missing type argument diagnostic: %+v", graph.Diagnostics)
	}
}

func TestCSharpUnresolvedTypesExhaustiveness(t *testing.T) {
	sources := []Source{
		csharpSource(t, "App.cs", `using System;
namespace Shop.App {
    public class App { Guid id; Domain.Missing missing; }
    public class Derived : Base { Inner inner; }
    public class Base { }
}`),
		csharpSource(t, "Domain.cs", "namespace Shop.Domain { public class Order { } }"),
	}
	exhaustive := func(graph Graph) map[string]bool {
		result := map[string]bool{}
		for _, diagnostic := range graph.Diagnostics {
			if diagnostic.Code == "unresolved-type" {
				result[diagnostic.Reference] = diagnostic.Exhaustive
			}
		}
		return result
	}
	got := exhaustive(javaBuild(t, sources, DeclaredTypes))
	if !got["Guid"] || got["Domain.Missing"] || got["Inner"] {
		t.Fatalf("exhaustive = %v", got)
	}
	// A linked global using directive binds the names of every file like a
	// using directive, but is no import of a namespace.
	sources = append(sources,
		csharpSource(t, "GlobalUsings.cs", "global using Shop.Domain;"),
		csharpSource(t, "Basket.cs", "namespace Shop.Orders { public class Basket { Order order; } }"))
	units := make([]*model.SourceUnit, len(sources))
	for i := range sources {
		units[i] = sources[i].Unit
	}
	csharp.Link(units)
	graph := javaBuild(t, sources, Both)
	if got := exhaustive(graph); !got["Guid"] || got["Domain.Missing"] {
		t.Fatalf("exhaustive with global using = %v", got)
	}
	for _, pkg := range graph.Packages {
		if pkg.ID.Name == "" {
			t.Fatalf("a file with only global usings became a package: %+v", graph.Packages)
		}
	}
	edges := csharpEdges(graph)
	slices.Sort(edges)
	if !slices.Equal(edges, []string{"Shop.App -> System", "Shop.Orders -> Shop.Domain field:Shop.Domain.Order"}) {
		t.Fatalf("edges = %q", edges)
	}
	for _, dependency := range graph.Dependencies {
		if dependency.From.Name == "Shop.Orders" && len(dependency.Imports) != 0 {
			t.Fatalf("global using became import evidence: %+v", dependency)
		}
	}
}

func TestCSharpMissingGenericReferencesStayUnresolved(t *testing.T) {
	models := csharpSource(t, "Models.cs", "namespace Models; public class Result { }")
	consumer := csharpSource(t, "Consumer.cs", `using Models;
namespace App;
public class Consumer : Result<int> { public Result<int> Value; }`)
	graph := javaBuild(t, []Source{models, consumer}, DeclaredTypes)
	if len(graph.Dependencies) != 0 {
		t.Fatalf("generic references matched the non-generic declaration: %v", csharpEdges(graph))
	}
	want := []relations.Kind{relations.Field, relations.Inheritance}
	var kinds []relations.Kind
	for _, diagnostic := range graph.Diagnostics {
		if diagnostic.Status != Unresolved || diagnostic.Code != "unresolved-type" || diagnostic.Reference != "Result" {
			t.Fatalf("generic reference diagnostic = %+v", diagnostic)
		}
		kinds = append(kinds, diagnostic.Kind)
	}
	slices.Sort(kinds)
	if !slices.Equal(kinds, want) {
		t.Fatalf("diagnostics = %+v, want one field and one inheritance diagnostic", graph.Diagnostics)
	}
}

func TestCSharpBaseListKindsFollowAnalysedDeclarations(t *testing.T) {
	app := csharpSource(t, "App.cs", `using Shop.Contracts;
namespace Shop.App {
    public class Widget : IClassLike { }
    public class Gadget : Shape, IOther { }
}`)
	contracts := csharpSource(t, "Contracts.cs", "namespace Shop.Contracts { public class IClassLike { } public interface Shape { } public interface IOther { } }")
	graph := javaBuild(t, []Source{app, contracts}, DeclaredTypes)
	kinds := map[string]relations.Kind{}
	for _, relation := range javaDependency(t, graph, csharpID("Shop.App"), csharpID("Shop.Contracts")).TypeRelations {
		kinds[relation.From+"->"+relation.To] = relation.Kind
	}
	want := map[string]relations.Kind{
		"Shop.App.Widget->Shop.Contracts.IClassLike": relations.Inheritance,
		"Shop.App.Gadget->Shop.Contracts.Shape":      relations.Implementation,
		"Shop.App.Gadget->Shop.Contracts.IOther":     relations.Implementation,
	}
	for key, kind := range want {
		if kinds[key] != kind {
			t.Errorf("%s = %q, want %q", key, kinds[key], kind)
		}
	}
	if len(app.Unit.Types[1].Extends) != 1 {
		t.Fatalf("classification modified the source unit: %+v", app.Unit.Types[1])
	}
}

func TestCSharpPartialTypesAcrossFiles(t *testing.T) {
	first := csharpSource(t, "Order.cs", "namespace Shop; public partial class Order { Line line; }")
	second := csharpSource(t, "Order.More.cs", "using Shop.Pricing;\nnamespace Shop; public partial class Order { Money total; } public class Line { }")
	pricing := csharpSource(t, "Money.cs", "namespace Shop.Pricing; public class Money { Shop.Order owner; }")
	graph := javaBuild(t, []Source{first, second, pricing}, DeclaredTypes)
	if got := csharpEdges(graph); !slices.Equal(got, []string{
		"Shop -> Shop.Pricing field:Shop.Pricing.Money",
		"Shop.Pricing -> Shop field:Shop.Order",
	}) {
		t.Fatalf("edges = %q", got)
	}
	for _, diagnostic := range graph.Diagnostics {
		if diagnostic.Status == Ambiguous {
			t.Fatalf("partial parts are one declaration: %+v", diagnostic)
		}
	}
}

func TestCSharpFileLocalTypesAreSeenOnlyFromTheirFile(t *testing.T) {
	first := csharpSource(t, "a.cs", "namespace N; file class Helper { public int A; } public class UsesA { private Helper h; }")
	second := csharpSource(t, "b.cs", "namespace N; file class Helper { public string B; } public class UsesB { private Helper h; }")
	second.Context = "other"
	shapes := csharpSource(t, "Shapes.cs", "namespace Shapes; file class Helper { } public class Circle { private Helper h; }")
	more := csharpSource(t, "More.cs", "namespace More; file class Helper { }")
	user := csharpSource(t, "User.cs", "namespace App; using Shapes; using More; public class User { private Helper h; private Shapes.Helper q; }")
	graph := javaBuild(t, []Source{first, second, shapes, more, user}, DeclaredTypes)
	if edges := csharpEdges(graph); len(edges) != 0 {
		t.Fatalf("another file's file-local type was a dependency: %q", edges)
	}
	var diagnostics []string
	for _, diagnostic := range graph.Diagnostics {
		diagnostics = append(diagnostics, string(diagnostic.Status)+" "+diagnostic.Owner+" "+diagnostic.Reference)
	}
	slices.Sort(diagnostics)
	if want := []string{"unresolved App.User Helper", "unresolved App.User Shapes.Helper"}; !slices.Equal(diagnostics, want) {
		t.Fatalf("diagnostics = %q, want %q", diagnostics, want)
	}
}
