package typescript

import (
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"strconv"
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"

	"github.com/Mino829/umlgen/internal/language/langspec"
	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/sequence"
)

// SequenceBackend names the TypeScript sequence analysis in diagrams and
// diagnostics.
const SequenceBackend = "tree-sitter-typescript"

// AnalyzeSequence lowers the selected TypeScript sources to a static sequence
// program. It reads the supplied bytes plus project markers, tsconfig files
// and package manifests: it never runs tsc, Node or npm, never reads
// node_modules and never downloads anything. Imports resolve through the
// class-diagram linker (relative paths, index files, tsconfig paths and
// baseUrl, workspace packages). Calls are bound to one selected body only on
// affirmative syntactic proof; everything else stays an unexpanded call.
// Cancellation is checked per file and per lowered statement and expression.
func AnalyzeSequence(ctx context.Context, sources []sequence.Source) (sequence.Program, error) {
	bounds := NewBounds()
	return analyzeSequence(ctx, sources, func(root string) Files { return WorkingTree{Root: root, Bounds: bounds} })
}

func analyzeSequence(ctx context.Context, sources []sequence.Source, filesFor func(root string) Files) (sequence.Program, error) {
	a := &seqAnalysis{
		ctx:       ctx,
		filesFor:  filesFor,
		fileSets:  map[string]Files{},
		workspace: NewWorkspace(),
		program:   sequence.Program{Language: langspec.TypeScript.Name, Backend: SequenceBackend},
		decls:     map[declKey]*seqDecl{},
		refs:      map[refKey]binding{},
		desc:      map[*seqClass][]*seqClass{},
		cands:     map[candKey][]*seqCallable{},
		ids:       map[string]int{},
	}
	defer a.close()
	if err := ctx.Err(); err != nil {
		return sequence.Program{}, err
	}
	for _, source := range sources {
		if err := ctx.Err(); err != nil {
			return sequence.Program{}, err
		}
		a.addFile(source)
	}
	a.linker = newLinker(a.units)
	a.resolveHierarchy()
	for _, c := range a.callables {
		a.identify(c)
	}
	if err := a.lowerAll(); err != nil {
		return sequence.Program{}, err
	}
	return a.program, nil
}

type declKey struct {
	path string
	name string
}

type refKey struct {
	unit  *model.SourceUnit
	scope string
	text  string
}

type candKey struct {
	class *seqClass
	kind  memberKind
	name  string
}

type seqAnalysis struct {
	ctx       context.Context
	filesFor  func(root string) Files
	fileSets  map[string]Files
	workspace *Workspace
	program   sequence.Program
	trees     []*sitter.Tree
	files     []*seqFile
	units     []*model.SourceUnit
	linker    *linker
	decls     map[declKey]*seqDecl
	refs      map[refKey]binding
	classes   []*seqClass
	callables []*seqCallable
	derived   map[*seqClass][]*seqClass
	desc      map[*seqClass][]*seqClass
	cands     map[candKey][]*seqCallable
	ids       map[string]int
}

type seqFile struct {
	path   string
	root   string
	module string
	src    []byte
	unit   *model.SourceUnit
}

func (f *seqFile) text(n *sitter.Node) string {
	if n == nil {
		return ""
	}
	return n.Utf8Text(f.src)
}

// seqDecl is what one declared name denotes: a class or interface (type
// namespace) and a function value (value namespace) may share a name.
type seqDecl struct {
	class *seqClass
	value *seqCallable
}

type seqClass struct {
	file      *seqFile
	name      string
	qualified string
	local     string
	scope     []string
	// kind is class, abstract or interface.
	kind string
	// extends is the dotted name of the base class; exprBase marks a base
	// given by another expression (a mixin call), which is never resolved.
	extends  string
	exprBase bool
	parents  []string
	base     *seqClass
	ifaces   []*seqClass
	// openBase marks a base chain that leaves the selected declarations.
	openBase bool
	methods  map[string]*seqCallable
	statics  map[string]*seqCallable
	getters  map[string]*seqCallable
	setters  map[string]*seqCallable
	fields   map[string]*seqField
	ctor     *seqCallable
	tparams  map[string]bool
}

type seqField struct {
	name     string
	typ      string
	newClass string
	private  bool
	readonly bool
	static   bool
	assigned bool
	arrow    *seqCallable
}

type seqCallable struct {
	file        *seqFile
	owner       *seqClass
	outer       *seqCallable
	scope       []string
	node        *sitter.Node
	body        *sitter.Node
	name        string
	kind        string
	valueKind   string
	local       string
	qualified   string
	selector    string
	id          string
	participant string
	returns     string
	params      []seqParam
	tparams     map[string]bool
	private     bool
	static      bool
	async       bool
	generator   bool
	abstract    bool
}

type seqParam struct {
	names    []string
	typ      string
	optional bool
	rest     bool
}

func (a *seqAnalysis) close() {
	for _, tree := range a.trees {
		tree.Close()
	}
}

func (a *seqAnalysis) diagnose(code, message, file string, span model.SourceSpan, isError bool) {
	a.program.Diagnostics = append(a.program.Diagnostics, sequence.Diagnostic{Code: code, Message: message, File: file, Span: span, Error: isError})
}

func (a *seqAnalysis) addFile(source sequence.Source) {
	a.program.Files = append(a.program.Files, sequence.File{Path: source.Path, Hash: fmt.Sprintf("%x", sha256.Sum256(source.Content))})
	unit, tree, err := parseUnit(source.Path, source.Content)
	if err != nil {
		code, span := "parse-error", model.SourceSpan{}
		if n := len(unit.Diagnostics); n > 0 {
			code, span = unit.Diagnostics[n-1].Code, unit.Diagnostics[n-1].Span
		}
		a.diagnose(code, err.Error(), source.Path, span, true)
		return
	}
	a.trees = append(a.trees, tree)
	files := a.fileSets[source.Root]
	if files == nil {
		files = a.filesFor(source.Root)
		a.fileSets[source.Root] = files
	}
	BindContext(unit, files, a.workspace)
	f := &seqFile{path: source.Path, root: source.Root, module: unit.PackagePath + "/" + moduleName(source.Path), src: source.Content, unit: unit}
	a.files = append(a.files, f)
	a.units = append(a.units, unit)
	a.declareStatements(f, tree.RootNode(), nil)
}

// declFor returns the declaration record of a name declared in namespace ns.
func (a *seqAnalysis) declFor(f *seqFile, ns []string, name string) *seqDecl {
	key := declKey{path: f.path, name: strings.Join(append(append([]string{f.module}, ns...), name), ".")}
	d := a.decls[key]
	if d == nil {
		d = &seqDecl{}
		a.decls[key] = d
	}
	return d
}

// declareStatements collects the classes, interfaces and function values of a
// module or namespace body.
func (a *seqAnalysis) declareStatements(f *seqFile, body *sitter.Node, ns []string) {
	for i := uint(0); i < body.NamedChildCount(); i++ {
		s := body.NamedChild(i)
		exported, isDefault := false, false
		if s.Kind() == "export_statement" {
			exported, isDefault = true, hasToken(s, "default")
			switch {
			case s.ChildByFieldName("declaration") != nil:
				s = s.ChildByFieldName("declaration")
			case s.ChildByFieldName("value") != nil:
				s = s.ChildByFieldName("value")
			default:
				continue
			}
		}
		switch s.Kind() {
		case "function_declaration", "generator_function_declaration", "function_expression", "generator_function", "arrow_function":
			a.declareFunction(f, s, ns, exported, isDefault)
		case "lexical_declaration", "variable_declaration":
			a.declareVariables(f, s, ns, exported)
		case "class_declaration", "abstract_class_declaration", "interface_declaration":
			a.declareClass(f, s, ns)
		case "internal_module", "module":
			a.declareNamespace(f, s, ns)
		case "expression_statement":
			if inner := firstNonComment(s); inner != nil && isNamespace(inner) {
				a.declareNamespace(f, inner, ns)
			}
		}
	}
}

func (a *seqAnalysis) declareNamespace(f *seqFile, n *sitter.Node, ns []string) {
	name, body := n.ChildByFieldName("name"), n.ChildByFieldName("body")
	if name == nil || name.Kind() == "string" || body == nil {
		return
	}
	a.declareStatements(f, body, append(slices.Clone(ns), strings.Split(compact(f.text(name)), ".")...))
}

func (a *seqAnalysis) declareFunction(f *seqFile, n *sitter.Node, ns []string, exported, isDefault bool) {
	name := "default"
	if id := n.ChildByFieldName("name"); id != nil {
		name = f.text(id)
	}
	if n.ChildByFieldName("body") == nil {
		return
	}
	c := a.newCallable(f, nil, n, "function", name, strings.Join(append(slices.Clone(ns), name), "."), ns)
	c.valueKind = "function"
	a.addValue(f, c, ns, exported, isDefault)
}

func (a *seqAnalysis) declareVariables(f *seqFile, n *sitter.Node, ns []string, exported bool) {
	valueKind := "var"
	if n.Kind() == "lexical_declaration" {
		valueKind = "let"
		if first := n.Child(0); first != nil && f.text(first) == "const" {
			valueKind = "const"
		}
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		d := n.NamedChild(i)
		if d.Kind() != "variable_declarator" {
			continue
		}
		name, value := d.ChildByFieldName("name"), d.ChildByFieldName("value")
		if name == nil || name.Kind() != "identifier" || value == nil {
			continue
		}
		switch value.Kind() {
		case "arrow_function", "function_expression", "generator_function":
		default:
			continue
		}
		text := f.text(name)
		c := a.newCallable(f, nil, value, "value", text, strings.Join(append(slices.Clone(ns), text), "."), ns)
		c.valueKind = valueKind
		a.addValue(f, c, ns, exported, false)
	}
}

// addValue registers a function value as a Kind-less type of its unit, so the
// class-diagram linker binds it through imports, barrels and namespaces.
func (a *seqAnalysis) addValue(f *seqFile, c *seqCallable, ns []string, exported, isDefault bool) {
	a.callables = append(a.callables, c)
	typ := model.Type{Name: c.name, Enclosing: slices.Clone(ns), Visibility: model.Package, Source: f.path, Line: line(c.node), Package: f.unit.PackagePath, Module: f.module}
	if exported && !isDefault {
		typ.Visibility = model.Public
	}
	f.unit.Types = append(f.unit.Types, typ)
	if isDefault && len(ns) == 0 {
		f.unit.Imports = append(f.unit.Imports, model.Import{Export: true, Symbol: c.name, Alias: "default", Span: nodeSpan(c.node)})
	}
	a.declFor(f, ns, c.name).value = c
}

func (a *seqAnalysis) declareClass(f *seqFile, n *sitter.Node, ns []string) {
	nameNode := n.ChildByFieldName("name")
	if nameNode == nil {
		return
	}
	name := f.text(nameNode)
	kind := "class"
	switch n.Kind() {
	case "abstract_class_declaration":
		kind = "abstract"
	case "interface_declaration":
		kind = "interface"
	}
	d := a.declFor(f, ns, name)
	c := d.class
	if c == nil {
		local := strings.Join(append(slices.Clone(ns), name), ".")
		c = &seqClass{file: f, name: name, local: local, qualified: f.module + "." + local, scope: slices.Clone(ns), kind: kind}
		c.methods, c.statics = map[string]*seqCallable{}, map[string]*seqCallable{}
		c.getters, c.setters = map[string]*seqCallable{}, map[string]*seqCallable{}
		c.fields = map[string]*seqField{}
		d.class = c
		a.classes = append(a.classes, c)
	} else if kind != "interface" {
		c.kind = kind
	}
	c.tparams = typeParamSet(n.ChildByFieldName("type_parameters"), f.src)
	for i := uint(0); i < n.NamedChildCount(); i++ {
		switch clause := n.NamedChild(i); clause.Kind() {
		case "class_heritage":
			a.heritage(f, c, clause)
		case "extends_type_clause":
			for j := uint(0); j < clause.NamedChildCount(); j++ {
				if parent := clause.NamedChild(j); parent.Kind() != "comment" {
					c.parents = append(c.parents, compact(f.text(parent)))
				}
			}
		}
	}
	if body := n.ChildByFieldName("body"); body != nil {
		a.members(f, c, body)
	}
}

func (a *seqAnalysis) heritage(f *seqFile, c *seqClass, heritage *sitter.Node) {
	for i := uint(0); i < heritage.NamedChildCount(); i++ {
		clause := heritage.NamedChild(i)
		switch clause.Kind() {
		case "extends_clause":
			if value := clause.ChildByFieldName("value"); value != nil {
				switch value.Kind() {
				case "identifier", "member_expression", "nested_identifier":
					c.extends = compact(f.text(value))
				default:
					c.exprBase = true
				}
			}
		case "implements_clause":
			for j := uint(0); j < clause.NamedChildCount(); j++ {
				if parent := clause.NamedChild(j); parent.Kind() != "comment" {
					c.parents = append(c.parents, compact(f.text(parent)))
				}
			}
		}
	}
}

// memberName returns the statically known name of a class or interface
// member; computed names have none.
func (f *seqFile) memberName(member *sitter.Node) string {
	name := member.ChildByFieldName("name")
	if name == nil {
		return ""
	}
	switch name.Kind() {
	case "property_identifier", "private_property_identifier", "identifier":
		return f.text(name)
	case "string":
		return stringValue(name, f.src)
	}
	return ""
}

func (f *seqFile) private(member *sitter.Node) bool {
	if name := member.ChildByFieldName("name"); name != nil && name.Kind() == "private_property_identifier" {
		return true
	}
	modifier := firstNamed(member, "accessibility_modifier")
	return modifier != nil && strings.TrimSpace(f.text(modifier)) == "private"
}

func (a *seqAnalysis) members(f *seqFile, c *seqClass, body *sitter.Node) {
	sets := map[string]bool{}
	for i := uint(0); i < body.NamedChildCount(); i++ {
		member := body.NamedChild(i)
		name := f.memberName(member)
		if name == "" {
			continue
		}
		switch member.Kind() {
		case "method_definition":
			a.method(f, c, member, name, sets)
		case "abstract_method_signature", "method_signature":
			if _, declared := c.methods[name]; !declared {
				m := a.newCallable(f, c, member, "method", name, c.local+"."+name, c.scope)
				m.abstract = true
				c.methods[name] = m
			}
		case "public_field_definition":
			a.field(f, c, member, name)
		}
	}
	for name := range sets {
		if field := c.fields[name]; field != nil {
			field.assigned = true
		}
	}
}

func (a *seqAnalysis) method(f *seqFile, c *seqClass, member *sitter.Node, name string, sets map[string]bool) {
	body := member.ChildByFieldName("body")
	static := hasToken(member, "static")
	switch {
	case name == "constructor" && !static:
		m := a.newCallable(f, c, member, "ctor", "constructor", c.local+".constructor", c.scope)
		c.ctor = m
		a.callables = append(a.callables, m)
		a.parameterProperties(f, c, member)
		thisAssignments(body, f.src, sets)
	case hasToken(member, "get") && !static:
		m := a.newCallable(f, c, member, "get", name+".get", c.local+"."+name+".get", c.scope)
		m.private = f.private(member)
		c.getters[name] = m
		a.callables = append(a.callables, m)
	case hasToken(member, "set") && !static:
		m := a.newCallable(f, c, member, "set", name+".set", c.local+"."+name+".set", c.scope)
		m.private = f.private(member)
		c.setters[name] = m
		a.callables = append(a.callables, m)
	case hasToken(member, "get") || hasToken(member, "set"):
		// Static accessors are not modeled.
	default:
		m := a.newCallable(f, c, member, "method", name, c.local+"."+name, c.scope)
		m.private, m.static = f.private(member), static
		if static {
			c.statics[name] = m
		} else {
			c.methods[name] = m
		}
		a.callables = append(a.callables, m)
	}
}

func (a *seqAnalysis) parameterProperties(f *seqFile, c *seqClass, ctor *sitter.Node) {
	list := ctor.ChildByFieldName("parameters")
	if list == nil {
		return
	}
	for i := uint(0); i < list.NamedChildCount(); i++ {
		p := list.NamedChild(i)
		if p.Kind() != "required_parameter" && p.Kind() != "optional_parameter" {
			continue
		}
		readonly := hasToken(p, "readonly")
		if firstNamed(p, "accessibility_modifier") == nil && !readonly {
			continue
		}
		pattern := p.ChildByFieldName("pattern")
		if pattern == nil || pattern.Kind() != "identifier" {
			continue
		}
		name := f.text(pattern)
		c.fields[name] = &seqField{name: name, typ: annotationText(p.ChildByFieldName("type"), f.src), private: f.private(p), readonly: readonly}
	}
}

func (a *seqAnalysis) field(f *seqFile, c *seqClass, member *sitter.Node, name string) {
	field := &seqField{name: name, typ: annotationText(member.ChildByFieldName("type"), f.src), private: f.private(member)}
	field.readonly, field.static = hasToken(member, "readonly"), hasToken(member, "static")
	if value := member.ChildByFieldName("value"); value != nil {
		switch value.Kind() {
		case "arrow_function", "function_expression", "generator_function":
			m := a.newCallable(f, c, value, "field-arrow", name, c.local+"."+name, c.scope)
			m.private, m.static = field.private, field.static
			field.arrow = m
			a.callables = append(a.callables, m)
		case "new_expression":
			if ctor := value.ChildByFieldName("constructor"); ctor != nil {
				field.newClass = compact(f.text(ctor))
			}
		}
	}
	c.fields[name] = field
}

// thisAssignments records the properties that code assigns through this.
func thisAssignments(n *sitter.Node, source []byte, into map[string]bool) {
	if n == nil {
		return
	}
	switch n.Kind() {
	case "class_declaration", "class", "function_declaration", "function_expression":
		return
	case "assignment_expression", "augmented_assignment_expression":
		if left := unwrap(n.ChildByFieldName("left")); left != nil && left.Kind() == "member_expression" {
			if object := left.ChildByFieldName("object"); object != nil && object.Kind() == "this" {
				if property := left.ChildByFieldName("property"); property != nil {
					into[property.Utf8Text(source)] = true
				}
			}
		}
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		thisAssignments(n.NamedChild(i), source, into)
	}
}

func typeParamSet(parameters *sitter.Node, source []byte) map[string]bool {
	if parameters == nil {
		return nil
	}
	names := map[string]bool{}
	for i := uint(0); i < parameters.NamedChildCount(); i++ {
		if p := parameters.NamedChild(i); p.Kind() == "type_parameter" {
			if name := p.ChildByFieldName("name"); name != nil {
				names[name.Utf8Text(source)] = true
			}
		}
	}
	return names
}

// annotationText is a type annotation as written, without its colon and with
// whitespace joined.
func annotationText(n *sitter.Node, source []byte) string {
	if n == nil {
		return ""
	}
	text := strings.TrimSpace(n.Utf8Text(source))
	return compact(strings.TrimPrefix(text, ":"))
}

// patternNames returns the names a binding pattern declares.
func patternNames(n *sitter.Node, source []byte) []string {
	if n == nil {
		return nil
	}
	switch n.Kind() {
	case "identifier", "shorthand_property_identifier_pattern":
		return []string{n.Utf8Text(source)}
	case "pair_pattern":
		return patternNames(n.ChildByFieldName("value"), source)
	case "assignment_pattern", "object_assignment_pattern":
		return patternNames(n.ChildByFieldName("left"), source)
	case "property_identifier", "string", "number", "computed_property_name", "type_annotation":
		return nil
	}
	var names []string
	for i := uint(0); i < n.NamedChildCount(); i++ {
		names = append(names, patternNames(n.NamedChild(i), source)...)
	}
	return names
}

func (f *seqFile) params(n *sitter.Node) []seqParam {
	if single := n.ChildByFieldName("parameter"); single != nil && n.Kind() == "arrow_function" {
		return []seqParam{{names: []string{f.text(single)}}}
	}
	list := n.ChildByFieldName("parameters")
	if list == nil {
		return nil
	}
	var result []seqParam
	for i := uint(0); i < list.NamedChildCount(); i++ {
		p := list.NamedChild(i)
		if p.Kind() != "required_parameter" && p.Kind() != "optional_parameter" {
			continue
		}
		pattern := p.ChildByFieldName("pattern")
		if pattern == nil || pattern.Kind() == "this" || f.text(pattern) == "this" {
			continue
		}
		result = append(result, seqParam{
			names:    patternNames(pattern, f.src),
			typ:      annotationText(p.ChildByFieldName("type"), f.src),
			optional: p.Kind() == "optional_parameter" || p.ChildByFieldName("value") != nil,
			rest:     pattern.Kind() == "rest_pattern",
		})
	}
	return result
}

// newCallable creates a callable and its identity, except the canonical ID,
// which only callables with a body have.
func (a *seqAnalysis) newCallable(f *seqFile, owner *seqClass, node *sitter.Node, kind, name, local string, scope []string) *seqCallable {
	c := &seqCallable{file: f, owner: owner, node: node, body: node.ChildByFieldName("body"), name: name, kind: kind, local: local, scope: scope}
	c.qualified = f.module + "." + local
	c.async = hasToken(node, "async")
	c.generator = strings.HasPrefix(node.Kind(), "generator") || hasToken(node, "*")
	c.params = f.params(node)
	c.returns = annotationText(node.ChildByFieldName("return_type"), f.src)
	c.tparams = typeParamSet(node.ChildByFieldName("type_parameters"), f.src)
	display := make([]string, 0, len(c.params))
	for _, p := range c.params {
		text := strings.Join(strings.Fields(p.typ), "")
		if text == "" {
			text = "any"
		}
		if p.rest {
			text = "..." + text
		}
		if p.optional {
			text += "?"
		}
		display = append(display, text)
	}
	c.selector = c.qualified + "(" + strings.Join(display, ",") + ")"
	c.participant = f.module
	if owner != nil {
		c.participant = owner.qualified
	}
	return c
}

// identify gives a callable with a body its canonical ID.
func (a *seqAnalysis) identify(c *seqCallable) {
	if c.body == nil {
		return
	}
	c.id = c.file.root + "::" + c.selector
	a.ids[c.id]++
	if a.ids[c.id] > 1 {
		c.id += "@" + c.file.path + ":" + strconv.Itoa(int(c.node.StartByte()))
	}
}

func (a *seqAnalysis) lowerAll() error {
	// Nested functions are appended to the program while their enclosing
	// callable is lowered.
	for _, c := range slices.Clone(a.callables) {
		if c.body == nil {
			continue
		}
		if err := a.ctx.Err(); err != nil {
			return err
		}
		a.lowerCallable(c, nil)
	}
	return a.ctx.Err()
}
