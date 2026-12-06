package kotlin

import (
	"slices"
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"

	"github.com/Mino829/umlgen/internal/language/langspec"
	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/relations"
)

// Dispatch kinds of a call event. Only dispatchDirect names one certain body;
// every other kind is shown unexpanded, with candidates where they are known.
const (
	dispatchDirect     = "direct"
	dispatchVirtual    = "virtual"
	dispatchInterface  = "interface"
	dispatchFunction   = "function-value"
	dispatchLazy       = "lazy"
	dispatchDelegate   = "delegate"
	dispatchExternal   = "external"
	dispatchUnresolved = "unresolved"
)

// maxHierarchy bounds walks over supertypes, which cyclic declarations in
// invalid code would otherwise make endless.
const maxHierarchy = 64

// scopeFns are the stdlib scope functions whose lambda runs once, in place,
// before the call returns. They apply only when no selected declaration of
// the name is visible and the argument is a lambda literal.
var scopeFns = map[string]bool{"let": true, "run": true, "apply": true, "also": true, "with": true, "takeIf": true, "takeUnless": true}

// loopFns are stdlib functions that run their lambda in place zero or more
// times.
var loopFns = map[string]bool{"repeat": true, "forEach": true, "forEachIndexed": true}

// coroutineBuilders start a coroutine that runs concurrently and is not
// joined; they need an import from kotlinx.coroutines.
var coroutineBuilders = map[string]bool{"launch": true, "async": true}

// coroutineBlocks run their lambda in place, in a CoroutineScope, and return
// when it completes. The value tells whether the call may suspend; runBlocking
// blocks the thread instead.
var coroutineBlocks = map[string]bool{"withContext": true, "coroutineScope": true, "supervisorScope": true, "withTimeout": true, "withTimeoutOrNull": true, "runBlocking": false}

// suspendingExternals are kotlinx.coroutines functions that may suspend.
var suspendingExternals = map[string]bool{"delay": true, "yield": true, "awaitAll": true, "joinAll": true, "await": true, "join": true}

// knownMembers lists every member of external receivers whose members are
// known, so that unqualified names inside their lambdas still bind outward.
var knownMembers = map[string]map[string]bool{
	"kotlinx.coroutines.CoroutineScope": {"coroutineContext": true},
}

// knownExtensions lists the extensions that kotlinx.coroutines declares on
// those receivers. Imported, they win over a member of an outer receiver.
var knownExtensions = map[string]map[string]bool{
	"kotlinx.coroutines.CoroutineScope": {
		"cancel": true, "ensureActive": true, "isActive": true, "launch": true, "async": true, "plus": true,
		"actor": true, "produce": true, "broadcast": true, "future": true, "promise": true,
	},
}

const coroutineScope = "kotlinx.coroutines.CoroutineScope"

// typeInfo is what the walker proves about an expression.
type typeInfo struct {
	class *seqClass
	// exact marks a proven runtime class: a constructor call, an object or a
	// final class.
	exact bool
	// static marks a class name used as a value: the companion or object.
	static   bool
	nullable bool
	// dup marks a qualified name with several selected declarations.
	dup bool
	// external is the binding key of a type that is not selected.
	external string
	fn       *seqCallable
	fnType   bool
	// args are the parameter keys of the written type arguments.
	args []string
}

func (t typeInfo) known() bool { return t.class != nil || t.external != "" || t.fnType || t.fn != nil }

// callBinding is the resolution of one call.
type callBinding struct {
	target     *seqCallable
	decl       *seqCallable
	candidates []*seqCallable
	dispatch   string
	evidence   string
	await      bool
	// prop is the property whose function value the call invokes; its read
	// on propRecv runs before the arguments.
	prop     *seqProp
	propRecv typeInfo
	// on is the dispatch receiver of a member binding.
	on typeInfo
}

func unresolved(evidence string, candidates ...*seqCallable) callBinding {
	return callBinding{dispatch: dispatchUnresolved, evidence: evidence, candidates: candidates}
}

func direct(c *seqCallable, evidence string) callBinding {
	return callBinding{dispatch: dispatchDirect, target: c, decl: c, evidence: evidence}
}

// resolveType binds a type written in f, inside owner when it is set.
func (a *seqAnalysis) resolveType(f *seqFile, owner *seqClass, tparams map[string]bool, text string) typeInfo {
	return a.resolveTypeKind(f, owner, tparams, text, relations.Field)
}

// resolveTypeKind binds a type as a reference of kind: a supertype written
// in a class header (relations.Inheritance) does not see the member types
// that the class inherits, while its body does.
func (a *seqAnalysis) resolveTypeKind(f *seqFile, owner *seqClass, tparams map[string]bool, text string, kind relations.Kind) typeInfo {
	return a.resolveTypeDepth(f, owner, tparams, text, kind, 0)
}

func (a *seqAnalysis) resolveTypeDepth(f *seqFile, owner *seqClass, tparams map[string]bool, text string, kind relations.Kind, depth int) typeInfo {
	text = strings.TrimSpace(text)
	nullable := strings.HasSuffix(text, "?")
	text = strings.TrimSpace(strings.TrimSuffix(text, "?"))
	if wrapped(text) {
		t := a.resolveTypeDepth(f, owner, tparams, text[1:len(text)-1], kind, depth)
		t.nullable = t.nullable || nullable
		return t
	}
	if text == "" || functionTypeText(text) {
		return typeInfo{fnType: text != "", nullable: nullable}
	}
	base := relations.Base(text)
	if base == "" || tparams[base] || owner != nil && owner.tparams[base] {
		return typeInfo{}
	}
	scope := f.scope
	if owner != nil {
		scope = owner.model
	}
	key := refKey{file: f, scope: scope.QualifiedName(), text: base, kind: kind}
	t, ok := a.refs[key]
	if !ok {
		t = a.resolveName(scope, base, kind, depth)
		a.refs[key] = t
	}
	t.nullable = t.nullable || nullable
	if targs := typeArgs(text); len(targs) > 0 && !t.fnType {
		t.args = make([]string, len(targs))
		for i, arg := range targs {
			t.args[i] = a.typeKey(f, owner, tparams, arg)
		}
	}
	return t
}

func (a *seqAnalysis) resolveName(scope model.Type, base string, kind relations.Kind, depth int) typeInfo {
	if q, ok := a.index.Resolve(scope, base, kind); ok {
		if classes := a.byQualified[q]; len(classes) > 0 {
			return typeInfo{class: classes[0], dup: len(classes) > 1}
		}
		return typeInfo{external: q}
	}
	if q, ok := a.index.Alias(scope, base, kind); ok && depth < 8 {
		if target, ok := a.aliases[q]; ok {
			return a.resolveTypeDepth(target.file, nil, nil, target.text, kind, depth+1)
		}
	}
	head, rest, dotted := strings.Cut(base, ".")
	for _, imp := range scope.Imports {
		if imp.Wildcard {
			continue
		}
		if imp.Alias == head || imp.Alias == "" && (imp.Name == head || strings.HasSuffix(imp.Name, "."+head)) {
			if dotted {
				return typeInfo{external: imp.Name + "." + rest}
			}
			return typeInfo{external: imp.Name}
		}
	}
	if langspec.Kotlin.IsBuiltinType(base) {
		return typeInfo{external: "kotlin." + base}
	}
	if pkg, ok := defaultImported[base]; ok {
		return typeInfo{external: pkg + "." + base}
	}
	return typeInfo{external: scope.Package + "?" + base}
}

// defaultImported maps the types of Kotlin's default imports that a sequence
// diagram meets most, collections and pairs, to their packages, so that
// their members are known to be the standard library's.
var defaultImported = map[string]string{
	"List": "kotlin.collections", "Set": "kotlin.collections", "Map": "kotlin.collections", "Collection": "kotlin.collections",
	"Iterable": "kotlin.collections", "Iterator": "kotlin.collections", "ListIterator": "kotlin.collections",
	"MutableList": "kotlin.collections", "MutableSet": "kotlin.collections", "MutableMap": "kotlin.collections",
	"MutableCollection": "kotlin.collections", "MutableIterable": "kotlin.collections", "MutableIterator": "kotlin.collections",
	"ArrayList": "kotlin.collections", "HashMap": "kotlin.collections", "HashSet": "kotlin.collections",
	"LinkedHashMap": "kotlin.collections", "LinkedHashSet": "kotlin.collections",
	"Array": "kotlin", "Pair": "kotlin", "Triple": "kotlin", "Sequence": "kotlin.sequences",
}

// supertypes lists c and every selected supertype, nearest first.
func supertypes(c *seqClass) []*seqClass {
	var result []*seqClass
	queue := []*seqClass{c}
	for len(queue) > 0 && len(result) < maxHierarchy {
		k := queue[0]
		queue = queue[1:]
		if k == nil || slices.Contains(result, k) {
			continue
		}
		result = append(result, k)
		queue = append(queue, k.base)
		queue = append(queue, k.ifaces...)
	}
	return result
}

// openWorld reports whether a supertype of c leaves the selected sources.
func openWorld(c *seqClass) bool {
	for _, k := range supertypes(c) {
		if k.openBase {
			return true
		}
	}
	return false
}

func isSubclass(c, of *seqClass) bool { return slices.Contains(supertypes(c), of) }

// genericKey is the parameter key of a type parameter.
const genericKey = "<T>"

// paramKey is the resolved identity of a parameter type: the selected class,
// the external binding key or, for a type parameter, genericKey. Nullability
// and vararg are part of the key.
func (a *seqAnalysis) paramKey(c *seqCallable, p seqParam) string {
	text := strings.TrimSpace(p.typ)
	key := ""
	if base := paramBase(text); c.tparams[base] || c.owner != nil && c.owner.tparams[base] {
		key = genericKey
		if strings.HasSuffix(text, "?") {
			key += "?"
		}
	} else {
		key = a.typeKey(c.file, c.owner, c.tparams, text)
	}
	if p.vararg {
		key = "*" + key
	}
	return key
}

// paramBase is the written base name of a parameter type.
func paramBase(text string) string {
	return relations.Base(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(text), "?")))
}

// typeKey is the resolved identity of a type written in f: the selected
// class, the external binding key or the written text, followed by the keys
// of its type arguments, so that Array<Int> and Array<String> differ. Inside
// it a type parameter of owner is "param:X", one of tparams genericKey and a
// star projection "*"; an empty text is "".
func (a *seqAnalysis) typeKey(f *seqFile, owner *seqClass, tparams map[string]bool, text string) string {
	text = strings.TrimSpace(text)
	for _, variance := range []string{"out ", "in "} {
		text = strings.TrimSpace(strings.TrimPrefix(text, variance))
	}
	if text == "" || text == "*" {
		return text
	}
	nullable := strings.HasSuffix(text, "?")
	trimmed := strings.TrimSpace(strings.TrimSuffix(text, "?"))
	key := ""
	switch base := relations.Base(trimmed); {
	case tparams[base]:
		key = genericKey
	case owner != nil && owner.tparams[base]:
		key = "param:" + base
	default:
		t := a.resolveType(f, owner, tparams, trimmed)
		switch {
		case t.class != nil:
			key = t.class.qualified
		case t.external != "":
			key = t.external
		default:
			key = strings.Join(strings.Fields(trimmed), "")
		}
		if !t.fnType {
			if args := typeArgs(trimmed); len(args) > 0 {
				// resolveType has keyed the written type arguments.
				keys := t.args
				if len(keys) != len(args) {
					keys = make([]string, len(args))
					for i, arg := range args {
						keys[i] = a.typeKey(f, owner, tparams, arg)
					}
				}
				key += "<" + strings.Join(keys, ",") + ">"
			}
		}
	}
	if nullable {
		key += "?"
	}
	return key
}

// sameParams reports two signatures with the same resolved parameter types
// that name no type parameter, whose meaning depends on the declaring class.
func sameParams(a, b *seqCallable) bool {
	return slices.Equal(a.keys, b.keys) && !slices.ContainsFunc(a.keys, func(k string) bool {
		return strings.Contains(k, genericKey) || strings.Contains(k, "param:")
	})
}

// overridesSig reports whether sub's parameters can override sup's: equal
// keys after substituting the type arguments that sub's class passes to sup's
// class. A type parameter whose argument is not proven matches nothing, so
// the inherited declaration stays visible.
func overridesSig(sub, sup *seqCallable) bool {
	if len(sub.keys) != len(sup.keys) {
		return false
	}
	identity := sub.owner == sup.owner
	var subst map[string]string
	if !identity && sub.owner != nil && sup.owner != nil {
		subst = sub.owner.subst[sup.owner]
	}
	for i := range sup.keys {
		want, ok := sup.effectiveKey(i, subst, identity)
		if !ok {
			return false
		}
		if got, _ := sub.effectiveKey(i, nil, true); got != want {
			return false
		}
	}
	return true
}

// effectiveKey is parameter i's key with a type parameter of the declaring
// class spelled "param:X", at any type-argument depth, or, when identity is
// false, replaced by its substitution; ok is false when that substitution is
// not proven. A method type parameter keeps genericKey.
func (c *seqCallable) effectiveKey(i int, subst map[string]string, identity bool) (string, bool) {
	key := c.keys[i]
	vararg := strings.HasPrefix(key, "*")
	core := strings.TrimPrefix(key, "*")
	nullable := strings.HasSuffix(core, "?")
	core = strings.TrimSuffix(core, "?")
	if name := c.bases[i]; core == genericKey && !c.tparams[name] && c.owner != nil && c.owner.tparams[name] {
		core = "param:" + name
	}
	if nullable {
		core += "?"
	}
	if !identity {
		v, ok := substParams(core, subst)
		if !ok {
			return "", false
		}
		core = v
	}
	if vararg {
		core = "*" + core
	}
	return core, true
}

// mayOverride reports that sub may override sup although overridesSig cannot
// prove it: every parameter that can be compared is equal, and at least one
// of sup's depends on a type argument that is not proven.
func mayOverride(sub, sup *seqCallable) bool {
	if len(sub.keys) != len(sup.keys) || sub.owner == nil || sup.owner == nil {
		return false
	}
	identity := sub.owner == sup.owner
	subst := sub.owner.subst[sup.owner]
	unknown := false
	for i := range sup.keys {
		want, ok := sup.effectiveKey(i, subst, identity)
		got, _ := sub.effectiveKey(i, nil, true)
		switch {
		case !ok:
			unknown = true
		case got != want:
			return false
		}
	}
	return unknown
}

// lookupMember finds the member functions named name of c and its selected
// supertypes, nearest first.
func lookupMember(c *seqClass, name string) []*seqCallable {
	return lookupIn(c, func(k *seqClass) []*seqCallable { return k.members[name] })
}

// lookupMemberExt finds the member extension functions named name of c and
// its selected supertypes, nearest first.
func lookupMemberExt(c *seqClass, name string) []*seqCallable {
	return lookupIn(c, func(k *seqClass) []*seqCallable { return k.memberExts[name] })
}

// lookupIn collects the declarations of c and its selected supertypes, nearest
// first. Overloads of one class are all kept; an inherited declaration is
// hidden only by a declaration of a subtype of its class with the same
// resolved signature or by an override whose signature matches it after
// substituting the supertype's type arguments. Specificity, not traversal
// order, decides: in a diamond, an override reached on a longer path still
// hides the declaration it overrides.
func lookupIn(c *seqClass, of func(*seqClass) []*seqCallable) []*seqCallable {
	var found []*seqCallable
	for _, k := range supertypes(c) {
		for _, m := range of(k) {
			if slices.ContainsFunc(found, func(f *seqCallable) bool { return f.owner != k && hides(f, m) }) {
				continue
			}
			found = slices.DeleteFunc(found, func(f *seqCallable) bool { return f.owner != k && hides(m, f) })
			found = append(found, m)
		}
	}
	return found
}

// hides reports whether sub, declared in a subtype of sup's class, redeclares
// or overrides sup.
func hides(sub, sup *seqCallable) bool {
	return sub.receiver == sup.receiver && sub.owner != sup.owner && isSubclass(sub.owner, sup.owner) &&
		(sameParams(sub, sup) || sub.override && overridesSig(sub, sup))
}

// delegates reports whether a class among k and its supertypes implements
// iface by delegation (`: I by value`), which forwards iface's members to a
// delegate object that the class does not override.
func delegates(k, iface *seqClass) bool {
	for _, s := range supertypes(k) {
		for _, d := range s.delegated {
			if isSubclass(d, iface) {
				return true
			}
		}
	}
	return false
}

// lookupProp finds the most specific member property of c or a selected
// supertype.
func lookupProp(c *seqClass, name string) *seqProp { return lookupPropIf(c, name, nil) }

// lookupPropIf finds the most specific member property named name of c or a
// selected supertype that keep accepts: a declaration of a subtype wins over
// one found earlier on a shorter path.
func lookupPropIf(c *seqClass, name string, keep func(*seqProp) bool) *seqProp {
	var best *seqProp
	for _, k := range supertypes(c) {
		if p := k.props[name]; p != nil && (keep == nil || keep(p)) && (best == nil || isSubclass(k, best.owner)) {
			best = p
		}
	}
	return best
}

// prop finds the member property name of c that the caller may access.
func (w *walker) prop(c *seqClass, name string) *seqProp {
	return lookupPropIf(c, name, func(p *seqProp) bool {
		return w.canSee(p.priv, p.owner, p.file) && (!p.prot || w.inSubclassOf(p.owner))
	})
}

// implementation is the body that a runtime class k runs for decl, or nil
// when it is not known: an interface member that k forwards to a delegate
// runs the delegate's body.
func implementation(k *seqClass, decl *seqCallable) *seqCallable {
	lookup := lookupMember
	if decl.receiver != "" {
		lookup = lookupMemberExt
	}
	for _, m := range lookup(k, decl.name) {
		if m == decl || sameParams(m, decl) || m.override && isSubclass(m.owner, decl.owner) && overridesSig(m, decl) {
			if m.owner.kind == "interface" && delegates(k, m.owner) {
				return nil
			}
			return m
		}
		if m.override && m.owner != decl.owner && isSubclass(m.owner, decl.owner) && mayOverride(m, decl) {
			// Whether m overrides decl depends on a type argument that is
			// not proven.
			return nil
		}
	}
	return nil
}

func (a *seqAnalysis) descendants(c *seqClass) []*seqClass {
	if d, ok := a.desc[c]; ok {
		return d
	}
	var result []*seqClass
	seen := map[*seqClass]bool{c: true}
	queue := slices.Clone(a.derived[c])
	for len(queue) > 0 {
		k := queue[0]
		queue = queue[1:]
		if seen[k] {
			continue
		}
		seen[k] = true
		result = append(result, k)
		queue = append(queue, a.derived[k]...)
	}
	a.desc[c] = result
	return result
}

// overrides lists the bodies that a call of decl on a static receiver class
// root may run, in the selected sources.
func (a *seqAnalysis) overrides(root *seqClass, decl *seqCallable) []*seqCallable {
	var result []*seqCallable
	for _, k := range append([]*seqClass{root}, a.descendants(root)...) {
		if k.kind == "interface" || k.abstract && k != root {
			continue
		}
		if m := implementation(k, decl); m != nil && m.body != nil && !slices.Contains(result, m) {
			result = append(result, m)
		}
	}
	return result
}

// bindMember applies the dispatch rules to a member decl called on rt.
func (a *seqAnalysis) bindMember(rt typeInfo, decl *seqCallable) callBinding {
	b := a.bindMemberDispatch(rt, decl)
	b.on = rt
	b.decl = decl
	if b.target != nil {
		b.await = b.target.suspend
	} else {
		b.await = decl.suspend
	}
	return b
}

func (a *seqAnalysis) bindMemberDispatch(rt typeInfo, decl *seqCallable) callBinding {
	switch {
	case decl.private && decl.body != nil:
		return direct(decl, "private member: no other body can run")
	case !decl.overridable() && decl.body != nil:
		switch {
		case decl.owner.kind == "object" || decl.owner.kind == "companion":
			return direct(decl, "member of an object: the receiver is exactly that object")
		case decl.final:
			return direct(decl, "final override: subclasses cannot override it")
		case decl.override || decl.open || decl.abstract:
			return direct(decl, "member of a class that cannot be subclassed")
		}
		return direct(decl, "final member: Kotlin members are final unless open, abstract or override")
	}
	if rt.class != nil && (rt.exact || rt.class.closed()) {
		// An inherited body may be overridden by a supertype outside the
		// selected sources.
		if impl := implementation(rt.class, decl); impl != nil && impl.body != nil && (impl.owner == rt.class || !openWorld(rt.class)) {
			return direct(impl, "the receiver's runtime class is exactly "+rt.class.local)
		}
	}
	root := decl.owner
	if rt.class != nil {
		root = rt.class
	}
	candidates := a.overrides(root, decl)
	switch {
	case decl.owner.kind == "interface":
		return callBinding{dispatch: dispatchInterface, candidates: candidates, evidence: "interface member: the implementation depends on the runtime class"}
	case decl.abstract:
		return callBinding{dispatch: dispatchVirtual, candidates: candidates, evidence: "abstract member: the implementation depends on the runtime class"}
	case decl.body == nil:
		return unresolved("the declaration has no body in the selected sources")
	}
	return callBinding{dispatch: dispatchVirtual, candidates: candidates, evidence: "open member: a subclass may override it"}
}

// lookupTop finds the first nonempty tier of visible top-level functions
// named name (see topTiers). external is an explicit import of a name that
// no selected declaration has.
func (a *seqAnalysis) lookupTop(f *seqFile, name string) (found []*seqCallable, external string) {
	tiers, external := a.topTiers(f, name)
	switch {
	case len(tiers[0]) > 0:
		return tiers[0], ""
	case external != "":
		return nil, external
	case len(tiers[1]) > 0:
		return tiers[1], ""
	}
	return tiers[2], ""
}

// topTiers lists the visible top-level functions named name by tier:
// explicit imports, same package, wildcard imports. external is an explicit
// import of a name that no selected declaration has; it belongs to the first
// tier.
func (a *seqAnalysis) topTiers(f *seqFile, name string) (tiers [3][]*seqCallable, external string) {
	for _, imp := range f.imports {
		if imp.Wildcard || !importBinds(imp, name) {
			continue
		}
		if cs := a.top[imp.Name]; len(cs) > 0 {
			tiers[0] = append(tiers[0], cs...)
		} else {
			external = imp.Name
		}
	}
	tiers[1] = a.top[qualify(f.pkg, name)]
	for _, imp := range f.imports {
		if imp.Wildcard {
			tiers[2] = append(tiers[2], a.top[imp.Name+"."+name]...)
		}
	}
	return tiers, external
}

func (a *seqAnalysis) lookupTopProp(f *seqFile, name string) *seqProp {
	keys := []string{}
	for _, imp := range f.imports {
		if !imp.Wildcard && importBinds(imp, name) {
			keys = append(keys, imp.Name)
		}
	}
	keys = append(keys, qualify(f.pkg, name))
	for _, imp := range f.imports {
		if imp.Wildcard {
			keys = append(keys, imp.Name+"."+name)
		}
	}
	for _, key := range keys {
		if ps := a.topProps[key]; len(ps) == 1 {
			return ps[0]
		}
	}
	return nil
}

func importBinds(imp model.Import, name string) bool {
	if imp.Alias != "" {
		return imp.Alias == name
	}
	return imp.Name == name || strings.HasSuffix(imp.Name, "."+name)
}

// visibleExtensions lists the nonempty tiers of top-level extension functions
// that the name binds in f, as lookupTop: explicit imports by their bound
// name (an `as` alias or the imported name), the same package, then wildcard
// imports. external is an explicit import of the name that no selected
// declaration has: an extension outside the selection that may apply and
// takes precedence over every tier but the explicit one.
func (a *seqAnalysis) visibleExtensions(f *seqFile, name string) (tiers [][]*seqCallable, external string) {
	return extensionTiers(f, name, func(s string) []*seqCallable { return a.extensions[s] }, func(c *seqCallable) string { return c.file.pkg }, a.selectedName)
}

// visibleExtProps lists the tiers of top-level extension properties as
// visibleExtensions does for functions.
func (a *seqAnalysis) visibleExtProps(f *seqFile, name string) (tiers [][]*seqProp, external string) {
	return extensionTiers(f, name, func(s string) []*seqProp { return a.extProps[s] }, func(p *seqProp) string { return p.file.pkg }, a.selectedName)
}

// selectedName reports a selected top-level declaration with the qualified
// name q: a function, property, class or extension.
func (a *seqAnalysis) selectedName(q string) bool {
	if len(a.top[q]) > 0 || len(a.topProps[q]) > 0 || len(a.byQualified[q]) > 0 {
		return true
	}
	simple := q[strings.LastIndexByte(q, '.')+1:]
	return slices.ContainsFunc(a.extensions[simple], func(c *seqCallable) bool { return qualify(c.file.pkg, simple) == q }) ||
		slices.ContainsFunc(a.extProps[simple], func(p *seqProp) bool { return qualify(p.file.pkg, simple) == q })
}

// extensionTiers lists the nonempty tiers of the top-level extensions that
// name binds in f; byName lists the declarations of a simple name, pkg
// gives a declaration's package and selected reports a selected declaration
// of a qualified name. external is an explicit import of the name that
// selects nothing.
func extensionTiers[T any](f *seqFile, name string, byName func(string) []T, pkg func(T) string, selected func(string) bool) (tiers [][]T, external string) {
	var explicit []T
	for _, imp := range f.imports {
		if imp.Wildcard || !importBinds(imp, name) {
			continue
		}
		simple := imp.Name[strings.LastIndexByte(imp.Name, '.')+1:]
		found := false
		for _, c := range byName(simple) {
			if qualify(pkg(c), simple) == imp.Name {
				explicit = append(explicit, c)
				found = true
			}
		}
		if !found && !selected(imp.Name) {
			external = imp.Name
		}
	}
	if len(explicit) > 0 {
		tiers = append(tiers, explicit)
	}
	var local, wildcard []T
	for _, c := range byName(name) {
		switch p := pkg(c); {
		case p == f.pkg:
			local = append(local, c)
		case slices.ContainsFunc(f.imports, func(imp model.Import) bool { return imp.Wildcard && imp.Name == p }):
			wildcard = append(wildcard, c)
		}
	}
	for _, tier := range [][]T{local, wildcard} {
		if len(tier) > 0 {
			tiers = append(tiers, tier)
		}
	}
	return tiers, external
}

// accepts reports how extension ext applies to a receiver of type rt (fitNo,
// fitMaybe or fitYes), and whether rt is the same binding as its declared
// receiver.
func (a *seqAnalysis) accepts(ext *seqCallable, rt typeInfo) (level int, same bool) {
	return a.receiverMatch(ext.file, ext.owner, ext.tparams, ext.receiver, rt)
}

// receiverMatch reports how an extension receiver written as text applies to
// a receiver of type rt, and whether rt is the same binding. Type arguments
// count: a provable mismatch is fitNo, arguments that are not proven fitMaybe.
func (a *seqAnalysis) receiverMatch(f *seqFile, owner *seqClass, tparams map[string]bool, text string, rt typeInfo) (level int, same bool) {
	er := a.resolveType(f, owner, tparams, text)
	if rt.nullable && !er.nullable && er.known() {
		// Only an extension on a nullable type takes a nullable receiver; a
		// smart cast to the non-null type is decided by the caller.
		return fitNo, false
	}
	match, binding := true, false
	switch {
	case er.class != nil && rt.class != nil:
		match, same = isSubclass(rt.class, er.class), rt.class == er.class
		binding = same
	case er.class != nil:
		match = !rt.known()
	case er.external == "kotlin.Any":
		same = rt.external == "kotlin.Any"
	case er.external != "":
		if rt.known() {
			match = rt.external == er.external
			same, binding = match, match
		}
	case er.fnType:
		match = rt.fnType || rt.fn != nil || !rt.known()
	}
	// A type parameter receiver accepts every type.
	if !match {
		return fitNo, false
	}
	level = fitYes
	if binding {
		level = receiverArgsFit(rt.args, er.args)
	} else if slices.ContainsFunc(er.args, func(k string) bool { return !wildcardKey(k) }) {
		// The receiver is a subtype or not known, so how its type arguments
		// map to the declared ones is not proven.
		level = fitMaybe
	}
	if level != fitYes {
		same = false
	}
	return level, same
}

// receiverArgsFit compares the type argument keys of a receiver with those of
// an extension's declared receiver of the same generic type. A declared type
// parameter or star projection takes any argument; distinct final builtins
// never fit; other differences or unknown arguments are not proven.
func receiverArgsFit(at, pt []string) int {
	level := fitYes
	for i, p := range pt {
		if wildcardKey(p) {
			continue
		}
		if len(at) != len(pt) {
			level = fitMaybe
			continue
		}
		x, y := strings.TrimSuffix(at[i], "?"), strings.TrimSuffix(p, "?")
		switch {
		case at[i] == p:
		case finalBuiltins[x] && finalBuiltins[y] && x != y:
			return fitNo
		default:
			level = fitMaybe
		}
	}
	return level
}

// wildcardKey reports a type argument key that any argument fills: a type
// parameter or a star projection.
func wildcardKey(k string) bool {
	return k == "" || k == "*" || strings.Contains(k, genericKey) || strings.Contains(k, "param:")
}

// extension binds an extension call on rt: member extensions of the implicit
// receivers first, innermost first, then the visible top-level extensions.
// found is false when no extension applies.
func (w *walker) extension(rt typeInfo, name string, args argList) (callBinding, bool) {
	if b, ok := w.memberExtension(rt, name, args); ok {
		return b, true
	}
	return w.topExtension(rt, name, args)
}

// noMember reports that no member of rt can win over an extension of name:
// the receiver is the extension's declared receiver and its supertypes are
// all selected (an inherited member outside the selection would shadow the
// extension), or no accessible member applies in a fully selected hierarchy.
func (w *walker) noMember(rt typeInfo, same bool, name string, args argList) bool {
	if rt.class == nil {
		return same
	}
	if openWorld(rt.class) {
		return false
	}
	if same {
		return true
	}
	members, _ := w.chooseOverload(w.accessible(lookupMember(rt.class, name)), args)
	return len(members) == 0
}

// memberExtension binds an extension function declared as a member of an
// implicit receiver, which is dispatched on that receiver.
func (w *walker) memberExtension(rt typeInfo, name string, args argList) (callBinding, bool) {
	uncertain := ""
	for i := len(w.recv) - 1; i >= 0; i-- {
		r := w.recv[i]
		if r.unknown {
			if uncertain == "" {
				uncertain = "an implicit receiver whose type is not known may declare the extension " + name
			}
			continue
		}
		if r.t.class == nil {
			continue
		}
		var fit []*seqCallable
		for _, m := range w.accessible(lookupMemberExt(r.t.class, name)) {
			if level, _ := w.a.accepts(m, rt); level != fitNo && w.fits(m, args) {
				fit = append(fit, m)
			}
		}
		switch len(fit) {
		case 0:
			continue
		case 1:
		default:
			return unresolved("overload not proven: several member extensions apply", fit...), true
		}
		m := fit[0]
		if level, same := w.a.accepts(m, rt); level != fitYes || !w.noMember(rt, same, name, args) {
			return unresolved("member extension: the receiver's type is not proven to be its declared receiver, and a member may win", m), true
		}
		return demoteIf(w.a.bindMember(r.t, m), uncertain), true
	}
	return callBinding{}, false
}

// topExtension binds a call of a visible top-level extension on rt. The
// first tier with an applicable extension wins. An explicit import of the
// name from outside the selection may apply before the selected tiers, so an
// applicable selected extension then stays a candidate.
func (w *walker) topExtension(rt typeInfo, name string, args argList) (callBinding, bool) {
	tiers, external := w.a.visibleExtensions(w.f, name)
	for _, tier := range tiers {
		var candidates []*seqCallable
		for _, ext := range tier {
			if level, _ := w.a.accepts(ext, rt); level != fitNo && w.visible(ext) && w.fits(ext, args) {
				candidates = append(candidates, ext)
			}
		}
		switch len(candidates) {
		case 0:
			continue
		case 1:
		default:
			return unresolved("overload not proven: several extension functions apply", candidates...), true
		}
		c := candidates[0]
		if external != "" {
			return unresolved("extension function: "+external+", imported explicitly from outside the selected sources, may apply instead", c), true
		}
		level, same := w.a.accepts(c, rt)
		if c.body != nil && level == fitYes && w.noMember(rt, same, name, args) {
			b := direct(c, "extension function: statically dispatched on the receiver's declared type")
			b.await = c.suspend
			return b, true
		}
		return unresolved("extension function: the receiver's type is not proven to be its declared receiver, and a member may win", c), true
	}
	return callBinding{}, false
}

// extensionProp finds the extension property name whose receiver applies to
// a receiver of known type rt: a member extension of an implicit receiver,
// innermost first, then the top-level ones tier by tier. certain reports that
// no member property can win over it and that its receiver provably applies;
// dispatch is the receiver its accessors run on: the implicit receiver
// declaring a member extension, rt otherwise. A nullable rt matches only
// extensions on a nullable type.
func (w *walker) extensionProp(rt typeInfo, name string) (p *seqProp, certain bool, dispatch typeInfo) {
	if !rt.known() {
		return nil, false, typeInfo{}
	}
	if p, certain, dispatch, ok := w.memberExtensionProp(rt, name); ok {
		return p, certain, dispatch
	}
	tiers, external := w.a.visibleExtProps(w.f, name)
	for _, tier := range tiers {
		var fit []*seqProp
		for _, q := range tier {
			if level, _ := w.a.receiverMatch(q.file, nil, q.tparams, q.receiver, rt); level != fitNo && (!q.priv || q.file == w.f) {
				fit = append(fit, q)
			}
		}
		switch len(fit) {
		case 0:
			continue
		case 1:
			if external != "" {
				// An explicitly imported extension outside the selection may
				// apply instead.
				return fit[0], false, rt
			}
			return fit[0], w.extPropCertain(fit[0], rt, name), rt
		}
		return nil, false, typeInfo{}
	}
	return nil, false, typeInfo{}
}

// extPropCertain reports that the extension property p provably applies to
// rt and that no member property of rt can win over it: a member property of
// the name competes whatever its visibility, as member functions do in gate.
func (w *walker) extPropCertain(p *seqProp, rt typeInfo, name string) bool {
	level, same := w.a.receiverMatch(p.file, p.owner, p.tparams, p.receiver, rt)
	if level != fitYes {
		return false
	}
	if rt.class == nil {
		return same
	}
	return !openWorld(rt.class) && lookupProp(rt.class, name) == nil
}

// memberExtensionProp finds an extension property declared as a member of an
// implicit receiver, or of its selected supertypes, whose receiver applies
// to rt; the innermost such receiver wins and is the dispatch receiver. An
// implicit receiver of unknown type inside it may declare one too, which
// leaves the result uncertain.
func (w *walker) memberExtensionProp(rt typeInfo, name string) (p *seqProp, certain bool, dispatch typeInfo, ok bool) {
	unknown := false
	for i := len(w.recv) - 1; i >= 0; i-- {
		r := w.recv[i]
		if r.unknown {
			unknown = true
			continue
		}
		if r.t.class == nil {
			continue
		}
		var best *seqProp
		for _, k := range supertypes(r.t.class) {
			for _, q := range k.memberExtProps[name] {
				if !w.canSee(q.priv, q.owner, q.file) {
					continue
				}
				if level, _ := w.a.receiverMatch(q.file, q.owner, q.tparams, q.receiver, rt); level == fitNo {
					continue
				}
				if best == nil || k != best.owner && isSubclass(k, best.owner) {
					best = q
				}
			}
		}
		if best != nil {
			return best, !unknown && w.extPropCertain(best, rt, name), r.t, true
		}
	}
	return nil, false, typeInfo{}, false
}

// visible reports whether the caller may call m: a private member only
// inside its class and the classes nested in it (a companion's also in the
// class holding it), a private top-level function only in its file, and a
// protected member only inside a subclass of its class.
func (w *walker) visible(m *seqCallable) bool {
	return w.canSee(m.private, m.owner, m.file) && (!m.protected || w.inSubclassOf(m.owner))
}

// inSubclassOf reports a caller declared inside a subclass of owner, or
// inside a class nested in one.
func (w *walker) inSubclassOf(owner *seqClass) bool {
	if owner == nil {
		return false
	}
	for k := w.c.owner; k != nil; {
		if isSubclass(k, owner) {
			return true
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
	return false
}

// canSee applies the visibility rule of visible to a declaration of owner in
// file f, private or not; properties follow it too.
func (w *walker) canSee(private bool, owner *seqClass, f *seqFile) bool {
	if !private {
		return true
	}
	if owner == nil {
		return f == w.f
	}
	scope := owner
	if scope.kind == "companion" && scope.outer != nil {
		scope = scope.outer
	}
	for k := w.c.owner; k != nil; {
		if k == owner || k == scope {
			return true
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
	return false
}

// accessible drops the declarations the caller may not call.
func (w *walker) accessible(decls []*seqCallable) []*seqCallable {
	if !slices.ContainsFunc(decls, func(m *seqCallable) bool { return !w.visible(m) }) {
		return decls
	}
	var result []*seqCallable
	for _, m := range decls {
		if w.visible(m) {
			result = append(result, m)
		}
	}
	return result
}

// bindArgs maps every value argument to the index of the parameter it fills
// and reports whether c applies by arity, named arguments, defaults, vararg
// and a trailing lambda.
func bindArgs(c *seqCallable, args argList) ([]int, bool) {
	params := c.params
	filled := make([]bool, len(params))
	slots := make([]int, len(args.values))
	pos := 0
	for i := range args.values {
		if name := args.names[i]; name != "" {
			idx := slices.IndexFunc(params, func(p seqParam) bool { return p.name == name })
			// A spread argument fills only a vararg parameter.
			if idx < 0 || filled[idx] && !params[idx].vararg || args.isSpread(i) && !params[idx].vararg {
				return nil, false
			}
			filled[idx], slots[i] = true, idx
			// A named argument in its own position lets positional arguments
			// follow it.
			pos = idx
			if !params[idx].vararg {
				pos++
			}
			continue
		}
		if pos >= len(params) || args.isSpread(i) && !params[pos].vararg {
			return nil, false
		}
		filled[pos], slots[i] = true, pos
		if !params[pos].vararg {
			pos++
		}
	}
	if args.lambda != nil {
		last := len(params) - 1
		if last < 0 || filled[last] && !params[last].vararg {
			return nil, false
		}
		// Whether the last parameter's type takes a lambda is decided by
		// lambdaFits.
		filled[last] = true
	}
	for i, p := range params {
		if !filled[i] && !p.hasDefault && !p.vararg {
			return nil, false
		}
	}
	return slots, true
}

// literalTypes are the Kotlin types each literal kind can initialize.
var literalTypes = map[string][]string{
	"integer_literal":   {"Int", "Long", "Short", "Byte", "UInt", "ULong"},
	"long_literal":      {"Long"},
	"real_literal":      {"Double"},
	"string_literal":    {"String", "CharSequence"},
	"boolean_literal":   {"Boolean"},
	"character_literal": {"Char"},
	"hex_literal":       {"Int", "Long", "Short", "Byte"},
	"bin_literal":       {"Int", "Long", "Short", "Byte"},
}

// finalBuiltins are Kotlin types that no selected class extends and that a
// value of another type cannot be smart cast to.
var finalBuiltins = map[string]bool{
	"kotlin.Int": true, "kotlin.Long": true, "kotlin.Short": true, "kotlin.Byte": true, "kotlin.Double": true, "kotlin.Float": true,
	"kotlin.String": true, "kotlin.Boolean": true, "kotlin.Char": true, "kotlin.UInt": true, "kotlin.ULong": true,
	"kotlin.UShort": true, "kotlin.UByte": true, "kotlin.Unit": true,
}

// fits reports whether a call with args applies to c: the call syntax
// (infix, operator), the argument-to-parameter mapping, and the argument
// types of every positional and named argument.
func (w *walker) fits(c *seqCallable, args argList) bool { return w.fitLevel(c, args) != fitNo }

// Applicability levels of a call: a proven mismatch, a fit that depends on a
// smart cast or a type argument the walker does not prove, and a proven fit.
const (
	fitNo = iota
	fitMaybe
	fitYes
)

// fitLevel is how well a call with args applies to c, as fits decides it.
func (w *walker) fitLevel(c *seqCallable, args argList) int {
	if args.infix && !c.infix || args.operator && !c.operator {
		return fitNo
	}
	slots, ok := bindArgs(c, args)
	if !ok {
		return fitNo
	}
	level := fitYes
	for i, v := range args.values {
		p := c.params[slots[i]]
		fit := w.accepts(c, p, v)
		if v.Kind() == "lambda_literal" || v.Kind() == "anonymous_function" {
			// A lambda in parentheses converts like a trailing one.
			fit = w.lambdaFits(c, p)
		}
		if args.isSpread(i) {
			fit = w.spreadFits(c, p, v)
		}
		if level = min(level, fit); level == fitNo {
			return fitNo
		}
	}
	if args.lambda != nil {
		level = min(level, w.lambdaFits(c, c.params[len(c.params)-1]))
	}
	return level
}

// primitiveArrays maps the Kotlin primitive array types to their element
// types.
var primitiveArrays = map[string]string{
	"kotlin.IntArray": "kotlin.Int", "kotlin.LongArray": "kotlin.Long", "kotlin.ShortArray": "kotlin.Short", "kotlin.ByteArray": "kotlin.Byte",
	"kotlin.DoubleArray": "kotlin.Double", "kotlin.FloatArray": "kotlin.Float", "kotlin.CharArray": "kotlin.Char", "kotlin.BooleanArray": "kotlin.Boolean",
	"kotlin.UIntArray": "kotlin.UInt", "kotlin.ULongArray": "kotlin.ULong", "kotlin.UShortArray": "kotlin.UShort", "kotlin.UByteArray": "kotlin.UByte",
}

// spreadFits reports whether the spread argument *v can fill the vararg
// parameter p of c: a primitive array spreads only into a vararg of its
// element type. Other arrays are accepted, as unknown types are.
func (w *walker) spreadFits(c *seqCallable, p seqParam, v *sitter.Node) int {
	at := w.typeOf(v)
	element, ok := primitiveArrays[at.external]
	if !ok || at.class != nil {
		return fitYes
	}
	pt := w.a.resolveType(c.file, c.owner, c.tparams, p.typ)
	if pt.class != nil || finalBuiltins[pt.external] {
		return fitIf(pt.external == element)
	}
	return fitYes
}

// samTypes are external single-abstract-method interfaces that a lambda
// converts to.
var samTypes = map[string]bool{"java.lang.Runnable": true, "java.util.concurrent.Callable": true, "java.util.Comparator": true}

// lambdaFits reports whether a trailing lambda can fill parameter p of c. A
// function type, a type parameter or Any takes it, a selected fun interface
// or a known SAM interface by SAM conversion; a final builtin or another
// selected class never does. Any other type may be a SAM interface, which is
// not proven.
func (w *walker) lambdaFits(c *seqCallable, p seqParam) int {
	if p.fnType() || p.typ == "" || c.tparams[relations.Base(strings.TrimSuffix(p.typ, "?"))] {
		return fitYes
	}
	t := w.a.resolveType(c.file, c.owner, c.tparams, p.typ)
	switch {
	case t.fnType:
		return fitYes
	case t.class != nil:
		return fitIf(t.class.kind == "interface" && t.class.funIface)
	case t.external == "":
		return fitMaybe
	case finalBuiltins[t.external]:
		return fitNo
	case t.external == "kotlin.Any" || samTypes[t.external[strings.IndexByte(t.external, '?')+1:]]:
		return fitYes
	}
	return fitMaybe
}

func fitIf(ok bool) int {
	if ok {
		return fitYes
	}
	return fitNo
}

// accepts reports whether parameter p of c can take argument v. It rejects
// only provable mismatches. A nullable argument fits a non-null parameter
// only through a smart cast, and type arguments that are not proven equal
// may not fit; both give fitMaybe. Other unknown types are accepted.
func (w *walker) accepts(c *seqCallable, p seqParam, v *sitter.Node) int {
	pt := w.a.resolveType(c.file, c.owner, c.tparams, p.typ)
	if v.Kind() == "null" || w.f.text(v) == "null" {
		return fitIf(pt.nullable || !pt.known())
	}
	if kinds, ok := literalTypes[v.Kind()]; ok {
		if v.Kind() == "real_literal" {
			kinds = []string{literalKind(w.f, v)}
		}
		switch {
		case pt.class != nil:
			return fitNo
		case strings.HasPrefix(pt.external, "kotlin."):
			name := strings.TrimPrefix(pt.external, "kotlin.")
			return fitIf(slices.Contains(kinds, name) || name == "Any" || name == "Comparable" || name == "Number" && v.Kind() != "string_literal" && v.Kind() != "boolean_literal")
		}
		return fitYes
	}
	at := w.typeOf(v)
	level := fitYes
	if at.nullable && !pt.nullable && at.known() && pt.known() {
		// Only a stable value can be smart cast to the non-null type; the
		// result of a call or another expression cannot.
		if !smartCastable(v) {
			return fitNo
		}
		level = fitMaybe
	}
	if !classFits(at, pt) {
		return fitNo
	}
	if at.class != nil && at.class == pt.class || at.class == nil && pt.class == nil && at.external != "" && at.external == pt.external {
		level = min(level, typeArgsFit(at.args, pt.args))
	}
	return level
}

// smartCastable reports an argument that a null check can smart cast: a
// local, a parameter or a property read.
func smartCastable(v *sitter.Node) bool {
	switch v.Kind() {
	case "simple_identifier", "navigation_expression", "this_expression":
		return true
	case "parenthesized_expression":
		return smartCastable(firstNamed(v))
	}
	return false
}

// classFits reports whether a value of type at may be passed for type pt,
// ignoring nullability and type arguments.
func classFits(at, pt typeInfo) bool {
	switch {
	case at.class != nil && pt.class != nil:
		if isSubclass(at.class, pt.class) || openWorld(at.class) {
			return true
		}
		// A smart cast may narrow the argument to a subtype of its declared
		// type, so only unrelated classes are a proven mismatch; an exact or
		// closed class has no other subtype.
		if at.exact || at.class.closed() {
			return false
		}
		return isSubclass(pt.class, at.class) ||
			at.class.kind == "interface" || pt.class.kind == "interface"
	case at.class != nil:
		return !finalBuiltins[pt.external]
	case pt.class != nil:
		return !finalBuiltins[at.external]
	case finalBuiltins[at.external] && finalBuiltins[pt.external]:
		return at.external == pt.external
	}
	return true
}

// typeArgsFit compares the type argument keys of an argument and a parameter
// of one generic type. Distinct final builtin arguments never fit, under any
// variance; arguments that are not proven equal may.
func typeArgsFit(at, pt []string) int {
	if len(pt) == 0 {
		return fitYes
	}
	if len(at) != len(pt) {
		return fitMaybe
	}
	level := fitYes
	for i := range pt {
		x, y := strings.TrimSuffix(at[i], "?"), strings.TrimSuffix(pt[i], "?")
		switch {
		case at[i] == pt[i]:
		case finalBuiltins[x] && finalBuiltins[y] && x != y:
			return fitNo
		default:
			level = fitMaybe
		}
	}
	return level
}

// memberOrExtension binds the applicable member overloads fit of decls on rt.
// When none of them fits provably, a smart cast or a type argument decides
// whether the member applies; if an extension applies too, the call stays
// unresolved with both.
func (w *walker) memberOrExtension(rt typeInfo, decls, fit []*seqCallable, name string, args argList) callBinding {
	if !slices.ContainsFunc(fit, func(m *seqCallable) bool { return w.fitLevel(m, args) == fitYes }) {
		if b, ok := w.extension(rt, name, args); ok {
			return unresolved("argument types not proven: a smart cast or a type argument decides between the member and an extension",
				append(slices.Clone(fit), bindingDecls(b)...)...)
		}
	}
	return w.bindFit(rt, decls, fit)
}

// bindingDecls lists the declarations a binding names: its target, its
// declaration and its candidates.
func bindingDecls(b callBinding) []*seqCallable {
	var result []*seqCallable
	for _, c := range append([]*seqCallable{b.target, b.decl}, b.candidates...) {
		if c != nil && !slices.Contains(result, c) {
			result = append(result, c)
		}
	}
	return result
}

// dupOperators lists the operator members named name of every selected
// declaration sharing the qualified name of rt's class.
func (a *seqAnalysis) dupOperators(rt typeInfo, name string) []*seqCallable {
	var ops []*seqCallable
	for _, k := range a.byQualified[rt.class.qualified] {
		for _, m := range lookupMember(k, name) {
			if m.operator || m.override {
				ops = append(ops, m)
			}
		}
	}
	return ops
}

// numericBuiltins are the Kotlin number types, whose arithmetic and
// comparison operators are members.
var numericBuiltins = map[string]bool{
	"kotlin.Int": true, "kotlin.Long": true, "kotlin.Short": true, "kotlin.Byte": true, "kotlin.Double": true, "kotlin.Float": true,
	"kotlin.UInt": true, "kotlin.ULong": true, "kotlin.UShort": true, "kotlin.UByte": true,
}

var numericOperators = map[string]bool{
	"plus": true, "minus": true, "times": true, "div": true, "rem": true, "compareTo": true, "rangeTo": true, "rangeUntil": true,
	"unaryMinus": true, "unaryPlus": true, "inc": true, "dec": true,
}

var charOperators = map[string]bool{"plus": true, "minus": true, "compareTo": true, "rangeTo": true, "rangeUntil": true, "inc": true, "dec": true}

// builtinOperator reports whether a member operator of a builtin type rt
// applies to the operands, which then shadows every extension; sure is false
// when an operand's type is not known.
func (w *walker) builtinOperator(rt typeInfo, name string, values []*sitter.Node) (member, sure bool) {
	var operand func(string) bool
	switch {
	case numericBuiltins[rt.external] && numericOperators[name]:
		operand = func(t string) bool { return numericBuiltins[t] }
	case rt.external == "kotlin.Char" && charOperators[name]:
		operand = func(t string) bool { return t == "kotlin.Char" || numericBuiltins[t] }
	case rt.external == "kotlin.String" && name == "plus":
		// String.plus takes Any?.
		return true, true
	case rt.external == "kotlin.String" && name == "compareTo":
		operand = func(t string) bool { return t == "kotlin.String" }
	case rt.external == "kotlin.String" && name == "get":
		operand = func(t string) bool { return t == "kotlin.Int" }
	case rt.external == "kotlin.Boolean" && (name == "not" || name == "compareTo"):
		operand = func(t string) bool { return t == "kotlin.Boolean" }
	default:
		return false, false
	}
	sure = true
	for _, v := range values {
		t := w.typeOf(v)
		switch {
		case !t.known() || t.nullable:
			sure = false
		case !operand(t.external):
			return false, false
		}
	}
	return true, sure
}

// chooseOverload narrows decls to those a call applies to; ok reports a
// unique one.
func (w *walker) chooseOverload(decls []*seqCallable, args argList) (fit []*seqCallable, ok bool) {
	for _, c := range decls {
		if w.fits(c, args) {
			fit = append(fit, c)
		}
	}
	return fit, len(fit) == 1
}

// receiverFor is the implicit receiver of a value of type t.
func receiverFor(t typeInfo, label string) receiver {
	return receiver{t: t, label: label, unknown: t.class == nil && knownMembers[t.external] == nil}
}

// functionReceiver is the implicit receiver that a lambda of the function
// type text adds: nil for a function type without receiver, the receiver of
// R.() -> T, and an unknown receiver when the type is not a known function
// type. Typealiases are expanded.
func (a *seqAnalysis) functionReceiver(f *seqFile, owner *seqClass, tparams map[string]bool, text, label string) *receiver {
	for depth := 0; depth < 8; depth++ {
		text = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text), "suspend "))
		if strings.HasPrefix(text, "(") && strings.HasSuffix(text, ")?") {
			text = strings.TrimSpace(strings.TrimPrefix(text[1:len(text)-2], "suspend "))
		}
		if functionTypeText(text) {
			if strings.HasPrefix(text, "(") {
				return nil
			}
			dot := strings.Index(text, ".(")
			if dot < 0 {
				break
			}
			r := receiverFor(a.resolveType(f, owner, tparams, text[:dot]), label)
			return &r
		}
		scope := f.scope
		if owner != nil {
			scope = owner.model
		}
		q, ok := a.index.Alias(scope, relations.Base(strings.TrimSpace(strings.TrimSuffix(text, "?"))), relations.Field)
		if !ok {
			break
		}
		target, ok := a.aliases[q]
		if !ok {
			break
		}
		f, owner, tparams, text = target.file, nil, nil, target.text
	}
	return &receiver{unknown: true, label: label}
}

// classInfo is a class used by name; dup marks a qualified name with several
// selected declarations.
func (a *seqAnalysis) classInfo(c *seqClass) typeInfo {
	return typeInfo{class: c, exact: true, static: true, dup: c.enclosing == nil && len(a.byQualified[c.qualified]) > 1}
}

// staticHolder is the object holding the members of a static receiver: the
// object or companion itself, or the class's companion.
func staticHolder(t typeInfo) *seqClass {
	switch {
	case t.class == nil || t.dup:
		return nil
	case t.class.kind == "object" || t.class.kind == "companion":
		return t.class
	}
	return t.class.companion
}
