// Package langspec describes each supported source language by the static
// facts that packages without a parser consult instead of comparing language
// names or file extensions: input selection (scanner, Git, watch), relation
// resolution, package and component graphs, PlantUML output and configuration.
//
// Parsers live in internal/language and semantic (sequence, activity, state)
// backends are selected per language in internal/cli; both are keyed by Name.
package langspec

import (
	"path/filepath"
	"slices"
	"strings"
)

// Spec is one language's static facts. Registered specs must not be modified.
type Spec struct {
	// Name is the --language value and the SourceUnit/PackageID language.
	Name string
	// DisplayName names the language in user-facing text.
	DisplayName string
	// Extensions are the lower-case source file extensions, with the dot.
	Extensions []string
	// ExcludedSuffixes are lower-case file name suffixes that share a source
	// extension but are never source inputs, such as Go tests.
	ExcludedSuffixes []string
	// ProjectMarkers are build files that select this language when
	// --language auto finds no unambiguous sources. A marker containing a
	// filepath.Match metacharacter is a file name pattern, such as *.csproj.
	ProjectMarkers []string
	// MarkerPrecedence orders languages whose markers share one directory;
	// the higher value wins, then registration order.
	MarkerPrecedence int
	// ModuleFile, when set, names the file whose nearest ancestor roots a
	// package's import path. BindContext then stores that import path in
	// SourceUnit.PackagePath and the module root in SourceUnit.PackageContext,
	// which identify the package instead of its declared name within the
	// configured source root; such packages are never unnamed. A language may
	// also root packages at its other ProjectMarkers, as TypeScript does.
	ModuleFile string
	// PackageSeparator separates the segments of a package name.
	PackageSeparator string
	// StructuralImplementations reports that implemented interfaces are
	// inferred from method sets, so package-level views must Finalize the
	// types of each package before collecting dependencies.
	StructuralImplementations bool
	// Namespaces reports C#-style namespaces: one file may declare types of
	// several packages, nested namespaces see the types of enclosing ones,
	// and an import (using directive) names a namespace (Wildcard), a type
	// whose nested types it imports (Static) or an aliased namespace or type
	// (Alias), within the namespace declaration recorded in Import.Scope.
	// Each type keeps its own Package and package views split source units
	// by it.
	Namespaces bool
	// GenericArity reports that declarations of one name differ by their
	// number of type parameters, as C#'s Result and Result<T> do: a type's
	// Arity is part of its qualified name, and references bind by the
	// number of type arguments they pass.
	GenericArity bool
	// NullableSuffix, when set, is a type suffix that makes the type
	// optional, such as "?" in C#'s and Kotlin's T?; the relation
	// multiplicity is "0..1" unless the type without it holds many values.
	NullableSuffix string
	// FileScopedNames reports that a declaration is visible only in its own
	// file unless imported: Type.Module identifies the file, and the parser's
	// Link replaces each type's Imports with resolved bindings.
	FileScopedNames bool
	// CompilationImports reports that a source file may declare imports of
	// every file of its compilation, as C#'s global using directives do: the
	// parser's Link copies them into the units of the compilation.
	CompilationImports bool
	// InheritsMemberTypes reports that a type's body sees the member types
	// its supertypes declare or inherit, after its own member types and
	// before those of enclosing types, as in Java and Kotlin.
	InheritsMemberTypes bool
	// Reexports reports that a module re-exports every name it binds, such
	// as its imports: the parser's Link binds each type's Imports through
	// the analysed modules they import from (Python).
	Reexports bool
	// BuiltinTypes are type names that never resolve to a declaration.
	BuiltinTypes map[string]bool
	// CollectionTypes and OptionalTypes are simple type names whose relations
	// have multiplicity "*" and "0..1".
	CollectionTypes, OptionalTypes map[string]bool
	// WrapperTypes are simple names of single-argument types, such as the
	// asynchronous Task<T> and Promise<T>, whose relations take the
	// multiplicity of their type argument.
	WrapperTypes map[string]bool
	// NullTypes are union members (A | B, split at top-level "|") that make
	// the reference optional: a union containing one has multiplicity "0..1",
	// unless exactly one other member remains and that member is "*".
	NullTypes map[string]bool
	// ImplicitImports are the on-demand namespaces every source file imports
	// without a declaration, searched after explicit and on-demand imports.
	ImplicitImports []string
	// ToolDirectories are directory names whose files are never source inputs
	// of this language, at any depth below a target, such as virtualenvs.
	ToolDirectories []string
	// Members, when non-empty, marks a language group: languages analysed
	// together in one run because they share one package model. A group's
	// reference tables are empty; each file keeps the rules of its member.
	Members []*Spec
}

// Java and Go retain their shared legacy type names for diagram compatibility.
// Additional collection types are declared per language.
var (
	javaGoBuiltinTypes = set(
		"byte", "short", "int", "long", "float", "double", "boolean", "char", "void",
		"String", "Integer", "Long", "Short", "Byte", "Float", "Double", "Boolean", "Character",
		"string", "bool", "rune", "uintptr", "uint", "uint8", "uint16", "uint32", "uint64",
		"int8", "int16", "int32", "int64", "float32", "float64", "complex64", "complex128",
		"any", "error", "map", "chan", "func", "interface", "struct",
	)
	javaGoCollectionTypes = set(
		"List", "Set", "Collection", "Iterable", "Map", "Queue", "Deque", "Stream",
		// java.util and java.util.concurrent implementations and views.
		"ArrayList", "LinkedList", "Vector", "CopyOnWriteArrayList", "HashSet", "LinkedHashSet", "TreeSet",
		"SortedSet", "NavigableSet", "EnumSet", "HashMap", "LinkedHashMap", "TreeMap", "SortedMap",
		"NavigableMap", "EnumMap", "ConcurrentMap", "ConcurrentHashMap", "ArrayDeque", "PriorityQueue",
		"BlockingQueue", "Iterator", "ListIterator",
	)
	jvmExtraMapTypes    = set("IdentityHashMap", "WeakHashMap")
	javaGoOptionalTypes = set("Optional")
)

// TypeScript's builtin table also lists type-operator keywords and global
// library types, so their names never become class references.
var (
	typeScriptCollectionTypes = set(
		"Array", "ReadonlyArray", "Set", "ReadonlySet", "Map", "ReadonlyMap", "WeakMap", "WeakSet",
		"Record", "Iterable", "AsyncIterable", "IterableIterator", "ArrayLike",
	)
	typeScriptBuiltinTypes = union(typeScriptCollectionTypes, set(
		"string", "number", "boolean", "bigint", "symbol", "object", "any", "unknown", "never", "void",
		"undefined", "null", "this", "true", "false",
		"typeof", "keyof", "readonly", "infer", "is", "asserts", "unique", "new", "in", "out", "const",
		"String", "Number", "Boolean", "BigInt", "Symbol", "Object", "Function", "Date", "RegExp", "Error",
		"Promise", "PromiseLike", "Awaited", "Partial", "Required", "Readonly", "Pick", "Omit", "Exclude",
		"Extract", "NonNullable", "ReturnType", "Parameters", "ConstructorParameters", "InstanceType",
		"Iterator", "AsyncIterator", "Generator", "AsyncGenerator", "Uppercase", "Lowercase",
		"Capitalize", "Uncapitalize", "ThisType", "NoInfer",
	))
)

// Python declares its own tables: builtin and typing names never resolve to a
// declaration. Names that projects commonly declare themselves (Counter,
// Match, Pattern, IO) stay resolvable; unresolved uses remain diagnostics.
var (
	pythonTypingNames = []string{
		"Any", "Optional", "Union", "List", "Dict", "Set", "FrozenSet", "Tuple", "Type",
		"Callable", "Iterable", "Iterator", "Sequence", "MutableSequence", "Mapping",
		"MutableMapping", "Collection", "AbstractSet", "MutableSet", "Generator",
		"AsyncGenerator", "AsyncIterable", "AsyncIterator", "Awaitable", "Coroutine",
		"Literal", "Final", "ClassVar", "Annotated", "TypeVar", "ParamSpec", "TypeVarTuple",
		"Generic", "Protocol", "NoReturn", "Never", "Self", "LiteralString", "TypeAlias",
		"TypeGuard", "TypeIs", "Required", "NotRequired", "ReadOnly", "Unpack", "Concatenate",
		"DefaultDict", "Deque", "OrderedDict", "Hashable", "Sized", "KeysView", "ValuesView", "ItemsView", "ChainMap",
	}
	pythonAbstractCollections = []string{
		"Iterable", "Iterator", "Sequence", "MutableSequence", "Mapping", "MutableMapping",
		"Collection", "Set", "MutableSet", "Generator", "AsyncGenerator", "AsyncIterable",
		"AsyncIterator", "Awaitable", "Coroutine", "Callable", "Hashable", "Sized", "KeysView", "ValuesView", "ItemsView",
	}
	pythonBuiltinNames = []string{
		"int", "float", "complex", "str", "bytes", "bytearray", "bool", "object", "None",
		"type", "memoryview", "range", "slice", "list", "dict", "set", "frozenset", "tuple",
	}
	pythonBuiltinTypes = union(
		set(pythonBuiltinNames...), qualified("builtins.", pythonBuiltinNames),
		set(pythonTypingNames...), qualified("typing.", pythonTypingNames),
		qualified("typing_extensions.", pythonTypingNames),
		qualified("collections.abc.", pythonAbstractCollections),
		set("deque", "defaultdict", "collections.deque", "collections.defaultdict", "collections.OrderedDict", "collections.ChainMap"),
	)
	pythonCollectionTypes = set(
		"list", "List", "set", "Set", "frozenset", "FrozenSet", "tuple", "Tuple", "dict", "Dict",
		"Sequence", "MutableSequence", "Mapping", "MutableMapping", "Iterable", "Iterator",
		"Collection", "AbstractSet", "MutableSet", "Generator", "AsyncIterable", "AsyncIterator",
		"AsyncGenerator", "deque", "Deque", "defaultdict", "DefaultDict", "OrderedDict",
		"KeysView", "ValuesView", "ItemsView", "ChainMap",
	)
)

// IsPythonLiteral recognizes the type form whose arguments are values.
func IsPythonLiteral(name string) bool {
	return name == "Literal" || name == "typing.Literal" || name == "typing_extensions.Literal"
}

var (
	Java = &Spec{
		Name:                "java",
		DisplayName:         "Java",
		Extensions:          []string{".java"},
		ProjectMarkers:      []string{"pom.xml", "build.gradle", "build.gradle.kts"},
		PackageSeparator:    ".",
		InheritsMemberTypes: true,
		BuiltinTypes:        javaGoBuiltinTypes,
		CollectionTypes: union(javaGoCollectionTypes, jvmExtraMapTypes, set(
			"AbstractMap", "AbstractList", "AbstractSet", "AbstractCollection", "AbstractQueue", "AbstractSequentialList",
		)),
		OptionalTypes:   javaGoOptionalTypes,
		ImplicitImports: []string{"java.lang"},
	}
	Go = &Spec{
		Name:                      "go",
		DisplayName:               "Go",
		Extensions:                []string{".go"},
		ExcludedSuffixes:          []string{"_test.go"},
		ProjectMarkers:            []string{"go.mod"},
		MarkerPrecedence:          1,
		ModuleFile:                "go.mod",
		PackageSeparator:          "/",
		StructuralImplementations: true,
		BuiltinTypes:              javaGoBuiltinTypes,
		CollectionTypes:           javaGoCollectionTypes,
		OptionalTypes:             javaGoOptionalTypes,
	}
	CSharp = &Spec{
		Name:        "csharp",
		DisplayName: "C#",
		Extensions:  []string{".cs"},
		// Generated by source generators, XAML, WinForms/resource designers and
		// MSBuild; their declarations are tool output, not reviewed source.
		ExcludedSuffixes:   []string{".g.cs", ".g.i.cs", ".designer.cs", ".assemblyinfo.cs", ".assemblyattributes.cs"},
		ToolDirectories:    []string{"bin", "obj"},
		ProjectMarkers:     []string{"*.csproj", "*.sln", "*.slnx"},
		PackageSeparator:   ".",
		Namespaces:         true,
		GenericArity:       true,
		NullableSuffix:     "?",
		CompilationImports: true,
		BuiltinTypes: set(
			"bool", "byte", "sbyte", "char", "decimal", "double", "float", "int", "uint", "nint", "nuint",
			"long", "ulong", "short", "ushort", "object", "string", "void", "dynamic", "var",
			"Boolean", "Byte", "SByte", "Char", "Decimal", "Double", "Single", "Int16", "UInt16",
			"Int32", "UInt32", "Int64", "UInt64", "IntPtr", "UIntPtr", "Object", "String", "Void",
			// Keywords that can appear inside a declared type's spelling.
			"ref", "readonly", "scoped", "delegate", "managed", "unmanaged",
		),
		CollectionTypes: set(
			"IEnumerable", "IAsyncEnumerable", "ICollection", "IReadOnlyCollection", "IList", "IReadOnlyList",
			"List", "Collection", "ReadOnlyCollection", "ObservableCollection", "LinkedList",
			"ISet", "IReadOnlySet", "HashSet", "SortedSet", "Queue", "Stack", "PriorityQueue",
			"IDictionary", "IReadOnlyDictionary", "Dictionary", "SortedDictionary", "SortedList",
			"ConcurrentDictionary", "ConcurrentBag", "ConcurrentQueue", "ConcurrentStack", "BlockingCollection",
			"ImmutableArray", "ImmutableList", "ImmutableHashSet", "ImmutableDictionary", "ImmutableQueue",
			"ImmutableStack", "ImmutableSortedSet", "ImmutableSortedDictionary", "FrozenSet", "FrozenDictionary",
			"IQueryable", "IOrderedEnumerable", "IOrderedQueryable", "ILookup", "IGrouping",
			"Span", "ReadOnlySpan", "Memory", "ReadOnlyMemory", "ArraySegment",
			"IEnumerator", "IAsyncEnumerator", "DbSet",
			// Google.Protobuf's repeated and map fields.
			"RepeatedField", "MapField",
		),
		OptionalTypes: set("Nullable"),
		WrapperTypes:  set("Task", "ValueTask"),
	}
	// TypeScript packages are directories below the nearest package.json or
	// tsconfig.json; a file module is Type.Module within its directory.
	TypeScript = &Spec{
		Name:             "typescript",
		DisplayName:      "TypeScript",
		Extensions:       []string{".ts", ".tsx"},
		ExcludedSuffixes: []string{".d.ts", ".test.ts", ".spec.ts", ".test.tsx", ".spec.tsx"},
		ProjectMarkers:   []string{"tsconfig.json", "package.json"},
		ModuleFile:       "package.json",
		PackageSeparator: "/",
		FileScopedNames:  true,
		BuiltinTypes:     typeScriptBuiltinTypes,
		CollectionTypes:  typeScriptCollectionTypes,
		NullTypes:        set("undefined", "null"),
		WrapperTypes:     set("Promise", "PromiseLike"),
	}
	// Kotlin shares Gradle build files with Java. Java is registered first, so
	// a shared marker keeps selecting Java; only settings.gradle.kts alone
	// selects Kotlin. Build scripts (*.kts) are not analysed.
	Kotlin = &Spec{
		Name:                "kotlin",
		DisplayName:         "Kotlin",
		Extensions:          []string{".kt"},
		ProjectMarkers:      []string{"build.gradle.kts", "settings.gradle.kts"},
		PackageSeparator:    ".",
		InheritsMemberTypes: true,
		// "in", "out" and "suspend" are variance and function-type keywords
		// that remain in declared type text.
		BuiltinTypes: set(
			"Any", "Unit", "Nothing", "Boolean", "Byte", "Short", "Int", "Long", "Float", "Double", "Char",
			"String", "Number", "CharSequence", "UByte", "UShort", "UInt", "ULong",
			"BooleanArray", "ByteArray", "ShortArray", "IntArray", "LongArray", "FloatArray", "DoubleArray", "CharArray",
			"UByteArray", "UShortArray", "UIntArray", "ULongArray", "dynamic", "in", "out", "suspend",
		),
		CollectionTypes: union(javaGoCollectionTypes, jvmExtraMapTypes, set(
			"Array", "MutableIterable", "MutableCollection", "MutableList", "MutableSet", "MutableMap",
			"Sequence", "MutableIterator", "MutableListIterator",
		)),
		NullableSuffix: "?",
		ImplicitImports: []string{
			"kotlin", "kotlin.annotation", "kotlin.collections", "kotlin.comparisons", "kotlin.io",
			"kotlin.ranges", "kotlin.sequences", "kotlin.text", "kotlin.jvm", "java.lang",
		},
	}
	Python = &Spec{
		Name:             "python",
		DisplayName:      "Python",
		Extensions:       []string{".py"},
		ProjectMarkers:   []string{"pyproject.toml", "setup.py", "setup.cfg"},
		PackageSeparator: ".",
		BuiltinTypes:     pythonBuiltinTypes,
		CollectionTypes:  pythonCollectionTypes,
		OptionalTypes:    set("Optional"),
		NullTypes:        set("None"),
		ToolDirectories:  []string{"__pycache__", ".venv", "venv", "site-packages"},
		Reexports:        true,
	}
)

// JVM groups Java and Kotlin, which share dotted packages and imports. It is
// not in the registry: detection, extension lookup and project markers see
// only the members.
var JVM = &Spec{
	Name:                "jvm",
	DisplayName:         "Java and Kotlin",
	Extensions:          slices.Concat(Java.Extensions, Kotlin.Extensions),
	PackageSeparator:    ".",
	InheritsMemberTypes: true,
	Members:             []*Spec{Java, Kotlin},
}

// registry orders languages in help, error text and detection.
var registry = []*Spec{Java, Go, CSharp, TypeScript, Kotlin, Python}

// groups are the language groups, kept apart from registry.
var groups = []*Spec{JVM}

// All returns the registered languages in registration order. Callers must
// not modify the result.
func All() []*Spec { return registry }

// Groups returns the language groups. Callers must not modify the result.
func Groups() []*Spec { return groups }

// Covers reports whether s is the language called name or a group containing it.
func (s *Spec) Covers(name string) bool {
	if s.Name == name {
		return true
	}
	for _, m := range s.Members {
		if m.Name == name {
			return true
		}
	}
	return false
}

// SharePackages reports whether packages of languages a and b are one
// namespace: the names are equal, or one is a group containing the other.
func SharePackages(a, b string) bool {
	if a == b {
		return true
	}
	for _, g := range groups {
		if (g.Name == a && g.Covers(b)) || (g.Name == b && g.Covers(a)) {
			return true
		}
	}
	return false
}

// Register adds s until the returned function is called. It lets tests
// exercise registry-driven plumbing with a language that lacks optional
// support; it is not safe for concurrent use with lookups.
func Register(s *Spec) (unregister func()) {
	registry = append(slices.Clip(registry), s)
	return func() {
		registry = slices.DeleteFunc(slices.Clone(registry), func(registered *Spec) bool { return registered == s })
	}
}

// ByName returns the language or language group called name, or nil.
func ByName(name string) *Spec {
	for _, s := range registry {
		if s.Name == name {
			return s
		}
	}
	for _, s := range groups {
		if s.Name == name {
			return s
		}
	}
	return nil
}

// ForExtension returns the language owning path's extension, or nil. Unlike
// ForSource it ignores ExcludedSuffixes: an explicit Go test file is still Go.
func ForExtension(path string) *Spec {
	ext := filepath.Ext(path)
	for _, s := range registry {
		for _, candidate := range s.Extensions {
			if strings.EqualFold(ext, candidate) {
				return s
			}
		}
	}
	return nil
}

// ForSource returns the language whose source inputs include path, or nil.
func ForSource(path string) *Spec {
	for _, s := range registry {
		if s.MatchesPath(path) {
			return s
		}
	}
	return nil
}

// MatchesPath reports whether path is a source input of s.
func (s *Spec) MatchesPath(path string) bool {
	if len(s.Members) > 0 {
		return slices.ContainsFunc(s.Members, func(m *Spec) bool { return m.MatchesPath(path) })
	}
	lower := strings.ToLower(path)
	for _, suffix := range s.ExcludedSuffixes {
		if strings.HasSuffix(lower, suffix) {
			return false
		}
	}
	for _, ext := range s.Extensions {
		if strings.HasSuffix(lower, ext) {
			return true
		}
	}
	return false
}

// ModulePackages reports whether packages are identified by module import
// path; see ModuleFile.
func (s *Spec) ModulePackages() bool { return s.ModuleFile != "" }

// Linked reports whether the parser's Link must bind the units of one
// snapshot together before their types are filtered, copied or finalized.
func (s *Spec) Linked() bool { return s.FileScopedNames || s.CompilationImports || s.Reexports }

// LinksClassSources also includes Kotlin's class-diagram property inference.
func (s *Spec) LinksClassSources() bool { return s.Linked() || s == Kotlin || s == JVM }

// IsMarkerPattern reports whether a project marker is a file name pattern
// matched with filepath.Match against directory entry names.
func IsMarkerPattern(marker string) bool { return strings.ContainsAny(marker, "*?[") }

// IsBuiltinType reports whether name is a builtin type of s. A nil s stands
// for a declaration of unknown language and matches every registered table.
func (s *Spec) IsBuiltinType(name string) bool {
	return s.has(name, func(l *Spec) map[string]bool { return l.BuiltinTypes })
}

// IsCollectionType reports whether simple type name holds many values; nil s
// matches every registered table.
func (s *Spec) IsCollectionType(name string) bool {
	return s.has(name, func(l *Spec) map[string]bool { return l.CollectionTypes })
}

// IsOptionalType reports whether simple type name holds zero or one value;
// nil s matches every registered table.
func (s *Spec) IsOptionalType(name string) bool {
	return s.has(name, func(l *Spec) map[string]bool { return l.OptionalTypes })
}

// IsWrapperType reports whether simple type name takes its type argument's
// multiplicity; nil s matches every registered table.
func (s *Spec) IsWrapperType(name string) bool {
	return s.has(name, func(l *Spec) map[string]bool { return l.WrapperTypes })
}

// IsNullType reports whether union member name makes a reference optional;
// nil s matches every registered table.
func (s *Spec) IsNullType(name string) bool {
	return s.has(name, func(l *Spec) map[string]bool { return l.NullTypes })
}

// IsToolDirectory reports whether files below a directory called name are
// never source inputs of s.
func (s *Spec) IsToolDirectory(name string) bool {
	return slices.Contains(s.ToolDirectories, name)
}

func (s *Spec) has(name string, table func(*Spec) map[string]bool) bool {
	if s != nil {
		return table(s)[name]
	}
	for _, l := range registry {
		if table(l)[name] {
			return true
		}
	}
	return false
}

func set(names ...string) map[string]bool {
	result := make(map[string]bool, len(names))
	for _, name := range names {
		result[name] = true
	}
	return result
}

func union(sets ...map[string]bool) map[string]bool {
	result := make(map[string]bool)
	for _, names := range sets {
		for name := range names {
			result[name] = true
		}
	}
	return result
}

func qualified(prefix string, names []string) map[string]bool {
	result := make(map[string]bool, len(names))
	for _, name := range names {
		result[prefix+name] = true
	}
	return result
}
