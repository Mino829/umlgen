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
	// --language auto finds no unambiguous sources.
	ProjectMarkers []string
	// MarkerPrecedence orders languages whose markers share one directory;
	// the higher value wins, then registration order.
	MarkerPrecedence int
	// ModuleFile, when set, names the file whose nearest ancestor roots a
	// package's import path. BindContext then stores that import path in
	// SourceUnit.PackagePath and the module root in SourceUnit.PackageContext,
	// which identify the package instead of its declared name within the
	// configured source root; such packages are never unnamed.
	ModuleFile string
	// PackageSeparator separates the segments of a package name.
	PackageSeparator string
	// StructuralImplementations reports that implemented interfaces are
	// inferred from method sets, so package-level views must Finalize the
	// types of each package before collecting dependencies.
	StructuralImplementations bool
	// BuiltinTypes are type names that never resolve to a declaration.
	BuiltinTypes map[string]bool
	// CollectionTypes and OptionalTypes are simple type names whose relations
	// have multiplicity "*" and "0..1".
	CollectionTypes, OptionalTypes map[string]bool
}

// Java and Go have always shared one builtin and multiplicity table, so each
// treats the other's names as builtin or collections too. Splitting the tables
// changes existing diagrams; a new language declares its own.
var (
	javaGoBuiltinTypes = set(
		"byte", "short", "int", "long", "float", "double", "boolean", "char", "void",
		"String", "Integer", "Long", "Short", "Byte", "Float", "Double", "Boolean", "Character",
		"string", "bool", "rune", "uintptr", "uint", "uint8", "uint16", "uint32", "uint64",
		"int8", "int16", "int32", "int64", "float32", "float64", "complex64", "complex128",
		"any", "error", "map", "chan", "func", "interface", "struct",
	)
	javaGoCollectionTypes = set("List", "Set", "Collection", "Iterable", "Map", "Queue", "Deque", "Stream")
	javaGoOptionalTypes   = set("Optional")
)

var (
	Java = &Spec{
		Name:             "java",
		DisplayName:      "Java",
		Extensions:       []string{".java"},
		ProjectMarkers:   []string{"pom.xml", "build.gradle", "build.gradle.kts"},
		PackageSeparator: ".",
		BuiltinTypes:     javaGoBuiltinTypes,
		CollectionTypes:  javaGoCollectionTypes,
		OptionalTypes:    javaGoOptionalTypes,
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
)

// registry orders languages in help, error text and detection.
var registry = []*Spec{Java, Go}

// All returns the registered languages in registration order. Callers must
// not modify the result.
func All() []*Spec { return registry }

// Register adds s until the returned function is called. It lets tests
// exercise registry-driven plumbing with a language that lacks optional
// support; it is not safe for concurrent use with lookups.
func Register(s *Spec) (unregister func()) {
	registry = append(slices.Clip(registry), s)
	return func() {
		registry = slices.DeleteFunc(slices.Clone(registry), func(registered *Spec) bool { return registered == s })
	}
}

// ByName returns the language called name, or nil.
func ByName(name string) *Spec {
	for _, s := range registry {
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
