package relations

import (
	"slices"
	"strings"

	"github.com/Mino829/umlgen/internal/language/langspec"
	"github.com/Mino829/umlgen/internal/model"
)

// NamespaceLookup binds reference, a type name written inside owner, with the
// syntactic part of C# name lookup: member types of owner and its enclosing
// types (innermost first, inherited member types excluded), then for each
// enclosing namespace from the innermost to the global one, its types followed
// by the using directives of that namespace declaration (Import.Scope). A
// using alias whose name matches the reference's first identifier ends the
// lookup. exists reports whether a qualified name is a known declaration. An
// owner without a Name stands for the namespace declaration Package itself.
//
// One result is a binding; several are ambiguous using-namespace candidates.
// No result means the reference is unbound or bound outside the known
// declarations; the lookup never guesses.
func NamespaceLookup(owner model.Type, reference string, exists func(string) bool) []string {
	names, alias := namespaceLookup(owner, reference, exists)
	if alias == nil {
		return names
	}
	// Nested types are qualified by the plain names of their enclosing types;
	// only an alias used as a whole names a generic type itself.
	target := LookupName(langspec.CSharp, alias.Name)
	if head, _, dotted := strings.Cut(reference, "."); dotted {
		target = bare(target) + reference[len(head):]
	}
	return existing(exists, target)
}

// ExpandUsingAlias spells reference with its first identifier replaced by the
// target of the using alias directive NamespaceLookup binds it to: under
// `using Orders = List<Order>;`, Orders.Enumerator is List<Order>.Enumerator.
// The expansion keeps the target's type arguments, which the binding drops.
func ExpandUsingAlias(owner model.Type, reference string, exists func(string) bool) (string, bool) {
	_, alias := namespaceLookup(owner, reference, exists)
	if alias == nil {
		return "", false
	}
	head, _, _ := strings.Cut(reference, ".")
	return alias.Name + reference[len(head):], true
}

// namespaceLookup returns NamespaceLookup's declarations, or the using alias
// directive that binds the reference's first identifier.
func namespaceLookup(owner model.Type, reference string, exists func(string) bool) ([]string, *model.Import) {
	head, _, dotted := strings.Cut(reference, ".")
	if owner.Name != "" {
		scope := append(slices.Clip(owner.Enclosing), owner.Name)
		for depth := len(scope); depth > 0; depth-- {
			container := qualify(owner.Package, strings.Join(scope[:depth], "."))
			if exists(container + "." + head) {
				return existing(exists, container+"."+reference), nil
			}
		}
	}
	for namespace := owner.Package; ; namespace = parentNamespace(namespace) {
		if name := qualify(namespace, reference); exists(name) {
			return []string{name}, nil
		}
		if dotted && exists(qualify(namespace, head)) {
			// The qualifier is a known type without the named member type.
			return nil, nil
		}
		var candidates []string
		for n, imported := range owner.Imports {
			if imported.Scope != namespace {
				continue
			}
			if imported.Alias != "" {
				if imported.Alias == head {
					return nil, &owner.Imports[n]
				}
				continue
			}
			// A using namespace directive imports its types; a using static
			// directive imports the nested types of its type, which are
			// qualified by its plain name.
			if name := bare(LookupName(langspec.CSharp, imported.Name)) + "." + reference; exists(name) && !slices.Contains(candidates, name) {
				candidates = append(candidates, name)
			}
		}
		if len(candidates) != 0 {
			slices.Sort(candidates)
			return candidates, nil
		}
		if namespace == "" {
			return nil, nil
		}
	}
}

func existing(exists func(string) bool, name string) []string {
	if exists(name) {
		return []string{name}
	}
	return nil
}

func qualify(namespace, name string) string {
	if namespace == "" {
		return name
	}
	return namespace + "." + name
}

func parentNamespace(namespace string) string {
	if dot := strings.LastIndexByte(namespace, '.'); dot >= 0 {
		return namespace[:dot]
	}
	return ""
}
