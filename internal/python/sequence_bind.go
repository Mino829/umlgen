package python

import (
	"slices"
	"strconv"
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"
)

const (
	dispatchDirect      = "direct"
	dispatchVirtual     = "virtual"
	dispatchInterface   = "interface"
	dispatchGenerator   = "generator"
	dispatchDynamic     = "dynamic"
	dispatchImport      = "dynamic-import"
	dispatchExternal    = "external"
	dispatchUnresolved  = "unresolved"
	maxResolveDepth     = 24
	descendantsPerClass = 256
)

type valKind uint8

const (
	vUnknown valKind = iota
	vModule
	vClass
	vInstance
	vFunc
	vExternal
	vBuiltin
	vSuper
)

// value is what the analysis knows about an expression. Declared types and
// inferred values stay apart: exact marks a proved runtime class (or the
// class object itself), anything else is a nominal upper bound. blockers keep
// a plausible declaration from being proved; why explains an unknown value.
type value struct {
	kind  valKind
	mod   *pyModule
	class *pyClass
	fn    *pyFunc
	exact bool
	name  string
	// root is the import root of a namespace package (a vModule without
	// mod, named name).
	root     string
	why      *blocker
	blockers []blocker
	cands    []*pyFunc
	// proof is the evidence of an exact value or a proved function.
	proof string
}

func unknownValue(why blocker, cands ...*pyFunc) value {
	return value{kind: vUnknown, why: &why, cands: cands}
}

func unknown(kind blockKind, detail string, cands ...*pyFunc) value {
	return unknownValue(blocker{kind, detail}, cands...)
}

// withBlocker keeps the declaration of v as a candidate that cannot be proved.
// An external name loses its provenance: a blocked binding cannot stand for
// the unmodified library object.
func withBlocker(v value, b blocker) value {
	switch v.kind {
	case vUnknown, vBuiltin:
		return v
	case vExternal:
		return unknownValue(b)
	}
	v.blockers = append(slices.Clip(v.blockers), b)
	return v
}

func sameValue(x, y value) bool {
	return x.kind == y.kind && x.kind != vUnknown && x.mod == y.mod && x.class == y.class && x.fn == y.fn && x.exact == y.exact &&
		x.name == y.name && x.root == y.root && len(x.blockers) == 0 && len(y.blockers) == 0
}

func scopeName(s *pyScope) string {
	switch s.kind {
	case scopeClass:
		return "class " + s.class.local
	case scopeFunction:
		return "function " + s.fn.local
	case scopeComprehension:
		return "a comprehension"
	}
	return "module " + s.mod.name
}

// lookup resolves a name read from scope sc outward, without flow facts:
// every binding site of the name in the scope that holds it counts.
// annotation admits bindings under `if TYPE_CHECKING:`.
func (a *seqAnalysis) lookup(sc *pyScope, name string, annotation bool, depth int) value {
	if depth > maxResolveDepth {
		return unknown(blockImportCycle, "resolving "+name+" exceeds the alias and import depth limit (cyclic or too long)")
	}
	for s := sc; s != nil; s = lexicalParent(s.parent) {
		if s.kind == scopeModule || s.globals[name] {
			return a.global(s.mod, name, annotation, depth)
		}
		key := name
		if s.kind == scopeClass {
			key = mangle(s.class, name)
		}
		bs, ok := s.names[key]
		if !ok {
			continue
		}
		switch {
		case s.kind == scopeComprehension:
			return unknown(blockLocal, "comprehension variable "+name)
		case s.rebound[name]:
			return unknown(blockRebound, name+" is rebound by a nested function through nonlocal")
		}
		return a.fromBindings(s, name, bs, annotation, depth)
	}
	return unknown(blockUndefined, name+" is not defined")
}

// global resolves a module-level name read inside module m, falling back to
// the builtins. A write through the module object elsewhere (a monkey patch
// such as `a.f = g`) rebinds the global that m's own code reads, too.
func (a *seqAnalysis) global(m *pyModule, name string, annotation bool, depth int) value {
	v, found := a.moduleAttr(m, name, annotation, depth)
	if found {
		if why := a.patched(name, nil); why != nil {
			v = withBlocker(v, *why)
		}
		return v
	}
	if builtinNames[name] {
		return value{kind: vBuiltin, name: name}
	}
	return unknown(blockUndefined, name+" is not defined in module "+m.name)
}

// moduleAttr resolves a module attribute; found is false when no binding of
// the name is selected.
func (a *seqAnalysis) moduleAttr(m *pyModule, name string, annotation bool, depth int) (value, bool) {
	if m.dynamic != "" {
		return unknown(blockDynamicNamespace, m.dynamic), true
	}
	bs := m.scope.names[name]
	if m.wildcard != "" {
		var cands []*pyFunc
		for _, b := range bs {
			if b.fn != nil {
				cands = append(cands, b.fn)
			}
		}
		return unknown(blockWildcard, "from "+m.wildcard+" import * in module "+m.name+" may bind "+name, cands...), true
	}
	if len(bs) == 0 {
		return value{}, false
	}
	return a.fromBindings(m.scope, name, bs, annotation, depth), true
}

// fromBindings proves the value of a name with the given binding sites: one
// unconditional site (or @overload stubs followed by one implementation).
func (a *seqAnalysis) fromBindings(s *pyScope, name string, bs []*pyBinding, annotation bool, depth int) value {
	if !annotation {
		runtime := bs[:0:0]
		for _, b := range bs {
			if !a.typeOnly(b, depth) {
				runtime = append(runtime, b)
			}
		}
		if len(runtime) == 0 {
			return unknown(blockTypeOnly, name+" is imported or defined only under TYPE_CHECKING in "+scopeName(s))
		}
		bs = runtime
	}
	var defs []*pyFunc
	for _, b := range bs {
		if b.fn != nil {
			defs = append(defs, b.fn)
		}
	}
	bs = sameImports(bs)
	if len(bs) > 1 {
		if impl := a.overloadImplementation(bs); impl != nil {
			return value{kind: vFunc, fn: impl, proof: "the implementation after @overload stubs in " + scopeName(s)}
		}
		return unknown(blockRebound, name+" is bound "+strconv.Itoa(len(bs))+" times in "+scopeName(s), defs...)
	}
	b := bs[0]
	var v value
	switch b.kind {
	case bindDef:
		v = value{kind: vFunc, fn: b.fn, proof: "the only definition of " + name + " in " + scopeName(s)}
	case bindClass:
		v = value{kind: vClass, class: b.class, exact: true, proof: "class statement in " + scopeName(s)}
		if why := a.classDecorator(b.class); why != nil {
			v = withBlocker(v, *why)
		}
	case bindImport:
		v = a.importModule(s.mod, b)
	case bindFrom:
		v = a.fromImport(s.mod, b, annotation, depth)
	case bindAssign:
		v = a.aliasValue(s, name, b, annotation, depth)
	case bindTypeAlias:
		if !annotation {
			return unknown(blockTypeAlias, "type alias "+name+" names an annotation, not a runtime class")
		}
		v = a.annotationValue(s, b.value, depth+1)
	case bindParam:
		return unknown(blockCapture, "parameter "+name+" of enclosing "+scopeName(s))
	default:
		return unknown(blockCapture, name+" is assigned in "+scopeName(s)+" without a proved value", defs...)
	}
	if b.conditional && !(annotation && a.typeOnly(b, depth)) {
		if v.kind == vUnknown {
			return v
		}
		return withBlocker(v, blocker{blockConditional, name + " is defined in a branch, loop, try or match block of " + scopeName(s)})
	}
	return v
}

// sameImports collapses import statements that all bind the name to one
// module (`import a.b` and `import a.c` both bind a): they are one binding,
// unconditional when any of them is.
func sameImports(bs []*pyBinding) []*pyBinding {
	if len(bs) < 2 {
		return bs
	}
	for _, b := range bs {
		if b.kind != bindImport || b.module != bs[0].module {
			return bs
		}
	}
	for _, b := range bs {
		if !b.conditional {
			return []*pyBinding{b}
		}
	}
	return bs[:1]
}

// typeOnly reports a binding under `if TYPE_CHECKING:` whose guard is proved
// to be typing.TYPE_CHECKING, which is false at run time. Any other guard of
// that spelling (a local TYPE_CHECKING = True) is an ordinary condition.
func (a *seqAnalysis) typeOnly(b *pyBinding, depth int) bool {
	if b.guard == nil {
		return false
	}
	v := a.staticValue(b.guardScope, b.guard, false, depth+1)
	return v.kind == vExternal && (v.name == "typing.TYPE_CHECKING" || v.name == "typing_extensions.TYPE_CHECKING")
}

// overloadImplementation returns the last definition when every earlier
// binding is a proved @typing.overload stub.
func (a *seqAnalysis) overloadImplementation(bs []*pyBinding) *pyFunc {
	last := bs[len(bs)-1]
	if last.kind != bindDef || last.conditional || a.hasDecorator(last.fn, decOverload) {
		return nil
	}
	for _, b := range bs[:len(bs)-1] {
		if b.kind != bindDef || b.conditional || !a.hasDecorator(b.fn, decOverload) {
			return nil
		}
	}
	return last.fn
}

// aliasValue proves a single-assignment name: a simple alias of a static name,
// a TypeVar, or (in a module) an instance constructed from a selected class.
func (a *seqAnalysis) aliasValue(s *pyScope, name string, b *pyBinding, annotation bool, depth int) value {
	rhs := b.value
	switch rhs.Kind() {
	case "identifier", "attribute":
		if s.kind != scopeModule {
			break
		}
		v := a.staticValue(s, rhs, annotation, depth+1)
		if why := a.patched(name, nil); why != nil && v.kind != vUnknown {
			v = withBlocker(v, *why)
		}
		return v
	case "call":
		callee := a.staticValue(s, rhs.ChildByFieldName("function"), true, depth+1)
		if callee.kind == vExternal && (callee.name == "typing.TypeVar" || callee.name == "typing_extensions.TypeVar" || callee.name == "typing.ParamSpec") {
			return unknown(blockTypeVar, name+" is a type variable")
		}
		if callee.kind == vExternal && (callee.name == "typing.NewType" || callee.name == "typing_extensions.NewType") {
			return unknown(blockExternalType, name+" is a NewType")
		}
	}
	return unknown(blockCapture, name+" is assigned in "+scopeName(s)+" without a proved value")
}

func (a *seqAnalysis) importModule(m *pyModule, b *pyBinding) value {
	if v, ok := a.packageValue(m.root, b.module, "import "+b.module); ok {
		return v
	}
	return value{kind: vExternal, name: b.module}
}

// packageValue is the selected module or package name in root: a module
// file, or a namespace package (a directory without __init__.py) that holds
// selected modules. ok is false when nothing of that name is selected.
func (a *seqAnalysis) packageValue(root, name, proof string) (value, bool) {
	mod, why := a.findModule(root, name)
	switch {
	case why != nil:
		return unknownValue(*why), true
	case mod != nil:
		return value{kind: vModule, mod: mod, proof: proof}, true
	case a.packages[root+"\x00"+name]:
		return value{kind: vModule, root: root, name: name, proof: proof + " (namespace package)"}, true
	}
	return value{}, false
}

func (a *seqAnalysis) fromImport(m *pyModule, b *pyBinding, annotation bool, depth int) value {
	target, ok := absoluteImport(b.module, m.name, m.isPackage)
	if !ok {
		return unknown(blockImport, "relative import "+b.module+" leaves the top-level package of "+m.name)
	}
	mod, why := a.findModule(m.root, target)
	switch {
	case why != nil:
		return unknownValue(*why)
	case mod == nil && a.packages[m.root+"\x00"+target]:
		// A namespace package has no attributes of its own: the name is a
		// submodule or subpackage.
		v, ok := a.packageValue(m.root, target+"."+b.name, "from "+target+" import "+b.name)
		if !ok {
			return unknown(blockImport, "namespace package "+target+" has no selected submodule "+b.name)
		}
		if why := a.patched(b.name, nil); why != nil {
			v = withBlocker(v, *why)
		}
		return v
	case mod == nil:
		// A write of the attribute (say `typing.final = wrap`) may replace
		// the library object before this import reads it.
		if why := a.patched(b.name, nil); why != nil {
			return unknownValue(*why)
		}
		return value{kind: vExternal, name: target + "." + b.name}
	case depth > maxResolveDepth:
		return unknown(blockImportCycle, "import of "+b.name+" from "+target+" is cyclic or too long")
	}
	if v, found := a.moduleAttr(mod, b.name, annotation, depth+1); found {
		if v.proof != "" {
			v.proof += ", imported from " + target
		}
		if why := a.patched(b.name, nil); why != nil {
			v = withBlocker(v, *why)
		}
		return v
	}
	if v, ok := a.packageValue(m.root, target+"."+b.name, "from "+target+" import "+b.name); ok {
		if why := a.patched(b.name, nil); why != nil {
			v = withBlocker(v, *why)
		}
		return v
	}
	return unknown(blockImport, "module "+target+" has no selected binding of "+b.name)
}

// staticValue evaluates a name, attribute chain or subscripted name without
// flow facts, as decorators, bases and annotations are.
func (a *seqAnalysis) staticValue(sc *pyScope, n *sitter.Node, annotation bool, depth int) value {
	if n == nil {
		return unknown(blockExpression, "missing expression")
	}
	if depth > maxResolveDepth {
		return unknown(blockImportCycle, "static name resolution exceeds the depth limit (cyclic or too long)")
	}
	m := sc.mod
	switch n.Kind() {
	case "identifier", "keyword_identifier":
		return a.lookup(sc, m.text(n), annotation, depth+1)
	case "attribute":
		object := a.staticValue(sc, n.ChildByFieldName("object"), annotation, depth+1)
		return a.attrOf(m, object, m.text(n.ChildByFieldName("attribute")), annotation, depth+1)
	case "subscript":
		// At run time a subscription calls __class_getitem__ or a
		// metaclass __getitem__, which may return anything; resolveBases
		// proves the ordinary case for a written base.
		if !annotation {
			return unknown(blockExpression, "subscription "+labelText(m.text(n))+" is not proved at run time")
		}
		return a.staticValue(sc, n.ChildByFieldName("value"), annotation, depth+1)
	case "type", "parenthesized_expression", "generic_type":
		return a.staticValue(sc, firstNamedNode(n), annotation, depth+1)
	case "member_type":
		object := a.staticValue(sc, firstNamedNode(n), annotation, depth+1)
		return a.attrOf(m, object, m.text(lastNamedNode(n)), annotation, depth+1)
	case "union_type":
		return unknown(blockNullable, "annotation "+labelText(m.text(n))+" is a union")
	case "string":
		if text, ok := stringLiteral(m, n); ok && annotation {
			return a.staticText(sc, text, depth+1)
		}
	}
	return unknown(blockExpression, "expression "+labelText(m.text(n))+" is not a static name")
}

// staticText resolves a dotted name written in a string annotation.
func (a *seqAnalysis) staticText(sc *pyScope, text string, depth int) value {
	text = strings.TrimSpace(text)
	if base, _, ok := strings.Cut(text, "["); ok {
		text = base
	}
	if !forwardReference(text) || strings.ContainsAny(text, " |,") {
		return unknown(blockNullable, "annotation \""+text+"\" is not a single class name")
	}
	parts := strings.Split(text, ".")
	v := a.lookup(sc, parts[0], true, depth+1)
	for _, part := range parts[1:] {
		v = a.attrOf(sc.mod, v, part, true, depth+1)
	}
	return v
}

// attrOf resolves a static attribute of a module, class or external name.
// from is the module whose code reads it.
func (a *seqAnalysis) attrOf(from *pyModule, v value, attr string, annotation bool, depth int) value {
	switch v.kind {
	case vModule:
		root, pkg := v.root, v.name
		var r value
		found := false
		if v.mod != nil {
			root, pkg = v.mod.root, v.mod.name
			r, found = a.moduleAttr(v.mod, attr, annotation, depth+1)
		}
		if !found {
			// A submodule is an attribute of its package once some
			// unconditional module-level import of the reading module loads it.
			name := pkg + "." + attr
			sub, ok := a.packageValue(root, name, "import "+name)
			switch {
			case ok && sub.kind == vUnknown:
				return sub
			case !ok || !importsModule(from, name):
				return unknown(blockImport, "module "+pkg+" has no selected binding of "+attr)
			}
			r = sub
		}
		if why := a.patched(attr, nil); why != nil {
			r = withBlocker(r, *why)
		}
		for _, why := range v.blockers {
			r = withBlocker(r, why)
		}
		return r
	case vExternal:
		// An observed write of the attribute (say `asyncio.create_task =
		// f`) means the name no longer proves the library object.
		if why := a.patched(attr, nil); why != nil {
			return unknownValue(*why)
		}
		return value{kind: vExternal, name: v.name + "." + attr}
	case vClass:
		m, found, why := a.lookupMember(v.class, attr)
		switch {
		case why != nil:
			return unknownValue(*why)
		case !found:
			return unknown(blockImport, "class "+v.class.local+" has no selected member "+attr)
		case m.kind == memClass:
			r := value{kind: vClass, class: m.class, exact: v.exact, blockers: append(slices.Clip(v.blockers), m.blockers...), proof: "nested class " + m.class.local}
			for _, why := range a.classAttrBlockers(v.class, attr) {
				r = withBlocker(r, why)
			}
			if why := a.classDecorator(m.class); why != nil {
				r = withBlocker(r, *why)
			}
			return r
		}
		return unknown(blockExpression, "member "+attr+" of class "+v.class.local+" is not a class")
	case vUnknown:
		return v
	}
	return unknown(blockExpression, "attribute "+attr+" of a non-module value")
}

// importsModule reports whether module m names the dotted module in an
// unconditional module-level `import` statement, which makes it an attribute
// of its package whenever m's code runs.
func importsModule(m *pyModule, name string) bool {
	if m == nil {
		return false
	}
	for imported := range m.imported {
		if imported == name || strings.HasPrefix(imported, name+".") {
			return true
		}
	}
	return false
}

// annotationValue is the static contract of an annotation: an instance whose
// class is the annotated class or a subclass, exact only for a typing.final
// class. Any, missing annotations, unions, optionals and type variables are
// unknown.
func (a *seqAnalysis) annotationValue(sc *pyScope, n *sitter.Node, depth int) value {
	if n == nil {
		return unknown(blockNoAnnotation, "no annotation")
	}
	m := sc.mod
	expr := n
	if expr.Kind() == "type" {
		expr = firstNamedNode(expr)
	}
	if expr == nil {
		return unknown(blockNoAnnotation, "empty annotation")
	}
	text := compactText(expr, m.src)
	switch expr.Kind() {
	case "binary_operator", "none", "union_type":
		return unknown(blockNullable, "annotation "+labelText(text)+" is a union or None")
	case "string":
		content, ok := stringLiteral(m, expr)
		if !ok {
			return unknown(blockExpression, "annotation "+labelText(text)+" is not a literal string")
		}
		content = strings.TrimSpace(content)
		if strings.Contains(content, "|") || strings.HasPrefix(content, "Optional[") || strings.HasPrefix(content, "Union[") ||
			strings.HasPrefix(content, "typing.Optional[") || strings.HasPrefix(content, "typing.Union[") {
			return unknown(blockNullable, "annotation \""+content+"\" is a union or optional")
		}
		return a.typeOf(a.staticText(sc, content, depth+1), content, false)
	case "subscript", "generic_type":
		baseNode := expr.ChildByFieldName("value")
		if expr.Kind() == "generic_type" {
			baseNode = firstNamedNode(expr)
		}
		base := a.staticValue(sc, baseNode, true, depth+1)
		if base.kind == vExternal {
			switch strings.TrimPrefix(strings.TrimPrefix(base.name, "typing."), "typing_extensions.") {
			case "Optional", "Union":
				return unknown(blockNullable, "annotation "+labelText(text)+" is a union or optional")
			}
		}
		return a.typeOf(base, text, true)
	}
	return a.typeOf(a.staticValue(sc, expr, true, depth+1), text, false)
}

// typeOf turns the resolved name of an annotation into an instance contract.
func (a *seqAnalysis) typeOf(v value, text string, generic bool) value {
	switch v.kind {
	case vClass:
		if len(v.blockers) > 0 {
			return unknownValue(v.blockers[0])
		}
		r := a.instanceOf(v.class)
		if generic && !r.exact {
			r.why = &blocker{blockNominal, "generic annotation " + labelText(text) + " is a nominal upper bound"}
		}
		return r
	case vExternal:
		switch strings.TrimPrefix(strings.TrimPrefix(v.name, "typing."), "typing_extensions.") {
		case "Any":
			return unknown(blockAny, "annotation "+labelText(text)+" is Any")
		}
		return unknown(blockExternalType, "annotation "+labelText(text)+" names "+v.name+", not a selected class")
	case vBuiltin:
		return unknown(blockExternalType, "annotation "+labelText(text)+" is a builtin type")
	case vUnknown:
		return v
	}
	return unknown(blockExternalType, "annotation "+labelText(text)+" is not a selected class")
}

// instanceOf is an instance whose class is c or a subclass: exact only for a
// verified typing.final class.
func (a *seqAnalysis) instanceOf(c *pyClass) value {
	if a.isFinal(c) {
		return value{kind: vInstance, class: c, exact: true, proof: " (typing.final class)"}
	}
	return value{kind: vInstance, class: c, why: &blocker{blockNominal, "annotated or self receiver " + c.local + " admits subclasses"}}
}

// ---- decorators ----

type decKind uint8

const (
	decArbitrary decKind = iota
	decStatic
	decClassMethod
	decProperty
	decAccessor
	decFinal
	decOverride
	decOverload
	decAbstract
	decDataclass
)

type decor struct {
	kind decKind
	text string
}

// decorScope is the scope a callable's decorators are evaluated in.
func decorScope(f *pyFunc) *pyScope {
	if f.owner != nil {
		return f.owner.scope
	}
	return f.scope.parent
}

// decorators classifies the decorators of f by proving their names: the
// builtins staticmethod, classmethod and property, the accessor decorators
// of a property of the same name, and typing/abc markers. Anything else may
// replace the function.
func (a *seqAnalysis) decorators(f *pyFunc) []decor {
	return a.classify(f.m, decorScope(f), f.name, f.decorators)
}

func (a *seqAnalysis) classify(m *pyModule, sc *pyScope, name string, decorators []*sitter.Node) []decor {
	if len(decorators) == 0 {
		return nil
	}
	out := make([]decor, 0, len(decorators))
	// A decorator name that resolves back to its own definition (a nested
	// class named like the module function decorating it) is not proved;
	// the guard is shared by every resolution path that reaches classify.
	key := decorators[0].Id()
	if a.classifying[key] {
		for _, d := range decorators {
			out = append(out, decor{decArbitrary, compactText(firstNamedNode(d), m.src)})
		}
		return out
	}
	a.classifying[key] = true
	defer delete(a.classifying, key)
	for _, d := range decorators {
		expr := firstNamedNode(d)
		text := compactText(expr, m.src)
		k := decArbitrary
		if expr != nil && expr.Kind() == "attribute" {
			object := expr.ChildByFieldName("object")
			switch m.text(expr.ChildByFieldName("attribute")) {
			case "setter", "getter", "deleter":
				if object != nil && object.Kind() == "identifier" && m.text(object) == name {
					out = append(out, decor{decAccessor, text})
					continue
				}
			}
		}
		target := expr
		if target != nil && target.Kind() == "call" {
			target = target.ChildByFieldName("function")
		}
		v := a.staticValueAt(sc, target, d.StartByte())
		switch {
		case len(v.blockers) > 0:
		case v.kind == vBuiltin && expr.Kind() != "call":
			switch v.name {
			case "staticmethod":
				k = decStatic
			case "classmethod":
				k = decClassMethod
			case "property":
				k = decProperty
			}
		case v.kind == vExternal:
			switch strings.TrimPrefix(strings.TrimPrefix(v.name, "typing."), "typing_extensions.") {
			case "final":
				k = decFinal
			case "override":
				k = decOverride
			case "overload":
				k = decOverload
			}
			switch v.name {
			case "abc.abstractmethod":
				k = decAbstract
			case "dataclasses.dataclass":
				k = decDataclass
			}
			if expr.Kind() == "call" && k != decDataclass {
				k = decArbitrary
			}
		}
		out = append(out, decor{k, text})
	}
	return out
}

// staticValueAt evaluates a decorator expression as Python does where the
// decorator runs: in a class body only the class bindings written before pos
// exist yet, so a later binding cannot change what the decorator names, and
// without an earlier one the name comes from the enclosing scope.
func (a *seqAnalysis) staticValueAt(sc *pyScope, n *sitter.Node, pos uint) value {
	if n == nil || sc.kind != scopeClass {
		return a.staticValue(sc, n, false, 0)
	}
	switch n.Kind() {
	case "identifier", "keyword_identifier":
		name := sc.mod.text(n)
		if sc.globals[name] {
			return a.global(sc.mod, name, false, 1)
		}
		var before []*pyBinding
		for _, b := range sc.names[mangle(sc.class, name)] {
			if b.node != nil && b.node.StartByte() < pos {
				before = append(before, b)
			}
		}
		if len(before) == 0 {
			return a.lookup(sc.parent, name, false, 1)
		}
		return a.fromBindings(sc, name, before, false, 1)
	case "attribute":
		object := a.staticValueAt(sc, n.ChildByFieldName("object"), pos)
		return a.attrOf(sc.mod, object, sc.mod.text(n.ChildByFieldName("attribute")), false, 1)
	}
	return a.staticValue(sc, n, false, 0)
}

func (a *seqAnalysis) hasDecorator(f *pyFunc, kind decKind) bool {
	return slices.ContainsFunc(a.decorators(f), func(d decor) bool { return d.kind == kind })
}

// functionBlocker is the reason a module or nested function's decorators may
// replace it.
func (a *seqAnalysis) functionBlocker(f *pyFunc) *blocker {
	for _, d := range a.decorators(f) {
		switch d.kind {
		case decFinal, decOverride:
		case decOverload:
			return &blocker{blockOverload, "@overload stub " + f.local + " without a proved implementation"}
		default:
			return &blocker{blockDecorator, "decorator @" + d.text + " may replace " + f.local}
		}
	}
	return nil
}

// classDecorator is the reason a class decorator may replace the class.
func (a *seqAnalysis) classDecorator(c *pyClass) *blocker {
	for _, d := range a.classify(c.m, c.scope.parent, c.name, c.decorators) {
		if d.kind != decFinal && d.kind != decDataclass {
			return &blocker{blockDecorator, "class decorator @" + d.text + " may replace " + c.local}
		}
	}
	return nil
}

func (a *seqAnalysis) isDataclass(c *pyClass) bool {
	return slices.ContainsFunc(a.classify(c.m, c.scope.parent, c.name, c.decorators), func(d decor) bool { return d.kind == decDataclass })
}

// isFinal reports a verified typing.final class: the decorator is proved and
// no selected class visibly subclasses it.
func (a *seqAnalysis) isFinal(c *pyClass) bool {
	if !c.finalResolved {
		c.finalResolved = true
		c.finalState = slices.ContainsFunc(a.classify(c.m, c.scope.parent, c.name, c.decorators), func(d decor) bool { return d.kind == decFinal })
	}
	return c.finalState && len(c.subs) == 0
}

// finalMethod reports a typing.final method that the effective MRO lookup of
// every selected subclass of its owner still reaches: an override declared
// on the subclass or inherited from an earlier base (a mixin) breaks the
// contract, and so does an unproved MRO.
func (a *seqAnalysis) finalMethod(m member, name string) bool {
	if !m.final {
		return false
	}
	descendants := a.descendantsOf(m.owner)
	if len(descendants) >= descendantsPerClass {
		return false
	}
	for _, d := range descendants {
		if dm, found, why := a.lookupMember(d, name); why != nil || !found || dm.owner != m.owner {
			return false
		}
	}
	return true
}

// ---- classes ----

// resolveBases resolves the written bases of c in the scope of the class
// statement, once: the MRO of c is computed only after its base edges, which
// a lookup through another class (class Ref(Outer.Nested)) may need first.
// Bases outside the selected sources leave the MRO unproven, except object,
// typing.Generic, typing.Protocol and abc.ABC. It reports false while the
// bases of c are being resolved, a cycle through c's own lookup.
func (a *seqAnalysis) resolveBases(c *pyClass) bool {
	switch c.basesState {
	case 1:
		return false
	case 2:
		return true
	}
	c.basesState = 1
	defer func() { c.basesState = 2 }()
	m := c.m
	for _, base := range c.bases {
		// A subscripted base, parenthesized or not, names its class only
		// when computeMRO proves the subscription ordinary.
		expr := unparenthesized(base)
		subscripted := expr.Kind() == "subscript"
		if subscripted {
			expr = expr.ChildByFieldName("value")
		}
		v := a.staticValue(c.scope.parent, expr, false, 0)
		text := labelText(m.text(base))
		switch {
		case len(v.blockers) > 0:
			c.baseWhy = &blocker{blockMRO, "base " + text + " of " + c.local + " is not proved: " + v.blockers[0].detail}
		case v.kind == vClass:
			c.direct = append(c.direct, v.class)
			if subscripted {
				c.subscripted = append(c.subscripted, v.class)
			}
		case v.kind == vBuiltin && v.name == "object":
		case v.kind == vExternal && (v.name == "typing.Generic" || v.name == "typing_extensions.Generic"):
		case v.kind == vExternal && (v.name == "typing.Protocol" || v.name == "typing_extensions.Protocol"):
			c.protocol = true
		case v.kind == vExternal && v.name == "abc.ABC":
			c.abc = true
		case c.baseWhy == nil:
			c.baseWhy = &blocker{blockMRO, "base " + text + " of " + c.local + " is outside the selected sources"}
		}
	}
	for _, kw := range c.keywords {
		if m.text(kw.ChildByFieldName("name")) != "metaclass" {
			continue
		}
		v := a.staticValue(c.scope.parent, kw.ChildByFieldName("value"), false, 0)
		if v.kind == vExternal && v.name == "abc.ABCMeta" {
			c.abc = true
			continue
		}
		c.metaclass, c.metaclassText = true, labelText(m.text(kw.ChildByFieldName("value")))
	}
	return true
}

func unparenthesized(n *sitter.Node) *sitter.Node {
	for n != nil && n.Kind() == "parenthesized_expression" {
		if inner := firstNamedNode(n); inner != nil {
			n = inner
			continue
		}
		break
	}
	return n
}

// mro is the C3 linearization of c over selected classes, cached with its
// failure.
func (a *seqAnalysis) mro(c *pyClass) ([]*pyClass, *blocker) {
	switch c.mroState {
	case 2:
		return c.mroList, c.mroWhy
	case 1:
		return nil, &blocker{blockMRO, "inheritance cycle through " + c.local}
	}
	if !a.resolveBases(c) {
		return nil, &blocker{blockMRO, "the bases of " + c.local + " depend on a lookup through " + c.local}
	}
	c.mroState = 1
	list, why := a.computeMRO(c)
	c.mroState, c.mroList, c.mroWhy = 2, list, why
	return list, why
}

func (a *seqAnalysis) computeMRO(c *pyClass) ([]*pyClass, *blocker) {
	if c.baseWhy != nil {
		return nil, c.baseWhy
	}
	if why := a.patched("__bases__", nil); why != nil {
		why.detail += "; it may rewrite the bases of " + c.local
		return nil, why
	}
	seqs := make([][]*pyClass, 0, len(c.direct)+1)
	for _, base := range c.direct {
		list, why := a.mro(base)
		if why != nil {
			return nil, why
		}
		if slices.Contains(c.subscripted, base) {
			if why := a.subscription(c, base, list); why != nil {
				return nil, why
			}
		}
		seqs = append(seqs, slices.Clone(list))
	}
	seqs = append(seqs, slices.Clone(c.direct))
	out := []*pyClass{c}
	for {
		if a.stopped() {
			return nil, &blocker{blockMRO, "analysis cancelled"}
		}
		live := seqs[:0]
		for _, s := range seqs {
			if len(s) > 0 {
				live = append(live, s)
			}
		}
		seqs = live
		if len(seqs) == 0 {
			return out, nil
		}
		var next *pyClass
		for _, s := range seqs {
			if !inTail(s[0], seqs) {
				next = s[0]
				break
			}
		}
		if next == nil {
			return nil, &blocker{blockMRO, "the bases of " + c.local + " have no consistent C3 method resolution order"}
		}
		out = append(out, next)
		for i := range seqs {
			if seqs[i][0] == next {
				seqs[i] = seqs[i][1:]
			}
		}
	}
}

// subscription is the reason a base written base[...] of c may not be base
// at run time: a metaclass __getitem__ or a __class_getitem__ in base's MRO
// (or a write of one) may return another class.
func (a *seqAnalysis) subscription(c, base *pyClass, list []*pyClass) *blocker {
	for _, k := range list {
		switch {
		case k.metaclass:
			return &blocker{blockMRO, "subscripted base " + base.local + "[...] of " + c.local + ": metaclass " + k.metaclassText + " of " + k.local + " may return another class"}
		case len(k.scope.names["__class_getitem__"]) > 0:
			return &blocker{blockMRO, "subscripted base " + base.local + "[...] of " + c.local + ": " + k.local + ".__class_getitem__ may return another class"}
		}
	}
	if why := a.patched("__class_getitem__", nil); why != nil {
		why.detail += "; it may change the subscripted base " + base.local + "[...] of " + c.local
		return why
	}
	return nil
}

func inTail(c *pyClass, seqs [][]*pyClass) bool {
	for _, s := range seqs {
		if slices.Contains(s[1:], c) {
			return true
		}
	}
	return false
}

func (a *seqAnalysis) descendantsOf(c *pyClass) []*pyClass {
	if d, ok := a.descendants[c]; ok {
		return d
	}
	seen := map[*pyClass]bool{c: true}
	var out []*pyClass
	queue := slices.Clone(c.subs)
	for len(queue) > 0 && len(out) < descendantsPerClass {
		k := queue[0]
		queue = queue[1:]
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, k)
		queue = append(queue, k.subs...)
	}
	a.descendants[c] = out
	return out
}

type memberKind uint8

const (
	memMethod memberKind = iota
	memStatic
	memClassMethod
	memProperty
	memClass
	memAttr
)

// member is the binding a class attribute lookup reaches.
type member struct {
	owner           *pyClass
	kind            memberKind
	fn, get, set    *pyFunc
	class           *pyClass
	blockers        []blocker
	abstract, final bool
	cands           []*pyFunc
	// accessorWhy holds what blocks one property accessor only, such as a
	// decorator applied below its accessor decorator.
	accessorWhy map[*pyFunc][]blocker
}

// lookupMember finds name in the MRO of c. why reports an unproven MRO.
func (a *seqAnalysis) lookupMember(c *pyClass, name string) (member, bool, *blocker) {
	return a.lookupFrom(c, name, 0)
}

// lookupFrom searches the MRO of c from position start, as super() does.
func (a *seqAnalysis) lookupFrom(c *pyClass, name string, start int) (member, bool, *blocker) {
	list, why := a.mro(c)
	if why != nil {
		return member{}, false, why
	}
	for _, k := range list[min(start, len(list)):] {
		if bs := k.scope.names[name]; len(bs) > 0 {
			return a.classifyMember(k, name, bs), true, nil
		}
	}
	return member{}, false, nil
}

func (a *seqAnalysis) classifyMember(k *pyClass, name string, bs []*pyBinding) member {
	m := member{owner: k, kind: memAttr}
	var defs []*pyFunc
	allDefs := true
	for _, b := range bs {
		if b.fn != nil {
			defs = append(defs, b.fn)
		} else {
			allDefs = false
		}
		if b.conditional {
			m.blockers = append(m.blockers, blocker{blockConditional, k.local + "." + name + " is defined in a branch, loop or try block of the class body"})
		}
	}
	m.cands = defs
	switch {
	case len(bs) == 1 && bs[0].kind == bindClass:
		m.kind, m.class = memClass, bs[0].class
		if why := a.classDecorator(bs[0].class); why != nil {
			m.blockers = append(m.blockers, *why)
		}
	case allDefs && len(defs) == 1:
		a.memberDecorators(&m, defs[0])
	case allDefs && a.hasDecorator(defs[0], decProperty):
		a.memberDecorators(&m, defs[0])
		for _, f := range defs[1:] {
			ds := a.decorators(f)
			if len(ds) == 0 || ds[0].kind != decAccessor {
				m.blockers = append(m.blockers, blocker{blockRebound, k.local + "." + name + " is redefined after its property"})
				continue
			}
			// Decorators below the accessor decorator apply first and may
			// replace the function the property stores.
			for _, d := range ds[1:] {
				if m.accessorWhy == nil {
					m.accessorWhy = map[*pyFunc][]blocker{}
				}
				m.accessorWhy[f] = append(m.accessorWhy[f], blocker{blockDecorator, "decorator @" + d.text + " is applied before @" + ds[0].text + " and may replace " + f.local})
			}
			switch f.kind {
			case "get":
				m.get = f
			case "set":
				m.set = f
			}
		}
	case allDefs:
		if impl := a.overloadImplementation(bs); impl != nil {
			a.memberDecorators(&m, impl)
			break
		}
		m.blockers = append(m.blockers, blocker{blockRebound, k.local + "." + name + " is defined " + strconv.Itoa(len(defs)) + " times in the class body"})
		// The last definition is the provisional body; the blocker keeps it
		// a candidate.
		m.kind, m.fn = memMethod, defs[len(defs)-1]
	default:
		if len(defs) > 0 {
			m.blockers = append(m.blockers, blocker{blockRebound, k.local + "." + name + " is bound " + strconv.Itoa(len(bs)) + " times in the class body"})
		}
	}
	return m
}

func (a *seqAnalysis) memberDecorators(m *member, f *pyFunc) {
	m.fn, m.kind = f, memMethod
	descriptors := 0
	defer func() {
		// Stacked descriptor decorators (@staticmethod over @property)
		// wrap one descriptor in another; what an attribute access then
		// runs is not modeled, so the member is no method or property.
		if descriptors > 1 {
			m.kind, m.get = memAttr, nil
			m.blockers = append(m.blockers, blocker{blockDecorator, "stacked descriptor decorators on " + f.local + " are not modeled"})
		}
	}()
	for _, d := range a.decorators(f) {
		switch d.kind {
		case decStatic:
			m.kind = memStatic
			descriptors++
		case decClassMethod:
			m.kind = memClassMethod
			descriptors++
		case decProperty:
			m.kind, m.get = memProperty, f
			descriptors++
		case decFinal:
			m.final = true
		case decAbstract:
			m.abstract = true
		case decOverride:
		case decOverload:
			m.blockers = append(m.blockers, blocker{blockOverload, "only @overload stubs of " + f.local + " are selected"})
		default:
			m.blockers = append(m.blockers, blocker{blockDecorator, "decorator @" + d.text + " may replace " + f.local})
		}
	}
}

// overrides lists fn and the same-named definitions of c's selected
// subclasses; accessor restricts them to that property accessor kind.
func (a *seqAnalysis) overrides(c *pyClass, name string, fn *pyFunc) []*pyFunc {
	out := []*pyFunc{}
	if fn != nil {
		out = append(out, fn)
	}
	for _, d := range a.descendantsOf(c) {
		for _, b := range d.scope.names[name] {
			if b.fn != nil && !slices.Contains(out, b.fn) && (fn == nil || b.fn.kind == fn.kind) {
				out = append(out, b.fn)
			}
		}
	}
	return out
}

// construct proves ordinary construction of class c: plain metaclass and
// allocation, then the __init__ found in its MRO. It returns that __init__
// (nil when none is selected) and what blocks the proof.
func (a *seqAnalysis) construct(c *pyClass) (*pyFunc, string, []blocker) {
	list, why := a.mro(c)
	if why != nil {
		return nil, "", []blocker{*why}
	}
	var blockers []blocker
	if c.protocol {
		blockers = append(blockers, blocker{blockProtocol, "Protocol class " + c.local + " cannot be instantiated"})
	}
	for _, k := range list {
		if k.metaclass {
			blockers = append(blockers, blocker{blockMetaclass, "metaclass " + k.metaclassText + " of " + k.local + " may change construction"})
		}
		if why := a.classDecorator(k); why != nil {
			blockers = append(blockers, *why)
		}
	}
	if m, found, _ := a.lookupMember(c, "__new__"); found {
		blockers = append(blockers, blocker{blockNew, "custom __new__ in " + m.owner.local + " may return another object"})
	}
	// Writes may install another allocator or initializer on a class.
	for _, name := range []string{"__new__", "__init__"} {
		if why := a.patched(name, nil); why != nil {
			why.detail += "; it may change the construction of " + c.local
			blockers = append(blockers, *why)
		}
	}
	if abstract := a.remainingAbstract(c, list); abstract != "" {
		blockers = append(blockers, blocker{blockAbstract, c.local + " leaves abstract method " + abstract + " unimplemented"})
	}
	for _, k := range list {
		if bs := k.scope.names["__init__"]; len(bs) > 0 {
			m := a.classifyMember(k, "__init__", bs)
			blockers = append(blockers, m.blockers...)
			if m.kind != memMethod || m.fn == nil {
				blockers = append(blockers, blocker{blockDecorator, k.local + ".__init__ is not a plain method"})
			}
			return m.fn, "", blockers
		}
		if a.isDataclass(k) {
			return nil, "the dataclass-generated " + k.local + ".__init__ has no selected body", blockers
		}
	}
	return nil, "object.__init__ has no selected body", blockers
}

// remainingAbstract names an abstract method that an ABC subclass does not
// implement.
func (a *seqAnalysis) remainingAbstract(c *pyClass, list []*pyClass) string {
	if !slices.ContainsFunc(list, func(k *pyClass) bool { return k.abc }) {
		return ""
	}
	for _, k := range list {
		for name, bs := range k.scope.names {
			for _, b := range bs {
				if b.fn != nil && a.hasDecorator(b.fn, decAbstract) {
					if m, found, _ := a.lookupMember(c, name); found && m.abstract {
						return m.owner.local + "." + name
					}
				}
			}
		}
	}
	return ""
}

// builtinNames are the builtins that a name without a selected binding
// denotes.
var builtinNames = map[string]bool{}

func init() {
	for _, name := range strings.Fields(`abs aiter all anext any ascii bin bool breakpoint bytearray bytes callable chr
classmethod compile complex delattr dict dir divmod enumerate eval exec filter float format frozenset getattr
globals hasattr hash help hex id input int isinstance issubclass iter len list locals map max memoryview min
next object oct open ord pow print property range repr reversed round set setattr slice sorted staticmethod str
sum super tuple type vars zip __import__ NotImplemented Ellipsis BaseException Exception ValueError TypeError
KeyError IndexError RuntimeError AttributeError NotImplementedError StopIteration StopAsyncIteration OSError
LookupError ArithmeticError ZeroDivisionError AssertionError ImportError ModuleNotFoundError KeyboardInterrupt
SystemExit GeneratorExit PermissionError FileNotFoundError TimeoutError ConnectionError UnicodeError Warning
DeprecationWarning UserWarning RuntimeWarning ExceptionGroup BaseExceptionGroup __name__ __file__ __doc__`) {
		builtinNames[name] = true
	}
}
