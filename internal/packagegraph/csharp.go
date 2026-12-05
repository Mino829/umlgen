package packagegraph

import (
	"slices"
	"strings"

	"github.com/Mino829/umlgen/internal/language/langspec"
	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/relations"
)

// csharpGlobalUsing is the C# parser's diagnostic for a global using
// directive, which it records without applying.
const csharpGlobalUsing = "unsupported-global-using"

// splitNamespaces gives every namespace of a source unit its own source: the
// namespaces of its types, and the namespace declaration of a using directive
// that applies to none of them. Each part keeps the file identity and the
// using directives that apply to its namespace; parser diagnostics stay on
// the unit's own package.
func splitNamespaces(sources []Source) []Source {
	var result []Source
	for position, source := range sources {
		unit := source.Unit
		parts := []string{unit.Package.Name}
		for _, typ := range unit.Types {
			if !slices.Contains(parts, typ.Package) {
				parts = append(parts, typ.Package)
			}
		}
		for _, imported := range unit.Imports {
			if !slices.ContainsFunc(parts, func(namespace string) bool { return usingApplies(imported, namespace) }) {
				parts = append(parts, imported.Scope)
			}
		}
		if len(parts) == 1 {
			if result != nil {
				result = append(result, source)
			}
			continue
		}
		if result == nil {
			result = slices.Clone(sources[:position])
		}
		for n, namespace := range parts {
			part := *unit
			part.Types, part.Imports = nil, nil
			if n != 0 {
				part.Package = model.PackageDeclaration{Name: namespace}
				part.Diagnostics = nil
			}
			for _, typ := range unit.Types {
				if typ.Package == namespace {
					part.Types = append(part.Types, typ)
				}
			}
			for _, imported := range unit.Imports {
				if usingApplies(imported, namespace) {
					part.Imports = append(part.Imports, imported)
				}
			}
			result = append(result, Source{Context: source.Context, Unit: &part})
		}
	}
	if result == nil {
		return sources
	}
	return result
}

// usingApplies reports whether a using directive is in scope in namespace.
func usingApplies(imported model.Import, namespace string) bool {
	return imported.Scope == "" || imported.Scope == namespace || strings.HasPrefix(namespace, imported.Scope+".")
}

func (i *resolverIndex) resolveCSharpImport(source Source, imported model.Import) resolutionResult {
	name := relations.LookupName(langspec.CSharp, imported.Name)
	var targets []Target
	if imported.Alias == "" && !imported.Static {
		for _, id := range i.csharpPackages(source, name) {
			targets = append(targets, Target{Package: id})
		}
		if len(targets) == 0 && !i.csharpNamesAnalyzed(source.Unit.Path, name) && !i.namespacePrefixes[name] {
			// A using namespace directive names a namespace; one outside the
			// analysed sources is an external package.
			return resolutionResult{Status: External, Target: Target{Package: PackageID{
				Language: source.Unit.Language, Context: source.Context, Name: name,
			}}, Exhaustive: true}
		}
	} else {
		// A static directive names a type; an alias names a type or namespace.
		for _, target := range i.csharpTargets(source, name) {
			targets = append(targets, Target{Package: target.Package})
		}
		if imported.Alias != "" {
			for _, id := range i.csharpPackages(source, name) {
				targets = append(targets, Target{Package: id})
			}
		}
	}
	result := resolveTargets(targets)
	if result.Status == Unresolved {
		// An analysed namespace that declares no type of its own has no
		// package; anything else below analysed names may be missing.
		result.Exhaustive = !i.csharpNamesAnalyzed(source.Unit.Path, name)
	}
	return result
}

// resolveCSharpAliasArguments resolves the type arguments of a using alias
// directive's target, such as Order in `using Orders = List<Order>;`, as
// written in the namespace declaration holding the directive.
func (i *resolverIndex) resolveCSharpAliasArguments(source Source, imported model.Import) []importReference {
	if imported.Alias == "" {
		return nil
	}
	scope := model.Type{Package: imported.Scope, Source: source.Unit.Path, Imports: source.Unit.Imports}
	var result []importReference
	for _, reference := range relations.AliasArguments(langspec.CSharp, imported.Name) {
		result = append(result, importReference{reference, i.resolveCSharpType(source, scope, reference)})
	}
	return result
}

// expandCSharpAlias spells reference with the using alias at its head replaced
// by the alias target, as relations.ExpandUsingAlias does.
func (i *resolverIndex) expandCSharpAlias(owner model.Type, reference string) (string, bool) {
	return relations.ExpandUsingAlias(owner, reference, i.csharpVisible(owner.Source))
}

func (i *resolverIndex) resolveCSharpType(source Source, owner model.Type, reference string) resolutionResult {
	var targets []Target
	for _, name := range relations.NamespaceLookup(owner, reference, i.csharpVisible(source.Unit.Path)) {
		targets = append(targets, i.csharpTargets(source, name)...)
	}
	result := resolveTargets(targets)
	if result.Status == Unresolved {
		result.Exhaustive = !i.csharpMayDenoteAnalyzed(source, owner, reference)
	}
	return result
}

// csharpMayDenoteAnalyzed reports whether an unbound reference could still
// denote an analysed declaration: through a global using directive (never
// applied), below an analysed qualifier or unknown using target, or as a
// member type inherited by owner or an enclosing type. An owner without a
// Name is a namespace declaration, which inherits no member types.
func (i *resolverIndex) csharpMayDenoteAnalyzed(source Source, owner model.Type, reference string) bool {
	if i.unappliedImports {
		return true
	}
	head, _, dotted := strings.Cut(reference, ".")
	levels := []string{owner.Package}
	for namespace := owner.Package; namespace != ""; {
		if dot := strings.LastIndexByte(namespace, '.'); dot >= 0 {
			namespace = namespace[:dot]
		} else {
			namespace = ""
		}
		levels = append(levels, namespace)
	}
	for _, level := range levels {
		if dotted {
			qualifier := head
			if level != "" {
				qualifier = level + "." + head
			}
			if len(i.packages[qualifiedName{Language: "csharp", Name: qualifier}]) != 0 ||
				len(i.csharpTypes(source.Unit.Path, qualifier)) != 0 || i.namespacePrefixes[qualifier] {
				return true
			}
		}
		for _, imported := range owner.Imports {
			if imported.Scope != level || imported.Alias != "" && imported.Alias != head {
				continue
			}
			name := relations.LookupName(langspec.CSharp, imported.Name)
			searched := len(i.csharpTypes(source.Unit.Path, name)) != 0 || imported.Alias == "" && !imported.Static && len(i.csharpPackages(source, name)) != 0
			if !searched && i.csharpNamesAnalyzed(source.Unit.Path, name) {
				return true
			}
		}
	}
	if owner.Name == "" {
		return false
	}
	scope := append(slices.Clip(owner.Enclosing), owner.Name)
	for depth := len(scope); depth > 0; depth-- {
		enclosing, name := scope[:depth-1], scope[depth-1]
		found := false
		for _, declared := range source.Unit.Types {
			if declared.Package != owner.Package || declared.Name != name || !slices.Equal(declared.Enclosing, enclosing) {
				continue
			}
			found = true
			if declared.Partial {
				// Another part may declare a base class.
				return true
			}
			for _, base := range slices.Concat(declared.Extends, declared.Implements) {
				if len(relations.NamespaceLookup(declared, relations.LookupName(langspec.CSharp, base.Name), i.csharpVisible(source.Unit.Path))) != 0 {
					return true
				}
			}
		}
		if !found {
			return true
		}
	}
	return false
}

// csharpVisible returns whether a qualified name is a type that references
// written in the source file at path can denote.
func (i *resolverIndex) csharpVisible(path string) func(string) bool {
	return func(name string) bool {
		return len(i.csharpTypes(path, name)) != 0
	}
}

// csharpClassifyBases moves a class's possible base class to Implements when
// it binds to an analysed interface, as Finalize does for class diagrams.
func (i *resolverIndex) csharpClassifyBases(source Source, types []model.Type) []model.Type {
	return i.classifyBases(types, func(typ model.Type) bool {
		return typ.Kind == model.Class || typ.Kind == model.Record
	}, func(typ model.Type, name string) resolutionResult {
		return i.resolveCSharpType(source, typ, relations.LookupName(langspec.CSharp, name))
	})
}

// csharpTypes returns the declarations of a qualified name that references
// written in the source file at path see: a file-local type of that file,
// which shadows any other, or else the types that are not file-local.
func (i *resolverIndex) csharpTypes(path, name string) []Target {
	if targets, ok := i.fileTypes[fileType{Path: path, Name: name}]; ok {
		return targets
	}
	return i.types[qualifiedName{Language: "csharp", Name: name}]
}

// csharpTargets prefers declarations of the referring source root; a name
// declared only in other roots may come from any of them.
func (i *resolverIndex) csharpTargets(source Source, name string) []Target {
	all := i.csharpTypes(source.Unit.Path, name)
	var local []Target
	for _, target := range all {
		if target.Package.Context == source.Context {
			local = append(local, target)
		}
	}
	if len(local) != 0 {
		return local
	}
	return all
}

func (i *resolverIndex) csharpPackages(source Source, name string) []PackageID {
	all := i.packages[qualifiedName{Language: "csharp", Name: name}]
	for _, id := range all {
		if id.Context == source.Context {
			return []PackageID{id}
		}
	}
	return all
}

// csharpNamesAnalyzed reports whether name or a qualifier of it is an
// analysed namespace or a type the source file at path sees, under which a
// missing declaration may belong.
func (i *resolverIndex) csharpNamesAnalyzed(path, name string) bool {
	for ok := true; ok; name, _, ok = javaSplitLast(name) {
		if len(i.packages[qualifiedName{Language: "csharp", Name: name}]) != 0 || len(i.csharpTypes(path, name)) != 0 {
			return true
		}
	}
	return false
}
