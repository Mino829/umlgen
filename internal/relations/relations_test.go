package relations

import (
	"maps"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Mino829/umlgen/internal/java"
	"github.com/Mino829/umlgen/internal/language/langspec"
	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/scanner"
)

func TestBuildResolvesExplicitAndWildcardImports(t *testing.T) {
	types := []model.Type{
		{Package: "one", Name: "User"},
		{Package: "two", Name: "User"},
		{
			Package: "app", Name: "Service",
			Imports: []model.Import{{Name: "two.User"}, {Name: "one", Wildcard: true}},
			Fields:  []model.Field{{Name: "users", Type: "List<User>"}},
		},
	}
	got := Analyze(Input{Types: types}, false).Relations
	if len(got) != 1 {
		t.Fatalf("relations = %#v", got)
	}
	if got[0].From != "app.Service" || got[0].To != "two.User" ||
		got[0].Kind != Field || got[0].Multiplicity != "*" {
		t.Fatalf("relation = %#v", got[0])
	}
}

func TestBuildResolvesGoImportAliases(t *testing.T) {
	types := []model.Type{
		{Package: "example.com/app/domain", Name: "User", Kind: model.Struct},
		{
			Package: "example.com/app/service", Name: "Service", Kind: model.Struct,
			Imports: []model.Import{{Name: "example.com/app/domain", Alias: "entities"}},
			Fields:  []model.Field{{Name: "user", Type: "*entities.User"}},
		},
	}
	got := Analyze(Input{Types: types}, false).Relations
	if len(got) != 1 || got[0].To != "example.com/app/domain.User" {
		t.Fatalf("relations = %#v", got)
	}
}

// Go selectors name a package by its package clause, not by the import path's
// last element; the path element must not bind the import instead.
func TestResolveGoImportsByDeclaredPackageName(t *testing.T) {
	types := []model.Type{
		{Package: "example.com/m/v2", PackageName: "m", Name: "Model", Kind: model.Struct},
		{Package: "example.com/go-client", PackageName: "client", Name: "Client", Kind: model.Struct},
		{
			Package: "example.com/app", PackageName: "app", Name: "Service", Kind: model.Struct,
			Imports: []model.Import{{Name: "example.com/m/v2"}, {Name: "example.com/go-client"}},
			Fields: []model.Field{
				{Name: "model", Type: "*m.Model"}, {Name: "client", Type: "client.Client"},
				{Name: "byPath", Type: "v2.Model"},
			},
		},
	}
	got := map[string]string{}
	for _, relation := range Analyze(Input{Types: types}, true).Relations {
		for _, evidence := range relation.Evidence {
			got[evidence.Member] = relation.To
		}
	}
	want := map[string]string{"model": "example.com/m/v2.Model", "client": "example.com/go-client.Client"}
	if len(got) != len(want) || got["model"] != want["model"] || got["client"] != want["client"] {
		t.Fatalf("field targets = %#v, want %#v", got, want)
	}
}

func TestResolveDoesNotUseImportedTypeForDifferentQualifiedName(t *testing.T) {
	types := []model.Type{
		{Package: "com.acme", Name: "Bar"},
		{
			Package: "app", Name: "Service",
			Imports: []model.Import{{Name: "com.acme.Bar"}},
			Fields:  []model.Field{{Name: "external", Type: "other.Bar"}},
		},
	}
	if got := Analyze(Input{Types: types}, false).Relations; len(got) != 0 {
		t.Fatalf("unresolved qualified type gained a relation: %#v", got)
	}
}

func TestResolveDoesNotUseUnrelatedUniqueType(t *testing.T) {
	types := []model.Type{
		{Package: "unrelated", Name: "Bar"},
		{Package: "app", Name: "Service", Fields: []model.Field{{Name: "external", Type: "Bar"}}},
	}
	if got := Analyze(Input{Types: types}, false).Relations; len(got) != 0 {
		t.Fatalf("unimported type gained a relation: %#v", got)
	}
}

func TestResolveNestedTypeThroughExplicitImport(t *testing.T) {
	types := []model.Type{
		{Package: "com.acme", Name: "Outer"},
		{Package: "com.acme", Enclosing: []string{"Outer"}, Name: "Inner"},
		{
			Package: "app", Name: "Service",
			Imports: []model.Import{{Name: "com.acme.Outer"}},
			Fields:  []model.Field{{Name: "nested", Type: "Outer.Inner"}},
		},
	}
	got := Analyze(Input{Types: types}, false).Relations
	if len(got) != 1 || got[0].To != "com.acme.Outer.Inner" {
		t.Fatalf("relations = %#v", got)
	}
}

func TestResolveNestedType(t *testing.T) {
	types := []model.Type{
		{Package: "app", Name: "Outer"},
		{Package: "app", Enclosing: []string{"Outer"}, Name: "Inner"},
		{
			Package: "app", Enclosing: []string{"Outer"}, Name: "Worker",
			Fields: []model.Field{{Name: "inner", Type: "Inner"}},
		},
	}
	got := Analyze(Input{Types: types}, false).Relations
	if len(got) != 1 || got[0].To != "app.Outer.Inner" {
		t.Fatalf("relations = %#v", got)
	}
}

func TestResolveOwnMemberTypes(t *testing.T) {
	types := []model.Type{
		{
			Package: "app", Name: "Outer",
			Fields:  []model.Field{{Name: "inner", Type: "Inner"}},
			Methods: []model.Method{{Name: "builder", ReturnType: "Builder", Static: true}},
		},
		{Package: "app", Enclosing: []string{"Outer"}, Name: "Inner"},
		{Package: "app", Enclosing: []string{"Outer"}, Name: "Builder"},
		{Package: "app", Name: "Inner"},
	}
	got := Analyze(Input{Types: types}, false).Relations
	targets := map[string]bool{}
	for _, r := range got {
		targets[r.To] = true
	}
	if len(got) != 2 || !targets["app.Outer.Inner"] || !targets["app.Outer.Builder"] {
		t.Fatalf("relations = %#v", got)
	}
}

func TestResolveSingleTypeImportBeatsSamePackage(t *testing.T) {
	types := []model.Type{
		{Package: "com.acme", Name: "User"},
		{Package: "com.other", Name: "User"},
		{Package: "com.wild", Name: "Account"},
		{Package: "com.acme", Name: "Account"},
		{
			Package: "com.acme", Name: "Service",
			Imports: []model.Import{{Name: "com.other.User"}, {Name: "com.wild", Wildcard: true}},
			Fields:  []model.Field{{Name: "user", Type: "User"}, {Name: "account", Type: "Account"}},
		},
	}
	got := Analyze(Input{Types: types}, false).Relations
	targets := map[string]bool{}
	for _, r := range got {
		targets[r.To] = true
	}
	if len(got) != 2 || !targets["com.other.User"] || !targets["com.acme.Account"] {
		t.Fatalf("relations = %#v", got)
	}
}

func TestResolveDefaultPackageTypesOnlyFromDefaultPackage(t *testing.T) {
	types := []model.Type{
		{Name: "Node"},
		{Package: "com.acme", Name: "Tree", Fields: []model.Field{{Name: "root", Type: "Node"}}},
		{
			Package: "com.acme", Enclosing: []string{"Tree"}, Name: "Node",
			Fields: []model.Field{{Name: "next", Type: "Node"}},
		},
		{Name: "Graph", Fields: []model.Field{{Name: "node", Type: "Node"}}},
	}
	got := map[string]string{}
	for _, r := range Analyze(Input{Types: types}, false).Relations {
		got[r.From] = r.To
	}
	// Node.next names Node itself: a self-association.
	want := map[string]string{"com.acme.Tree": "com.acme.Tree.Node", "Graph": "Node", "com.acme.Tree.Node": "com.acme.Tree.Node"}
	if len(got) != len(want) || got["com.acme.Tree"] != want["com.acme.Tree"] || got["Graph"] != want["Graph"] ||
		got["com.acme.Tree.Node"] != want["com.acme.Tree.Node"] {
		t.Fatalf("relations = %#v, want %#v", got, want)
	}
}

func TestResolveExternalSingleTypeImportBeatsSamePackage(t *testing.T) {
	types := []model.Type{
		{Package: "com.acme", Name: "Configuration"},
		{Package: "com.other", Name: "Settings"},
		{Package: "com.acme", Name: "Settings"},
		{
			Package: "com.acme", Name: "Boot",
			Imports: []model.Import{{Name: "org.hibernate.cfg.Configuration"}, {Name: "com.other.Settings"}},
			Fields: []model.Field{
				{Name: "configuration", Type: "Configuration"},
				{Name: "property", Type: "Configuration.Property"},
				{Name: "settings", Type: "Settings"},
			},
		},
	}
	got := Analyze(Input{Types: types}, false).Relations
	if len(got) != 1 || got[0].To != "com.other.Settings" {
		t.Fatalf("relations = %#v", got)
	}
}

func TestMultiplicity(t *testing.T) {
	cases := map[string]string{
		"User":            "1",
		"Optional<User>":  "0..1",
		"List<User>":      "*",
		"User[]":          "*",
		"[]User":          "*",
		"map[string]User": "*",
	}
	for input, want := range cases {
		if got := Multiplicity(nil, input); got != want {
			t.Errorf("Multiplicity(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestMultiplicityPythonTypingUnions(t *testing.T) {
	cases := map[string]string{
		"Optional[Item]":              "0..1",
		"Item | None":                 "0..1",
		"Union[Item, None]":           "0..1",
		"typing.Union[None, Item]":    "0..1",
		"Union[Item, Other]":          "1",
		"Optional[List[Item]]":        "*",
		"List[Item] | None":           "*",
		"Union[List[Item], None]":     "*",
		"Dict[str, Optional[Item]]":   "*",
		"Optional[Union[Item, None]]": "0..1",
	}
	for input, want := range cases {
		if got := Multiplicity(langspec.Python, input); got != want {
			t.Errorf("Multiplicity(%q) = %q, want %q", input, got, want)
		}
	}
}

// Asynchronous wrappers take their argument's multiplicity; Go variadics,
// C# DbSet and Kotlin iterators hold many values.
func TestMultiplicityWrappersVariadicsAndIterators(t *testing.T) {
	for _, test := range []struct {
		language *langspec.Spec
		text     string
		want     string
	}{
		{langspec.CSharp, "Task<IEnumerable<Order>>", "*"},
		{langspec.CSharp, "ValueTask<Order?>", "0..1"},
		{langspec.CSharp, "Task<Order>", "1"},
		{langspec.CSharp, "Task", "1"},
		{langspec.CSharp, "DbSet<Order>", "*"},
		{langspec.Go, "...HandlerFunc", "*"},
		{langspec.Kotlin, "Iterator<Row>", "*"},
		{langspec.Kotlin, "MutableListIterator<Row>?", "*"},
		{langspec.Java, "Task<List<Order>>", "1"},
	} {
		if got := Multiplicity(test.language, test.text); got != test.want {
			t.Errorf("%s Multiplicity(%q) = %q, want %q", test.language.Name, test.text, got, test.want)
		}
	}
}

func TestBuildCompatibilityFixtureRelations(t *testing.T) {
	root := filepath.Join("..", "..", "testdata", "java", "compatibility", "project")
	files, err := scanner.JavaFiles([]string{root}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var types []model.Type
	for _, file := range files {
		unit, parseErr := java.ParseFile(file)
		if parseErr != nil {
			t.Fatalf("ParseFile(%s): %v", file, parseErr)
		}
		types = append(types, unit.Types...)
	}

	got := Analyze(Input{Types: types}, false).Relations
	if len(got) != 11 {
		t.Fatalf("relations = %d, want 11: %#v", len(got), got)
	}
	for _, relation := range got {
		if strings.Contains(relation.To, "ExternalAuditClient") {
			t.Fatalf("unresolved external type became a relation: %#v", relation)
		}
	}

	wants := []Relation{
		{
			From: "com.acme.app.CreateUserCommand", To: "com.acme.app.Command",
			Kind: Implementation,
		},
		{
			From: "com.acme.app.UserService", To: "com.acme.support.User",
			Kind: Field, Label: "owner", Multiplicity: "1",
		},
		{
			From: "com.acme.app.UserService", To: "com.acme.sales.User",
			Kind: Field, Label: "salesUser", Multiplicity: "1",
		},
		{
			From: "com.acme.app.UserService", To: "com.acme.sales.Order.LineItem",
			Kind: Field, Label: "lineItems", Multiplicity: "*",
		},
		{
			From: "com.acme.app.UserService", To: "com.acme.sales.User",
			Kind: Return, Label: "findAll", Multiplicity: "*",
		},
		{
			From: "com.acme.sales.Order.LineItem", To: "com.acme.sales.User",
			Kind: Field, Label: "product", Multiplicity: "1",
		},
		{
			From: "com.acme.sales.User", To: "com.acme.shared.Identifiable",
			Kind: Implementation,
		},
	}
	index := make(map[string]Relation, len(got))
	for _, relation := range got {
		index[relationKey(relation)] = relation
	}
	for _, want := range wants {
		if _, ok := index[relationKey(want)]; !ok {
			t.Errorf("missing relation %#v in %#v", want, got)
		}
	}
}

func TestEvidencePreservesOverloadsAndDeduplicatesGenericReferences(t *testing.T) {
	const path = "Service.java"
	unit, err := java.ParseSource(path, []byte(`package sample;
class Target {}
class Service {
    Target load(Target input) { return null; }
    Target load(Target input, int limit) { return null; }
    java.util.Map<Target, Target> values;
}`))
	if err != nil {
		t.Fatal(err)
	}
	want := map[Kind][]Evidence{
		Field: {{Member: "values", Type: "java.util.Map<Target, Target>", Source: path, Line: 6}},
		Parameter: {
			{Member: "input of load(Target)", Type: "Target", Source: path, Line: 4},
			{Member: "input of load(Target, int)", Type: "Target", Source: path, Line: 5},
		},
		Return: {
			{Member: "load(Target)", Type: "Target", Source: path, Line: 4},
			{Member: "load(Target, int)", Type: "Target", Source: path, Line: 5},
		},
	}
	got := Analyze(Input{Types: unit.Types, Known: nil}, true).Relations
	if len(got) != len(want) {
		t.Fatalf("relations = %#v", got)
	}
	for _, relation := range got {
		if relation.From != "sample.Service" || relation.To != "sample.Target" {
			t.Fatalf("unexpected resolution: %#v", relation)
		}
		evidence := want[relation.Kind]
		if len(relation.Evidence) != len(evidence) {
			t.Fatalf("%s evidence = %#v, want %#v", relation.Kind, relation.Evidence, evidence)
		}
		for i := range evidence {
			evidence[i].Language = "java"
			evidence[i].OwnerKind = model.Class
			if relation.Evidence[i] != evidence[i] {
				t.Errorf("%s evidence %d = %#v, want %#v", relation.Kind, i, relation.Evidence[i], evidence[i])
			}
		}
	}
}

func TestAnalyzeDistinguishesHiddenDeclarationsAndUnresolvedReferences(t *testing.T) {
	unit, err := java.ParseSource("Service.java", []byte(`package sample;
class Target {}
class Service {
    Target hidden;
    Missing missing;
    java.util.Map<Missing, Missing> repeated;
}`))
	if err != nil {
		t.Fatal(err)
	}
	analysis := Analyze(Input{Types: unit.Types[1:], Known: unit.Types}, true)
	if len(analysis.Relations) != 0 {
		t.Fatalf("hidden or unresolved targets gained edges: %#v", analysis.Relations)
	}
	want := map[string]ReferenceStatus{
		"hidden/Target":          StatusOutsideDiagram,
		"missing/Missing":        StatusUnresolved,
		"repeated/java.util.Map": StatusUnresolved,
		"repeated/Missing":       StatusUnresolved,
	}
	if len(analysis.Diagnostics) != len(want) {
		t.Fatalf("diagnostics = %#v", analysis.Diagnostics)
	}
	for _, diagnostic := range analysis.Diagnostics {
		key := diagnostic.Evidence.Member + "/" + diagnostic.Reference
		status, ok := want[key]
		if !ok || diagnostic.Status != status || diagnostic.From != "sample.Service" || diagnostic.Kind != Field {
			t.Errorf("unexpected diagnostic: %#v", diagnostic)
		}
		if diagnostic.Status == StatusOutsideDiagram && diagnostic.Target != "sample.Target" {
			t.Errorf("wrong known declaration: %#v", diagnostic)
		}
		if diagnostic.Evidence.Language != "java" || diagnostic.Evidence.OwnerKind != model.Class ||
			diagnostic.Evidence.Source != "Service.java" || diagnostic.Evidence.Line < 4 {
			t.Errorf("missing declaration provenance: %#v", diagnostic)
		}
	}
}

func TestParameterScopesApplyToIndexesResolversAndDiagnostics(t *testing.T) {
	owner := model.Type{
		Package: "app", Name: "Owner", TypeParameterNames: []string{"T", "Missing"},
		Extends: []model.TypeReference{{Name: "Missing"}},
		Fields: []model.Field{
			{Name: "placeholder", Type: "T"},
			{Name: "unknownPlaceholder", Type: "Missing"},
			{Name: "concrete", Type: "Q"},
		},
		Methods: []model.Method{{
			Name: "convert", TypeParameterNames: []string{"Method"},
			Parameters: []model.Parameter{{Name: "input", Type: "Method"}},
			ReturnType: "app.T",
		}},
	}
	types := []model.Type{owner, {Package: "app", Name: "T"}, {Package: "app", Name: "Q"}}
	index := NewIndex(types)
	for reference, want := range map[string]string{"T": "", "Missing": "", "Q": "app.Q", "app.T": "app.T"} {
		got, ok := index.Resolve(owner, reference, Field)
		if got != want || ok != (want != "") {
			t.Fatalf("Resolve(%q) = %q, %v; want %q", reference, got, ok, want)
		}
	}
	analysis := AnalyzeWithResolver(types, func(scope model.Type, reference string, kind Kind, _ bool) (string, bool) {
		if reference == "T" || reference == "Missing" || reference == "Method" {
			t.Fatalf("generic parameter escaped to the custom resolver: %q", reference)
		}
		return index.Resolve(scope, reference, kind)
	}, nil)
	if len(analysis.Relations) != 2 || len(analysis.Diagnostics) != 0 {
		t.Fatalf("scoped custom analysis = %#v", analysis)
	}
	hidden := Analyze(Input{Types: []model.Type{owner}, Known: types}, true)
	if len(hidden.Relations) != 0 || len(hidden.Diagnostics) != 2 {
		t.Fatalf("hidden concrete references = %#v", hidden)
	}
	for _, diagnostic := range hidden.Diagnostics {
		if diagnostic.Status != StatusOutsideDiagram || (diagnostic.Target != "app.T" && diagnostic.Target != "app.Q") {
			t.Fatalf("parameter produced an unresolved/outside diagnostic: %#v", diagnostic)
		}
	}
}

// A Python *args or **kwargs annotation types each of any number of values.
func TestPythonVariadicParametersAreMany(t *testing.T) {
	types := []model.Type{
		{Package: "m", Name: "Point", Source: "m.py"},
		{Package: "m", Name: "Shape", Source: "m.py", Methods: []model.Method{{
			Name: "add", Source: "m.py",
			Parameters: []model.Parameter{{Name: "*points", Type: "Point"}, {Name: "**named", Type: "Point"}, {Name: "origin", Type: "Point"}, {Name: "**options", Type: "Unpack[Point]"}},
		}}},
	}
	got := map[string]string{}
	for _, relation := range Analyze(Input{Types: types}, false).Relations {
		got[relation.Label] = relation.Multiplicity
	}
	// **kwargs: Unpack[T] (PEP 692) is one T.
	want := map[string]string{"add(*points)": "*", "add(**named)": "*", "add(origin)": "1", "add(**options)": "1"}
	if !maps.Equal(got, want) {
		t.Fatalf("multiplicities = %v, want %v", got, want)
	}
}

// An analysed type deriving from a collection type holds many of its type
// arguments, also through other analysed types; the relation to the
// container itself stays single.
func TestDerivedCollectionsHoldManyElements(t *testing.T) {
	types := []model.Type{
		{Package: "app", Name: "Item", Source: "Item.java"},
		{Package: "app", Name: "Coll", Source: "Coll.java", TypeParameterNames: []string{"T"}, Extends: []model.TypeReference{{Name: "ArrayList<T>"}}},
		{Package: "app", Name: "Sorted", Source: "Sorted.java", TypeParameterNames: []string{"T"}, Extends: []model.TypeReference{{Name: "Coll<T>"}}},
		{Package: "app", Name: "Box", Source: "Box.java", TypeParameterNames: []string{"T"}},
		{Package: "app", Name: "Holder", Source: "Holder.java", Fields: []model.Field{
			{Name: "items", Type: "Coll<Item>"}, {Name: "sorted", Type: "Sorted<Item>"}, {Name: "box", Type: "Box<Item>"},
			{Name: "map", Type: "ConcurrentMap<String, Item>"},
		}},
	}
	got := map[string]string{}
	for _, relation := range Analyze(Input{Types: types}, false).Relations {
		if relation.From == "app.Holder" {
			got[relation.Label+"->"+relation.To] = relation.Multiplicity
		}
	}
	want := map[string]string{
		"items->app.Coll": "1", "items->app.Item": "*",
		"sorted->app.Sorted": "1", "sorted->app.Item": "*",
		"box->app.Box": "1", "box->app.Item": "1",
		"map->app.Item": "*",
	}
	if !maps.Equal(got, want) {
		t.Fatalf("multiplicities = %v, want %v", got, want)
	}
}
