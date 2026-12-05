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
// lookup; the alias of an alias-qualified name (N::I) is looked up among the
// using aliases only. exists reports whether a qualified name is a known
// declaration. An owner without a Name stands for the namespace declaration
// Package itself.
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
	if tail := aliasTail(reference); tail != "" {
		target = bare(target) + tail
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
	return alias.Name + aliasTail(reference), true
}

// aliasTail returns what follows the alias reference starts with, spelled
// as a member access: ".I" for both N::I and N.I, "" for N.
func aliasTail(reference string) string {
	if _, rest, qualified := aliasQualified(reference); qualified {
		return "." + rest
	}
	head, _, _ := strings.Cut(reference, ".")
	return reference[len(head):]
}

// aliasQualified splits an alias-qualified name N::I into N and I; the
// global:: qualifier is already removed from type spellings.
func aliasQualified(reference string) (string, string, bool) {
	separator := strings.Index(reference, "::")
	if separator < 0 || strings.ContainsAny(reference[:separator], ".<") {
		return "", "", false
	}
	return reference[:separator], reference[separator+2:], true
}

// namespaceLookup returns NamespaceLookup's declarations, or the using alias
// directive that binds the reference's first identifier.
func namespaceLookup(owner model.Type, reference string, exists func(string) bool) ([]string, *model.Import) {
	if alias, _, qualified := aliasQualified(reference); qualified {
		// N in N::I is an extern alias, which is never recorded, or a using
		// alias; never a type or namespace.
		for namespace := owner.Package; ; namespace = parentNamespace(namespace) {
			if binding, found := usingAlias(owner.Imports, namespace, alias); found {
				return nil, binding
			}
			if namespace == "" {
				return nil, nil
			}
		}
	}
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
		if binding, found := usingAlias(owner.Imports, namespace, head); found {
			return nil, binding
		}
		var candidates []string
		for _, imported := range owner.Imports {
			if imported.Scope != namespace || imported.Alias != "" {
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

// usingAlias keeps file-local aliases ahead of global aliases. When linked
// projects supply incompatible global aliases, do not pick one by project order.
func usingAlias(imports []model.Import, scope, name string) (*model.Import, bool) {
	if name == "" {
		return nil, false
	}
	var global *model.Import
	ambiguous := false
	for i := range imports {
		item := &imports[i]
		if item.Scope != scope || item.Alias != name {
			continue
		}
		if !item.Global {
			return item, true
		}
		if global == nil {
			global = item
		} else if global.Name != item.Name {
			ambiguous = true
		}
	}
	if ambiguous {
		return nil, true
	}
	return global, global != nil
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
