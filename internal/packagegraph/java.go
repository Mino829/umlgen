package packagegraph

import (
	"slices"
	"strings"

	"github.com/Mino829/umlgen/internal/language/langspec"
	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/relations"
)

// The Java-style resolvers serve every language whose packages and imports
// follow Java's dotted rules, currently Java and Kotlin. Types are looked up
// in the package namespace of the analysis (Source.packageLanguage), shared by
// both languages in a jvm run; rules that differ by language (implicit
// imports, aliases, inherited member types) come from Source.Unit.Language.
func (i *resolverIndex) resolveJavaImport(source Source, imported model.Import) resolutionResult {
	language := source.packageLanguage()
	var targets []Target
	if imported.Wildcard {
		targets = i.javaImportOwners(language, imported)
	} else {
		targets = append(targets, i.javaTypes(language, imported.Name)...)
		if imported.Static {
			// A static import can name a member rather than a type. Its package
			// comes from a known declaring type, not the spelling of the member.
			if owner, _, ok := javaSplitLast(imported.Name); ok {
				targets = append(targets, i.javaTypes(language, owner)...)
			}
		}
	}
	for n := range targets {
		targets[n].Type = ""
	}
	result := resolveTargets(targets)
	if result.Status == Unresolved {
		// The index is looked up by full name, so only a missing declaration
		// under an analyzed namespace can hide an analyzed target.
		result.Exhaustive = !i.javaNamesAnalyzed(language, imported.Name)
	}
	return result
}

// resolveKotlinImport also binds what a Kotlin import names besides a type:
// a top-level function, property or typealias belongs to the package that
// qualifies it, and a member of an object, companion object or enum class
// (Clock.now, Role.ADMIN) to its declaring type. Like an on-demand prefix, an
// owner that is both an analyzed package and type keeps both candidates.
func (i *resolverIndex) resolveKotlinImport(source Source, imported model.Import) resolutionResult {
	result := i.resolveJavaImport(source, imported)
	if imported.Wildcard || result.Status != Unresolved {
		return result
	}
	owner, _, ok := javaSplitLast(imported.Name)
	if !ok {
		return result
	}
	targets := i.javaImportOwners(source.packageLanguage(), model.Import{Name: owner})
	if len(targets) == 0 {
		return result
	}
	for n := range targets {
		targets[n].Type = ""
	}
	return resolveTargets(targets)
}

// kotlinClassifySupertypes moves a supertype the parser could not classify
// (one without a constructor call, in a class without a primary constructor
// or an expect class) to Implements when it binds to an analysed interface,
// as kotlin.Finalize does for class diagrams.
func (i *resolverIndex) kotlinClassifySupertypes(source Source, types []model.Type) []model.Type {
	return i.classifyBases(types, func(typ model.Type) bool {
		return typ.Kind != model.Interface
	}, func(typ model.Type, name string) resolutionResult {
		return i.resolveJavaType(source, typ, relations.LookupName(langspec.Kotlin, name))
	})
}

func (i *resolverIndex) resolveJavaType(source Source, owner model.Type, reference string) resolutionResult {
	scope := make([]string, 0, len(owner.Enclosing)+1)
	scope = append(append(scope, owner.Enclosing...), owner.Name)
	return i.resolveJavaName(source, owner.Package, scope, reference)
}

// resolveJavaName binds reference inside the bodies of the nested type
// declarations named by scope (outermost first). An empty scope is the
// compilation unit itself, such as the header of a top-level declaration.
func (i *resolverIndex) resolveJavaName(source Source, pkg string, scope []string, reference string) resolutionResult {
	language := source.packageLanguage()
	unitSpec := langspec.ByName(source.Unit.Language)
	inherits := unitSpec.InheritsMemberTypes
	// Lexically enclosing declarations belong to this source root. A type in
	// another compilation unit of the same package is considered after imports.
	// Each body also sees the member types its declaration inherits.
	parts := make([]string, 0, len(scope)+1)
	if pkg != "" {
		parts = append(parts, pkg)
	}
	parts = append(parts, scope...)
	packageDepth := 0
	if pkg != "" {
		packageDepth = 1
	}
	for depth := len(parts); depth > packageDepth; depth-- {
		name := strings.Join(parts[:depth], ".") + "." + reference
		if targets := i.localTypes(source, name); len(targets) != 0 {
			return resolveTargets(targets)
		}
		if inherits {
			if targets := i.javaInheritedMember(source, pkg, scope[:depth-packageDepth], reference, nil); len(targets) != 0 {
				return resolveTargets(targets)
			}
		}
	}

	first, remainder, qualified := strings.Cut(reference, ".")
	samePackageName, samePackageFirst := reference, first
	if pkg != "" {
		samePackageName, samePackageFirst = pkg+"."+reference, pkg+"."+first
	}
	for _, declared := range source.Unit.Types {
		if len(declared.Enclosing) == 0 && declared.Name == first {
			return resolveTargets(i.localTypes(source, samePackageName))
		}
	}
	var explicit []Target
	hasExplicit, unknownExplicit, unknownAnalyzed := false, false, false
	for _, imported := range source.Unit.Imports {
		if imported.Wildcard {
			continue
		}
		// Kotlin's `import a.B as C` binds only C.
		_, simple, _ := javaSplitLast(imported.Name)
		if imported.Alias != "" {
			simple = imported.Alias
		}
		if simple != first {
			continue
		}
		hasExplicit = true
		name := imported.Name
		if qualified {
			name += "." + remainder
		}
		targets := i.javaTypes(language, name)
		if len(targets) == 0 {
			unknownExplicit = true
			unknownAnalyzed = unknownAnalyzed || i.javaNamesAnalyzed(language, name)
		}
		explicit = append(explicit, targets...)
	}
	if hasExplicit {
		// A single-type import binds the name; an unknown import outside every
		// analyzed namespace (such as a JDK type) cannot denote an analyzed package.
		result := javaResolveKnown(explicit, unknownExplicit)
		result.Exhaustive = !unknownAnalyzed
		return result
	}

	if !qualified || pkg != "" {
		if targets := i.localTypes(source, samePackageName); len(targets) != 0 {
			return resolveTargets(targets)
		}
	}

	if qualified {
		if targets := i.javaTypes(language, reference); len(targets) != 0 {
			return resolveTargets(targets)
		}
	}

	var onDemand []Target
	var ambiguousOwners []Target
	unknownOnDemand, unknownAnalyzed := false, false
	for _, imported := range source.Unit.Imports {
		if !imported.Wildcard {
			continue
		}
		owners := i.javaImportOwners(language, imported)
		if len(owners) == 0 {
			unknownOnDemand = true
			unknownAnalyzed = unknownAnalyzed || i.javaNamesAnalyzed(language, imported.Name)
			continue
		}
		if ownership := resolveTargets(owners); ownership.Status == Ambiguous {
			for _, candidate := range ownership.Candidates {
				ambiguousOwners = append(ambiguousOwners, Target{Package: candidate.Package})
			}
		}
		for _, target := range i.javaTypes(language, imported.Name+"."+reference) {
			for _, importedOwner := range owners {
				if target.Package == importedOwner.Package {
					onDemand = append(onDemand, target)
					break
				}
			}
		}
	}
	// Implicit on-demand namespaces such as java.lang are never import
	// evidence. Their absence from the source index is not an unknown import.
	for _, namespace := range unitSpec.ImplicitImports {
		onDemand = append(onDemand, i.javaTypes(language, namespace+"."+reference)...)
	}
	if len(ambiguousOwners) != 0 {
		// Parsing a member under only one of several possible owners does not
		// establish which owner the import denotes. Preserve package ownership
		// candidates rather than infer missing member declarations.
		for _, candidate := range onDemand {
			ambiguousOwners = append(ambiguousOwners, Target{Package: candidate.Package})
		}
		onDemand = ambiguousOwners
	}
	// Two on-demand imports supplying one simple name make its use a compile
	// error, so in compiling code an unknown on-demand import cannot supply
	// the name a single analysed public declaration supplies; a less visible
	// one may be inaccessible here and so not imported at all.
	if unknownOnDemand && len(ambiguousOwners) == 0 {
		if known := resolveTargets(onDemand); known.Status == Resolved && i.javaPublic(known.Target) {
			unknownOnDemand = false
		}
	}
	result := javaResolveKnown(onDemand, unknownOnDemand)
	result.Exhaustive = result.Exhaustive && !unknownAnalyzed
	if result.Status == Unresolved && !unknownAnalyzed {
		// Every scope above found nothing, so only a same-package type in
		// another source root, a missing member of an analyzed qualifier or an
		// inherited member type could still denote an analyzed package.
		result.Exhaustive = len(i.javaTypes(language, samePackageFirst)) == 0 &&
			!(qualified && i.javaNamesAnalyzed(language, reference)) && !i.javaMayInherit(source, pkg, scope)
	}
	return result
}

// javaMayInherit reports whether a body inside scope may see a member type
// inherited from an analyzed declaration. A supertype bound only outside the
// analyzed sources contributes only member types outside them as well.
func (i *resolverIndex) javaMayInherit(source Source, pkg string, scope []string) bool {
	for depth := len(scope); depth > 0; depth-- {
		key := javaScope{unit: source.Unit, name: strings.Join(scope[:depth], ".")}
		inherits, known := i.javaInherits[key]
		if !known {
			inherits = i.javaSupertypesMayBeAnalyzed(source, pkg, scope[:depth])
			if i.javaInherits == nil {
				i.javaInherits = make(map[javaScope]bool)
			}
			i.javaInherits[key] = inherits
		}
		if inherits {
			return true
		}
	}
	return false
}

// javaInheritedMember finds reference among the member types that the
// declaration named by scope (outermost first) in source inherits: those its
// supertypes declare or inherit, superclass and interfaces in declaration
// order. Compiling code cannot inherit two distinct member types of one name
// and use it, so the first match binds. A supertype that does not resolve to
// analysed declarations contributes nothing; javaMayInherit keeps a miss
// non-exhaustive then. visited guards against cyclic hierarchies.
func (i *resolverIndex) javaInheritedMember(source Source, pkg string, scope []string, reference string, visited map[Target]bool) []Target {
	for _, supertype := range i.javaResolvedSupertypes(source, pkg, scope) {
		if visited[supertype] {
			continue
		}
		var members []Target
		for _, target := range i.javaTypes(source.packageLanguage(), supertype.Type+"."+reference) {
			if target.Package == supertype.Package {
				members = append(members, target)
			}
		}
		if len(members) != 0 {
			return members
		}
		if visited == nil {
			visited = make(map[Target]bool)
		}
		visited[supertype] = true
		for _, declared := range i.declarations[supertype] {
			scope := append(slices.Clone(declared.typ.Enclosing), declared.typ.Name)
			if members := i.javaInheritedMember(declared.source, declared.typ.Package, scope, reference, visited); len(members) != 0 {
				return members
			}
		}
	}
	return nil
}

// javaResolvedSupertypes returns the analysed supertypes of the declaration
// named by scope in source, each resolved from its header as
// javaSupertypesMayBeAnalyzed does, so the declaration's own inherited
// members are not in scope there.
func (i *resolverIndex) javaResolvedSupertypes(source Source, pkg string, scope []string) []Target {
	key := javaScope{unit: source.Unit, name: strings.Join(scope, ".")}
	if resolved, known := i.javaSupertypes[key]; known {
		return resolved
	}
	if i.javaSupertypes == nil {
		i.javaSupertypes = make(map[javaScope][]Target)
	}
	i.javaSupertypes[key] = nil
	enclosing, name := scope[:len(scope)-1], scope[len(scope)-1]
	var resolved []Target
	for _, declared := range source.Unit.Types {
		if declared.Name != name || !slices.Equal(declared.Enclosing, enclosing) {
			continue
		}
		for _, supertype := range slices.Concat(declared.Extends, declared.Implements) {
			if result := i.resolveJavaName(source, pkg, enclosing, relations.Base(supertype.Name)); result.Status == Resolved {
				resolved = append(resolved, result.Target)
			}
		}
		break
	}
	i.javaSupertypes[key] = resolved
	return resolved
}

// javaPublic reports whether every declaration of target is public.
func (i *resolverIndex) javaPublic(target Target) bool {
	declarations := i.declarations[target]
	for _, declared := range declarations {
		if declared.typ.Visibility != model.Public {
			return false
		}
	}
	return len(declarations) != 0
}

// A declaration's own and inherited members are not in scope in its header,
// so its supertypes are resolved in the enclosing scope; this also bounds
// the recursion by the nesting depth.
func (i *resolverIndex) javaSupertypesMayBeAnalyzed(source Source, pkg string, scope []string) bool {
	enclosing, name := scope[:len(scope)-1], scope[len(scope)-1]
	for _, declared := range source.Unit.Types {
		if declared.Name != name || !slices.Equal(declared.Enclosing, enclosing) {
			continue
		}
		for _, supertype := range slices.Concat(declared.Extends, declared.Implements) {
			result := i.resolveJavaName(source, pkg, enclosing, relations.Base(supertype.Name))
			if result.Status != Unresolved || !result.Exhaustive {
				return true
			}
		}
		return false
	}
	// Supertypes of an unparsed declaration are unknown.
	return true
}

func (i *resolverIndex) javaTypes(language, name string) []Target {
	return i.types[qualifiedName{Language: language, Name: name}]
}

// javaNamesAnalyzed reports whether name or a qualifier of it is an analyzed
// package or type, under which a missing declaration may belong.
func (i *resolverIndex) javaNamesAnalyzed(language, name string) bool {
	for ok := true; ok; name, _, ok = javaSplitLast(name) {
		if len(i.packages[qualifiedName{Language: language, Name: name}]) != 0 || len(i.javaTypes(language, name)) != 0 {
			return true
		}
	}
	return false
}

// javaImportOwners retains both interpretations of a non-static on-demand
// prefix: a package and a type can share the exact same qualified name.
func (i *resolverIndex) javaImportOwners(language string, imported model.Import) []Target {
	var targets []Target
	if !imported.Static {
		for _, id := range i.packages[qualifiedName{Language: language, Name: imported.Name}] {
			targets = append(targets, Target{Package: id})
		}
	}
	targets = append(targets, i.javaTypes(language, imported.Name)...)
	return targets
}

func javaSplitLast(name string) (string, string, bool) {
	if dot := strings.LastIndexByte(name, '.'); dot >= 0 {
		return name[:dot], name[dot+1:], true
	}
	return "", name, false
}

// An unknown import can hide another candidate, but cannot justify an invented
// package ID. Retain known candidates while refusing a false unique resolution.
func javaResolveKnown(targets []Target, unknown bool) resolutionResult {
	result := resolveTargets(targets)
	if unknown && result.Status == Resolved {
		return resolutionResult{Status: Ambiguous, Candidates: []Target{result.Target}, Exhaustive: result.Exhaustive}
	}
	return result
}
