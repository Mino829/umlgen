package csharp

import (
	"cmp"
	"slices"

	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/relations"
)

// Finalize merges the parts of each partial type, possibly declared in several
// files, and classifies base list entries from the declarations supplied.
// Parts keep their member and base locations; the merged type is located at
// its first part. Non-partial declarations sharing a name stay separate, and
// so do file-local types of different files, whose parts all lie in one.
func Finalize(types []model.Type) []model.Type {
	merged := make([]model.Type, 0, len(types))
	parts := make(map[string]int)
	for _, current := range types {
		if current.Partial {
			key := current.QualifiedName()
			if current.FileLocal {
				key += "\x00" + current.Source
			}
			if position, ok := parts[key]; ok {
				mergePart(&merged[position], current)
				continue
			}
			parts[key] = len(merged)
			// Merging must never append into a source unit's canonical slices.
			current.Imports = slices.Clip(current.Imports)
			current.Fields = slices.Clip(current.Fields)
			current.Methods = slices.Clip(current.Methods)
			current.Extends = slices.Clip(current.Extends)
			current.Implements = slices.Clip(current.Implements)
			current.EnumValues = slices.Clip(current.EnumValues)
			current.Stereotypes = slices.Clip(current.Stereotypes)
		}
		merged = append(merged, current)
	}
	for i := range merged {
		if merged[i].Partial {
			merged[i].Fields = collapsePartialMembers(merged[i].Fields, func(field *model.Field) model.PartialMember { return field.PartialMember })
			merged[i].Methods = collapsePartialMembers(merged[i].Methods, func(method *model.Method) model.PartialMember { return method.PartialMember })
		}
		if merged[i].Visibility == "" {
			// No part declared an access modifier.
			merged[i].Visibility = DefaultTypeVisibility(len(merged[i].Enclosing) != 0, false)
		}
	}
	classifyBases(merged)
	slices.SortStableFunc(merged, func(a, b model.Type) int {
		if order := cmp.Compare(a.QualifiedName(), b.QualifiedName()); order != 0 {
			return order
		}
		if order := cmp.Compare(a.Source, b.Source); order != 0 {
			return order
		}
		return cmp.Compare(a.Line, b.Line)
	})
	return merged
}

func mergePart(target *model.Type, part model.Type) {
	if target.Visibility == "" {
		target.Visibility = part.Visibility
	}
	target.Abstract = target.Abstract || part.Abstract
	target.Sealed = target.Sealed || part.Sealed
	if target.TypeParameters == "" {
		target.TypeParameters = part.TypeParameters
		target.TypeParameterNames = part.TypeParameterNames
	}
	for _, stereotype := range part.Stereotypes {
		if !slices.Contains(target.Stereotypes, stereotype) {
			target.Stereotypes = append(target.Stereotypes, stereotype)
		}
	}
	target.EnumValues = append(target.EnumValues, part.EnumValues...)
	target.Fields = append(target.Fields, part.Fields...)
	target.Methods = append(target.Methods, part.Methods...)
	target.Extends = append(target.Extends, part.Extends...)
	target.Implements = append(target.Implements, part.Implements...)
	// A part in another file brings that file's using directives; the
	// merged type resolves names with all of them, like Go receiver parts.
	for _, imported := range part.Imports {
		if !slices.Contains(target.Imports, imported) {
			target.Imports = append(target.Imports, imported)
		}
	}
	// Parts from files with different changes mean the type existed before
	// and still exists, so it was modified regardless of merge order.
	if part.Change != target.Change {
		target.Change = model.Modified
	}
}

// collapsePartialMembers keeps the defining declaration of each unambiguous
// declaration/implementation pair. Incomplete and ambiguous declarations
// stay visible. The input slice may belong to a cached syntax unit.
func collapsePartialMembers[M any](members []M, partial func(*M) model.PartialMember) []M {
	if len(members) < 2 {
		return members
	}
	type pair struct{ declarations, implementations int }
	var pairs map[string]pair
	for i := range members {
		info := partial(&members[i])
		if info.Signature == "" {
			continue
		}
		if pairs == nil {
			pairs = make(map[string]pair)
		}
		counts := pairs[info.Signature]
		if info.Implementation {
			counts.implementations++
		} else {
			counts.declarations++
		}
		pairs[info.Signature] = counts
	}
	if len(pairs) == 0 {
		return members
	}
	var result []M
	for i := range members {
		info := partial(&members[i])
		counts := pairs[info.Signature]
		if info.Implementation && counts.declarations == 1 && counts.implementations == 1 {
			if result == nil {
				result = append(make([]M, 0, len(members)-1), members[:i]...)
			}
			continue
		}
		if result != nil {
			result = append(result, members[i])
		}
	}
	if result == nil {
		return members
	}
	return result
}

// classifyBases moves a class's possible base class to Implements when it
// binds to an analysed interface. An entry bound to a class, or not bound to
// any analysed declaration, stays where its position puts it; the I prefix of
// a name is never evidence.
func classifyBases(types []model.Type) {
	index := relations.NewIndex(types)
	for i := range types {
		t := &types[i]
		if len(t.Extends) == 0 || t.Kind != model.Class && t.Kind != model.Record {
			continue
		}
		var extends []model.TypeReference
		moved := false
		for _, reference := range t.Extends {
			if target, ok := index.Resolve(*t, reference.Name, relations.Inheritance); ok {
				if declaration, found := index.TypeFrom(*t, target); found && declaration.Kind == model.Interface {
					t.Implements = append(slices.Clip(t.Implements), reference)
					moved = true
					continue
				}
			}
			extends = append(extends, reference)
		}
		if moved {
			t.Extends = extends
		}
	}
}
