package csharp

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

// SequenceBackend names the C# sequence analysis in diagrams and diagnostics.
const SequenceBackend = "tree-sitter-csharp"

// AnalyzeSequence lowers the selected C# sources to a static sequence program.
// It reads the supplied bytes only: it never runs dotnet, MSBuild, a restore,
// analyzers or source generators. Calls are bound to a selected declaration
// only on affirmative syntactic proof (declared types, casts, constructor
// expressions, literals and known return types); everything else stays an
// unexpanded call. Cancellation is cooperative: it is checked per file and per
// lowered statement and expression, not inside one Tree-sitter parse.
func AnalyzeSequence(ctx context.Context, sources []sequence.Source) (sequence.Program, error) {
	a := &seqAnalysis{ctx: ctx, comps: map[seqCompKey]*seqComp{}, program: sequence.Program{Language: langspec.CSharp.Name, Backend: SequenceBackend}}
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
	a.linkProjects()
	a.pairPartials()
	a.assignIdentities()
	if err := a.lowerAll(); err != nil {
		return sequence.Program{}, err
	}
	return a.program, nil
}

type seqAnalysis struct {
	ctx     context.Context
	program sequence.Program
	trees   []*sitter.Tree
	comps   map[seqCompKey]*seqComp
	order   []*seqComp
	methods []*seqMethod
	ids     map[string]int
	// typeComps counts the compilations declaring each qualified type name.
	typeComps map[string]int
	err       error
}

type seqCompKey struct {
	root, compilation string
}

// seqComp is one selected-source binding partition within a source root.
type seqComp struct {
	root, compilation string
	types             map[string]*seqType
	list              []*seqType
	globals           []seqUsing
	// namespaces declare at least one selected top-level type.
	namespaces map[string]bool
	// references name the compilations it binds; visible is itself followed
	// by the selected ones of them.
	references []string
	visible    []*seqComp
}

// ambiguousType stands for a name that several referenced compilations declare.
var ambiguousType = &seqType{dup: true}

// typeNamed returns the declaration a qualified key names for c: its own,
// else the one declared by a referenced compilation.
func (c *seqComp) typeNamed(key string) *seqType {
	if t := c.types[key]; t != nil {
		return t
	}
	var found *seqType
	for _, r := range c.visible[1:] {
		if t := r.types[key]; t != nil {
			if found != nil {
				return ambiguousType
			}
			found = t
		}
	}
	return found
}

func (c *seqComp) declaresNamespace(ns string) bool {
	return slices.ContainsFunc(c.visible, func(r *seqComp) bool { return r.namespaces[ns] })
}

// participant names the lifeline of t. A name that several compilations
// declare is qualified by t's compilation, so their lifelines stay apart.
func (a *seqAnalysis) participant(t *seqType) string {
	if a.typeComps[t.key] < 2 {
		return t.key
	}
	context := t.comp.compilation
	if context == "" {
		context = t.comp.root
	}
	return context + "::" + t.key
}

// linkProjects makes the declarations of referenced compilations visible.
func (a *seqAnalysis) linkProjects() {
	a.typeComps = map[string]int{}
	for _, c := range a.order {
		for key := range c.types {
			a.typeComps[key]++
		}
		for _, d := range a.order {
			// Sources of one project selected through several roots bind
			// together, as do those of referenced projects.
			if d != c && c.compilation != "" && (d.compilation == c.compilation || slices.Contains(c.references, d.compilation)) {
				c.visible = append(c.visible, d)
			}
		}
	}
}

type seqUsing struct {
	name, alias string
	static      bool
}

// seqScope is the lexical namespace context of one declaration.
type seqScope struct {
	file   *seqFile
	comp   *seqComp
	ns     string
	outer  *seqScope
	usings []seqUsing
	// depth counts the namespace levels of ns.
	depth int
}

// Namespace nesting is bounded before any scope is built: a crafted name of
// many segments or deeply nested declarations stays a diagnostic.
const (
	maxNamespaceDepth = 256
	maxNamespaceBytes = 4096
)

// enterNamespace includes implicit enclosing levels of a dotted declaration.
// Every level shares the one qualified name; ok is false beyond the limits.
func (s *seqScope) enterNamespace(name string) (inner *seqScope, ok bool) {
	depth := s.depth + strings.Count(name, ".") + 1
	if depth > maxNamespaceDepth || len(s.ns)+1+len(name) > maxNamespaceBytes {
		return nil, false
	}
	full := qualify(s.ns, name)
	start := len(full) - len(name)
	for {
		dot := strings.IndexByte(full[start:], '.')
		if dot < 0 {
			break
		}
		s = &seqScope{file: s.file, comp: s.comp, ns: full[:start+dot], outer: s, depth: s.depth + 1}
		start += dot + 1
	}
	return &seqScope{file: s.file, comp: s.comp, ns: full, outer: s, depth: depth}, true
}

func (a *seqAnalysis) namespaceLimit(f *seqFile, node *sitter.Node) {
	a.diagnose("namespace-limit", fmt.Sprintf("namespace nesting exceeds %d levels or %d bytes; its declarations are not analyzed", maxNamespaceDepth, maxNamespaceBytes), f.path, nodeSpan(node), true)
}

type seqFile struct {
	path   string
	source []byte
	// approx marks a file read with the first branch of a preprocessor
	// conditional: its callables are candidates, never proven targets.
	approx bool
}

type seqBase struct {
	text  string
	scope *seqScope
	// first is the first entry of its base list, the only one that can name a base class.
	first bool
}

type seqType struct {
	key, name string
	arity     int
	kind      string
	mods      map[string]bool
	partial   bool
	dup       bool
	outer     *seqType
	comp      *seqComp
	bases     []seqBase
	methods   map[string][]*seqMethod
	ctors     []*seqMethod
	members   map[string]*seqMember
	tparams   map[string]bool
	delegate  bool

	resolvedBases bool
	base          *seqType
	ifaces        []*seqType
	// openBase is an unresolved base that member lookup on this type reaches.
	openBase bool
}

// seqMember is a field, property or event.
type seqMember struct {
	name, typ, kind string
	mods            map[string]bool
	scope           *seqScope
	get, set        *seqMethod
}

type seqParam struct {
	name, typ, mod      string
	optional, params    bool
	this                bool
	display             string
	resolvedDeclaration *seqType
}

type seqMethod struct {
	owner     *seqType
	scope     *seqScope
	name      string
	kind      string // method, ctor, get, set, local
	node      *sitter.Node
	body      *sitter.Node
	mods      map[string]bool
	tparams   []string
	params    []seqParam
	returns   string
	explicit  string
	async     bool
	outer     *seqMethod // lexical owner of a local function
	qualified string
	selector  string
	id        string
	chain     *seqChain // constructor initializer: "base" or "this"
	dropped   bool
}

type seqChain struct {
	kind string
	args *sitter.Node
	node *sitter.Node
}

func (a *seqAnalysis) close() {
	for _, tree := range a.trees {
		tree.Close()
	}
}

func (a *seqAnalysis) diagnose(code, message, file string, span model.SourceSpan, isError bool) {
	a.program.Diagnostics = append(a.program.Diagnostics, sequence.Diagnostic{Code: code, Message: message, File: file, Span: span, Error: isError})
}

func (a *seqAnalysis) comp(key seqCompKey) *seqComp {
	c := a.comps[key]
	if c == nil {
		c = &seqComp{root: key.root, compilation: key.compilation, types: map[string]*seqType{}, namespaces: map[string]bool{}}
		c.visible = []*seqComp{c}
		a.comps[key] = c
		a.order = append(a.order, c)
	}
	return c
}

func (a *seqAnalysis) addFile(source sequence.Source) {
	a.program.Files = append(a.program.Files, sequence.File{Path: source.Path, Hash: fmt.Sprintf("%x", sha256.Sum256(source.Content))})
	tree, parsed, assumed, err := parseTree(source.Content)
	if err != nil {
		a.diagnose("parse-error", err.Error(), source.Path, model.SourceSpan{}, true)
		return
	}
	a.trees = append(a.trees, tree)
	root := tree.RootNode()
	if root.HasError() {
		span, err := syntaxError(root, parsed)
		a.diagnose("syntax-error", err.Error()+"; the file's callables are not analyzed", source.Path, span, true)
		return
	}
	f := &seqFile{path: source.Path, source: parsed, approx: len(assumed) != 0}
	for _, d := range assumed {
		a.diagnose(d.Code, "the first branch of a preprocessor conditional was assumed; callables of this file are candidates, not proven targets", source.Path, d.Span, false)
	}
	comp := a.comp(seqCompKey{root: source.Root, compilation: source.Compilation})
	for _, reference := range source.References {
		if reference != source.Compilation && !slices.Contains(comp.references, reference) {
			comp.references = append(comp.references, reference)
		}
	}
	for _, imp := range source.Imports {
		if u := (seqUsing{name: imp.Name, alias: imp.Alias, static: imp.Static}); !slices.Contains(comp.globals, u) {
			comp.globals = append(comp.globals, u)
		}
	}
	scope := &seqScope{file: f, comp: comp}
	a.declarations(f, root, 0, scope)
}

// usingsOf reads directives in one lexical scope, stopping at a file-scoped namespace.
func (a *seqAnalysis) usingsOf(f *seqFile, container *sitter.Node, start uint, scope *seqScope) {
	reader := fileParser{source: f.source, path: f.path, unit: &model.SourceUnit{}}
	for i := start; i < container.NamedChildCount(); i++ {
		child := container.NamedChild(i)
		if child.Kind() == "file_scoped_namespace_declaration" {
			break
		}
		if child.Kind() != "using_directive" {
			continue
		}
		before := len(reader.unit.Imports)
		reader.using(child, "")
		if len(reader.unit.Imports) == before {
			continue
		}
		imp := reader.unit.Imports[before]
		u := seqUsing{name: imp.Name, alias: imp.Alias, static: imp.Static}
		if imp.Global {
			scope.comp.globals = append(scope.comp.globals, u)
		} else {
			scope.usings = append(scope.usings, u)
		}
	}
}

func (a *seqAnalysis) declarations(f *seqFile, container *sitter.Node, start uint, scope *seqScope) {
	a.usingsOf(f, container, start, scope)
	for i := start; i < container.NamedChildCount(); i++ {
		child := container.NamedChild(i)
		switch kind := child.Kind(); kind {
		case "file_scoped_namespace_declaration":
			inner, ok := scope.enterNamespace(renderType(child.ChildByFieldName("name"), f.source))
			if !ok {
				a.namespaceLimit(f, child)
				return
			}
			a.declarations(f, container, i+1, inner)
			return
		case "namespace_declaration":
			if body := child.ChildByFieldName("body"); body != nil {
				inner, ok := scope.enterNamespace(renderType(child.ChildByFieldName("name"), f.source))
				if !ok {
					a.namespaceLimit(f, child)
					continue
				}
				a.declarations(f, body, 0, inner)
			}
		case "preproc_if", "preproc_elif", "preproc_else":
			branch := *scope
			branch.usings = slices.Clone(scope.usings)
			a.declarations(f, child, 0, &branch)
		default:
			if isTypeDeclaration(kind) {
				a.typeDeclaration(f, child, scope.ns, scope, nil)
			}
		}
	}
}

func typeArity(node *sitter.Node) int {
	for i := uint(0); i < node.NamedChildCount(); i++ {
		if list := node.NamedChild(i); list.Kind() == "type_parameter_list" {
			count := 0
			for j := uint(0); j < list.NamedChildCount(); j++ {
				if list.NamedChild(j).Kind() == "type_parameter" {
					count++
				}
			}
			return count
		}
	}
	return 0
}

func typeParameterSet(node *sitter.Node, source []byte) map[string]bool {
	for i := uint(0); i < node.NamedChildCount(); i++ {
		if list := node.NamedChild(i); list.Kind() == "type_parameter_list" {
			names, _ := typeParameters(list, source)
			set := make(map[string]bool, len(names))
			for _, name := range names {
				set[name] = true
			}
			return set
		}
	}
	return nil
}

func segment(name string, arity int) string {
	if arity > 0 {
		return name + "`" + strconv.Itoa(arity)
	}
	return name
}

func (a *seqAnalysis) typeDeclaration(f *seqFile, node *sitter.Node, ns string, scope *seqScope, outer *seqType) {
	name := nodeText(node.ChildByFieldName("name"), f.source)
	arity := typeArity(node)
	key := segment(name, arity)
	switch {
	case outer != nil:
		key = outer.key + "." + key
	case ns != "":
		key = ns + "." + key
	}
	mods := modifierSet(node, f.source)
	t := scope.comp.types[key]
	switch {
	case t == nil:
		t = &seqType{key: key, name: name, arity: arity, kind: sequenceTypeKind(node), mods: map[string]bool{}, partial: mods["partial"], outer: outer, comp: scope.comp,
			methods: map[string][]*seqMethod{}, members: map[string]*seqMember{}, tparams: map[string]bool{}}
		scope.comp.types[key] = t
		scope.comp.list = append(scope.comp.list, t)
	case t.partial && mods["partial"] && t.kind == sequenceTypeKind(node):
	default:
		t.dup = true
	}
	if outer == nil {
		scope.comp.namespaces[ns] = true
	}
	for m := range mods {
		t.mods[m] = true
	}
	for name := range typeParameterSet(node, f.source) {
		t.tparams[name] = true
	}
	if node.Kind() == "delegate_declaration" {
		t.delegate = true
		return
	}
	for i := uint(0); i < node.NamedChildCount(); i++ {
		child := node.NamedChild(i)
		switch child.Kind() {
		case "base_list":
			first := true
			for j := uint(0); j < child.NamedChildCount(); j++ {
				entry := child.NamedChild(j)
				if entry.Kind() == "comment" || entry.Kind() == "argument_list" {
					continue
				}
				if entry.Kind() == "primary_constructor_base_type" {
					entry = entry.ChildByFieldName("type")
				}
				t.bases = append(t.bases, seqBase{text: renderType(entry, f.source), scope: scope, first: first})
				first = false
			}
		case "parameter_list":
			if node.Kind() == "record_declaration" {
				for _, p := range seqParams(child, f.source) {
					t.members[p.name] = &seqMember{name: p.name, typ: p.typ, kind: "property", mods: map[string]bool{}, scope: scope}
				}
			}
		}
	}
	if body := node.ChildByFieldName("body"); body != nil {
		a.members(f, body, t, scope)
	}
}

func sequenceTypeKind(node *sitter.Node) string {
	switch node.Kind() {
	case "struct_declaration":
		return "struct"
	case "interface_declaration":
		return "interface"
	case "enum_declaration":
		return "enum"
	case "record_declaration":
		if hasToken(node, "struct") {
			return "struct"
		}
		return "record"
	case "delegate_declaration":
		return "delegate"
	}
	return "class"
}

func (a *seqAnalysis) members(f *seqFile, body *sitter.Node, t *seqType, scope *seqScope) {
	for i := uint(0); i < body.NamedChildCount(); i++ {
		child := body.NamedChild(i)
		switch kind := child.Kind(); {
		case kind == "preproc_if" || kind == "preproc_elif" || kind == "preproc_else":
			a.members(f, child, t, scope)
		case isTypeDeclaration(kind):
			a.typeDeclaration(f, child, t.key, scope, t)
		case kind == "method_declaration":
			m := a.newMethod(f, child, t, scope, "method")
			t.methods[m.name] = append(t.methods[m.name], m)
		case kind == "constructor_declaration":
			m := a.newMethod(f, child, t, scope, "ctor")
			if !m.mods["static"] {
				t.ctors = append(t.ctors, m)
			}
		case kind == "field_declaration" || kind == "event_field_declaration":
			a.fieldMembers(f, child, t, scope, kind)
		case kind == "property_declaration" || kind == "event_declaration":
			a.propertyMember(f, child, t, scope)
		}
	}
}

func (a *seqAnalysis) fieldMembers(f *seqFile, node *sitter.Node, t *seqType, scope *seqScope, kind string) {
	mods := modifierSet(node, f.source)
	for i := uint(0); i < node.NamedChildCount(); i++ {
		declaration := node.NamedChild(i)
		if declaration.Kind() != "variable_declaration" {
			continue
		}
		typ := renderType(declaration.ChildByFieldName("type"), f.source)
		for j := uint(0); j < declaration.NamedChildCount(); j++ {
			if d := declaration.NamedChild(j); d.Kind() == "variable_declarator" && d.ChildByFieldName("name") != nil {
				memberKind := "field"
				if kind == "event_field_declaration" {
					memberKind = "event"
				}
				name := nodeText(d.ChildByFieldName("name"), f.source)
				if _, exists := t.members[name]; exists {
					t.members[name].typ = ""
					continue
				}
				t.members[name] = &seqMember{name: name, typ: typ, kind: memberKind, mods: mods, scope: scope}
			}
		}
	}
}

func (a *seqAnalysis) propertyMember(f *seqFile, node *sitter.Node, t *seqType, scope *seqScope) {
	name := nodeText(node.ChildByFieldName("name"), f.source)
	mods := modifierSet(node, f.source)
	kind := "property"
	if node.Kind() == "event_declaration" {
		kind = "event"
	}
	member := &seqMember{name: name, typ: renderType(node.ChildByFieldName("type"), f.source), kind: kind, mods: mods, scope: scope}
	if _, exists := t.members[name]; exists {
		member.typ = ""
	}
	t.members[name] = member
	if kind != "property" {
		return
	}
	accessor := func(which string, body *sitter.Node, owner *sitter.Node) {
		m := &seqMethod{owner: t, scope: scope, name: name + "." + which, kind: which, node: owner, body: body, mods: mods, returns: member.typ}
		a.methods = append(a.methods, m)
		if which == "get" {
			member.get = m
		} else {
			member.set = m
		}
	}
	if value := node.ChildByFieldName("value"); value != nil && value.Kind() == "arrow_expression_clause" {
		accessor("get", value, node)
	}
	list := node.ChildByFieldName("accessors")
	for i := uint(0); list != nil && i < list.NamedChildCount(); i++ {
		declaration := list.NamedChild(i)
		if declaration.Kind() != "accessor_declaration" {
			continue
		}
		which := ""
		for j := uint(0); j < declaration.ChildCount(); j++ {
			if token := declaration.Child(j); !token.IsNamed() {
				switch token.Kind() {
				case "get":
					which = "get"
				case "set", "init":
					which = "set"
				}
			}
		}
		if which != "" {
			if body := declaration.ChildByFieldName("body"); body != nil {
				accessor(which, body, declaration)
			}
		}
	}
}

func (a *seqAnalysis) newMethod(f *seqFile, node *sitter.Node, t *seqType, scope *seqScope, kind string) *seqMethod {
	m := &seqMethod{owner: t, scope: scope, kind: kind, node: node, body: node.ChildByFieldName("body"), mods: modifierSet(node, f.source)}
	m.async = m.mods["async"]
	m.name = nodeText(node.ChildByFieldName("name"), f.source)
	if kind == "ctor" {
		m.name = ".ctor"
	}
	m.returns = renderType(node.ChildByFieldName("returns"), f.source)
	if list := node.ChildByFieldName("parameters"); list != nil {
		m.params = seqParams(list, f.source)
	}
	for i := uint(0); i < node.NamedChildCount(); i++ {
		switch child := node.NamedChild(i); child.Kind() {
		case "type_parameter_list":
			m.tparams, _ = typeParameters(child, f.source)
		case "explicit_interface_specifier":
			m.explicit = strings.TrimSuffix(strings.TrimSpace(child.Utf8Text(f.source)), ".")
		case "constructor_initializer":
			chain := &seqChain{node: child, kind: "this"}
			if hasToken(child, "base") {
				chain.kind = "base"
			}
			for j := uint(0); j < child.NamedChildCount(); j++ {
				if list := child.NamedChild(j); list.Kind() == "argument_list" {
					chain.args = list
				}
			}
			m.chain = chain
		}
	}
	a.methods = append(a.methods, m)
	return m
}

// seqParams reads a parameter list. The grammar places the type and name of a
// params parameter directly on the list instead of a parameter node.
func seqParams(list *sitter.Node, source []byte) []seqParam {
	var result []seqParam
	var pending *sitter.Node
	for i := uint(0); i < list.ChildCount(); i++ {
		child := list.Child(i)
		switch list.FieldNameForChild(uint32(i)) {
		case "type":
			pending = child
			continue
		case "name":
			if pending != nil {
				result = append(result, seqParam{name: child.Utf8Text(source), typ: renderType(pending, source), params: true})
				pending = nil
			}
			continue
		}
		if child.Kind() != "parameter" {
			continue
		}
		p := seqParam{name: nodeText(child.ChildByFieldName("name"), source), typ: renderType(child.ChildByFieldName("type"), source)}
		for j := uint(0); j < child.ChildCount(); j++ {
			part := child.Child(j)
			switch text := part.Utf8Text(source); {
			case part.Kind() == "modifier" && (text == "ref" || text == "out" || text == "in"):
				p.mod = text
			case part.Kind() == "modifier" && text == "this":
				p.this = true
			case part.Kind() == "modifier" && text == "params":
				p.params = true
			case !part.IsNamed() && text == "=", part.Kind() == "equals_value_clause":
				p.optional = true
			}
		}
		result = append(result, p)
	}
	return result
}

// pairPartials drops each declaration-only partial method that has exactly one
// implementation with the same normalized signature; the implementation then
// stands for the pair. Unpaired declarations keep no body and never expand.
func (a *seqAnalysis) pairPartials() {
	for _, c := range a.order {
		for _, t := range c.list {
			for _, bucket := range t.methods {
				for _, decl := range bucket {
					if !decl.mods["partial"] || decl.body != nil {
						continue
					}
					var impl []*seqMethod
					for _, other := range bucket {
						if other != decl && other.mods["partial"] && other.body != nil && rawSignature(other) == rawSignature(decl) {
							impl = append(impl, other)
						}
					}
					if len(impl) == 1 {
						decl.dropped = true
					}
				}
				live := bucket[:0]
				for _, m := range bucket {
					if !m.dropped {
						live = append(live, m)
					}
				}
				t.methods[live[0].name] = live
			}
		}
	}
}

func rawSignature(m *seqMethod) string {
	parts := []string{strconv.Itoa(len(m.tparams))}
	for _, p := range m.params {
		parts = append(parts, p.mod+" "+p.typ)
	}
	return strings.Join(parts, ",")
}

// assignIdentities resolves parameter types and gives every callable with a
// body its selector, qualified name and canonical ID.
func (a *seqAnalysis) assignIdentities() {
	a.ids = map[string]int{}
	for _, m := range a.methods {
		m.resolveParams(a)
		a.identify(m)
	}
}

func (m *seqMethod) resolveParams(a *seqAnalysis) {
	for i := range m.params {
		p := &m.params[i]
		display := p.typ
		if decl := a.lookupType(p.typ, m.scope, m.owner, m); decl != nil {
			p.resolvedDeclaration = decl
			display = decl.key
		}
		if p.params {
			display = "params " + display
		}
		if p.mod != "" {
			display = p.mod + " " + display
		}
		p.display = display
	}
}

func (a *seqAnalysis) identify(m *seqMethod) {
	display := make([]string, 0, len(m.params))
	for _, p := range m.params {
		display = append(display, p.display)
	}
	name := m.name
	if m.kind == "method" {
		name = segment(m.name, len(m.tparams))
	}
	switch {
	case m.outer != nil:
		m.qualified = m.outer.qualified + "/" + m.name
	case m.kind == "ctor":
		m.qualified = m.owner.key + m.name
	default:
		m.qualified = m.owner.key + "." + name
	}
	m.selector = m.qualified + "(" + strings.Join(display, ",") + ")"
	if m.body == nil {
		return
	}
	m.id = m.owner.comp.root + "::" + m.selector
	a.ids[m.id]++
	if a.ids[m.id] > 1 {
		span := nodeSpan(m.node)
		m.id += "@" + m.scope.file.path + ":" + strconv.Itoa(span.Start.Offset)
	}
}

func (a *seqAnalysis) lowerAll() error {
	// Local functions are appended while their enclosing callable is lowered.
	for _, m := range slices.Clone(a.methods) {
		if m.body == nil {
			continue
		}
		if err := a.ctx.Err(); err != nil {
			return err
		}
		a.lowerCallable(m, nil)
	}
	return a.ctx.Err()
}
