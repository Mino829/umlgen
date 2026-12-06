// Package csharp converts C# declarations into umlgen's language-neutral model
// with the official Tree-sitter C# grammar. It reads source bytes only: no
// project file, build property, SDK or referenced assembly is consulted; only
// the location of project files groups files into compilations.
package csharp

import (
	"bytes"
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"
	tree_sitter_c_sharp "github.com/tree-sitter/tree-sitter-c-sharp/bindings/go"

	"github.com/Mino829/umlgen/internal/language/langspec"
	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/scanner"
)

// SchemaVersion identifies the persisted C# source-unit syntax model.
const SchemaVersion = "csharp-tree-sitter-v9"

// Diagnostic codes for syntax the parser records but does not apply.
const (
	// An extern alias names an assembly reference from the project file.
	DiagnosticExternAlias = "unsupported-extern-alias"
	// Declarations of every #if/#elif/#else branch are kept because the
	// conditional compilation symbols are not known.
	DiagnosticConditional = "unevaluated-preprocessor-conditional"
	// A conditional the grammar cannot read where it stands, such as one in
	// a base list or expression, is read with its first branch only.
	DiagnosticConditionalFirstBranch = "first-branch-preprocessor-conditional"
)

// ParseFile parses one C# file.
func ParseFile(path string) (*model.SourceUnit, error) {
	source, err := scanner.ReadSource(path)
	if err != nil {
		return nil, err
	}
	return ParseSource(path, source)
}

// ParseSource parses C# source supplied by the caller. The result depends on
// the content only, so it can be cached by content hash.
func ParseSource(path string, source []byte) (*model.SourceUnit, error) {
	unit := model.NewSourceUnit(langspec.CSharp.Name, path, source)
	tree, parsed, assumed, err := parseTree(source)
	if err != nil {
		return unit, err
	}
	defer tree.Close()
	root := tree.RootNode()
	if root.HasError() {
		span, err := syntaxError(root, parsed)
		unit.Diagnostics = append(unit.Diagnostics, model.SourceDiagnostic{Code: "syntax-error", Span: span})
		return unit, err
	}
	unit.Diagnostics = append(unit.Diagnostics, assumed...)
	p := fileParser{source: parsed, path: path, unit: unit}
	p.declarations(root, "")
	switch {
	case len(unit.Types) != 0:
		unit.Package.Name = unit.Types[0].Package
		unit.Package.Span = p.namespaceSpans[unit.Types[0].Package]
	case len(p.namespaces) != 0:
		unit.Package.Name = p.namespaces[0]
		unit.Package.Span = p.namespaceSpans[p.namespaces[0]]
	}
	for i := range unit.Types {
		unit.Types[i].Imports = unit.Imports
	}
	return unit, nil
}

// parseTree parses source and returns the tree with the text it was parsed
// from: source itself, or a copy in which unknownSyntax and firstBranches
// blanked what the grammar does not know, with a diagnostic for each
// conditional firstBranches reduced. Offsets and lines are the same in both.
func parseTree(source []byte) (*sitter.Tree, []byte, []model.SourceDiagnostic, error) {
	parser := sitter.NewParser()
	defer parser.Close()
	if err := parser.SetLanguage(sitter.NewLanguage(tree_sitter_c_sharp.Language())); err != nil {
		return nil, nil, nil, fmt.Errorf("initialize C# parser: %w", err)
	}
	tree := parser.Parse(source, nil)
	if tree == nil {
		return nil, nil, nil, fmt.Errorf("Tree-sitter returned no syntax tree")
	}
	parsed := source
	var assumed []model.SourceDiagnostic
	for _, patch := range []func(*sitter.Node, []byte) ([]byte, []model.SourceDiagnostic){unknownSyntax, firstBranches} {
		if !tree.RootNode().HasError() {
			break
		}
		patched, diagnostics := patch(tree.RootNode(), parsed)
		if patched == nil {
			continue
		}
		tree.Close()
		if tree = parser.Parse(patched, nil); tree == nil {
			return nil, nil, nil, fmt.Errorf("Tree-sitter returned no syntax tree")
		}
		parsed, assumed = patched, append(assumed, diagnostics...)
	}
	return tree, parsed, assumed, nil
}

// blank replaces source[start:end] by spaces, keeping line breaks.
func blank(source []byte, start, end uint) {
	for b := start; b < end; b++ {
		if source[b] != '\n' && source[b] != '\r' {
			source[b] = ' '
		}
	}
}

// unknownSyntax returns a copy of source in which syntax the grammar parses
// as an error is replaced by spaces, or nil when there is none: the anti-
// constraint allows ref struct (C# 13), which the grammar reads as an error
// before a ref struct type constraint. Diagrams show no constraint, so it is
// blanked with the comma before it, or with its whole where clause when it
// is the clause's only constraint, which leaves the constraints a valid
// list. It is found in the parsed tree, so strings and comments never match;
// line breaks are kept, so offsets and lines do not change.
func unknownSyntax(root *sitter.Node, source []byte) ([]byte, []model.SourceDiagnostic) {
	var patched []byte
	var visit func(*sitter.Node)
	visit = func(node *sitter.Node) {
		if node.Kind() == "type_parameter_constraints_clause" {
			if start, end, ok := allowsRefStruct(node, source); ok {
				if patched == nil {
					patched = slices.Clone(source)
				}
				blank(patched, start, end)
				return
			}
		}
		for i := uint(0); i < node.ChildCount(); i++ {
			if child := node.Child(i); child.HasError() {
				visit(child)
			}
		}
	}
	visit(root)
	return patched, nil
}

// firstBranches returns a copy of source in which each conditional directive
// group (#if to #endif) that the grammar reads as an error is reduced to its
// first branch, with a DiagnosticConditionalFirstBranch for each, or nil when
// there is none. The grammar knows directives among declarations, members and
// statements, but a compiler reads them on any line, as in a base list or a
// call chain (generated protobuf code, MAUI startup). Keeping every branch
// there may join alternatives into invalid syntax; the first branch is the
// code compiled when the condition holds. The directive lines and the other
// branches are blanked, nested groups with them; line breaks are kept. The
// directives are tokens of the parsed tree, so strings and comments never
// match; unbalanced directives leave source unchanged.
func firstBranches(root *sitter.Node, source []byte) ([]byte, []model.SourceDiagnostic) {
	// A group's byte ranges to blank: its #if line, and from its first
	// #elif or #else line, or else its #endif line, to the end of #endif's.
	type group struct {
		directive       model.SourceSpan
		ifStart, ifEnd  uint
		restStart       uint
		hasRest, failed bool
		restEnd         uint
	}
	var stack, reduced []*group
	balanced := true
	var visit func(*sitter.Node)
	visit = func(node *sitter.Node) {
		for i := uint(0); i < node.ChildCount(); i++ {
			child := node.Child(i)
			kind := child.Kind()
			if child.IsNamed() || kind != "#if" && kind != "#elif" && kind != "#else" && kind != "#endif" {
				visit(child)
				continue
			}
			// A directive in an error, or beside one in its directive node.
			failed := node.IsError() || hasErrorChild(node)
			start, end := lineStart(source, child.StartByte()), lineEnd(source, child.StartByte())
			if kind == "#if" {
				stack = append(stack, &group{directive: nodeSpan(child), ifStart: start, ifEnd: end, failed: failed})
				continue
			}
			if len(stack) == 0 {
				balanced = false
				continue
			}
			top := stack[len(stack)-1]
			top.failed = top.failed || failed
			if !top.hasRest {
				top.restStart, top.hasRest = start, kind != "#endif"
			}
			if kind == "#endif" {
				top.restEnd = end
				stack = stack[:len(stack)-1]
				if top.failed {
					reduced = append(reduced, top)
				}
			}
		}
	}
	visit(root)
	if !balanced || len(stack) != 0 || len(reduced) == 0 {
		return nil, nil
	}
	patched := slices.Clone(source)
	var diagnostics []model.SourceDiagnostic
	for _, g := range reduced {
		blank(patched, g.ifStart, g.ifEnd)
		blank(patched, g.restStart, g.restEnd)
		// A group inside another's blanked branches is not read at all.
		if !slices.ContainsFunc(reduced, func(outer *group) bool { return outer.restStart < g.ifStart && g.ifStart < outer.restEnd }) {
			diagnostics = append(diagnostics, model.SourceDiagnostic{Code: DiagnosticConditionalFirstBranch, Span: g.directive})
		}
	}
	slices.SortFunc(diagnostics, func(a, b model.SourceDiagnostic) int { return a.Span.Start.Offset - b.Span.Start.Offset })
	return patched, diagnostics
}

func hasErrorChild(node *sitter.Node) bool {
	for i := uint(0); i < node.ChildCount(); i++ {
		if node.Child(i).IsError() {
			return true
		}
	}
	return false
}

// lineStart and lineEnd return the bounds of the line holding offset,
// without its line break.
func lineStart(source []byte, offset uint) uint {
	return uint(bytes.LastIndexByte(source[:offset], '\n') + 1)
}

func lineEnd(source []byte, offset uint) uint {
	if end := bytes.IndexByte(source[offset:], '\n'); end >= 0 {
		return offset + uint(end)
	}
	return uint(len(source))
}

// allowsRefStruct returns the byte range to blank for the allows ref struct
// anti-constraint of clause, a where clause, which must end it: an error
// holding only the word allows, followed by a ref struct constraint.
func allowsRefStruct(clause *sitter.Node, source []byte) (uint, uint, bool) {
	// The last three children, comments aside.
	var tail [3]*sitter.Node
	for i := uint(0); i < clause.ChildCount(); i++ {
		if child := clause.Child(i); child.Kind() != "comment" {
			tail = [3]*sitter.Node{tail[1], tail[2], child}
		}
	}
	separator, allows, constraint := tail[0], tail[1], tail[2]
	if separator == nil || !allows.IsError() || allows.ChildCount() != 1 || allows.Child(0).Utf8Text(source) != "allows" || constraint.Kind() != "type_parameter_constraint" {
		return 0, 0, false
	}
	if ref := constraint.NamedChild(0); ref == nil || ref.Kind() != "ref_type" || ref.NamedChildCount() != 1 || ref.NamedChild(0).Utf8Text(source) != "struct" {
		return 0, 0, false
	}
	switch separator.Kind() {
	case ",":
		return separator.StartByte(), constraint.EndByte(), true
	case ":":
		return clause.StartByte(), clause.EndByte(), true
	}
	return 0, 0, false
}

type fileParser struct {
	source []byte
	path   string
	unit   *model.SourceUnit
	// namespaces lists the declared namespace names in source order.
	namespaces     []string
	namespaceSpans map[string]model.SourceSpan
}

// declarations reads a compilation unit or namespace body. A file-scoped
// namespace declaration applies to the declarations that follow it.
func (p *fileParser) declarations(container *sitter.Node, namespace string) {
	current := namespace
	for i := uint(0); i < container.NamedChildCount(); i++ {
		child := container.NamedChild(i)
		switch kind := child.Kind(); kind {
		case "using_directive":
			p.using(child, current)
		case "extern_alias_directive":
			p.diagnose(DiagnosticExternAlias, child)
		case "file_scoped_namespace_declaration":
			current = qualify(namespace, renderType(child.ChildByFieldName("name"), p.source))
			p.declareNamespace(current, child)
		case "namespace_declaration":
			name := qualify(current, renderType(child.ChildByFieldName("name"), p.source))
			p.declareNamespace(name, child)
			if body := child.ChildByFieldName("body"); body != nil {
				p.declarations(body, name)
			}
		case "preproc_if", "preproc_elif", "preproc_else":
			if kind == "preproc_if" {
				p.diagnose(DiagnosticConditional, child)
			}
			p.declarations(child, current)
		default:
			if isTypeDeclaration(kind) {
				p.unit.Types = append(p.unit.Types, p.typeDeclaration(child, current, nil, nil, false)...)
			}
		}
	}
}

func (p *fileParser) declareNamespace(name string, node *sitter.Node) {
	if p.namespaceSpans == nil {
		p.namespaceSpans = make(map[string]model.SourceSpan)
	}
	if _, exists := p.namespaceSpans[name]; !exists {
		p.namespaces = append(p.namespaces, name)
		p.namespaceSpans[name] = nodeSpan(node)
	}
}

func (p *fileParser) diagnose(code string, node *sitter.Node) {
	p.unit.Diagnostics = append(p.unit.Diagnostics, model.SourceDiagnostic{Code: code, Span: nodeSpan(node)})
}

// using records a using directive of the namespace declaration scope. A
// namespace or static directive imports on demand (Wildcard); an alias
// directive declares Alias. A global directive, which only the compilation
// unit level holds, is marked Global for Link.
func (p *fileParser) using(node *sitter.Node, scope string) {
	imported := model.Import{Span: nodeSpan(node), Scope: scope}
	var target *sitter.Node
	for i := uint(0); i < node.ChildCount(); i++ {
		child := node.Child(i)
		switch {
		case child.Kind() == "global" && !child.IsNamed():
			imported.Global = true
		case child.Kind() == "static" && !child.IsNamed():
			imported.Static = true
		case node.FieldNameForChild(uint32(i)) == "name":
			imported.Alias = child.Utf8Text(p.source)
		case child.IsNamed() && child.Kind() != "comment":
			target = child
		}
	}
	if target == nil {
		return
	}
	imported.Name = renderType(target, p.source)
	imported.Wildcard = imported.Alias == ""
	p.unit.Imports = append(p.unit.Imports, imported)
}

func isTypeDeclaration(kind string) bool {
	switch kind {
	case "class_declaration", "struct_declaration", "interface_declaration", "enum_declaration",
		"record_declaration", "delegate_declaration":
		return true
	default:
		return false
	}
}

// typeDeclaration returns the declaration followed by its nested types.
// Nested types see the type parameters of every enclosing declaration.
func (p *fileParser) typeDeclaration(node *sitter.Node, namespace string, enclosing, enclosingParameters []string, inInterface bool) []model.Type {
	modifiers := modifierSet(node, p.source)
	fileLocal := p.fileLocal(node)
	t := model.Type{
		Package:    namespace,
		Name:       nodeText(node.ChildByFieldName("name"), p.source),
		Enclosing:  slices.Clone(enclosing),
		Kind:       typeKind(node),
		Visibility: visibility(modifiers),
		Abstract:   modifiers["abstract"],
		Sealed:     modifiers["sealed"],
		Partial:    modifiers["partial"],
		FileLocal:  fileLocal,
		Namesake:   fileLocal || p.conditional(node),
		Source:     p.path,
		Line:       line(node),
	}
	if t.Visibility == "" && !t.Partial {
		t.Visibility = DefaultTypeVisibility(len(enclosing) != 0, inInterface)
	}
	if node.Kind() == "record_declaration" && hasToken(node, "struct") {
		t.Stereotypes = append(t.Stereotypes, "struct")
	}
	if modifiers["static"] {
		t.Stereotypes = append(t.Stereotypes, "static")
	}
	t.TypeParameterNames = slices.Clone(enclosingParameters)
	var parameterList *sitter.Node
	for i := uint(0); i < node.NamedChildCount(); i++ {
		child := node.NamedChild(i)
		switch child.Kind() {
		case "type_parameter_list":
			names, display := typeParameters(child, p.source)
			t.TypeParameters = display
			t.TypeParameterNames = append(t.TypeParameterNames, names...)
			t.Arity = len(names)
		case "base_list":
			p.baseList(&t, child)
		case "parameter_list":
			parameterList = child
		}
	}
	if node.Kind() == "delegate_declaration" {
		// A delegate type is a sealed class whose Invoke method has the
		// delegate's signature.
		t.Stereotypes = append(t.Stereotypes, "delegate")
		invoke := model.Method{Name: "Invoke", Visibility: model.Public, Parameters: p.parameters(parameterList, nil), Source: p.path, Line: line(node), TypeParameterNames: t.TypeParameterNames}
		if returns := node.ChildByFieldName("type"); returns != nil {
			invoke.ReturnType, invoke.ReturnReferenceText = typeTexts(returns, p.source)
		}
		t.Methods = append(t.Methods, invoke)
	} else if parameterList != nil {
		parameters := p.parameters(parameterList, nil)
		t.Methods = append(t.Methods, model.Method{
			Name: t.Name, Constructor: true, Visibility: model.Public,
			Parameters: parameters, Source: p.path, Line: line(parameterList),
			TypeParameterNames: t.TypeParameterNames,
		})
		if t.Kind == model.Record {
			// Only positional records also declare public properties.
			for _, parameter := range parameters {
				t.Fields = append(t.Fields, model.Field{Name: parameter.Name, Type: parameter.Type, TypeReferenceText: parameter.TypeReferenceText, Visibility: model.Public, Source: p.path, Line: parameter.Line})
			}
		}
	}
	var nested []*sitter.Node
	if body := node.ChildByFieldName("body"); body != nil {
		nested = p.members(&t, body)
	}
	result := []model.Type{t}
	scope := append(slices.Clone(enclosing), t.Name)
	for _, child := range nested {
		result = append(result, p.typeDeclaration(child, namespace, scope, t.TypeParameterNames, t.Kind == model.Interface)...)
	}
	return result
}

// DefaultTypeVisibility is the accessibility of a type declared without an
// access modifier: internal at namespace level, private when nested in a class
// or struct and public when nested in an interface.
func DefaultTypeVisibility(nested, inInterface bool) model.Visibility {
	switch {
	case inInterface:
		return model.Public
	case nested:
		return model.Private
	default:
		return model.Package
	}
}

func typeKind(node *sitter.Node) model.TypeKind {
	switch node.Kind() {
	case "struct_declaration":
		return model.Struct
	case "interface_declaration":
		return model.Interface
	case "enum_declaration":
		return model.Enum
	case "record_declaration":
		return model.Record
	default:
		return model.Class
	}
}

// baseList splits a base list by what its position proves. An interface lists
// only base interfaces and a struct only implemented interfaces. A class's
// first entry may be its base class or an interface, which Finalize decides
// from analysed declarations; later entries are interfaces. Enum bases are
// underlying integral types, not relations.
func (p *fileParser) baseList(t *model.Type, node *sitter.Node) {
	position := 0
	for i := uint(0); i < node.NamedChildCount(); i++ {
		entry := node.NamedChild(i)
		if entry.Kind() == "comment" {
			continue
		}
		if entry.Kind() == "primary_constructor_base_type" {
			entry = entry.ChildByFieldName("type")
		}
		reference := model.TypeReference{Name: renderType(entry, p.source), Source: p.path, Line: line(entry)}
		switch {
		case t.Kind == model.Enum:
		case t.Kind == model.Interface:
			t.Extends = append(t.Extends, reference)
		case t.Kind == model.Struct || slices.Contains(t.Stereotypes, "struct") || position > 0:
			t.Implements = append(t.Implements, reference)
		default:
			t.Extends = append(t.Extends, reference)
		}
		position++
	}
}

// members reads a type body and returns its nested type declarations.
func (p *fileParser) members(t *model.Type, body *sitter.Node) []*sitter.Node {
	var nested []*sitter.Node
	for i := uint(0); i < body.NamedChildCount(); i++ {
		child := body.NamedChild(i)
		switch kind := child.Kind(); kind {
		case "enum_member_declaration":
			if name := child.ChildByFieldName("name"); name != nil {
				t.EnumValues = append(t.EnumValues, name.Utf8Text(p.source))
			}
		case "field_declaration", "event_field_declaration":
			p.fields(t, child)
		case "property_declaration", "event_declaration":
			modifiers := modifierSet(child, p.source)
			field := model.Field{
				Name:       p.memberName(child),
				Visibility: memberVisibility(t, modifiers),
				Static:     modifiers["static"],
				Source:     p.path,
				Line:       line(child),
			}
			field.Type, field.TypeReferenceText = typeTexts(child.ChildByFieldName("type"), p.source)
			if kind == "property_declaration" && modifiers["partial"] {
				field.PartialMember = model.PartialMember{
					Signature:      strings.TrimPrefix(field.Name, "@"),
					Implementation: hasAccessorBody(child),
				}
			}
			t.Fields = append(t.Fields, field)
		case "method_declaration", "constructor_declaration", "operator_declaration",
			"conversion_operator_declaration", "indexer_declaration":
			t.Methods = append(t.Methods, p.method(t, child))
		case "extension_declaration":
			p.extension(t, child)
		case "preproc_if", "preproc_elif", "preproc_else":
			if kind == "preproc_if" {
				p.diagnose(DiagnosticConditional, child)
			}
			nested = append(nested, p.members(t, child)...)
		default:
			if isTypeDeclaration(kind) {
				nested = append(nested, child)
			}
		}
	}
	return nested
}

// fileLocal reports whether node, a type declaration, is a file-local type
// or lies in one.
func (p *fileParser) fileLocal(node *sitter.Node) bool {
	for ; node != nil; node = node.Parent() {
		if isTypeDeclaration(node.Kind()) && modifierSet(node, p.source)["file"] {
			return true
		}
	}
	return false
}

// conditional reports whether node lies in a conditional compilation
// branch, which another branch may declare again under the same name.
func (p *fileParser) conditional(node *sitter.Node) bool {
	for ; node != nil; node = node.Parent() {
		if kind := node.Kind(); kind == "preproc_if" || kind == "preproc_elif" || kind == "preproc_else" {
			return true
		}
	}
	return false
}

// extension reads a C# 14 extension block, whose members the enclosing static
// class declares. Each member takes the receiver as its first parameter, as
// the static member it compiles to does, so a property becomes a method like
// an indexer; an operator already takes it among its operands.
func (p *fileParser) extension(t *model.Type, node *sitter.Node) {
	block := model.Type{Name: t.Name, Kind: t.Kind, TypeParameterNames: t.TypeParameterNames}
	var receiver []model.Parameter
	var body *sitter.Node
	for i := uint(0); i < node.NamedChildCount(); i++ {
		switch child := node.NamedChild(i); child.Kind() {
		case "type_parameter_list":
			names, _ := typeParameters(child, p.source)
			block.TypeParameterNames = append(slices.Clone(t.TypeParameterNames), names...)
		case "receiver_parameter":
			receiver = []model.Parameter{{
				Name: nodeText(child.ChildByFieldName("name"), p.source),
				Type: renderType(child.ChildByFieldName("type"), p.source),
				Line: line(child),
			}}
		case "extension_body":
			body = child
		}
	}
	if body == nil {
		return
	}
	p.members(&block, body)
	members := slices.Grow(block.Methods, len(block.Fields))
	for _, property := range block.Fields {
		members = append(members, model.Method{
			Name: property.Name, ReturnType: property.Type, Visibility: property.Visibility, Static: property.Static,
			Source: property.Source, Line: property.Line, TypeParameterNames: block.TypeParameterNames,
			PartialMember: property.PartialMember,
		})
	}
	slices.SortStableFunc(members, func(a, b model.Method) int { return cmp.Compare(a.Line, b.Line) })
	for _, member := range members {
		if !strings.HasPrefix(member.Name, "operator ") && !strings.HasSuffix(member.Name, " operator") {
			member.Parameters = append(slices.Clip(receiver), member.Parameters...)
		}
		t.Methods = append(t.Methods, member)
	}
}

func (p *fileParser) fields(t *model.Type, node *sitter.Node) {
	modifiers := modifierSet(node, p.source)
	for i := uint(0); i < node.NamedChildCount(); i++ {
		declaration := node.NamedChild(i)
		if declaration.Kind() != "variable_declaration" {
			continue
		}
		fieldType, fieldReference := typeTexts(declaration.ChildByFieldName("type"), p.source)
		for j := uint(0); j < declaration.NamedChildCount(); j++ {
			declarator := declaration.NamedChild(j)
			if declarator.Kind() != "variable_declarator" {
				continue
			}
			// A declarator the grammar reads as a tuple pattern has no name
			// and declares no field.
			name := declarator.ChildByFieldName("name")
			if name == nil {
				continue
			}
			t.Fields = append(t.Fields, model.Field{
				Name:              name.Utf8Text(p.source),
				Type:              fieldType,
				TypeReferenceText: fieldReference,
				Visibility:        memberVisibility(t, modifiers),
				Static:            modifiers["static"] || modifiers["const"],
				Source:            p.path,
				Line:              line(node),
			})
		}
	}
}

func (p *fileParser) method(t *model.Type, node *sitter.Node) model.Method {
	modifiers := modifierSet(node, p.source)
	m := model.Method{
		Visibility:         memberVisibility(t, modifiers),
		Static:             modifiers["static"],
		Source:             p.path,
		Line:               line(node),
		TypeParameterNames: t.TypeParameterNames,
	}
	var parameters *sitter.Node
	for i := uint(0); i < node.NamedChildCount(); i++ {
		child := node.NamedChild(i)
		switch child.Kind() {
		case "parameter_list", "bracketed_parameter_list":
			parameters = child
		case "type_parameter_list":
			names, display := typeParameters(child, p.source)
			m.TypeParameters = display
			m.TypeParameterNames = append(slices.Clone(t.TypeParameterNames), names...)
		}
	}
	switch node.Kind() {
	case "constructor_declaration":
		m.Name, m.Constructor = t.Name, true
	case "operator_declaration":
		m.Name = "operator " + nodeText(node.ChildByFieldName("operator"), p.source)
		m.ReturnType, m.ReturnReferenceText = typeTexts(node.ChildByFieldName("type"), p.source)
	case "conversion_operator_declaration":
		conversion := "implicit"
		if hasToken(node, "explicit") {
			conversion = "explicit"
		}
		m.Name = conversion + " operator"
		m.ReturnType, m.ReturnReferenceText = typeTexts(node.ChildByFieldName("type"), p.source)
	case "indexer_declaration":
		m.Name = "this"
		m.ReturnType, m.ReturnReferenceText = typeTexts(node.ChildByFieldName("type"), p.source)
	default:
		m.Name = p.memberName(node)
		m.ReturnType, m.ReturnReferenceText = typeTexts(node.ChildByFieldName("returns"), p.source)
		hasBody := node.ChildByFieldName("body") != nil
		m.Abstract = modifiers["abstract"] || t.Kind == model.Interface && !hasBody && !m.Static
	}
	if modifiers["partial"] && (node.Kind() == "method_declaration" || node.Kind() == "indexer_declaration") {
		var signature strings.Builder
		signature.WriteString(strings.TrimPrefix(m.Name, "@"))
		signature.WriteByte('`')
		signature.WriteString(strconv.Itoa(len(m.TypeParameterNames) - len(t.TypeParameterNames)))
		m.Parameters = p.parameters(parameters, &signature)
		m.PartialMember = model.PartialMember{
			Signature:      signature.String(),
			Implementation: node.ChildByFieldName("body") != nil || hasAccessorBody(node),
		}
	} else {
		m.Parameters = p.parameters(parameters, nil)
	}
	return m
}

// A partial property or indexer is implemented by an expression or by at
// least one accessor with a body. A semicolon-only accessor is a declaration.
func hasAccessorBody(node *sitter.Node) bool {
	if value := node.ChildByFieldName("value"); value != nil && value.Kind() == "arrow_expression_clause" {
		return true
	}
	accessors := node.ChildByFieldName("accessors")
	for i := uint(0); accessors != nil && i < accessors.NamedChildCount(); i++ {
		if accessors.NamedChild(i).ChildByFieldName("body") != nil {
			return true
		}
	}
	return false
}

// memberName qualifies an explicit interface member implementation with its
// interface, as in IDisposable.Dispose.
func (p *fileParser) memberName(node *sitter.Node) string {
	name := nodeText(node.ChildByFieldName("name"), p.source)
	for i := uint(0); i < node.NamedChildCount(); i++ {
		if child := node.NamedChild(i); child.Kind() == "explicit_interface_specifier" {
			for j := uint(0); j < child.NamedChildCount(); j++ {
				if part := child.NamedChild(j); part.Kind() != "comment" {
					return renderType(part, p.source) + "." + name
				}
			}
		}
	}
	return name
}

// parameters reads a parameter list. The grammar places the type and name of
// a params parameter directly on the list instead of a parameter node.
func (p *fileParser) parameters(list *sitter.Node, signature *strings.Builder) []model.Parameter {
	if list == nil {
		return nil
	}
	var result []model.Parameter
	add := func(name, typ, site *sitter.Node, modifiers string) {
		if signature != nil {
			signature.WriteByte(';')
		}
		if site.Kind() == "parameter" {
			var display strings.Builder
			for i := uint(0); i < site.NamedChildCount(); i++ {
				child := site.NamedChild(i)
				if child.Kind() != "modifier" {
					continue
				}
				text := child.Utf8Text(p.source)
				if display.Len() != 0 {
					display.WriteByte(' ')
				}
				display.WriteString(text)
				if signature != nil {
					switch text {
					case "ref", "in", "out", "readonly":
						signature.WriteString(text)
						signature.WriteByte(' ')
					}
				}
			}
			modifiers = display.String()
		}
		typeName, reference := typeTexts(typ, p.source)
		result = append(result, model.Parameter{Name: name.Utf8Text(p.source), Type: typeName, TypeReferenceText: reference, Line: line(site), Modifiers: modifiers})
		if signature != nil {
			// Tuple labels are display text, not part of a parameter's type identity.
			if reference != "" {
				signature.WriteString(reference)
			} else {
				signature.WriteString(typeName)
			}
		}
	}
	var pendingType *sitter.Node
	for i := uint(0); i < list.ChildCount(); i++ {
		child := list.Child(i)
		switch list.FieldNameForChild(uint32(i)) {
		case "type":
			pendingType = child
			continue
		case "name":
			if pendingType != nil {
				add(child, pendingType, pendingType, "params")
				pendingType = nil
			}
			continue
		}
		if child.Kind() != "parameter" {
			continue
		}
		name, typ := child.ChildByFieldName("name"), child.ChildByFieldName("type")
		if name == nil || typ == nil {
			continue
		}
		add(name, typ, child, "")
	}
	return result
}

// typeParameters returns the parameter names and their display, which keeps
// variance annotations: <in TKey, out TValue>.
func typeParameters(list *sitter.Node, source []byte) ([]string, string) {
	var names, display []string
	for i := uint(0); i < list.NamedChildCount(); i++ {
		parameter := list.NamedChild(i)
		if parameter.Kind() != "type_parameter" {
			continue
		}
		name := nodeText(parameter.ChildByFieldName("name"), source)
		names = append(names, name)
		switch {
		case hasToken(parameter, "in"):
			display = append(display, "in "+name)
		case hasToken(parameter, "out"):
			display = append(display, "out "+name)
		default:
			display = append(display, name)
		}
	}
	return names, "<" + strings.Join(display, ", ") + ">"
}

func modifierSet(node *sitter.Node, source []byte) map[string]bool {
	result := map[string]bool{}
	for i := uint(0); i < node.NamedChildCount(); i++ {
		if child := node.NamedChild(i); child.Kind() == "modifier" {
			result[child.Utf8Text(source)] = true
		}
	}
	return result
}

// visibility maps declared accessibility; internal is assembly-wide, shown
// with the package symbol. It is empty without an access modifier.
func visibility(modifiers map[string]bool) model.Visibility {
	switch {
	case modifiers["public"]:
		return model.Public
	case modifiers["protected"]:
		// protected, protected internal and private protected.
		return model.Protected
	case modifiers["internal"]:
		return model.Package
	case modifiers["private"], modifiers["file"]:
		return model.Private
	default:
		return ""
	}
}

func memberVisibility(owner *model.Type, modifiers map[string]bool) model.Visibility {
	if declared := visibility(modifiers); declared != "" {
		return declared
	}
	if owner.Kind == model.Interface {
		return model.Public
	}
	return model.Private
}

func hasToken(node *sitter.Node, token string) bool {
	for i := uint(0); i < node.ChildCount(); i++ {
		if child := node.Child(i); !child.IsNamed() && child.Kind() == token {
			return true
		}
	}
	return false
}

// renderType spells a type from its syntax, dropping comments and global::,
// normalizing spacing and retaining tuple labels as in (Count: int, Last: Item).
func renderType(node *sitter.Node, source []byte) string {
	if node == nil {
		return ""
	}
	var text strings.Builder
	writeType(&text, node, nil, source, true)
	return strings.TrimSpace(text.String())
}

// typeTexts returns a member type's display spelling and, when tuple element
// labels make it differ, the label-free spelling relationships read; it is
// empty otherwise.
func typeTexts(node *sitter.Node, source []byte) (display, reference string) {
	display = renderType(node, source)
	if node == nil || !strings.Contains(display, ": ") {
		return display, ""
	}
	var text strings.Builder
	writeType(&text, node, nil, source, false)
	return display, strings.TrimSpace(text.String())
}

// writeType appends node's spelling; next is the sibling that follows node.
func writeType(text *strings.Builder, node, next *sitter.Node, source []byte, tupleLabels bool) {
	if node == nil {
		return
	}
	switch node.Kind() {
	case "comment":
		return
	case "tuple_element":
		if tupleLabels {
			if name := node.ChildByFieldName("name"); name != nil {
				text.WriteString(name.Utf8Text(source))
				text.WriteString(": ")
			}
		}
		writeType(text, node.ChildByFieldName("type"), nil, source, tupleLabels)
		return
	case "alias_qualified_name":
		if alias := node.ChildByFieldName("alias"); alias != nil && alias.Utf8Text(source) == "global" {
			writeType(text, node.ChildByFieldName("name"), nil, source, tupleLabels)
			return
		}
	}
	if node.ChildCount() == 0 {
		token := node.Utf8Text(source)
		text.WriteString(token)
		// Separate a keyword from the type that follows it (ref readonly T),
		// and a comma from the next element but not from an array rank's.
		if next != nil && next.IsNamed() && token == "," ||
			next != nil && !node.IsNamed() && isWord(token) && (next.IsNamed() || isWord(next.Kind())) {
			text.WriteByte(' ')
		}
		return
	}
	// One cursor pass lists the children; indexed and sibling lookups rescan
	// the parent for every child.
	cursor := node.Walk()
	children := node.Children(cursor)
	cursor.Close()
	for i := range children {
		var following *sitter.Node
		if i+1 < len(children) {
			following = &children[i+1]
		}
		writeType(text, &children[i], following, source, tupleLabels)
	}
}

// nodeText returns node's source text, or "" for a field the grammar left out.
func nodeText(node *sitter.Node, source []byte) string {
	if node == nil {
		return ""
	}
	return node.Utf8Text(source)
}

func isWord(token string) bool {
	for _, r := range token {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '_') {
			return false
		}
	}
	return token != ""
}

func qualify(namespace, name string) string {
	if namespace == "" {
		return name
	}
	return namespace + "." + name
}

func line(node *sitter.Node) int {
	return int(node.StartPosition().Row) + 1
}

func nodeSpan(node *sitter.Node) model.SourceSpan {
	start, end := node.StartPosition(), node.EndPosition()
	return model.SourceSpan{
		Start: model.SourcePosition{Offset: int(node.StartByte()), Line: int(start.Row) + 1, Column: int(start.Column) + 1},
		End:   model.SourcePosition{Offset: int(node.EndByte()), Line: int(end.Row) + 1, Column: int(end.Column) + 1},
	}
}

func syntaxError(root *sitter.Node, source []byte) (model.SourceSpan, error) {
	var find func(*sitter.Node) *sitter.Node
	find = func(node *sitter.Node) *sitter.Node {
		if node.IsError() || node.IsMissing() {
			return node
		}
		for i := uint(0); i < node.ChildCount(); i++ {
			if bad := find(node.Child(i)); bad != nil {
				return bad
			}
		}
		return nil
	}
	if bad := find(root); bad != nil {
		snippet := strings.TrimSpace(bad.Utf8Text(source))
		if len(snippet) > 80 {
			snippet = snippet[:80] + "..."
		}
		return nodeSpan(bad), fmt.Errorf("C# syntax error at line %d near %q", bad.StartPosition().Row+1, snippet)
	}
	return nodeSpan(root), fmt.Errorf("C# syntax error")
}

// RecoverDeclaredPackage returns the namespace of a file that declares exactly
// one, in an intact file-scoped or single non-nested block declaration, and no
// type outside it. Otherwise the namespace cannot be identified.
func RecoverDeclaredPackage(source []byte) string {
	tree, parsed, _, err := parseTree(source)
	if err != nil {
		return ""
	}
	defer tree.Close()
	root := tree.RootNode()
	name, fileScoped := "", false
	for i := uint(0); i < root.NamedChildCount(); i++ {
		child := root.NamedChild(i)
		switch kind := child.Kind(); kind {
		case "comment", "using_directive", "extern_alias_directive", "attribute_list":
			if child.HasError() && containsToken(child, "namespace") {
				return ""
			}
		case "file_scoped_namespace_declaration", "namespace_declaration":
			nameNode := child.ChildByFieldName("name")
			if name != "" || nameNode == nil || nameNode.HasError() || nameNode.IsMissing() {
				return ""
			}
			name = renderType(nameNode, parsed)
			fileScoped = kind == "file_scoped_namespace_declaration"
			// A malformed body may hide a nested namespace declaration.
			if body := child.ChildByFieldName("body"); body != nil && (containsKind(body, "namespace_declaration") || body.HasError() && containsToken(body, "namespace")) {
				return ""
			}
		default:
			if !fileScoped && isTypeDeclaration(kind) || child.HasError() && containsToken(child, "namespace") {
				return ""
			}
		}
	}
	return name
}

func containsToken(node *sitter.Node, token string) bool {
	if !node.IsNamed() && node.Kind() == token {
		return true
	}
	for i := uint(0); i < node.ChildCount(); i++ {
		if containsToken(node.Child(i), token) {
			return true
		}
	}
	return false
}

func containsKind(node *sitter.Node, kind string) bool {
	for i := uint(0); i < node.NamedChildCount(); i++ {
		child := node.NamedChild(i)
		if child.Kind() == kind || strings.HasPrefix(child.Kind(), "preproc_") && containsKind(child, kind) {
			return true
		}
	}
	return false
}
