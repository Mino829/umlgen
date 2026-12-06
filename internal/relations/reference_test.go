package relations

import (
	"maps"
	"testing"

	"github.com/Mino829/umlgen/internal/java"
	"github.com/Mino829/umlgen/internal/model"
)

// byLabel maps "label->target" of every relation of kind to its multiplicity.
func byLabel(analysis Analysis, kind Kind) map[string]string {
	got := map[string]string{}
	for _, relation := range analysis.Relations {
		if relation.Kind == kind {
			got[relation.Label+"->"+relation.To] = relation.Multiplicity
		}
	}
	return got
}

func assertRelations(t *testing.T, got, want map[string]string) {
	t.Helper()
	if !maps.Equal(got, want) {
		t.Fatalf("relations = %v, want %v", got, want)
	}
}

// Each reference takes its multiplicity from its own position in the type,
// not from the outside of the whole type.
func TestKotlinGenericArgumentsAreJudgedOneByOne(t *testing.T) {
	types := []model.Type{
		{Package: "p", Name: "Item", Source: "Item.kt"},
		{Package: "p", Name: "Other", Source: "Other.kt"},
		{Package: "p", Name: "Holder", Source: "Holder.kt", Fields: []model.Field{
			{Name: "pair", Type: "Pair<List<Item>, Int>"},
			{Name: "mixed", Type: "Pair<Item, List<Other>>"},
			{Name: "maybe", Type: "Pair<Item, Other>?"},
			{Name: "list", Type: "MutableList<Pair<Item, Other>>"},
		}},
	}
	assertRelations(t, byLabel(Analyze(Input{Types: types}, false), Field), map[string]string{
		"pair->p.Item": "*", "mixed->p.Item": "1", "mixed->p.Other": "*",
		"maybe->p.Item": "0..1", "maybe->p.Other": "0..1",
		"list->p.Item": "*", "list->p.Other": "*",
	})
}

func TestTypeScriptUnionsAndTuplesJudgeEachMember(t *testing.T) {
	ts := func(name string, fields ...model.Field) model.Type {
		return model.Type{Package: "app", Module: "app/m", Name: name, Kind: model.Class, Source: "/p/m.ts", Fields: fields}
	}
	types := []model.Type{
		ts("Foo"), ts("Bar"),
		ts("Holder",
			model.Field{Name: "union", Type: "Foo | Bar[]"},
			model.Field{Name: "tuple", Type: "[Foo, Bar[]]"},
			// The parser hands over the annotation with its colon.
			model.Field{Name: "masked", Type: "[Foo, Bar[]]", TypeReferenceText: ": [Foo, Bar[]]"},
			model.Field{Name: "nullable", Type: "Foo | Bar[] | undefined"},
			model.Field{Name: "optional", Type: "Foo | undefined", TypeReferenceText: ": Foo"},
			model.Field{Name: "optionalTuple", Type: "[Foo, Bar[]] | undefined", TypeReferenceText: ": [Foo, Bar[]]"},
		),
	}
	assertRelations(t, byLabel(Analyze(Input{Types: types}, false), Field), map[string]string{
		"union->app/m.Foo": "1", "union->app/m.Bar": "*",
		"tuple->app/m.Foo": "1", "tuple->app/m.Bar": "*",
		"masked->app/m.Foo": "1", "masked->app/m.Bar": "*",
		"nullable->app/m.Foo": "0..1", "nullable->app/m.Bar": "*",
		"optional->app/m.Foo":      "0..1",
		"optionalTuple->app/m.Foo": "0..1", "optionalTuple->app/m.Bar": "*",
	})
}

func TestPythonGenericArgumentsAreJudgedOneByOne(t *testing.T) {
	py := func(name string, fields ...model.Field) model.Type {
		return model.Type{Package: "m", Name: name, Kind: model.Class, Source: "m.py", Fields: fields}
	}
	types := []model.Type{
		py("Item"), py("Other"),
		py("Holder",
			model.Field{Name: "pair", Type: "Pair[List[Item], int]"},
			model.Field{Name: "choice", Type: "Union[Item, list[Other]]"},
			model.Field{Name: "call", Type: "Callable[[Item], list[Other]]"},
		),
	}
	assertRelations(t, byLabel(Analyze(Input{Types: types}, false), Field), map[string]string{
		"pair->m.Item": "*", "choice->m.Item": "1", "choice->m.Other": "*",
		"call->m.Item": "1", "call->m.Other": "*",
	})
}

// Members naming their own type are self-associations; a parent list never is.
func TestGoSelfReferencesAreDrawn(t *testing.T) {
	command := model.Type{
		Package: "example.com/app", Name: "Command", Kind: model.Struct, Source: "command.go",
		Fields: []model.Field{
			{Name: "commands", Type: "[]*Command"},
			{Name: "parent", Type: "*Command"},
		},
		Methods: []model.Method{{Name: "Root", ReturnType: "*Command"}},
		Extends: []model.TypeReference{{Name: "Command"}},
	}
	analysis := Analyze(Input{Types: []model.Type{command}}, false)
	assertRelations(t, byLabel(analysis, Field), map[string]string{
		"commands->example.com/app.Command": "*", "parent->example.com/app.Command": "1",
	})
	assertRelations(t, byLabel(analysis, Return), map[string]string{"Root->example.com/app.Command": "1"})
	for _, relation := range analysis.Relations {
		if relation.Kind.IsParent() {
			t.Errorf("a type inherits itself: %#v", relation)
		}
	}
}

func TestJavaIdentityAndWeakMapsHoldMany(t *testing.T) {
	unit, err := java.ParseSource("Holder.java", []byte(`package p;
class Item {}
class Holder {
    java.util.IdentityHashMap<Item, Integer> identity;
    java.util.WeakHashMap<String, Item> weak;
}`))
	if err != nil {
		t.Fatal(err)
	}
	assertRelations(t, byLabel(Analyze(Input{Types: unit.Types}, false), Field), map[string]string{
		"identity->p.Item": "*", "weak->p.Item": "*",
	})
}

func TestJavaSelfReturnIsDrawn(t *testing.T) {
	unit, err := java.ParseSource("JsonObject.java", []byte(`package gson;
public class JsonObject {
    public JsonObject getAsJsonObject() { return this; }
}`))
	if err != nil {
		t.Fatal(err)
	}
	assertRelations(t, byLabel(Analyze(Input{Types: unit.Types}, false), Return), map[string]string{
		"getAsJsonObject->gson.JsonObject": "1",
	})
}

func TestSupertypeTypeArgumentsAreDependencies(t *testing.T) {
	unit, err := java.ParseSource("Repo.java", []byte(`package sample;
class User {}
class Item {}
class Base<T> {}
interface Marker<T> {}
class Repo extends Base<User> implements Marker<Item> {}
class Lost extends Base<Missing> {}
class Selfish implements Comparable<Selfish> {}
class Generic<T> extends Base<T> {}`))
	if err != nil {
		t.Fatal(err)
	}
	analysis := Analyze(Input{Types: unit.Types}, true)
	var got []string
	for _, relation := range analysis.Relations {
		if relation.Kind == SupertypeArgument {
			got = append(got, relation.From+"->"+relation.To+" "+relation.Label+" ["+relation.Multiplicity+"]")
		}
	}
	want := []string{"sample.Repo->sample.Item Marker []", "sample.Repo->sample.User Base []"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("supertype argument relations = %q, want %q", got, want)
	}
	for _, relation := range analysis.Relations {
		if relation.Kind == SupertypeArgument && (len(relation.Evidence) != 1 || relation.Evidence[0].Type == "" || relation.Evidence[0].Line == 0) {
			t.Errorf("missing evidence: %#v", relation)
		}
	}
	var unresolved []string
	for _, diagnostic := range analysis.Diagnostics {
		if diagnostic.Kind == SupertypeArgument && diagnostic.Status == StatusUnresolved {
			unresolved = append(unresolved, diagnostic.From+"->"+diagnostic.Reference)
		}
	}
	if len(unresolved) != 1 || unresolved[0] != "sample.Lost->Missing" {
		t.Fatalf("unresolved supertype arguments = %q", unresolved)
	}
}

func TestTypeScriptSupertypeArguments(t *testing.T) {
	ts := func(name string, extends ...model.TypeReference) model.Type {
		return model.Type{Package: "app", Module: "app/m", Name: name, Kind: model.Class, Source: "/p/m.ts", Extends: extends}
	}
	types := []model.Type{ts("Base"), ts("User"), ts("Repo", model.TypeReference{Name: "Base<User>"})}
	got := byLabel(Analyze(Input{Types: types}, false), SupertypeArgument)
	assertRelations(t, got, map[string]string{"Base->app/m.User": ""})
}

func TestPythonSupertypeArguments(t *testing.T) {
	py := func(name string, parameters []string, extends ...model.TypeReference) model.Type {
		return model.Type{Package: "m", Name: name, Kind: model.Class, Source: "m.py", TypeParameterNames: parameters, Extends: extends}
	}
	box := py("Box", []string{"Item"})
	box.GenericBases = []model.TypeReference{{Name: "Generic[Item]"}}
	generic := py("Typed", []string{"T"})
	generic.GenericBases = []model.TypeReference{{Name: "Generic[T]"}}
	types := []model.Type{
		py("Item", nil), py("Base", []string{"T"}),
		py("Child", nil, model.TypeReference{Name: "Base[Item]"}),
		box, generic,
	}
	analysis := Analyze(Input{Types: types}, true)
	var got []string
	for _, relation := range analysis.Relations {
		if relation.Kind == SupertypeArgument {
			got = append(got, relation.From+"->"+relation.To+" "+relation.Label)
		}
	}
	want := []string{"m.Box->m.Item Generic", "m.Child->m.Item Base"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("supertype argument relations = %q, want %q", got, want)
	}
	for _, diagnostic := range analysis.Diagnostics {
		t.Errorf("a type variable of Generic[T] was diagnosed: %#v", diagnostic)
	}
}
