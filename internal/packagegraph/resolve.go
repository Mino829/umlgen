package packagegraph

import (
	"cmp"
	"slices"
	"strings"

	"github.com/Mino829/umlgen/internal/language/langspec"
	"github.com/Mino829/umlgen/internal/model"
)

type qualifiedName struct {
	Language string
	Name     string
}

type resolverIndex struct {
	types map[qualifiedName][]Target
	// fileTypes holds the file-local types (Type.FileLocal), which types
	// never holds, by declaring source file; see csharpTypes.
	fileTypes    map[fileType][]Target
	packages     map[qualifiedName][]PackageID
	packageNames map[PackageID][]string
	aliases      map[Target]struct{}
	// javaInherits memoizes javaSupertypesMayBeAnalyzed per declaration.
	javaInherits map[javaScope]bool
	// declarations holds the declarations of each type of a language with
	// InheritsMemberTypes, whose inherited member types javaInheritedMember
	// looks up; javaSupertypes memoizes their resolved supertypes, and a
	// declaration whose supertypes are being resolved maps to nil.
	declarations   map[Target][]declaration
	javaSupertypes map[javaScope][]Target
	// kinds holds the kind of each declaration, for languages whose possible
	// base classes are classified once resolved (prepareTypes).
	kinds map[Target]model.TypeKind
	// namespacePrefixes indexes, for Namespaces languages only, every proper
	// prefix of an analysed namespace.
	namespacePrefixes map[string]bool
	// files indexes file-scoped (TypeScript) sources by path for imports.
	files map[string]*model.SourceUnit
	// filePackages holds the package of each indexed file.
	filePackages map[*model.SourceUnit]PackageID
	// pythonNamespaces memoizes the analyzed Python module name prefixes.
	pythonNamespaces map[string]bool
}

// fileType identifies a file-local type by its source file and qualified
// name.
type fileType struct {
	Path, Name string
}

// declaration is one declaration of a type, with the source declaring it.
type declaration struct {
	source Source
	typ    model.Type
}

type javaScope struct {
	unit *model.SourceUnit
	name string
}

// Exhaustive follows Diagnostic.Exhaustive. Found targets are exhaustive unless
// a resolver knows a binding that may still hide an analyzed declaration.
type resolutionResult struct {
	Status     Resolution
	Target     Target
	Candidates []Target
	Exhaustive bool
}

// languageResolver resolves one language's imports and declared type
// references. A language without an entry cannot build a package graph.
type languageResolver struct {
	resolveImport func(*resolverIndex, Source, model.Import) resolutionResult
	resolveType   func(index *resolverIndex, source Source, owner model.Type, reference string, inferred, pythonBase bool) resolutionResult
	// prepareTypes, when set, returns a source's types as relations should
	// see them; it must not modify the source unit.
	prepareTypes func(*resolverIndex, Source, []model.Type) []model.Type
	// importReferences, when set, resolves the type names an import names
	// besides its target, such as the type arguments of a C# using alias to
	// a closed generic type; each is a dependency with the import as evidence.
	importReferences func(*resolverIndex, Source, model.Import) []importReference
	// expandAlias, when set, spells a declared type reference with the alias
	// at its head replaced by the alias target (relations.AnalyzeWithResolver).
	expandAlias func(*resolverIndex, model.Type, string) (string, bool)
}

// importReference is a type name an import names besides its target.
type importReference struct {
	name   string
	result resolutionResult
}

var resolvers = map[string]languageResolver{
	langspec.Java.Name: {
		resolveImport: (*resolverIndex).resolveJavaImport,
		resolveType: func(index *resolverIndex, source Source, owner model.Type, reference string, _, _ bool) resolutionResult {
			return index.resolveJavaType(source, owner, reference)
		},
	},
	// Kotlin packages and imports follow Java's rules; `import a.B as C` is
	// handled by the shared resolver and default imports by ImplicitImports.
	langspec.Kotlin.Name: {
		resolveImport: (*resolverIndex).resolveKotlinImport,
		resolveType: func(index *resolverIndex, source Source, owner model.Type, reference string, _, _ bool) resolutionResult {
			return index.resolveJavaType(source, owner, reference)
		},
		prepareTypes: (*resolverIndex).kotlinClassifySupertypes,
	},
	langspec.Go.Name: {
		resolveImport: (*resolverIndex).resolveGoImport,
		resolveType: func(index *resolverIndex, source Source, _ model.Type, reference string, inferred, _ bool) resolutionResult {
			return index.resolveGoType(source, reference, inferred)
		},
	},
	langspec.CSharp.Name: {
		resolveImport: (*resolverIndex).resolveCSharpImport,
		resolveType: func(index *resolverIndex, source Source, owner model.Type, reference string, _, _ bool) resolutionResult {
			return index.resolveCSharpType(source, owner, reference)
		},
		prepareTypes:     (*resolverIndex).csharpClassifyBases,
		importReferences: (*resolverIndex).resolveCSharpAliasArguments,
		expandAlias:      (*resolverIndex).expandCSharpAlias,
	},
	langspec.TypeScript.Name: {
		resolveImport: (*resolverIndex).resolveTypeScriptImport,
		resolveType: func(index *resolverIndex, source Source, owner model.Type, reference string, _, _ bool) resolutionResult {
			return index.resolveTypeScriptType(source, owner, reference)
		},
	},
	langspec.Python.Name: {
		resolveImport: (*resolverIndex).resolvePythonImport,
		resolveType: func(index *resolverIndex, source Source, owner model.Type, reference string, _, base bool) resolutionResult {
			return index.resolvePythonType(source, owner, reference, base)
		},
		prepareTypes: (*resolverIndex).pythonClassifyBases,
	},
}

func packageID(source Source) PackageID {
	name := source.Unit.Package.Name
	if language := langspec.ByName(source.Unit.Language); language != nil && language.ModulePackages() {
		name = source.Unit.PackagePath
	}
	return PackageID{Language: source.packageLanguage(), Context: source.Context, Name: name}
}

func newResolverIndex(sources []Source) *resolverIndex {
	index := &resolverIndex{
		types: make(map[qualifiedName][]Target), packages: make(map[qualifiedName][]PackageID),
		packageNames: make(map[PackageID][]string),
	}
	// Record every declaration's kind when some source's supertypes are
	// classified, so a Kotlin supertype can bind to a Java interface.
	classifies := slices.ContainsFunc(sources, func(source Source) bool {
		return resolvers[source.Unit.Language].prepareTypes != nil
	})
	for _, source := range sources {
		if !hasPackage(source.Unit) {
			continue
		}
		id := packageID(source)
		spec := langspec.ByName(source.Unit.Language)
		namespaces := spec != nil && spec.Namespaces
		if namespaces {
			if index.namespacePrefixes == nil {
				index.namespacePrefixes = make(map[string]bool)
			}
			for prefix := id.Name; strings.Contains(prefix, "."); {
				prefix = prefix[:strings.LastIndexByte(prefix, '.')]
				index.namespacePrefixes[prefix] = true
			}
		}
		if spec != nil && spec.FileScopedNames {
			if index.files == nil {
				index.files = make(map[string]*model.SourceUnit)
				index.filePackages = make(map[*model.SourceUnit]PackageID)
			}
			index.files[source.Unit.Path] = source.Unit
			index.filePackages[source.Unit] = id
		}
		key := qualifiedName{Language: id.Language, Name: id.Name}
		if !slices.Contains(index.packages[key], id) {
			index.packages[key] = append(index.packages[key], id)
		}
		if !slices.Contains(index.packageNames[id], source.Unit.Package.Name) {
			index.packageNames[id] = append(index.packageNames[id], source.Unit.Package.Name)
		}
		for _, typ := range source.Unit.Types {
			if typ.Kind == model.Alias {
				if index.aliases == nil {
					index.aliases = make(map[Target]struct{})
				}
				typ.Package = id.Name
				index.aliases[Target{Package: id, Type: typ.QualifiedName()}] = struct{}{}
				continue
			}
			if typ.ReceiverOnly {
				continue
			}
			typ.Package = id.Name
			key := qualifiedName{Language: id.Language, Name: typ.QualifiedName()}
			target := Target{Package: id, Type: key.Name}
			if typ.FileLocal {
				if index.fileTypes == nil {
					index.fileTypes = make(map[fileType][]Target)
				}
				index.fileTypes[fileType{Path: source.Unit.Path, Name: key.Name}] = []Target{target}
			} else if !slices.Contains(index.types[key], target) {
				index.types[key] = append(index.types[key], target)
			}
			if spec != nil && spec.InheritsMemberTypes {
				if index.declarations == nil {
					index.declarations = make(map[Target][]declaration)
				}
				index.declarations[target] = append(index.declarations[target], declaration{source: source, typ: typ})
			}
			if classifies {
				if index.kinds == nil {
					index.kinds = make(map[Target]model.TypeKind)
				}
				index.kinds[target] = typ.Kind
			}
		}
	}
	return index
}

func hasPackage(unit *model.SourceUnit) bool {
	modular := false
	for _, diagnostic := range unit.Diagnostics {
		switch diagnostic.Code {
		case "syntax-error":
			return false
		case "unsupported-module-declaration":
			modular = true
		}
	}
	// A modular compilation unit declares no package or type. Retain those a
	// malformed unit declares beside its module rather than hide them.
	if modular {
		return unit.Package.Name != "" || len(unit.Types) != 0
	}
	// A C# file without a namespace declaration, type or using directive of
	// its own, such as one holding only global using directives or assembly
	// attributes, declares nothing in the global namespace.
	if spec := langspec.ByName(unit.Language); spec != nil && spec.Namespaces {
		return unit.Package.Name != "" || len(unit.Types) != 0 || slices.ContainsFunc(unit.Imports, func(imported model.Import) bool { return !imported.Global })
	}
	return true
}

func (i *resolverIndex) localTypes(source Source, name string) []Target {
	var targets []Target
	for _, target := range i.types[qualifiedName{Language: source.packageLanguage(), Name: name}] {
		if target.Package.Context == source.Context {
			targets = append(targets, target)
		}
	}
	return targets
}

func (i *resolverIndex) projectsType(source Source, typ model.Type) bool {
	if typ.Kind == model.Alias {
		return false
	}
	if !typ.ReceiverOnly {
		return true
	}
	id := packageID(source)
	typ.Package = id.Name
	_, alias := i.aliases[Target{Package: id, Type: typ.QualifiedName()}]
	return !alias
}

// classifyBases moves each possible base class of the types accept selects
// to Implements when resolve binds it to an analysed interface, as the
// language's Finalize does for class diagrams. Source units stay unmodified.
func (i *resolverIndex) classifyBases(types []model.Type, accept func(model.Type) bool, resolve func(model.Type, string) resolutionResult) []model.Type {
	copied := false
	for n, typ := range types {
		if len(typ.Extends) == 0 || !accept(typ) {
			continue
		}
		var extends, implemented []model.TypeReference
		for _, reference := range typ.Extends {
			if result := resolve(typ, reference.Name); result.Status == Resolved && i.kinds[result.Target] == model.Interface {
				implemented = append(implemented, reference)
			} else {
				extends = append(extends, reference)
			}
		}
		if len(implemented) == 0 {
			continue
		}
		if !copied {
			types, copied = slices.Clone(types), true
		}
		types[n].Extends = extends
		types[n].Implements = append(slices.Clip(typ.Implements), implemented...)
	}
	return types
}

// resolveTargets retains all distinct candidates rather than choosing map or
// input order. A singleton is resolved; no target means genuinely unresolved.
func resolveTargets(targets []Target) resolutionResult {
	if len(targets) == 0 {
		return resolutionResult{Status: Unresolved}
	}
	if len(targets) == 1 {
		return resolutionResult{Status: Resolved, Target: targets[0], Exhaustive: true}
	}
	unique := make(map[Target]struct{}, len(targets))
	for _, target := range targets {
		unique[target] = struct{}{}
	}
	if len(unique) == 1 {
		return resolutionResult{Status: Resolved, Target: targets[0], Exhaustive: true}
	}
	candidates := make([]Target, 0, len(unique))
	for target := range unique {
		candidates = append(candidates, target)
	}
	slices.SortFunc(candidates, compareTarget)
	return resolutionResult{Status: Ambiguous, Candidates: candidates, Exhaustive: true}
}

func comparePackageID(a, b PackageID) int {
	if order := cmp.Compare(a.Language, b.Language); order != 0 {
		return order
	}
	if order := cmp.Compare(a.Context, b.Context); order != 0 {
		return order
	}
	return cmp.Compare(a.Name, b.Name)
}

func compareTarget(a, b Target) int {
	if order := comparePackageID(a.Package, b.Package); order != 0 {
		return order
	}
	return cmp.Compare(a.Type, b.Type)
}
