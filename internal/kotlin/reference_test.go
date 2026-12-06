package kotlin

import (
	"slices"
	"testing"

	"github.com/Mino829/umlgen/internal/relations"
)

func TestSupertypeTypeArgumentIsADependency(t *testing.T) {
	unit := parse(t, "package p\nclass Item\nopen class Base<T>\nclass A : Base<Item>()\nclass Self : Comparable<Self>\n")
	var got []string
	for _, relation := range relations.Analyze(relations.Input{Types: Finalize(unit.Types)}, false).Relations {
		if relation.Kind == relations.SupertypeArgument {
			got = append(got, relation.From+"->"+relation.To+" "+relation.Label)
		}
	}
	if want := []string{"p.A->p.Item Base"}; !slices.Equal(got, want) {
		t.Fatalf("supertype argument relations = %q, want %q", got, want)
	}
}

func TestGenericArgumentsAreJudgedOneByOne(t *testing.T) {
	unit := parse(t, "package p\nclass Item\nclass Holder(val pair: Pair<List<Item>, Int>)\n")
	found := false
	for _, relation := range relations.Analyze(relations.Input{Types: Finalize(unit.Types)}, false).Relations {
		if relation.Kind == relations.Field && relation.To == "p.Item" {
			found = true
			if relation.Multiplicity != "*" {
				t.Fatalf("Item in Pair<List<Item>, Int> has multiplicity %q, want *", relation.Multiplicity)
			}
		}
	}
	if !found {
		t.Fatal("no relation to Item")
	}
}
