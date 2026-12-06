package csharp

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/relations"
)

func fieldMultiplicities(types []model.Type) map[string]string {
	got := map[string]string{}
	for _, relation := range relations.Analyze(relations.Input{Types: Finalize(types)}, false).Relations {
		if relation.Kind == relations.Field {
			got[relation.Label+"->"+relation.To] = relation.Multiplicity
		}
	}
	return got
}

func TestGenericArgumentsAreJudgedOneByOne(t *testing.T) {
	unit := parse(t, "Holder.cs", `namespace Shop;
public class Item { }
public class Customer { }
public class Holder {
    Task<Ok<IEnumerable<Item>>> result;
    Pair<Item, List<Customer>> pair;
    Result<Item?> maybe;
}`)
	want := map[string]string{
		"result->Shop.Item": "*", "pair->Shop.Item": "1", "pair->Shop.Customer": "*", "maybe->Shop.Item": "0..1",
	}
	if got := fieldMultiplicities(unit.Types); !maps.Equal(got, want) {
		t.Fatalf("multiplicities = %v, want %v", got, want)
	}
}

func TestValueTupleElementsAreJudgedOneByOne(t *testing.T) {
	unit := parse(t, "Holder.cs", `namespace Shop;
class Item { }
class Holder {
    (Item, List<Item>) pair;
    (Item First, List<Item> Second)? maybe;
    (Item, List<Item>)[] array;
}`)
	var got []string
	for _, relation := range relations.Analyze(relations.Input{Types: Finalize(unit.Types)}, false).Relations {
		if relation.Kind == relations.Field {
			got = append(got, relation.Label+"->"+relation.To+" "+relation.Multiplicity)
		}
	}
	want := []string{
		"array->Shop.Item *", "maybe->Shop.Item *", "maybe->Shop.Item 0..1",
		"pair->Shop.Item *", "pair->Shop.Item 1",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("field relations = %q, want %q", got, want)
	}
}

func TestUsingAliasIsJudgedPerReference(t *testing.T) {
	domain := parse(t, "Domain.cs", "namespace Shop.Domain { public class Order { } public class Customer { } }")
	web := parse(t, "Web.cs", `namespace Shop.Web
{
    using Orders = System.Collections.Generic.List<Shop.Domain.Order>;
    public class Holder {
        Tuple<Orders, Shop.Domain.Customer> both;
        Result<Orders?> maybe;
    }
}`)
	want := map[string]string{
		"both->Shop.Domain.Order": "*", "both->Shop.Domain.Customer": "1", "maybe->Shop.Domain.Order": "*",
	}
	if got := fieldMultiplicities(slices.Concat(domain.Types, web.Types)); !maps.Equal(got, want) {
		t.Fatalf("multiplicities = %v, want %v", got, want)
	}
}

func TestInterfaceTypeArgumentIsASupertypeDependency(t *testing.T) {
	unit := parse(t, "Handler.cs", `namespace Shop;
public class Cmd { }
public interface IHandler<T> { }
public class Handler : IHandler<Cmd> { }
public class Cmp : IComparable<Cmp> { }`)
	got := edges(unit.Types)
	if !slices.Contains(got, "Shop.Handler -supertype-argument-> Shop.Cmd IHandler") {
		t.Errorf("edges = %q", got)
	}
	for _, edge := range got {
		if strings.HasPrefix(edge, "Shop.Cmp -supertype-argument->") {
			t.Errorf("a type is a dependency of its own supertype: %q", got)
		}
	}
}
