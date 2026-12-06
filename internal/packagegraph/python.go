package packagegraph

import (
	"slices"
	"strings"

	"github.com/Mino829/umlgen/internal/language/langspec"
	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/relations"
)

// Python packages are modules: Package.Name is the dotted module name bound
// from the file's location, so a type's index key is module.Class.

// resolvePythonImport binds an import to the longest analyzed module prefix of
// its name: "from pkg.mod import Name" depends on pkg.mod, and an imported
// submodule on itself. A name outside every analyzed module and namespace is
// an external top-level package such as os or requests.
func (i *resolverIndex) resolvePythonImport(source Source, imported model.Import) resolutionResult {
	name := imported.Name
	if name == "" || strings.HasPrefix(name, ".") {
		// A relative import beyond the top-level package names nothing.
		return resolutionResult{Status: Unresolved, Exhaustive: true}
	}
	for candidate := name; candidate != ""; candidate = pythonParent(candidate) {
		if result, ok := i.pythonModule(source, candidate); ok {
			return result
		}
	}
	if i.pythonNamespaceAnalyzed(name) {
		return resolutionResult{Status: Unresolved, Exhaustive: true}
	}
	return pythonExternal(source, name, "")
}

func (i *resolverIndex) pythonModule(source Source, name string) (resolutionResult, bool) {
	packages := i.packages[qualifiedName{Language: langspec.Python.Name, Name: name}]
	if len(packages) == 0 {
		return resolutionResult{}, false
	}
	for _, id := range packages {
		if id.Context == source.Context {
			return resolutionResult{Status: Resolved, Target: Target{Package: id}, Exhaustive: true}, true
		}
	}
	targets := make([]Target, len(packages))
	for n, id := range packages {
		targets[n] = Target{Package: id}
	}
	return resolveTargets(targets), true
}

// pythonClassifyBases moves a class's base that binds to an analysed Protocol
// to Implements, as python.Finalize does for class diagrams.
func (i *resolverIndex) pythonClassifyBases(source Source, types []model.Type) []model.Type {
	return i.classifyBases(types, func(typ model.Type) bool {
		return typ.Kind != model.Interface
	}, func(typ model.Type, name string) resolutionResult {
		return i.resolvePythonType(source, typ, relations.LookupName(langspec.Python, name), true)
	})
}

// resolvePythonType follows the class-diagram name binding: a fully qualified
// name, then the enclosing classes, the names bound by imports, the importing
// module and finally its wildcard imports. The imports are owner's, which
// python.Link binds through re-exports. A type alias binds as itself: it is
// no diagram node, but its module is a dependency.
func (i *resolverIndex) resolvePythonType(source Source, owner model.Type, reference string, base bool) resolutionResult {
	module := packageID(source).Name
	if strings.Contains(reference, ".") {
		if result, ok := i.pythonDeclaration(source, reference); ok {
			return result
		}
	}
	scope := owner.Enclosing
	if !base {
		scope = append(slices.Clip(scope), owner.Name)
	}
	for depth := len(scope); depth > 0; depth-- {
		if result, ok := i.pythonDeclaration(source, module+"."+strings.Join(scope[:depth], ".")+"."+reference); ok {
			return result
		}
	}
	head, rest, dotted := strings.Cut(reference, ".")
	for _, imported := range owner.Imports {
		if imported.Wildcard || imported.Name == "" || strings.HasPrefix(imported.Name, ".") {
			continue
		}
		var candidate string
		switch {
		case imported.Alias != "":
			if imported.Alias != head {
				continue
			}
			candidate = imported.Name
			if dotted {
				candidate += "." + rest
			}
		case imported.Name == head || strings.HasSuffix(imported.Name, "."+head):
			// from pkg import Name binds its last segment.
			candidate = imported.Name
			if dotted {
				candidate += "." + rest
			}
		case dotted && strings.HasPrefix(imported.Name, head+"."):
			// import pkg.mod binds pkg; the reference spells the full name.
			candidate = reference
		default:
			continue
		}
		if result, ok := i.pythonDeclaration(source, candidate); ok {
			return result
		}
		if i.pythonNamespaceAnalyzed(candidate) {
			// A missing declaration in an analyzed module may be re-exported
			// from another module; its binding is unknown, not external.
			return resolutionResult{Status: Unresolved}
		}
		return pythonExternal(source, candidate, candidate)
	}
	if result, ok := i.pythonDeclaration(source, module+"."+reference); ok {
		return result
	}
	exhaustive := true
	for _, imported := range owner.Imports {
		if !imported.Wildcard {
			continue
		}
		if candidate := imported.WildcardTarget(reference); candidate != "" {
			if result, ok := i.pythonDeclaration(source, candidate); ok {
				return result
			}
			if imported.PythonStar != nil && !i.pythonNamespaceAnalyzed(candidate) {
				return pythonExternal(source, candidate, candidate)
			}
		}
		if i.pythonNamespaceAnalyzed(imported.Name) {
			exhaustive = false
		}
	}
	return resolutionResult{Status: Unresolved, Exhaustive: exhaustive && !(dotted && i.pythonNamespaceAnalyzed(reference))}
}

// pythonDeclaration resolves the analysed class or type alias of a qualified
// name.
func (i *resolverIndex) pythonDeclaration(source Source, name string) (resolutionResult, bool) {
	if targets := i.pythonTypes(source, name); len(targets) != 0 {
		return resolveTargets(targets), true
	}
	var aliases []Target
	for _, id := range i.packages[qualifiedName{Language: langspec.Python.Name, Name: pythonParent(name)}] {
		if alias := (Target{Package: id, Type: name}); i.isAlias(alias) {
			if id.Context == source.Context {
				return resolutionResult{Status: Resolved, Target: alias, Exhaustive: true}, true
			}
			aliases = append(aliases, alias)
		}
	}
	if len(aliases) == 0 {
		return resolutionResult{}, false
	}
	return resolveTargets(aliases), true
}

// pythonTypes prefers declarations from the importing source root.
func (i *resolverIndex) pythonTypes(source Source, name string) []Target {
	if local := i.localTypes(source, name); len(local) != 0 {
		return local
	}
	return i.types[qualifiedName{Language: langspec.Python.Name, Name: name}]
}

// pythonNamespaceAnalyzed reports whether name or one of its prefixes is an
// analyzed module or a directory of analyzed modules (a namespace package).
func (i *resolverIndex) pythonNamespaceAnalyzed(name string) bool {
	if i.pythonNamespaces == nil {
		i.pythonNamespaces = make(map[string]bool)
		for key := range i.packages {
			if key.Language != langspec.Python.Name {
				continue
			}
			for prefix := key.Name; prefix != ""; prefix = pythonParent(prefix) {
				i.pythonNamespaces[prefix] = true
			}
		}
	}
	for prefix := name; prefix != ""; prefix = pythonParent(prefix) {
		if i.pythonNamespaces[prefix] {
			return true
		}
	}
	return false
}

// pythonExternal names an unanalyzed dependency by its top-level package,
// the unit a project installs.
func pythonExternal(source Source, name, typ string) resolutionResult {
	top, _, _ := strings.Cut(name, ".")
	return resolutionResult{Status: External, Target: Target{
		Package: PackageID{Language: langspec.Python.Name, Context: source.Context, Name: top}, Type: typ,
	}, Exhaustive: true}
}

func pythonParent(name string) string {
	if dot := strings.LastIndexByte(name, '.'); dot >= 0 {
		return name[:dot]
	}
	return ""
}
