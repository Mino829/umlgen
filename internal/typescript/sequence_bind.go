package typescript

import (
	"maps"
	"strings"
	"unicode"
)

// Dispatch kinds of a call event. Only dispatchDirect names one certain body;
// every other kind is shown unexpanded, with candidates where they are known.
const (
	dispatchDirect     = "direct"
	dispatchVirtual    = "virtual"
	dispatchInterface  = "interface"
	dispatchFunction   = "function-value"
	dispatchDynamic    = "dynamic"
	dispatchGenerator  = "generator"
	dispatchImport     = "dynamic-import"
	dispatchPromise    = "promise-callback"
	dispatchJSX        = "jsx-component"
	dispatchExternal   = "external"
	dispatchUnresolved = "unresolved"
)

// maxHierarchy bounds walks along base chains, which a cyclic extends
// declaration would otherwise make endless.
const maxHierarchy = 64

type memberKind int

const (
	methodMember memberKind = iota
	staticMember
	getMember
	setMember
)

// typeInfo is what the walker proves about an expression.
type typeInfo struct {
	// class is the instance class, or the constructor when static is set.
	class  *seqClass
	static bool
	// exact marks a runtime class that is proven: new C, a class name, or a
	// const or private readonly field initialized with new C.
	exact   bool
	promise bool
	// fn is the callable an expression denotes.
	fn *seqCallable
	// elem is the element type of an array.
	elem *typeInfo
	// ns is a module or namespace.
	ns *binding
	// text names an external or unresolved type; it is evidence only.
	text string
}

// callBinding is the resolution of one call.
type callBinding struct {
	target     *seqCallable
	decl       *seqCallable
	candidates []*seqCallable
	dispatch   string
	evidence   string
}

func unresolved(evidence string) callBinding {
	return callBinding{dispatch: dispatchUnresolved, evidence: evidence}
}

// ref binds a possibly dotted name written in a namespace scope of f.
func (a *seqAnalysis) ref(f *seqFile, scope []string, text string) binding {
	key := refKey{unit: f.unit, scope: strings.Join(scope, "."), text: text}
	if b, ok := a.refs[key]; ok {
		return b
	}
	b := a.linker.follow(a.linker.reference(f.unit, scope, text), 0)
	a.refs[key] = b
	return b
}

func (a *seqAnalysis) declOf(b binding) *seqDecl {
	if b.name == "" {
		return nil
	}
	return a.decls[declKey{path: b.path, name: b.name}]
}

// nsMember binds name inside a module or namespace binding.
func (a *seqAnalysis) nsMember(b binding, name string) binding {
	switch {
	case b.namespace != nil:
		return a.linker.exportsOf(b.namespace)[name]
	case b.scope != "":
		if unit := a.linker.files[b.path]; unit != nil {
			return a.linker.member(unit, b.scope, name)
		}
	case b.external != "":
		return binding{external: b.external, symbol: name}
	}
	return binding{}
}

// bindType is the value a bound name denotes.
func (a *seqAnalysis) bindType(b binding) typeInfo {
	if d := a.declOf(b); d != nil {
		switch {
		case d.class != nil && d.class.kind != "interface":
			return typeInfo{class: d.class, static: true, exact: true}
		case d.value != nil:
			return typeInfo{fn: d.value}
		}
		return typeInfo{}
	}
	switch {
	case b.namespace != nil || b.scope != "":
		return typeInfo{ns: &b}
	case b.external != "":
		return typeInfo{text: "external module " + b.external}
	}
	return typeInfo{}
}

func (a *seqAnalysis) classNamed(c *seqClass, text string) *seqClass {
	if d := a.declOf(a.ref(c.file, c.scope, text)); d != nil {
		return d.class
	}
	return nil
}

// resolveHierarchy binds the extends and implements clauses and indexes the
// direct subclasses and implementers of every class.
func (a *seqAnalysis) resolveHierarchy() {
	a.derived = map[*seqClass][]*seqClass{}
	for _, c := range a.classes {
		if c.kind == "interface" {
			for _, name := range c.parents {
				if p := a.classNamed(c, name); p != nil && p != c {
					c.ifaces = append(c.ifaces, p)
				} else {
					c.openBase = true
				}
			}
			continue
		}
		switch {
		case c.exprBase:
			c.openBase = true
		case c.extends != "":
			if p := a.classNamed(c, c.extends); p != nil && p != c && p.kind != "interface" {
				c.base = p
			} else {
				c.openBase = true
			}
		}
		for _, name := range c.parents {
			if p := a.classNamed(c, name); p != nil && p != c {
				c.ifaces = append(c.ifaces, p)
			}
		}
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

func (c *seqClass) table(k memberKind) map[string]*seqCallable {
	switch k {
	case staticMember:
		return c.statics
	case getMember:
		return c.getters
	case setMember:
		return c.setters
	}
	return c.methods
}

// lookup finds the declaration of a member along the base chain of c. open
// reports that the search left the selected declarations without finding it.
func (a *seqAnalysis) lookup(c *seqClass, k memberKind, name string) (*seqCallable, bool) {
	if c != nil && c.kind == "interface" {
		return a.lookupInterface(c, k, name, map[*seqClass]bool{})
	}
	open := false
	for depth := 0; c != nil; c, depth = c.base, depth+1 {
		if depth > maxHierarchy {
			return nil, true
		}
		if m := c.table(k)[name]; m != nil {
			return m, false
		}
		open = open || c.openBase
	}
	return nil, open
}

func (a *seqAnalysis) lookupInterface(c *seqClass, k memberKind, name string, seen map[*seqClass]bool) (*seqCallable, bool) {
	if seen[c] || a.ctx.Err() != nil {
		return nil, false
	}
	seen[c] = true
	if m := c.table(k)[name]; m != nil {
		return m, false
	}
	open := c.openBase
	for _, parent := range c.ifaces {
		m, o := a.lookupInterface(parent, k, name, seen)
		if m != nil {
			return m, false
		}
		open = open || o
	}
	return nil, open
}

// lookupField finds a property declaration along the base chain of c.
func (a *seqAnalysis) lookupField(c *seqClass, name string, static bool) (*seqField, *seqClass) {
	for depth := 0; c != nil && depth <= maxHierarchy; c, depth = c.base, depth+1 {
		if field := c.fields[name]; field != nil && field.static == static {
			return field, c
		}
	}
	return nil, nil
}

// findCtor finds the nearest explicit constructor along the base chain of c.
// open reports a chain that leaves the selected declarations before one.
func (a *seqAnalysis) findCtor(c *seqClass) (ctor *seqCallable, open bool) {
	for depth := 0; c != nil; c, depth = c.base, depth+1 {
		if depth > maxHierarchy {
			return nil, true
		}
		if c.ctor != nil {
			return c.ctor, false
		}
		if c.openBase {
			return nil, true
		}
	}
	return nil, false
}

func (a *seqAnalysis) descendants(c *seqClass) []*seqClass {
	if result, ok := a.desc[c]; ok {
		return result
	}
	var result []*seqClass
	seen := map[*seqClass]bool{c: true}
	var walk func(*seqClass)
	walk = func(x *seqClass) {
		for _, d := range a.derived[x] {
			if !seen[d] {
				seen[d] = true
				result = append(result, d)
				walk(d)
			}
		}
	}
	walk(c)
	a.desc[c] = result
	return result
}

// overrides lists the selected bodies of a member in the subclasses and
// implementers of c.
func (a *seqAnalysis) overrides(c *seqClass, k memberKind, name string) []*seqCallable {
	key := candKey{class: c, kind: k, name: name}
	if result, ok := a.cands[key]; ok {
		return result
	}
	var result []*seqCallable
	for _, d := range a.descendants(c) {
		if d.kind == "interface" {
			continue
		}
		if m := d.table(k)[name]; m != nil && m.body != nil {
			result = append(result, m)
		}
	}
	a.cands[key] = result
	return result
}

// bindMember binds a method or accessor of a receiver's class. A direct
// binding needs one certain body; the rest lists candidates.
func (a *seqAnalysis) bindMember(recv typeInfo, k memberKind, name string) (callBinding, bool) {
	c := recv.class
	m, _ := a.lookup(c, k, name)
	if m == nil {
		return callBinding{}, false
	}
	b := callBinding{decl: m}
	switch {
	case m.generator:
		b.dispatch, b.candidates = dispatchGenerator, []*seqCallable{m}
		b.evidence = "generator: calling it creates an iterator and does not run the body"
	case c.kind == "interface":
		b.dispatch, b.candidates = dispatchInterface, a.overrides(c, k, name)
		b.evidence = "interface member: the implementing class is not proven"
	case m.body == nil:
		b.dispatch, b.candidates = dispatchVirtual, a.overrides(c, k, name)
		b.evidence = "abstract member: a subclass supplies the body"
	case m.private:
		b.dispatch, b.target = dispatchDirect, m
		b.evidence = "private member: no subclass replaces it"
	case recv.exact:
		b.dispatch, b.target = dispatchDirect, m
		b.evidence = "exact receiver: its class is proven by new or a class name"
	default:
		b.dispatch, b.candidates = dispatchVirtual, append([]*seqCallable{m}, a.overrides(c, k, name)...)
		b.evidence = "overridable member: a subclass may replace it"
	}
	return b, true
}

// classifyValue binds a call of a function value declared in the sources.
func classifyValue(v *seqCallable) callBinding {
	switch {
	case v.generator:
		return callBinding{dispatch: dispatchGenerator, decl: v, candidates: []*seqCallable{v}, evidence: "generator: calling it creates an iterator and does not run the body"}
	case v.body == nil:
		return unresolved("the function has no body in the selected sources")
	case v.valueKind == "let" || v.valueKind == "var":
		return callBinding{dispatch: dispatchFunction, decl: v, candidates: []*seqCallable{v}, evidence: "mutable binding: the variable may hold another function"}
	}
	return callBinding{dispatch: dispatchDirect, target: v, decl: v, evidence: "function declared in the selected sources"}
}

// returnType is the declared result type of a callable.
func (a *seqAnalysis) returnType(c *seqCallable) typeInfo {
	if c.generator {
		return typeInfo{}
	}
	var t typeInfo
	if c.returns != "" {
		tparams := map[string]bool{}
		if c.owner != nil {
			maps.Copy(tparams, c.owner.tparams)
		}
		maps.Copy(tparams, c.tparams)
		t = a.parseType(c.file, c.scope, tparams, c.returns)
	}
	if c.async {
		t.promise = true
	}
	return t
}

// splitTop splits text at sep outside brackets.
func splitTop(text string, sep byte) []string {
	var parts []string
	depth, start := 0, 0
	for i := 0; i < len(text); i++ {
		switch ch := text[i]; {
		case ch == '<' || ch == '(' || ch == '[' || ch == '{':
			depth++
		case ch == '>' && i > 0 && text[i-1] == '=':
		case ch == '>' || ch == ')' || ch == ']' || ch == '}':
			depth--
		case ch == sep && depth == 0:
			parts = append(parts, strings.TrimSpace(text[start:i]))
			start = i + 1
		}
	}
	return append(parts, strings.TrimSpace(text[start:]))
}

func dottedName(text string) bool {
	if text == "" {
		return false
	}
	for i, r := range text {
		if !(unicode.IsLetter(r) || r == '_' || r == '$' || r == '.' || (i > 0 && unicode.IsDigit(r))) {
			return false
		}
	}
	return true
}

// parseType reads a type annotation written in scope of f. Only a named class
// or interface, an array of one, or a Promise of one is understood; unions
// are read only to drop null and undefined.
func (a *seqAnalysis) parseType(f *seqFile, scope []string, tparams map[string]bool, text string) typeInfo {
	text = strings.TrimPrefix(strings.TrimSpace(text), "readonly ")
	if strings.Contains(text, "|") {
		var kept []string
		for _, part := range splitTop(text, '|') {
			switch part {
			case "", "null", "undefined", "void", "never":
			default:
				kept = append(kept, part)
			}
		}
		if len(kept) != 1 {
			return typeInfo{}
		}
		text = kept[0]
	}
	if strings.HasSuffix(text, "[]") {
		elem := a.parseType(f, scope, tparams, strings.TrimSuffix(text, "[]"))
		return typeInfo{elem: &elem}
	}
	head, args := text, ""
	if i := strings.IndexByte(text, '<'); i >= 0 {
		if !strings.HasSuffix(text, ">") {
			return typeInfo{}
		}
		head, args = text[:i], text[i+1:len(text)-1]
	}
	if !dottedName(head) {
		return typeInfo{}
	}
	switch head {
	case "Array", "ReadonlyArray":
		elem := a.parseType(f, scope, tparams, args)
		return typeInfo{elem: &elem}
	case "Promise", "PromiseLike":
		inner := a.parseType(f, scope, tparams, args)
		inner.promise = true
		return inner
	}
	if root, _, _ := strings.Cut(head, "."); tparams[root] {
		return typeInfo{}
	}
	b := a.ref(f, scope, head)
	if d := a.declOf(b); d != nil && d.class != nil {
		return typeInfo{class: d.class}
	}
	if b.external != "" {
		return typeInfo{text: "external type " + head + " from " + b.external}
	}
	return typeInfo{}
}
