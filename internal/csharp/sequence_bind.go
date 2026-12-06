package csharp

import (
	"cmp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// typeInfo is what the source proves about an expression's type: a selected
// declaration, an external spelling, or nothing.
type typeInfo struct {
	decl   *seqType
	text   string
	static bool // the expression names the type itself
	// at resolves names inside text, such as a task's result type, where
	// text is spelled; zero means the walker's own callable.
	at typeContext
}

// typeContext is where a type spelling is resolved.
type typeContext struct {
	scope  *seqScope
	owner  *seqType
	method *seqMethod
}

func (t typeInfo) known() bool { return t.decl != nil || t.text != "" }

type argInfo struct {
	typ        typeInfo
	mod, name  string
	positional bool
}

// binding is the proof state of one call: chosen is the overload winner, target
// is set only when that declaration is the statically selected body.
type binding struct {
	chosen     *seqMethod
	target     *seqMethod
	candidates []*seqMethod
	dispatch   string
	evidence   string
}

var predefinedTypes = map[string]string{
	"String": "string", "Int32": "int", "Int64": "long", "Int16": "short", "Boolean": "bool", "Object": "object",
	"Double": "double", "Single": "float", "Decimal": "decimal", "Char": "char", "Byte": "byte", "UInt32": "uint",
	"UInt64": "ulong", "SByte": "sbyte", "UInt16": "ushort",
}

// normalizeType spells a type for identity comparison.
func normalizeType(text string) string {
	text = strings.ReplaceAll(strings.TrimSpace(text), " ", "")
	text = strings.TrimPrefix(text, "global::")
	text = strings.TrimPrefix(text, "System.")
	text = strings.TrimSuffix(text, "?")
	if alias, ok := predefinedTypes[text]; ok {
		return alias
	}
	return text
}

// typeSegments splits a type spelling into dot segments carrying the
// backtick arity of the class diagram convention, e.g. Outer<int>.Inner.
func typeSegments(text string) ([]string, bool) {
	text = strings.TrimSpace(text)
	for strings.HasSuffix(text, "?") {
		text = strings.TrimSpace(strings.TrimSuffix(text, "?"))
	}
	text = strings.TrimPrefix(text, "global::")
	if text == "" || strings.ContainsAny(text, "[(*") {
		return nil, false
	}
	var segments []string
	start, depth, commas, generic := 0, 0, 0, false
	flush := func(end int) {
		name := strings.TrimSpace(text[start:end])
		if cut := strings.IndexByte(name, '<'); cut >= 0 {
			name = strings.TrimSpace(name[:cut])
		}
		if generic {
			name += "`" + strconv.Itoa(commas+1)
		}
		segments = append(segments, name)
		commas, generic = 0, false
	}
	for i := 0; i < len(text); i++ {
		switch c := text[i]; {
		case c == '<':
			depth++
			generic = true
		case c == '>':
			depth--
		case c == ',' && depth == 1:
			commas++
		case c == '.' && depth == 0:
			flush(i)
			start = i + 1
		}
	}
	flush(len(text))
	return segments, true
}

// lookupType returns the one selected-source declaration a type spelling
// names in scope, or nil when it is external, generic, or ambiguous.
func (a *seqAnalysis) lookupType(text string, scope *seqScope, owner *seqType, m *seqMethod) *seqType {
	segments, ok := typeSegments(text)
	if !ok {
		return nil
	}
	if len(segments) == 1 {
		if m != nil && slices.Contains(m.tparams, segments[0]) {
			return nil
		}
		for o := owner; o != nil; o = o.outer {
			if o.tparams[segments[0]] {
				return nil
			}
		}
	}
	joined := strings.Join(segments, ".")
	pick := func(key string) (*seqType, bool) {
		t := a.typeKey(scope.comp, key)
		return t, t != nil
	}
	for o := owner; o != nil; o = o.outer {
		if t, ok := pick(o.key + "." + joined); ok {
			return validType(t)
		}
	}
	for level := scope; level != nil; level = level.outer {
		if t, ok := pick(qualify(level.ns, joined)); ok {
			return validType(t)
		}
		found, ambiguous := a.importedType(level.usings, segments, joined, scope.comp)
		if level.outer == nil {
			global, conflict := a.importedType(scope.comp.globals, segments, joined, scope.comp)
			ambiguous = ambiguous || conflict || (found != nil && global != nil && found != global)
			if found == nil {
				found = global
			}
		}
		if ambiguous || found != nil {
			if ambiguous {
				return nil
			}
			return validType(found)
		}
		if level.outer != nil && opaqueImport(level.usings, segments[0], scope.comp) {
			return nil
		}
	}
	return nil
}

// opaqueImport reports whether a using directive of an inner scope may supply
// the name from outside the selected sources, which would shadow every outer
// declaration: an alias of that name, or an import of a namespace or type that
// declares no selected type.
func opaqueImport(usings []seqUsing, name string, comp *seqComp) bool {
	return slices.ContainsFunc(usings, func(u seqUsing) bool {
		switch {
		case u.alias != "":
			return u.alias == name
		case u.static:
			return comp.typeNamed(u.name) == nil
		}
		return !comp.declaresNamespace(u.name)
	})
}

// importedType finds a type through using directives; using static imports
// the nested types of its type.
func (a *seqAnalysis) importedType(usings []seqUsing, segments []string, joined string, comp *seqComp) (*seqType, bool) {
	var found *seqType
	for _, u := range usings {
		var key string
		switch {
		case u.alias != "":
			if segments[0] != u.alias {
				continue
			}
			key = strings.Join(append([]string{u.name}, segments[1:]...), ".")
		default:
			key = u.name + "." + joined
		}
		if t := a.typeKey(comp, key); t != nil {
			if found != nil && found != t {
				return nil, true
			}
			found = t
		}
	}
	return found, false
}

// nestedType finds the type name nested in t or inherited from its base
// classes, each looked up in its declaring compilation, so a same-named
// enclosing type of another project never supplies it.
func (a *seqAnalysis) nestedType(t *seqType, name string) *seqType {
	segments, ok := typeSegments(name)
	if !ok || len(segments) != 1 {
		return nil
	}
	return validType(a.inheritedNested(t, segments[0]))
}

// inheritedNested is the declaration of the nested key segment in t or its
// base classes, duplicates included.
func (a *seqAnalysis) inheritedNested(t *seqType, segment string) *seqType {
	seen := map[*seqType]bool{}
	for cur := t; cur != nil && !seen[cur]; cur = a.baseClass(cur) {
		seen[cur] = true
		if nested := cur.comp.types[cur.key+"."+segment]; nested != nil {
			return nested
		}
		if cur.openBase {
			return nil
		}
	}
	return nil
}

// typeKey returns the declaration a qualified key names for comp. A key whose
// prefix names a declaration is looked up in that declaration and its base
// classes, so a same-named enclosing type of another project never supplies
// the nested type.
func (a *seqAnalysis) typeKey(comp *seqComp, key string) *seqType {
	if i := strings.LastIndexByte(key, '.'); i >= 0 {
		if outer := a.typeKey(comp, key[:i]); outer != nil && !outer.dup {
			return a.inheritedNested(outer, key[i+1:])
		}
	}
	return comp.typeNamed(key)
}

func validType(t *seqType) *seqType {
	if t == nil || t.dup {
		return nil
	}
	return t
}

func (a *seqAnalysis) resolveBases(t *seqType) {
	if t.resolvedBases {
		return
	}
	t.resolvedBases = true
	for _, b := range t.bases {
		d := a.lookupType(b.text, b.scope, t.outer, nil)
		switch {
		case d == nil:
			// Only the first entry can name a base class; structs have none.
			t.openBase = t.openBase || t.kind == "interface" || b.first && t.kind != "struct" && t.kind != "enum"
		case d == t:
		case d.kind == "interface":
			t.ifaces = append(t.ifaces, d)
		case t.kind != "interface" && t.base == nil:
			t.base = d
		}
	}
}

func (a *seqAnalysis) baseClass(t *seqType) *seqType {
	a.resolveBases(t)
	return t.base
}

const incompleteLookup = "member lookup is incomplete: a base type is not resolved in selected sources"

// openLookup reports whether member lookup on t can reach a base type that the
// selected sources do not declare. Lookup on a class follows its base classes
// only, never its interfaces; lookup on an interface follows every base.
func (a *seqAnalysis) openLookup(t *seqType) bool {
	if t.kind == "interface" {
		return slices.ContainsFunc(a.related(t), func(r *seqType) bool { return r.openBase })
	}
	seen := map[*seqType]bool{}
	for cur := t; cur != nil && !seen[cur]; cur = a.baseClass(cur) {
		seen[cur] = true
		if cur.openBase {
			return true
		}
	}
	return false
}

// derives reports whether t is, or inherits from or implements, target.
func (a *seqAnalysis) derives(t, target *seqType, seen map[*seqType]bool) bool {
	if t == target {
		return true
	}
	if seen[t] {
		return false
	}
	seen[t] = true
	a.resolveBases(t)
	if t.base != nil && a.derives(t.base, target, seen) {
		return true
	}
	for _, i := range t.ifaces {
		if a.derives(i, target, seen) {
			return true
		}
	}
	return false
}

// related lists t and the declarations it inherits from, base class first.
func (a *seqAnalysis) related(t *seqType) []*seqType {
	var result []*seqType
	seen := map[*seqType]bool{}
	queue := []*seqType{t}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if seen[cur] {
			continue
		}
		seen[cur] = true
		result = append(result, cur)
		a.resolveBases(cur)
		if cur.base != nil {
			queue = append(queue, cur.base)
		}
		queue = append(queue, cur.ifaces...)
	}
	return result
}

// findMethods unites the methods named name along the inheritance of t. A
// base declaration with the signature of an earlier one is hidden by it.
func (a *seqAnalysis) findMethods(t *seqType, name string) []*seqMethod {
	var result []*seqMethod
	signatures := map[string]bool{}
	for _, cur := range a.related(t) {
		for _, m := range cur.methods[name] {
			if sig := rawSignature(m); !signatures[sig] || cur == t {
				signatures[sig] = true
				result = append(result, m)
			}
		}
	}
	return result
}

func (a *seqAnalysis) findMember(t *seqType, name string) (*seqMember, *seqType) {
	for _, cur := range a.related(t) {
		if m := cur.members[name]; m != nil {
			return m, cur
		}
	}
	return nil, nil
}

// applicable reports whether m accepts the arguments by count, names and
// modifiers; skip drops the receiver parameter of an extension method.
func applicable(m *seqMethod, args []argInfo, typeArgs, skip int) bool {
	if typeArgs > 0 && typeArgs != len(m.tparams) {
		return false
	}
	params := m.params[skip:]
	required, variadic := 0, false
	for _, p := range params {
		switch {
		case p.params:
			variadic = true
		case !p.optional:
			required++
		}
	}
	if len(args) > len(params) && !variadic || len(args) < required {
		return false
	}
	for i, arg := range args {
		if arg.name != "" {
			if !slices.ContainsFunc(params, func(p seqParam) bool { return p.name == arg.name }) {
				return false
			}
			continue
		}
		if i < len(params) && !params[i].params && arg.mod != params[i].mod && !(params[i].mod == "in" && arg.mod == "") {
			return false
		}
	}
	return true
}

// exact reports whether every argument is proven identical to its parameter.
func exact(m *seqMethod, args []argInfo, skip int) bool {
	params := m.params[skip:]
	if len(args) != len(params) {
		return false
	}
	for i, arg := range args {
		p := params[i]
		if arg.name != "" || p.params || !arg.typ.known() {
			return false
		}
		if p.resolvedDeclaration != nil {
			if arg.typ.decl != p.resolvedDeclaration {
				return false
			}
		} else if arg.typ.decl != nil || normalizeType(arg.typ.text) != normalizeType(p.typ) {
			return false
		}
	}
	return true
}

// incompatible rules out positional conversions that cannot exist between
// these built-in types. Other mismatches may have implicit conversions.
func incompatible(m *seqMethod, args []argInfo, skip int) bool {
	params := m.params[skip:]
	for _, arg := range args {
		if arg.name != "" {
			return false
		}
	}
	for i, arg := range args {
		if i >= len(params) || params[i].params {
			break
		}
		p := params[i]
		if arg.typ.decl == nil && p.resolvedDeclaration == nil &&
			(arg.typ.text == "int" && p.typ == "string" || arg.typ.text == "string" && p.typ == "int") {
			return true
		}
	}
	return false
}

// selectOverload chooses the one applicable overload the arguments prove.
func selectOverload(list []*seqMethod, args []argInfo, typeArgs, skip int) binding {
	var candidates []*seqMethod
	for _, m := range list {
		if len(m.params) >= skip && applicable(m, args, typeArgs, skip) && !incompatible(m, args, skip) {
			candidates = append(candidates, m)
		}
	}
	if len(candidates) == 0 {
		return binding{dispatch: "unresolved", evidence: "no overload is applicable by argument shape or known types"}
	}
	var winners []*seqMethod
	for _, m := range candidates {
		if exact(m, args, skip) {
			winners = append(winners, m)
		}
	}
	if len(winners) == 1 {
		return binding{chosen: winners[0], evidence: "exact static overload: every argument type is identical to its parameter"}
	}
	return binding{dispatch: "unresolved", candidates: candidates, evidence: "unsupported overload conversion: " + strconv.Itoa(len(candidates)) + " overloads apply and the argument types do not prove one"}
}

// selectMemberOverload stops at the first class with a potentially applicable
// overload. Overrides supply bodies for inherited slots, not new overloads.
func (a *seqAnalysis) selectMemberOverload(recv *seqType, name string, typeArgs int, args []argInfo) binding {
	if recv.kind == "interface" {
		return selectOverload(a.findMethods(recv, name), args, typeArgs, 0)
	}
	seen := map[*seqType]bool{}
	for t := recv; t != nil && !seen[t]; t = a.baseClass(t) {
		seen[t] = true
		var methods []*seqMethod
		for _, m := range t.methods[name] {
			if !m.mods["override"] {
				methods = append(methods, m)
			}
		}
		b := selectOverload(methods, args, typeArgs, 0)
		if b.chosen != nil {
			for derived := recv; derived != t; derived = a.baseClass(derived) {
				var unproven []*seqMethod
				for _, m := range derived.methods[name] {
					if !m.mods["override"] {
						continue
					}
					switch same, proven := overridesSlot(m, b.chosen); {
					case same:
						b.chosen = m
						return b
					case !proven:
						unproven = append(unproven, m)
					}
				}
				if len(unproven) != 0 {
					return binding{dispatch: "unresolved", candidates: append(unproven, b.chosen), evidence: "override slot is not proven: parameter types of " + derived.key + "." + name + " and " + t.key + "." + name + " are neither identical nor provably distinct"}
				}
			}
			return b
		}
		if len(b.candidates) != 0 {
			return b
		}
	}
	return selectOverload(nil, args, typeArgs, 0)
}

// overridesSlot compares the parameters of override o and method m by the
// identities each resolves in its own declaration's scope, so spellings from
// different projects or usings still match. proven is false when a pair is
// neither identical nor provably distinct.
func overridesSlot(o, m *seqMethod) (same, proven bool) {
	if len(o.tparams) != len(m.tparams) || len(o.params) != len(m.params) {
		return false, true
	}
	proven = true
	for i, p := range o.params {
		q := m.params[i]
		switch {
		case p.mod != q.mod:
			return false, true
		case nullable(p.typ) != nullable(q.typ):
			// T? is Nullable<T> for a value type, an annotation otherwise.
			if d := cmp.Or(p.resolvedDeclaration, q.resolvedDeclaration); d != nil && (d.kind == "struct" || d.kind == "enum") || valueBuiltin(p.typ) || valueBuiltin(q.typ) {
				return false, true
			}
			proven = false
		case p.resolvedDeclaration != nil || q.resolvedDeclaration != nil:
			switch {
			case p.resolvedDeclaration == q.resolvedDeclaration:
			case p.resolvedDeclaration != nil && q.resolvedDeclaration != nil, builtinType(p.typ) || builtinType(q.typ):
				return false, true
			default:
				proven = false
			}
		case normalizeType(p.typ) == normalizeType(q.typ):
		case slices.Index(o.tparams, strings.TrimSpace(p.typ)) >= 0 && slices.Index(o.tparams, strings.TrimSpace(p.typ)) == slices.Index(m.tparams, strings.TrimSpace(q.typ)):
		case builtinType(p.typ) && builtinType(q.typ):
			return false, true
		default:
			proven = false
		}
	}
	return proven, proven
}

// builtinType reports whether a spelling names a predefined type or an array
// of one, which no selected declaration or alias can stand for.
func builtinType(text string) bool {
	text = normalizeType(text)
	for strings.HasSuffix(text, "[]") {
		text = normalizeType(strings.TrimSuffix(text, "[]"))
	}
	_, ok := builtinNames[text]
	return ok
}

func nullable(text string) bool {
	return strings.HasSuffix(strings.TrimSpace(text), "?")
}

// valueBuiltin reports whether a spelling, without a nullable suffix, names
// a predefined value type.
func valueBuiltin(text string) bool {
	text = normalizeType(text)
	return text != "string" && text != "object" && !strings.Contains(text, "[") && builtinType(text)
}

var builtinNames = func() map[string]struct{} {
	names := map[string]struct{}{}
	for _, name := range predefinedTypes {
		names[name] = struct{}{}
	}
	return names
}()

// bindMethod binds a call of name on a receiver whose type is a selected
// declaration. base is an explicit base.M() call.
func (a *seqAnalysis) bindMethod(recv typeInfo, name string, typeArgs int, args []argInfo, base bool, scope *seqScope) binding {
	if recv.decl == nil {
		return unboundReceiver(recv)
	}
	if recv.decl.delegate && name == "Invoke" {
		return binding{dispatch: "delegate", evidence: "delegate invocation; the invoked body is not statically known"}
	}
	b := a.selectMemberOverload(recv.decl, name, typeArgs, args)
	// A proven overload of a class hides every overload of its base classes,
	// so it stays proven below an unresolved base class.
	if a.openLookup(recv.decl) && (b.chosen == nil || recv.decl.kind == "interface") {
		if b.chosen != nil {
			b.candidates = append(b.candidates, b.chosen)
		}
		return binding{dispatch: "unresolved", candidates: a.callableOnly(b.candidates), evidence: incompleteLookup}
	}
	if b.chosen == nil && len(b.candidates) == 0 {
		if ext, ok := a.bindExtension(recv, name, typeArgs, args, scope); ok {
			return ext
		}
		if len(a.findMethods(recv.decl, name)) == 0 {
			return binding{dispatch: "unresolved", evidence: "no source method " + name + " on " + recv.decl.key}
		}
	}
	if b.chosen == nil {
		b.candidates = a.callableOnly(b.candidates)
		return b
	}
	return a.classify(recv, b, base)
}

func unboundReceiver(recv typeInfo) binding {
	switch {
	case normalizeType(recv.text) == "dynamic":
		return binding{dispatch: "dynamic", evidence: "dynamic receiver; the target is resolved at run time"}
	case recv.text != "":
		return binding{dispatch: "external", evidence: "receiver type " + recv.text + " does not resolve to a selected-source declaration in this scope or project"}
	}
	return binding{dispatch: "unresolved", evidence: "the receiver type is not proven by the selected sources"}
}

func (a *seqAnalysis) callableOnly(list []*seqMethod) []*seqMethod {
	var result []*seqMethod
	for _, m := range list {
		if m.id != "" {
			result = append(result, m)
		}
	}
	return result
}

// classify decides whether the chosen overload is the body that runs.
func (a *seqAnalysis) classify(recv typeInfo, b binding, base bool) binding {
	m := b.chosen
	sound := b.evidence
	switch {
	case m.mods["static"] || m.kind == "ctor":
		b.target, b.dispatch = m, "direct"
	case base:
		if m.body != nil {
			b.target, b.dispatch, b.evidence = m, "direct", "explicit base dispatch; "+sound
		} else {
			b.dispatch, b.evidence = "unresolved", "base member has no selected body"
		}
	case m.owner.kind == "interface":
		b.dispatch, b.evidence = "interface", "interface dispatch: implementers are alternatives; "+sound
		b.candidates = a.dispatchCandidates(recv.decl, m)
	case m.mods["virtual"] || m.mods["abstract"] || m.mods["override"]:
		if m.mods["sealed"] || recv.decl.mods["sealed"] || recv.decl.kind == "struct" {
			b.target, b.dispatch, b.evidence = m, "direct", "sealed override; "+sound
		} else {
			b.dispatch, b.evidence = "virtual", "virtual dispatch: overrides are alternatives; "+sound
			b.candidates = a.dispatchCandidates(recv.decl, m)
		}
	default:
		b.target, b.dispatch = m, "direct"
	}
	if b.target != nil && (b.target.body == nil || b.target.scope.file.approx) {
		if b.target.body != nil {
			b.candidates = []*seqMethod{b.target}
			b.evidence = "declaration was read with the first branch of a preprocessor conditional; " + sound
		} else {
			b.evidence = "declaration has no selected body; " + sound
		}
		b.target, b.dispatch = nil, "unresolved"
	}
	return b
}

// dispatchCandidates lists the selected-source bodies that can run for a
// virtual or interface call: the declaration and overrides or implementations
// in types inheriting from the receiver type. It is never a closed set.
func (a *seqAnalysis) dispatchCandidates(recv *seqType, m *seqMethod) []*seqMethod {
	var result []*seqMethod
	add := func(c *seqMethod) {
		if c.id != "" && !slices.Contains(result, c) {
			result = append(result, c)
		}
	}
	add(m)
	// Derived types live in the receiver's compilation or one referencing it.
	for _, comp := range a.order {
		if !slices.Contains(comp.visible, recv.comp) {
			continue
		}
		for _, t := range comp.list {
			if t == recv || !a.derives(t, recv, map[*seqType]bool{}) {
				continue
			}
			for _, c := range t.methods[m.name] {
				if !distinctParams(c.params, m.params) && (c.explicit == "" || a.lookupType(c.explicit, c.scope, c.owner, nil) == m.owner) {
					add(c)
				}
			}
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].id < result[j].id })
	return result
}

// distinctParams reports whether two parameter lists provably differ, so that
// one method cannot implement or override the other. Unresolved spellings
// differ only as distinct predefined types, which no selected declaration is.
func distinctParams(x, y []seqParam) bool {
	if len(x) != len(y) {
		return true
	}
	for i := range x {
		p, q := x[i], y[i]
		pk, qk := predefinedKeyword(p.typ), predefinedKeyword(q.typ)
		switch {
		case p.mod != q.mod:
			return true
		case p.resolvedDeclaration != nil && q.resolvedDeclaration != nil:
			if p.resolvedDeclaration != q.resolvedDeclaration {
				return true
			}
		case pk != "" && qk != "":
			if pk != qk {
				return true
			}
		case p.resolvedDeclaration != nil && qk != "", q.resolvedDeclaration != nil && pk != "":
			return true
		}
	}
	return false
}

// predefinedKeyword is the C# keyword of a predefined type spelling, or "".
func predefinedKeyword(text string) string {
	switch t := normalizeType(text); t {
	case "string", "int", "long", "short", "bool", "object", "double", "float", "decimal", "char", "byte", "uint", "ulong", "sbyte", "ushort":
		return t
	}
	return ""
}

func (a *seqAnalysis) nsOf(t *seqType) string {
	if cut := strings.LastIndexByte(t.key, '.'); cut >= 0 && t.outer == nil {
		return t.key[:cut]
	}
	return ""
}

func (s *seqScope) seesExtensionNamespace(ns string) bool {
	imports := func(u seqUsing) bool { return u.alias == "" && !u.static && u.name == ns }
	for level := s; level != nil; level = level.outer {
		if level.ns == ns || slices.ContainsFunc(level.usings, imports) {
			return true
		}
	}
	return slices.ContainsFunc(s.comp.globals, imports)
}

// bindExtension binds a source extension method after instance lookup found
// nothing applicable, when its namespace is visible and exactly one applies.
func (a *seqAnalysis) bindExtension(recv typeInfo, name string, typeArgs int, args []argInfo, scope *seqScope) (binding, bool) {
	var list []*seqMethod
	for _, comp := range scope.comp.visible {
		for _, t := range comp.list {
			if !t.mods["static"] || t.outer != nil || t.dup {
				continue
			}
			if !scope.seesExtensionNamespace(a.nsOf(t)) {
				continue
			}
			for _, m := range t.methods[name] {
				if len(m.params) == 0 || !m.params[0].this {
					continue
				}
				first := m.params[0]
				if first.resolvedDeclaration != nil && first.resolvedDeclaration == recv.decl || first.resolvedDeclaration == nil && recv.decl == nil && normalizeType(first.typ) == normalizeType(recv.text) {
					list = append(list, m)
				}
			}
		}
	}
	if len(list) == 0 {
		return binding{}, false
	}
	b := selectOverload(list, args, typeArgs, 1)
	if b.chosen == nil {
		b.candidates = a.callableOnly(b.candidates)
		return b, true
	}
	b.evidence = "extension method after instance lookup; " + b.evidence
	b.target, b.dispatch = b.chosen, "direct"
	if b.target.body == nil || b.target.scope.file.approx {
		b.target, b.dispatch = nil, "unresolved"
	}
	return b, true
}

// bindConstructor binds new T(args) to an explicit constructor. A type
// without one has only the implicit constructor, which is not drawn.
func (a *seqAnalysis) bindConstructor(t *seqType, args []argInfo) (binding, bool) {
	if len(t.ctors) == 0 {
		return binding{}, false
	}
	b := selectOverload(t.ctors, args, 0, 0)
	if b.chosen == nil {
		b.candidates = a.callableOnly(b.candidates)
		return b, true
	}
	return a.classify(typeInfo{decl: t}, b, false), true
}
