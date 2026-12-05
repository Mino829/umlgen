package focus

import (
	"strings"
	"testing"

	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/relations"
)

func TestApplyByDepth(t *testing.T) {
	types := []model.Type{
		{Package: "sample", Name: "Controller", Fields: []model.Field{{Type: "Service"}}},
		{Package: "sample", Name: "Service", Fields: []model.Field{{Type: "Repository"}}},
		{Package: "sample", Name: "Repository", Methods: []model.Method{{ReturnType: "User"}}},
		{Package: "sample", Name: "User"},
		{Package: "sample", Name: "Unrelated"},
	}
	analysis := relations.Analyze(relations.Input{Types: types}, false)
	got, err := Apply(analysis, "Service", 1, Both)
	if err != nil {
		t.Fatal(err)
	}
	if names(got.Project.Types) != "Controller,Service,Repository" {
		t.Fatalf("depth 1 = %s", names(got.Project.Types))
	}
	got, err = Apply(analysis, "sample.Service", 2, Both)
	if err != nil {
		t.Fatal(err)
	}
	if names(got.Project.Types) != "Controller,Service,Repository,User" {
		t.Fatalf("depth 2 = %s", names(got.Project.Types))
	}
}

func TestApplyReportsAmbiguousSimpleName(t *testing.T) {
	types := []model.Type{{Package: "one", Name: "User"}, {Package: "two", Name: "User"}}
	_, err := Apply(relations.Analyze(relations.Input{Types: types}, false), "User", 1, Both)
	if err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("err = %v", err)
	}
}

func TestApplyKeepsEveryDeclarationSharingQualifiedName(t *testing.T) {
	// A class diff can hold two declarations of one qualified name, e.g. an
	// unchanged m1/com/x/Foo.java and an added m2/com/x/Foo.java.
	types := []model.Type{
		{Package: "com.x", Name: "Foo", Source: "m1/com/x/Foo.java", Fields: []model.Field{{Type: "Alpha"}}},
		{Package: "com.x", Name: "Alpha"},
		{Package: "com.x", Name: "Beta"},
		{Package: "com.x", Name: "Foo", Source: "m2/com/x/Foo.java", Change: model.Added, Fields: []model.Field{{Type: "Beta"}}},
		{Package: "com.x", Name: "Unrelated"},
	}
	analysis := relations.Analyze(relations.Input{Types: types}, false)
	for _, seeds := range [][]string{{"com.x.Foo"}, {"Foo"}, {"com.x.Foo", "com.x.Foo"}} {
		got, err := ApplyMany(analysis, seeds, 1, Both)
		if err != nil {
			t.Fatalf("%v: %v", seeds, err)
		}
		if names(got.Project.Types) != "Foo,Alpha,Beta,Foo" {
			t.Fatalf("%v: types = %s", seeds, names(got.Project.Types))
		}
		if len(got.Relations) != 2 {
			t.Fatalf("%v: relations = %+v", seeds, got.Relations)
		}
	}
	// Reaching the shared name from a neighbor keeps both declarations too.
	got, err := Apply(analysis, "Beta", 1, Both)
	if err != nil {
		t.Fatal(err)
	}
	if names(got.Project.Types) != "Foo,Beta,Foo" {
		t.Fatalf("from neighbor = %s", names(got.Project.Types))
	}
}

func TestApplyFollowsFileLocalTypesOnlyFromTheirFile(t *testing.T) {
	types := []model.Type{
		{Package: "N", Name: "Helper", Source: "a.cs", FileLocal: true},
		{Package: "N", Name: "Helper", Source: "b.cs", FileLocal: true},
		{Package: "N", Name: "UsesA", Source: "a.cs", Fields: []model.Field{{Type: "Helper"}}},
		{Package: "N", Name: "UsesB", Source: "b.cs", Fields: []model.Field{{Type: "Helper"}}},
	}
	got, err := Apply(relations.Analyze(relations.Input{Types: types}, false), "UsesA", 2, Both)
	if err != nil {
		t.Fatal(err)
	}
	if names(got.Project.Types) != "Helper,UsesA" || got.Project.Types[0].Source != "a.cs" {
		t.Fatalf("types = %+v", got.Project.Types)
	}
}

func TestApplyAmbiguityListsEachQualifiedNameOnce(t *testing.T) {
	types := []model.Type{
		{Package: "com.x", Name: "Foo", Source: "m1/com/x/Foo.java"},
		{Package: "com.x", Name: "Foo", Source: "m2/com/x/Foo.java"},
		{Package: "com.y", Name: "Foo"},
	}
	_, err := Apply(relations.Analyze(relations.Input{Types: types}, false), "Foo", 1, Both)
	want := `focus type "Foo" is ambiguous; use one of: com.x.Foo, com.y.Foo`
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %s", err, want)
	}
}

func TestApplyDirection(t *testing.T) {
	types := []model.Type{
		{Package: "sample", Name: "Controller", Fields: []model.Field{{Type: "Service"}}},
		{Package: "sample", Name: "Service", Fields: []model.Field{{Type: "Repository"}}},
		{Package: "sample", Name: "Repository"},
	}
	analysis := relations.Analyze(relations.Input{Types: types}, false)
	incoming, err := Apply(analysis, "Service", 1, Incoming)
	if err != nil {
		t.Fatal(err)
	}
	if names(incoming.Project.Types) != "Controller,Service" {
		t.Fatalf("incoming = %s", names(incoming.Project.Types))
	}
	outgoing, err := Apply(analysis, "Service", 1, Outgoing)
	if err != nil {
		t.Fatal(err)
	}
	if names(outgoing.Project.Types) != "Service,Repository" {
		t.Fatalf("outgoing = %s", names(outgoing.Project.Types))
	}
}

func names(types []model.Type) string {
	var result []string
	for _, t := range types {
		result = append(result, t.Name)
	}
	return strings.Join(result, ",")
}

func TestApplyManyUsesSuppliedGraphAndPreservesHiddenContext(t *testing.T) {
	types := []model.Type{
		{Package: "sample", Name: "A"},
		{Package: "sample", Name: "B", Fields: []model.Field{{Name: "next", Type: "C"}}},
		{Package: "sample", Name: "C"},
	}
	analysis := relations.Analyze(relations.Input{Types: types}, true)
	// A->B is supplied by an upstream analysis, not inferable from A's members.
	analysis.Relations = append(analysis.Relations, relations.Relation{
		From: "sample.A", To: "sample.B", Kind: relations.Parameter,
	})
	selected, err := ApplyMany(analysis, []string{"A", "A"}, 1, Outgoing)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(selected.Project.Types); got != "A,B" {
		t.Fatalf("focus rebuilt or ignored the supplied parameter edge: %s", got)
	}
	if len(selected.Relations) != 1 || selected.Relations[0].Kind != relations.Parameter {
		t.Fatalf("selected edges = %#v", selected.Relations)
	}
	if len(selected.Diagnostics) != 1 || selected.Diagnostics[0].Target != "sample.C" ||
		selected.Diagnostics[0].Status != relations.StatusOutsideDiagram {
		t.Fatalf("focus lost known-hidden context: %#v", selected.Diagnostics)
	}
	if len(analysis.Relations) != 2 || len(analysis.Diagnostics) != 0 {
		t.Fatal("focus mutated upstream analysis")
	}
}
