package java

import (
	"fmt"
	"sort"
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"
	tree_sitter_java "github.com/tree-sitter/tree-sitter-java/bindings/go"

	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/scanner"
)

// SchemaVersion identifies the persisted Java source-unit syntax model.
const SchemaVersion = "java-tree-sitter-v6"

// ParseFile parses Java source with the official Tree-sitter Java grammar and
// converts declaration nodes into umlgen's language-neutral model.
func ParseFile(path string) (*model.SourceUnit, error) {
	source, err := scanner.ReadSource(path)
	if err != nil {
		return nil, err
	}
	return ParseSource(path, source)
}

// ParseSource parses Java source supplied by the caller. It is also used for
// deleted files loaded from Git history by the diff command.
func ParseSource(path string, source []byte) (*model.SourceUnit, error) {
	unit := model.NewSourceUnit("java", path, source)
	tree, err := parseTree(source)
	if err != nil {
		return unit, err
	}
	defer tree.Close()
	root := tree.RootNode()
	unit.Package = packageDeclaration(root, source)
	unit.Imports = importDeclarations(root, source)
	for i := uint(0); i < root.NamedChildCount(); i++ {
		child := root.NamedChild(i)
		if child.Kind() == "module_declaration" {
			unit.Diagnostics = append(unit.Diagnostics, model.SourceDiagnostic{
				Code: "unsupported-module-declaration", Span: nodeSpan(child),
			})
		}
	}
	if root.HasError() {
		span, err := syntaxError(root, source)
		unit.Diagnostics = append(unit.Diagnostics, model.SourceDiagnostic{Code: "syntax-error", Span: span})
		return unit, err
	}

	var types []model.Type
	for i := uint(0); i < root.NamedChildCount(); i++ {
		child := root.NamedChild(i)
		if !isTypeDeclaration(child.Kind()) {
			continue
		}
		found, err := parseType(child, source, unit.Package.Name, path, unit.Imports, nil, nil)
		if err != nil {
			return unit, err
		}
		types = append(types, found...)
	}
	unit.Types = types
	return unit, nil
}

func parseTree(source []byte) (*sitter.Tree, error) {
	parser := sitter.NewParser()
	defer parser.Close()
	if err := parser.SetLanguage(sitter.NewLanguage(tree_sitter_java.Language())); err != nil {
		return nil, fmt.Errorf("initialize Java parser: %w", err)
	}
	tree := parser.Parse(source, nil)
	if tree == nil {
		return nil, fmt.Errorf("Tree-sitter returned no syntax tree")
	}
	return tree, nil
}

// RecoverDeclaredPackage returns a package name only if the syntax tree has an
// intact, unambiguous package declaration at the start of the compilation unit.
// In particular, a partial package name in a recovered node is not trustworthy.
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
		case "line_comment", "block_comment":
			continue
		case "package_declaration":
			if name != "" || child.HasError() || child.IsMissing() {
				return ""
			}
			part := packageNameNode(child)
			if part == nil {
				return ""
			}
			name = qualifiedIdentifier(part, source)
		default:
			if name == "" || child.HasError() && containsPackageSyntax(child) {
				return ""
			}
		}
	}
	return name
}

func containsPackageSyntax(node *sitter.Node) bool {
	if node.Kind() == "package" || node.Kind() == "package_declaration" {
		return true
	}
	for i := uint(0); i < node.ChildCount(); i++ {
		if containsPackageSyntax(node.Child(i)) {
			return true
		}
	}
	return false
}

func parseType(node *sitter.Node, source []byte, pkg, path string, imports []model.Import, enclosing, enclosingParameters []string) ([]model.Type, error) {
	nameNode := node.ChildByFieldName("name")
	bodyNode := node.ChildByFieldName("body")
	if nameNode == nil || bodyNode == nil {
		return nil, fmt.Errorf("invalid %s declaration at line %d", node.Kind(), node.StartPosition().Row+1)
	}

	t := model.Type{
		Package:    pkg,
		Name:       nameNode.Utf8Text(source),
		Enclosing:  append([]string(nil), enclosing...),
		Kind:       kindFor(node.Kind()),
		Visibility: declarationVisibility(node, source, model.Package),
		Abstract:   hasModifier(node, source, "abstract"),
		Final:      hasModifier(node, source, "final"),
		Sealed:     hasModifier(node, source, "sealed"),
		NonSealed:  hasModifier(node, source, "non-sealed"),
		Imports:    imports,
		Source:     path,
		Line:       int(node.StartPosition().Row) + 1,
	}
	t.TypeParameterNames = append([]string(nil), enclosingParameters...)
	if typeParameters := node.ChildByFieldName("type_parameters"); typeParameters != nil {
		t.TypeParameters = typeText(typeParameters, source)
		t.TypeParameterNames = append(t.TypeParameterNames, typeParameterNames(typeParameters, source)...)
	}
	if superclass := node.ChildByFieldName("superclass"); superclass != nil {
		t.Extends = append(t.Extends, superTypes(superclass, source, path)...)
	}
	if interfaces := node.ChildByFieldName("interfaces"); interfaces != nil {
		t.Implements = append(t.Implements, superTypes(interfaces, source, path)...)
	}
	if t.Kind == model.Interface {
		for i := uint(0); i < node.NamedChildCount(); i++ {
			child := node.NamedChild(i)
			if child.Kind() == "extends_interfaces" {
				t.Extends = append(t.Extends, superTypes(child, source, path)...)
			}
		}
	}

	var recordComponents []model.Parameter
	if t.Kind == model.Record {
		recordComponents = parseParameters(node.ChildByFieldName("parameters"), source)
		for _, p := range recordComponents {
			t.Fields = append(t.Fields, model.Field{Name: p.Name, Type: p.Type, Visibility: model.Private, Source: path, Line: p.Line})
		}
	}
	parseBody(&t, bodyNode, source, recordComponents)
	result := []model.Type{t}
	nextEnclosing := append(append([]string(nil), enclosing...), t.Name)
	for _, child := range nestedTypeDeclarations(bodyNode) {
		parameters := t.TypeParameterNames
		if hasModifier(child, source, "static") || t.Kind == model.Interface || t.Kind == model.Annotation ||
			child.Kind() == "interface_declaration" || child.Kind() == "annotation_type_declaration" ||
			child.Kind() == "enum_declaration" || child.Kind() == "record_declaration" {
			parameters = nil
		}
		nested, err := parseType(child, source, pkg, path, imports, nextEnclosing, parameters)
		if err != nil {
			return nil, err
		}
		result = append(result, nested...)
	}
	return result, nil
}

func parseBody(t *model.Type, body *sitter.Node, source []byte, recordComponents []model.Parameter) {
	for i := uint(0); i < body.NamedChildCount(); i++ {
		child := body.NamedChild(i)
		switch child.Kind() {
		case "field_declaration", "constant_declaration":
			parseFields(t, child, source)
		case "enum_constant":
			if name := child.ChildByFieldName("name"); name != nil {
				t.EnumValues = append(t.EnumValues, name.Utf8Text(source))
			}
		case "method_declaration":
			t.Methods = append(t.Methods, parseMethod(t, child, source, false))
		case "annotation_type_element_declaration":
			t.Methods = append(t.Methods, parseAnnotationElement(t, child, source))
		case "constructor_declaration":
			t.Methods = append(t.Methods, parseMethod(t, child, source, true))
		case "compact_constructor_declaration":
			constructor := parseMethod(t, child, source, true)
			constructor.Parameters = recordComponents
			t.Methods = append(t.Methods, constructor)
		case "enum_body_declarations":
			parseBody(t, child, source, recordComponents)
		}
	}
}

func nestedTypeDeclarations(body *sitter.Node) []*sitter.Node {
	var result []*sitter.Node
	for i := uint(0); i < body.NamedChildCount(); i++ {
		child := body.NamedChild(i)
		if isTypeDeclaration(child.Kind()) {
			result = append(result, child)
			continue
		}
		if child.Kind() == "enum_body_declarations" {
			result = append(result, nestedTypeDeclarations(child)...)
		}
	}
	return result
}

func parseAnnotationElement(t *model.Type, node *sitter.Node, source []byte) model.Method {
	method := model.Method{
		Visibility: model.Public,
		Abstract:   true,
		Source:     t.Source,
		Line:       int(node.StartPosition().Row) + 1,
	}
	if name := node.ChildByFieldName("name"); name != nil {
		method.Name = name.Utf8Text(source)
	}
	if returnType := node.ChildByFieldName("type"); returnType != nil {
		method.ReturnType = typeText(returnType, source)
		if dimensions := node.ChildByFieldName("dimensions"); dimensions != nil {
			method.ReturnType += typeText(dimensions, source)
		}
	}
	return method
}

func parseFields(t *model.Type, node *sitter.Node, source []byte) {
	typeNode := node.ChildByFieldName("type")
	if typeNode == nil {
		return
	}
	fieldType := typeText(typeNode, source)
	visibility := declarationVisibility(node, source, model.Package)
	isStatic := hasModifier(node, source, "static")
	if t.Kind == model.Interface || t.Kind == model.Annotation {
		visibility = model.Public
		isStatic = true
	}
	for i := uint(0); i < node.NamedChildCount(); i++ {
		child := node.NamedChild(i)
		if child.Kind() != "variable_declarator" {
			continue
		}
		name := child.ChildByFieldName("name")
		if name == nil {
			continue
		}
		declaredType := fieldType
		if dimensions := child.ChildByFieldName("dimensions"); dimensions != nil {
			declaredType += typeText(dimensions, source)
		}
		t.Fields = append(t.Fields, model.Field{
			Name:       name.Utf8Text(source),
			Type:       declaredType,
			Visibility: visibility,
			Static:     isStatic,
			Source:     t.Source,
			Line:       int(node.StartPosition().Row) + 1,
		})
	}
}

func parseMethod(t *model.Type, node *sitter.Node, source []byte, constructor bool) model.Method {
	nameNode := node.ChildByFieldName("name")
	name := t.Name
	if nameNode != nil {
		name = nameNode.Utf8Text(source)
	}
	visibility := declarationVisibility(node, source, model.Package)
	if constructor && t.Kind == model.Enum {
		visibility = model.Private
	} else if t.Kind == model.Interface && visibility == model.Package {
		visibility = model.Public
	}
	m := model.Method{
		Name:        name,
		Constructor: constructor,
		Visibility:  visibility,
		Static:      hasModifier(node, source, "static"),
		Abstract:    hasModifier(node, source, "abstract") || (t.Kind == model.Interface && !hasModifier(node, source, "default") && !hasModifier(node, source, "static") && !hasModifier(node, source, "private")),
		Parameters:  parseParameters(node.ChildByFieldName("parameters"), source),
		Source:      t.Source,
		Line:        int(node.StartPosition().Row) + 1,
	}
	m.TypeParameterNames = t.TypeParameterNames
	if parameters := node.ChildByFieldName("type_parameters"); parameters != nil {
		m.TypeParameters = typeText(parameters, source)
		m.TypeParameterNames = append(append([]string(nil), t.TypeParameterNames...), typeParameterNames(parameters, source)...)
	}
	if !constructor {
		if returnType := node.ChildByFieldName("type"); returnType != nil {
			m.ReturnType = typeText(returnType, source)
			if dimensions := node.ChildByFieldName("dimensions"); dimensions != nil {
				m.ReturnType += typeText(dimensions, source)
			}
		}
	}
	return m
}

func typeParameterNames(parameters *sitter.Node, source []byte) []string {
	var names []string
	for i := uint(0); i < parameters.NamedChildCount(); i++ {
		parameter := parameters.NamedChild(i)
		if parameter.Kind() != "type_parameter" {
			continue
		}
		for j := uint(0); j < parameter.NamedChildCount(); j++ {
			child := parameter.NamedChild(j)
			if child.Kind() == "type_identifier" {
				names = append(names, child.Utf8Text(source))
				break
			}
		}
	}
	return names
}

func parseParameters(parameters *sitter.Node, source []byte) []model.Parameter {
	if parameters == nil {
		return nil
	}
	var result []model.Parameter
	for i := uint(0); i < parameters.NamedChildCount(); i++ {
		param := parameters.NamedChild(i)
		switch param.Kind() {
		case "formal_parameter", "spread_parameter":
		default:
			continue
		}
		nameNode, typeNode := param.ChildByFieldName("name"), param.ChildByFieldName("type")
		if param.Kind() == "spread_parameter" {
			nameNode, typeNode = spreadParameterParts(param)
		}
		if nameNode == nil || typeNode == nil {
			continue
		}
		paramType := typeText(typeNode, source)
		if dimensions := param.ChildByFieldName("dimensions"); dimensions != nil {
			paramType += typeText(dimensions, source)
		}
		if param.Kind() == "spread_parameter" && !strings.HasSuffix(paramType, "...") {
			paramType += "..."
		}
		result = append(result, model.Parameter{
			Name: nameNode.Utf8Text(source),
			Type: paramType,
			Line: int(param.StartPosition().Row) + 1,
		})
	}
	return result
}

func packageDeclaration(root *sitter.Node, source []byte) model.PackageDeclaration {
	for i := uint(0); i < root.NamedChildCount(); i++ {
		child := root.NamedChild(i)
		if child.Kind() != "package_declaration" {
			continue
		}
		if name := packageNameNode(child); name != nil {
			return model.PackageDeclaration{Name: qualifiedIdentifier(name, source), Span: nodeSpan(child)}
		}
	}
	return model.PackageDeclaration{}
}

func packageNameNode(declaration *sitter.Node) *sitter.Node {
	for i := uint(0); i < declaration.NamedChildCount(); i++ {
		part := declaration.NamedChild(i)
		if part.Kind() == "identifier" || part.Kind() == "scoped_identifier" {
			return part
		}
	}
	return nil
}

func importDeclarations(root *sitter.Node, source []byte) []model.Import {
	var result []model.Import
	for i := uint(0); i < root.NamedChildCount(); i++ {
		child := root.NamedChild(i)
		if child.Kind() != "import_declaration" {
			continue
		}
		item := model.Import{Span: nodeSpan(child)}
		for j := uint(0); j < child.ChildCount(); j++ {
			part := child.Child(j)
			switch part.Kind() {
			case "static":
				item.Static = true
			case "asterisk":
				item.Wildcard = true
			case "identifier", "scoped_identifier":
				item.Name = qualifiedIdentifier(part, source)
			}
		}
		result = append(result, item)
	}
	return result
}

// Qualified names are assembled from identifier nodes so comments and spacing
// around separators never become part of an import or package name.
func qualifiedIdentifier(node *sitter.Node, source []byte) string {
	var name strings.Builder
	appendQualifiedIdentifier(&name, node, source)
	return name.String()
}

func appendQualifiedIdentifier(name *strings.Builder, node *sitter.Node, source []byte) {
	if node.Kind() != "scoped_identifier" {
		name.WriteString(node.Utf8Text(source))
		return
	}
	appendQualifiedIdentifier(name, node.ChildByFieldName("scope"), source)
	name.WriteByte('.')
	appendQualifiedIdentifier(name, node.ChildByFieldName("name"), source)
}

func nodeSpan(node *sitter.Node) model.SourceSpan {
	start, end := node.StartPosition(), node.EndPosition()
	return model.SourceSpan{
		Start: model.SourcePosition{Offset: int(node.StartByte()), Line: int(start.Row) + 1, Column: int(start.Column) + 1},
		End:   model.SourcePosition{Offset: int(node.EndByte()), Line: int(end.Row) + 1, Column: int(end.Column) + 1},
	}
}

func declarationVisibility(node *sitter.Node, source []byte, fallback model.Visibility) model.Visibility {
	modifiers := modifierWords(node, source)
	switch {
	case modifiers["public"]:
		return model.Public
	case modifiers["protected"]:
		return model.Protected
	case modifiers["private"]:
		return model.Private
	default:
		return fallback
	}
}

func hasModifier(node *sitter.Node, source []byte, modifier string) bool {
	return modifierWords(node, source)[modifier]
}

func modifierWords(node *sitter.Node, source []byte) map[string]bool {
	result := map[string]bool{}
	for i := uint(0); i < node.NamedChildCount(); i++ {
		child := node.NamedChild(i)
		if child.Kind() != "modifiers" {
			continue
		}
		// Collect only keyword tokens; annotation arguments may contain
		// modifier-like words (e.g. @Schema(description = "public")).
		for j := uint(0); j < child.ChildCount(); j++ {
			token := child.Child(j)
			switch token.Kind() {
			case "annotation", "marker_annotation", "line_comment", "block_comment":
				continue
			}
			result[token.Utf8Text(source)] = true
		}
		break
	}
	return result
}

func superTypes(node *sitter.Node, source []byte, path string) []model.TypeReference {
	var result []model.TypeReference
	for i := uint(0); i < node.NamedChildCount(); i++ {
		child := node.NamedChild(i)
		switch child.Kind() {
		case "type_list":
			result = append(result, superTypes(child, source, path)...)
		case "line_comment", "block_comment":
			continue
		default:
			result = append(result, model.TypeReference{
				Name:   strings.TrimSpace(child.Utf8Text(source)),
				Source: path,
				Line:   int(child.StartPosition().Row) + 1,
			})
		}
	}
	return result
}

func typeText(node *sitter.Node, source []byte) string {
	text := strings.Join(strings.Fields(node.Utf8Text(source)), " ")
	replacer := strings.NewReplacer(
		" <", "<", "< ", "<", " >", ">", "> ", ">",
		" ,", ",", ", ", ", ",
		" [", "[", "[ ", "[", " ]", "]", "] ", "]",
		" . ", ".", " .", ".", ". ", ".",
	)
	return replacer.Replace(text)
}

func kindFor(nodeKind string) model.TypeKind {
	switch nodeKind {
	case "interface_declaration":
		return model.Interface
	case "annotation_type_declaration":
		return model.Annotation
	case "enum_declaration":
		return model.Enum
	case "record_declaration":
		return model.Record
	default:
		return model.Class
	}
}

func isTypeDeclaration(kind string) bool {
	switch kind {
	case "class_declaration", "interface_declaration", "annotation_type_declaration",
		"enum_declaration", "record_declaration":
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
		return nodeSpan(bad), fmt.Errorf("Java syntax error at line %d near %q", bad.StartPosition().Row+1, snippet)
	}
	return nodeSpan(root), fmt.Errorf("Java syntax error")
}

func SortTypes(types []model.Type) {
	sort.Slice(types, func(i, j int) bool {
		return types[i].QualifiedName() < types[j].QualifiedName()
	})
}

// spreadParameterParts returns the name and type nodes of a varargs parameter.
// tree-sitter-java's spread_parameter has no name/type fields: the type is the
// first child that is not modifiers, and the name lives in variable_declarator.
func spreadParameterParts(param *sitter.Node) (name, typ *sitter.Node) {
	for i := uint(0); i < param.NamedChildCount(); i++ {
		child := param.NamedChild(i)
		switch child.Kind() {
		case "modifiers", "annotation", "marker_annotation":
		case "variable_declarator":
			name = child.ChildByFieldName("name")
		default:
			if typ == nil {
				typ = child
			}
		}
	}
	return name, typ
}
