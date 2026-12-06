package kotlin

import (
	"slices"
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"
)

// The precision gate is the last step of binding a call. The binder proves
// one body only for the common forms of Kotlin resolution; for the forms
// whose rules it does not model completely, a direct binding stays direct only
// when no other selected declaration of the name could take the call. Every
// other direct binding becomes unresolved, with the bound body and its rivals
// as candidates and the ambiguity class as the reason that --explain shows.
//
// Two groups of ambiguity classes are gated:
//   - unproven bodies, which never stay direct: duplicate type declarations,
//     interface delegation, a nullable receiver that cannot be smart cast,
//     and member versus extension competition;
//   - unproven applicability, which stays direct only without rivals: lambda,
//     SAM and trailing-lambda arguments, spread and vararg, a named argument
//     before a positional one, generic or bound type parameters, and nullable
//     receivers or arguments that a smart cast may change.
//
// Super calls, scope functions and coroutine helpers apply their own rules
// (superMember and declared) before binding.

// callSite is the syntax of one call that the gate checks.
type callSite struct {
	name string
	args argList
	// recv is the explicit receiver or operand, nil for an unqualified call
	// or an operand whose syntax is not at hand.
	recv *sitter.Node
	// rt is the static type of recv, or of an operand.
	rt typeInfo
	// safe marks a receiver reached through ?., which is not null there.
	safe bool
	// static marks a qualifier naming a type, object or package; pkg is a
	// package qualifier.
	static bool
	pkg    string
	// operator marks an operator convention or an invoke of a value.
	operator bool
	// super is the supertype a super call reaches.
	super *seqClass
	// ctors is the class whose constructor this(...) or a superclass
	// delegation calls; only its other constructors compete.
	ctors *seqClass
}

// gate keeps a direct binding only when the call is free of every ambiguity
// class that the binder cannot prove; see the comment at the top of the file.
func (w *walker) gate(s callSite, b callBinding) callBinding {
	t := b.target
	// A local function, a lambda value and an initialization have one body.
	if b.dispatch != dispatchDirect || t == nil || t.kind == "lambda" || t.kind == "local" || t.kind == "init" {
		return b
	}
	rivals := w.rivals(s, b)
	if reason, alts := w.unprovenBody(s, b); reason != "" {
		return gated(b, reason, append(alts, rivals...))
	}
	if reason := w.memberExtensionConflict(s, t, rivals); reason != "" {
		return gated(b, reason, rivals)
	}
	if len(rivals) > 0 {
		if reason := w.ambiguity(s, b); reason != "" {
			return gated(b, reason+"; another selected declaration of "+s.name+" may apply instead", rivals)
		}
	}
	return b
}

// gated demotes a direct binding for reason, keeping its body and alts as
// candidates.
func gated(b callBinding, reason string, alts []*seqCallable) callBinding {
	u := demote(b, "precision gate: "+reason)
	for _, c := range alts {
		if c != nil && !slices.Contains(u.candidates, c) {
			u.candidates = append(u.candidates, c)
		}
	}
	return u
}

// unprovenBody reports an ambiguity class that leaves the body unproven
// whatever the other declarations are, with the alternatives it knows.
func (w *walker) unprovenBody(s callSite, b callBinding) (string, []*seqCallable) {
	t := b.target
	dup := ""
	for k := t.owner; k != nil && dup == ""; k = k.outer {
		if k.enclosing == nil && len(w.a.byQualified[k.qualified]) > 1 {
			dup = k.qualified
		}
	}
	if dup == "" && s.rt.dup && s.rt.class != nil {
		dup = s.rt.class.qualified
	}
	if dup != "" {
		var alts []*seqCallable
		if t.owner != nil {
			for _, d := range w.a.byQualified[t.owner.qualified] {
				switch {
				case t.kind == "ctor":
					alts = append(alts, d.ctors...)
				case t.receiver != "":
					alts = append(alts, lookupMemberExt(d, t.name)...)
				default:
					alts = append(alts, lookupMember(d, t.name)...)
				}
			}
		}
		return "duplicate declarations of " + dup + " (expect/actual or repeated): which one the call reaches is not proven", alts
	}
	if t.owner != nil && t.owner.kind == "interface" && b.on.class != nil && delegates(b.on.class, t.owner) {
		return "interface delegation: " + b.on.class.local + " forwards " + t.name + " to a delegate object whose class is not proven", nil
	}
	if s.recv != nil && !s.static && !s.safe && s.rt.nullable && !acceptsNull(t) && !smartCastable(s.recv) {
		return "nullable receiver that cannot be smart cast: only an extension on the nullable type applies to it", nil
	}
	return "", nil
}

// acceptsNull reports an extension whose receiver takes a nullable value: a
// nullable type or a type parameter of the function.
func acceptsNull(c *seqCallable) bool {
	text := strings.TrimSpace(c.receiver)
	return text != "" && (strings.HasSuffix(text, "?") || c.tparams[paramBase(text)])
}

// rivals lists the other selected declarations of the called name that the
// call could reach and whose parameters can take its arguments: overloads,
// members of the receiver or the implicit receivers, companion members,
// top-level functions, constructors, and extensions whose receiver may be
// the receiver's type.
func (w *walker) rivals(s callSite, b callBinding) []*seqCallable {
	var out []*seqCallable
	add := func(cs ...*seqCallable) {
		for _, c := range cs {
			if c != nil && c != b.target && c != b.decl && !slices.Contains(out, c) && w.shapeFits(s, c) {
				out = append(out, c)
			}
		}
	}
	var receivers []typeInfo
	switch {
	case s.ctors != nil:
		for _, c := range s.ctors.ctors {
			// A constructor does not delegate to itself.
			if c != w.c {
				add(c)
			}
		}
		return out
	case s.super != nil:
		add(lookupMember(s.super, s.name)...)
		return out
	case s.pkg != "":
		key := qualify(s.pkg, s.name)
		add(w.a.top[key]...)
		for _, k := range w.a.byQualified[key] {
			add(k.ctors...)
		}
		return out
	case s.static:
		if c := s.rt.class; c != nil {
			if nested := c.nested[s.name]; nested != nil {
				add(nested.ctors...)
			}
			if holder := staticHolder(s.rt); holder != nil {
				add(lookupMember(holder, s.name)...)
				receivers = append(receivers, typeInfo{class: holder, exact: true})
			}
		}
	case s.recv != nil || s.operator:
		if s.rt.class != nil {
			add(lookupMember(s.rt.class, s.name)...)
		}
		nonNull := s.rt
		nonNull.nullable = false
		receivers = append(receivers, s.rt, nonNull)
	default:
		for _, r := range w.recv {
			if r.t.class != nil {
				add(lookupMember(r.t.class, s.name)...)
			}
			receivers = append(receivers, r.t)
		}
		for _, k := range w.companions() {
			add(k.members[s.name]...)
		}
		tiers, _ := w.a.topTiers(w.f, s.name)
		for _, tier := range tiers {
			add(tier...)
		}
		if c := w.typeFrom(s.name).class; c != nil {
			add(c.ctors...)
		}
	}
	var exts []*seqCallable
	for _, r := range w.recv {
		if r.t.class != nil {
			exts = append(exts, lookupMemberExt(r.t.class, s.name)...)
		}
	}
	tiers, _ := w.a.visibleExtensions(w.f, s.name)
	for _, tier := range tiers {
		exts = append(exts, tier...)
	}
	for _, e := range exts {
		if slices.ContainsFunc(receivers, func(rt typeInfo) bool { level, _ := w.a.accepts(e, rt); return level != fitNo }) {
			add(e)
		}
	}
	return out
}

// shapeFits reports a declaration that the call syntax and the argument
// count, names and defaults allow, whatever the argument types.
func (w *walker) shapeFits(s callSite, c *seqCallable) bool {
	if s.args.infix && !c.infix || (s.operator || s.args.operator) && !c.operator && !c.override {
		return false
	}
	_, ok := bindArgs(c, s.args)
	return ok
}

// memberExtensionConflict reports a member and an extension of the name that
// both may take the call: an extension bound while a member exists, whose
// visibility and applicability decide, or a member that may be invisible to
// the caller while an extension applies.
func (w *walker) memberExtensionConflict(s callSite, t *seqCallable, rivals []*seqCallable) string {
	isMember := func(c *seqCallable) bool { return c.owner != nil && c.receiver == "" && c.kind == "fun" }
	isExtension := func(c *seqCallable) bool { return c.receiver != "" }
	switch {
	case isExtension(t) && slices.ContainsFunc(rivals, isMember):
		return "member versus extension: a member named " + s.name + " competes with the extension, and whether it is visible and applicable here is not proven"
	case isMember(t) && slices.ContainsFunc(rivals, isExtension) && !provenAccessible(s, t):
		return "member versus extension: the member is not proven visible here, so an extension of the name may apply instead"
	}
	return ""
}

// provenAccessible reports that the caller may call member t, which the
// binder found visible: a protected member only through the implicit or
// this receiver, an internal one never, since the module is not known.
func provenAccessible(s callSite, t *seqCallable) bool {
	switch {
	case t.internal:
		return false
	case t.protected:
		return s.recv == nil && !s.operator || s.recv != nil && s.recv.Kind() == "this_expression"
	}
	return true
}

// ambiguity reports a form of the call whose applicability rules the binder
// does not model completely, so that a rival may win.
func (w *walker) ambiguity(s callSite, b callBinding) string {
	const lambda = "a lambda or callable reference argument: lambda, SAM and function-type applicability is not proven"
	if s.args.lambda != nil {
		return lambda
	}
	named := false
	for i, v := range s.args.values {
		switch v.Kind() {
		case "lambda_literal", "anonymous_function", "callable_reference":
			return lambda
		}
		if s.args.isSpread(i) {
			return "a spread argument: vararg applicability is not proven"
		}
		switch {
		case i < len(s.args.names) && s.args.names[i] != "":
			named = true
		case named:
			return "a named argument before a positional one: the argument-to-parameter mapping is not proven"
		}
	}
	for _, c := range []*seqCallable{b.target, b.decl} {
		if c == nil {
			continue
		}
		if slices.ContainsFunc(c.params, func(p seqParam) bool { return p.vararg }) {
			return "a vararg parameter: vararg applicability is not proven"
		}
		if genericSignature(c) {
			return "generic or bound type parameters: their substitution is not proven"
		}
	}
	if t := b.target; len(s.rt.args) > 0 && t.owner != nil && len(t.owner.tparams) > 0 {
		return "generic or bound type parameters: their substitution is not proven"
	}
	if (s.recv != nil || s.operator) && !s.static && !s.safe && s.rt.nullable {
		return "a nullable receiver: smart casts are not tracked"
	}
	for _, v := range s.args.values {
		if v.Kind() == "null" || w.text(v) == "null" {
			return "a null argument: nullable parameters decide applicability"
		}
		if at := w.typeOf(v); at.nullable && at.known() {
			return "a nullable argument: smart casts are not tracked"
		}
	}
	return ""
}

// genericSignature reports a generic callable, or one whose parameter or
// receiver types name a type parameter of its class.
func genericSignature(c *seqCallable) bool {
	return len(c.tparams) > 0 || slices.ContainsFunc(c.keys, func(k string) bool { return strings.Contains(k, genericKey) || strings.Contains(k, "param:") })
}

// functionFree reports a package that a wildcard import may name without
// supplying a Kotlin function: a Java platform package, the Kotlin standard
// library, which the default imports already hold, or kotlinx.coroutines,
// whose helpers the coroutine rules recognize.
func functionFree(pkg string) bool {
	for _, prefix := range []string{"java", "javax", "android", "kotlin", "kotlinx.coroutines"} {
		if pkg == prefix || strings.HasPrefix(pkg, prefix+".") {
			return true
		}
	}
	return false
}
