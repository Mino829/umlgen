// Package python converts Python source into umlgen's declaration model with
// the official Tree-sitter Python grammar. It reads source bytes only: modules
// are never imported or executed, and type information comes from annotations.
package python

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode"

	sitter "github.com/tree-sitter/go-tree-sitter"
	tree_sitter_python "github.com/tree-sitter/tree-sitter-python/bindings/go"

	"github.com/Mino829/umlgen/internal/language/langspec"
	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/relations"
	"github.com/Mino829/umlgen/internal/scanner"
)

// SchemaVersion identifies the persisted Python source-unit syntax model.
const SchemaVersion = "python-tree-sitter-v7"

// ParseFile parses one Python file.
func ParseFile(path string) (*model.SourceUnit, error) {
	source, err := scanner.ReadSource(path)
	if err != nil {
		return nil, err
	}
	return ParseSource(path, source)
}

// ParseSource parses Python source supplied by the caller. The result depends
// on the content only: module names and relative imports are bound from the
// file's location by BindContext.
func ParseSource(path string, source []byte) (*model.SourceUnit, error) {
	unit := model.NewSourceUnit(langspec.Python.Name, path, source)
	tree, err := parseTree(source)
	if err != nil {
		return unit, err
	}
	defer tree.Close()
	root := tree.RootNode()
	if root.HasError() {
		span, err := syntaxError(root, source)
		unit.Diagnostics = append(unit.Diagnostics, model.SourceDiagnostic{Code: "syntax-error", Span: span})
		return unit, err
	}
	p := &fileParser{source: source, path: path}
	blockStatements(root, p.moduleStatement)
	unit.Imports, unit.PythonAll = p.imports, p.exports
	// Classes defined in module-level blocks, such as "if TYPE_CHECKING:" or
	// a try/except fallback, are module attributes too. The first definition
	// of a name stands for it: alternatives cannot be told apart statically.
	classes := map[string]bool{}
	blockStatements(root, func(node *sitter.Node) {
		class, decorators := definition(node)
		if class == nil || class.Kind() != "class_definition" {
			return
		}
		if name := class.ChildByFieldName("name").Utf8Text(p.source); !classes[name] {
			classes[name] = true
			unit.Types = append(unit.Types, p.parseClass(class, decorators, nil, p.typeVariables)...)
		}
	})
	// A class of the same name wins over an alias, which is no diagram node
	// and would hide it from resolution.
	for _, alias := range p.aliases {
		if !classes[alias.Name] {
			unit.Types = append(unit.Types, alias)
		}
	}
	for i := range unit.Types {
		unit.Types[i].Imports = unit.Imports
	}
	return unit, nil
}

func parseTree(source []byte) (*sitter.Tree, error) {
	parser := sitter.NewParser()
	defer parser.Close()
	if err := parser.SetLanguage(sitter.NewLanguage(tree_sitter_python.Language())); err != nil {
		return nil, fmt.Errorf("initialize Python parser: %w", err)
	}
	tree := parser.Parse(source, nil)
	if tree == nil {
		return nil, fmt.Errorf("Tree-sitter returned no syntax tree")
	}
	return tree, nil
}

// Finalize drops type aliases, which are no diagram nodes, and classifies
// explicit Protocol subclasses as implementations: a base of a class (not of
// a Protocol) that resolves to an analysed Protocol moves to Implements. It
// orders declarations by qualified name and leaves the source units' slices
// unmodified.
func Finalize(types []model.Type) []model.Type {
	index := relations.NewIndex(types)
	types = slices.DeleteFunc(slices.Clone(types), func(t model.Type) bool { return t.Kind == model.Alias })
	for i := range types {
		t := &types[i]
		if t.Kind == model.Interface || len(t.Extends) == 0 {
			continue
		}
		if t.Kind == model.Class && !t.Abstract && declaresAbstractMember(*t) {
			t.Abstract = hasABCBase(index, *t, map[string]bool{})
		}
		var extends, implemented []model.TypeReference
		for _, base := range t.Extends {
			if name, ok := index.Resolve(*t, base.Name, relations.Inheritance); ok {
				if target, ok := index.Type(name); ok && target.Kind == model.Interface {
					implemented = append(implemented, base)
					continue
				}
			}
			extends = append(extends, base)
		}
		if len(implemented) != 0 {
			t.Extends, t.Implements = extends, append(slices.Clip(t.Implements), implemented...)
		}
	}
	sort.SliceStable(types, func(i, j int) bool {
		return types[i].QualifiedName() < types[j].QualifiedName()
	})
	return types
}

func declaresAbstractMember(t model.Type) bool {
	return slices.ContainsFunc(t.Methods, func(m model.Method) bool { return m.Abstract }) ||
		slices.ContainsFunc(t.Fields, func(f model.Field) bool { return f.Abstract })
}

func hasABCBase(index *relations.Index, t model.Type, seen map[string]bool) bool {
	name := t.QualifiedName()
	if seen[name] {
		return false
	}
	seen[name] = true
	for _, base := range t.Extends {
		if name, ok := index.Resolve(t, base.Name, relations.Inheritance); ok {
			if parent, ok := index.Type(name); ok && (parent.Abstract || hasABCBase(index, parent, seen)) {
				return true
			}
		}
	}
	return false
}

type fileParser struct {
	source        []byte
	path          string
	imports       []model.Import
	exports       []string
	typeVariables []string
	typeVars      []string // TypeVar declarations, excluding ParamSpec and TypeVarTuple.
	// aliases holds the module-level declarations of names that denote a
	// type but no class: type aliases, type variables and NewType types.
	aliases []model.Type
}

// blockStatements visits statements through if/try/with blocks without
// entering a nested function or class scope.
func blockStatements(node *sitter.Node, visit func(*sitter.Node)) {
	if node == nil {
		return
	}
	for i := uint(0); i < node.NamedChildCount(); i++ {
		child := node.NamedChild(i)
		switch child.Kind() {
		case "if_statement", "try_statement", "with_statement", "block", "elif_clause",
			"else_clause", "except_clause", "except_group_clause", "finally_clause":
			blockStatements(child, visit)
		default:
			visit(child)
		}
	}
}

func (p *fileParser) moduleStatement(node *sitter.Node) {
	switch node.Kind() {
	case "import_statement":
		span := nodeSpan(node)
		for _, name := range fieldChildren(node, "name") {
			imported := model.Import{Span: span}
			imported.Name, imported.Alias = p.importedName(name)
			p.imports = append(p.imports, imported)
		}
	case "import_from_statement":
		span := nodeSpan(node)
		module := p.moduleName(node.ChildByFieldName("module_name"))
		for i := uint(0); i < node.NamedChildCount(); i++ {
			if node.NamedChild(i).Kind() == "wildcard_import" {
				p.imports = append(p.imports, model.Import{Name: module, Wildcard: true, Span: span})
			}
		}
		for _, name := range fieldChildren(node, "name") {
			imported := model.Import{Span: span}
			imported.Name, imported.Alias = p.importedName(name)
			if strings.HasSuffix(module, ".") {
				imported.Name = module + imported.Name
			} else {
				imported.Name = module + "." + imported.Name
			}
			p.imports = append(p.imports, imported)
		}
	case "expression_statement":
		assignment := node.NamedChild(0)
		if assignment == nil {
			return
		}
		switch assignment.Kind() {
		case "augmented_assignment":
			if compactText(assignment.ChildByFieldName("left"), p.source) == "__all__" {
				additions := p.exportList(assignment.ChildByFieldName("right"))
				if p.exports != nil && additions != nil && compactText(assignment.ChildByFieldName("operator"), p.source) == "+=" {
					p.exports = append(p.exports, additions...)
				} else {
					p.exports = nil
				}
			}
			return
		case "call":
			switch compactText(assignment.ChildByFieldName("function"), p.source) {
			case "__all__.append", "__all__.extend":
				p.exports = nil
			}
			return
		case "assignment":
		default:
			return
		}
		left, right := assignment.ChildByFieldName("left"), assignment.ChildByFieldName("right")
		if left == nil || left.Kind() != "identifier" || right == nil {
			return
		}
		name := left.Utf8Text(p.source)
		if name == "__all__" {
			p.exports = p.exportList(right)
			return
		}
		if annotation := assignment.ChildByFieldName("type"); annotation != nil {
			if lastSegment(compactText(annotation, p.source)) == "TypeAlias" {
				p.alias(name, right, node)
			}
			return
		}
		if right.Kind() != "call" {
			if typeExpression(right) {
				p.alias(name, right, node)
			}
			return
		}
		callee := lastSegment(model.AliasedImportName(compactText(right.ChildByFieldName("function"), p.source), p.imports))
		switch callee {
		case "TypeVar", "ParamSpec", "TypeVarTuple":
			if callee == "TypeVar" {
				p.typeVars = append(p.typeVars, name)
			}
			p.typeVariables = append(p.typeVariables, name)
			p.alias(name, nil, node)
		case "NewType", "TypeAliasType":
			p.alias(name, nil, node)
		}
	case "type_alias_statement":
		if name := firstIdentifier(node.ChildByFieldName("left")); name != nil {
			p.alias(name.Utf8Text(p.source), node.ChildByFieldName("right"), node)
		}
	}
}

func (p *fileParser) exportList(node *sitter.Node) []string {
	if node == nil {
		return nil
	}
	switch node.Kind() {
	case "list", "tuple", "expression_list":
	default:
		return nil
	}
	names := make([]string, 0, node.NamedChildCount())
	for i := uint(0); i < node.NamedChildCount(); i++ {
		child := node.NamedChild(i)
		if child.Kind() == "comment" {
			continue
		}
		if child.Kind() != "string" {
			return nil
		}
		name, ok := p.stringContent(child)
		if !ok {
			return nil
		}
		names = append(names, name)
	}
	return names
}

// alias records a module-level alias declaration of name. A value that
// spells a plain (dotted) name is its target, through which Link resolves
// references to a class; other aliases denote themselves. The first
// declaration of a name stands for it.
func (p *fileParser) alias(name string, value, node *sitter.Node) {
	for _, alias := range p.aliases {
		if alias.Name == name {
			return
		}
	}
	t := model.Type{Name: name, Kind: model.Alias, Visibility: visibility(name), Source: p.path, Line: row(node)}
	if value != nil {
		if target := p.typeText(value); dottedName(target) {
			t.Extends = []model.TypeReference{{Name: target, Source: p.path, Line: row(value)}}
		}
	}
	p.aliases = append(p.aliases, t)
}

// typeExpression reports whether the value of an unannotated module-level
// assignment spells a type, making the assignment an implicit type alias
// (PEP 484): a name ("Alias = Other"), a subscripted name ("Pair =
// tuple[int, int]") or a union ("Id = int | str"). Calls, literals and other
// expressions are values.
func typeExpression(node *sitter.Node) bool {
	switch node.Kind() {
	case "identifier", "attribute":
		return true
	case "subscript":
		value := node.ChildByFieldName("value")
		return value != nil && (value.Kind() == "identifier" || value.Kind() == "attribute")
	case "binary_operator":
		operator, left, right := node.ChildByFieldName("operator"), node.ChildByFieldName("left"), node.ChildByFieldName("right")
		return operator != nil && operator.Kind() == "|" && left != nil && right != nil && unionMember(left) && unionMember(right)
	}
	return false
}

func unionMember(node *sitter.Node) bool {
	return node.Kind() == "none" || node.Kind() == "string" || typeExpression(node)
}

// dottedName reports whether text is a plain, possibly dotted, name.
func dottedName(text string) bool {
	for _, part := range strings.Split(text, ".") {
		if part == "" || unicode.IsDigit(rune(part[0])) {
			return false
		}
		for _, r := range part {
			if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' {
				return false
			}
		}
	}
	return true
}

// importedName returns an import's dotted name and alias.
func (p *fileParser) importedName(node *sitter.Node) (string, string) {
	if node.Kind() == "aliased_import" {
		name, _ := p.importedName(node.ChildByFieldName("name"))
		alias := ""
		if aliasNode := node.ChildByFieldName("alias"); aliasNode != nil {
			alias = aliasNode.Utf8Text(p.source)
		}
		return name, alias
	}
	return p.dottedName(node), ""
}

// moduleName returns the module of a from-import; relative imports keep their
// leading dots until BindContext knows the importing module.
func (p *fileParser) moduleName(node *sitter.Node) string {
	if node == nil {
		return ""
	}
	if node.Kind() != "relative_import" {
		return p.dottedName(node)
	}
	var name strings.Builder
	for i := uint(0); i < node.NamedChildCount(); i++ {
		child := node.NamedChild(i)
		switch child.Kind() {
		case "import_prefix":
			name.WriteString(strings.TrimSpace(child.Utf8Text(p.source)))
		case "dotted_name":
			name.WriteString(p.dottedName(child))
		}
	}
	return name.String()
}

func (p *fileParser) dottedName(node *sitter.Node) string {
	if node == nil {
		return ""
	}
	if node.Kind() != "dotted_name" {
		return node.Utf8Text(p.source)
	}
	parts := make([]string, 0, node.NamedChildCount())
	for i := uint(0); i < node.NamedChildCount(); i++ {
		parts = append(parts, node.NamedChild(i).Utf8Text(p.source))
	}
	return strings.Join(parts, ".")
}

// definition unwraps a decorated definition.
func definition(node *sitter.Node) (*sitter.Node, []*sitter.Node) {
	switch node.Kind() {
	case "class_definition", "function_definition":
		return node, nil
	case "decorated_definition":
		var decorators []*sitter.Node
		for i := uint(0); i < node.NamedChildCount(); i++ {
			if child := node.NamedChild(i); child.Kind() == "decorator" {
				decorators = append(decorators, child)
			}
		}
		return node.ChildByFieldName("definition"), decorators
	}
	return nil, nil
}

// decoratorNames returns each decorator's dotted name without call arguments.
func (p *fileParser) decoratorNames(decorators []*sitter.Node) []string {
	names := make([]string, 0, len(decorators))
	for _, decorator := range decorators {
		expression := decorator.NamedChild(0)
		if expression != nil && expression.Kind() == "call" {
			expression = expression.ChildByFieldName("function")
		}
		names = append(names, compactText(expression, p.source))
	}
	return names
}

var enumBases = map[string]bool{"Enum": true, "IntEnum": true, "StrEnum": true, "Flag": true, "IntFlag": true, "ReprEnum": true}

func (p *fileParser) parseClass(node *sitter.Node, decorators []*sitter.Node, enclosing, scope []string) []model.Type {
	name := node.ChildByFieldName("name").Utf8Text(p.source)
	t := model.Type{
		Name:       name,
		Enclosing:  append([]string(nil), enclosing...),
		Kind:       model.Class,
		Visibility: visibility(name),
		Source:     p.path,
		Line:       row(node),
	}
	for _, decorator := range p.decoratorNames(decorators) {
		if lastSegment(decorator) == "final" {
			t.Final = true
		}
	}
	var declared []string
	if parameters := node.ChildByFieldName("type_parameters"); parameters != nil {
		t.TypeParameters, declared = p.typeParameters(parameters)
	}
	var generic, inferredGeneric []string
	if superclasses := node.ChildByFieldName("superclasses"); superclasses != nil {
		for i := uint(0); i < superclasses.NamedChildCount(); i++ {
			base := superclasses.NamedChild(i)
			switch base.Kind() {
			case "keyword_argument":
				if key := base.ChildByFieldName("name"); key != nil && key.Utf8Text(p.source) == "metaclass" &&
					lastSegment(compactText(base.ChildByFieldName("value"), p.source)) == "ABCMeta" {
					t.Abstract = true
				}
				continue
			case "list_splat", "dictionary_splat", "comment":
				continue
			}
			text := p.typeText(base)
			baseName := text
			if base.Kind() == "subscript" || base.Kind() == "generic_type" {
				baseName = compactText(subscriptValue(base), p.source)
			}
			switch lastSegment(model.AliasedImportName(baseName, p.imports)) {
			case "Protocol":
				t.Kind = model.Interface
				generic = append(generic, p.identifierArguments(base)...)
				t.GenericBases = append(t.GenericBases, model.TypeReference{Name: text, Source: p.path, Line: row(base)})
			case "Generic":
				generic = append(generic, p.identifierArguments(base)...)
				t.GenericBases = append(t.GenericBases, model.TypeReference{Name: text, Source: p.path, Line: row(base)})
			case "ABC":
				t.Abstract = true
			case "object":
			default:
				if enumBases[lastSegment(baseName)] {
					t.Kind = model.Enum
					continue
				}
				t.Extends = append(t.Extends, model.TypeReference{Name: text, Source: p.path, Line: row(base)})
				if len(declared) == 0 && len(p.typeVars) != 0 {
					for _, argument := range p.identifierArguments(base) {
						if slices.Contains(p.typeVars, argument) && !slices.Contains(inferredGeneric, argument) {
							inferredGeneric = append(inferredGeneric, argument)
						}
					}
				}
			}
		}
	}
	if len(declared) == 0 {
		declared = generic
		if len(declared) == 0 {
			declared = inferredGeneric
		}
	}
	if t.TypeParameters == "" && len(declared) != 0 {
		t.TypeParameters = "[" + strings.Join(declared, ", ") + "]"
	}
	t.TypeParameterNames = append(append([]string(nil), scope...), declared...)

	attributes := instanceAttributes{}
	var nested []model.Type
	var overloads []model.Method
	nextEnclosing := append(append([]string(nil), enclosing...), name)
	blockStatements(node.ChildByFieldName("body"), func(statement *sitter.Node) {
		if statement.Kind() == "expression_statement" {
			if assignment := statement.NamedChild(0); assignment != nil && assignment.Kind() == "assignment" {
				p.classAssignment(&t, assignment)
			}
			return
		}
		member, memberDecorators := definition(statement)
		if member == nil {
			return
		}
		if member.Kind() == "class_definition" {
			memberName := member.ChildByFieldName("name").Utf8Text(p.source)
			for _, child := range nested {
				if len(child.Enclosing) == len(nextEnclosing) && child.Name == memberName {
					return
				}
			}
			nested = append(nested, p.parseClass(member, memberDecorators, nextEnclosing, t.TypeParameterNames)...)
			return
		}
		p.parseFunction(&t, member, memberDecorators, &attributes, &overloads)
	})
	addOverloads(&t, overloads)
	for _, attribute := range attributes.order {
		field := model.Field{Name: attribute.name, Visibility: visibility(attribute.name), Source: p.path, Line: attribute.line}
		switch {
		case attribute.annotated != "":
			field.Type, field.Line = attribute.annotated, attribute.annotatedLine
		case len(attribute.inferred) == 1:
			field.Type, field.Line, field.Inferred = attribute.inferred[0], attribute.inferredLine, true
		}
		if existing := fieldIndex(t, field.Name); existing < 0 {
			t.Fields = append(t.Fields, field)
		} else if declared := &t.Fields[existing]; declared.Static && declared.Type == "" && field.Type != "" {
			declared.Type, declared.Line, declared.Inferred = field.Type, field.Line, field.Inferred
		}
	}
	return append([]model.Type{t}, nested...)
}

func addOverloads(t *model.Type, overloads []model.Method) {
	if len(overloads) == 0 {
		return
	}
	methods := make(map[string]int, len(t.Methods))
	for i, method := range t.Methods {
		if _, exists := methods[method.Name]; !exists {
			methods[method.Name] = i
		}
	}
	for _, overload := range overloads {
		if i, ok := methods[overload.Name]; ok {
			t.Methods[i].Overloads = append(t.Methods[i].Overloads, overload)
		} else {
			// A Protocol can declare overloads without an implementation.
			methods[overload.Name] = len(t.Methods)
			t.Methods = append(t.Methods, overload)
		}
	}
}

func (p *fileParser) typeParameters(parameters *sitter.Node) (string, []string) {
	count := parameters.NamedChildCount()
	parts := make([]string, 0, count)
	names := make([]string, 0, count)
	for i := uint(0); i < count; i++ {
		parameter := parameters.NamedChild(i)
		if parameter.Kind() == "comment" {
			continue
		}
		parts = append(parts, normalizedText(parameter, p.source))
		if identifier := firstIdentifier(parameter); identifier != nil {
			names = append(names, identifier.Utf8Text(p.source))
		}
	}
	return "[" + strings.Join(parts, ", ") + "]", names
}

func firstIdentifier(node *sitter.Node) *sitter.Node {
	if node.Kind() == "identifier" {
		return node
	}
	for i := uint(0); i < node.NamedChildCount(); i++ {
		if found := firstIdentifier(node.NamedChild(i)); found != nil {
			return found
		}
	}
	return nil
}

// identifierArguments returns the plain names among a subscript's arguments,
// such as T in Generic[T].
func (p *fileParser) identifierArguments(node *sitter.Node) []string {
	var names []string
	for _, argument := range p.subscriptArguments(node) {
		if argument.Kind() == "type" && argument.NamedChildCount() == 1 {
			argument = argument.NamedChild(0)
		}
		if argument.Kind() == "identifier" {
			names = append(names, argument.Utf8Text(p.source))
		}
	}
	return names
}

func (p *fileParser) classAssignment(t *model.Type, assignment *sitter.Node) {
	left := assignment.ChildByFieldName("left")
	if left == nil || left.Kind() != "identifier" {
		return
	}
	name := left.Utf8Text(p.source)
	annotation, value := assignment.ChildByFieldName("type"), assignment.ChildByFieldName("right")
	if t.Kind == model.Enum && !isDunder(name) {
		if value != nil && !strings.HasPrefix(name, "_") && !contains(t.EnumValues, name) {
			t.EnumValues = append(t.EnumValues, name)
		}
		return
	}
	if annotation == nil && isDunder(name) || fieldIndex(*t, name) >= 0 {
		return
	}
	field := model.Field{Name: name, Visibility: visibility(name), Source: p.path, Line: row(assignment)}
	if annotation != nil {
		typeText, static, skip := p.fieldAnnotation(annotation)
		if skip {
			return
		}
		field.Type, field.Static = typeText, static
	} else {
		// An unannotated class-body assignment is a class attribute.
		field.Static = true
		field.Type = p.constructedType(value)
		field.Inferred = field.Type != ""
	}
	t.Fields = append(t.Fields, field)
}

// fieldAnnotation unwraps type qualifiers: ClassVar marks a class attribute,
// and dataclass InitVar or KW_ONLY pseudo-fields are not attributes.
func (p *fileParser) fieldAnnotation(annotation *sitter.Node) (typeText string, static, skip bool) {
	node := annotation
	for {
		if node.Kind() == "type" && node.NamedChildCount() == 1 {
			node = node.NamedChild(0)
		}
		qualifier := ""
		switch node.Kind() {
		case "generic_type", "subscript":
			qualifier = lastSegment(compactText(subscriptValue(node), p.source))
		case "identifier", "attribute":
			switch lastSegment(compactText(node, p.source)) {
			case "KW_ONLY":
				return "", false, true
			case "ClassVar":
				return "", true, false
			case "Final":
				return "", false, false
			}
		}
		arguments := p.subscriptArguments(node)
		switch qualifier {
		case "ClassVar":
			static = true
		case "Final", "Required", "NotRequired", "ReadOnly":
		case "InitVar":
			return "", false, true
		default:
			return p.typeText(node), static, false
		}
		if len(arguments) == 0 {
			return "", static, false
		}
		node = arguments[0]
	}
}

type instanceAttribute struct {
	name                        string
	line                        int
	annotated                   string
	annotatedLine, inferredLine int
	inferred                    []string
}

type instanceAttributes struct {
	order  []*instanceAttribute
	byName map[string]*instanceAttribute
}

func (a *instanceAttributes) get(name string, line int) *instanceAttribute {
	if attribute, ok := a.byName[name]; ok {
		return attribute
	}
	if a.byName == nil {
		a.byName = make(map[string]*instanceAttribute)
	}
	attribute := &instanceAttribute{name: name, line: line}
	a.byName[name] = attribute
	a.order = append(a.order, attribute)
	return attribute
}

func (p *fileParser) parseFunction(t *model.Type, node *sitter.Node, decorators []*sitter.Node, attributes *instanceAttributes, overloads *[]model.Method) {
	name := node.ChildByFieldName("name").Utf8Text(p.source)
	var static, classMethod, property, abstract, overload bool
	for _, decorator := range p.decoratorNames(decorators) {
		switch lastSegment(model.AliasedImportName(decorator, p.imports)) {
		case "staticmethod":
			static = true
		case "classmethod":
			static, classMethod = true, true
		case "property", "cached_property":
			property = true
		case "abstractmethod":
			abstract = true
		case "overload":
			overload = true
		case "setter", "getter", "deleter":
			// @name.setter and friends complete an already declared property.
			if strings.Contains(decorator, ".") {
				return
			}
		}
	}
	// A redefinition, such as a version-guarded second __init__, adds no
	// method but its body still assigns instance attributes.
	duplicate := !property && !overload && slices.ContainsFunc(t.Methods, func(method model.Method) bool { return method.Name == name })
	returnType := ""
	if returns := node.ChildByFieldName("return_type"); returns != nil {
		returnType = p.typeText(returns)
	}
	if property {
		if fieldIndex(*t, name) < 0 {
			t.Fields = append(t.Fields, model.Field{
				Name: name, Type: returnType, Visibility: visibility(name), Abstract: abstract, Source: p.path, Line: row(node),
			})
		}
	}
	parameters, receiver := p.parameters(node.ChildByFieldName("parameters"), !static || classMethod)
	if !property && !duplicate {
		method := model.Method{
			Name:        name,
			ReturnType:  returnType,
			Parameters:  parameters,
			Visibility:  visibility(name),
			Constructor: name == "__init__",
			Static:      static,
			Abstract:    abstract,
			Source:      p.path,
			Line:        row(node),
		}
		method.TypeParameterNames = t.TypeParameterNames
		if typeParameters := node.ChildByFieldName("type_parameters"); typeParameters != nil {
			var declared []string
			method.TypeParameters, declared = p.typeParameters(typeParameters)
			method.TypeParameterNames = append(append([]string(nil), t.TypeParameterNames...), declared...)
		}
		if overload {
			*overloads = append(*overloads, method)
		} else {
			t.Methods = append(t.Methods, method)
		}
	}
	if overload || static || receiver == "" {
		return
	}
	parameterTypes := make(map[string]string, len(parameters))
	for _, parameter := range parameters {
		if parameter.Type != "" && !strings.HasPrefix(parameter.Name, "*") {
			parameterTypes[parameter.Name] = parameter.Type
		}
	}
	p.instanceAssignments(node.ChildByFieldName("body"), receiver, parameterTypes, attributes)
}

// parameters returns a function's parameters; with receiver set, the first
// positional parameter (self or cls) is dropped and its name returned.
func (p *fileParser) parameters(node *sitter.Node, receiver bool) ([]model.Parameter, string) {
	var result []model.Parameter
	receiverName := ""
	for i := uint(0); node != nil && i < node.NamedChildCount(); i++ {
		parameter := node.NamedChild(i)
		var nameNode, typeNode *sitter.Node
		switch parameter.Kind() {
		case "identifier":
			nameNode = parameter
		case "typed_parameter":
			nameNode, typeNode = parameter.NamedChild(0), parameter.ChildByFieldName("type")
		case "default_parameter", "typed_default_parameter":
			nameNode, typeNode = parameter.ChildByFieldName("name"), parameter.ChildByFieldName("type")
		case "list_splat_pattern", "dictionary_splat_pattern":
			nameNode = parameter
		default:
			continue
		}
		if nameNode == nil {
			continue
		}
		name := p.parameterName(nameNode)
		if receiver && receiverName == "" && len(result) == 0 && !strings.HasPrefix(name, "*") {
			receiverName = name
			continue
		}
		item := model.Parameter{Name: name, Line: row(parameter)}
		if typeNode != nil {
			item.Type = p.typeText(typeNode)
		}
		result = append(result, item)
	}
	return result, receiverName
}

func (p *fileParser) parameterName(node *sitter.Node) string {
	switch node.Kind() {
	case "list_splat_pattern":
		return "*" + p.parameterName(node.NamedChild(0))
	case "dictionary_splat_pattern":
		return "**" + p.parameterName(node.NamedChild(0))
	}
	return node.Utf8Text(p.source)
}

// instanceAssignments records attributes assigned through receiver within a
// method body, without entering nested functions, classes or lambdas.
func (p *fileParser) instanceAssignments(node *sitter.Node, receiver string, parameterTypes map[string]string, attributes *instanceAttributes) {
	if node == nil {
		return
	}
	for i := uint(0); i < node.NamedChildCount(); i++ {
		child := node.NamedChild(i)
		switch child.Kind() {
		case "function_definition", "class_definition", "decorated_definition", "lambda":
			continue
		case "assignment":
			p.instanceAssignment(child, receiver, parameterTypes, attributes)
		}
		p.instanceAssignments(child, receiver, parameterTypes, attributes)
	}
}

func (p *fileParser) instanceAssignment(assignment *sitter.Node, receiver string, parameterTypes map[string]string, attributes *instanceAttributes) {
	left := assignment.ChildByFieldName("left")
	if left == nil {
		return
	}
	value := assignment.ChildByFieldName("right")
	for value != nil && value.Kind() == "assignment" {
		value = value.ChildByFieldName("right")
	}
	switch left.Kind() {
	case "attribute":
		p.instanceTarget(left, assignment.ChildByFieldName("type"), value, row(assignment), receiver, parameterTypes, attributes)
	case "pattern_list", "tuple_pattern", "list_pattern":
		// self.a, self.b = A(), B() pairs targets and values by position; a
		// starred target or a value that is not a literal sequence of the
		// same length leaves the attributes untyped.
		targets, values := namedChildren(left), []*sitter.Node(nil)
		if value != nil && (value.Kind() == "expression_list" || value.Kind() == "tuple" || value.Kind() == "list") {
			values = namedChildren(value)
		}
		for i, target := range targets {
			if target.Kind() == "list_splat_pattern" || target.Kind() == "list_splat" {
				targets[i], values = target.NamedChild(0), nil
			}
		}
		for i, target := range targets {
			var paired *sitter.Node
			if len(values) == len(targets) {
				paired = values[i]
			}
			if target != nil {
				p.instanceTarget(target, nil, paired, row(assignment), receiver, parameterTypes, attributes)
			}
		}
	}
}

// instanceTarget records one receiver attribute target assigned value, or
// declared with annotation.
func (p *fileParser) instanceTarget(target, annotation, value *sitter.Node, line int, receiver string, parameterTypes map[string]string, attributes *instanceAttributes) {
	if target.Kind() != "attribute" {
		return
	}
	object, attributeName := target.ChildByFieldName("object"), target.ChildByFieldName("attribute")
	if object == nil || attributeName == nil || object.Kind() != "identifier" || object.Utf8Text(p.source) != receiver {
		return
	}
	attribute := attributes.get(attributeName.Utf8Text(p.source), line)
	if annotation != nil {
		if attribute.annotated == "" {
			if typeText, _, skip := p.fieldAnnotation(annotation); !skip && typeText != "" {
				attribute.annotated, attribute.annotatedLine = typeText, line
			}
		}
		return
	}
	inferred := p.constructedType(value)
	if inferred == "" && value != nil && value.Kind() == "identifier" {
		inferred = parameterTypes[value.Utf8Text(p.source)]
	}
	if inferred != "" && !contains(attribute.inferred, inferred) {
		if len(attribute.inferred) == 0 {
			attribute.inferredLine = line
		}
		attribute.inferred = append(attribute.inferred, inferred)
	}
}

// namedChildren returns node's named children other than comments.
func namedChildren(node *sitter.Node) []*sitter.Node {
	var result []*sitter.Node
	for i := uint(0); i < node.NamedChildCount(); i++ {
		if child := node.NamedChild(i); child.Kind() != "comment" {
			result = append(result, child)
		}
	}
	return result
}

// constructedType returns the class name of a constructor call such as Foo()
// or models.Foo(). Following PEP 8, only a callee whose last segment starts
// with an upper-case letter is taken as a class; other calls stay untyped.
func (p *fileParser) constructedType(value *sitter.Node) string {
	if value == nil || value.Kind() != "call" {
		return ""
	}
	function := value.ChildByFieldName("function")
	if function == nil || function.Kind() != "identifier" && function.Kind() != "attribute" {
		return ""
	}
	name := compactText(function, p.source)
	for _, r := range lastSegment(name) {
		if unicode.IsUpper(r) {
			return name
		}
		break
	}
	return ""
}

// typeText renders an annotation: whitespace is normalized, string forward
// references are unquoted, Annotated[T, ...] keeps T only, and Literal[...]
// arguments stay verbatim.
func (p *fileParser) typeText(node *sitter.Node) string {
	switch node.Kind() {
	case "type":
		if node.NamedChildCount() == 1 {
			return p.typeText(node.NamedChild(0))
		}
	case "identifier", "attribute", "none", "ellipsis", "integer", "true", "false":
		return compactText(node, p.source)
	case "string":
		if content, ok := p.stringContent(node); ok && forwardReference(content) {
			return strings.Join(strings.Fields(content), " ")
		}
	case "generic_type", "subscript":
		name := compactText(subscriptValue(node), p.source)
		if langspec.IsPythonLiteral(model.AliasedImportName(name, p.imports)) {
			return normalizedText(node, p.source)
		}
		switch lastSegment(name) {
		case "Annotated":
			if arguments := p.subscriptArguments(node); len(arguments) != 0 {
				return p.typeText(arguments[0])
			}
		}
		arguments := p.subscriptArguments(node)
		parts := make([]string, len(arguments))
		for i, argument := range arguments {
			parts[i] = p.typeText(argument)
		}
		return name + "[" + strings.Join(parts, ", ") + "]"
	case "union_type":
		var parts []string
		for i := uint(0); i < node.NamedChildCount(); i++ {
			if child := node.NamedChild(i); child.Kind() != "comment" {
				parts = append(parts, p.typeText(child))
			}
		}
		return strings.Join(parts, " | ")
	case "parenthesized_expression":
		for i := uint(0); i < node.NamedChildCount(); i++ {
			if child := node.NamedChild(i); child.Kind() != "comment" {
				return p.typeText(child)
			}
		}
	case "binary_operator":
		operator := node.ChildByFieldName("operator")
		left, right := node.ChildByFieldName("left"), node.ChildByFieldName("right")
		if operator != nil && operator.Utf8Text(p.source) == "|" && left != nil && right != nil {
			return p.typeText(left) + " | " + p.typeText(right)
		}
	case "list":
		parts := make([]string, 0, node.NamedChildCount())
		for i := uint(0); i < node.NamedChildCount(); i++ {
			parts = append(parts, p.typeText(node.NamedChild(i)))
		}
		return "[" + strings.Join(parts, ", ") + "]"
	}
	return normalizedText(node, p.source)
}

// subscriptValue returns the subscripted name of X[...].
func subscriptValue(node *sitter.Node) *sitter.Node {
	if node.Kind() == "subscript" {
		return node.ChildByFieldName("value")
	}
	return node.NamedChild(0)
}

func (p *fileParser) subscriptArguments(node *sitter.Node) []*sitter.Node {
	var arguments []*sitter.Node
	switch node.Kind() {
	case "subscript":
		for i := uint(0); i < node.ChildCount(); i++ {
			if node.FieldNameForChild(uint32(i)) == "subscript" {
				arguments = append(arguments, node.Child(i))
			}
		}
	case "generic_type":
		for i := uint(1); i < node.NamedChildCount(); i++ {
			child := node.NamedChild(i)
			if child.Kind() != "type_parameter" {
				continue
			}
			for j := uint(0); j < child.NamedChildCount(); j++ {
				arguments = append(arguments, child.NamedChild(j))
			}
		}
	}
	return arguments
}

func (p *fileParser) stringContent(node *sitter.Node) (string, bool) {
	var content strings.Builder
	for i := uint(0); i < node.NamedChildCount(); i++ {
		switch child := node.NamedChild(i); child.Kind() {
		case "string_start", "string_end":
		case "string_content":
			content.WriteString(child.Utf8Text(p.source))
		default:
			return "", false
		}
	}
	return content.String(), true
}

// forwardReference reports whether a string annotation spells a type, such
// as "Foo", "pkg.Foo" or "list[Foo] | None".
func forwardReference(text string) bool {
	text = strings.TrimSpace(text)
	if text == "" || !unicode.IsLetter(rune(text[0])) && text[0] != '_' {
		return false
	}
	for _, r := range text {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("_.[], |", r) {
			return false
		}
	}
	return true
}

func fieldChildren(node *sitter.Node, field string) []*sitter.Node {
	var result []*sitter.Node
	for i := uint(0); i < node.ChildCount(); i++ {
		if node.FieldNameForChild(uint32(i)) == field {
			result = append(result, node.Child(i))
		}
	}
	return result
}

func fieldIndex(t model.Type, name string) int {
	for i, field := range t.Fields {
		if field.Name == name {
			return i
		}
	}
	return -1
}

func contains(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}

// visibility follows Python naming conventions: a leading underscore marks a
// protected member, a name-mangled __name a private one; dunders are public.
func visibility(name string) model.Visibility {
	switch {
	case isDunder(name):
		return model.Public
	case strings.HasPrefix(name, "__"):
		return model.Private
	case strings.HasPrefix(name, "_"):
		return model.Protected
	default:
		return model.Public
	}
}

func isDunder(name string) bool {
	return len(name) > 4 && strings.HasPrefix(name, "__") && strings.HasSuffix(name, "__")
}

func lastSegment(name string) string {
	return name[strings.LastIndexByte(name, '.')+1:]
}

// compactText drops whitespace and comments, so dotted names never contain
// the spacing or line breaks of their source.
func compactText(node *sitter.Node, source []byte) string {
	if node == nil {
		return ""
	}
	if node.ChildCount() == 0 {
		return node.Utf8Text(source)
	}
	var text strings.Builder
	for i := uint(0); i < node.ChildCount(); i++ {
		if child := node.Child(i); child.Kind() != "comment" {
			text.WriteString(compactText(child, source))
		}
	}
	return text.String()
}

func normalizedText(node *sitter.Node, source []byte) string {
	return strings.Join(strings.Fields(node.Utf8Text(source)), " ")
}

func row(node *sitter.Node) int {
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
		return nodeSpan(bad), fmt.Errorf("Python syntax error at line %d near %q", bad.StartPosition().Row+1, snippet)
	}
	return nodeSpan(root), fmt.Errorf("Python syntax error")
}
