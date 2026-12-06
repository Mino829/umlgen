// Package typescript parses TypeScript and TSX declarations with the official
// Tree-sitter grammars. Files are modules: BindContext places each file in
// its directory package below the nearest project marker and resolves import
// specifiers to project files, and Link binds the names each file imports
// across the parsed files. Nothing is compiled, executed or downloaded.
package typescript

import (
	"bytes"
	"fmt"
	"slices"
	"sort"
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"
	tree_sitter_typescript "github.com/tree-sitter/tree-sitter-typescript/bindings/go"

	"github.com/Mino829/umlgen/internal/language/langspec"
	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/scanner"
)

// SchemaVersion identifies the persisted TypeScript source-unit syntax model.
const SchemaVersion = "typescript-tree-sitter-v10"

// ParseFile parses a TypeScript or TSX file.
func ParseFile(path string) (*model.SourceUnit, error) {
	source, err := scanner.ReadSource(path)
	if err != nil {
		return nil, err
	}
	return ParseSource(path, source)
}

// ParseSource converts declarations into the language-neutral model. The
// result depends only on source and the .tsx extension of path; BindContext
// adds packages, modules and import paths.
func ParseSource(path string, source []byte) (*model.SourceUnit, error) {
	unit, tree, err := parseUnit(path, source)
	if tree != nil {
		tree.Close()
	}
	return unit, err
}

// parseUnit parses source and reads its declarations. A successful result
// returns the open syntax tree, which the caller closes. Its node offsets are
// valid in source, since unknownSyntax only overwrites bytes in place. A
// syntax error returns no tree.
func parseUnit(path string, source []byte) (*model.SourceUnit, *sitter.Tree, error) {
	unit := model.NewSourceUnit(langspec.TypeScript.Name, path, source)
	p := &fileParser{written: source, path: path, unit: unit}
	tree, parsed, err := p.parseTree(source)
	if err != nil {
		return unit, nil, err
	}
	root := tree.RootNode()
	if root.HasError() {
		span, err := syntaxError(root, parsed)
		unit.Diagnostics = append(unit.Diagnostics, model.SourceDiagnostic{Code: "syntax-error", Span: span})
		tree.Close()
		return unit, nil, err
	}
	p.source = parsed
	p.statements(root, nil, true)
	for i := range p.types {
		p.types[i].Imports = unit.Imports
	}
	SortTypes(p.types)
	unit.Types = p.types
	return unit, tree, nil
}

// parseTree parses source and returns the tree with the text it was parsed
// from: source itself, or a copy in which unknownSyntax blanked or renamed
// what the grammar does not know. Offsets and lines are the same in both.
func (p *fileParser) parseTree(source []byte) (*sitter.Tree, []byte, error) {
	parser := sitter.NewParser()
	defer parser.Close()
	grammar := tree_sitter_typescript.LanguageTypescript()
	if strings.EqualFold(extension(p.path), ".tsx") {
		grammar = tree_sitter_typescript.LanguageTSX()
	}
	if err := parser.SetLanguage(sitter.NewLanguage(grammar)); err != nil {
		return nil, nil, fmt.Errorf("initialize TypeScript parser: %w", err)
	}
	tree := parser.Parse(source, nil)
	if tree == nil {
		return nil, nil, fmt.Errorf("Tree-sitter returned no syntax tree")
	}
	// Error recovery can hide one unknown construct behind another, so the
	// text is patched and parsed again while that still finds something.
	parsed := source
	for range maxSyntaxPatches {
		if !tree.RootNode().HasError() {
			break
		}
		patched := p.unknownSyntax(tree.RootNode(), parsed)
		if patched == nil {
			break
		}
		tree.Close()
		if tree = parser.Parse(patched, nil); tree == nil {
			return nil, nil, fmt.Errorf("Tree-sitter returned no syntax tree")
		}
		parsed = patched
	}
	return tree, parsed, nil
}

// maxSyntaxPatches bounds the parses after the first; each one removes at
// least one unknown construct.
const maxSyntaxPatches = 4

// unknownSyntax returns a copy of source in which keywords the grammar
// parses as errors are replaced by spaces, or nil when there is none:
//
//   - the type of export type * and export type * as NS (TypeScript 5.0),
//     which re-export the types that diagrams use exactly as export * does;
//   - the in and out variance modifiers of type parameters (TypeScript 4.7),
//     which do not change which types a declaration uses;
//   - the accessor keyword (TypeScript 4.9) after static, abstract, override
//     or readonly, which leaves the property it declares. The grammar knows
//     a leading accessor by itself;
//   - static on class index signatures (TypeScript 4.3), recorded separately
//     so the parsed member retains its static scope.
//
// A class member named accessor without a modifier (accessor: T, accessor()),
// which the grammar takes for the keyword, is renamed instead to an
// identifier of the same length; member names are read from the written
// text, so the rename never shows.
//
// The keywords are found in the parsed tree, so strings and comments never
// match, and only where the error proves them modifiers: a type parameter
// or property that is itself named in, out or accessor is kept.
func (p *fileParser) unknownSyntax(root *sitter.Node, source []byte) []byte {
	var patched []byte
	replace := func(node *sitter.Node, with func(int) byte) {
		if patched == nil {
			patched = slices.Clone(source)
		}
		for b := node.StartByte(); b < node.EndByte(); b++ {
			patched[b] = with(int(b - node.StartByte()))
		}
	}
	blank := func(node *sitter.Node) { replace(node, func(int) byte { return ' ' }) }
	var visit func(*sitter.Node)
	visit = func(node *sitter.Node) {
		switch node.Kind() {
		case "type_parameters":
			for _, modifier := range varianceModifiers(node, source) {
				blank(modifier)
			}
		case "public_field_definition":
			if keyword := accessorKeyword(node, source); keyword != nil {
				blank(keyword)
			}
		}
		for i := uint(0); i < node.ChildCount(); i++ {
			child := node.Child(i)
			if !child.HasError() {
				continue
			}
			if node.Kind() == "export_statement" && child.IsError() && child.ChildCount() == 1 && child.Child(0).Kind() == "type" && starExport(node, i+1) {
				blank(child)
				continue
			}
			visit(child)
		}
	}
	visit(root)
	// An unknown member can break the class body itself, leaving its tokens
	// spread over several error nodes, so the whole file is scanned.
	tokens := syntaxTokens(root)
	for _, name := range accessorNames(tokens, source) {
		replace(name, func(i int) byte { return accessorPlaceholder[i] })
	}
	for i, token := range tokens {
		if i+3 >= len(tokens) || token.Utf8Text(source) != "static" {
			continue
		}
		bracket := i + 1
		if tokens[bracket].Utf8Text(source) == "readonly" {
			bracket++
		}
		if bracket+2 >= len(tokens) || tokens[bracket].Kind() != "[" ||
			!propertyName(tokens[bracket+1]) || tokens[bracket+2].Kind() != ":" {
			continue
		}
		// The grammar supports readonly index signatures, but not static
		// ones. Keep the modifier separately while reparsing the signature.
		for parent := token.Parent(); parent != nil; parent = parent.Parent() {
			if parent.Kind() == "class_body" {
				if p.staticIndexes == nil {
					p.staticIndexes = make(map[uint]bool)
				}
				p.staticIndexes[tokens[bracket].StartByte()] = true
				blank(token)
				break
			}
		}
	}
	return patched
}

// starExport reports whether the first child of export at or after index,
// comments aside, starts a star export: * or * as NS.
func starExport(export *sitter.Node, index uint) bool {
	for ; index < export.ChildCount(); index++ {
		switch export.Child(index).Kind() {
		case "comment":
		case "*", "namespace_export":
			return true
		default:
			return false
		}
	}
	return false
}

// varianceModifiers returns the in and out tokens that open a type parameter
// of list and are followed by another name, which therefore is the
// parameter's own name. The grammar splits such parameters into error and
// type_parameter nodes in varying ways, so the list's tokens are read in
// order, comments aside; tokens nested in brackets belong to constraints
// and defaults.
func varianceModifiers(list *sitter.Node, source []byte) []*sitter.Node {
	var tokens []*sitter.Node
	var collect func(*sitter.Node)
	collect = func(node *sitter.Node) {
		if node.ChildCount() == 0 {
			if node.Kind() != "comment" {
				tokens = append(tokens, node)
			}
			return
		}
		for i := uint(0); i < node.ChildCount(); i++ {
			collect(node.Child(i))
		}
	}
	collect(list)
	var modifiers []*sitter.Node
	depth, start := 0, false
	for i, token := range tokens {
		kind := token.Kind()
		switch {
		case kind == "<" || kind == "(" || kind == "[" || kind == "{":
			depth++
			start = depth == 1
			continue
		case kind == ">" || kind == ")" || kind == "]" || kind == "}":
			depth--
		case depth == 1 && kind == ",":
			start = true
			continue
		case depth == 1 && start && kind == "const":
			continue
		case depth == 1 && start && typeParameterName(token) && i+1 < len(tokens) && typeParameterName(tokens[i+1]):
			if text := token.Utf8Text(source); text == "in" || text == "out" {
				modifiers = append(modifiers, token)
				continue
			}
		}
		start = false
	}
	return modifiers
}

func typeParameterName(token *sitter.Node) bool {
	return token.Kind() == "identifier" || token.Kind() == "type_identifier"
}

// accessorKeyword returns the accessor keyword that the grammar misreads in
// field after another modifier, or nil. It is read either as the property
// name followed by an error holding the real name, or as an error before
// the real name; a property named accessor has neither.
func accessorKeyword(field *sitter.Node, source []byte) *sitter.Node {
	for i := uint(0); i+1 < field.ChildCount(); i++ {
		child, next := field.Child(i), field.Child(i+1)
		switch {
		case child.Kind() == "property_identifier" && child.Utf8Text(source) == "accessor" && next.IsError() && next.ChildCount() == 1 && propertyName(next.Child(0)):
			return child
		case child.IsError() && child.ChildCount() == 1 && child.Child(0).Kind() == "property_identifier" && child.Child(0).Utf8Text(source) == "accessor" && propertyName(next):
			return child
		}
	}
	return nil
}

// accessorPlaceholder renames a member named accessor for the grammar.
const accessorPlaceholder = "accessoR"

func syntaxTokens(root *sitter.Node) []*sitter.Node {
	var tokens []*sitter.Node
	var collect func(*sitter.Node)
	collect = func(node *sitter.Node) {
		if node.ChildCount() == 0 {
			if node.Kind() != "comment" && node.EndByte() > node.StartByte() {
				tokens = append(tokens, node)
			}
			return
		}
		for i := uint(0); i < node.ChildCount(); i++ {
			collect(node.Child(i))
		}
	}
	collect(root)
	return tokens
}

// accessorNames returns the accessor tokens that name a member: the first
// token of a member followed by punctuation that can follow a member name.
func accessorNames(tokens []*sitter.Node, source []byte) []*sitter.Node {
	var names []*sitter.Node
	for i := 1; i+1 < len(tokens); i++ {
		token, previous, next := tokens[i], tokens[i-1], tokens[i+1]
		if token.Utf8Text(source) != "accessor" {
			continue
		}
		switch previous.Utf8Text(source) {
		case "{", ";", "}":
		default:
			if previous.EndPosition().Row == token.StartPosition().Row {
				continue
			}
		}
		if follower := next.Utf8Text(source); follower != "" && strings.ContainsRune(":(?=;!<}", rune(follower[0])) {
			names = append(names, token)
		}
	}
	return names
}

func propertyName(node *sitter.Node) bool {
	switch node.Kind() {
	case "identifier", "property_identifier", "private_property_identifier", "string", "number", "computed_property_name":
		return true
	}
	return false
}

// SortTypes orders declarations by qualified name.
func SortTypes(types []model.Type) {
	sort.SliceStable(types, func(i, j int) bool {
		return types[i].QualifiedName() < types[j].QualifiedName()
	})
}

// Finalize returns the class declarations in qualified-name order. Type
// aliases are not drawn; Link has already resolved through plain ones.
func Finalize(types []model.Type) []model.Type {
	declarations := make([]model.Type, 0, len(types))
	for _, t := range types {
		if t.Kind != model.Alias {
			declarations = append(declarations, t)
		}
	}
	SortTypes(declarations)
	return declarations
}

type fileParser struct {
	// source is the text the tree was parsed from; written is the file's own
	// text, which differs only where unknownSyntax blanked keywords.
	source  []byte
	written []byte
	path    string
	unit    *model.SourceUnit
	types   []model.Type
	// declared indexes the drawn types by scope and name: the declarations
	// of one name in a scope merge into a single type.
	declared map[string]int
	// staticIndexes records repaired class index signatures by opening bracket.
	staticIndexes map[uint]bool
}

func (p *fileParser) text(node *sitter.Node) string {
	return node.Utf8Text(p.source)
}

func (p *fileParser) diagnose(code string, node *sitter.Node) {
	p.unit.Diagnostics = append(p.unit.Diagnostics, model.SourceDiagnostic{Code: code, Span: nodeSpan(node)})
}

// statements reads a program or namespace body. Imports and module exports
// exist only at the top level (topLevel); namespaces nest declarations.
func (p *fileParser) statements(body *sitter.Node, enclosing []string, topLevel bool) {
	for i := uint(0); i < body.NamedChildCount(); i++ {
		child := body.NamedChild(i)
		switch child.Kind() {
		case "import_statement":
			if topLevel {
				p.importStatement(child)
			}
		case "export_statement":
			p.exportStatement(child, enclosing, topLevel)
		case "expression_statement":
			if inner := child.NamedChild(0); inner != nil && isNamespace(inner) {
				p.declaration(inner, enclosing, false, false)
			}
		default:
			p.declaration(child, enclosing, false, false)
		}
	}
}

func isNamespace(node *sitter.Node) bool {
	return node.Kind() == "internal_module" || node.Kind() == "module"
}

// declaration parses one declaration node; exported marks module or
// namespace exports and isDefault an export default declaration.
func (p *fileParser) declaration(node *sitter.Node, enclosing []string, exported, isDefault bool) {
	switch node.Kind() {
	case "class_declaration", "abstract_class_declaration", "interface_declaration",
		"enum_declaration", "type_alias_declaration":
		name := node.ChildByFieldName("name")
		if name == nil {
			p.diagnose("unsupported-anonymous-declaration", node)
			return
		}
		p.typeDeclaration(node, enclosing, exported)
		if isDefault && len(enclosing) == 0 {
			p.unit.Imports = append(p.unit.Imports, model.Import{
				Export: true, Symbol: p.text(name), Alias: "default", Span: nodeSpan(node),
			})
		}
	case "internal_module", "module":
		name := node.ChildByFieldName("name")
		body := node.ChildByFieldName("body")
		if name == nil || name.Kind() == "string" {
			p.diagnose("unsupported-module-augmentation", node)
			return
		}
		if body == nil {
			return
		}
		parts := strings.Split(compact(p.text(name)), ".")
		if exported && len(enclosing) == 0 {
			// export namespace A.B { } exports A like export { A }.
			p.unit.Imports = append(p.unit.Imports, model.Import{Export: true, Symbol: parts[0], Alias: parts[0], Span: nodeSpan(node)})
		}
		p.statements(body, append(append([]string(nil), enclosing...), parts...), false)
	case "ambient_declaration":
		for i := uint(0); i < node.ChildCount(); i++ {
			child := node.Child(i)
			if child.Kind() == "global" {
				p.diagnose("unsupported-global-augmentation", node)
				return
			}
		}
		for i := uint(0); i < node.NamedChildCount(); i++ {
			p.declaration(node.NamedChild(i), enclosing, exported, false)
		}
	}
}

func (p *fileParser) importStatement(node *sitter.Node) {
	specifier := stringValue(node.ChildByFieldName("source"), p.source)
	span := nodeSpan(node)
	var bindings []model.Import
	for i := uint(0); i < node.NamedChildCount(); i++ {
		child := node.NamedChild(i)
		switch child.Kind() {
		case "import_clause":
			for j := uint(0); j < child.NamedChildCount(); j++ {
				part := child.NamedChild(j)
				switch part.Kind() {
				case "identifier":
					bindings = append(bindings, model.Import{Name: specifier, Symbol: "default", Alias: p.text(part), Span: span})
				case "namespace_import":
					if local := firstNamed(part, "identifier"); local != nil {
						bindings = append(bindings, model.Import{Name: specifier, Wildcard: true, Alias: p.text(local), Span: span})
					}
				case "named_imports":
					for k := uint(0); k < part.NamedChildCount(); k++ {
						if item := part.NamedChild(k); item.Kind() == "import_specifier" {
							symbol, alias := p.specifierNames(item)
							bindings = append(bindings, model.Import{Name: specifier, Symbol: symbol, Alias: alias, Span: span})
						}
					}
				}
			}
		case "import_require_clause":
			// import x = require("m") binds the module object, like a namespace.
			specifier = stringValue(child.ChildByFieldName("source"), p.source)
			if local := firstNamed(child, "identifier"); local != nil {
				bindings = append(bindings, model.Import{Name: specifier, Wildcard: true, Alias: p.text(local), Span: span})
			}
		}
	}
	if specifier == "" {
		return
	}
	if len(bindings) == 0 {
		bindings = append(bindings, model.Import{Name: specifier, Span: span})
	}
	p.unit.Imports = append(p.unit.Imports, bindings...)
}

func (p *fileParser) specifierNames(node *sitter.Node) (symbol, alias string) {
	if name := node.ChildByFieldName("name"); name != nil {
		symbol = stringOrIdentifier(name, p.source)
	}
	alias = symbol
	if local := node.ChildByFieldName("alias"); local != nil {
		alias = stringOrIdentifier(local, p.source)
	}
	return symbol, alias
}

func (p *fileParser) exportStatement(node *sitter.Node, enclosing []string, topLevel bool) {
	isDefault := false
	star := false
	for i := uint(0); i < node.ChildCount(); i++ {
		switch node.Child(i).Kind() {
		case "default":
			isDefault = true
		case "*":
			star = true
		}
	}
	if declaration := node.ChildByFieldName("declaration"); declaration != nil {
		p.declaration(declaration, enclosing, true, isDefault)
		return
	}
	if !topLevel {
		return
	}
	span := nodeSpan(node)
	specifier := ""
	if source := node.ChildByFieldName("source"); source != nil {
		specifier = stringValue(source, p.source)
	}
	if isDefault {
		// export default Name; names a local declaration or import, and
		// export default class { ... } has no name to diagram or bind.
		switch value := node.ChildByFieldName("value"); {
		case value == nil:
		case value.Kind() == "identifier":
			p.unit.Imports = append(p.unit.Imports, model.Import{Export: true, Symbol: p.text(value), Alias: "default", Span: span})
		case value.Kind() == "class":
			p.diagnose("unsupported-anonymous-declaration", value)
		}
		return
	}
	if star && specifier != "" {
		p.unit.Imports = append(p.unit.Imports, model.Import{Name: specifier, Wildcard: true, Export: true, Span: span})
		return
	}
	for i := uint(0); i < node.NamedChildCount(); i++ {
		child := node.NamedChild(i)
		switch child.Kind() {
		case "namespace_export":
			if local := firstNamed(child, "identifier"); local != nil && specifier != "" {
				p.unit.Imports = append(p.unit.Imports, model.Import{Name: specifier, Wildcard: true, Export: true, Alias: p.text(local), Span: span})
			}
		case "export_clause":
			for j := uint(0); j < child.NamedChildCount(); j++ {
				if item := child.NamedChild(j); item.Kind() == "export_specifier" {
					symbol, alias := p.specifierNames(item)
					p.unit.Imports = append(p.unit.Imports, model.Import{Name: specifier, Symbol: symbol, Alias: alias, Export: true, Span: span})
				}
			}
		}
	}
}

func (p *fileParser) typeDeclaration(node *sitter.Node, enclosing []string, exported bool) {
	t := model.Type{
		Name:       p.text(node.ChildByFieldName("name")),
		Enclosing:  append([]string(nil), enclosing...),
		Visibility: model.Package,
		Source:     p.path,
		Line:       line(node),
	}
	if exported {
		t.Visibility = model.Public
	}
	if parameters := node.ChildByFieldName("type_parameters"); parameters != nil {
		// Variance modifiers were blanked only for the grammar; they are
		// shown as written, as other languages show theirs.
		t.TypeParameters = compact(p.withoutComments(parameters, p.written))
		t.TypeParameterNames = p.typeParameterNames(parameters)
	}
	switch node.Kind() {
	case "class_declaration", "abstract_class_declaration":
		t.Kind = model.Class
		t.Abstract = node.Kind() == "abstract_class_declaration"
		for i := uint(0); i < node.NamedChildCount(); i++ {
			if heritage := node.NamedChild(i); heritage.Kind() == "class_heritage" {
				p.classHeritage(&t, heritage)
			}
		}
		if body := node.ChildByFieldName("body"); body != nil {
			p.classBody(&t, body)
		}
	case "interface_declaration":
		t.Kind = model.Interface
		for i := uint(0); i < node.NamedChildCount(); i++ {
			if clause := node.NamedChild(i); clause.Kind() == "extends_type_clause" {
				for j := uint(0); j < clause.NamedChildCount(); j++ {
					if parent := clause.NamedChild(j); parent.Kind() != "comment" {
						t.Extends = append(t.Extends, p.reference(parent))
					}
				}
			}
		}
		if body := node.ChildByFieldName("body"); body != nil {
			p.interfaceBody(&t, body)
		}
	case "enum_declaration":
		t.Kind = model.Enum
		if body := node.ChildByFieldName("body"); body != nil {
			for i := uint(0); i < body.NamedChildCount(); i++ {
				// Only members are values; comments are named children too.
				member := body.NamedChild(i)
				switch member.Kind() {
				case "enum_assignment":
					member = member.ChildByFieldName("name")
				case "property_identifier", "private_property_identifier", "string", "number", "computed_property_name":
				default:
					continue
				}
				if member != nil {
					t.EnumValues = append(t.EnumValues, stringOrIdentifier(member, p.source))
				}
			}
		}
	case "type_alias_declaration":
		// Aliases are never drawn. A plain named target lets references
		// resolve through the alias; object, union and other types do not.
		t.Kind = model.Alias
		if value := node.ChildByFieldName("value"); value != nil {
			switch value.Kind() {
			case "type_identifier", "nested_type_identifier", "generic_type":
				t.Extends = append(t.Extends, p.reference(value))
			}
		}
	}
	if t.Kind != model.Alias {
		key := strings.Join(t.Enclosing, "\x00") + "\x00" + t.Name
		if i, ok := p.declared[key]; ok {
			mergeDeclaration(&p.types[i], t)
			return
		}
		if p.declared == nil {
			p.declared = make(map[string]int)
		}
		p.declared[key] = len(p.types)
	}
	p.types = append(p.types, t)
}

// mergeDeclaration merges a later declaration of target's name into it, as
// TypeScript merges interfaces with each other or with a class, and enums.
// The type stays at its first declaration; members and supertypes keep their
// own locations. An interface's supertypes join a merged class's instance
// type, so the class implements them.
func mergeDeclaration(target *model.Type, part model.Type) {
	switch {
	case part.Kind == model.Class && target.Kind != model.Class:
		asClassMembers(target)
		target.Kind = model.Class
	case target.Kind == model.Class && part.Kind != model.Class:
		asClassMembers(&part)
	}
	target.Abstract = target.Abstract || part.Abstract
	if part.Visibility == model.Public {
		target.Visibility = model.Public
	}
	if target.TypeParameters == "" {
		target.TypeParameters = part.TypeParameters
		target.TypeParameterNames = part.TypeParameterNames
	}
	// Declarations of one property must agree on its type; methods may overload.
	for _, field := range part.Fields {
		if !slices.ContainsFunc(target.Fields, func(f model.Field) bool { return f.Name == field.Name }) {
			target.Fields = append(target.Fields, field)
		}
	}
	target.Methods = append(target.Methods, part.Methods...)
	target.EnumValues = append(target.EnumValues, part.EnumValues...)
	target.Extends = append(target.Extends, part.Extends...)
	target.Implements = append(target.Implements, part.Implements...)
}

// asClassMembers turns an interface declaration merged into a class into
// members the class declares without implementing and supertypes it implements.
func asClassMembers(t *model.Type) {
	t.Implements = append(t.Implements, t.Extends...)
	t.Extends = nil
	for i := range t.Methods {
		t.Methods[i].Abstract = false
	}
}

func (p *fileParser) reference(node *sitter.Node) model.TypeReference {
	ref := model.TypeReference{Name: p.displayType(node), Source: p.path, Line: line(node)}
	if args := node.ChildByFieldName("type_arguments"); args != nil {
		ref.TypeArgumentReferenceText = p.annotationReferenceText(args)
	}
	return ref
}

func (p *fileParser) classHeritage(t *model.Type, heritage *sitter.Node) {
	for i := uint(0); i < heritage.NamedChildCount(); i++ {
		clause := heritage.NamedChild(i)
		switch clause.Kind() {
		case "extends_clause":
			// The superclass expression and its type arguments are siblings.
			for j := uint(0); j < clause.ChildCount(); j++ {
				child := clause.Child(j)
				switch clause.FieldNameForChild(uint32(j)) {
				case "value":
					t.Extends = append(t.Extends, p.reference(child))
				case "type_arguments":
					if n := len(t.Extends); n > 0 {
						t.Extends[n-1].Name += p.displayType(child)
						t.Extends[n-1].TypeArgumentReferenceText = p.annotationReferenceText(child)
					}
				}
			}
		case "implements_clause":
			for j := uint(0); j < clause.NamedChildCount(); j++ {
				if parent := clause.NamedChild(j); parent.Kind() != "comment" {
					t.Implements = append(t.Implements, p.reference(parent))
				}
			}
		}
	}
}

func (p *fileParser) classBody(t *model.Type, body *sitter.Node) {
	// Overload signatures replace their implementation's own signature.
	overloaded := map[string]bool{}
	for i := uint(0); i < body.NamedChildCount(); i++ {
		if member := body.NamedChild(i); member.Kind() == "method_signature" {
			overloaded[p.memberName(member)] = true
		}
	}
	for i := uint(0); i < body.NamedChildCount(); i++ {
		member := body.NamedChild(i)
		switch member.Kind() {
		case "public_field_definition":
			p.classProperty(t, member)
		case "index_signature":
			p.indexSignature(t, member)
		case "method_definition", "method_signature", "abstract_method_signature":
			name := p.memberName(member)
			constructor := name == "constructor"
			if member.Kind() == "method_definition" && constructor {
				// Parameter properties exist only on the implementation.
				p.parameterProperties(t, member)
			}
			if member.Kind() == "method_definition" && overloaded[name] {
				continue
			}
			method := p.signature(t, member, name, memberVisibility(member, p.source))
			if constructor {
				method.Name = t.Name
				method.Constructor = true
				method.ReturnType, method.ReturnReferenceText = "", ""
			}
			method.Static = hasToken(member, "static")
			method.Abstract = member.Kind() == "abstract_method_signature"
			t.Methods = append(t.Methods, method)
		}
	}
}

func (p *fileParser) interfaceBody(t *model.Type, body *sitter.Node) {
	for i := uint(0); i < body.NamedChildCount(); i++ {
		member := body.NamedChild(i)
		switch member.Kind() {
		case "property_signature":
			p.field(t, member, p.memberName(member), model.Public, false)
		case "index_signature":
			p.indexSignature(t, member)
		case "method_signature", "call_signature", "construct_signature":
			name := p.memberName(member)
			if member.Kind() == "construct_signature" {
				name = "new"
			}
			method := p.signature(t, member, name, model.Public)
			method.Abstract = true
			t.Methods = append(t.Methods, method)
		}
	}
}

func (p *fileParser) memberName(member *sitter.Node) string {
	if name := member.ChildByFieldName("name"); name != nil {
		// unknownSyntax may have renamed the member for the grammar.
		return stringOrIdentifier(name, p.written)
	}
	return ""
}

func (p *fileParser) classProperty(t *model.Type, member *sitter.Node) {
	name := p.memberName(member)
	visibility := memberVisibility(member, p.source)
	static := hasToken(member, "static")
	if member.ChildByFieldName("type") == nil {
		value := member.ChildByFieldName("value")
		for value != nil && value.Kind() == "parenthesized_expression" {
			value = firstNonComment(value)
		}
		if value != nil && (value.Kind() == "arrow_function" || value.Kind() == "function_expression" || value.Kind() == "generator_function") {
			method := p.signature(t, value, name, visibility)
			method.Line = line(member)
			method.Static = static
			method.Readonly = hasToken(member, "readonly")
			t.Methods = append(t.Methods, method)
			return
		}
	}
	p.field(t, member, name, visibility, static)
}

// field records a property; an optional property (name?: T) holds T or
// undefined, which gives its relation multiplicity 0..1.
func (p *fileParser) field(t *model.Type, member *sitter.Node, name string, visibility model.Visibility, static bool) {
	if name == "" {
		return
	}
	typ, refs := p.annotation(member.ChildByFieldName("type"), hasToken(member, "?"))
	t.Fields = append(t.Fields, model.Field{
		Name:              name,
		Type:              typ,
		TypeReferenceText: refs,
		Visibility:        visibility,
		Static:            static,
		Readonly:          hasToken(member, "readonly"),
		Source:            p.path,
		Line:              line(member),
	})
}

func (p *fileParser) indexSignature(t *model.Type, member *sitter.Node) {
	key := member.ChildByFieldName("index_type")
	if key == nil {
		return // Mapped types are not declaration members.
	}
	typ, refs := p.annotation(member.ChildByFieldName("type"), false)
	static := hasToken(member, "static")
	if !static && len(p.staticIndexes) != 0 {
		for i := uint(0); i < member.ChildCount(); i++ {
			if child := member.Child(i); child.Kind() == "[" {
				static = p.staticIndexes[child.StartByte()]
				break
			}
		}
	}
	t.Fields = append(t.Fields, model.Field{
		Name:              "[" + p.memberName(member) + ": " + compact(p.withoutComments(key, p.source)) + "]",
		Type:              typ,
		TypeReferenceText: refs,
		Visibility:        model.Public,
		Static:            static,
		Readonly:          hasToken(member, "readonly"),
		Source:            p.path,
		Line:              line(member),
		IndexSignature:    true,
	})
}

func (p *fileParser) signature(t *model.Type, node *sitter.Node, name string, visibility model.Visibility) model.Method {
	m := model.Method{
		Name:               name,
		Visibility:         visibility,
		Parameters:         p.parameters(node.ChildByFieldName("parameters")),
		Source:             p.path,
		Line:               line(node),
		TypeParameterNames: t.TypeParameterNames,
	}
	if parameter := node.ChildByFieldName("parameter"); parameter != nil && node.Kind() == "arrow_function" {
		// An arrow's unparenthesized parameter cannot have a type annotation.
		m.Parameters = []model.Parameter{{Name: p.text(parameter), Line: line(parameter)}}
	}
	result := node.ChildByFieldName("return_type")
	if node.Kind() == "construct_signature" && result == nil {
		result = node.ChildByFieldName("type")
	}
	m.ReturnType, m.ReturnReferenceText = p.annotation(result, false)
	if parameters := node.ChildByFieldName("type_parameters"); parameters != nil {
		m.TypeParameters = compact(parameters.Utf8Text(p.written))
		m.TypeParameterNames = append(slices.Clone(t.TypeParameterNames), p.typeParameterNames(parameters)...)
	}
	return m
}

func (p *fileParser) parameters(list *sitter.Node) []model.Parameter {
	if list == nil {
		return nil
	}
	var result []model.Parameter
	for i := uint(0); i < list.NamedChildCount(); i++ {
		parameter := list.NamedChild(i)
		if parameter.Kind() != "required_parameter" && parameter.Kind() != "optional_parameter" {
			continue
		}
		name := p.parameterName(parameter)
		if name == "" || name == "this" {
			continue
		}
		typ, refs := p.annotation(parameter.ChildByFieldName("type"), parameter.Kind() == "optional_parameter")
		result = append(result, model.Parameter{
			Name:              name,
			Type:              typ,
			TypeReferenceText: refs,
			Line:              line(parameter),
		})
	}
	return result
}

func (p *fileParser) parameterName(parameter *sitter.Node) string {
	pattern := parameter.ChildByFieldName("pattern")
	if pattern == nil {
		return ""
	}
	if pattern.Kind() == "rest_pattern" {
		if local := firstNamed(pattern, "identifier"); local != nil {
			return p.text(local)
		}
	}
	return compact(p.text(pattern))
}

// parameterProperties records constructor parameters declared with an
// accessibility modifier, readonly or override as fields.
func (p *fileParser) parameterProperties(t *model.Type, constructor *sitter.Node) {
	list := constructor.ChildByFieldName("parameters")
	if list == nil {
		return
	}
	for i := uint(0); i < list.NamedChildCount(); i++ {
		parameter := list.NamedChild(i)
		if parameter.Kind() != "required_parameter" && parameter.Kind() != "optional_parameter" {
			continue
		}
		modifier := firstNamed(parameter, "accessibility_modifier")
		if modifier == nil && !hasToken(parameter, "readonly") && firstNamed(parameter, "override_modifier") == nil {
			continue
		}
		visibility := model.Public
		if modifier != nil {
			visibility = model.Visibility(strings.TrimSpace(p.text(modifier)))
		}
		name := p.parameterName(parameter)
		if name == "" {
			continue
		}
		typ, refs := p.annotation(parameter.ChildByFieldName("type"), parameter.Kind() == "optional_parameter")
		t.Fields = append(t.Fields, model.Field{
			Name:              name,
			Type:              typ,
			TypeReferenceText: refs,
			Visibility:        visibility,
			Readonly:          hasToken(parameter, "readonly"),
			Source:            p.path,
			Line:              line(parameter),
		})
	}
}

// annotation returns the displayed type and, if different, the text used to
// extract relationships. Optional declarations display "| undefined".
func (p *fileParser) annotation(node *sitter.Node, optional bool) (string, string) {
	if node == nil {
		return "", ""
	}
	text := strings.TrimSpace(strings.TrimPrefix(p.displayType(node), ":"))
	if optional && text != "" {
		typ := firstNonComment(node)
		if !strings.Contains(text, "undefined") || !p.admitsUndefined(typ) {
			if typ.Kind() == "function_type" || typ.Kind() == "constructor_type" {
				text = "(" + text + ")"
			}
			text += " | undefined"
		}
	}
	// Some annotations contain names that should not produce relationships.
	if node.Kind() == "type_annotation" && !strings.ContainsAny(text, "'\"`{([") && !strings.Contains(text, "typeof") {
		return text, ""
	}
	return text, p.annotationReferenceText(node)
}

// annotationReferenceText masks values and the names that are not type
// references using the parsed tree: object member names, parameter names of
// function and constructor types, tuple member labels, type predicate
// subjects and mapped type keys, including their uses in the mapped type.
// Indexed accesses and type queries do not name their result type.
// Other type expressions, including template substitutions, stay intact.
func (p *fileParser) annotationReferenceText(node *sitter.Node) string {
	var out strings.Builder
	start := node.StartByte()
	mask := func(value *sitter.Node) {
		out.Write(p.source[start:value.StartByte()])
		out.WriteByte(' ')
		start = value.EndByte()
	}
	// keys holds the mapped type keys in scope ([K in T]: ...K...).
	var keys []string
	var visit func(*sitter.Node)
	visit = func(current *sitter.Node) {
		var key *sitter.Node
		switch current.Kind() {
		case "string", "string_fragment", "escape_sequence", "comment", "lookup_type", "type_query":
			mask(current)
			return
		case "type_identifier":
			if slices.Contains(keys, p.text(current)) {
				mask(current)
			}
			return
		case "template_type":
			mask(current.Child(0)) // "${" is syntax, not an identifier.
		case "property_signature", "method_signature":
			key = current.ChildByFieldName("name")
		case "index_signature":
			key = current.ChildByFieldName("name")
			if clause := firstNamed(current, "mapped_type_clause"); clause != nil {
				if name := clause.ChildByFieldName("name"); name != nil {
					keys = append(keys, p.text(name))
					defer func() { keys = keys[:len(keys)-1] }()
				}
			}
		case "required_parameter", "optional_parameter":
			// A function type's parameter (pattern) or a tuple label (name).
			if key = current.ChildByFieldName("pattern"); key == nil {
				key = current.ChildByFieldName("name")
			}
		case "type_predicate":
			key = current.ChildByFieldName("name")
		case "asserts":
			key = firstNamed(current, "identifier") // asserts x
		}
		for i := uint(0); i < current.NamedChildCount(); i++ {
			child := current.NamedChild(i)
			if key != nil && child.Id() == key.Id() {
				mask(child)
			} else {
				visit(child)
			}
		}
	}
	visit(node)
	if out.Len() == 0 {
		return ""
	}
	out.Write(p.source[start:node.EndByte()])
	return out.String()
}

func (p *fileParser) admitsUndefined(node *sitter.Node) bool {
	switch node.Kind() {
	case "union_type", "parenthesized_type":
		for i := uint(0); i < node.NamedChildCount(); i++ {
			if p.admitsUndefined(node.NamedChild(i)) {
				return true
			}
		}
		return false
	default:
		return p.text(node) == "undefined"
	}
}

// withoutComments removes syntax comments, not comment-like text in literals.
func (p *fileParser) withoutComments(node *sitter.Node, source []byte) string {
	return syntaxText(node, source, false)
}

func (p *fileParser) displayType(node *sitter.Node) string {
	return compact(syntaxText(node, p.source, true))
}

// syntaxText applies punctuation edits before compacting away line breaks.
func syntaxText(node *sitter.Node, source []byte, formatType bool) string {
	raw := source[node.StartByte():node.EndByte()]
	if !slices.Contains(raw, '/') && (!formatType || !bytes.ContainsAny(raw, "\n\r|,")) {
		return string(raw)
	}
	var out strings.Builder
	start := node.StartByte()
	replace := func(from, to uint, value byte) {
		out.Write(source[start:from])
		out.WriteByte(value)
		start = to
	}
	var visit func(*sitter.Node)
	visit = func(current *sitter.Node) {
		kind := current.Kind()
		if kind == "comment" {
			replace(current.StartByte(), current.EndByte(), ' ')
			return
		}
		if !formatType || kind != "object_type" && kind != "union_type" && kind != "formal_parameters" {
			for i := uint(0); i < current.NamedChildCount(); i++ {
				visit(current.NamedChild(i))
			}
			return
		}
		first := true
		for child := current.Child(0); child != nil; child = child.NextSibling() {
			if child.Kind() == "comment" {
				visit(child)
				continue
			}
			switch {
			case kind == "union_type" && first && child.Kind() == "|":
				replace(child.StartByte(), child.EndByte(), ' ')
			case kind == "formal_parameters" && child.Kind() == ",":
				if next := nextNonCommentSibling(child); next != nil && next.Kind() == ")" {
					replace(child.StartByte(), child.EndByte(), ' ')
				}
			case child.IsNamed():
				visit(child)
				if kind == "object_type" {
					// Adjacent members use a newline as their separator.
					if next := nextNonCommentSibling(child); next != nil && next.IsNamed() {
						end := child.EndByte()
						replace(end, end, ';')
					}
				}
			}
			first = false
		}
	}
	visit(node)
	if out.Len() == 0 {
		return string(raw)
	}
	out.Write(source[start:node.EndByte()])
	return out.String()
}

func nextNonCommentSibling(node *sitter.Node) *sitter.Node {
	for next := node.NextSibling(); next != nil; next = next.NextSibling() {
		if next.Kind() != "comment" {
			return next
		}
	}
	return nil
}

func (p *fileParser) typeParameterNames(parameters *sitter.Node) []string {
	var names []string
	for i := uint(0); i < parameters.NamedChildCount(); i++ {
		if parameter := parameters.NamedChild(i); parameter.Kind() == "type_parameter" {
			if name := parameter.ChildByFieldName("name"); name != nil {
				names = append(names, p.text(name))
			}
		}
	}
	return names
}

func memberVisibility(member *sitter.Node, source []byte) model.Visibility {
	if name := member.ChildByFieldName("name"); name != nil && name.Kind() == "private_property_identifier" {
		return model.Private
	}
	if modifier := firstNamed(member, "accessibility_modifier"); modifier != nil {
		return model.Visibility(strings.TrimSpace(modifier.Utf8Text(source)))
	}
	return model.Public
}

func hasToken(node *sitter.Node, token string) bool {
	for i := uint(0); i < node.ChildCount(); i++ {
		if child := node.Child(i); !child.IsNamed() && child.Kind() == token {
			return true
		}
	}
	return false
}

func firstNonComment(node *sitter.Node) *sitter.Node {
	for i := uint(0); i < node.NamedChildCount(); i++ {
		if child := node.NamedChild(i); child.Kind() != "comment" {
			return child
		}
	}
	return nil
}

func firstNamed(node *sitter.Node, kind string) *sitter.Node {
	for i := uint(0); i < node.NamedChildCount(); i++ {
		if child := node.NamedChild(i); child.Kind() == kind {
			return child
		}
	}
	return nil
}

// stringValue returns a string literal's contents without its quotes.
func stringValue(node *sitter.Node, source []byte) string {
	if node == nil {
		return ""
	}
	var value strings.Builder
	for i := uint(0); i < node.NamedChildCount(); i++ {
		value.WriteString(node.NamedChild(i).Utf8Text(source))
	}
	return value.String()
}

func stringOrIdentifier(node *sitter.Node, source []byte) string {
	if node.Kind() == "string" {
		return stringValue(node, source)
	}
	return node.Utf8Text(source)
}

// compact joins whitespace runs so multi-line types read as one line.
func compact(text string) string {
	return strings.Join(strings.Fields(text), " ")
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
		return nodeSpan(bad), fmt.Errorf("TypeScript syntax error at line %d near %q", bad.StartPosition().Row+1, snippet)
	}
	return nodeSpan(root), fmt.Errorf("TypeScript syntax error")
}
