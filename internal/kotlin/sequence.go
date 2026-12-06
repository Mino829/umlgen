package kotlin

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
	"github.com/Mino829/umlgen/internal/relations"
	"github.com/Mino829/umlgen/internal/sequence"
)

// SequenceBackend names the Kotlin sequence analysis in diagrams and
// diagnostics.
const SequenceBackend = "tree-sitter-kotlin"

// AnalyzeSequence lowers the selected Kotlin sources to a static sequence
// program. It reads only the supplied bytes: it never runs kotlinc, Gradle,
// kapt or KSP, never downloads anything and never executes project code.
// Type names resolve as in class diagrams (imports, aliases, same package,
// wildcard imports, nested and inherited member types). A call is bound to a
// selected body only when exactly one body is certain; open, abstract and
// interface members, function values, delegated properties, unproven
// overloads and calls through implicit receivers of unknown type stay
// unexpanded. Cancellation is checked per file, statement and expression.
func AnalyzeSequence(ctx context.Context, sources []sequence.Source) (sequence.Program, error) {
	a := &seqAnalysis{
		ctx:         ctx,
		program:     sequence.Program{Language: langspec.Kotlin.Name, Backend: SequenceBackend},
		byQualified: map[string][]*seqClass{},
		top:         map[string][]*seqCallable{},
		topProps:    map[string][]*seqProp{},
		extensions:  map[string][]*seqCallable{},
		extProps:    map[string][]*seqProp{},
		localClass:  map[uintptr]*seqClass{},
		lambdas:     map[uintptr]*seqCallable{},
		aliases:     map[string]aliasTarget{},
		ids:         map[string]int{},
		refs:        map[refKey]typeInfo{},
		propTypes:   map[*seqProp]typeInfo{},
		desc:        map[*seqClass][]*seqClass{},
		packages:    map[string]bool{},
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
	// mergeParts drops aliases, which the index needs for Alias lookups.
	types := mergeParts(a.types)
	for _, t := range a.types {
		if t.Kind == model.Alias {
			types = append(types, t)
		}
	}
	a.index = relations.NewIndex(types)
	a.resolveHierarchy()
	a.bindLazy()
	for _, c := range a.callables {
		a.identify(c)
	}
	a.inheritDefaults()
	if err := a.lowerAll(); err != nil {
		return sequence.Program{}, err
	}
	return a.program, nil
}

type refKey struct {
	file  *seqFile
	scope string
	text  string
	kind  relations.Kind
}

type aliasTarget struct {
	file *seqFile
	text string
}

type seqAnalysis struct {
	ctx     context.Context
	program sequence.Program
	trees   []*sitter.Tree
	files   []*seqFile
	types   []model.Type
	index   *relations.Index
	classes []*seqClass
	// byQualified holds more than one class for expect/actual declarations
	// and for one qualified name declared in several roots.
	byQualified map[string][]*seqClass
	// top and topProps are keyed by package-qualified name; extensions by
	// simple name.
	top        map[string][]*seqCallable
	topProps   map[string][]*seqProp
	extensions map[string][]*seqCallable
	// extProps are the top-level extension properties by simple name.
	extProps map[string][]*seqProp
	// localClass holds local classes and object literals by syntax node.
	localClass map[uintptr]*seqClass
	lambdas    map[uintptr]*seqCallable
	aliases    map[string]aliasTarget
	callables  []*seqCallable
	ids        map[string]int
	refs       map[refKey]typeInfo
	// propTypes caches the inferred types of properties without a declared
	// type; an entry in progress is typeInfo{}, which ends cycles.
	propTypes map[*seqProp]typeInfo
	derived   map[*seqClass][]*seqClass
	desc      map[*seqClass][]*seqClass
	// packages are the packages of the analyzed files.
	packages map[string]bool
	// lazyProps are the properties delegated to `lazy { }`, which bindLazy
	// checks against selected declarations named lazy.
	lazyProps []*seqProp
}

type seqFile struct {
	path, root, pkg string
	src             []byte
	p               parser
	imports         []model.Import
	scope           model.Type
	// kotlinx maps the local names imported from kotlinx.coroutines to the
	// imported declarations' own names, which differ under an `as` alias.
	kotlinx     map[string]string
	kotlinxStar bool
}

func (f *seqFile) text(n *sitter.Node) string {
	if n == nil {
		return ""
	}
	return n.Utf8Text(f.src)
}

// coroutineName is the kotlinx.coroutines declaration that the local name
// calls and whether the file imports it from kotlinx.coroutines.
func (f *seqFile) coroutineName(name string) (string, bool) {
	if original, ok := f.kotlinx[name]; ok {
		return original, true
	}
	return name, f.kotlinxStar
}

// canonicalExternal is the binding key of an external type: a simple name
// that no import or selected type binds ("pkg?Name") is the kotlinx.coroutines
// type of that name when the file imports kotlinx.coroutines.*.
func (f *seqFile) canonicalExternal(key string) string {
	if _, name, ok := strings.Cut(key, "?"); ok && f.kotlinxStar {
		return "kotlinx.coroutines." + name
	}
	return key
}

type seqClass struct {
	file      *seqFile
	node      *sitter.Node
	name      string
	qualified string
	local     string
	model     model.Type
	// kind is class, interface, enum, object, companion, entry (an enum entry
	// with a body) or anonymous (an object literal).
	kind                           string
	open, abstract, sealed, expect bool
	outer                          *seqClass
	enclosing                      *seqCallable
	companion                      *seqClass
	nested                         map[string]*seqClass
	entries                        map[string]*seqClass
	supers                         []*sitter.Node
	base                           *seqClass
	ifaces                         []*seqClass
	// delegated are the interfaces implemented by delegation (`: I by v`).
	delegated []*seqClass
	// openBase marks a supertype chain that leaves the selected sources.
	openBase bool
	// dupSupers are supertypes whose name several selected declarations
	// share; which one is inherited is not proven, so none is bound.
	dupSupers []*seqClass
	// superArgs are the type argument texts written for each direct
	// supertype; subst maps the type parameters of every selected supertype
	// to their parameter keys in this class (see substitution).
	superArgs map[*seqClass][]string
	subst     map[*seqClass]map[string]string
	members   map[string][]*seqCallable
	// own are the callables declared by the class itself: members,
	// constructors, initialization, accessors and property lambdas.
	own []*seqCallable
	// memberExts are the extension functions declared as members.
	memberExts map[string][]*seqCallable
	// memberExtProps are the extension properties declared as members.
	memberExtProps map[string][]*seqProp
	// funIface marks a `fun interface`, which a lambda converts to.
	funIface bool
	props    map[string]*seqProp
	ctors    []*seqCallable
	primary  *seqCallable
	init     *seqCallable
	// inits are the property declarations and init blocks in source order.
	inits   []*sitter.Node
	tparams map[string]bool
	// tparamList are the class's own type parameters in declaration order.
	tparamList []string
}

// closed reports a class whose instances are exactly that class.
func (c *seqClass) closed() bool {
	switch c.kind {
	case "object", "companion", "entry", "anonymous":
		return true
	case "interface":
		return false
	}
	return !c.open && !c.abstract && !c.sealed && !c.expect
}

type seqProp struct {
	owner                                          *seqClass
	file                                           *seqFile
	node                                           *sitter.Node
	name, typ, receiver                            string
	mutable, open, abstract, override, final, priv bool
	// prot marks a protected property, visible only inside subclasses.
	prot                     bool
	init                     *sitter.Node
	delegate                 *sitter.Node
	getter, setter, lazy, fn *seqCallable
	tparams                  map[string]bool
}

func (p *seqProp) overridable() bool {
	if p.priv || p.final || p.owner == nil || p.owner.closed() {
		return false
	}
	return p.open || p.abstract || p.override || p.owner.kind == "interface"
}

type seqCallable struct {
	file  *seqFile
	owner *seqClass
	outer *seqCallable
	prop  *seqProp
	node  *sitter.Node
	// body is a function_body, a lambda, or the class node of a synthesized
	// primary constructor or object initializer.
	body       *sitter.Node
	delegation *sitter.Node
	name       string
	// kind is fun, ctor, get, set, lazy, init, lambda or local.
	kind                                                               string
	params                                                             []seqParam
	receiver, returns                                                  string
	tparams                                                            map[string]bool
	suspend, open, abstract, override, final, private, infix, operator bool
	// protected and internal record the other visibilities: a protected
	// member is visible only inside subclasses of its class, and an internal
	// one only inside its module, which the selection does not prove.
	protected, internal bool
	// lambdaRecv is the implicit receiver a lambda adds, if any.
	lambdaRecv                                  *receiver
	local, qualified, selector, id, participant string
	lowered                                     bool
	// keys are the resolved parameter types and bases their written base
	// names, set by identify.
	keys, bases []string
}

type seqParam struct {
	name, typ          string
	hasDefault, vararg bool
	// aliasFn marks a type that is a function type through typealiases.
	aliasFn bool
}

func (p seqParam) fnType() bool { return p.aliasFn || functionTypeText(p.typ) }

// functionTypeText reports a type written as a function type: an arrow
// outside type arguments and parameter lists, after `suspend`, nullability
// and enclosing parentheses are removed. Function<() -> Unit, Unit> is not
// a function type.
func functionTypeText(text string) bool {
	text = strings.TrimSpace(text)
	for {
		text = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(strings.TrimPrefix(text, "suspend ")), "?"))
		if !wrapped(text) {
			break
		}
		text = text[1 : len(text)-1]
	}
	depth := 0
	// The loop skips the > of each arrow, so it keeps an explicit index.
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '<', '(':
			depth++
		case ')', '>':
			depth--
		case '-':
			if i+1 < len(text) && text[i+1] == '>' {
				if depth == 0 {
					return true
				}
				i++
			}
		}
	}
	return false
}

// wrapped reports text enclosed in one pair of matching parentheses.
func wrapped(text string) bool {
	if !strings.HasPrefix(text, "(") || !strings.HasSuffix(text, ")") {
		return false
	}
	depth := 0
	for i := range len(text) {
		switch text[i] {
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 && i < len(text)-1 {
				return false
			}
		}
	}
	return true
}

// overridable reports a member whose runtime body depends on the subclass.
func (c *seqCallable) overridable() bool {
	if c.owner == nil || c.private || c.final || c.owner.closed() || c.kind == "ctor" {
		return false
	}
	return c.open || c.abstract || c.override || c.owner.kind == "interface"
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
	tree, err := parseTree(source.Content)
	if err != nil {
		a.diagnose("parse-error", err.Error(), source.Path, model.SourceSpan{}, true)
		return
	}
	root := tree.RootNode()
	if root.HasError() {
		span, err := syntaxError(root, source.Content)
		a.diagnose("syntax-error", err.Error()+"; the file's callables are not analyzed", source.Path, span, true)
		tree.Close()
		return
	}
	a.trees = append(a.trees, tree)
	f := &seqFile{path: source.Path, root: source.Root, src: source.Content, kotlinx: map[string]string{}}
	f.pkg = packageDeclaration(root, source.Content).Name
	f.imports = importDeclarations(root, source.Content)
	f.p = parser{source: source.Content, pkg: f.pkg, path: source.Path, imports: f.imports}
	f.scope = model.Type{Package: f.pkg, Imports: f.imports, Source: source.Path}
	for _, imp := range f.imports {
		switch {
		case imp.Wildcard && imp.Name == "kotlinx.coroutines":
			f.kotlinxStar = true
		case !imp.Wildcard && strings.HasPrefix(imp.Name, "kotlinx.coroutines."):
			original := imp.Name[strings.LastIndexByte(imp.Name, '.')+1:]
			name := original
			if imp.Alias != "" {
				name = imp.Alias
			}
			f.kotlinx[name] = original
		}
	}
	a.files = append(a.files, f)
	if f.pkg != "" {
		a.packages[f.pkg] = true
	}
	var last *seqProp
	for i := uint(0); i < root.NamedChildCount(); i++ {
		child := root.NamedChild(i)
		switch child.Kind() {
		case "class_declaration", "object_declaration":
			a.types = append(a.types, f.p.parseType(child, nil, nil)...)
			a.declareClass(f, child, nil, nil)
			last = nil
		case "function_declaration":
			a.declareFunction(f, nil, child)
			last = nil
		case "property_declaration":
			last = a.declareProperty(f, nil, child)
			if last != nil {
				a.scanTopProperty(f, last)
			}
		case "getter", "setter":
			if last != nil {
				a.declareAccessor(f, last, child)
			}
		case "type_alias":
			if alias, ok := f.p.parseAlias(child); ok {
				a.types = append(a.types, alias)
				if target := lastNamed(child); target != nil {
					a.aliases[alias.QualifiedName()] = aliasTarget{file: f, text: typeText(target, f.src)}
				}
			}
			last = nil
		default:
			last = nil
		}
	}
}

func typeParamSet(f *seqFile, n *sitter.Node) map[string]bool {
	set := map[string]bool{}
	if parameters := firstChild(n, "type_parameters"); parameters != nil {
		for _, name := range f.p.typeParameterNames(parameters) {
			set[name] = true
		}
	}
	return set
}

// declareClass registers a class, interface, object, companion, enum, local
// class or object literal with its members. outer is the declaring class of
// a nested type; enclosing is the callable declaring a local one.
func (a *seqAnalysis) declareClass(f *seqFile, n *sitter.Node, outer *seqClass, enclosing *seqCallable) *seqClass {
	mods := f.p.modifierWords(n)
	c := &seqClass{
		file: f, node: n, outer: outer, enclosing: enclosing,
		nested: map[string]*seqClass{}, entries: map[string]*seqClass{},
		members: map[string][]*seqCallable{}, memberExts: map[string][]*seqCallable{}, props: map[string]*seqProp{},
		superArgs: map[*seqClass][]string{},
		open:      mods["open"], abstract: mods["abstract"], sealed: mods["sealed"], expect: mods["expect"],
	}
	if parameters := firstChild(n, "type_parameters"); parameters != nil {
		c.tparamList = f.p.typeParameterNames(parameters)
	}
	if name := firstChild(n, "type_identifier"); name != nil {
		c.name = f.text(name)
	}
	switch n.Kind() {
	case "object_declaration":
		c.kind = "object"
	case "companion_object":
		c.kind = "companion"
		if c.name == "" {
			c.name = "Companion"
		}
	case "object_literal":
		c.kind = "anonymous"
		pos := n.StartPosition()
		c.name = fmt.Sprintf("object@%d:%d", pos.Row+1, pos.Column+1)
	default:
		switch {
		case hasToken(n, "interface"):
			c.kind = "interface"
			c.funIface = hasToken(n, "fun")
		case hasToken(n, "enum") || mods["enum"]:
			c.kind = "enum"
		default:
			c.kind = "class"
		}
	}
	if c.name == "" {
		return nil
	}
	c.tparams = typeParamSet(f, n)
	switch {
	case outer != nil:
		c.local, c.qualified = outer.local+"."+c.name, outer.qualified+"."+c.name
		c.model = model.Type{Package: f.pkg, Enclosing: append(slices.Clone(outer.model.Enclosing), outer.model.Name), Name: c.name, Imports: f.imports, Source: f.path}
		if mods["inner"] {
			for name := range outer.tparams {
				c.tparams[name] = true
			}
		}
		outer.nested[c.name] = c
		if c.kind == "companion" {
			outer.companion = c
		}
		a.byQualified[c.qualified] = append(a.byQualified[c.qualified], c)
	case enclosing != nil:
		c.local, c.qualified = enclosing.local+"/"+c.name, enclosing.qualified+"/"+c.name
		c.model = f.scope
		if enclosing.owner != nil {
			c.model = enclosing.owner.model
		}
		a.localClass[n.Id()] = c
	default:
		c.local, c.qualified = c.name, qualify(f.pkg, c.name)
		c.model = model.Type{Package: f.pkg, Name: c.name, Imports: f.imports, Source: f.path}
		a.byQualified[c.qualified] = append(a.byQualified[c.qualified], c)
	}
	if enclosing == nil {
		for name := range c.tparams {
			c.model.TypeParameterNames = append(c.model.TypeParameterNames, name)
		}
		slices.Sort(c.model.TypeParameterNames)
	}
	a.classes = append(a.classes, c)
	for i := uint(0); i < n.NamedChildCount(); i++ {
		if child := n.NamedChild(i); child.Kind() == "delegation_specifier" {
			c.supers = append(c.supers, child)
		}
	}
	body := firstChild(n, "class_body", "enum_class_body")
	switch c.kind {
	case "class", "enum":
		header := firstChild(n, "primary_constructor")
		if header != nil || body == nil || firstChild(body, "secondary_constructor") == nil {
			node := header
			if node == nil {
				node = n
			}
			ctor := a.newCallable(f, c, nil, node, "ctor", "constructor")
			ctor.body = n
			ctor.params = classParams(f, header)
			c.primary = ctor
			c.ctors = append(c.ctors, ctor)
		}
		a.headerProperties(f, c, header)
	case "object", "companion", "anonymous", "entry":
		c.init = a.newCallable(f, c, nil, n, "init", "init")
		c.init.body = n
	}
	if body == nil {
		return c
	}
	var last *seqProp
	for i := uint(0); i < body.NamedChildCount(); i++ {
		child := body.NamedChild(i)
		switch child.Kind() {
		case "function_declaration":
			a.declareFunction(f, c, child)
			last = nil
		case "property_declaration":
			last = a.declareProperty(f, c, child)
			c.inits = append(c.inits, child)
		case "getter", "setter":
			if last != nil {
				a.declareAccessor(f, last, child)
			}
		case "anonymous_initializer":
			c.inits = append(c.inits, child)
			last = nil
		case "secondary_constructor":
			ctor := a.newCallable(f, c, nil, child, "ctor", "constructor")
			ctor.body = child
			ctor.params = readParams(f, firstChild(child, "function_value_parameters"))
			ctorMods := f.p.modifierWords(child)
			ctor.private, ctor.protected, ctor.internal = ctorMods["private"], ctorMods["protected"], ctorMods["internal"]
			ctor.delegation = firstChild(child, "constructor_delegation_call")
			c.ctors = append(c.ctors, ctor)
			a.scanLocal(f, child, ctor)
			last = nil
		case "class_declaration", "object_declaration", "companion_object":
			a.declareClass(f, child, c, nil)
			last = nil
		case "enum_entry":
			a.declareEntry(f, c, child)
			last = nil
		default:
			last = nil
		}
	}
	if owner := c.initializer(); owner != nil {
		for _, n := range c.inits {
			a.scanLocal(f, n, owner)
		}
	}
	return c
}

// initializer is the callable that runs the property initializers and init
// blocks: the primary constructor or the object initialization.
func (c *seqClass) initializer() *seqCallable {
	if c.primary != nil {
		return c.primary
	}
	if c.init != nil {
		return c.init
	}
	if len(c.ctors) > 0 {
		return c.ctors[0]
	}
	return nil
}

// declareEntry registers an enum entry; one with a body is a subclass of the
// enum.
func (a *seqAnalysis) declareEntry(f *seqFile, enum *seqClass, n *sitter.Node) {
	name := firstChild(n, "simple_identifier")
	body := firstChild(n, "class_body")
	if name == nil || body == nil {
		return
	}
	enum.open = true
	c := &seqClass{
		file: f, node: n, outer: enum, kind: "entry", name: f.text(name),
		nested: map[string]*seqClass{}, entries: map[string]*seqClass{},
		members: map[string][]*seqCallable{}, memberExts: map[string][]*seqCallable{}, props: map[string]*seqProp{},
		superArgs: map[*seqClass][]string{},
		model:     enum.model, tparams: map[string]bool{}, base: enum,
	}
	c.local, c.qualified = enum.local+"."+c.name, enum.qualified+"."+c.name
	enum.entries[c.name] = c
	a.classes = append(a.classes, c)
	c.init = a.newCallable(f, c, nil, n, "init", "init")
	c.init.body = n
	for i := uint(0); i < body.NamedChildCount(); i++ {
		switch child := body.NamedChild(i); child.Kind() {
		case "function_declaration":
			a.declareFunction(f, c, child)
		case "property_declaration":
			a.declareProperty(f, c, child)
			c.inits = append(c.inits, child)
		case "anonymous_initializer":
			c.inits = append(c.inits, child)
		}
	}
}

// scanLocal registers the local classes and object literals inside n, so
// that interface candidates are complete before any body is lowered.
func (a *seqAnalysis) scanLocal(f *seqFile, n *sitter.Node, enclosing *seqCallable) {
	if n == nil || enclosing == nil {
		return
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		switch child := n.NamedChild(i); child.Kind() {
		case "object_literal", "class_declaration", "object_declaration":
			a.declareClass(f, child, nil, enclosing)
		default:
			a.scanLocal(f, child, enclosing)
		}
	}
}

// scanTopProperty registers the object literals in the initializer and the
// delegate of a top-level property, so that their members are entries and
// interface candidates. No callable runs a top-level initializer, so the
// literals are declared in a holder named after the property.
func (a *seqAnalysis) scanTopProperty(f *seqFile, p *seqProp) {
	var holder *seqCallable
	for _, n := range []*sitter.Node{p.init, p.delegate} {
		if n == nil {
			continue
		}
		if holder == nil {
			holder = &seqCallable{file: f, kind: "prop", name: p.name, local: p.name, qualified: qualify(f.pkg, p.name), tparams: map[string]bool{}}
		}
		if n.Kind() == "object_literal" {
			a.declareClass(f, n, nil, holder)
		} else {
			a.scanLocal(f, n, holder)
		}
	}
}

// headerProperties registers the val and var parameters of a primary
// constructor as plain properties.
func (a *seqAnalysis) headerProperties(f *seqFile, c *seqClass, header *sitter.Node) {
	if header == nil {
		return
	}
	for i := uint(0); i < header.NamedChildCount(); i++ {
		p := header.NamedChild(i)
		kind := firstChild(p, "binding_pattern_kind")
		name := firstChild(p, "simple_identifier")
		if p.Kind() != "class_parameter" || kind == nil || name == nil {
			continue
		}
		mods := f.p.modifierWords(p)
		c.props[f.text(name)] = &seqProp{
			owner: c, file: f, node: p, name: f.text(name), typ: f.p.typeAfterColon(p), mutable: f.text(kind) == "var",
			open: mods["open"], abstract: mods["abstract"], override: mods["override"], final: mods["final"], priv: mods["private"], prot: mods["protected"],
		}
	}
}

func classParams(f *seqFile, header *sitter.Node) []seqParam {
	if header == nil {
		return nil
	}
	var params []seqParam
	for i := uint(0); i < header.NamedChildCount(); i++ {
		p := header.NamedChild(i)
		if p.Kind() != "class_parameter" {
			continue
		}
		name := firstChild(p, "simple_identifier")
		if name == nil {
			continue
		}
		params = append(params, seqParam{name: f.text(name), typ: f.p.typeAfterColon(p), hasDefault: hasToken(p, "="), vararg: f.p.modifierWords(p)["vararg"]})
	}
	return params
}

// readParams reads function_value_parameters, where vararg modifiers and
// default values are siblings of their parameter.
func readParams(f *seqFile, list *sitter.Node) []seqParam {
	if list == nil {
		return nil
	}
	var params []seqParam
	vararg := false
	for i := uint(0); i < list.ChildCount(); i++ {
		child := list.Child(i)
		switch child.Kind() {
		case "parameter_modifiers":
			vararg = strings.Contains(" "+strings.Join(strings.Fields(f.text(child)), " ")+" ", " vararg ")
		case "parameter":
			name := firstChild(child, "simple_identifier")
			if name != nil {
				params = append(params, seqParam{name: f.text(name), typ: f.p.typeAfterColon(child), vararg: vararg})
			}
			vararg = false
		case "=":
			if len(params) > 0 {
				params[len(params)-1].hasDefault = true
			}
		}
	}
	return params
}

func (a *seqAnalysis) newCallable(f *seqFile, owner *seqClass, outer *seqCallable, node *sitter.Node, kind, name string) *seqCallable {
	c := &seqCallable{file: f, owner: owner, outer: outer, node: node, kind: kind, name: name, tparams: map[string]bool{}}
	switch {
	case outer != nil:
		c.local, c.qualified = outer.local+"/"+name, outer.qualified+"/"+name
	case owner != nil:
		c.local, c.qualified = owner.local+"."+name, owner.qualified+"."+name
	default:
		c.local, c.qualified = name, qualify(f.pkg, name)
	}
	if outer == nil {
		a.callables = append(a.callables, c)
		if owner != nil {
			owner.own = append(owner.own, c)
		}
	}
	return c
}

func (a *seqAnalysis) declareFunction(f *seqFile, owner *seqClass, n *sitter.Node) *seqCallable {
	nameNode := firstChild(n, "simple_identifier")
	if nameNode == nil {
		return nil
	}
	name := f.text(nameNode)
	c := a.newCallable(f, owner, nil, n, "fun", name)
	a.function(f, c, n)
	switch {
	case owner != nil && c.receiver == "":
		owner.members[name] = append(owner.members[name], c)
	case owner != nil:
		owner.memberExts[name] = append(owner.memberExts[name], c)
	case c.receiver != "":
		c.local = receiverName(c.receiver) + "." + name
		a.extensions[name] = append(a.extensions[name], c)
	case owner == nil:
		a.top[c.qualified] = append(a.top[c.qualified], c)
	}
	a.scanLocal(f, c.body, c)
	return c
}

// function reads the signature and modifiers of a function declaration.
func (a *seqAnalysis) function(f *seqFile, c *seqCallable, n *sitter.Node) {
	mods := f.p.modifierWords(n)
	c.receiver = f.p.extensionReceiver(n)
	c.params = readParams(f, firstChild(n, "function_value_parameters"))
	c.body = firstChild(n, "function_body")
	c.returns = f.p.typeAfterColon(n)
	c.tparams = typeParamSet(f, n)
	c.suspend, c.infix, c.operator = mods["suspend"], mods["infix"], mods["operator"]
	c.open, c.override, c.final, c.private = mods["open"], mods["override"], mods["final"], mods["private"]
	c.protected, c.internal = mods["protected"], mods["internal"]
	c.abstract = mods["abstract"] || c.owner != nil && c.owner.kind == "interface" && c.body == nil
}

// receiverName is the simple type name of an extension receiver.
func receiverName(text string) string {
	text = strings.TrimSuffix(relations.Base(text), "?")
	if dot := strings.LastIndexByte(text, '.'); dot >= 0 {
		text = text[dot+1:]
	}
	return text
}

func (a *seqAnalysis) declareProperty(f *seqFile, owner *seqClass, n *sitter.Node) *seqProp {
	variable := firstChild(n, "variable_declaration")
	if variable == nil {
		return nil
	}
	name := firstChild(variable, "simple_identifier")
	if name == nil {
		return nil
	}
	mods := f.p.modifierWords(n)
	p := &seqProp{
		owner: owner, file: f, node: n, name: f.text(name), typ: f.p.typeAfterColon(variable), receiver: f.p.extensionReceiver(n),
		open: mods["open"], abstract: mods["abstract"], override: mods["override"], final: mods["final"], priv: mods["private"], prot: mods["protected"],
		tparams: typeParamSet(f, n),
	}
	if kind := firstChild(n, "binding_pattern_kind"); kind != nil && f.text(kind) == "var" {
		p.mutable = true
	}
	assigned := false
	for i := uint(0); i < n.ChildCount(); i++ {
		child := n.Child(i)
		switch {
		case child.Kind() == "=":
			assigned = true
		case assigned && child.IsNamed() && !isComment(child):
			p.init = child
			assigned = false
		case child.Kind() == "property_delegate":
			p.delegate = firstNamed(child)
			if lazyLambda(f, p.delegate) != nil {
				a.lazyProps = append(a.lazyProps, p)
			}
		}
	}
	for _, kind := range []string{"getter", "setter"} {
		if accessor := firstChild(n, kind); accessor != nil {
			a.declareAccessor(f, p, accessor)
		}
	}
	if p.init != nil && !p.mutable && (p.init.Kind() == "lambda_literal" || p.init.Kind() == "anonymous_function") {
		p.fn = a.newCallable(f, owner, nil, p.init, "lambda", p.name+".lambda")
		p.fn.body = p.init
		p.fn.prop = p
		if p.init.Kind() == "anonymous_function" {
			p.fn.params = readParams(f, firstChild(p.init, "function_value_parameters"))
		}
		a.lambdas[p.init.Id()] = p.fn
	}
	switch {
	case owner != nil && p.receiver == "":
		owner.props[p.name] = p
	case owner == nil && p.receiver == "":
		key := qualify(f.pkg, p.name)
		a.topProps[key] = append(a.topProps[key], p)
	case owner == nil:
		a.extProps[p.name] = append(a.extProps[p.name], p)
	default:
		if owner.memberExtProps == nil {
			owner.memberExtProps = map[string][]*seqProp{}
		}
		owner.memberExtProps[p.name] = append(owner.memberExtProps[p.name], p)
	}
	return p
}

// lazyLambda returns the lambda of a `lazy { }` delegate.
func lazyLambda(f *seqFile, expr *sitter.Node) *sitter.Node {
	if expr == nil || expr.Kind() != "call_expression" {
		return nil
	}
	callee := firstNamed(expr)
	if callee == nil || callee.Kind() != "simple_identifier" || f.text(callee) != "lazy" {
		return nil
	}
	args := callArgs(f, expr)
	if args.lambda != nil && len(args.values) == 0 {
		return args.lambda
	}
	return nil
}

// bindLazy makes a `by lazy { }` delegate a first-access initializer when lazy
// is the stdlib function. When a selected declaration or an explicit import
// of another lazy may be called instead, the delegate stays an ordinary
// expression and reads of the property are delegated accesses.
func (a *seqAnalysis) bindLazy() {
	for _, p := range a.lazyProps {
		if a.lazyShadowed(p) {
			continue
		}
		lambda := lazyLambda(p.file, p.delegate)
		p.lazy = a.newCallable(p.file, p.owner, nil, lambda, "lazy", p.name+".lazy")
		p.lazy.body, p.lazy.prop, p.lazy.returns = lambda, p, p.typ
		a.lambdas[lambda.Id()] = p.lazy
		p.delegate = nil
	}
}

// lazyShadowed reports a declaration named lazy that the delegate of p may
// call instead of the stdlib function: a member or companion member of an
// enclosing class or its supertypes, a selected top-level function or
// property, or an explicit import from outside the kotlin package.
func (a *seqAnalysis) lazyShadowed(p *seqProp) bool {
	for k := p.owner; k != nil; {
		for _, s := range supertypes(k) {
			for _, holder := range []*seqClass{s, s.companion} {
				if holder != nil && (len(holder.members["lazy"]) > 0 || holder.props["lazy"] != nil) {
					return true
				}
			}
		}
		switch {
		case k.outer != nil:
			k = k.outer
		case k.enclosing != nil:
			k = k.enclosing.owner
		default:
			k = nil
		}
	}
	decls, external := a.lookupTop(p.file, "lazy")
	return len(decls) > 0 || external != "" && !strings.HasPrefix(external, "kotlin.") || a.lookupTopProp(p.file, "lazy") != nil
}

func (a *seqAnalysis) declareAccessor(f *seqFile, p *seqProp, n *sitter.Node) {
	body := firstChild(n, "function_body")
	if body == nil {
		return
	}
	kind := "get"
	if n.Kind() == "setter" {
		kind = "set"
	}
	c := a.newCallable(f, p.owner, nil, n, kind, p.name+"."+kind)
	c.body, c.prop = body, p
	if p.tparams != nil {
		c.tparams = p.tparams
	}
	mods := f.p.modifierWords(n)
	c.private = p.priv || mods["private"]
	c.open, c.abstract, c.override, c.final = p.open, p.abstract, p.override, p.final
	if kind == "get" {
		p.getter = c
		c.returns = p.typ
	} else {
		p.setter = c
		param := "value"
		if declared := firstChild(n, "parameter_with_optional_type"); declared != nil {
			if id := firstChild(declared, "simple_identifier"); id != nil {
				param = f.text(id)
			}
		}
		c.params = []seqParam{{name: param, typ: p.typ}}
	}
	if p.owner == nil && p.receiver != "" {
		c.local = receiverName(p.receiver) + "." + c.name
	}
	a.scanLocal(f, body, c)
}

// resolveHierarchy binds the supertypes of every class and indexes the direct
// subclasses and implementers.
func (a *seqAnalysis) resolveHierarchy() {
	a.derived = map[*seqClass][]*seqClass{}
	for _, c := range a.classes {
		for _, specifier := range c.supers {
			typ, invoked, delegated := supertypeName(specifier)
			if typ == nil {
				continue
			}
			name := typeText(typ, c.file.src)
			// A supertype in the header does not see the member types that
			// the class inherits.
			t := a.resolveTypeKind(c.file, c, nil, name, relations.Inheritance)
			p := t.class
			switch {
			case p != nil && t.dup && p != c:
				// Several selected declarations share the name, so the members
				// inherited through it are not proven; like a supertype outside
				// the selection, it may declare any member.
				c.dupSupers = append(c.dupSupers, p)
				c.openBase = true
			case p == nil || p == c:
				if base := relations.Base(name); base != "Any" && base != "kotlin.Any" {
					c.openBase = true
				}
			case p.kind == "interface":
				c.ifaces = append(c.ifaces, p)
				c.superArgs[p] = typeArgs(name)
				if delegated {
					c.delegated = append(c.delegated, p)
				}
			case invoked || c.kind == "interface" || p.kind != "interface":
				if c.base == nil {
					c.base = p
					c.superArgs[p] = typeArgs(name)
				}
			}
		}
	}
	for _, c := range a.classes {
		a.substitution(c, 0)
	}
	for _, c := range a.classes {
		if c.base != nil {
			a.derived[c.base] = append(a.derived[c.base], c)
		}
		for _, i := range c.ifaces {
			a.derived[i] = append(a.derived[i], c)
		}
	}
}

// supertypeName returns the type of a delegation specifier, whether it
// invokes a constructor and whether it delegates to a value (`I by v`).
func supertypeName(specifier *sitter.Node) (typ *sitter.Node, invoked, delegated bool) {
	for i := uint(0); i < specifier.NamedChildCount(); i++ {
		child := specifier.NamedChild(i)
		switch child.Kind() {
		case "constructor_invocation":
			return firstChild(child, "user_type"), true, false
		case "explicit_delegation":
			return firstChild(child, "user_type"), false, true
		case "user_type":
			return child, false, false
		}
	}
	return nil, false, false
}

// substitution maps the type parameters of every selected supertype of c to
// the parameter keys they take in c: a resolved key as paramKey makes it,
// "param:X" for c's own type parameter X, or "" when the argument is not
// proven (a star projection, a missing argument or conflicting paths).
func (a *seqAnalysis) substitution(c *seqClass, depth int) map[*seqClass]map[string]string {
	if c.subst != nil || depth > maxHierarchy {
		return c.subst
	}
	c.subst = map[*seqClass]map[string]string{}
	parents := c.ifaces
	if c.base != nil {
		parents = append([]*seqClass{c.base}, parents...)
	}
	for _, p := range parents {
		args := c.superArgs[p]
		direct := map[string]string{}
		for i, name := range p.tparamList {
			key := ""
			if i < len(args) {
				key = a.argKey(c, args[i])
			}
			direct[name] = key
		}
		merge(c.subst, p, direct)
		for q, m := range a.substitution(p, depth+1) {
			sub := make(map[string]string, len(m))
			for name, key := range m {
				// An unproven binding is "".
				sub[name], _ = substParams(key, direct)
			}
			merge(c.subst, q, sub)
		}
	}
	return c.subst
}

// merge records the substitution m for supertype q; a name that two paths
// substitute differently is not proven.
func merge(subst map[*seqClass]map[string]string, q *seqClass, m map[string]string) {
	old, ok := subst[q]
	if !ok {
		subst[q] = m
		return
	}
	for name, key := range m {
		if old[name] != key {
			old[name] = ""
		}
	}
}

// substParams replaces every "param:X" in key, at any type-argument depth,
// by what X is bound to in m; ok is false when a binding is not proven.
func substParams(key string, m map[string]string) (string, bool) {
	if !strings.Contains(key, "param:") {
		return key, true
	}
	var b strings.Builder
	for {
		i := strings.Index(key, "param:")
		if i < 0 {
			b.WriteString(key)
			return b.String(), true
		}
		b.WriteString(key[:i])
		rest := key[i+len("param:"):]
		end := strings.IndexAny(rest, "<>,?")
		if end < 0 {
			end = len(rest)
		}
		v := m[rest[:end]]
		if v == "" {
			return "", false
		}
		rest = rest[end:]
		if strings.HasSuffix(v, "?") && strings.HasPrefix(rest, "?") {
			rest = rest[1:]
		}
		b.WriteString(v)
		key = rest
	}
}

// argKey is the parameter key of a type argument written in c, or "" for a
// star projection.
func (a *seqAnalysis) argKey(c *seqClass, text string) string {
	if key := a.typeKey(c.file, c, nil, text); key != "*" {
		return key
	}
	return ""
}

// typeArgs splits the type arguments of the last segment of a type, such as
// Int and String in Sink<Int, String>.
func typeArgs(text string) []string {
	text = strings.TrimSpace(text)
	if !strings.HasSuffix(text, ">") {
		return nil
	}
	// Function-type arrows are blanked so that their > is not a bracket.
	scan := strings.ReplaceAll(text, "->", "  ")
	depth, open := 0, -1
	for i := len(scan) - 1; i >= 0 && open < 0; i-- {
		switch scan[i] {
		case '>':
			depth++
		case '<':
			depth--
			if depth == 0 {
				open = i
			}
		}
	}
	if open < 0 {
		return nil
	}
	var args []string
	start := open + 1
	depth = 0
	for i := start; i < len(scan)-1; i++ {
		switch scan[i] {
		case '<', '(':
			depth++
		case '>', ')':
			depth--
		case ',':
			if depth == 0 {
				args = append(args, strings.TrimSpace(text[start:i]))
				start = i + 1
			}
		}
	}
	return append(args, strings.TrimSpace(text[start:len(text)-1]))
}

// identify gives a callable with a body its selector, participant and
// canonical ID.
func (a *seqAnalysis) identify(c *seqCallable) {
	params := make([]string, 0, len(c.params)+1)
	if c.receiver != "" {
		params = append(params, "this "+c.receiver)
	}
	c.keys = make([]string, 0, len(c.params)+1)
	c.bases = make([]string, 0, len(c.params)+1)
	if c.receiver != "" {
		// An extension receiver is part of the signature.
		c.keys = append(c.keys, a.paramKey(c, seqParam{typ: c.receiver}))
		c.bases = append(c.bases, paramBase(c.receiver))
	}
	for i := range c.params {
		c.params[i].aliasFn = a.functionType(c.file, c.owner, c.params[i].typ)
	}
	for _, p := range c.params {
		c.keys = append(c.keys, a.paramKey(c, p))
		c.bases = append(c.bases, paramBase(p.typ))
		text := p.typ
		if p.vararg {
			text += "..."
		}
		params = append(params, text)
	}
	c.selector = c.qualified + "(" + strings.Join(params, ",") + ")"
	switch {
	case c.outer != nil:
		c.participant = c.outer.participant
	case c.owner != nil:
		c.participant = c.owner.qualified
	case c.file.pkg != "":
		c.participant = c.file.pkg + " (top level)"
	default:
		c.participant = "(top level)"
	}
	if c.body == nil {
		return
	}
	c.id = c.file.root + "::" + c.selector
	a.ids[c.id]++
	if a.ids[c.id] > 1 {
		c.id += "@" + c.file.path + ":" + strconv.Itoa(int(c.node.StartByte()))
	}
}

// inheritDefaults marks the parameters whose default value an override
// inherits from a declaration it provably overrides; Kotlin forbids an
// override to restate them. Only applicability uses the flag.
func (a *seqAnalysis) inheritDefaults() {
	for _, c := range a.callables {
		if !c.override || c.owner == nil {
			continue
		}
		for _, k := range supertypes(c.owner)[1:] {
			decls := k.members[c.name]
			if c.receiver != "" {
				decls = k.memberExts[c.name]
			}
			for _, m := range decls {
				if len(m.params) != len(c.params) || !overridesSig(c, m) {
					continue
				}
				for i := range m.params {
					if m.params[i].hasDefault {
						c.params[i].hasDefault = true
					}
				}
			}
		}
	}
}

// functionType reports a type written in f that is a function type, also
// through typealiases.
func (a *seqAnalysis) functionType(f *seqFile, owner *seqClass, text string) bool {
	for depth := 0; depth < 8; depth++ {
		text = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text), "suspend "))
		if functionTypeText(text) {
			return true
		}
		if text == "" {
			return false
		}
		scope := f.scope
		if owner != nil {
			scope = owner.model
		}
		q, ok := a.index.Alias(scope, relations.Base(strings.TrimSpace(strings.TrimSuffix(text, "?"))), relations.Field)
		if !ok {
			return false
		}
		target, ok := a.aliases[q]
		if !ok {
			return false
		}
		f, owner, text = target.file, nil, target.text
	}
	return false
}

func (a *seqAnalysis) lowerAll() error {
	for i := 0; i < len(a.callables); i++ {
		c := a.callables[i]
		if c.body == nil || c.lowered {
			continue
		}
		if err := a.ctx.Err(); err != nil {
			return err
		}
		a.lowerCallable(c, nil)
	}
	return a.ctx.Err()
}

func isComment(n *sitter.Node) bool {
	return n.Kind() == "line_comment" || n.Kind() == "multiline_comment"
}

func firstNamed(n *sitter.Node) *sitter.Node {
	if n == nil {
		return nil
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		if child := n.NamedChild(i); !isComment(child) {
			return child
		}
	}
	return nil
}

func lastNamed(n *sitter.Node) *sitter.Node {
	if n == nil {
		return nil
	}
	for i := int(n.NamedChildCount()) - 1; i >= 0; i-- {
		if child := n.NamedChild(uint(i)); !isComment(child) {
			return child
		}
	}
	return nil
}
