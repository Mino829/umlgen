package model

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
)

// SourcePosition is physical: Offset is zero-based, Line and Column are
// one-based, and Column counts bytes rather than Unicode or UTF-16 characters.
type SourcePosition struct {
	Offset int
	Line   int
	Column int
}

// SourceSpan is a half-open byte range within its owning SourceUnit.
type SourceSpan struct {
	Start SourcePosition
	End   SourcePosition
}

type PackageDeclaration struct {
	Name string
	Span SourceSpan
}

// SourceDiagnostic records a parser limitation or syntax failure, not a
// conclusion about whether dependencies exist.
type SourceDiagnostic struct {
	Code string
	Span SourceSpan
}

// SourceUnit owns a file's syntax, including files without type declarations.
// Path and PackagePath are rebound per run; source bytes and ASTs are not kept.
// Types share this file's Imports for class relation analysis. Imports are
// persisted once at file scope, not once for every type.
type SourceUnit struct {
	Language    string
	Path        string `json:"-"`
	ContentHash string
	Span        SourceSpan
	Package     PackageDeclaration
	Imports     []Import
	Types       []Type
	Diagnostics []SourceDiagnostic
	PackagePath string `json:"-"`

	// KotlinFunctions are top-level signatures, used for inference but not drawn.
	KotlinFunctions []Method `json:",omitempty"`

	// PythonAll records a static __all__; nil means the exports are unknown.
	PythonAll []string `json:",omitzero"`

	// PackageContext is the transient Go module root, or the containing directory
	// when no module exists; for C#, the project directory delimiting the
	// file's compilation. The CLI carries Java source-root context separately.
	PackageContext string `json:"-"`
	// Compilations are rebound from project metadata after syntax cache lookup.
	Compilations    []*Compilation       `json:"-"`
	ProjectWarnings []CompilationWarning `json:"-"`
	// UnlinkedImports preserves source directives when linking is repeated.
	UnlinkedImports []Import `json:"-"`
}

// Compilation records a project in one view (working tree or commit).
// Its imports are shared read-only by all member source units.
type Compilation struct {
	Path    string // project file; empty for loose sources
	Imports []Import
}

type CompilationWarning struct {
	Path, Message string
	Line          int
}

func NewSourceUnit(language, path string, source []byte) *SourceUnit {
	hash := sha256.Sum256(source)
	end := SourcePosition{
		Offset: len(source),
		Line:   bytes.Count(source, []byte{'\n'}) + 1,
		Column: len(source) - bytes.LastIndexByte(source, '\n'),
	}
	return &SourceUnit{
		Language: language, Path: path, ContentHash: hex.EncodeToString(hash[:]),
		Span: SourceSpan{Start: SourcePosition{Line: 1, Column: 1}, End: end},
	}
}

// RebindPath restores transient declaration paths and file-scoped imports after
// a content cache hit at another path. Package context is applied separately.
func (u *SourceUnit) RebindPath(path string) {
	u.Path = path
	for i := range u.KotlinFunctions {
		u.KotlinFunctions[i].Source = path
	}
	goSource := u.Language == "go"
	for i := range u.Types {
		t := &u.Types[i]
		t.Source = path
		t.Imports = u.Imports
		for j := range t.Fields {
			t.Fields[j].Source = path
		}
		for j := range t.Methods {
			method := &t.Methods[j]
			method.Source = path
			if goSource {
				method.GoImports = u.Imports
			}
			for k := range method.Overloads {
				method.Overloads[k].Source = path
			}
		}
		for j := range t.Extends {
			t.Extends[j].Source = path
		}
		for j := range t.TypeSet {
			t.TypeSet[j].Source = path
		}
		for j := range t.Implements {
			t.Implements[j].Source = path
		}
	}
}
