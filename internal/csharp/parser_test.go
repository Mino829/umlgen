package csharp

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/relations"
)

func parse(t *testing.T, path, source string) *model.SourceUnit {
	t.Helper()
	unit, err := ParseSource(path, []byte(source))
	if err != nil {
		t.Fatalf("ParseSource(%s): %v", path, err)
	}
	return unit
}

func find(t *testing.T, types []model.Type, qualified string) model.Type {
	t.Helper()
	for _, typ := range types {
		if typ.QualifiedName() == qualified {
			return typ
		}
	}
	t.Fatalf("type %s not found in %v", qualified, names(types))
	return model.Type{}
}

func names(types []model.Type) []string {
	var result []string
	for _, typ := range types {
		result = append(result, typ.QualifiedName())
	}
	return result
}

func referenceNames(references []model.TypeReference) []string {
	var result []string
	for _, reference := range references {
		result = append(result, reference.Name)
	}
	return result
}

func TestParsesDeclarationKindsAndMembers(t *testing.T) {
	unit := parse(t, "Shop.cs", `namespace Shop;

public abstract class Order<TKey, out TLine> where TKey : notnull
{
    public const int Limit = 10;
    private readonly List<TLine> _lines = new(), _archive;
    public Customer? Customer { get; init; }
    public static event EventHandler? Changed;
    protected internal int this[int index] => index;
    public Order() { }
    public abstract Task<IEnumerable<TLine>> LoadAsync<TFilter>(TFilter filter, params string[] tags);
    public static Order<TKey, TLine> operator +(Order<TKey, TLine> left, Order<TKey, TLine> right) => left;
    public static explicit operator int(Order<TKey, TLine> order) => 0;
    void IDisposable.Dispose() { }
    ~Order() { }
}
internal struct Point { public (int X, int Y) Pair; public int[,] Grid; }
public interface IRepository<in T> { T Find(int id); void Save(T item) { } static int Count() => 0; string Name { get; } }
public enum Status : byte { Draft, Placed = 4 }
public record Person(string First, string? Last);
public readonly record struct Money(decimal Amount, string Currency);
public static class Extensions { }
public sealed class Handler(ILogger logger, Options options) { }
public delegate TResult Transformer<T, TResult>(T input);
file class Hidden { }
`)
	if unit.Language != "csharp" || unit.Package.Name != "Shop" {
		t.Fatalf("unit = %s %q", unit.Language, unit.Package.Name)
	}
	order := find(t, unit.Types, "Shop.Order`2")
	if order.Kind != model.Class || !order.Abstract || order.Visibility != model.Public || order.TypeParameters != "<TKey, out TLine>" ||
		!slices.Equal(order.TypeParameterNames, []string{"TKey", "TLine"}) {
		t.Fatalf("order = %+v", order)
	}
	var fields []string
	for _, field := range order.Fields {
		fields = append(fields, string(field.Visibility)+" "+field.Name+": "+field.Type+map[bool]string{true: " static"}[field.Static])
	}
	wantFields := []string{
		"public Limit: int static", "private _lines: List<TLine>", "private _archive: List<TLine>",
		"public Customer: Customer?", "public Changed: EventHandler? static",
	}
	if !slices.Equal(fields, wantFields) {
		t.Fatalf("fields = %q", fields)
	}
	var methods []string
	for _, method := range order.Methods {
		var parameters []string
		for _, parameter := range method.Parameters {
			parameters = append(parameters, parameter.Name+": "+parameter.Type)
		}
		methods = append(methods, string(method.Visibility)+" "+method.Name+"("+strings.Join(parameters, ", ")+"): "+method.ReturnType)
	}
	wantMethods := []string{
		"protected this(index: int): int",
		"public Order(): ",
		"public LoadAsync(filter: TFilter, tags: string[]): Task<IEnumerable<TLine>>",
		"public operator +(left: Order<TKey, TLine>, right: Order<TKey, TLine>): Order<TKey, TLine>",
		"public explicit operator(order: Order<TKey, TLine>): int",
		"private IDisposable.Dispose(): void",
	}
	if !slices.Equal(methods, wantMethods) {
		t.Fatalf("methods = %q", methods)
	}
	load := order.Methods[2]
	if !load.Abstract || !slices.Equal(load.TypeParameterNames, []string{"TKey", "TLine", "TFilter"}) || !order.Methods[1].Constructor {
		t.Fatalf("LoadAsync = %+v", load)
	}

	point := find(t, unit.Types, "Shop.Point")
	if point.Kind != model.Struct || point.Visibility != model.Package || point.Fields[0].Type != "(X: int, Y: int)" || point.Fields[1].Type != "int[,]" {
		t.Fatalf("point = %+v", point)
	}
	repository := find(t, unit.Types, "Shop.IRepository`1")
	if repository.Kind != model.Interface || repository.TypeParameters != "<in T>" || len(repository.Fields) != 1 || repository.Fields[0].Visibility != model.Public {
		t.Fatalf("repository = %+v", repository)
	}
	abstract := map[string]bool{}
	for _, method := range repository.Methods {
		abstract[method.Name] = method.Abstract
	}
	if !abstract["Find"] || abstract["Save"] || abstract["Count"] {
		t.Fatalf("interface abstract methods = %v", abstract)
	}
	if status := find(t, unit.Types, "Shop.Status"); status.Kind != model.Enum || !slices.Equal(status.EnumValues, []string{"Draft", "Placed"}) || len(status.Extends) != 0 {
		t.Fatalf("status = %+v", status)
	}
	person := find(t, unit.Types, "Shop.Person")
	if person.Kind != model.Record || len(person.Stereotypes) != 0 || len(person.Fields) != 2 || person.Fields[1].Type != "string?" || person.Fields[1].Visibility != model.Public {
		t.Fatalf("person = %+v", person)
	}
	if money := find(t, unit.Types, "Shop.Money"); money.Kind != model.Record || !slices.Equal(money.Stereotypes, []string{"struct"}) {
		t.Fatalf("money = %+v", money)
	}
	if extensions := find(t, unit.Types, "Shop.Extensions"); !slices.Equal(extensions.Stereotypes, []string{"static"}) {
		t.Fatalf("extensions = %+v", extensions)
	}
	handler := find(t, unit.Types, "Shop.Handler")
	if !handler.Sealed || len(handler.Methods) != 1 || !handler.Methods[0].Constructor || len(handler.Methods[0].Parameters) != 2 || len(handler.Fields) != 0 {
		t.Fatalf("primary constructor = %+v", handler)
	}
	transformer := find(t, unit.Types, "Shop.Transformer`2")
	if !slices.Equal(transformer.Stereotypes, []string{"delegate"}) || transformer.Methods[0].Name != "Invoke" || transformer.Methods[0].ReturnType != "TResult" ||
		!slices.Equal(transformer.TypeParameterNames, []string{"T", "TResult"}) {
		t.Fatalf("delegate = %+v", transformer)
	}
	if hidden := find(t, unit.Types, "Shop.Hidden"); hidden.Visibility != model.Private {
		t.Fatalf("file-local type = %+v", hidden)
	}
}

func TestNestedTypesSeeEnclosingTypeParameters(t *testing.T) {
	unit := parse(t, "Tree.cs", `namespace Graphs {
    public class Tree<T> {
        Node root;
        class Node { T value; Node[] children; }
        public interface IVisitor { void Visit(Node node); }
    }
}`)
	node := find(t, unit.Types, "Graphs.Tree.Node")
	if !slices.Equal(node.Enclosing, []string{"Tree"}) || node.Visibility != model.Private || !slices.Equal(node.TypeParameterNames, []string{"T"}) {
		t.Fatalf("node = %+v", node)
	}
	if visitor := find(t, unit.Types, "Graphs.Tree.IVisitor"); visitor.Visibility != model.Public {
		t.Fatalf("visitor = %+v", visitor)
	}
	analysis := relations.Analyze(relations.Input{Types: Finalize(unit.Types)}, false)
	var edges []string
	for _, relation := range analysis.Relations {
		edges = append(edges, relation.From+" -> "+relation.To+" "+relation.Multiplicity)
	}
	// Nested types are qualified by the plain name of their generic container.
	want := []string{"Graphs.Tree.IVisitor -> Graphs.Tree.Node 1", "Graphs.Tree.Node -> Graphs.Tree.Node *", "Graphs.Tree`1 -> Graphs.Tree.Node 1"}
	if !slices.Equal(edges, want) {
		t.Fatalf("edges = %q", edges)
	}
}

func TestMemberTypeOfConstructedGenericTypeBindsNestedType(t *testing.T) {
	unit := parse(t, "Tree.cs", `namespace Graphs;
public class Tree<T> { public class Node { } }
public class Node { }
public class Order { }
public class User : Tree<int>.Node {
    Tree<int>.Node root;
    Tree<Order>.Node? branch;
    System.Collections.Generic.List<Tree<int>.Node> nodes;
}`)
	analysis := relations.Analyze(relations.Input{Types: Finalize(unit.Types)}, false)
	var edges []string
	for _, relation := range analysis.Relations {
		edges = append(edges, relation.From+" -"+string(relation.Kind)+"-> "+relation.To+" "+relation.Label+" "+relation.Multiplicity)
	}
	slices.Sort(edges)
	// The member type is qualified by the plain name of its generic container;
	// the unrelated top-level Node is never bound, and type arguments are
	// still references.
	want := []string{
		"Graphs.User -field-> Graphs.Order branch 0..1",
		"Graphs.User -field-> Graphs.Tree.Node branch 0..1",
		"Graphs.User -field-> Graphs.Tree.Node nodes *",
		"Graphs.User -field-> Graphs.Tree.Node root 1",
		"Graphs.User -inheritance-> Graphs.Tree.Node  ",
	}
	if !slices.Equal(edges, want) {
		t.Fatalf("edges = %q, want %q", edges, want)
	}
}

func TestNamespacesAndUsingDirectives(t *testing.T) {
	unit := parse(t, "Mixed.cs", `global using System.Linq;
extern alias Legacy;
using System;
using static Shop.Events;
using Store = Shop.Persistence.IStore<int>;
namespace Shop.Domain
{
    using Shop.Catalog;
    namespace Orders { class Order { } }
    class Customer { }
}
namespace Shop.Billing { class Invoice { } }
`)
	if got := names(unit.Types); !slices.Equal(got, []string{"Shop.Domain.Orders.Order", "Shop.Domain.Customer", "Shop.Billing.Invoice"}) {
		t.Fatalf("types = %q", got)
	}
	if unit.Package.Name != "Shop.Domain.Orders" {
		t.Fatalf("unit package = %q", unit.Package.Name)
	}
	type using struct {
		name, alias, scope       string
		static, wildcard, global bool
	}
	var usings []using
	for _, imported := range unit.Imports {
		usings = append(usings, using{imported.Name, imported.Alias, imported.Scope, imported.Static, imported.Wildcard, imported.Global})
	}
	want := []using{
		{"System.Linq", "", "", false, true, true},
		{"System", "", "", false, true, false},
		{"Shop.Events", "", "", true, true, false},
		{"Shop.Persistence.IStore<int>", "Store", "", false, false, false},
		{"Shop.Catalog", "", "Shop.Domain", false, true, false},
	}
	if !slices.Equal(usings, want) {
		t.Fatalf("usings = %+v", usings)
	}
	var codes []string
	for _, diagnostic := range unit.Diagnostics {
		codes = append(codes, diagnostic.Code)
	}
	if !slices.Equal(codes, []string{DiagnosticExternAlias}) {
		t.Fatalf("diagnostics = %q", codes)
	}
	for _, typ := range unit.Types {
		if len(typ.Imports) != len(unit.Imports) {
			t.Fatalf("%s does not share file imports", typ.Name)
		}
	}
}

func TestFileScopedNamespaceAppliesToFollowingDeclarations(t *testing.T) {
	unit := parse(t, "A.cs", "using X;\nnamespace App.Core;\nusing Y;\npublic class A { }\npublic class B { }\n")
	if got := names(unit.Types); !slices.Equal(got, []string{"App.Core.A", "App.Core.B"}) {
		t.Fatalf("types = %q", got)
	}
	if unit.Imports[0].Scope != "" || unit.Imports[1].Scope != "App.Core" {
		t.Fatalf("using scopes = %+v", unit.Imports)
	}
	empty := parse(t, "Empty.cs", "namespace Only.Namespace { }\n")
	if empty.Package.Name != "Only.Namespace" || len(empty.Types) != 0 {
		t.Fatalf("empty namespace unit = %+v", empty)
	}
}

func TestPreprocessorBranchesAreKeptWithDiagnostic(t *testing.T) {
	unit := parse(t, "Conditional.cs", `namespace App;
#region Types
#if NET8_0
public class Modern { }
#else
public class Legacy { }
#endif
#endregion
public class Host {
#if DEBUG
    public int Trace;
#endif
}`)
	if got := names(unit.Types); !slices.Equal(got, []string{"App.Modern", "App.Legacy", "App.Host"}) {
		t.Fatalf("types = %q", got)
	}
	if host := find(t, unit.Types, "App.Host"); len(host.Fields) != 1 {
		t.Fatalf("host = %+v", host)
	}
	if len(unit.Diagnostics) != 2 || unit.Diagnostics[0].Code != DiagnosticConditional {
		t.Fatalf("diagnostics = %+v", unit.Diagnostics)
	}
}

func TestConditionalAndFileLocalTypesAreNamesakes(t *testing.T) {
	unit := parse(t, "Namesakes.cs", `namespace App;
#if NET8_0
public class Widget { public class Part { } }
#else
public class Widget { public class Part { } }
#endif
file class Helper { class Inner { } }
public class Host {
#if DEBUG
    class Probe { }
#endif
    class Fixed { }
}`)
	var namesakes, fileLocal []string
	for _, typ := range unit.Types {
		if typ.Namesake {
			namesakes = append(namesakes, typ.QualifiedName())
		}
		if typ.FileLocal {
			fileLocal = append(fileLocal, typ.QualifiedName())
		}
	}
	want := []string{"App.Widget", "App.Widget.Part", "App.Widget", "App.Widget.Part", "App.Helper", "App.Helper.Inner", "App.Host.Probe"}
	if !slices.Equal(namesakes, want) {
		t.Fatalf("namesakes = %q, want %q", namesakes, want)
	}
	if want := []string{"App.Helper", "App.Helper.Inner"}; !slices.Equal(fileLocal, want) {
		t.Fatalf("file-local = %q, want %q", fileLocal, want)
	}
}

func TestFileLocalTypesAreSeenOnlyFromTheirFile(t *testing.T) {
	a := parse(t, "a.cs", `namespace N;
file class Helper { public int A; }
public class UsesA { private Helper h; }
file interface IShape { }
public class Shape : IShape { }
file partial class Part { int x; }
file partial class Part { int y; }`)
	b := parse(t, "b.cs", `namespace N;
file class Helper { public string B; }
public class UsesB { private Helper h; }
file partial class Part { }`)
	c := parse(t, "c.cs", `namespace N;
public class IShape { }
public class Square : IShape { }
public class UsesC { private Helper h; }`)
	d := parse(t, "d.cs", "namespace M; public class UsesD { private N.Helper h; }")
	finalized := Finalize(slices.Concat(a.Types, b.Types, c.Types, d.Types))
	var parts []int
	for _, typ := range finalized {
		if typ.Name == "Part" {
			parts = append(parts, len(typ.Fields))
		}
	}
	if !slices.Equal(parts, []int{2, 0}) {
		t.Fatalf("file-local partial types of two files: fields %v, want one merged part per file", parts)
	}
	// A file-local declaration shadows a namesake of another file.
	if shape := find(t, finalized, "N.Shape"); len(shape.Extends) != 0 || !slices.Equal(referenceNames(shape.Implements), []string{"IShape"}) {
		t.Errorf("Shape bases = %+v / %+v, want the file-local interface", shape.Extends, shape.Implements)
	}
	if square := find(t, finalized, "N.Square"); !slices.Equal(referenceNames(square.Extends), []string{"IShape"}) {
		t.Errorf("Square bases = %+v / %+v, want the class of its own file", square.Extends, square.Implements)
	}
	analysis := relations.Analyze(relations.Input{Types: finalized}, true)
	var edges []string
	for _, relation := range analysis.Relations {
		if relation.Kind == relations.Field {
			edges = append(edges, relation.From+" -> "+relation.To)
		}
	}
	if want := []string{"N.UsesA -> N.Helper", "N.UsesB -> N.Helper"}; !slices.Equal(edges, want) {
		t.Fatalf("field edges = %q, want %q", edges, want)
	}
	var unresolved []string
	for _, diagnostic := range analysis.Diagnostics {
		if diagnostic.Status == relations.StatusUnresolved {
			unresolved = append(unresolved, diagnostic.From+" "+diagnostic.Reference)
		}
	}
	if want := []string{"M.UsesD N.Helper", "N.UsesC Helper"}; !slices.Equal(unresolved, want) {
		t.Fatalf("unresolved = %q, want %q", unresolved, want)
	}
}

func TestAllowsRefStructAntiConstraintIsIgnored(t *testing.T) {
	unit := parse(t, "Holder.cs", `namespace N;
public class Item { }
public class Holder<T> where T : allows ref struct { public Item I; }
public class Many<T, U>
    where T : class, /* allows ref struct */ allows ref struct
    where U : allows
        ref struct
{
    public void M<V>() where V : IDisposable, allows ref struct { }
    public string Text = "where T : allows ref struct";
}
public delegate void Callback<T>(T value) where T : allows ref struct;
public class After { public Item I; }`)
	if after := find(t, unit.Types, "N.After"); after.Line != 13 || after.Fields[0].Line != 13 {
		t.Fatalf("After moved: %+v", after)
	}
	if many := find(t, unit.Types, "N.Many`2"); len(many.Methods) != 1 || many.Methods[0].Line != 9 || len(many.Fields) != 1 {
		t.Fatalf("Many = %+v", many)
	}
	find(t, unit.Types, "N.Callback`1")
	analysis := relations.Analyze(relations.Input{Types: Finalize(unit.Types)}, false)
	if len(analysis.Relations) != 2 || analysis.Relations[0].From != "N.After" || analysis.Relations[1].From != "N.Holder`1" || analysis.Relations[1].To != "N.Item" {
		t.Fatalf("relations = %+v", analysis.Relations)
	}
	if _, err := ParseSource("Broken.cs", []byte("class H<T> where T : allows class { }")); err == nil {
		t.Fatal("an anti-constraint other than ref struct parsed")
	}
}

func TestExtensionBlockMembersBelongToStaticClass(t *testing.T) {
	unit := parse(t, "Extensions.cs", `namespace App;
public class Widget { }
public static class WidgetExtensions
{
    extension(Widget widget)
    {
        public int Size => 0;
        public void Grow(int by) { }
        public static Widget Create() => new();
        public static Widget operator +(Widget left, Widget right) => left;
    }
    extension<T>(System.Collections.Generic.List<T> items) where T : Widget
    {
        public T First => items[0];
    }
    public static void Classic(this Widget widget) { }
}`)
	extensions := find(t, unit.Types, "App.WidgetExtensions")
	var got []string
	for _, method := range extensions.Methods {
		var parameters []string
		for _, parameter := range method.Parameters {
			parameters = append(parameters, parameter.Name+" "+parameter.Type)
		}
		signature := method.Name + "(" + strings.Join(parameters, ", ") + "): " + method.ReturnType
		if method.Static {
			signature = "static " + signature
		}
		got = append(got, signature)
	}
	want := []string{
		"Size(widget Widget): int",
		"Grow(widget Widget, by int): void",
		"static Create(widget Widget): Widget",
		"static operator +(left Widget, right Widget): Widget",
		"First(items System.Collections.Generic.List<T>): T",
		"static Classic(widget Widget): void",
	}
	if !slices.Equal(got, want) || len(unit.Types) != 2 {
		t.Fatalf("members = %q, want %q (types %q)", got, want, names(unit.Types))
	}
	analysis := relations.Analyze(relations.Input{Types: Finalize(unit.Types)}, true)
	for _, diagnostic := range analysis.Diagnostics {
		if diagnostic.Reference == "T" {
			t.Fatalf("extension type parameter treated as a type: %+v", diagnostic)
		}
	}
	if len(analysis.Relations) == 0 {
		t.Fatal("receiver parameters gave no relations")
	}
	for _, relation := range analysis.Relations {
		if relation.To != "App.Widget" {
			t.Fatalf("relation = %+v", relation)
		}
	}
}

func TestTypeSpellingKeepsTupleNamesAndDropsGlobalQualifier(t *testing.T) {
	unit := parse(t, "Types.cs", `class Types {
    global::System.Collections.Generic.List<(int Id, global::Shop.Order Order)> pairs;
    ref readonly int Peek() => ref pairs[0].Id;
    Dictionary<string, Order?[]>? index;
}`)
	types := unit.Types[0]
	if types.Package != "" || unit.Package.Name != "" {
		t.Fatalf("global namespace = %q", types.Package)
	}
	if got := types.Fields[0].Type; got != "System.Collections.Generic.List<(Id: int, Order: Shop.Order)>" {
		t.Fatalf("tuple field = %q", got)
	}
	if got := types.Methods[0].ReturnType; got != "ref readonly int" {
		t.Fatalf("ref return = %q", got)
	}
	if got := types.Fields[1].Type; got != "Dictionary<string, Order?[]>?" {
		t.Fatalf("nullable field = %q", got)
	}
}

func TestSyntaxErrorFailsFile(t *testing.T) {
	unit, err := ParseSource("Broken.cs", []byte("namespace App;\npublic class Broken {\n    public int X\n"))
	if err == nil || !strings.Contains(err.Error(), "C# syntax error at line") {
		t.Fatalf("err = %v", err)
	}
	if len(unit.Diagnostics) != 1 || unit.Diagnostics[0].Code != "syntax-error" || len(unit.Types) != 0 {
		t.Fatalf("unit = %+v", unit)
	}
}

func TestRecoverDeclaredPackage(t *testing.T) {
	for source, want := range map[string]string{
		"using X;\nnamespace App.Core;\nclass A { void M( }":         "App.Core",
		"namespace App.Core { class A { void M( } }":                 "App.Core",
		"namespace A { } namespace B { }":                            "",
		"namespace A { namespace B { } }":                            "",
		"class Global { }\nnamespace A { }":                          "",
		"class Global { void M( }":                                   "",
		"namespace A { class X { } }\nnamespace B { class Y { } } (": "",
	} {
		if got := RecoverDeclaredPackage([]byte(source)); got != want {
			t.Errorf("RecoverDeclaredPackage(%q) = %q, want %q", source, got, want)
		}
	}
}

func TestFinalizeMergesPartialTypesAcrossFiles(t *testing.T) {
	first := parse(t, "Order.cs", `using Shop.Pricing;
namespace Shop;
public partial class Order : Entity { private Money total; public void Place() { } }`)
	second := parse(t, "Order.Lines.cs", `using System.Collections.Generic;
namespace Shop;
partial class Order : IAggregate, IComparable<Order> { private List<Line> lines; }
public class Entity { }
public interface IAggregate { }
public class Line { }
public partial class Order { public sealed class Line { } }`)
	pricing := parse(t, "Money.cs", "namespace Shop.Pricing; public record struct Money(decimal Amount);")
	types := slices.Concat(first.Types, second.Types, pricing.Types)
	finalized := Finalize(types)
	if got := names(finalized); !slices.Equal(got, []string{"Shop.Entity", "Shop.IAggregate", "Shop.Line", "Shop.Order", "Shop.Order.Line", "Shop.Pricing.Money"}) {
		t.Fatalf("finalized = %q", got)
	}
	order := find(t, finalized, "Shop.Order")
	if order.Source != "Order.cs" || order.Line != 3 || order.Visibility != model.Public || len(order.Fields) != 2 || len(order.Methods) != 1 {
		t.Fatalf("merged order = %+v", order)
	}
	if order.Fields[1].Source != "Order.Lines.cs" {
		t.Fatalf("merged member lost its part location: %+v", order.Fields[1])
	}
	if got := referenceNames(order.Extends); !slices.Equal(got, []string{"Entity"}) {
		t.Fatalf("extends = %q", got)
	}
	if got := referenceNames(order.Implements); !slices.Equal(got, []string{"IComparable<Order>", "IAggregate"}) {
		t.Fatalf("implements = %q", got)
	}
	if len(first.Types[0].Fields) != 1 || len(first.Types[0].Implements) != 0 {
		t.Fatalf("Finalize modified the canonical unit: %+v", first.Types[0])
	}
	analysis := relations.Analyze(relations.Input{Types: finalized}, false)
	var edges []string
	for _, relation := range analysis.Relations {
		edges = append(edges, relation.From+" -"+string(relation.Kind)+"-> "+relation.To+" "+relation.Multiplicity)
	}
	want := []string{
		"Shop.Order -inheritance-> Shop.Entity ",
		"Shop.Order -implementation-> Shop.IAggregate ",
		"Shop.Order -field-> Shop.Order.Line *",
		"Shop.Order -field-> Shop.Pricing.Money 1",
	}
	if !slices.Equal(edges, want) {
		t.Fatalf("edges = %q", edges)
	}
}

func TestFinalizeCollapsesPartialMemberPairs(t *testing.T) {
	const definitionPath = "Definition.cs"
	defined := parse(t, definitionPath, `namespace Demo;
public partial class Widget {
    partial void Changed(int value);
    partial void Changed(ref int byRef);
    partial void Changed<T>(int generic);
    void Changed(string text) { }
    partial void Hook();
    partial void Local();
    partial void Local() { }
    public partial int Count { get; }
    public partial string Label { get; }
    public partial int this[int index] { get; }
}`)
	implemented := parse(t, "Implementation.cs", `namespace Demo;
public partial class Widget {
    partial void Changed(int implValue) { }
    partial void Changed(ref int implRef) { }
    partial void Changed<T>(int implGeneric) { }
    public partial int Count => 1;
    public partial string Label { get { return ""; } }
    public partial int this[int implIndex] => implIndex;
}`)
	for _, types := range [][]model.Type{
		slices.Concat(defined.Types, implemented.Types),
		slices.Concat(implemented.Types, defined.Types),
		defined.Types,
	} {
		widget := find(t, Finalize(types), "Demo.Widget")
		var fields, methods []string
		for _, field := range widget.Fields {
			fields = append(fields, field.Name+"@"+field.Source)
		}
		for _, method := range widget.Methods {
			name := method.Name
			if len(method.Parameters) != 0 {
				name += "(" + method.Parameters[0].Name + ")"
			}
			methods = append(methods, name+"@"+method.Source)
		}
		slices.Sort(fields)
		slices.Sort(methods)
		if want := []string{"Count@Definition.cs", "Label@Definition.cs"}; !slices.Equal(fields, want) {
			t.Errorf("fields = %q, want %q", fields, want)
		}
		if want := []string{
			"Changed(byRef)@Definition.cs", "Changed(generic)@Definition.cs", "Changed(text)@Definition.cs",
			"Changed(value)@Definition.cs", "Hook@Definition.cs", "Local@Definition.cs", "this(index)@Definition.cs",
		}; !slices.Equal(methods, want) {
			t.Errorf("methods = %q, want %q", methods, want)
		}
	}
	if widget := find(t, Finalize(implemented.Types), "Demo.Widget"); len(widget.Fields) != 2 || len(widget.Methods) != 4 {
		t.Fatalf("unpaired implementations disappeared: fields=%+v methods=%+v", widget.Fields, widget.Methods)
	}
}

func TestGenericArityDistinguishesDeclarations(t *testing.T) {
	unit := parse(t, "Result.cs", `namespace Demo;
public class Result { }
public class Result<T> : Result { }
public interface IHandler { }
public interface IHandler<T> : IHandler { }
public class Pair<A, B> { }
public class Uses { Result<int> generic; Result plain; IHandler<string> handler; Pair<int, Result<string>> pair; }
public partial class Box { int a; }
public partial class Box<T> { T b; }`)
	aliased := parse(t, "Aliased.cs", `using R = Demo.Result<int>;
namespace Other;
public class Aliased { R r; }`)
	finalized := Finalize(slices.Concat(unit.Types, aliased.Types))
	want := []string{"Demo.Box", "Demo.Box`1", "Demo.IHandler", "Demo.IHandler`1", "Demo.Pair`2", "Demo.Result", "Demo.Result`1", "Demo.Uses", "Other.Aliased"}
	if got := names(finalized); !slices.Equal(got, want) {
		t.Fatalf("finalized = %q, want %q", got, want)
	}
	if box := find(t, finalized, "Demo.Box`1"); box.DisplayName() != "Box<T>" || len(box.Fields) != 1 {
		t.Fatalf("generic partial Box merged with Box: %+v", box)
	}
	analysis := relations.Analyze(relations.Input{Types: finalized}, false)
	var edges []string
	for _, relation := range analysis.Relations {
		edges = append(edges, relation.From+" -"+string(relation.Kind)+"-> "+relation.To+" "+relation.Label)
	}
	wantEdges := []string{
		"Demo.IHandler`1 -inheritance-> Demo.IHandler ",
		"Demo.Result`1 -inheritance-> Demo.Result ",
		"Demo.Uses -field-> Demo.IHandler`1 handler",
		"Demo.Uses -field-> Demo.Pair`2 pair",
		"Demo.Uses -field-> Demo.Result plain",
		"Demo.Uses -field-> Demo.Result`1 generic",
		"Demo.Uses -field-> Demo.Result`1 pair",
		"Other.Aliased -field-> Demo.Result`1 r",
	}
	slices.Sort(edges)
	if !slices.Equal(edges, wantEdges) {
		t.Fatalf("edges = %q, want %q", edges, wantEdges)
	}
}

func TestGenericBaseOutsideDiagramDoesNotBindNonGenericType(t *testing.T) {
	unit := parse(t, "Result.cs", `namespace Demo;
public class Result { }
public class Result<T> { }
public class Derived : Result<int> { }`)
	finalized := Finalize(unit.Types)
	selected := []model.Type{find(t, finalized, "Demo.Derived"), find(t, finalized, "Demo.Result")}
	for _, analysis := range []relations.Analysis{
		relations.Analyze(relations.Input{Types: selected, Known: finalized}, true),
		relations.Analyze(relations.Input{Types: finalized}, true).Select(selected),
	} {
		if len(analysis.Relations) != 0 || len(analysis.Diagnostics) != 1 {
			t.Fatalf("relations = %+v, diagnostics = %+v", analysis.Relations, analysis.Diagnostics)
		}
		got := analysis.Diagnostics[0]
		if got.Kind != relations.Inheritance || got.Status != relations.StatusOutsideDiagram ||
			got.Reference != "Result" || got.Target != "Demo.Result`1" {
			t.Fatalf("generic base diagnostic = %+v", got)
		}
	}
}

func TestBaseListClassificationUsesDeclarationsNotNames(t *testing.T) {
	unit := parse(t, "Bases.cs", `namespace App;
public class IWidget { }
public interface Shape { }
public class A : IWidget { }
public class B : Shape { }
public class C : External, Shape { }
public record D : Shape;
public struct E : Shape, IWidgetLike { }
public interface F : Shape, External { }
public class Twin { }
public class Twin { }`)
	finalized := Finalize(unit.Types)
	for name, want := range map[string][2][]string{
		"App.A": {{"IWidget"}, nil},
		"App.B": {nil, {"Shape"}},
		"App.C": {{"External"}, {"Shape"}},
		"App.D": {nil, {"Shape"}},
		"App.E": {nil, {"Shape", "IWidgetLike"}},
		"App.F": {{"Shape", "External"}, nil},
	} {
		typ := find(t, finalized, name)
		if !slices.Equal(referenceNames(typ.Extends), want[0]) || !slices.Equal(referenceNames(typ.Implements), want[1]) {
			t.Errorf("%s extends=%q implements=%q, want %q", name, referenceNames(typ.Extends), referenceNames(typ.Implements), want)
		}
	}
	twins := 0
	for _, typ := range finalized {
		if typ.Name == "Twin" {
			twins++
		}
	}
	if twins != 2 {
		t.Fatalf("non-partial namesakes were merged: %d", twins)
	}
}

func TestMultiplicities(t *testing.T) {
	unit := parse(t, "Holder.cs", `namespace App;
public class Item { }
public class Holder {
    Item one; Item? maybe; Nullable<Item> boxed; Item[] array; Item[,] grid; Item?[] sparse;
    List<Item> list; IEnumerable<Item> sequence; IReadOnlyDictionary<string, Item> map; List<Item>? optionalList;
    HashSet<Item> set; Task<Item> pending; List<Item>.Enumerator cursor;
}`)
	analysis := relations.Analyze(relations.Input{Types: Finalize(unit.Types)}, false)
	got := map[string]string{}
	for _, relation := range analysis.Relations {
		got[relation.Label] = relation.Multiplicity
	}
	want := map[string]string{
		"one": "1", "maybe": "0..1", "boxed": "0..1", "array": "*", "grid": "*", "sparse": "*",
		"list": "*", "sequence": "*", "map": "*", "optionalList": "*", "set": "*", "pending": "1", "cursor": "1",
	}
	for label, multiplicity := range want {
		if got[label] != multiplicity {
			t.Errorf("%s multiplicity = %q, want %q", label, got[label], multiplicity)
		}
	}
}

func TestNameLookupFollowsNamespacesAndUsings(t *testing.T) {
	files := []*model.SourceUnit{
		parse(t, "Model.cs", `namespace Shop { public class Root { } }
namespace Shop.Domain { public class Order { } public class Shared { } }
namespace Shop.Catalog { public class Product { } public class Shared { } public static class Events { public class Placed { } } }
namespace Other { public class Order { } }`),
		parse(t, "Uses.cs", `using Shop.Catalog;
using Domain = Shop.Domain;
using static Shop.Catalog.Events;
namespace Shop.App
{
    using Shop.Domain;
    public class Service {
        Root root;            // enclosing namespace
        Order order;          // using in the namespace declaration
        Product product;      // compilation-unit using
        Domain.Order aliased; // alias qualifier
        Placed placed;        // using static nested type
        Shared shared;        // the namespace declaration's using precedes the file's
        Other.Order qualified;
        Missing missing;
    }
}
namespace Shop.Elsewhere { public class Client { Order order; } }`),
		parse(t, "Ambiguous.cs", `using Shop.Domain;
using Shop.Catalog;
namespace Shop.Third { class Mixed { Shared shared; } }`),
	}
	var types []model.Type
	for _, unit := range files {
		types = append(types, unit.Types...)
	}
	analysis := relations.Analyze(relations.Input{Types: Finalize(types)}, true)
	targets := map[string]string{}
	for _, relation := range analysis.Relations {
		targets[relation.From+"."+relation.Label] = relation.To
	}
	want := map[string]string{
		"Shop.App.Service.root":      "Shop.Root",
		"Shop.App.Service.order":     "Shop.Domain.Order",
		"Shop.App.Service.product":   "Shop.Catalog.Product",
		"Shop.App.Service.aliased":   "Shop.Domain.Order",
		"Shop.App.Service.placed":    "Shop.Catalog.Events.Placed",
		"Shop.App.Service.qualified": "Other.Order",
		"Shop.App.Service.shared":    "Shop.Domain.Shared",
	}
	for key, target := range want {
		if targets[key] != target {
			t.Errorf("%s -> %q, want %q", key, targets[key], target)
		}
	}
	for _, key := range []string{"Shop.Third.Mixed.shared", "Shop.App.Service.missing", "Shop.Elsewhere.Client.order"} {
		if target, ok := targets[key]; ok {
			t.Errorf("%s resolved to %s, want unresolved", key, target)
		}
	}
	unresolved := map[string]bool{}
	for _, diagnostic := range analysis.Diagnostics {
		unresolved[diagnostic.Reference] = true
	}
	if !unresolved["Shared"] || !unresolved["Missing"] || !unresolved["Order"] {
		t.Fatalf("diagnostics = %+v", analysis.Diagnostics)
	}
}

func TestUsingAliasToClosedGenericTypeKeepsTypeArguments(t *testing.T) {
	domain := parse(t, "Domain.cs", "namespace Shop.Domain { public class Order { } public class Customer { } }")
	web := parse(t, "Web.cs", `namespace Shop.Web
{
    using Orders = System.Collections.Generic.List<Shop.Domain.Order>;
    using Index = System.Collections.Generic.Dictionary<string, Shop.Domain.Customer>;
    public class Holder {
        Orders orders;
        Orders? maybe;
        Index index;
        public void Add(Orders batch) { }
    }
    public class Shadow { class Orders { } Orders own; }
}`)
	analysis := relations.Analyze(relations.Input{Types: Finalize(slices.Concat(domain.Types, web.Types))}, false)
	var edges []string
	for _, relation := range analysis.Relations {
		edges = append(edges, relation.From+" -"+string(relation.Kind)+"-> "+relation.To+" "+relation.Label+" "+relation.Multiplicity)
	}
	slices.Sort(edges)
	// A member type named like the alias shadows it.
	want := []string{
		"Shop.Web.Holder -field-> Shop.Domain.Customer index *",
		"Shop.Web.Holder -field-> Shop.Domain.Order maybe *",
		"Shop.Web.Holder -field-> Shop.Domain.Order orders *",
		"Shop.Web.Holder -parameter-> Shop.Domain.Order Add(batch) *",
		"Shop.Web.Shadow -field-> Shop.Web.Shadow.Orders own 1",
	}
	if !slices.Equal(edges, want) {
		t.Fatalf("edges = %q, want %q", edges, want)
	}
}

func TestDeclaratorsWithoutNameDeclareNoField(t *testing.T) {
	for _, source := range []string{
		"class C { int (a, b); int kept; }",
		"class C { var (a, b) = (1, 2); int kept; }",
		"var (a, b) = (1, 2);\nclass C { int kept; }",
	} {
		c := find(t, parse(t, "C.cs", source).Types, "C")
		if len(c.Fields) != 1 || c.Fields[0].Name != "kept" || c.Fields[0].Type != "int" {
			t.Errorf("%s: fields = %+v, want only kept", source, c.Fields)
		}
	}
}

func TestLongTypeIsSpelledInLinearTime(t *testing.T) {
	const ranks = 20000
	want := "int" + strings.Repeat("[]", ranks)
	started := time.Now()
	c := find(t, parse(t, "C.cs", "class C { "+want+" deep; }").Types, "C")
	if len(c.Fields) != 1 || c.Fields[0].Type != want {
		t.Fatalf("type with %d array ranks was not spelled as written (%d fields)", ranks, len(c.Fields))
	}
	if elapsed := time.Since(started); elapsed > 3*time.Second {
		t.Fatalf("spelling a type with %d array ranks took %v", ranks, elapsed)
	}
}
