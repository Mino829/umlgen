package packagegraph

import (
	"slices"
	"strings"

	"github.com/Mino829/umlgen/internal/language/langspec"
	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/typescript"
)

// resolveTypeScriptImport maps an import or re-export to the package of the
// analysed file its bound Path names. A package specifier (empty Path) is an
// external npm package; a project path outside the analysed files is
// unresolved. Local export lists (no specifier) depend on nothing.
func (i *resolverIndex) resolveTypeScriptImport(source Source, imported model.Import) resolutionResult {
	if imported.Name == "" {
		return resolutionResult{Status: Resolved, Target: Target{Package: packageID(source)}, Exhaustive: true}
	}
	if imported.Path == "" {
		return typeScriptExternal(source, imported.Name, "")
	}
	if target := typescript.Lookup(i.files, imported.Path); target != nil {
		return resolutionResult{Status: Resolved, Target: Target{Package: i.filePackages[target]}, Exhaustive: true}
	}
	return resolutionResult{Status: Unresolved, Exhaustive: true}
}

// resolveTypeScriptType resolves reference from owner's innermost enclosing
// namespace out to its file's top level: at each level a declaration of the
// file, then a binding Link stored in owner.Imports (an alias or enum member
// declared there, or at the top level an import). A type alias whose target
// is no class (a union or object type) binds as itself: it is no diagram
// node, but its file's package is a dependency. A reference without either
// may be an ambient (global) declaration, so it is unresolved but not
// exhaustive.
func (i *resolverIndex) resolveTypeScriptType(source Source, owner model.Type, reference string) resolutionResult {
	for depth := len(owner.Enclosing); depth >= 0; depth-- {
		name := strings.Join(append(slices.Clone(owner.Enclosing[:depth]), reference), ".")
		if owner.Module != "" {
			if targets := i.localTypes(source, owner.Module+"."+name); len(targets) != 0 {
				return resolveTargets(targets)
			}
			if alias := (Target{Package: packageID(source), Type: owner.Module + "." + name}); i.isAlias(alias) {
				return resolutionResult{Status: Resolved, Target: alias, Exhaustive: true}
			}
		}
		for _, binding := range owner.Imports {
			if binding.Alias != name {
				continue
			}
			if binding.Path == "" {
				return typeScriptExternal(source, binding.Name, binding.Symbol)
			}
			targets := i.types[qualifiedName{Language: langspec.TypeScript.Name, Name: binding.Name}]
			if file := typescript.Lookup(i.files, binding.Path); len(targets) == 0 && file != nil {
				if alias := (Target{Package: i.filePackages[file], Type: binding.Name}); i.isAlias(alias) {
					return resolutionResult{Status: Resolved, Target: alias, Exhaustive: true}
				}
			}
			return resolveTargets(targets)
		}
	}
	if head, member, dotted := strings.Cut(reference, "."); dotted {
		for _, binding := range owner.Imports {
			// A namespace or default import of a package qualifies its
			// members (ns.Type, React.Component); a named import nests them.
			if binding.Alias == head && binding.Path == "" {
				if binding.Symbol != "" && binding.Symbol != "default" {
					member = binding.Symbol + "." + member
				}
				return typeScriptExternal(source, binding.Name, member)
			}
		}
	}
	return resolutionResult{Status: Unresolved}
}

// typeScriptExternal names the npm package of specifier ("@scope/name" or
// "name", without a subpath) and, for a type, its symbol within the module.
func typeScriptExternal(source Source, specifier, symbol string) resolutionResult {
	parts := strings.SplitN(specifier, "/", 3)
	name := parts[0]
	if strings.HasPrefix(specifier, "@") && len(parts) > 1 {
		name += "/" + parts[1]
	}
	target := Target{Package: PackageID{Language: langspec.TypeScript.Name, Context: source.Context, Name: name}}
	if symbol != "" {
		target.Type = specifier + "." + symbol
	}
	return resolutionResult{Status: External, Target: target, Exhaustive: true}
}

func (i *resolverIndex) isAlias(target Target) bool {
	_, alias := i.aliases[target]
	return alias
}
