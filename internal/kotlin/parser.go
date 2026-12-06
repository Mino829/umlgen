// Package kotlin converts Kotlin declarations into umlgen's language-neutral
// model with the fwcd Tree-sitter Kotlin grammar. Only source bytes are
// parsed; no Kotlin compiler, Gradle build or dependency is consulted.
package kotlin

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	tree_sitter_kotlin "github.com/fwcd/tree-sitter-kotlin/bindings/go"
	sitter "github.com/tree-sitter/go-tree-sitter"

	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/relations"
	"github.com/Mino829/umlgen/internal/scanner"
)

// SchemaVersion identifies the persisted Kotlin source-unit syntax model.
const SchemaVersion = "kotlin-tree-sitter-v6"

// ParseFile parses one Kotlin source file.
func ParseFile(path string) (*model.SourceUnit, error) {
	source, err := scanner.ReadSource(path)
	if err != nil {
		return nil, err
	}
	return ParseSource(path, source)
}

// ParseSource parses Kotlin source supplied by the caller. Top-level functions
// and type aliases are recorded for lookup but never drawn.
func ParseSource(path string, source []byte) (*model.SourceUnit, error) {
	unit := model.NewSourceUnit("kotlin", path, source)
	tree, err := parseTree(source)
	if err != nil {
		return unit, err
	}
	defer tree.Close()
	root := tree.RootNode()
	unit.Package = packageDeclaration(root, source)
	unit.Imports = importDeclarations(root, source)
	if root.HasError() {
		span, err := syntaxError(root, source)
		unit.Diagnostics = append(unit.Diagnostics, model.SourceDiagnostic{Code: "syntax-error", Span: span})
		return unit, err
	}
	p := parser{source: source, pkg: unit.Package.Name, path: path, imports: unit.Imports}
	for i := uint(0); i < root.NamedChildCount(); i++ {
		switch child := root.NamedChild(i); {
		case isTypeDeclaration(child.Kind()):
			unit.Types = append(unit.Types, p.parseType(child, nil, nil)...)
		case child.Kind() == "function_declaration":
			unit.KotlinFunctions = append(unit.KotlinFunctions, p.parseFunction(&model.Type{}, child))
		case child.Kind() == "type_alias":
			if alias, ok := p.parseAlias(child); ok {
				unit.Types = append(unit.Types, alias)
			}
		}
	}
	return unit, nil
}

func parseTree(source []byte) (*sitter.Tree, error) {
	parser := sitter.NewParser()
	defer parser.Close()
	if err := parser.SetLanguage(sitter.NewLanguage(tree_sitter_kotlin.Language())); err != nil {
		return nil, fmt.Errorf("initialize Kotlin parser: %w", err)
	}
	tree := parser.Parse(source, nil)
	if tree == nil {
		return nil, fmt.Errorf("Tree-sitter returned no syntax tree")
	}
	return tree, nil
}

// RecoverDeclaredPackage returns a package name only if the syntax tree has an
// intact package header preceded by nothing but comments and file annotations.
func RecoverDeclaredPackage(source []byte) string {
	tree, err := parseTree(source)
	if err != nil {
		return ""
	}
	defer tree.Close()
	root := tree.RootNode()
	var name string
	for i := uint(0); i < root.ChildCount(); i++ {
		child := root.Child(i)
		switch child.Kind() {
		case "line_comment", "multiline_comment", "shebang_line":
			continue
		case "file_annotation":
			if name == "" && !child.HasError() {
				continue
			}
			return ""
		case "package_header":
			identifier := firstChild(child, "identifier")
			if name != "" || child.HasError() || child.IsMissing() || identifier == nil {
				return ""
			}
			name = qualifiedIdentifier(identifier, source)
		default:
			if name == "" || child.HasError() && containsPackageSyntax(child, source) {
				return ""
			}
		}
	}
	return name
}

// containsPackageSyntax also matches "package" recovered as an identifier.
func containsPackageSyntax(node *sitter.Node, source []byte) bool {
	if node.Kind() == "package" || node.Kind() == "package_header" ||
		node.Kind() == "simple_identifier" && node.Utf8Text(source) == "package" {
		return true
	}
	for i := uint(0); i < node.ChildCount(); i++ {
		if containsPackageSyntax(node.Child(i), source) {
			return true
		}
	}
	return false
}

type parser struct {
	source  []byte
	pkg     string
	path    string
	imports []model.Import
}

func (p parser) text(node *sitter.Node) string { return node.Utf8Text(p.source) }

func (p parser) line(node *sitter.Node) int { return int(node.StartPosition().Row) + 1 }

// parseType converts a class, interface, object or companion object
// declaration and its nested declarations. enclosingParameters are the type
// parameters in scope, which only inner classes inherit.
func (p parser) parseType(node *sitter.Node, enclosing, enclosingParameters []string) []model.Type {
	modifiers := p.modifierWords(node)
	t := model.Type{
		Package:    p.pkg,
		Enclosing:  slices.Clone(enclosing),
		Kind:       model.Class,
		Visibility: visibility(modifiers),
		Abstract:   modifiers["abstract"],
		Final:      modifiers["final"],
		Sealed:     modifiers["sealed"],
		// The expect declaration and its actual ones, one per platform,
		// declare a single type.
		Partial: modifiers["expect"] || modifiers["actual"],
		Imports: p.imports,
		Source:  p.path,
		Line:    p.line(node),
	}
	if name := firstChild(node, "type_identifier"); name != nil {
		t.Name = p.text(name)
	}
	switch node.Kind() {
	case "object_declaration":
		t.Stereotypes = append(t.Stereotypes, "object")
	case "companion_object":
		t.Stereotypes = append(t.Stereotypes, "companion")
		if t.Name == "" {
			t.Name = "Companion"
		}
	default:
		switch {
		case hasToken(node, "interface"):
			t.Kind = model.Interface
		case hasToken(node, "enum") || modifiers["enum"]:
			t.Kind = model.Enum
		case modifiers["annotation"]:
			t.Kind = model.Annotation
		}
	}
	for _, stereotype := range []string{"data", "value"} {
		if modifiers[stereotype] {
			t.Stereotypes = append(t.Stereotypes, stereotype)
		}
	}
	if modifiers["inner"] {
		t.TypeParameterNames = slices.Clone(enclosingParameters)
	}
	if parameters := firstChild(node, "type_parameters"); parameters != nil {
		t.TypeParameters = typeText(parameters, p.source)
		t.TypeConstraints = p.typeConstraints(node)
		t.TypeParameterNames = append(t.TypeParameterNames, p.typeParameterNames(parameters)...)
	}

	body := firstChild(node, "class_body", "enum_class_body")
	constructor := firstChild(node, "primary_constructor")
	if constructor != nil {
		p.parsePrimaryConstructor(&t, constructor)
	}
	// Without a primary constructor, a class whose secondary constructors call
	// super(...) may name its superclass without parentheses, and an expect
	// class never calls one; Finalize then moves analysed interfaces to
	// Implements.
	bareIsAmbiguous := t.Kind == model.Class && (modifiers["expect"] || node.Kind() == "class_declaration" &&
		constructor == nil && body != nil && firstChild(body, "secondary_constructor") != nil)
	for i := uint(0); i < node.NamedChildCount(); i++ {
		specifier := node.NamedChild(i)
		if specifier.Kind() != "delegation_specifier" {
			continue
		}
		p.parseSupertype(&t, specifier, bareIsAmbiguous)
	}
	if body == nil {
		return []model.Type{t}
	}
	p.parseBody(&t, body)

	result := []model.Type{t}
	nested := append(slices.Clone(enclosing), t.Name)
	for i := uint(0); i < body.NamedChildCount(); i++ {
		child := body.NamedChild(i)
		if isTypeDeclaration(child.Kind()) {
			result = append(result, p.parseType(child, nested, t.TypeParameterNames)...)
		}
	}
	return result
}

// parseAlias records a typealias so that references naming it are told from
// unresolved ones; aliases are not drawn and create no relation. An actual
// typealias implements an expect class, which remains the declared type.
func (p parser) parseAlias(node *sitter.Node) (model.Type, bool) {
	modifiers := p.modifierWords(node)
	name := firstChild(node, "type_identifier")
	if name == nil || modifiers["actual"] {
		return model.Type{}, false
	}
	return model.Type{
		Package: p.pkg, Name: p.text(name), Kind: model.Alias, Visibility: visibility(modifiers),
		Imports: p.imports, Source: p.path, Line: p.line(node),
	}, true
}

// parseSupertype classifies one entry of `: Base(), Iface`. A constructor
// call names the superclass and `by` delegation an interface. Without either,
// an interface extends an interface, and a type that is initialized through a
// primary constructor, explicit or implicit, must call its superclass
// constructor, so the bare name is an interface.
func (p parser) parseSupertype(t *model.Type, specifier *sitter.Node, bareIsAmbiguous bool) {
	for i := uint(0); i < specifier.NamedChildCount(); i++ {
		child := specifier.NamedChild(i)
		switch child.Kind() {
		case "constructor_invocation":
			if name := firstChild(child, "user_type"); name != nil {
				t.Extends = append(t.Extends, p.reference(name))
			}
		case "explicit_delegation":
			if name := firstChild(child, "user_type"); name != nil {
				t.Implements = append(t.Implements, p.reference(name))
			}
		case "user_type":
			if t.Kind == model.Interface || bareIsAmbiguous {
				t.Extends = append(t.Extends, p.reference(child))
			} else {
				t.Implements = append(t.Implements, p.reference(child))
			}
		}
	}
}

func (p parser) reference(node *sitter.Node) model.TypeReference {
	return model.TypeReference{Name: typeText(node, p.source), Source: p.path, Line: p.line(node)}
}

// parsePrimaryConstructor records `val`/`var` parameters as properties and
// the constructor itself, except for annotation classes, which are never
// constructed.
func (p parser) parsePrimaryConstructor(t *model.Type, node *sitter.Node) {
	constructor := model.Method{
		Name: t.Name, Constructor: true, Visibility: p.constructorVisibility(t, node),
		Source: p.path, Line: p.line(node), TypeParameterNames: t.TypeParameterNames,
	}
	for i := uint(0); i < node.NamedChildCount(); i++ {
		parameter := node.NamedChild(i)
		if parameter.Kind() != "class_parameter" {
			continue
		}
		name, declared := firstChild(parameter, "simple_identifier"), p.typeAfterColon(parameter)
		if name == nil || declared == "" {
			continue
		}
		modifiers := p.modifierWords(parameter)
		if modifiers["vararg"] {
			declared += "..."
		}
		constructor.Parameters = append(constructor.Parameters, model.Parameter{Name: p.text(name), Type: declared, Line: p.line(parameter)})
		if firstChild(parameter, "binding_pattern_kind") != nil {
			t.Fields = append(t.Fields, model.Field{
				Name: p.text(name), Type: declared, Visibility: visibility(modifiers),
				Source: p.path, Line: p.line(parameter),
			})
		}
	}
	if t.Kind != model.Annotation {
		t.Methods = append(t.Methods, constructor)
	}
}

func (p parser) constructorVisibility(t *model.Type, node *sitter.Node) model.Visibility {
	if t.Kind == model.Enum {
		return model.Private
	}
	return visibility(p.modifierWords(node))
}

func (p parser) parseBody(t *model.Type, body *sitter.Node) {
	for i := uint(0); i < body.NamedChildCount(); i++ {
		child := body.NamedChild(i)
		switch child.Kind() {
		case "enum_entry":
			if name := firstChild(child, "simple_identifier"); name != nil {
				t.EnumValues = append(t.EnumValues, p.text(name))
			}
		case "property_declaration":
			p.parseProperty(t, child)
		case "function_declaration":
			t.Methods = append(t.Methods, p.parseFunction(t, child))
		case "secondary_constructor":
			t.Methods = append(t.Methods, model.Method{
				Name: t.Name, Constructor: true, Visibility: p.constructorVisibility(t, child),
				Parameters: p.parseParameters(firstChild(child, "function_value_parameters")),
				Source:     p.path, Line: p.line(child), TypeParameterNames: t.TypeParameterNames,
			})
		}
	}
}

// parseProperty records a member property; destructuring declares no property.
func (p parser) parseProperty(t *model.Type, node *sitter.Node) {
	variable := firstChild(node, "variable_declaration")
	if variable == nil {
		return
	}
	name := firstChild(variable, "simple_identifier")
	if name == nil {
		return
	}
	modifiers := p.modifierWords(node)
	abstract := modifiers["abstract"]
	if t.Kind == model.Interface {
		abstract = abstract || !hasPropertyGetterBody(node)
	}
	field := model.Field{
		Name:       p.text(name),
		Visibility: visibility(modifiers),
		Abstract:   abstract,
		Receiver:   p.extensionReceiver(node),
		Type:       p.typeAfterColon(variable),
		Source:     p.path,
		Line:       p.line(node),
	}
	if field.Type == "" {
		field.InitializerCall = p.propertyCall(node)
	}
	t.Fields = append(t.Fields, field)
}

// hasPropertyGetterBody recognizes both wrapped and inline accessor bodies.
func hasPropertyGetterBody(property *sitter.Node) bool {
	getter := firstChild(property, "getter")
	if getter == nil {
		for getter = property.NextNamedSibling(); getter != nil; getter = getter.NextNamedSibling() {
			if kind := getter.Kind(); kind != "line_comment" && kind != "multiline_comment" {
				break
			}
		}
		if getter == nil || getter.Kind() != "getter" {
			return false
		}
	}
	for i := uint(0); i < getter.ChildCount(); i++ {
		switch getter.Child(i).Kind() {
		case "function_body", "block", "=", "{":
			return true
		}
	}
	return false
}

// propertyCall considers only the immediate initializer or delegate expression.
func (p parser) propertyCall(property *sitter.Node) *model.PropertyCall {
	initializer, delegated := false, false
	for i := uint(0); i < property.ChildCount(); i++ {
		child := property.Child(i)
		switch child.Kind() {
		case "=", "by":
			initializer, delegated = true, child.Kind() == "by"
			continue
		case "property_delegate":
			initializer, delegated = true, true
			child = firstChild(child, "call_expression", "infix_expression")
		case "line_comment", "multiline_comment":
			continue
		}
		if !initializer {
			continue
		}
		if child != nil && child.Kind() == "call_expression" {
			callee := child.NamedChild(0)
			if last := p.qualifiedCallName(callee); last != nil {
				qualified, name := typeText(callee, p.source), p.text(last)
				receiver := strings.TrimSuffix(strings.TrimSuffix(qualified, name), ".")
				return &model.PropertyCall{Name: name, Receiver: receiver, Delegated: delegated}
			}
		}
		if child != nil && delegated && child.Kind() == "infix_expression" {
			var operands [3]*sitter.Node
			n := 0
			for j := uint(0); j < child.NamedChildCount() && n < len(operands); j++ {
				part := child.NamedChild(j)
				if part.Kind() != "line_comment" && part.Kind() != "multiline_comment" {
					operands[n] = part
					n++
				}
			}
			if n == len(operands) && operands[1].Kind() == "simple_identifier" && p.qualifiedCallName(operands[0]) != nil {
				return &model.PropertyCall{Name: p.text(operands[1]), Receiver: typeText(operands[0], p.source), Delegated: true, Infix: true}
			}
		}
		return nil
	}
	return nil
}

// qualifiedCallName returns the last identifier of a plain dotted callee.
func (p parser) qualifiedCallName(node *sitter.Node) *sitter.Node {
	switch node.Kind() {
	case "simple_identifier":
		return node
	case "navigation_expression":
		last := p.qualifiedCallName(node.NamedChild(0))
		for i := uint(1); last != nil && i < node.NamedChildCount(); i++ {
			child := node.NamedChild(i)
			switch child.Kind() {
			case "line_comment", "multiline_comment":
				continue
			case "navigation_suffix":
				if p.source[child.StartByte()] == '.' {
					last = firstChild(child, "simple_identifier")
					continue
				}
			}
			return nil
		}
		return last
	}
	return nil
}

func (p parser) extensionReceiver(node *sitter.Node) string {
	for i := uint(0); i < node.NamedChildCount(); i++ {
		child := node.NamedChild(i)
		switch child.Kind() {
		case "receiver_type", "user_type", "nullable_type", "parenthesized_type", "function_type", "not_nullable_type", "dynamic":
			return typeText(child, p.source)
		case "simple_identifier", "variable_declaration", "multi_variable_declaration":
			return ""
		}
	}
	return ""
}

func (p parser) parseFunction(t *model.Type, node *sitter.Node) model.Method {
	modifiers := p.modifierWords(node)
	m := model.Method{
		Visibility: visibility(modifiers),
		Abstract:   modifiers["abstract"] || t.Kind == model.Interface && firstChild(node, "function_body") == nil,
		Infix:      modifiers["infix"],
		Receiver:   p.extensionReceiver(node),
		Parameters: p.parseParameters(firstChild(node, "function_value_parameters")),
		ReturnType: p.typeAfterColon(node),
		Source:     p.path,
		Line:       p.line(node),
	}
	if name := firstChild(node, "simple_identifier"); name != nil {
		m.Name = p.text(name)
	}
	m.TypeParameterNames = t.TypeParameterNames
	if parameters := firstChild(node, "type_parameters"); parameters != nil {
		m.TypeParameters = typeText(parameters, p.source)
		m.TypeConstraints = p.typeConstraints(node)
		m.TypeParameterNames = append(slices.Clone(t.TypeParameterNames), p.typeParameterNames(parameters)...)
	}
	return m
}

// parseParameters reads function_value_parameters, where a parameter's
// modifiers such as vararg precede it as a sibling node.
func (p parser) parseParameters(parameters *sitter.Node) []model.Parameter {
	if parameters == nil {
		return nil
	}
	var result []model.Parameter
	vararg := false
	for i := uint(0); i < parameters.NamedChildCount(); i++ {
		child := parameters.NamedChild(i)
		switch child.Kind() {
		case "parameter_modifiers":
			vararg = strings.Contains(" "+strings.Join(strings.Fields(p.text(child)), " ")+" ", " vararg ")
			continue
		case "parameter":
			name, declared := firstChild(child, "simple_identifier"), p.typeAfterColon(child)
			if name != nil && declared != "" {
				if vararg {
					declared += "..."
				}
				result = append(result, model.Parameter{Name: p.text(name), Type: declared, Line: p.line(child)})
			}
		}
		vararg = false
	}
	return result
}

func (p parser) typeConstraints(node *sitter.Node) string {
	if constraints := firstChild(node, "type_constraints"); constraints != nil {
		return typeText(constraints, p.source)
	}
	return ""
}

func (p parser) typeParameterNames(parameters *sitter.Node) []string {
	var names []string
	for i := uint(0); i < parameters.NamedChildCount(); i++ {
		parameter := parameters.NamedChild(i)
		if parameter.Kind() != "type_parameter" {
			continue
		}
		if name := firstChild(parameter, "type_identifier"); name != nil {
			names = append(names, p.text(name))
		}
	}
	return names
}

// modifierWords returns the keyword modifiers of node, ignoring annotations,
// whose arguments may contain modifier-like words.
func (p parser) modifierWords(node *sitter.Node) map[string]bool {
	result := map[string]bool{}
	modifiers := firstChild(node, "modifiers")
	if modifiers == nil {
		return result
	}
	for i := uint(0); i < modifiers.NamedChildCount(); i++ {
		child := modifiers.NamedChild(i)
		switch child.Kind() {
		case "annotation", "line_comment", "multiline_comment":
			continue
		}
		for _, word := range strings.Fields(p.text(child)) {
			result[word] = true
		}
	}
	return result
}

// visibility maps Kotlin's default public visibility; module-wide internal
// is shown as package visibility, the nearest UML notation.
func visibility(modifiers map[string]bool) model.Visibility {
	switch {
	case modifiers["private"]:
		return model.Private
	case modifiers["protected"]:
		return model.Protected
	case modifiers["internal"]:
		return model.Package
	default:
		return model.Public
	}
}

func packageDeclaration(root *sitter.Node, source []byte) model.PackageDeclaration {
	header := firstChild(root, "package_header")
	if header == nil {
		return model.PackageDeclaration{}
	}
	identifier := firstChild(header, "identifier")
	if identifier == nil {
		return model.PackageDeclaration{}
	}
	return model.PackageDeclaration{Name: qualifiedIdentifier(identifier, source), Span: nodeSpan(header)}
}

func importDeclarations(root *sitter.Node, source []byte) []model.Import {
	var result []model.Import
	for i := uint(0); i < root.NamedChildCount(); i++ {
		list := root.NamedChild(i)
		if list.Kind() != "import_list" {
			continue
		}
		for j := uint(0); j < list.NamedChildCount(); j++ {
			header := list.NamedChild(j)
			if header.Kind() != "import_header" {
				continue
			}
			item := model.Import{Span: nodeSpan(header)}
			if identifier := firstChild(header, "identifier"); identifier != nil {
				item.Name = qualifiedIdentifier(identifier, source)
			}
			item.Wildcard = firstChild(header, "wildcard_import") != nil
			if alias := firstChild(header, "import_alias"); alias != nil {
				if name := firstChild(alias, "type_identifier", "simple_identifier"); name != nil {
					item.Alias = name.Utf8Text(source)
				}
			}
			result = append(result, item)
		}
	}
	return result
}

// qualifiedIdentifier joins identifier parts so comments and spacing around
// separators never become part of a package or import name.
func qualifiedIdentifier(node *sitter.Node, source []byte) string {
	var parts []string
	for i := uint(0); i < node.NamedChildCount(); i++ {
		if part := node.NamedChild(i); part.Kind() == "simple_identifier" {
			parts = append(parts, part.Utf8Text(source))
		}
	}
	return strings.Join(parts, ".")
}

// firstChild returns the first direct named child of one of kinds.
func firstChild(node *sitter.Node, kinds ...string) *sitter.Node {
	for i := uint(0); i < node.NamedChildCount(); i++ {
		if child := node.NamedChild(i); slices.Contains(kinds, child.Kind()) {
			return child
		}
	}
	return nil
}

func hasToken(node *sitter.Node, token string) bool {
	for i := uint(0); i < node.ChildCount(); i++ {
		if child := node.Child(i); !child.IsNamed() && child.Kind() == token {
			return true
		}
	}
	return false
}

// typeAfterColon spells the type after node's own colon, including the
// suspend modifier when the grammar puts it outside the function type node.
func (p parser) typeAfterColon(node *sitter.Node) string {
	colon := false
	prefix := ""
	for i := uint(0); i < node.ChildCount(); i++ {
		child := node.Child(i)
		if child.Kind() == ":" {
			colon = true
			continue
		}
		if !colon {
			continue
		}
		switch child.Kind() {
		case "type_modifiers":
			if hasToken(child, "suspend") || firstChild(child, "suspend", "suspend_modifier") != nil {
				prefix = "suspend "
			}
		case "suspend", "suspend_modifier":
			prefix = "suspend "
		case "annotation", "line_comment", "multiline_comment":
			continue
		case "user_type", "nullable_type", "function_type", "parenthesized_type", "not_nullable_type", "dynamic":
			return prefix + typeText(child, p.source)
		default:
			return ""
		}
	}
	return ""
}

var typeSpacing = strings.NewReplacer(
	" <", "<", "< ", "<", " >", ">", "> ", ">",
	" ,", ",", ", ", ", ",
	"( ", "(", " )", ")", " ?", "?",
	" . ", ".", " .", ".", ". ", ".",
)

// typeText spells a type without the annotations and comments inside it,
// such as @UnsafeVariance in Box<@UnsafeVariance T>, which name no type of
// the declaration. Spacing is normalized; function-type arrows keep one space
// each side.
func typeText(node *sitter.Node, source []byte) string {
	var spelled strings.Builder
	start := node.StartByte()
	var omit func(*sitter.Node)
	omit = func(parent *sitter.Node) {
		for i := uint(0); i < parent.ChildCount(); i++ {
			switch child := parent.Child(i); child.Kind() {
			case "annotation", "line_comment", "multiline_comment":
				spelled.Write(source[start:child.StartByte()])
				spelled.WriteByte(' ')
				start = child.EndByte()
			default:
				omit(child)
			}
		}
	}
	omit(node)
	spelled.Write(source[start:node.EndByte()])
	text := strings.ReplaceAll(strings.Join(strings.Fields(spelled.String()), " "), "->", "\x00")
	text = typeSpacing.Replace(text)
	text = strings.NewReplacer(" \x00 ", " -> ", " \x00", " -> ", "\x00 ", " -> ", "\x00", " -> ").Replace(text)
	return text
}

func nodeSpan(node *sitter.Node) model.SourceSpan {
	start, end := node.StartPosition(), node.EndPosition()
	return model.SourceSpan{
		Start: model.SourcePosition{Offset: int(node.StartByte()), Line: int(start.Row) + 1, Column: int(start.Column) + 1},
		End:   model.SourcePosition{Offset: int(node.EndByte()), Line: int(end.Row) + 1, Column: int(end.Column) + 1},
	}
}

func isTypeDeclaration(kind string) bool {
	switch kind {
	case "class_declaration", "object_declaration", "companion_object":
		return true
	default:
		return false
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
		return nodeSpan(bad), fmt.Errorf("Kotlin syntax error at line %d near %q", bad.StartPosition().Row+1, snippet)
	}
	return nodeSpan(root), fmt.Errorf("Kotlin syntax error")
}

// Finalize merges the expect and actual declarations of each type, drops the
// type aliases, which are not drawn, orders types by qualified name and moves
// a parent named without a constructor call (see parseSupertype) from Extends
// to Implements when it resolves to an analysed interface. Unresolved parents
// stay where the syntax put them and remain reference diagnostics. An untyped
// property gets a type only if its constructor candidate resolves.
func Finalize(types []model.Type) []model.Type {
	types = mergeParts(types)
	index := relations.NewIndex(types)
	for i := range types {
		t := &types[i]
		inferConstructorTypes(t, index)
		if t.Kind == model.Interface || len(t.Extends) == 0 {
			continue
		}
		var extends []model.TypeReference
		for _, parent := range t.Extends {
			if name, ok := index.Resolve(*t, parent.Name, relations.Inheritance); ok {
				if target, ok := index.Type(name); ok && target.Kind == model.Interface {
					// A merged actual declaration may already implement it.
					if !slices.ContainsFunc(t.Implements, func(r model.TypeReference) bool { return r.Name == parent.Name }) {
						t.Implements = append(slices.Clip(t.Implements), parent)
					}
					continue
				}
			}
			extends = append(extends, parent)
		}
		t.Extends = extends
	}
	sort.Slice(types, func(i, j int) bool { return types[i].QualifiedName() < types[j].QualifiedName() })
	return types
}

// mergeParts merges the expect and actual declarations sharing a qualified
// name into the first of them; members and supertypes they repeat appear
// once. Type aliases are dropped, other types are kept as they are, and the
// input is not modified.
func mergeParts(types []model.Type) []model.Type {
	merged := make([]model.Type, 0, len(types))
	parts := make(map[string]int)
	for _, current := range types {
		if current.Kind == model.Alias {
			continue
		}
		if current.Partial {
			key := current.QualifiedName()
			if position, ok := parts[key]; ok {
				mergePart(&merged[position], current)
				continue
			}
			parts[key] = len(merged)
			// Merging must never append into a source unit's canonical slices.
			current.Imports = slices.Clip(current.Imports)
			current.Fields = slices.Clip(current.Fields)
			current.Methods = slices.Clip(current.Methods)
			current.Extends = slices.Clip(current.Extends)
			current.Implements = slices.Clip(current.Implements)
			current.EnumValues = slices.Clip(current.EnumValues)
			current.Stereotypes = slices.Clip(current.Stereotypes)
		}
		merged = append(merged, current)
	}
	return merged
}

func mergePart(target *model.Type, part model.Type) {
	target.Abstract = target.Abstract || part.Abstract
	target.Sealed = target.Sealed || part.Sealed
	if target.TypeParameters == "" {
		target.TypeParameters = part.TypeParameters
		target.TypeParameterNames = part.TypeParameterNames
	}
	if target.TypeConstraints == "" {
		target.TypeConstraints = part.TypeConstraints
	}
	target.Stereotypes = appendMissing(target.Stereotypes, part.Stereotypes, func(a, b string) bool { return a == b })
	target.EnumValues = appendMissing(target.EnumValues, part.EnumValues, func(a, b string) bool { return a == b })
	target.Fields = appendMissing(target.Fields, part.Fields, func(a, b model.Field) bool {
		return a.Name == b.Name && a.Receiver == b.Receiver
	})
	target.Methods = appendMissing(target.Methods, part.Methods, sameSignature)
	sameName := func(a, b model.TypeReference) bool { return a.Name == b.Name }
	target.Extends = appendMissing(target.Extends, part.Extends, sameName)
	target.Implements = appendMissing(target.Implements, part.Implements, sameName)
	// An actual declaration resolves names with its own file's imports.
	target.Imports = appendMissing(target.Imports, part.Imports, func(a, b model.Import) bool { return a == b })
	// Parts from files with different changes mean the type existed before
	// and still exists, so it was modified regardless of merge order.
	if part.Change != target.Change {
		target.Change = model.Modified
	}
}

func appendMissing[T any](target, additions []T, same func(T, T) bool) []T {
	for _, addition := range additions {
		if !slices.ContainsFunc(target, func(existing T) bool { return same(existing, addition) }) {
			target = append(target, addition)
		}
	}
	return target
}

func sameSignature(a, b model.Method) bool {
	if a.Name != b.Name || a.Receiver != b.Receiver || a.ReturnType != b.ReturnType || a.Constructor != b.Constructor || len(a.Parameters) != len(b.Parameters) {
		return false
	}
	for i := range a.Parameters {
		if a.Parameters[i].Type != b.Parameters[i].Type {
			return false
		}
	}
	return true
}
