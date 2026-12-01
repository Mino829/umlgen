package packagegraph

import (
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

// resolveTypeScriptType uses the bindings Link stored in owner.Imports, then
// the declarations of owner's own file. A reference without either may be an
// ambient (global) declaration, so it is unresolved but not exhaustive.
func (i *resolverIndex) resolveTypeScriptType(source Source, owner model.Type, reference string) resolutionResult {
	for _, binding := range owner.Imports {
		if binding.Alias != reference {
			continue
		}
		if binding.Path == "" {
			return typeScriptExternal(source, binding.Name, binding.Symbol)
		}
		return resolveTargets(i.types[qualifiedName{Language: langspec.TypeScript.Name, Name: binding.Name}])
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
	if owner.Module != "" {
		for depth := len(owner.Enclosing); depth >= 0; depth-- {
			parts := append([]string{owner.Module}, owner.Enclosing[:depth]...)
			if targets := i.localTypes(source, strings.Join(append(parts, reference), ".")); len(targets) != 0 {
				return resolveTargets(targets)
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
