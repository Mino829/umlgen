package python

import (
	"slices"
	"sort"
	"strconv"
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"

	"github.com/Mino829/umlgen/internal/sequence"
)

// The precision gate is the last step of binding every call, explicit or
// synthetic (__init__, __enter__/__exit__, __iter__, property accessors). The
// binder finds a plausible body; only the gate lets a binding stay direct,
// and only when no blocker was recorded on the way and the written arguments
// fit the body's parameters. Otherwise it clears the target, keeps the body
// and its known rivals as candidates, and records "precision gate: <kind>:
// <detail>" as the evidence that --explain shows.
//
// Proofs come from syntax and annotations of the selected sources only:
// stable module and local functions, explicit imports and re-exports in the
// same import root, exact construction or an exact class qualifier, verified
// typing.final contracts, name-mangled private members, and the C3 MRO of a
// proved receiver for super(). Nominal annotations and self/cls admit
// subclasses, so they supply candidates, never a body.
//
// Static assumptions. Like pyreverse, the analysis reads code it does not
// run, so it assumes what the selected sources do not visibly contradict:
//
//  1. no code outside the selection reassigns module or class attributes;
//  2. no object's __class__ is reassigned;
//  3. no __getattribute__, __getattr__ or __setattr__ intercepts attribute
//     access unless a selected class declares it;
//  4. no metaclass changes calls or construction unless a selected class
//     declares it;
//  5. standard library names are the real ones unless the selection
//     shadows them (a selected module asyncio, a local def final);
//  6. a decorator from outside the selection may replace what it decorates;
//  7. a setattr or delattr with a computed name, or a __dict__ write, sets
//     data attributes of an instance unless its object is visibly a module
//     or a class (see classTarget).
//
// When the selected code visibly breaks one of them, patched (attribute
// writes, setattr and delattr, __dict__ writes, __class__ assignments),
// hookBlocker (declared or installed hooks), and the metaclass and decorator
// checks demote every binding that depends on it, with the reason as
// evidence. Spellings are not hunted: setattr and delattr are recognized as
// builtins and through the module's own imports of builtins.

// blockKind names one ambiguity family of the gate.
type blockKind string

const (
	blockRebound          blockKind = "rebound name"
	blockConditional      blockKind = "conditional definition"
	blockWildcard         blockKind = "wildcard import"
	blockDynamicNamespace blockKind = "dynamic namespace"
	blockImport           blockKind = "unproved import"
	blockImportCycle      blockKind = "import cycle"
	blockDuplicateModule  blockKind = "duplicate module"
	blockTypeOnly         blockKind = "TYPE_CHECKING-only binding"
	blockTypeAlias        blockKind = "type alias"
	blockTypeVar          blockKind = "type variable"
	blockCapture          blockKind = "unproved variable"
	blockLocal            blockKind = "unproved local"
	blockUndefined        blockKind = "undefined name"
	blockExpression       blockKind = "dynamic expression"
	blockNoAnnotation     blockKind = "missing annotation"
	blockAny              blockKind = "Any annotation"
	blockNullable         blockKind = "union or optional"
	blockExternalType     blockKind = "external type"
	blockNominal          blockKind = "nominal receiver"
	blockDecorator        blockKind = "decorator"
	blockOverload         blockKind = "overload stub"
	blockPatch            blockKind = "monkey patch"
	blockClassAssign      blockKind = "__class__ assignment"
	blockLookupHook       blockKind = "attribute lookup hook"
	blockMRO              blockKind = "unproved MRO"
	blockMetaclass        blockKind = "metaclass"
	blockNew              blockKind = "custom __new__"
	blockProtocol         blockKind = "protocol"
	blockAbstract         blockKind = "abstract method"
	blockSuper            blockKind = "super from nominal self"
	blockMangled          blockKind = "name mangling"
	blockMissingMember    blockKind = "missing member"
	blockNotCallable      blockKind = "non-function member"
	blockOperator         blockKind = "implicit operator"
	blockArguments        blockKind = "argument shape"
)

// blocker is one reason a binding cannot be proved.
type blocker struct {
	kind   blockKind
	detail string
}

// evidence is the one formatter of gate reasons.
func (b blocker) evidence() string {
	return "precision gate: " + string(b.kind) + ": " + b.detail
}

// patched is the gate of static assumptions 1 and 2: a visible write in the
// selected sources that may rebind attribute name. recv is nil for a lookup
// through a module or class object, which a write through a method's self
// cannot reach; otherwise the lookup is on an instance of recv, and a write
// through self counts when its class and recv are related. Each call
// returns a fresh blocker.
func (a *seqAnalysis) patched(name string, recv *pyClass) *blocker {
	kind := blockPatch
	if name == "__class__" {
		kind = blockClassAssign
	}
	for _, p := range a.patches[name] {
		if a.counts(p, recv) {
			return &blocker{kind, p.what + " at " + p.at + " may rebind " + name}
		}
	}
	for _, p := range a.anyPatches {
		if a.classTarget(p) {
			return &blocker{kind, p.what + " at " + p.at + " may rebind any attribute, " + name + " too"}
		}
	}
	return nil
}

func (a *seqAnalysis) counts(p *patchSite, recv *pyClass) bool {
	c := a.instanceClass(p)
	return c == nil || recv != nil && a.related(recv, c)
}

// classTarget reports a write with a computed name (setattr, delattr, a
// __dict__ write) whose object is visibly a module or a class: a static
// module or class name, cls or the first parameter of a classmethod, a
// type[...] parameter, type(x), x.__class__ or sys.modules[...]. Any other
// object is assumed to be an instance whose data attributes it sets
// (static assumption 7), which rebinds no module, class or method.
func (a *seqAnalysis) classTarget(p *patchSite) bool {
	// 1 marks a resolution in progress, which counts conservatively; 2 is
	// a visible class or module, 3 an assumed instance.
	if p.target == 0 {
		p.target = 1
		if a.visiblyClass(p) {
			p.target = 2
		} else {
			p.target = 3
		}
	}
	return p.target != 3
}

func (a *seqAnalysis) visiblyClass(p *patchSite) bool {
	o := unparenthesized(p.object)
	if o == nil || p.scope == nil {
		return true
	}
	m := p.scope.mod
	switch o.Kind() {
	case "identifier":
		name := m.text(o)
		if name == "cls" || name == "mcs" || name == "metacls" {
			return true
		}
		if f := p.fn; f != nil {
			for i, param := range f.params {
				if param.name != name {
					continue
				}
				if i == 0 && f.owner != nil && a.hasDecorator(f, decClassMethod) {
					return true
				}
				if param.annotation != nil {
					text := compactText(param.annotation, m.src)
					for _, prefix := range []string{"type[", "Type[", "typing.Type[", "builtins.type["} {
						if strings.HasPrefix(strings.Trim(text, `"'`), prefix) {
							return true
						}
					}
				}
			}
		}
	case "call":
		if callee := o.ChildByFieldName("function"); callee != nil && m.text(callee) == "type" {
			return true
		}
	case "attribute":
		if m.text(o.ChildByFieldName("attribute")) == "__class__" {
			return true
		}
	case "subscript":
		if compactText(o.ChildByFieldName("value"), m.src) == "sys.modules" {
			return true
		}
	}
	v := a.staticValue(p.scope, o, false, 0)
	return v.kind == vModule || v.kind == vClass || v.kind == vExternal
}

// instanceClass is the class of the instance a write is proved to target,
// which cannot rebind a module or class attribute: the first parameter of
// a method or property accessor, an object constructed in place (C().x) or
// bound once to such a construction, or a parameter annotated with a
// selected class. A method decorator that may change what the first
// parameter is (anything but typing.final, typing.override,
// abc.abstractmethod and the property decorators), or a rebinding of the
// parameter, proves nothing.
func (a *seqAnalysis) instanceClass(p *patchSite) *pyClass {
	if p.instance == 0 {
		p.instance = 1
		f := p.fn
		switch {
		case p.self:
			if f == nil || f.owner == nil || f.kind == "lambda" || f.kind == "nested" || len(f.params) == 0 || len(f.scope.names[f.params[0].name]) != 1 {
				return nil
			}
			for _, d := range a.decorators(f) {
				switch d.kind {
				case decFinal, decOverride, decAbstract, decProperty, decAccessor:
				default:
					return nil
				}
			}
			p.class = f.owner
		case p.object == nil:
		case p.object.Kind() == "call":
			p.class = a.constructed(p.scope, p.object)
		case p.object.Kind() == "identifier" && p.scope.kind == scopeFunction:
			name := p.scope.mod.text(p.object)
			bs := p.scope.names[name]
			if len(bs) != 1 || bs[0].conditional || p.scope.nonlocals[name] || p.scope.globals[name] || p.scope.rebound[name] {
				return nil
			}
			switch b := bs[0]; {
			case b.kind == bindAssign && b.value.Kind() == "call":
				p.class = a.constructed(p.scope, b.value)
			case b.kind == bindParam && f != nil:
				for i, param := range f.params {
					if param.name == name && param.annotation != nil && param.kind <= paramKeywordOnly && param.kind != paramStar && !(i == 0 && f.owner != nil) {
						if v := a.annotationValue(decorScope(f), param.annotation, 0); v.kind == vInstance {
							p.class = v.class
						}
					}
				}
			}
		}
		if p.class != nil {
			p.instance = 2
		}
	}
	return p.class
}

// constructed is the class whose instance the call C(...) returns: a
// selected class with ordinary allocation (a proved MRO without a
// metaclass or a __new__, declared or written).
func (a *seqAnalysis) constructed(sc *pyScope, call *sitter.Node) *pyClass {
	v := a.staticValue(sc, call.ChildByFieldName("function"), false, 0)
	if v.kind != vClass || !v.exact || len(v.blockers) > 0 {
		return nil
	}
	list, why := a.mro(v.class)
	if why != nil || a.patched("__new__", nil) != nil || slices.ContainsFunc(list, func(k *pyClass) bool { return k.metaclass }) {
		return nil
	}
	if _, found, _ := a.lookupMember(v.class, "__new__"); found {
		return nil
	}
	return v.class
}

// related reports classes either of which may be the other or derive from
// it; an unproved MRO relates them.
func (a *seqAnalysis) related(x, y *pyClass) bool {
	return x == y || a.derives(x, y) || a.derives(y, x)
}

func (a *seqAnalysis) derives(c, base *pyClass) bool {
	list, why := a.mro(c)
	return why != nil || slices.Contains(list, base)
}

// hookBlocker is the gate of static assumption 3 for instances of c: the
// hook name (__getattribute__, __getattr__, __setattr__) declared in c's
// MRO, or a visible write that may install it.
func (a *seqAnalysis) hookBlocker(c *pyClass, name, what string) *blocker {
	if m, found, _ := a.lookupMember(c, name); found {
		return &blocker{blockLookupHook, m.owner.local + "." + name + " " + what}
	}
	if why := a.patched(name, nil); why != nil {
		why.detail += "; it may install a " + name + " hook"
		return why
	}
	return nil
}

// classAttrBlockers are what may change a lookup of name through class c
// itself: a visible write of the attribute, and a metaclass (assumption
// 4), which may intercept class attribute lookup.
func (a *seqAnalysis) classAttrBlockers(c *pyClass, name string) []blocker {
	var out []blocker
	if why := a.patched(name, nil); why != nil {
		out = append(out, *why)
	}
	list, _ := a.mro(c)
	for _, k := range list {
		if k.metaclass {
			out = append(out, blocker{blockMetaclass, "metaclass " + k.metaclassText + " of " + k.local + " may intercept class attribute lookup"})
			break
		}
	}
	return out
}

// callSite is the written shape of one call.
type callSite struct {
	node       *sitter.Node
	label      string
	positional int
	keywords   []string
	star       bool
	awaited    bool
}

// callBinding is a provisional binding: a body found by lookup, its rivals,
// and what blocks the proof.
type callBinding struct {
	kind     sequence.Kind
	dispatch string
	target   *pyFunc
	// implicit is the number of arguments the binding passes before the
	// written ones: 1 for bound methods and classmethods.
	implicit int
	cands    []*pyFunc
	blockers []blocker
	evidence string
	await    bool
	// result is the value of the call when the binding stays direct.
	result value
	// silent marks a call that emits no event, such as super().
	silent bool
}

// gate keeps a direct binding only when nothing blocks it and the arguments
// fit; see the comment at the top of the file.
func (a *seqAnalysis) gate(s callSite, b callBinding) callBinding {
	if len(b.blockers) > 0 {
		return gated(b, b.blockers[0])
	}
	if b.dispatch != dispatchDirect {
		b.target = nil
		return b
	}
	if b.target == nil {
		b.dispatch = dispatchUnresolved
		return b
	}
	if why := shape(b.target, b.implicit, s); why != nil {
		return gated(b, *why)
	}
	return b
}

// gated demotes a binding for why, keeping its body as a candidate.
func gated(b callBinding, why blocker) callBinding {
	if b.target != nil && !slices.Contains(b.cands, b.target) {
		b.cands = append([]*pyFunc{b.target}, b.cands...)
	}
	b.target, b.dispatch, b.evidence = nil, dispatchUnresolved, why.evidence()
	b.result = unknownValue(why)
	return b
}

// shape checks the written arguments against the parameters of f; unpacked
// arguments are never proved to fit.
func shape(f *pyFunc, implicit int, s callSite) *blocker {
	if s.star {
		return &blocker{blockArguments, "unpacked *args or **kwargs: the argument shape for " + f.local + " is not proved"}
	}
	params := f.params
	if implicit > 0 && !(len(params) > 0 && params[0].kind <= paramNormal) && !slices.ContainsFunc(params, func(p pyParam) bool { return p.kind == paramStar }) {
		return &blocker{blockArguments, f.local + " has no parameter for the implicit receiver"}
	}
	// The implicit receiver is the first positional argument, so a keyword
	// naming its parameter is a duplicate. filled holds the parameters that
	// an argument occupies; keywords captured by **kwargs occupy none.
	filled := map[string]bool{}
	positional, doubleStar := s.positional+implicit, false
	for _, p := range params {
		switch p.kind {
		case paramPositionalOnly, paramNormal:
			if positional > 0 {
				filled[p.name] = true
				positional--
			}
		case paramStar:
			positional = 0
		case paramDoubleStar:
			doubleStar = true
		}
	}
	if positional > 0 {
		return &blocker{blockArguments, strconv.Itoa(s.positional) + " positional arguments do not fit " + f.local}
	}
	for _, kw := range s.keywords {
		i := slices.IndexFunc(params, func(p pyParam) bool {
			return p.name == kw && (p.kind == paramNormal || p.kind == paramKeywordOnly)
		})
		switch {
		case i < 0 && !doubleStar:
			return &blocker{blockArguments, f.local + " has no parameter " + kw}
		case i >= 0 && filled[kw]:
			return &blocker{blockArguments, "argument " + kw + " of " + f.local + " is given twice"}
		case i >= 0:
			filled[kw] = true
		}
	}
	for _, p := range params {
		if p.kind != paramStar && p.kind != paramDoubleStar && !p.hasDefault && !filled[p.name] {
			return &blocker{blockArguments, "argument " + p.name + " of " + f.local + " is missing"}
		}
	}
	return nil
}

// finish gates a binding and applies what a proved body does when called:
// a generator function creates a generator, an async def not awaited creates
// a coroutine, and a proved call yields its declared return type. Awaiting
// the result of a synchronous call yields what the returned awaitable's
// __await__ produces, which is not proved.
func (a *seqAnalysis) finish(s callSite, b callBinding) callBinding {
	if b.silent {
		return b
	}
	b = a.gate(s, b)
	if b.kind == "" {
		b.kind = sequence.Call
	}
	if s.awaited {
		b.await = true
	}
	t := b.target
	if b.dispatch != dispatchDirect || t == nil {
		if b.result.kind != vUnknown && (b.dispatch != dispatchExternal || s.awaited) {
			b.result = value{kind: vUnknown}
		}
		// An unproved call keeps its plain kind: a decorator or an override
		// may replace an async candidate with a synchronous function.
		return b
	}
	switch {
	case t.generator:
		b.cands, b.target, b.dispatch = []*pyFunc{t}, nil, dispatchGenerator
		b.evidence = "calling generator function " + t.local + " creates a generator; its body runs only when iterated"
		b.result = value{kind: vUnknown}
	case t.async && !s.awaited:
		b.kind = sequence.Async
		evidence := "calling async def " + t.local + " creates a coroutine; its body runs only when awaited or scheduled"
		if b.evidence != "" {
			evidence += "; bound by " + b.evidence
		}
		b.evidence = evidence
		b.result = value{kind: vUnknown}
	case s.awaited && !t.async:
		b.result = unknown(blockExpression, "await on the result of synchronous "+t.local+" yields what its awaitable produces")
	case b.result.kind == vUnknown:
		b.result = a.returnValue(t)
	}
	return b
}

// returnValue is the declared return contract of a proved body.
func (a *seqAnalysis) returnValue(f *pyFunc) value {
	if f.returns == nil {
		return unknown(blockNoAnnotation, f.local+" has no return annotation")
	}
	return a.annotationValue(decorScope(f), f.returns, 0)
}

// candidateIDs are the sorted, deduplicated IDs of the candidates.
func candidateIDs(cands []*pyFunc) []string {
	var ids []string
	for _, c := range cands {
		if c != nil && c.id != "" && !slices.Contains(ids, c.id) {
			ids = append(ids, c.id)
		}
	}
	sort.Strings(ids)
	return ids
}
