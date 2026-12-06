package csharp

import (
	"cmp"
	"slices"
	"sort"
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"

	"github.com/Mino829/umlgen/internal/sequence"
)

// walker lowers one callable body to ordered events. Receivers and arguments
// come before their call; lambdas are never executed; unproven calls stay
// unexpanded.
type walker struct {
	a      *seqAnalysis
	m      *seqMethod
	f      *seqFile
	src    []byte
	vars   []map[string]typeInfo
	locals []map[string]*seqMethod
	shadow map[string]bool
	cond   []typeInfo // receiver types of the enclosing ?. regions
}

// callInfo is the resolution of one invocation.
type callInfo struct {
	b         binding
	label     string
	args      []argInfo
	argList   *sitter.Node
	function  *sitter.Node
	condition *sitter.Node // the ?. receiver, when the call is conditional
	receiver  *sitter.Node // evaluated before the arguments
}

func (a *seqAnalysis) lowerCallable(m *seqMethod, parent *walker) {
	f := m.scope.file
	w := &walker{a: a, m: m, f: f, src: f.source, shadow: map[string]bool{}}
	if parent != nil {
		w.vars, w.locals = slices.Clone(parent.vars), slices.Clone(parent.locals)
		for name := range parent.shadow {
			w.shadow[name] = true
		}
	}
	collectShadow(m.body, f.source, w.shadow)
	w.push()
	for _, p := range m.params {
		w.declare(p.name, typeInfo{decl: p.resolvedDeclaration, text: p.typ})
	}
	if m.kind == "set" {
		w.declare("value", w.typeFromText(m.returns))
	}
	var body []sequence.Event
	if m.chain != nil {
		body = w.chainEvents(m)
	}
	if m.body.Kind() == "block" {
		body = append(body, w.block(m.body)...)
	} else {
		body = append(body, w.exprs(m.body)...)
	}
	w.pop()
	a.program.Callables = append(a.program.Callables, sequence.Callable{
		ID: m.id, Selector: m.selector, Qualified: m.qualified, Name: m.name, Participant: a.participant(m.owner),
		Returns: m.returns, File: f.path, Span: nodeSpan(m.node), Body: body,
	})
}

// collectShadow records names that patterns and designations declare, so an
// untyped pattern variable never falls back to a member of the same name.
func collectShadow(n *sitter.Node, source []byte, into map[string]bool) {
	if n == nil {
		return
	}
	if n.Kind() == "single_variable_designation" || n.Kind() == "declaration_pattern" {
		for i := uint(0); i < n.NamedChildCount(); i++ {
			if c := n.NamedChild(i); c.Kind() == "identifier" {
				into[c.Utf8Text(source)] = true
			}
		}
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		collectShadow(n.NamedChild(i), source, into)
	}
}

func (w *walker) push() {
	w.vars = append(w.vars, map[string]typeInfo{})
	w.locals = append(w.locals, map[string]*seqMethod{})
}

func (w *walker) pop() {
	w.vars = w.vars[:len(w.vars)-1]
	w.locals = w.locals[:len(w.locals)-1]
}

func (w *walker) declare(name string, t typeInfo) { w.vars[len(w.vars)-1][name] = t }

func (w *walker) lookupVar(name string) (typeInfo, bool) {
	for i := len(w.vars) - 1; i >= 0; i-- {
		if t, ok := w.vars[i][name]; ok {
			return t, true
		}
	}
	return typeInfo{}, false
}

func (w *walker) lookupLocal(name string) *seqMethod {
	for i := len(w.locals) - 1; i >= 0; i-- {
		if m := w.locals[i][name]; m != nil {
			return m
		}
	}
	return nil
}

func (w *walker) text(n *sitter.Node) string { return nodeText(n, w.src) }

func (w *walker) typeFromText(text string) typeInfo {
	text = strings.TrimSpace(text)
	if text == "" || text == "var" {
		return typeInfo{}
	}
	return typeInfo{decl: w.a.lookupType(text, w.m.scope, w.m.owner, w.m), text: text}
}

func compact(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 72 {
		return string(r[:72]) + "..."
	}
	return s
}

func (w *walker) event(kind sequence.Kind, label string, n *sitter.Node) sequence.Event {
	return sequence.Event{Kind: kind, Label: label, File: w.f.path, Span: nodeSpan(n)}
}

// unsupported is a located barrier for syntax the walker cannot lower; it is
// reported as a diagnostic so that a run never drops it silently.
func (w *walker) unsupported(n *sitter.Node, message string) sequence.Event {
	w.a.diagnose("unsupported-syntax", message, w.f.path, nodeSpan(n), false)
	return w.event(sequence.Unsupported, message, n)
}

// sameNode reports whether a and b are the same present node.
func sameNode(a, b *sitter.Node) bool {
	return a != nil && b != nil && a.Id() == b.Id()
}

// operand is the first named child that is not a comment.
func operand(n *sitter.Node) *sitter.Node {
	for i := uint(0); i < n.NamedChildCount(); i++ {
		if c := n.NamedChild(i); c.Kind() != "comment" {
			return c
		}
	}
	return nil
}

// operator is the spelling of an expression's operator token.
func (w *walker) operator(n *sitter.Node) string {
	return strings.TrimSpace(w.text(n.ChildByFieldName("operator")))
}

func (w *walker) region(kind sequence.Kind, label string, n *sitter.Node, children, other []sequence.Event) []sequence.Event {
	if len(children) == 0 && len(other) == 0 {
		return nil
	}
	e := w.event(kind, label, n)
	e.Children, e.Else = children, other
	if kind == sequence.Alt && len(other) > 0 {
		e.Exhaustive = true
	}
	return []sequence.Event{e}
}

// ---- statements ----

func (w *walker) block(n *sitter.Node) []sequence.Event {
	w.push()
	defer w.pop()
	var statements []*sitter.Node
	for i := uint(0); i < n.NamedChildCount(); i++ {
		if c := n.NamedChild(i); c.Kind() != "comment" {
			statements = append(statements, c)
		}
	}
	return w.statements(statements)
}

func (w *walker) statements(list []*sitter.Node) []sequence.Event {
	for _, s := range list {
		switch s.Kind() {
		case "local_function_statement":
			w.registerLocal(s)
		case "local_declaration_statement":
			// A block local shadows members throughout the block, including
			// inside nested local functions visited before its initializer.
			for i := uint(0); i < s.NamedChildCount(); i++ {
				if decl := s.NamedChild(i); decl.Kind() == "variable_declaration" {
					for j := uint(0); j < decl.NamedChildCount(); j++ {
						if d := decl.NamedChild(j); d.Kind() == "variable_declarator" {
							w.declareDeclarator(d, typeInfo{})
						}
					}
				}
			}
		}
	}
	events := w.lowerStatements(list)
	for _, s := range list {
		if s.Kind() == "local_function_statement" {
			if m := w.lookupLocal(w.text(s.ChildByFieldName("name"))); m != nil && m.node.Id() == s.Id() && m.body != nil {
				w.a.lowerCallable(m, w)
			}
		}
	}
	return events
}

func (w *walker) lowerStatements(list []*sitter.Node) []sequence.Event {
	var events []sequence.Event
	for i, s := range list {
		if s.Kind() == "local_declaration_statement" && hasToken(s, "using") {
			events = append(events, w.stmt(s)...)
			rest := w.lowerStatements(list[i+1:])
			e := w.event(sequence.Unsupported, "using declaration: disposal at the end of the scope is not modeled", s)
			e.Children = rest
			return append(events, e)
		}
		events = append(events, w.stmt(s)...)
		if w.a.ctx.Err() != nil {
			return events
		}
	}
	return events
}

func (w *walker) registerLocal(n *sitter.Node) {
	m := &seqMethod{owner: w.m.owner, scope: w.m.scope, kind: "local", node: n, body: n.ChildByFieldName("body"), mods: modifierSet(n, w.src), outer: w.m,
		name: w.text(n.ChildByFieldName("name")), returns: renderType(n.ChildByFieldName("type"), w.src)}
	m.async = m.mods["async"]
	if list := n.ChildByFieldName("parameters"); list != nil {
		m.params = seqParams(list, w.src)
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		if c := n.NamedChild(i); c.Kind() == "type_parameter_list" {
			m.tparams, _ = typeParameters(c, w.src)
		}
	}
	m.resolveParams(w.a)
	w.a.identify(m)
	w.locals[len(w.locals)-1][m.name] = m
}

func (w *walker) stmt(n *sitter.Node) []sequence.Event {
	if n == nil || w.a.ctx.Err() != nil {
		return nil
	}
	switch n.Kind() {
	case "block":
		return w.block(n)
	case "expression_statement":
		return w.exprs(n)
	case "local_declaration_statement":
		var events []sequence.Event
		for i := uint(0); i < n.NamedChildCount(); i++ {
			if c := n.NamedChild(i); c.Kind() == "variable_declaration" {
				events = append(events, w.declaration(c)...)
			}
		}
		return events
	case "return_statement":
		events := w.exprs(n)
		return append(events, w.event(sequence.Return, "return", n))
	case "throw_statement":
		events := w.exprs(n)
		return append(events, w.event(sequence.Return, "throw", n))
	case "yield_statement":
		events := w.exprs(n)
		if hasToken(n, "break") {
			events = append(events, w.event(sequence.Return, "yield break", n))
		}
		return events
	case "if_statement":
		cond := n.ChildByFieldName("condition")
		events := w.expr(cond)
		w.push()
		then := w.stmt(n.ChildByFieldName("consequence"))
		w.pop()
		var other []sequence.Event
		alt := n.ChildByFieldName("alternative")
		if alt != nil {
			w.push()
			other = w.stmt(alt)
			w.pop()
		}
		kind := sequence.Opt
		if alt != nil {
			kind = sequence.Alt
		}
		return append(events, w.region(kind, "if "+compact(w.text(cond)), n, then, other)...)
	case "while_statement":
		cond := n.ChildByFieldName("condition")
		inner := w.expr(cond)
		w.push()
		inner = append(inner, w.stmt(n.ChildByFieldName("body"))...)
		w.pop()
		return w.region(sequence.Loop, "while "+compact(w.text(cond)), n, inner, nil)
	case "do_statement":
		w.push()
		inner := w.stmt(n.ChildByFieldName("body"))
		w.pop()
		cond := n.ChildByFieldName("condition")
		inner = append(inner, w.expr(cond)...)
		return w.region(sequence.Loop, "do-while "+compact(w.text(cond)), n, inner, nil)
	case "for_statement":
		w.push()
		defer w.pop()
		var before, inner, updates []sequence.Event
		var body *sitter.Node
		for i := uint(0); i < n.ChildCount(); i++ {
			c := n.Child(i)
			switch n.FieldNameForChild(uint32(i)) {
			case "initializer":
				if c.Kind() == "variable_declaration" {
					before = append(before, w.declaration(c)...)
				} else {
					before = append(before, w.expr(c)...)
				}
			case "condition":
				inner = append(inner, w.expr(c)...)
			case "update":
				updates = append(updates, w.expr(c)...)
			case "body":
				body = c
			}
		}
		inner = append(inner, w.stmt(body)...)
		inner = append(inner, updates...)
		label := "for"
		if cond := n.ChildByFieldName("condition"); cond != nil {
			label += " " + compact(w.text(cond))
		}
		return append(before, w.region(sequence.Loop, label, n, inner, nil)...)
	case "foreach_statement":
		right := n.ChildByFieldName("right")
		events := w.expr(right)
		w.push()
		defer w.pop()
		w.declareTargets(n.ChildByFieldName("left"), w.typeFromText(w.text(n.ChildByFieldName("type"))))
		inner := w.stmt(n.ChildByFieldName("body"))
		label := "foreach " + compact(w.text(n.ChildByFieldName("left"))) + " in " + compact(w.text(right))
		return append(events, w.region(sequence.Loop, label, n, inner, nil)...)
	case "switch_statement":
		value := n.ChildByFieldName("value")
		events := w.expr(value)
		var branches []sequence.Branch
		hasDefault := false
		if body := n.ChildByFieldName("body"); body != nil {
			for i := uint(0); i < body.NamedChildCount(); i++ {
				if section := body.NamedChild(i); section.Kind() == "switch_section" {
					branch, isDefault := w.section(section)
					hasDefault = hasDefault || isDefault
					branches = append(branches, branch)
				}
			}
		}
		e := w.event(sequence.Alt, "switch "+compact(w.text(value)), n)
		e.Branches, e.Exhaustive = branches, hasDefault
		if !anyBranchEvents(branches) {
			return events
		}
		return append(events, e)
	case "try_statement":
		e := w.event(sequence.Unsupported, "try/catch/finally source regions; exceptional transfer and the continuation are not modeled", n)
		for i := uint(0); i < n.NamedChildCount(); i++ {
			c := n.NamedChild(i)
			switch c.Kind() {
			case "block":
				e.Branches = append(e.Branches, sequence.Branch{Label: "try", Events: w.stmt(c)})
			case "catch_clause":
				e.Branches = append(e.Branches, w.catchBranch(c))
			case "finally_clause":
				for j := uint(0); j < c.NamedChildCount(); j++ {
					if b := c.NamedChild(j); b.Kind() == "block" {
						e.Branches = append(e.Branches, sequence.Branch{Label: "finally (on normal and exceptional exits)", Events: w.stmt(b)})
					}
				}
			}
		}
		return []sequence.Event{e}
	case "using_statement":
		w.push()
		defer w.pop()
		var events []sequence.Event
		body := n.ChildByFieldName("body")
		for i := uint(0); i < n.NamedChildCount(); i++ {
			switch c := n.NamedChild(i); {
			case sameNode(c, body) || c.Kind() == "comment":
			case c.Kind() == "variable_declaration":
				events = append(events, w.declaration(c)...)
			default:
				events = append(events, w.expr(c)...)
			}
		}
		e := w.event(sequence.Unsupported, "using region: resource disposal is not modeled", n)
		e.Children = w.stmt(body)
		return append(events, e)
	case "lock_statement", "checked_statement", "unsafe_statement", "fixed_statement", "labeled_statement":
		var events []sequence.Event
		for i := uint(0); i < n.NamedChildCount(); i++ {
			c := n.NamedChild(i)
			if strings.HasSuffix(c.Kind(), "_statement") || c.Kind() == "block" {
				events = append(events, w.stmt(c)...)
			} else {
				events = append(events, w.expr(c)...)
			}
		}
		return events
	case "goto_statement":
		return []sequence.Event{w.event(sequence.Unsupported, "goto: control transfer is not modeled", n)}
	case "preproc_if", "preproc_elif", "preproc_else":
		e := w.event(sequence.Unsupported, "preprocessor conditional: branches are not evaluated", n)
		for i := uint(0); i < n.ChildCount(); i++ {
			if c := n.Child(i); c.IsNamed() && n.FieldNameForChild(uint32(i)) != "condition" {
				e.Children = append(e.Children, w.stmt(c)...)
			}
		}
		return []sequence.Event{e}
	case "local_function_statement", "break_statement", "continue_statement", "empty_statement", "comment", "preproc_region", "preproc_endregion", "preproc_pragma", "preproc_nullable":
		return nil
	}
	return w.expr(n)
}

func anyBranchEvents(branches []sequence.Branch) bool {
	return slices.ContainsFunc(branches, func(b sequence.Branch) bool { return len(b.Events) > 0 })
}

// exprs lowers the expression children of a statement.
func (w *walker) exprs(n *sitter.Node) []sequence.Event {
	var events []sequence.Event
	for i := uint(0); i < n.NamedChildCount(); i++ {
		events = append(events, w.expr(n.NamedChild(i))...)
	}
	return events
}

func (w *walker) section(n *sitter.Node) (sequence.Branch, bool) {
	var labels []string
	var guard []sequence.Event
	var statements []*sitter.Node
	for i := uint(0); i < n.NamedChildCount(); i++ {
		c := n.NamedChild(i)
		switch kind := c.Kind(); {
		case kind == "comment":
		case kind == "when_clause":
			guard = append(guard, w.expr(c)...)
		case strings.HasSuffix(kind, "_statement") || kind == "block":
			statements = append(statements, c)
		default:
			labels = append(labels, compact(w.text(c)))
		}
	}
	label, isDefault := "default", len(labels) == 0
	if !isDefault {
		label = "case " + strings.Join(labels, ", ")
	}
	w.push()
	defer w.pop()
	return sequence.Branch{Label: label, Events: append(guard, w.statements(statements)...)}, isDefault
}

func (w *walker) catchBranch(n *sitter.Node) sequence.Branch {
	w.push()
	defer w.pop()
	label := "catch"
	var events []sequence.Event
	for i := uint(0); i < n.NamedChildCount(); i++ {
		switch c := n.NamedChild(i); c.Kind() {
		case "catch_declaration":
			label = "catch " + compact(w.text(c))
			if name := c.ChildByFieldName("name"); name != nil {
				w.declare(w.text(name), w.typeFromText(w.text(c.ChildByFieldName("type"))))
			}
		case "catch_filter_clause":
			label += " when " + compact(w.text(c))
			events = append(events, w.expr(c)...)
		case "block":
			events = append(events, w.stmt(c)...)
		}
	}
	return sequence.Branch{Label: label, Events: events}
}

func (w *walker) declareTargets(target *sitter.Node, t typeInfo) {
	if target == nil {
		return
	}
	if target.Kind() == "identifier" {
		w.declare(w.text(target), t)
		return
	}
	for i := uint(0); i < target.NamedChildCount(); i++ {
		w.declareTargets(target.NamedChild(i), typeInfo{})
	}
}

// declareDeclarator declares the name or the deconstructed tuple pattern of a
// variable declarator; deconstructed variables have no proven type. It reports
// whether the declarator declared anything.
func (w *walker) declareDeclarator(d *sitter.Node, t typeInfo) bool {
	if name := d.ChildByFieldName("name"); name != nil {
		w.declare(w.text(name), t)
		return true
	}
	for i := uint(0); i < d.NamedChildCount(); i++ {
		if c := d.NamedChild(i); c.Kind() == "tuple_pattern" {
			w.declareTargets(c, typeInfo{})
			return true
		}
	}
	return false
}

// declaration lowers the initializers of a variable declaration and declares
// its variables afterwards. A var variable takes its initializer's type; a
// deconstruction such as var (a, b) = e declares untyped variables.
func (w *walker) declaration(n *sitter.Node) []sequence.Event {
	declared := w.typeFromText(w.text(n.ChildByFieldName("type")))
	var events []sequence.Event
	for i := uint(0); i < n.NamedChildCount(); i++ {
		d := n.NamedChild(i)
		if d.Kind() != "variable_declarator" {
			continue
		}
		t, name := declared, d.ChildByFieldName("name")
		for j := uint(0); j < d.NamedChildCount(); j++ {
			init := d.NamedChild(j)
			if init.Kind() == "comment" || init.Kind() == "tuple_pattern" || sameNode(init, name) {
				continue
			}
			events = append(events, w.expr(init)...)
			if !declared.known() {
				t = w.typeOf(init)
			}
		}
		if !w.declareDeclarator(d, typeInfo{decl: t.decl, text: t.text, at: t.at}) {
			events = append(events, w.unsupported(d, "variable declarator without a name or deconstruction pattern"))
		}
	}
	return events
}

// ---- expressions ----

func (w *walker) expr(n *sitter.Node) []sequence.Event {
	if n == nil || w.a.ctx.Err() != nil {
		return nil
	}
	switch n.Kind() {
	case "lambda_expression", "anonymous_method_expression", "typeof_expression", "sizeof_expression", "default_expression",
		"member_binding_expression", "element_binding_expression", "name_colon", "comment", "type_pattern":
		return nil
	case "query_expression":
		e := w.event(sequence.Call, "LINQ query", n)
		e.Dispatch, e.Evidence = "linq", "query expression: deferred execution is not expanded"
		return []sequence.Event{e}
	case "identifier":
		if e := w.implicitMember(n, "get"); e != nil {
			return []sequence.Event{*e}
		}
		return nil
	case "invocation_expression":
		return w.invocation(n)
	case "object_creation_expression", "implicit_object_creation_expression":
		return w.creation(n)
	case "await_expression":
		events := w.exprs(n)
		if k := len(events) - 1; k >= 0 && (events[k].Kind == sequence.Call || events[k].Kind == sequence.Async) && events[k].Span.End.Offset == int(n.EndByte()) {
			events[k].Await = true
			return events
		}
		e := w.event(sequence.Note, "await; possible suspension", n)
		e.Await = true
		return append(events, e)
	case "member_access_expression":
		receiver := n.ChildByFieldName("expression")
		events := w.expr(receiver)
		if e := w.accessorEvent(n, w.typeOf(receiver), w.text(n.ChildByFieldName("name")), "get"); e != nil {
			events = append(events, *e)
		}
		return events
	case "assignment_expression":
		return w.assignment(n)
	case "binary_expression":
		left, right := n.ChildByFieldName("left"), n.ChildByFieldName("right")
		events := w.expr(left)
		op := w.operator(n)
		rhs := w.expr(right)
		if op == "&&" || op == "||" || op == "??" {
			return append(events, w.region(sequence.Opt, "short-circuit "+op+" right operand", right, rhs, nil)...)
		}
		return append(events, rhs...)
	case "conditional_expression":
		cond := n.ChildByFieldName("condition")
		events := w.expr(cond)
		return append(events, w.region(sequence.Alt, "?: "+compact(w.text(cond)), n, w.expr(n.ChildByFieldName("consequence")), w.expr(n.ChildByFieldName("alternative")))...)
	case "conditional_access_expression":
		cond := n.ChildByFieldName("condition")
		events := w.expr(cond)
		w.cond = append(w.cond, w.typeOf(cond))
		var inner []sequence.Event
		for i := uint(0); i < n.NamedChildCount(); i++ {
			if c := n.NamedChild(i); !sameNode(c, cond) {
				inner = append(inner, w.expr(c)...)
			}
		}
		w.cond = w.cond[:len(w.cond)-1]
		return append(events, w.region(sequence.Opt, "?. only when the receiver is non-null", n, inner, nil)...)
	case "switch_expression":
		return w.switchExpression(n)
	case "cast_expression":
		return w.expr(n.ChildByFieldName("value"))
	case "is_expression", "as_expression":
		return w.expr(n.ChildByFieldName("left"))
	case "is_pattern_expression":
		return w.expr(n.ChildByFieldName("expression"))
	case "anonymous_object_creation_expression", "with_initializer":
		// A member name before = declares the member; it is not a read.
		var events []sequence.Event
		for i := uint(0); i < n.NamedChildCount(); i++ {
			c := n.NamedChild(i)
			if next := c.NextSibling(); c.Kind() == "identifier" && next != nil && next.Kind() == "=" {
				continue
			}
			events = append(events, w.expr(c)...)
		}
		return events
	case "declaration_expression":
		if name := n.ChildByFieldName("name"); name != nil {
			w.declare(w.text(name), w.typeFromText(w.text(n.ChildByFieldName("type"))))
		}
		return nil
	case "initializer_expression":
		var events []sequence.Event
		for i := uint(0); i < n.NamedChildCount(); i++ {
			c := n.NamedChild(i)
			if c.Kind() == "assignment_expression" {
				events = append(events, w.expr(c.ChildByFieldName("right"))...)
			} else {
				events = append(events, w.expr(c)...)
			}
		}
		return events
	case "variable_declaration":
		return w.declaration(n)
	}
	var events []sequence.Event
	for i := uint(0); i < n.ChildCount(); i++ {
		switch field := n.FieldNameForChild(uint32(i)); field {
		case "type", "name":
			continue
		}
		if c := n.Child(i); c.IsNamed() && !strings.HasSuffix(c.Kind(), "type") && c.Kind() != "type_argument_list" && c.Kind() != "attribute_list" {
			events = append(events, w.expr(c)...)
		}
	}
	return events
}

func (w *walker) switchExpression(n *sitter.Node) []sequence.Event {
	value := operand(n)
	events := w.expr(value)
	e := w.event(sequence.Alt, "switch expression "+compact(w.text(value)), n)
	for i := uint(0); i < n.NamedChildCount(); i++ {
		arm := n.NamedChild(i)
		pattern := operand(arm)
		if arm.Kind() != "switch_expression_arm" || pattern == nil {
			continue
		}
		w.push()
		var armEvents []sequence.Event
		for j := uint(0); j < arm.NamedChildCount(); j++ {
			if c := arm.NamedChild(j); !sameNode(c, pattern) {
				armEvents = append(armEvents, w.expr(c)...)
			}
		}
		w.pop()
		if pattern.Kind() == "discard" {
			e.Exhaustive = true
		}
		e.Branches = append(e.Branches, sequence.Branch{Label: "case " + compact(w.text(pattern)), Events: armEvents})
	}
	if !anyBranchEvents(e.Branches) {
		return events
	}
	return append(events, e)
}

func (w *walker) assignment(n *sitter.Node) []sequence.Event {
	left, right := n.ChildByFieldName("left"), n.ChildByFieldName("right")
	if left == nil || right == nil {
		return []sequence.Event{w.unsupported(n, "assignment without both operands")}
	}
	op := w.operator(n)
	var events []sequence.Event
	var get, set *sequence.Event
	switch left.Kind() {
	case "identifier":
		set = w.implicitMember(left, "set")
		if op != "=" {
			get = w.implicitMember(left, "get")
		}
	case "member_access_expression":
		receiver := left.ChildByFieldName("expression")
		events = w.expr(receiver)
		recv, name := w.typeOf(receiver), w.text(left.ChildByFieldName("name"))
		set = w.accessorEvent(left, recv, name, "set")
		if op != "=" {
			get = w.accessorEvent(left, recv, name, "get")
		}
	default:
		events = w.expr(left)
	}
	if get != nil {
		events = append(events, *get)
	}
	rhs := w.expr(right)
	if op == "??=" {
		rhs = w.region(sequence.Opt, "??= assigns only when null", right, rhs, nil)
	}
	events = append(events, rhs...)
	if set != nil {
		events = append(events, *set)
	}
	return events
}

// implicitMember is the accessor call of an unqualified property name.
func (w *walker) implicitMember(n *sitter.Node, which string) *sequence.Event {
	name := w.text(n)
	if _, ok := w.lookupVar(name); ok || w.shadow[name] {
		return nil
	}
	for o := w.m.owner; o != nil; o = o.outer {
		if member, _ := w.a.findMember(o, name); member != nil {
			return w.accessorEvent(n, typeInfo{decl: o, text: o.key}, name, which)
		}
		if w.a.openLookup(o) {
			// An unresolved base may declare the name before any outer type.
			return nil
		}
	}
	return nil
}

// accessorEvent is the call of a property's get or set accessor that has a
// selected body. Auto-properties and accessors without a body are not calls.
func (w *walker) accessorEvent(n *sitter.Node, recv typeInfo, name, which string) *sequence.Event {
	if recv.decl == nil {
		return nil
	}
	member, _ := w.a.findMember(recv.decl, name)
	if member == nil || member.kind != "property" {
		return nil
	}
	accessor := member.get
	if which == "set" {
		accessor = member.set
	}
	if accessor == nil {
		return nil
	}
	b := w.a.classify(recv, binding{chosen: accessor, evidence: "property accessor with a selected body"}, false)
	e := w.eventFor(n, accessor.owner.key+"."+accessor.name, b)
	return &e
}

func (w *walker) eventFor(n *sitter.Node, label string, b binding) sequence.Event {
	e := w.event(sequence.Call, label, n)
	e.Dispatch, e.Evidence = b.dispatch, b.evidence
	if e.Dispatch == "" {
		e.Dispatch = "unresolved"
	}
	// A bound declaration names its project even when its body cannot expand.
	if decl := cmp.Or(b.chosen, b.target); decl != nil && decl.owner.comp.compilation != w.m.scope.comp.compilation {
		e.Evidence += "; declared in referenced project " + decl.owner.comp.compilation
	}
	if t := b.target; t != nil && t.id != "" && b.dispatch == "direct" {
		e.Target = t.id
		if t.async {
			e.Kind = sequence.Async
		}
	} else if e.Dispatch == "direct" {
		e.Dispatch = "unresolved"
	}
	seen := map[string]bool{}
	for _, c := range b.candidates {
		if c.id != "" && !seen[c.id] {
			seen[c.id] = true
			e.Candidates = append(e.Candidates, c.id)
		}
	}
	sort.Strings(e.Candidates)
	return e
}

// ---- calls ----

func (w *walker) argNodes(list *sitter.Node) []*sitter.Node {
	var result []*sitter.Node
	for i := uint(0); list != nil && i < list.NamedChildCount(); i++ {
		if c := list.NamedChild(i); c.Kind() == "argument" {
			result = append(result, c)
		}
	}
	return result
}

func (w *walker) argValue(arg *sitter.Node) *sitter.Node {
	var value *sitter.Node
	for i := uint(0); i < arg.NamedChildCount(); i++ {
		if c := arg.NamedChild(i); c.Kind() != "name_colon" && c.Kind() != "comment" {
			value = c
		}
	}
	return value
}

func (w *walker) argInfos(list *sitter.Node) []argInfo {
	var result []argInfo
	for _, arg := range w.argNodes(list) {
		info := argInfo{}
		for i := uint(0); i < arg.ChildCount(); i++ {
			c := arg.Child(i)
			text := w.text(c)
			switch {
			case c.Kind() == "name_colon":
				info.name = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(text), ":"))
			case text == "ref" || text == "out" || text == "in":
				info.mod = text
			}
		}
		info.typ = w.typeOf(w.argValue(arg))
		result = append(result, info)
	}
	return result
}

func (w *walker) argEvents(list *sitter.Node) []sequence.Event {
	var events []sequence.Event
	for _, arg := range w.argNodes(list) {
		events = append(events, w.expr(w.argValue(arg))...)
	}
	return events
}

// callTarget names the called member of a function expression.
func (w *walker) callTarget(fn *sitter.Node) (string, int) {
	if fn == nil {
		return "", 0
	}
	switch fn.Kind() {
	case "generic_name":
		name := ""
		if fn.NamedChildCount() > 0 {
			name = w.text(fn.NamedChild(0))
		}
		count := 0
		for i := uint(0); i < fn.NamedChildCount(); i++ {
			if list := fn.NamedChild(i); list.Kind() == "type_argument_list" {
				count = int(list.NamedChildCount())
			}
		}
		return name, count
	}
	return w.text(fn), 0
}

func (w *walker) resolveCall(n *sitter.Node) callInfo {
	fn := n.ChildByFieldName("function")
	ci := callInfo{function: fn, argList: n.ChildByFieldName("arguments"), label: compact(w.text(fn))}
	ci.args = w.argInfos(ci.argList)
	if fn == nil {
		ci.b = w.bindFunction(nil, ci.args)
		return ci
	}
	if fn.Kind() == "conditional_access_expression" {
		ci.condition = fn.ChildByFieldName("condition")
		w.cond = append(w.cond, w.typeOf(ci.condition))
		var inner *sitter.Node
		for i := uint(0); i < fn.NamedChildCount(); i++ {
			if c := fn.NamedChild(i); !sameNode(c, ci.condition) && c.Kind() != "comment" {
				inner = c
			}
		}
		ci.b = w.bindFunction(inner, ci.args)
		w.cond = w.cond[:len(w.cond)-1]
		return ci
	}
	ci.b = w.bindFunction(fn, ci.args)
	if fn.Kind() == "member_access_expression" {
		ci.receiver = fn.ChildByFieldName("expression")
	} else if fn.Kind() != "identifier" && fn.Kind() != "generic_name" {
		ci.receiver = fn
	}
	return ci
}

func (w *walker) bindFunction(fn *sitter.Node, args []argInfo) binding {
	if fn == nil {
		return binding{dispatch: "unresolved", evidence: "the called expression is not a name"}
	}
	scope := w.m.scope
	switch fn.Kind() {
	case "identifier", "generic_name":
		name, typeArgs := w.callTarget(fn)
		if m := w.lookupLocal(name); m != nil {
			b := selectOverload([]*seqMethod{m}, args, typeArgs, 0)
			if b.chosen == nil {
				return b
			}
			b.evidence = "lexically bound local function; " + b.evidence
			if m.body != nil && m.id != "" {
				b.target, b.dispatch = m, "direct"
			} else {
				b.dispatch = "unresolved"
			}
			return b
		}
		if _, ok := w.lookupVar(name); ok {
			return binding{dispatch: "delegate", evidence: "delegate-valued local or parameter; a method of the same name is shadowed and the body is not expanded"}
		}
		if w.shadow[name] {
			return binding{dispatch: "unresolved", evidence: "pattern variable shadows " + name}
		}
		for o := w.m.owner; o != nil; o = o.outer {
			if len(w.a.findMethods(o, name)) > 0 {
				return w.a.bindMethod(typeInfo{decl: o, text: o.key}, name, typeArgs, args, false, scope)
			}
			if member, _ := w.a.findMember(o, name); member != nil {
				dispatch := "delegate"
				if member.kind == "event" {
					dispatch = "event"
				}
				return binding{dispatch: dispatch, evidence: dispatch + "-valued member " + name + "; handlers are not statically known"}
			}
			if w.a.openLookup(o) {
				return binding{dispatch: "unresolved", evidence: incompleteLookup}
			}
		}
		return binding{dispatch: "unresolved", evidence: "no selected-source declaration of " + name + " is in lexical scope"}
	case "member_access_expression", "member_binding_expression":
		var recv typeInfo
		var receiver *sitter.Node
		if fn.Kind() == "member_binding_expression" {
			if len(w.cond) > 0 {
				recv = w.cond[len(w.cond)-1]
			}
		} else {
			receiver = fn.ChildByFieldName("expression")
			recv = w.typeOf(receiver)
		}
		name, typeArgs := w.callTarget(fn.ChildByFieldName("name"))
		if recv.decl != nil {
			if len(w.a.findMethods(recv.decl, name)) == 0 {
				if member, _ := w.a.findMember(recv.decl, name); member != nil {
					dispatch := "delegate"
					if member.kind == "event" {
						dispatch = "event"
					}
					return binding{dispatch: dispatch, evidence: dispatch + "-valued member " + name + "; handlers are not statically known"}
				}
			}
		}
		isBase := receiver != nil && (receiver.Kind() == "base_expression" || receiver.Kind() == "base")
		return w.a.bindMethod(recv, name, typeArgs, args, isBase, scope)
	}
	return binding{dispatch: "unresolved", evidence: "the called expression is not a statically named method"}
}

func (w *walker) invocation(n *sitter.Node) []sequence.Event {
	fn := n.ChildByFieldName("function")
	if fn == nil {
		return append(w.argEvents(n.ChildByFieldName("arguments")), w.unsupported(n, "invocation without a called expression"))
	}
	if fn.Kind() == "identifier" && w.text(fn) == "nameof" {
		return nil
	}
	ci := w.resolveCall(n)
	if ci.condition != nil {
		events := w.expr(ci.condition)
		w.cond = append(w.cond, w.typeOf(ci.condition))
		inner := w.argEvents(ci.argList)
		inner = append(inner, w.eventFor(n, w.callLabel(ci), ci.b))
		w.cond = w.cond[:len(w.cond)-1]
		return append(events, w.region(sequence.Opt, "?. only when the receiver is non-null", n, inner, nil)...)
	}
	var events []sequence.Event
	if ci.receiver != nil {
		events = w.expr(ci.receiver)
	}
	events = append(events, w.argEvents(ci.argList)...)
	return append(events, w.eventFor(n, w.callLabel(ci), ci.b))
}

func (w *walker) callLabel(ci callInfo) string {
	if t := ci.b.target; t != nil {
		return t.owner.key + "." + t.name
	}
	return ci.label
}

// creation lowers new T(args) { init } and the target-typed new(args) { init },
// whose argument list and initializer the grammar does not name by field.
func (w *walker) creation(n *sitter.Node) []sequence.Event {
	var list, init *sitter.Node
	for i := uint(0); i < n.NamedChildCount(); i++ {
		switch c := n.NamedChild(i); c.Kind() {
		case "argument_list":
			list = c
		case "initializer_expression":
			init = c
		}
	}
	events := w.argEvents(list)
	args := w.argInfos(list)
	if typeNode := n.ChildByFieldName("type"); typeNode != nil {
		t := w.typeFromText(w.text(typeNode))
		label := "new " + compact(w.text(typeNode))
		switch {
		case t.decl != nil:
			if b, ok := w.a.bindConstructor(t.decl, args); ok {
				if b.target != nil {
					label = "new " + t.decl.key
				}
				events = append(events, w.eventFor(n, label, b))
			}
		default:
			events = append(events, w.eventFor(n, label, unboundReceiver(t)))
		}
	} else {
		events = append(events, w.eventFor(n, "new(...)", binding{dispatch: "unresolved", evidence: "target-typed new: the constructed type is not proven"}))
	}
	return append(events, w.expr(init)...)
}

// chainEvents lowers an explicit base(...) or this(...) constructor initializer.
func (w *walker) chainEvents(m *seqMethod) []sequence.Event {
	events := w.argEvents(m.chain.args)
	target := m.owner
	if m.chain.kind == "base" {
		target = w.a.baseClass(m.owner)
	}
	label := m.chain.kind + "(...)"
	switch {
	case target != nil:
		if b, ok := w.a.bindConstructor(target, w.argInfos(m.chain.args)); ok {
			if b.target != nil {
				label = m.chain.kind + " " + target.key
			}
			events = append(events, w.eventFor(m.chain.node, label, b))
		}
	case len(m.owner.bases) > 0:
		events = append(events, w.eventFor(m.chain.node, label, binding{dispatch: "unresolved", evidence: "the base constructor is not declared in the selected sources"}))
	}
	return events
}

// ---- types ----

func (w *walker) identType(name string) typeInfo {
	if t, ok := w.lookupVar(name); ok {
		return t
	}
	if w.shadow[name] {
		return typeInfo{}
	}
	for o := w.m.owner; o != nil; o = o.outer {
		if member, holder := w.a.findMember(o, name); member != nil {
			return w.memberType(member, holder)
		}
		if w.a.openLookup(o) {
			break
		}
	}
	if decl := w.a.lookupType(name, w.m.scope, w.m.owner, w.m); decl != nil {
		return typeInfo{decl: decl, text: decl.key, static: true}
	}
	return typeInfo{}
}

func (w *walker) memberType(member *seqMember, holder *seqType) typeInfo {
	if member.typ == "" || member.typ == "var" {
		return typeInfo{}
	}
	at := typeContext{scope: member.scope, owner: holder}
	return typeInfo{decl: w.a.lookupType(member.typ, at.scope, at.owner, nil), text: member.typ, at: at}
}

// unwrapTask is the result type of awaiting a task of type t, resolved where
// t is spelled.
func (w *walker) unwrapTask(t typeInfo) typeInfo {
	text := strings.TrimSpace(t.text)
	for _, prefix := range []string{"Task<", "ValueTask<", "System.Threading.Tasks.Task<", "System.Threading.Tasks.ValueTask<"} {
		if strings.HasPrefix(text, prefix) && strings.HasSuffix(text, ">") {
			inner := strings.TrimSpace(text[len(prefix) : len(text)-1])
			if t.at.scope == nil {
				return w.typeFromText(inner)
			}
			return typeInfo{decl: w.a.lookupType(inner, t.at.scope, t.at.owner, t.at.method), text: inner, at: t.at}
		}
	}
	if text == "Task" || text == "ValueTask" {
		return typeInfo{text: "void"}
	}
	return typeInfo{}
}

// typeOf returns what the source proves about the type of an expression.
func (w *walker) typeOf(n *sitter.Node) typeInfo {
	if n == nil {
		return typeInfo{}
	}
	switch n.Kind() {
	case "identifier":
		return w.identType(w.text(n))
	case "this_expression", "this":
		return typeInfo{decl: w.m.owner, text: w.m.owner.key}
	case "base_expression", "base":
		if b := w.a.baseClass(w.m.owner); b != nil {
			return typeInfo{decl: b, text: b.key}
		}
		return typeInfo{}
	case "parenthesized_expression":
		return w.typeOf(operand(n))
	case "cast_expression":
		return w.typeFromText(w.text(n.ChildByFieldName("type")))
	case "as_expression":
		return w.typeFromText(w.text(n.ChildByFieldName("right")))
	case "object_creation_expression":
		return w.typeFromText(w.text(n.ChildByFieldName("type")))
	case "string_literal", "interpolated_string_expression", "verbatim_string_literal", "raw_string_literal":
		return typeInfo{text: "string"}
	case "integer_literal":
		switch text := strings.ToLower(w.text(n)); {
		case strings.HasSuffix(text, "ul") || strings.HasSuffix(text, "lu"):
			return typeInfo{text: "ulong"}
		case strings.HasSuffix(text, "l"):
			return typeInfo{text: "long"}
		case strings.HasSuffix(text, "u"):
			return typeInfo{text: "uint"}
		}
		return typeInfo{text: "int"}
	case "real_literal":
		switch text := strings.ToLower(w.text(n)); {
		case strings.HasSuffix(text, "f"):
			return typeInfo{text: "float"}
		case strings.HasSuffix(text, "m"):
			return typeInfo{text: "decimal"}
		}
		return typeInfo{text: "double"}
	case "boolean_literal":
		return typeInfo{text: "bool"}
	case "character_literal":
		return typeInfo{text: "char"}
	case "await_expression":
		return w.unwrapTask(w.typeOf(operand(n)))
	case "declaration_expression":
		return w.typeFromText(w.text(n.ChildByFieldName("type")))
	case "member_binding_expression":
		if len(w.cond) > 0 {
			return w.memberOf(w.cond[len(w.cond)-1], w.text(n.ChildByFieldName("name")))
		}
	case "invocation_expression":
		if chosen := w.resolveCall(n).b.chosen; chosen != nil {
			at := typeContext{scope: chosen.scope, owner: chosen.owner, method: chosen}
			return typeInfo{decl: w.a.lookupType(chosen.returns, at.scope, at.owner, at.method), text: chosen.returns, at: at}
		}
	case "member_access_expression":
		recv := w.typeOf(n.ChildByFieldName("expression"))
		name := w.text(n.ChildByFieldName("name"))
		if t := w.memberOf(recv, name); t.known() {
			return t
		}
		if recv.static && recv.decl != nil {
			if nested := w.a.nestedType(recv.decl, name); nested != nil {
				return typeInfo{decl: nested, text: nested.key, static: true}
			}
		}
		if !recv.known() {
			if decl := w.a.lookupType(w.text(n), w.m.scope, w.m.owner, w.m); decl != nil {
				return typeInfo{decl: decl, text: decl.key, static: true}
			}
		}
	}
	return typeInfo{}
}

func (w *walker) memberOf(recv typeInfo, name string) typeInfo {
	if recv.decl == nil {
		return typeInfo{}
	}
	if member, holder := w.a.findMember(recv.decl, name); member != nil {
		return w.memberType(member, holder)
	}
	return typeInfo{}
}
