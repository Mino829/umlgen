package model

import (
	"strconv"
	"strings"
)

type Visibility string

const (
	Public    Visibility = "public"
	Protected Visibility = "protected"
	Private   Visibility = "private"
	Package   Visibility = "package"
)

type TypeKind string

const (
	Class      TypeKind = "class"
	Struct     TypeKind = "struct"
	Interface  TypeKind = "interface"
	Annotation TypeKind = "annotation"
	Enum       TypeKind = "enum"
	Record     TypeKind = "record"
	// Alias preserves declaration identity without projecting a class or expanding its target.
	Alias TypeKind = "alias"
)

type Project struct {
	Types []Type
}

type ChangeKind string

const (
	Unchanged ChangeKind = ""
	Added     ChangeKind = "added"
	Modified  ChangeKind = "modified"
	Deleted   ChangeKind = "deleted"
)

type Import struct {
	Name     string
	Alias    string
	Wildcard bool
	Static   bool
	// Span covers the import declaration (Java, Kotlin), import spec (Go) or
	// using directive (C#). Alias preserves Go's explicit name, including "."
	// and "_", the name a C# using alias directive declares, or the name a
	// Kotlin `import a.B as C` binds.
	Span SourceSpan
	// Scope is the full name of the C# namespace declaration containing the
	// using directive; empty at compilation-unit level and for other languages.
	Scope string `json:",omitempty"`
	// Global marks a C# global using directive (empty Scope), a using
	// directive of every file of its compilation. The C# Link copies it into
	// the Imports of every unit of the compilation and their types, where it
	// binds names but is no import of the file's own namespaces.
	Global bool `json:",omitempty"`
	// TypeScript records one Import per binding: Name is the module specifier,
	// Alias the local (or, with Export, the exported) name, Symbol the
	// exported name it binds ("default" included) and Wildcard a namespace
	// (import * as ns, export *). Export marks an export declaration; with an
	// empty Name it exports the local declaration Symbol as Alias.
	Symbol string `json:",omitempty"`
	Export bool   `json:",omitempty"`
	// Path is the analysed file a TypeScript specifier names, bound with the
	// filesystem or Git snapshot; it is empty for packages outside the project.
	// After Link, a type's Imports are resolved bindings whose Alias is a
	// local reference and Name the declaration's qualified name; an external
	// binding has an empty Path, the specifier as Name and Symbol as above.
	Path string `json:"-"`
	// PythonStar holds the linked bindings of a wildcard import from an analysed module.
	PythonStar *PythonStarImport `json:"-"`
}

type PythonStarImport struct {
	Bindings map[string]string
}

// WildcardTarget returns the qualified reference bound by this wildcard import.
func (i Import) WildcardTarget(reference string) string {
	if i.PythonStar == nil {
		return i.Name + "." + reference
	}
	head, _, _ := strings.Cut(reference, ".")
	if target := i.PythonStar.Bindings[head]; target != "" {
		return target + reference[len(head):]
	}
	return ""
}

// AliasedImportName expands an explicit import alias at the head of a name.
func AliasedImportName(name string, imports []Import) string {
	head, _, _ := strings.Cut(name, ".")
	if head == "" {
		return name
	}
	for _, imported := range imports {
		if imported.Alias == head {
			return imported.Name + name[len(head):]
		}
	}
	return name
}

type Type struct {
	Package string
	// PackageName is the declared Go package name; Package becomes the import
	// path once bound, and the two may differ (example.com/m/v2 declares m).
	// Java leaves it empty.
	PackageName    string
	Name           string
	Enclosing      []string
	Kind           TypeKind
	Visibility     Visibility
	TypeParameters string
	Abstract       bool
	Final          bool
	Sealed         bool
	NonSealed      bool
	Imports        []Import `json:"-"`
	EnumValues     []string
	Fields         []Field
	Methods        []Method
	Extends        []TypeReference
	Implements     []TypeReference
	// TypeSet contains explicit Go interface type restrictions, not supertypes.
	TypeSet []TypeReference `json:",omitempty"`
	// GenericBases lists the Python bases Generic[...] and Protocol[...]. They
	// are neither inherited nor implemented, but their type arguments are
	// referenced from the type like those of any other supertype.
	GenericBases []TypeReference `json:",omitempty"`
	Source       string          `json:"-"`
	Line         int
	Change       ChangeKind
	// ImplementationMethods is derived by Go finalization only when explaining.
	ImplementationMethods []ImplementationMethod `json:"-"`
	// TypeParameterNames contains the declaration's in-scope type parameters,
	// including parameters inherited from enclosing Java declarations.
	TypeParameterNames []string
	// ReceiverOnly marks Go method projections awaiting a type declaration in
	// another source unit. It is not a declaration on its own.
	ReceiverOnly bool
	// Partial marks one part of a type declared in several places, a C#
	// partial type or a Kotlin expect or actual declaration; Finalize merges
	// the parts sharing a qualified name, possibly from several files.
	Partial bool `json:",omitempty"`
	// Namesake marks a declaration whose qualified name others may share
	// without conflict and without being merged: a C# type in a conditional
	// compilation branch, which another branch may declare again, or a
	// file-local (`file`) type, or a type nested in either.
	Namesake bool `json:",omitempty"`
	// FileLocal marks a C# file-local (`file`) type or a type nested in one.
	// Only references written in its own source file (Source) denote it, and
	// there it shadows the declarations of its name that are not file-local;
	// see relations.Denoted.
	FileLocal bool `json:",omitempty"`
	// Arity is the number of the type's own type parameters in languages
	// whose declarations of one name differ by it (langspec GenericArity).
	// QualifiedName ends with "`N" for a nonzero arity, as .NET metadata
	// names do, so Result and Result<T> stay distinct.
	Arity int `json:",omitempty"`
	// Stereotypes are language-specific declaration traits without a TypeKind,
	// rendered after the final and sealed stereotypes, such as C#'s static
	// classes and record structs or Kotlin's object, companion, data and value
	// classes.
	Stereotypes []string `json:",omitempty"`
	// Module identifies the declaring file for languages whose names are
	// file scoped (TypeScript): Package is its directory, and QualifiedName
	// starts with Module so equal names in sibling files stay distinct. A
	// TypeScript alias records a plain `type X = Y` target in Extends.
	Module string `json:"-"`
	// TypeConstraints is a trailing generic constraint clause, including its keyword. Display only.
	TypeConstraints string `json:",omitempty"`
}

func (t Type) QualifiedName() string {
	parts := append([]string{}, t.Enclosing...)
	parts = append(parts, t.Name)
	if t.Module != "" {
		parts = append([]string{t.Module}, parts...)
	} else if t.Package != "" {
		parts = append([]string{t.Package}, parts...)
	}
	name := strings.Join(parts, ".")
	if t.Arity != 0 {
		name += "`" + strconv.Itoa(t.Arity)
	}
	return name
}

// MethodSignatures visits displayed methods and the overload signatures that contribute relations.
func (t Type) MethodSignatures(yield func(Method) bool) {
	for _, method := range t.Methods {
		if !yield(method) {
			return
		}
		for _, overload := range method.Overloads {
			if !yield(overload) {
				return
			}
		}
	}
}

func (t Type) DisplayName() string {
	parts := append([]string{}, t.Enclosing...)
	parts = append(parts, t.Name)
	return strings.Join(parts, ".") + t.TypeParameters
}

// TypeReference locates an explicit parent or an inferred Go implementation.
type TypeReference struct {
	Name     string
	Source   string `json:"-"`
	Line     int
	Column   int `json:",omitempty"`
	Inferred bool
	// TypeArgumentReferenceText overrides Name for extracting type argument relationships.
	TypeArgumentReferenceText string `json:",omitempty"`
}

// ImplementationMethod locates a method used by syntactic interface matching.
type ImplementationMethod struct {
	Interface string
	Signature string
	Source    string
	Line      int
}

// PartialMember identifies a C# member with a possible separate definition
// and implementation.
type PartialMember struct {
	Signature      string
	Implementation bool
}

type Field struct {
	Name       string
	Type       string
	Visibility Visibility
	Static     bool
	Abstract   bool   `json:",omitempty"`
	Source     string `json:"-"`
	Line       int
	Column     int    `json:",omitempty"`
	Receiver   string `json:",omitempty"` // Extension receiver, used only for display.
	// InitializerCall is the outer call in an untyped Kotlin property's initializer or delegate.
	InitializerCall *PropertyCall `json:",omitempty"`
	// Inferred marks a type taken from an assigned value rather than declared;
	// its relations keep Evidence.Inferred.
	Inferred bool `json:",omitempty"`
	// TypeReferenceText overrides Type only for relationship extraction.
	TypeReferenceText string `json:",omitempty"`

	// IndexSignature describes a value that can occur at any number of keys.
	IndexSignature bool `json:",omitempty"`
	// Readonly marks a member that cannot be reassigned, such as a TypeScript
	// readonly property, parameter property or index signature.
	Readonly bool `json:",omitempty"`

	PartialMember PartialMember `json:",omitzero"`
}

type PropertyCall struct {
	Name      string
	Receiver  string `json:",omitempty"`
	Delegated bool   `json:",omitempty"`
	Infix     bool   `json:",omitempty"`
}

type Method struct {
	Name            string
	ReturnType      string
	Parameters      []Parameter
	Visibility      Visibility
	Constructor     bool
	Static          bool
	Abstract        bool
	PointerReceiver bool
	Infix           bool   `json:",omitempty"`
	Receiver        string `json:",omitempty"` // Extension receiver.
	Source          string `json:"-"`
	Line            int
	// GoImports binds a Go signature to its own file, even after type parts merge.
	GoImports []Import `json:"-"`
	// TypeParameterNames is the complete parameter scope for this signature.
	// Go receiver parameters may rename, rather than extend, the type's scope.
	TypeParameterNames []string
	// TypeParameters is the method's own type parameter list as declared,
	// bounds included and delimiters in the language's spelling (<T extends
	// Base>, [T]); it is empty for a method without any. Display only.
	TypeParameters string `json:",omitempty"`
	// TypeConstraints is a trailing generic constraint clause, including its keyword. Display only.
	TypeConstraints string `json:",omitempty"`
	// ReturnReferenceText overrides ReturnType only for relationship extraction.
	ReturnReferenceText string `json:",omitempty"`
	// Overloads carry additional relationship evidence, not displayed members.
	Overloads []Method `json:",omitempty"`
	// Readonly is the assignment restriction on a function-valued property.
	Readonly bool `json:",omitempty"`

	PartialMember PartialMember `json:",omitzero"`
}

type Parameter struct {
	Name              string
	Type              string
	Line              int
	TypeReferenceText string `json:",omitempty"`
	Modifiers         string `json:",omitempty"` // Display only, in declaration order.
}
