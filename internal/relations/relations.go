package relations

import (
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Mino829/umlgen/internal/language/langspec"
	"github.com/Mino829/umlgen/internal/model"
)

type Kind string

const (
	Inheritance    Kind = "inheritance"
	Implementation Kind = "implementation"
	Field          Kind = "field"
	Parameter      Kind = "parameter"
	Return         Kind = "return"
	// SupertypeArgument is a dependency on an analysed type named in the type
	// arguments of a supertype, such as Cmd in IHandler<Cmd>. Its label is
	// the supertype's name.
	SupertypeArgument Kind = "supertype-argument"
)

// IsParent reports whether this reference appears in a type's parent list.
func (k Kind) IsParent() bool {
	return k == Inheritance || k == Implementation || k == SupertypeArgument
}

type Relation struct {
	From         string
	To           string
	Kind         Kind
	Label        string
	Multiplicity string
	Evidence     []Evidence
}

// Evidence identifies a declaration responsible for a resolved relationship.
type Evidence struct {
	Member      string
	Type        string
	Source      string
	Line        int
	Inferred    bool
	Language    string
	OwnerKind   model.TypeKind
	Initializer *model.PropertyCall
}

type ReferenceStatus string

const (
	StatusUnresolved     ReferenceStatus = "unresolved"
	StatusOutsideDiagram ReferenceStatus = "outside-diagram"
	// StatusTypeAlias marks a reference to a type alias declared in the
	// analysed sources whose target is no class declaration: a TypeScript
	// union, object or primitive type, any Go alias (Go aliases are not
	// expanded), or a Python alias of no class name, TypeVar or NewType.
	// Aliases are not diagram nodes.
	StatusTypeAlias ReferenceStatus = "type-alias"
)

type ReferenceDiagnostic struct {
	From      string
	Kind      Kind
	Reference string
	Target    string
	Evidence  Evidence
	Status    ReferenceStatus

	lookupName string
}

// LookupName returns the resolver key, which can include generic arity even
// when Reference contains only the displayed name.
func (d ReferenceDiagnostic) LookupName() string {
	if d.lookupName != "" {
		return d.lookupName
	}
	return d.Reference
}

// Input separates the selected class declarations from the complete parsed
// context. Known is used only to classify references outside the selection;
// it must not introduce edges or change the existing class resolution policy.
type Input struct {
	Types []model.Type
	Known []model.Type
}

// Analysis is the class projection shared by focus, PlantUML and explanations.
// Project and Relations describe the visible graph; diagnostics and captured
// references are populated only when details are requested.
type Analysis struct {
	Project     model.Project
	Relations   []Relation
	Diagnostics []ReferenceDiagnostic
	references  []ReferenceDiagnostic
}

type Index struct {
	types     []model.Type
	qualified map[string]int
	// fileLocal maps the qualified name of each file-local declaration
	// (Type.FileLocal) to its position by declaring source file; qualified
	// never holds one.
	fileLocal map[string]map[string]int
	aliases   map[string]bool
	// packageNames maps analysed Go import paths to their declared names.
	packageNames map[string][]string
	// declared names a type resolved as a plain declaration even when a
	// namesake in types is an alias; see Declaring.
	declared string
	// supertypes memoizes the resolved supertypes of each type for languages
	// with InheritsMemberTypes; views from Declaring share it.
	supertypes *supertypeCache
}

// supertypeCache holds each type's resolved supertypes by qualified name.
// pending marks types whose supertypes are being resolved, where resolution
// through a cyclic hierarchy or nesting of invalid code ends.
type supertypeCache struct {
	resolved map[string][]string
	pending  map[string]bool
}

func NewIndex(types []model.Type) *Index {
	index := &Index{
		types:      types,
		qualified:  make(map[string]int, len(types)),
		supertypes: &supertypeCache{},
	}
	for _, t := range types {
		if t.PackageName != "" && !slices.Contains(index.packageNames[t.Package], t.PackageName) {
			if index.packageNames == nil {
				index.packageNames = make(map[string][]string)
			}
			index.packageNames[t.Package] = append(index.packageNames[t.Package], t.PackageName)
		}
		if t.Kind == model.Alias {
			if index.aliases == nil {
				index.aliases = make(map[string]bool)
			}
			index.aliases[t.QualifiedName()] = true
		}
	}
	for i, t := range types {
		name := t.QualifiedName()
		if index.aliases[name] {
			continue
		}
		if t.FileLocal {
			if index.fileLocal == nil {
				index.fileLocal = make(map[string]map[string]int)
			}
			if index.fileLocal[name] == nil {
				index.fileLocal[name] = make(map[string]int)
			}
			index.fileLocal[name][t.Source] = i
			continue
		}
		index.qualified[name] = i
	}
	return index
}

// Declaring returns a view of the index in which owner's qualified name
// resolves as owner itself, as if owner were its only declaration. It shares
// the underlying index, so namesake copies can be analyzed without rebuilding.
func (i *Index) Declaring(owner model.Type) *Index {
	view := *i
	view.declared = owner.QualifiedName()
	return &view
}

func (i *Index) Resolve(owner model.Type, reference string, kind Kind) (string, bool) {
	return i.resolve(owner, reference, kind, i.has)
}

// resolve binds reference by the rules of owner's language to a qualified
// name that has reports as declared.
func (i *Index) resolve(owner model.Type, reference string, kind Kind, has func(string) bool) (string, bool) {
	language := langspec.ForExtension(owner.Source)
	if name := bare(Base(reference)); name == "" || language.IsBuiltinType(name) || isTypeParameter(owner, name) {
		return "", false
	}
	reference = LookupName(language, reference)
	if language != nil && language.Namespaces {
		if names := NamespaceLookup(owner, reference, i.visible(owner)); len(names) == 1 {
			return names[0], true
		}
		return "", false
	}
	if language != nil && language.FileScopedNames {
		return fileScoped(owner, reference, has)
	}
	// A dotless exact match is a default-package type, visible only from the
	// default package and resolved there with same-package precedence below.
	if strings.Contains(reference, ".") && has(reference) {
		return reference, true
	}

	// Member types of the owner and its enclosing types (innermost first)
	// shadow imports and same-package types; in a language that inherits
	// member types, each level also sees those of its supertypes, except the
	// owner's own in its header, where its supertypes are being named.
	scope := owner.Enclosing
	// Python evaluates bases before it enters the new class's body.
	if language != langspec.Python || !kind.IsParent() {
		scope = append(slices.Clip(scope), owner.Name)
	}
	inherits := language != nil && language.InheritsMemberTypes
	for depth := len(scope); depth > 0; depth-- {
		parts := []string{}
		if owner.Package != "" {
			parts = append(parts, owner.Package)
		}
		parts = append(parts, scope[:depth]...)
		enclosing := strings.Join(parts, ".")
		if candidate := enclosing + "." + reference; has(candidate) {
			return candidate, true
		}
		if inherits && (depth < len(scope) || !kind.IsParent()) {
			if candidate, ok := i.inheritedMember(enclosing, reference, has, nil); ok {
				return candidate, true
			}
		}
	}

	for _, imported := range owner.Imports {
		if imported.Static || imported.Wildcard {
			continue
		}
		if imported.Alias == "." {
			if candidate := imported.Name + "." + reference; has(candidate) {
				return candidate, true
			}
			continue
		}
		if imported.Alias == "_" {
			continue
		}
		if qualifier, name, ok := strings.Cut(reference, "."); ok && i.qualifies(imported, qualifier) {
			if candidate := imported.Name + "." + name; has(candidate) {
				return candidate, true
			}
		}
		// A single-type import whose simple name matches the reference's first
		// element determines it; when the import target is not indexed the
		// reference is external, not a same-package or wildcard type.
		head, _, dotted := strings.Cut(reference, ".")
		bound := imported.Name == head || strings.HasSuffix(imported.Name, "."+head)
		if renamesDeclaration(owner, imported) {
			// Kotlin's `import a.B as C` and Python's `from a import B as C`
			// bind only C to a.B.
			bound = imported.Alias == head
		}
		if bound {
			if !dotted && has(imported.Name) {
				return imported.Name, true
			}
			if !has(imported.Name) {
				return "", false
			}
		}
	}
	// Same-package types shadow wildcard imports; the default package's types
	// are indexed by their simple names.
	candidate := reference
	if owner.Package != "" {
		candidate = owner.Package + "." + reference
	}
	if has(candidate) {
		return candidate, true
	}
	for _, imported := range owner.Imports {
		if imported.Static || !imported.Wildcard {
			continue
		}
		if candidate := imported.WildcardTarget(reference); candidate != "" && has(candidate) {
			return candidate, true
		}
	}
	return "", false
}

// inheritedMember finds reference among the member types that the supertypes
// of the analysed type named typeName declare or inherit, superclass and
// interfaces in declaration order, where has names a member (see resolve).
// Compiling code cannot inherit two distinct member types of one name and
// use it, so the first match is the binding. visited guards against cyclic
// hierarchies.
func (i *Index) inheritedMember(typeName, reference string, has func(string) bool, visited map[string]bool) (string, bool) {
	for _, supertype := range i.resolvedSupertypes(typeName) {
		if visited[supertype] {
			continue
		}
		if candidate := supertype + "." + reference; has(candidate) {
			return candidate, true
		}
		if visited == nil {
			visited = map[string]bool{typeName: true}
		}
		visited[supertype] = true
		if candidate, ok := i.inheritedMember(supertype, reference, has, visited); ok {
			return candidate, true
		}
	}
	return "", false
}

// DirectSupertypes returns the resolved parents of a type. Do not modify the slice.
func (i *Index) DirectSupertypes(typeName string) []string {
	return i.resolvedSupertypes(typeName)
}

// resolvedSupertypes resolves the parents of the analysed type typeName from
// its header, once per index.
func (i *Index) resolvedSupertypes(typeName string) []string {
	if resolved, ok := i.supertypes.resolved[typeName]; ok || i.supertypes.pending[typeName] {
		return resolved
	}
	position, ok := i.qualified[typeName]
	if !ok {
		return nil
	}
	t := i.types[position]
	if i.supertypes.resolved == nil {
		i.supertypes.resolved, i.supertypes.pending = make(map[string][]string), make(map[string]bool)
	}
	i.supertypes.pending[typeName] = true
	var resolved []string
	for _, parents := range []struct {
		refs []model.TypeReference
		kind Kind
	}{{t.Extends, Inheritance}, {t.Implements, Implementation}} {
		for _, parent := range parents.refs {
			if target, ok := i.Resolve(t, parent.Name, parents.kind); ok && target != typeName && !slices.Contains(resolved, target) {
				resolved = append(resolved, target)
			}
		}
	}
	delete(i.supertypes.pending, typeName)
	i.supertypes.resolved[typeName] = resolved
	return resolved
}

// Alias returns the type alias that reference names, found as Resolve finds
// declarations: by a TypeScript file's scope or a Go package and its imports.
// Aliases are no diagram nodes, so Resolve never returns them. C# using
// aliases are expanded instead (ExpandAlias).
func (i *Index) Alias(owner model.Type, reference string, kind Kind) (string, bool) {
	language := langspec.ForExtension(owner.Source)
	if i == nil || i.aliases == nil || language == nil || language.Namespaces {
		return "", false
	}
	return i.resolve(owner, reference, kind, func(name string) bool { return i.aliases[name] })
}

// fileScoped looks reference up among the names visible only in owner's file
// in a language with FileScopedNames (TypeScript), from owner's innermost
// enclosing namespace out to the file's top level, where known names a
// declaration. At each level a declaration wins over a linked binding (see
// typescript.Link): a plain type alias or enum member declared there, or at
// the top level an import or a namespace member. Same-directory declarations
// are never visible without an import.
func fileScoped(owner model.Type, reference string, known func(string) bool) (string, bool) {
	for depth := len(owner.Enclosing); depth >= 0; depth-- {
		name := strings.Join(append(slices.Clone(owner.Enclosing[:depth]), reference), ".")
		if owner.Module != "" {
			if candidate := owner.Module + "." + name; known(candidate) {
				return candidate, true
			}
		}
		for _, binding := range owner.Imports {
			if binding.Alias == name {
				if binding.Path != "" && known(binding.Name) {
					return binding.Name, true
				}
				return "", false
			}
		}
	}
	return "", false
}

// qualifies reports whether qualifier names imported in a selector. An analysed
// Go package is named by its package clause, which may differ from the import
// path's last element (example.com/m/v2 declares m, .../go-client client).
// Other imports fall back to that last element.
func (i *Index) qualifies(imported model.Import, qualifier string) bool {
	if imported.Alias != "" {
		return imported.Alias == qualifier
	}
	if names, ok := i.packageNames[imported.Name]; ok {
		return slices.Contains(names, qualifier)
	}
	name := imported.Name
	if slash := strings.LastIndex(name, "/"); slash >= 0 {
		name = name[slash+1:]
	} else if dot := strings.LastIndex(name, "."); dot >= 0 {
		name = name[dot+1:]
	}
	return name == qualifier
}

// renamesDeclaration reports whether imported's alias renames the imported
// declaration (Kotlin) rather than naming an imported package (Go).
func renamesDeclaration(owner model.Type, imported model.Import) bool {
	if imported.Alias == "" {
		return false
	}
	language := langspec.ForExtension(owner.Source)
	return language != nil && !language.ModulePackages()
}

// isTypeParameter reports whether reference names one of owner's type
// parameters, including the components P.args and P.kwargs of a Python
// ParamSpec P.
func isTypeParameter(owner model.Type, reference string) bool {
	if head, member, ok := strings.Cut(reference, "."); ok && (member == "args" || member == "kwargs") {
		reference = head
	}
	return slices.Contains(owner.TypeParameterNames, reference)
}

func (i *Index) has(name string) bool {
	if name == i.declared {
		return true
	}
	_, ok := i.qualified[name]
	return ok
}

// visible returns whether a qualified name is a declaration that references
// written in owner's source file can denote: one that is not file-local, or
// a file-local one of that file.
func (i *Index) visible(owner model.Type) func(string) bool {
	if i.fileLocal == nil {
		return i.has
	}
	return func(name string) bool {
		_, local := i.fileLocal[name][owner.Source]
		return local || i.has(name)
	}
}

// Type returns the declaration of a qualified name that is not file-local.
func (i *Index) Type(name string) (model.Type, bool) {
	position, ok := i.qualified[name]
	if !ok {
		return model.Type{}, false
	}
	return i.types[position], true
}

// TypeFrom returns the declaration of a qualified name that a reference
// written in owner's source file denotes: a file-local declaration of that
// file shadows any other.
func (i *Index) TypeFrom(owner model.Type, name string) (model.Type, bool) {
	if position, ok := i.fileLocal[name][owner.Source]; ok {
		return i.types[position], true
	}
	return i.Type(name)
}

// collection reports whether reference, written in owner, names an analysed
// type that derives from a collection type, such as
// ObservableCollectionEx<T> : ObservableCollection<T>. A declaration's
// supertypes are judged by the language of its own source file. Supertypes are
// followed through analysed declarations only; seen memoizes declarations
// and stops cycles.
func (i *Index) collection(owner model.Type, reference string, seen map[string]bool) bool {
	name, ok := i.Resolve(owner, reference, Field)
	if !ok {
		return false
	}
	if result, done := seen[name]; done {
		return result
	}
	seen[name] = false
	declaration, ok := i.TypeFrom(owner, name)
	if !ok {
		return false
	}
	language := langspec.ForExtension(declaration.Source)
	for _, parent := range slices.Concat(declaration.Extends, declaration.Implements) {
		base := bare(LookupName(language, parent.Name))
		if dot := strings.LastIndex(base, "."); dot >= 0 {
			base = base[dot+1:]
		}
		if language.IsCollectionType(base) || i.collection(declaration, parent.Name, seen) {
			seen[name] = true
			return true
		}
	}
	return false
}

// Denoted returns the declarations among candidates, which all share the
// qualified name a reference written in source file resolved to, that the
// reference denotes; scope gives a candidate's source file and whether it is
// file-local. Relations name their endpoints by qualified name only. A
// file-local declaration is denoted only from its own file, where it shadows
// the declarations that are not file-local. Without a file-local candidate
// every candidate is denoted, as a shared name cannot tell its copies apart,
// and candidates is returned as is.
func Denoted[T any](source string, candidates []T, scope func(T) (string, bool)) []T {
	fileLocal, shadowed := false, false
	for _, candidate := range candidates {
		if file, local := scope(candidate); local {
			fileLocal = true
			shadowed = shadowed || file == source
		}
	}
	if !fileLocal {
		return candidates
	}
	var denoted []T
	for _, candidate := range candidates {
		if file, local := scope(candidate); local && file == source || !local && !shadowed {
			denoted = append(denoted, candidate)
		}
	}
	return denoted
}

// ExpandAlias spells reference with a C# using alias at its head replaced by
// the alias target; see ExpandUsingAlias. Other languages expand nothing.
func (i *Index) ExpandAlias(owner model.Type, reference string) (string, bool) {
	if language := langspec.ForExtension(owner.Source); language == nil || !language.Namespaces {
		return "", false
	}
	return ExpandUsingAlias(owner, reference, i.visible(owner))
}

// Analyze builds the selected graph once. Details adds declaration evidence and
// reference diagnostics without changing its edges. Input slices are read-only.
func Analyze(input Input, details bool) Analysis {
	return build(input.Types, input.Known, details, nil, nil, details)
}

// AnalyzeWithResolver reuses declaration relation semantics with a scoped name
// resolver. It receives the reference kind and whether the reference is inferred.
// Inferred parents can use canonical names without capturing file-local selectors.
// expand, when not nil, spells a reference with the alias at its head replaced
// by the alias target, as Index.ExpandAlias does.
func AnalyzeWithResolver(types []model.Type, resolve func(model.Type, string, Kind, bool) (string, bool), expand func(model.Type, string) (string, bool)) Analysis {
	return build(types, nil, true, resolve, expand, false)
}

func build(types, known []model.Type, explain bool, resolve func(model.Type, string, Kind, bool) (string, bool), expand func(model.Type, string) (string, bool), captureReferences bool) Analysis {
	var index *Index
	if resolve == nil {
		index = NewIndex(types)
		resolve = func(owner model.Type, reference string, kind Kind, _ bool) (string, bool) {
			return index.Resolve(owner, reference, kind)
		}
		expand = index.ExpandAlias
	}
	knownResolve := resolve
	// aliases recognises references to type aliases for diagnostics; a
	// scoped resolver (package graphs) reports its own.
	aliases := index
	if explain && known != nil {
		aliases = NewIndex(known)
		knownResolve = func(owner model.Type, reference string, kind Kind, _ bool) (string, bool) {
			return aliases.Resolve(owner, reference, kind)
		}
	}
	var diagnostics []ReferenceDiagnostic
	var references []ReferenceDiagnostic
	capture := func(owner model.Type, language *langspec.Spec, ref, target string, kind Kind, evidence Evidence) {
		if captureReferences {
			lookup := LookupName(language, ref)
			references = append(references, ReferenceDiagnostic{
				From: owner.QualifiedName(), Kind: kind, Reference: bare(lookup), lookupName: lookup,
				Target: target, Evidence: evidence, Status: StatusOutsideDiagram,
			})
		}
	}
	var seenDiagnostics map[ReferenceDiagnostic]bool
	diagnose := func(owner model.Type, language *langspec.Spec, ref string, kind Kind, evidence Evidence) {
		if !explain {
			return
		}
		lookup := LookupName(language, ref)
		name := bare(lookup)
		if name == "" || language.IsBuiltinType(name) || isTypeParameter(owner, name) {
			return
		}
		diagnostic := ReferenceDiagnostic{
			From: owner.QualifiedName(), Kind: kind, Reference: name, lookupName: lookup,
			Evidence: evidence, Status: StatusUnresolved,
		}
		if evidence.Initializer != nil {
			// Callable inference already bound names in the signature's scope.
			// Only report bound targets omitted from the selected diagram.
			if aliases == nil {
				return
			}
			if _, ok := aliases.Type(ref); !ok {
				return
			}
			diagnostic.Target, diagnostic.Status = ref, StatusOutsideDiagram
		} else if target, ok := knownResolve(owner, ref, kind, evidence.Inferred); ok {
			diagnostic.Target = target
			diagnostic.Status = StatusOutsideDiagram
		} else if target, ok := aliases.Alias(owner, ref, kind); ok {
			diagnostic.Target = target
			diagnostic.Status = StatusTypeAlias
		}
		if seenDiagnostics == nil {
			seenDiagnostics = make(map[ReferenceDiagnostic]bool)
		}
		if !seenDiagnostics[diagnostic] {
			diagnostics = append(diagnostics, diagnostic)
			seenDiagnostics[diagnostic] = true
		}
	}
	unique := map[string]Relation{}
	store := func(r Relation, evidence Evidence) {
		key := relationKey(r)
		if explain {
			previous := unique[key]
			r.Evidence = previous.Evidence
			for _, existing := range r.Evidence {
				if existing == evidence {
					return
				}
			}
			r.Evidence = append(r.Evidence, evidence)
		}
		unique[key] = r
	}
	collections := make(map[string]bool)
	// An analysed type deriving from a collection type, such as
	// ObservableCollectionEx<T> : ObservableCollection<T>, holds many of its
	// type arguments; the spelling cannot show that, and the relation to the
	// container itself stays single.
	derivedCollection := func(owner model.Type, text string) bool {
		return aliases != nil && aliases.collection(owner, text, collections)
	}
	// add relates owner to each reference in a declared type. Every reference
	// takes its multiplicity from its own position in the type; forced, when
	// not empty, overrides it. A supertype's references are those in its type
	// arguments and carry no multiplicity; with typeParameters set they may
	// name a type that shadows one of owner's type parameters.
	add := func(owner model.Type, language *langspec.Spec, refText string, kind Kind, label, forced string, typeParameters bool, evidence Evidence) {
		if explain {
			evidence = locateEvidence(owner, evidence)
		}
		if refText == "" {
			refText = evidence.Type
		}
		text := []rune(refText)
		located := scanReferences(language, text, 0, owner.Imports, nil)
		if kind == SupertypeArgument {
			// Only the names inside the type arguments count; the supertype
			// itself, before them, has its own relation.
			start := typeArgumentsStart(text)
			if start < 0 {
				return
			}
			located = slices.DeleteFunc(located, func(ref scanned) bool { return ref.at < start })
		}
		multiplicities := make([]string, len(located))
		switch {
		case kind == SupertypeArgument:
		case forced != "":
			for n := range multiplicities {
				multiplicities[n] = forced
			}
		case refText == evidence.Type:
			painted := referenceMultiplicities(language, text, func(reference string) bool { return derivedCollection(owner, reference) })
			for n, ref := range located {
				multiplicities[n] = painted[ref.at]
			}
		default:
			// The reference text is the declared type as the parser masked or
			// completed it, such as TypeScript's ": Foo[]" for "Foo[] |
			// undefined". References take their position in the reference
			// text; what only the declared type adds (the optional marker)
			// applies to all of them.
			offset := 0
			for offset < len(text) && (unicode.IsSpace(text[offset]) || text[offset] == ':') {
				offset++
			}
			body := text[offset:]
			painted := referenceMultiplicities(language, body, func(reference string) bool { return derivedCollection(owner, reference) })
			_, nullable := nullableUnion(language, evidence.Type)
			for n, ref := range located {
				multiplicities[n] = painted[ref.at-offset]
				if nullable && multiplicities[n] == "1" {
					multiplicities[n] = "0..1"
				}
			}
		}
		if expand != nil && kind != SupertypeArgument {
			// A using alias stands for its target: the target's type arguments
			// are references too, and the alias takes the target's own
			// multiplicity, as Orders does for List<Order>.
			for n, ref := range located {
				expanded, ok := expand(owner, ref.name)
				if !ok {
					continue
				}
				target := []rune(expanded)
				inner := scanReferences(language, target, 0, nil, nil)
				if len(inner) == 0 {
					continue
				}
				painted := referenceMultiplicities(language, target, func(reference string) bool { return derivedCollection(owner, reference) })
				if inner[0].name == LookupName(language, expanded) {
					multiplicities[n] = combineMultiplicity(multiplicities[n], painted[inner[0].at])
					inner = inner[1:]
				}
				for _, argument := range inner {
					if language.IsBuiltinType(bare(argument.name)) {
						continue
					}
					located = append(located, scanned{argument.name, 0})
					multiplicities = append(multiplicities, combineMultiplicity(multiplicities[n], painted[argument.at]))
				}
			}
		}
		for n, ref := range located {
			typeParameter := evidence.Initializer == nil && isTypeParameter(owner, ref.name)
			if typeParameter && !typeParameters {
				continue
			}
			lookupOwner := owner
			if typeParameter {
				// Python takes a class's type parameters from the arguments
				// of Generic[...] and Protocol[...]; one that names an
				// analysed type is that type, while a type variable resolves
				// to nothing and stays unrelated.
				lookupOwner.TypeParameterNames = slices.DeleteFunc(slices.Clone(owner.TypeParameterNames), func(name string) bool { return name == ref.name })
			}
			var target string
			var ok bool
			if evidence.Initializer != nil && index != nil {
				_, ok = index.Type(ref.name)
				target = ref.name
			} else {
				target, ok = resolve(lookupOwner, ref.name, kind, evidence.Inferred)
			}
			if !ok {
				if !typeParameter {
					diagnose(owner, language, ref.name, kind, evidence)
				}
				continue
			}
			// A supertype that names itself in its own type arguments, as
			// IComparable<Self> does, relates to nothing new.
			if kind == SupertypeArgument && target == owner.QualifiedName() {
				continue
			}
			capture(owner, language, ref.name, target, kind, evidence)
			store(Relation{From: owner.QualifiedName(), To: target, Kind: kind, Label: label, Multiplicity: multiplicities[n]}, evidence)
		}
	}
	for _, t := range types {
		language := langspec.ForExtension(t.Source)
		if t.Kind == model.Alias || index != nil && index.aliases != nil && index.aliases[t.QualifiedName()] {
			continue
		}
		for _, parents := range []struct {
			refs []model.TypeReference
			kind Kind
		}{{t.Extends, Inheritance}, {t.Implements, Implementation}} {
			for _, parent := range parents.refs {
				if isTypeParameter(t, Base(parent.Name)) {
					continue
				}
				evidence := Evidence{Type: parent.Name, Source: parent.Source, Line: parent.Line, Inferred: parent.Inferred}
				if explain {
					evidence = locateEvidence(t, evidence)
				}
				if target, ok := resolve(t, parent.Name, parents.kind, parent.Inferred); ok && target != t.QualifiedName() {
					capture(t, language, parent.Name, target, parents.kind, evidence)
					relation := Relation{From: t.QualifiedName(), To: target, Kind: parents.kind}
					store(relation, evidence)
					if explain && parent.Inferred {
						for _, method := range t.ImplementationMethods {
							if method.Interface == Base(parent.Name) {
								store(relation, locateEvidence(t, Evidence{
									Member: method.Signature, Type: parent.Name,
									Source: method.Source, Line: method.Line, Inferred: true,
								}))
							}
						}
					}
				} else if !ok {
					diagnose(t, language, parent.Name, parents.kind, evidence)
				}
				if !parent.Inferred {
					add(t, language, parent.TypeArgumentReferenceText, SupertypeArgument, Base(parent.Name), "", false, Evidence{
						Type: parent.Name, Source: parent.Source, Line: parent.Line,
					})
				}
			}
		}
		for _, parent := range t.GenericBases {
			add(t, language, parent.Name, SupertypeArgument, Base(parent.Name), "", true, Evidence{
				Type: parent.Name, Source: parent.Source, Line: parent.Line,
			})
		}
		for _, field := range t.Fields {
			forced := ""
			if field.IndexSignature {
				// An index signature maps any number of keys to its value type.
				forced = "*"
			}
			evidence := Evidence{Member: field.Name, Type: field.Type, Source: field.Source, Line: field.Line, Inferred: field.Inferred}
			if field.Inferred {
				evidence.Initializer = field.InitializerCall
			}
			add(t, language, field.TypeReferenceText, Field, field.Name, forced, false, evidence)
		}
		for method := range t.MethodSignatures {
			methodOwner := t
			methodOwner.TypeParameterNames = method.TypeParameterNames
			var member string
			if explain {
				var signature strings.Builder
				signature.WriteString(method.Name)
				signature.WriteByte('(')
				for i, parameter := range method.Parameters {
					if i > 0 {
						signature.WriteString(", ")
					}
					signature.WriteString(parameter.Type)
				}
				signature.WriteByte(')')
				member = signature.String()
			}
			for _, parameter := range method.Parameters {
				parameterMember := ""
				if explain {
					parameterMember = member
					if parameter.Name != "" {
						parameterMember = parameter.Name + " of " + member
					}
				}
				forced := ""
				if base := Base(parameter.Type); language == langspec.Python && strings.HasPrefix(parameter.Name, "*") && base[strings.LastIndexByte(base, '.')+1:] != "Unpack" {
					// *args and **kwargs annotate each of any number of values,
					// like a Kotlin vararg or a Java X... parameter; **kwargs:
					// Unpack[T] (PEP 692) is one T.
					forced = "*"
				}
				label := method.Name
				if parameter.Name != "" || language != langspec.Go {
					label += "(" + parameter.Name + ")"
				}
				add(methodOwner, language, parameter.TypeReferenceText, Parameter, label, forced, false, Evidence{
					Member: parameterMember, Type: parameter.Type, Source: method.Source, Line: parameter.Line,
				})
			}
			if !method.Constructor {
				add(methodOwner, language, method.ReturnReferenceText, Return, method.Name, "", false, Evidence{
					Member: member, Type: method.ReturnType, Source: method.Source, Line: method.Line,
				})
			}
		}
	}
	result := make([]Relation, 0, len(unique))
	for _, relation := range unique {
		if explain {
			sort.Slice(relation.Evidence, func(a, b int) bool {
				left, right := relation.Evidence[a], relation.Evidence[b]
				if left.Source != right.Source {
					return left.Source < right.Source
				}
				if left.Line != right.Line {
					return left.Line < right.Line
				}
				if left.Member != right.Member {
					return left.Member < right.Member
				}
				if left.Type != right.Type {
					return left.Type < right.Type
				}
				return !left.Inferred && right.Inferred
			})
		}
		result = append(result, relation)
	}
	sort.Slice(result, func(a, b int) bool {
		left, right := result[a], result[b]
		return relationKey(left) < relationKey(right)
	})
	sortDiagnostics(diagnostics)
	return Analysis{Project: model.Project{Types: types}, Relations: result, Diagnostics: diagnostics, references: references}
}

func relationKey(r Relation) string {
	return strings.Join([]string{r.From, r.To, string(r.Kind), r.Label, r.Multiplicity}, "\x00")
}

func locateEvidence(owner model.Type, evidence Evidence) Evidence {
	evidence.OwnerKind = owner.Kind
	if language := langspec.ForExtension(owner.Source); language != nil {
		evidence.Language = language.Name
	}
	return evidence
}

// extractReferences returns type names, ignoring Python Literal values.
// In languages with GenericArity, names with type arguments carry their
// arity suffix so the resolver can distinguish otherwise identical names.
func extractReferences(language *langspec.Spec, text string, imports []model.Import) []string {
	var result []string
	for _, reference := range scanReferences(language, []rune(text), 0, imports, nil) {
		result = append(result, reference.name)
	}
	return result
}

// BindKotlinReturn binds an explicit non-generic return to its declaration's
// scope before the type is used in a different file. Unbound names do not
// become references in the caller; standard collections retain multiplicity.
func (i *Index) BindKotlinReturn(owner model.Type, text string) (string, bool) {
	if text == "" {
		return "", false
	}
	runes := []rune(text)
	var bound strings.Builder
	start := 0
	for _, ref := range scanReferences(langspec.Kotlin, runes, 0, nil, nil) {
		if isTypeParameter(owner, ref.name) {
			return "", false
		}
		bound.WriteString(string(runes[start:ref.at]))
		if target, ok := i.Resolve(owner, ref.name, Return); ok {
			bound.WriteString(target)
		} else if name := bare(ref.name); langspec.Kotlin.IsCollectionType(name) {
			// Keep the collection's simple name for the multiplicity painter,
			// under a prefix that cannot be an analysed Kotlin package.
			bound.WriteString("$unbound.")
			bound.WriteString(name)
		} else {
			bound.WriteByte(' ')
		}
		start = ref.at + utf8.RuneCountInString(ref.name)
	}
	if start == 0 {
		return text, true
	}
	bound.WriteString(string(runes[start:]))
	return bound.String(), true
}

// scanned is a type name found in a declared type and the rune position of
// its first character in the whole text.
type scanned struct {
	name string
	at   int
}

// scanReferences appends the references of runes to result, as
// extractReferences names them. base is the position of runes[0] in the whole
// text, so the positions of the references in type arguments stay absolute.
func scanReferences(language *langspec.Spec, runes []rune, base int, imports []model.Import, result []scanned) []scanned {
	for pos := 0; pos < len(runes); {
		if language == langspec.Python && (runes[pos] == '\'' || runes[pos] == '"') {
			pos = skipPythonString(runes, pos)
			continue
		}
		if !unicode.IsLetter(runes[pos]) && runes[pos] != '_' && runes[pos] != '$' {
			pos++
			continue
		}
		start := pos
		for pos < len(runes) && (unicode.IsLetter(runes[pos]) || unicode.IsDigit(runes[pos]) ||
			runes[pos] == '_' || runes[pos] == '$' || runes[pos] == '.' || aliasQualifier(language, runes, pos)) {
			if runes[pos] == ':' {
				pos++
			}
			pos++
		}
		// Kotlin's receiver function type Config.() -> Unit ends the name
		// with a dot that qualifies nothing.
		word := strings.TrimRight(string(runes[start:pos]), ".")
		if language == langspec.Python {
			if pos < len(runes) && (runes[pos] == '\'' || runes[pos] == '"') {
				// A string prefix (r, u, b, ...) is part of its value.
				continue
			}
			next := pos
			for next < len(runes) && unicode.IsSpace(runes[next]) {
				next++
			}
			if next < len(runes) && runes[next] == '[' && langspec.IsPythonLiteral(model.AliasedImportName(word, imports)) {
				pos = skipPythonLiteral(runes, next)
				continue
			}
		}
		if typeKeyword(language, word) {
			continue
		}
		if language != nil && language.GenericArity {
			var arguments [][2]int
			word, pos, arguments = genericName(runes, word, pos)
			result = append(result, scanned{word, base + start})
			for _, list := range arguments {
				result = scanReferences(language, runes[list[0]:list[1]], base+list[0], imports, result)
			}
			continue
		}
		result = append(result, scanned{word, base + start})
	}
	return result
}

// aliasQualifier reports whether the "::" of a C# alias-qualified name
// (alias::Name) starts at pos, after a name and before one, so the name
// continues over it.
func aliasQualifier(language *langspec.Spec, text []rune, pos int) bool {
	return language != nil && language.Namespaces && pos > 0 && pos+2 < len(text) &&
		text[pos] == ':' && text[pos+1] == ':' && isNameRune(text[pos-1]) && text[pos-1] != '.' &&
		(unicode.IsLetter(text[pos+2]) || text[pos+2] == '_')
}

// genericName continues name, read from text up to pos in a language with
// GenericArity, over the type argument lists that follow it. A member type of
// a generic type, Outer<T>.Inner, is qualified by the plain names of its
// enclosing types, as its declaration is; the last name carries "`N" for its N
// type arguments. It returns the name, the position after it and the spans
// of the contents of its argument lists in text.
func genericName(text []rune, name string, pos int) (string, int, [][2]int) {
	var arguments [][2]int
	for {
		open := skipSpaces(text, pos)
		if open == len(text) || text[open] != '<' {
			return name, pos, arguments
		}
		end, depth := open, 0
	scan:
		for ; end < len(text); end++ {
			switch text[end] {
			case '<', '(', '[':
				depth++
			case '>', ')', ']':
				if depth--; depth == 0 {
					break scan
				}
			}
		}
		arguments = append(arguments, [2]int{open + 1, end})
		end = min(end+1, len(text))
		if dot := skipSpaces(text, end); dot < len(text) && text[dot] == '.' {
			start := skipSpaces(text, dot+1)
			pos = start
			for pos < len(text) && isNameRune(text[pos]) {
				pos++
			}
			if pos > start && !unicode.IsDigit(text[start]) {
				name += "." + string(text[start:pos])
				continue
			}
		}
		return name + "`" + strconv.Itoa(genericArity(string(text[open:end]))), end, arguments
	}
}

func skipSpaces(text []rune, pos int) int {
	for pos < len(text) && unicode.IsSpace(text[pos]) {
		pos++
	}
	return pos
}

func isNameRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '$' || r == '.'
}

// AliasArguments returns the references in the type arguments of a C# using
// alias target, such as Order in List<Order>: the target's own name binds
// through the alias (NamespaceLookup). Builtin types are left out.
func AliasArguments(language *langspec.Spec, target string) []string {
	references := extractReferences(language, target, nil)
	if len(references) != 0 && references[0] == LookupName(language, target) {
		references = references[1:]
	}
	return slices.DeleteFunc(references, func(reference string) bool { return language.IsBuiltinType(bare(reference)) })
}

// LookupName returns the declared name a type reference denotes: Base(text),
// followed by "`N" for N type arguments in a language with GenericArity, where
// Outer<T>.Inner denotes the member type Outer.Inner.
func LookupName(language *langspec.Spec, text string) string {
	name := Base(text)
	if language != nil && language.GenericArity && strings.ContainsRune(text, '<') {
		runes := []rune(text)
		name, _, _ = genericName(runes, name, slices.Index(runes, '<'))
	}
	return name
}

// genericArity counts the arguments of the first type argument list in
// text: one more than its top-level commas, so Result<,> has two.
func genericArity(text string) int {
	open := strings.IndexByte(text, '<')
	if open < 0 {
		return 0
	}
	depth, arity := 0, 1
	for _, r := range text[open:] {
		switch r {
		case '<', '(', '[':
			depth++
		case '>', ')', ']':
			if depth--; depth == 0 {
				return arity
			}
		case ',':
			if depth == 1 {
				arity++
			}
		}
	}
	return arity
}

// bare strips the arity of a lookup name, giving the name as written.
func bare(name string) string {
	name, _, _ = strings.Cut(name, "`")
	return name
}

// skipPythonLiteral consumes the value list, without treating brackets inside
// strings as delimiters. The values may also be enum members or nested literals.
func skipPythonLiteral(text []rune, start int) int {
	depth := 1
	for pos := start + 1; pos < len(text); {
		switch text[pos] {
		case '\'', '"':
			pos = skipPythonString(text, pos)
			continue
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				return pos + 1
			}
		}
		pos++
	}
	return len(text)
}

func skipPythonString(text []rune, start int) int {
	quote, width := text[start], 1
	if start+2 < len(text) && text[start+1] == quote && text[start+2] == quote {
		width = 3
	}
	for pos := start + width; pos < len(text); pos++ {
		if text[pos] == '\\' {
			pos++
			continue
		}
		if text[pos] == quote && (width == 1 || pos+2 < len(text) && text[pos+1] == quote && text[pos+2] == quote) {
			return pos + width
		}
	}
	return len(text)
}

func Base(text string) string {
	text = strings.TrimSpace(text)
	for {
		switch {
		case strings.HasPrefix(text, "*"):
			text = strings.TrimSpace(strings.TrimPrefix(text, "*"))
		case strings.HasPrefix(text, "[]"):
			text = strings.TrimSpace(strings.TrimPrefix(text, "[]"))
		case strings.HasPrefix(text, "chan "):
			text = strings.TrimSpace(strings.TrimPrefix(text, "chan "))
		case strings.HasPrefix(text, "<-chan "):
			text = strings.TrimSpace(strings.TrimPrefix(text, "<-chan "))
		default:
			goto normalized
		}
	}
normalized:
	if generic := strings.IndexByte(text, '<'); generic >= 0 {
		text = text[:generic]
	}
	if generic := strings.IndexByte(text, '['); generic >= 0 && !strings.HasPrefix(text, "[") {
		text = text[:generic]
	}
	text = strings.TrimSpace(strings.TrimPrefix(text, "? extends "))
	text = strings.TrimSpace(strings.TrimPrefix(text, "? super "))
	text = strings.TrimSuffix(strings.TrimSuffix(text, "[]"), "...")
	return text
}

// Multiplicity derives a relation's multiplicity from a declared type; the
// collection, optional and null names come from language (any registered
// language when nil).
func Multiplicity(language *langspec.Spec, text string) string {
	trimmed := strings.TrimSpace(text)
	if language == langspec.Go {
		for strings.HasPrefix(trimmed, "*") {
			trimmed = strings.TrimSpace(trimmed[1:])
		}
	}
	union := trimmed
	if language == langspec.Python {
		union = pythonUnion(trimmed)
	}
	if members, nullable := nullableUnion(language, union); nullable {
		if len(members) == 1 && Multiplicity(language, members[0]) == "*" {
			return "*"
		}
		return "0..1"
	}
	// A trailing ",]" closes a C# multi-dimensional array rank such as [,];
	// Go spells a variadic parameter ...T.
	if strings.HasSuffix(trimmed, "[]") || strings.HasSuffix(trimmed, "...") || strings.HasPrefix(trimmed, "...") ||
		strings.HasPrefix(trimmed, "[]") || strings.HasPrefix(trimmed, "map[") ||
		strings.HasPrefix(trimmed, "[") || language != langspec.Python && strings.HasSuffix(trimmed, ",]") {
		return "*"
	}
	if language != nil && language.NullableSuffix != "" && strings.HasSuffix(trimmed, language.NullableSuffix) {
		if multiplicity := Multiplicity(language, strings.TrimSuffix(trimmed, language.NullableSuffix)); multiplicity != "1" {
			return multiplicity
		}
		return "0..1"
	}
	// List<T>.Enumerator names the member type Enumerator, not a List.
	base := bare(LookupName(language, trimmed))
	if colons := strings.LastIndex(base, "::"); colons >= 0 {
		base = base[colons+2:]
	}
	if dot := strings.LastIndex(base, "."); dot >= 0 {
		base = base[dot+1:]
	}
	switch {
	case language.IsWrapperType(base):
		// Task<IEnumerable<T>> returns many values, as IEnumerable<T> does.
		if open := strings.IndexByte(trimmed, '<'); open >= 0 && strings.HasSuffix(trimmed, ">") {
			if arguments := splitTopLevel(trimmed[open+1:len(trimmed)-1], ','); len(arguments) == 1 {
				return Multiplicity(language, arguments[0])
			}
		}
		return "1"
	case language == langspec.Python && isPythonTuple(base) && strings.ContainsRune(trimmed, '['):
		p := painter{text: []rune(trimmed)}
		if open, close, ok := p.genericBrackets(0, len(p.text)); ok && p.variadicTuple(p.split(open+1, close, ',')) {
			return "*"
		}
		return "1"
	case language.IsCollectionType(base):
		return "*"
	case language.IsOptionalType(base):
		return "0..1"
	default:
		return "1"
	}
}

// pythonUnion spells typing's Optional[X] and Union[A, B] (also qualified, as
// typing.Optional) as the equivalent X | None and A | B.
func pythonUnion(text string) string {
	open := strings.IndexByte(text, '[')
	if open < 0 || !strings.HasSuffix(text, "]") {
		return text
	}
	name := strings.TrimSpace(text[:open])
	if dot := strings.LastIndexByte(name, '.'); dot >= 0 {
		name = name[dot+1:]
	}
	arguments := splitTopLevel(text[open+1:len(text)-1], ',')
	switch {
	case name == "Optional" && len(arguments) == 1:
		return arguments[0] + " | None"
	case name == "Union":
		return strings.Join(arguments, " | ")
	}
	return text
}

// nullableUnion splits text at top-level "|" and drops the members that are
// null types of language (any registered language when nil). It reports
// nullable only for a union with a dropped member.
func nullableUnion(language *langspec.Spec, text string) ([]string, bool) {
	if !strings.Contains(text, "|") {
		return nil, false
	}
	members := splitTopLevel(text, '|')
	if len(members) < 2 {
		return nil, false
	}
	kept, dropped := members[:0], false
	for _, member := range members {
		switch {
		case language.IsNullType(member):
			dropped = true
		case member != "":
			kept = append(kept, member)
		}
	}
	return kept, dropped
}

// splitTopLevel splits text at separator outside <>, (), [] and {}, trimming
// each part.
func splitTopLevel(text string, separator rune) []string {
	var parts []string
	depth, start := 0, 0
	for position, r := range text {
		switch r {
		case '<', '(', '[', '{':
			depth++
		case '>', ')', ']', '}':
			// "=>" in a function type closes nothing.
			if r == '>' && position > 0 && text[position-1] == '=' {
				continue
			}
			depth--
		case separator:
			if depth == 0 {
				parts = append(parts, strings.TrimSpace(text[start:position]))
				start = position + 1
			}
		}
	}
	return append(parts, strings.TrimSpace(text[start:]))
}

func typeKeyword(language *langspec.Spec, name string) bool {
	switch name {
	case "extends", "super", "?":
		return true
	default:
		return language.IsBuiltinType(name)
	}
}
