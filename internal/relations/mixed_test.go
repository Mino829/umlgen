package relations_test

import (
	"testing"

	"github.com/Mino829/umlgen/internal/java"
	"github.com/Mino829/umlgen/internal/kotlin"
	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/relations"
)

// mixedTypes parses sources by extension, as a run over Java and Kotlin files does.
func mixedTypes(t *testing.T, files map[string]string) []model.Type {
	t.Helper()
	var types []model.Type
	for path, source := range files {
		parse := java.ParseSource
		if len(path) > 3 && path[len(path)-3:] == ".kt" {
			parse = kotlin.ParseSource
		}
		unit, err := parse(path, []byte(source))
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		types = append(types, unit.Types...)
	}
	return kotlin.Finalize(types)
}

func findRelation(t *testing.T, analysis relations.Analysis, from, to string, kind relations.Kind) relations.Relation {
	t.Helper()
	for _, relation := range analysis.Relations {
		if relation.From == from && relation.To == to && relation.Kind == kind {
			return relation
		}
	}
	t.Fatalf("no %v relation %s -> %s in %#v", kind, from, to, analysis.Relations)
	return relations.Relation{}
}

func TestMixedLanguageRelations(t *testing.T) {
	types := mixedTypes(t, map[string]string{
		"p/JavaIface.java": "package p; public interface JavaIface {}",
		"p/JavaBase.java":  "package p; public class JavaBase { public static class Nested {} }",
		"p/KtOpen.kt":      "package p\nopen class KtOpen",
		"p/KtImpl.kt":      "package p\nclass KtImpl : JavaIface, JavaBase() {\n    fun nested(): Nested = Nested()\n}\n",
		"p/JavaChild.java": "package p; public class JavaChild extends KtOpen {}",
		"q/Holder.java": "package q;\nimport p.KtOpen;\nimport java.util.Optional;\nimport java.util.List;\n" +
			"public class Holder {\n  KtOpen one;\n  Optional<KtOpen> maybe;\n  List<KtOpen> many;\n  void take(KtOpen k) {}\n  KtOpen give() { return null; }\n}\n",
		"q/Box.kt": "package q\nimport p.JavaIface\nimport p.KtOpen\n" +
			"class Box(val a: JavaIface?, val b: MutableList<JavaIface>, val c: KtOpen) {\n  fun take(i: JavaIface) {}\n  fun give(): JavaIface? = null\n}\n",
	})
	analysis := relations.Analyze(relations.Input{Types: types}, false)

	findRelation(t, analysis, "p.KtImpl", "p.JavaIface", relations.Implementation)
	findRelation(t, analysis, "p.KtImpl", "p.JavaBase", relations.Inheritance)
	findRelation(t, analysis, "p.JavaChild", "p.KtOpen", relations.Inheritance)
	findRelation(t, analysis, "p.KtImpl", "p.JavaBase.Nested", relations.Return)

	for _, tc := range []struct {
		from, to string
		kind     relations.Kind
		label    string
		want     string
	}{
		{"q.Holder", "p.KtOpen", relations.Field, "one", "1"},
		{"q.Holder", "p.KtOpen", relations.Field, "maybe", "0..1"},
		{"q.Holder", "p.KtOpen", relations.Field, "many", "*"},
		{"q.Box", "p.JavaIface", relations.Field, "a", "0..1"},
		{"q.Box", "p.JavaIface", relations.Field, "b", "*"},
	} {
		found := false
		for _, relation := range analysis.Relations {
			if relation.From == tc.from && relation.To == tc.to && relation.Kind == tc.kind && relation.Label == tc.label {
				found = true
				if relation.Multiplicity != tc.want {
					t.Errorf("%s %s multiplicity = %q, want %q", tc.from, tc.label, relation.Multiplicity, tc.want)
				}
			}
		}
		if !found {
			t.Errorf("no %v %s relation %s -> %s", tc.kind, tc.label, tc.from, tc.to)
		}
	}
	findRelation(t, analysis, "q.Holder", "p.KtOpen", relations.Parameter)
	findRelation(t, analysis, "q.Holder", "p.KtOpen", relations.Return)
	findRelation(t, analysis, "q.Box", "p.JavaIface", relations.Parameter)
	findRelation(t, analysis, "q.Box", "p.JavaIface", relations.Return)
}

func TestMutableListIsACollectionOnlyInKotlin(t *testing.T) {
	types := mixedTypes(t, map[string]string{
		"p/K.kt":      "package p\nclass K",
		"p/UseJ.java": "package p; public class UseJ { MutableList<K> items; }",
	})
	analysis := relations.Analyze(relations.Input{Types: types}, false)
	if got := findRelation(t, analysis, "p.UseJ", "p.K", relations.Field).Multiplicity; got != "1" {
		t.Errorf("Java MutableList<K> multiplicity = %q, want 1", got)
	}
}

func TestJavaAbstractCollectionSubtypesHoldManyElements(t *testing.T) {
	for _, base := range []string{
		"AbstractMap", "AbstractList", "AbstractSet", "AbstractCollection", "AbstractQueue", "AbstractSequentialList",
	} {
		t.Run(base, func(t *testing.T) {
			params, args := "<V>", "<Item>"
			if base == "AbstractMap" {
				params, args = "<K, V>", "<String, Item>"
			}
			unit, err := java.ParseSource("Holder.java", []byte(`package app;
class Item {}
abstract class Store`+params+` extends java.util.`+base+params+` {}
class Holder { Store`+args+` items; }`))
			if err != nil {
				t.Fatal(err)
			}
			analysis := relations.Analyze(relations.Input{Types: unit.Types}, false)
			if got := findRelation(t, analysis, "app.Holder", "app.Item", relations.Field).Multiplicity; got != "*" {
				t.Errorf("element multiplicity = %q, want *", got)
			}
			if got := findRelation(t, analysis, "app.Holder", "app.Store", relations.Field).Multiplicity; got != "1" {
				t.Errorf("container multiplicity = %q, want 1", got)
			}
		})
	}
}

func TestMixedCollectionSubtypeUsesDeclarationLanguage(t *testing.T) {
	types := mixedTypes(t, map[string]string{
		"p/KBag.kt":   "package p\nabstract class KBag<T> : MutableList<T>",
		"p/J.java":    "package p; public class J {}",
		"p/UseJ.java": "package p; public class UseJ { KBag<J> items; }",
	})
	analysis := relations.Analyze(relations.Input{Types: types}, false)
	if got := findRelation(t, analysis, "p.UseJ", "p.J", relations.Field).Multiplicity; got != "*" {
		t.Errorf("Java KBag<J> element multiplicity = %q, want *", got)
	}
}
