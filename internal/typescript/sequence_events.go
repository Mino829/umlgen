package typescript

import (
	"maps"
	"slices"
	"sort"
	"strings"
	"unicode"

	sitter "github.com/tree-sitter/go-tree-sitter"

	"github.com/Mino829/umlgen/internal/sequence"
)

// walker lowers one callable body to ordered events. Receivers and arguments
// come before their call; function and arrow bodies are never run where they
// are written; calls it cannot prove stay unexpanded.
type walker struct {
	a       *seqAnalysis
	c       *seqCallable
	f       *seqFile
	src     []byte
	this    typeInfo
	tparams map[string]bool
	vars    []map[string]typeInfo
	locals  []map[string]*seqCallable
	// skip holds receivers whose events an enclosing ?. region already has;
	// owners holds the nodes whose ?. such a region covers.
	skip   map[uintptr]bool
	owners map[uintptr]bool
}

// callInfo is the resolution of one call expression.
type callInfo struct {
	b        callBinding
	label    string
	receiver *sitter.Node
	// none marks a call with no event: an implicit default constructor.
	none bool
}

func (a *seqAnalysis) lowerCallable(c *seqCallable, parent *walker) {
	w := &walker{a: a, c: c, f: c.file, src: c.file.src, tparams: map[string]bool{}, skip: map[uintptr]bool{}, owners: map[uintptr]bool{}}
	if parent != nil {
		w.vars, w.locals = slices.Clone(parent.vars), slices.Clone(parent.locals)
		maps.Copy(w.tparams, parent.tparams)
	}
	if c.owner != nil {
		maps.Copy(w.tparams, c.owner.tparams)
		w.this = typeInfo{class: c.owner, static: c.static}
	}
	maps.Copy(w.tparams, c.tparams)
	w.push()
	for _, p := range c.params {
		t := typeInfo{}
		if len(p.names) == 1 && p.typ != "" {
			t = w.typeFromAnnotation(p.typ)
		}
		for _, name := range p.names {
			w.declare(name, t)
		}
	}
	var body []sequence.Event
	if c.body.Kind() == "statement_block" {
		w.hoistVars(c.body)
		body = w.block(c.body)
	} else {
		body = w.expr(c.body)
	}
	w.pop()
	a.program.Callables = append(a.program.Callables, sequence.Callable{
		ID: c.id, Selector: c.selector, Qualified: c.qualified, Local: c.local, Name: c.name, Participant: c.participant,
		Returns: c.returns, File: c.file.path, Span: nodeSpan(c.node), Body: body,
	})
}

func (w *walker) push() {
	w.vars = append(w.vars, map[string]typeInfo{})
	w.locals = append(w.locals, map[string]*seqCallable{})
}

func (w *walker) pop() {
	w.vars = w.vars[:len(w.vars)-1]
	w.locals = w.locals[:len(w.locals)-1]
}

func (w *walker) declare(name string, t typeInfo) { w.vars[len(w.vars)-1][name] = t }

// lookupLexical stops at the nearest declaring scope. A hoisted function
// takes precedence over a variable in the same scope, not in an inner one.
func (w *walker) lookupLexical(name string) (t typeInfo, local *seqCallable, found bool) {
	for i := len(w.vars) - 1; i >= 0; i-- {
		if c := w.locals[i][name]; c != nil {
			return typeInfo{fn: c}, c, true
		}
		if t, ok := w.vars[i][name]; ok {
			return t, nil, true
		}
	}
	return typeInfo{}, nil, false
}

func (w *walker) text(n *sitter.Node) string { return w.f.text(n) }

func (w *walker) typeFromAnnotation(text string) typeInfo {
	return w.a.parseType(w.f, w.c.scope, w.tparams, text)
}

// labelText is source text joined to one line and cut for a diagram label.
func labelText(s string) string {
	s = compact(s)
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

func sameNode(a, b *sitter.Node) bool {
	return a != nil && b != nil && a.Id() == b.Id()
}

func lastNamed(n *sitter.Node) *sitter.Node {
	if n == nil || n.NamedChildCount() == 0 {
		return nil
	}
	return n.NamedChild(n.NamedChildCount() - 1)
}

// unwrap strips parentheses, assertions and non-null operators.
func unwrap(n *sitter.Node) *sitter.Node {
	for n != nil {
		switch n.Kind() {
		case "parenthesized_expression", "non_null_expression", "as_expression", "satisfies_expression":
			n = firstNonComment(n)
		case "type_assertion":
			n = lastNamed(n)
		default:
			return n
		}
	}
	return nil
}

func (w *walker) propName(n *sitter.Node) string {
	if n == nil {
		return ""
	}
	switch n.Kind() {
	case "property_identifier", "private_property_identifier":
		return w.text(n)
	}
	return ""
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

// hoistVars records function-scoped names without assuming an initializer ran.
func (w *walker) hoistVars(n *sitter.Node) {
	if w.a.ctx.Err() != nil {
		return
	}
	switch n.Kind() {
	case "function_declaration", "generator_function_declaration", "function_expression", "function", "generator_function", "arrow_function",
		"method_definition", "class_declaration", "abstract_class_declaration", "class", "internal_module", "module":
		return
	case "variable_declaration":
		w.shadowDeclarators(n)
		return
	case "for_in_statement":
		if hasToken(n, "var") {
			w.shadowPattern(n.ChildByFieldName("left"))
		}
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		w.hoistVars(n.NamedChild(i))
	}
}

func (w *walker) shadowPattern(n *sitter.Node) {
	for _, name := range patternNames(n, w.src) {
		w.declare(name, typeInfo{})
	}
}

func (w *walker) shadowDeclarators(n *sitter.Node) {
	for i := uint(0); i < n.NamedChildCount(); i++ {
		if d := n.NamedChild(i); d.Kind() == "variable_declarator" {
			w.shadowPattern(d.ChildByFieldName("name"))
		}
	}
}

func (w *walker) shadowNamespace(n *sitter.Node) {
	if name := n.ChildByFieldName("name"); name != nil && name.Kind() != "string" {
		root, _, _ := strings.Cut(compact(w.text(name)), ".")
		w.declare(root, typeInfo{})
	}
}

func (w *walker) block(n *sitter.Node) []sequence.Event {
	w.push()
	defer w.pop()
	var list []*sitter.Node
	for i := uint(0); i < n.NamedChildCount(); i++ {
		if c := n.NamedChild(i); c.Kind() != "comment" {
			list = append(list, c)
		}
	}
	return w.statements(list)
}

// statements lowers a statement list. Function declarations are hoisted and
// lowered after the list, as local callables; declared names shadow module
// names throughout the list.
func (w *walker) statements(list []*sitter.Node) []sequence.Event {
	var nested []*seqCallable
	for _, s := range list {
		switch s.Kind() {
		case "function_declaration", "generator_function_declaration":
			if c := w.registerLocal(s); c != nil {
				nested = append(nested, c)
			}
		case "lexical_declaration":
			w.shadowDeclarators(s)
		case "class_declaration", "abstract_class_declaration", "enum_declaration":
			if name := s.ChildByFieldName("name"); name != nil {
				w.declare(w.text(name), typeInfo{})
			}
		case "internal_module", "module":
			w.shadowNamespace(s)
		case "expression_statement":
			if inner := firstNonComment(s); inner != nil && isNamespace(inner) {
				w.shadowNamespace(inner)
			}
		}
	}
	var events []sequence.Event
	for _, s := range list {
		events = append(events, w.stmt(s)...)
		if w.a.ctx.Err() != nil {
			return events
		}
	}
	for _, c := range nested {
		w.a.lowerCallable(c, w)
	}
	return events
}

func (w *walker) registerLocal(n *sitter.Node) *seqCallable {
	name := n.ChildByFieldName("name")
	if name == nil || n.ChildByFieldName("body") == nil {
		return nil
	}
	text := w.text(name)
	c := w.a.newCallable(w.f, nil, n, "local", text, w.c.local+"/"+text, w.c.scope)
	c.outer, c.participant = w.c, w.c.participant
	w.a.identify(c)
	w.locals[len(w.locals)-1][text] = c
	return c
}

func (w *walker) scoped(n *sitter.Node) []sequence.Event {
	w.push()
	defer w.pop()
	return w.stmt(n)
}

func (w *walker) isConst(n *sitter.Node) bool {
	first := n.Child(0)
	return n.Kind() == "lexical_declaration" && first != nil && w.text(first) == "const"
}

// declaration lowers the initializers of a declaration and declares its
// variables afterwards. A const initialized with new C is an exact C; a
// let or var, which may be reassigned, never is.
func (w *walker) declaration(n *sitter.Node) []sequence.Event {
	var events []sequence.Event
	isConst := w.isConst(n)
	for i := uint(0); i < n.NamedChildCount(); i++ {
		d := n.NamedChild(i)
		if d.Kind() != "variable_declarator" {
			continue
		}
		name, value := d.ChildByFieldName("name"), d.ChildByFieldName("value")
		events = append(events, w.expr(value)...)
		if name == nil {
			continue
		}
		if name.Kind() != "identifier" {
			for _, declared := range patternNames(name, w.src) {
				w.declare(declared, typeInfo{})
			}
			continue
		}
		var t typeInfo
		if value != nil {
			t = w.typeOf(value)
			t.exact = t.exact && isConst
		}
		if annotation := annotationText(d.ChildByFieldName("type"), w.src); annotation != "" && !t.exact {
			t = w.typeFromAnnotation(annotation)
		}
		w.declare(w.text(name), t)
	}
	return events
}

func terminates(n *sitter.Node) bool {
	if n == nil {
		return false
	}
	switch n.Kind() {
	case "break_statement", "return_statement", "throw_statement", "continue_statement":
		return true
	case "statement_block":
		return terminates(lastNamed(n))
	}
	return false
}

func anyBranchEvents(branches []sequence.Branch) bool {
	return slices.ContainsFunc(branches, func(b sequence.Branch) bool { return len(b.Events) > 0 })
}

func (w *walker) stmt(n *sitter.Node) []sequence.Event {
	if n == nil || w.a.ctx.Err() != nil {
		return nil
	}
	switch n.Kind() {
	case "statement_block":
		return w.block(n)
	case "expression_statement":
		return w.exprs(n)
	case "lexical_declaration", "variable_declaration":
		return w.declaration(n)
	case "return_statement":
		return append(w.exprs(n), w.event(sequence.Return, "return", n))
	case "throw_statement":
		return append(w.exprs(n), w.event(sequence.Return, "throw", n))
	case "if_statement":
		cond := n.ChildByFieldName("condition")
		events := w.expr(cond)
		then := w.scoped(n.ChildByFieldName("consequence"))
		var other []sequence.Event
		alt := n.ChildByFieldName("alternative")
		if alt != nil {
			if alt.Kind() == "else_clause" {
				alt = firstNonComment(alt)
			}
			other = w.scoped(alt)
		}
		kind := sequence.Opt
		if alt != nil {
			kind = sequence.Alt
		}
		return append(events, w.region(kind, "if "+labelText(w.text(cond)), n, then, other)...)
	case "while_statement":
		cond := n.ChildByFieldName("condition")
		inner := append(w.expr(cond), w.scoped(n.ChildByFieldName("body"))...)
		return w.region(sequence.Loop, "while "+labelText(w.text(cond)), n, inner, nil)
	case "do_statement":
		inner := w.scoped(n.ChildByFieldName("body"))
		cond := n.ChildByFieldName("condition")
		inner = append(inner, w.expr(cond)...)
		return w.region(sequence.Loop, "do-while "+labelText(w.text(cond)), n, inner, nil)
	case "for_statement":
		w.push()
		defer w.pop()
		init := n.ChildByFieldName("initializer")
		var before []sequence.Event
		if init != nil {
			before = w.stmt(init)
		}
		cond := n.ChildByFieldName("condition")
		inner := w.stmt(cond)
		inner = append(inner, w.scoped(n.ChildByFieldName("body"))...)
		inner = append(inner, w.expr(n.ChildByFieldName("increment"))...)
		label := "for"
		if cond != nil {
			label += " " + labelText(strings.TrimSuffix(strings.TrimSpace(w.text(cond)), ";"))
		}
		return append(before, w.region(sequence.Loop, label, n, inner, nil)...)
	case "for_in_statement":
		return w.forIn(n)
	case "switch_statement":
		return w.switchStatement(n)
	case "try_statement":
		return w.tryStatement(n)
	case "with_statement":
		return []sequence.Event{w.unsupported(n, "with statement: name resolution is dynamic and the body is not lowered")}
	case "labeled_statement":
		return w.stmt(lastNamed(n))
	case "break_statement", "continue_statement", "empty_statement", "comment", "debugger_statement",
		"function_declaration", "generator_function_declaration", "class_declaration", "abstract_class_declaration",
		"interface_declaration", "type_alias_declaration", "enum_declaration", "import_statement", "export_statement",
		"ambient_declaration", "internal_module", "module", "function_signature":
		return nil
	}
	return w.expr(n)
}

func (w *walker) forIn(n *sitter.Node) []sequence.Event {
	right, left := n.ChildByFieldName("right"), n.ChildByFieldName("left")
	events := w.expr(right)
	w.push()
	defer w.pop()
	of := hasToken(n, "of")
	var elem typeInfo
	if rt := w.typeOf(right); of && rt.elem != nil {
		elem = *rt.elem
		elem.exact = false
	}
	if left != nil && left.Kind() == "identifier" {
		w.declare(w.text(left), elem)
	} else {
		for _, name := range patternNames(left, w.src) {
			w.declare(name, typeInfo{})
		}
	}
	inner := w.scoped(n.ChildByFieldName("body"))
	word, label := "in", "for "
	if of {
		word = "of"
	}
	if hasToken(n, "await") {
		label += "await "
		note := w.event(sequence.Note, "for await; possible suspension at each iteration", n)
		note.Await = true
		inner = append([]sequence.Event{note}, inner...)
	}
	label += labelText(w.text(left)) + " " + word + " " + labelText(w.text(right))
	return append(events, w.region(sequence.Loop, label, n, inner, nil)...)
}

func (w *walker) switchStatement(n *sitter.Node) []sequence.Event {
	value := n.ChildByFieldName("value")
	events := w.expr(value)
	body := n.ChildByFieldName("body")
	if body == nil {
		return events
	}
	var cases []*sitter.Node
	for i := uint(0); i < body.NamedChildCount(); i++ {
		if c := body.NamedChild(i); c.Kind() == "switch_case" || c.Kind() == "switch_default" {
			cases = append(cases, c)
		}
	}
	var branches []sequence.Branch
	var labels []string
	hasDefault := false
	for i, c := range cases {
		caseValue := c.ChildByFieldName("value")
		if c.Kind() == "switch_default" {
			hasDefault = true
			labels = append(labels, "default")
		} else {
			labels = append(labels, "case "+labelText(w.text(caseValue)))
		}
		var statements []*sitter.Node
		for j := uint(0); j < c.NamedChildCount(); j++ {
			if s := c.NamedChild(j); !sameNode(s, caseValue) && s.Kind() != "comment" {
				statements = append(statements, s)
			}
		}
		if len(statements) == 0 && i+1 < len(cases) {
			continue
		}
		w.push()
		branchEvents := w.expr(caseValue)
		branchEvents = append(branchEvents, w.statements(statements)...)
		if len(statements) > 0 && i+1 < len(cases) && !terminates(statements[len(statements)-1]) {
			branchEvents = append(branchEvents, w.event(sequence.Note, "falls through to the next case; not modeled", c))
		}
		w.pop()
		branches = append(branches, sequence.Branch{Label: strings.Join(labels, ", "), Events: branchEvents})
		labels = nil
	}
	if !anyBranchEvents(branches) {
		return events
	}
	e := w.event(sequence.Alt, "switch "+labelText(w.text(value)), n)
	e.Branches, e.Exhaustive = branches, hasDefault
	return append(events, e)
}

func (w *walker) tryStatement(n *sitter.Node) []sequence.Event {
	e := w.event(sequence.Unsupported, "try/catch/finally source regions; exceptional transfer and the continuation are not modeled", n)
	e.Branches = append(e.Branches, sequence.Branch{Label: "try", Events: w.stmt(n.ChildByFieldName("body"))})
	if handler := n.ChildByFieldName("handler"); handler != nil {
		w.push()
		label := "catch"
		if parameter := handler.ChildByFieldName("parameter"); parameter != nil {
			label += " " + labelText(w.text(parameter))
			for _, name := range patternNames(parameter, w.src) {
				w.declare(name, typeInfo{})
			}
		}
		e.Branches = append(e.Branches, sequence.Branch{Label: label, Events: w.stmt(handler.ChildByFieldName("body"))})
		w.pop()
	}
	if finalizer := n.ChildByFieldName("finalizer"); finalizer != nil {
		e.Branches = append(e.Branches, sequence.Branch{Label: "finally (on normal and exceptional exits)", Events: w.stmt(finalizer.ChildByFieldName("body"))})
	}
	return []sequence.Event{e}
}

// ---- expressions ----

// exprs lowers the expression children of a statement.
func (w *walker) exprs(n *sitter.Node) []sequence.Event {
	var events []sequence.Event
	for i := uint(0); i < n.NamedChildCount(); i++ {
		events = append(events, w.expr(n.NamedChild(i))...)
	}
	return events
}

func chainReceiver(n *sitter.Node) *sitter.Node {
	switch n.Kind() {
	case "call_expression":
		return n.ChildByFieldName("function")
	case "member_expression", "subscript_expression":
		return n.ChildByFieldName("object")
	case "non_null_expression":
		return firstNonComment(n)
	}
	return nil
}

func hasOptionalChain(n *sitter.Node) bool {
	switch n.Kind() {
	case "call_expression", "member_expression", "subscript_expression":
		for i := uint(0); i < n.ChildCount(); i++ {
			if n.Child(i).Kind() == "optional_chain" {
				return true
			}
		}
	}
	return false
}

// optionalReceiver returns the receiver of the innermost ?. of a chain that no
// region covers yet, and the node holding that ?.
func (w *walker) optionalReceiver(n *sitter.Node) (cond, owner *sitter.Node) {
	for cur := n; cur != nil; cur = chainReceiver(cur) {
		if w.owners[cur.Id()] {
			break
		}
		if hasOptionalChain(cur) {
			owner, cond = cur, chainReceiver(cur)
		}
	}
	return cond, owner
}

// typeish reports a node that only names a type or carries syntax.
func typeish(kind string) bool {
	switch kind {
	case "comment", "type_annotation", "type_arguments", "type_parameters", "decorator", "type_identifier", "predefined_type":
		return true
	}
	return strings.HasSuffix(kind, "_type")
}

func (w *walker) expr(n *sitter.Node) []sequence.Event {
	if n == nil || w.a.ctx.Err() != nil || w.skip[n.Id()] {
		return nil
	}
	if cond, owner := w.optionalReceiver(n); cond != nil {
		events := w.expr(cond)
		w.owners[owner.Id()] = true
		w.skip[cond.Id()] = true
		inner := w.expr(n)
		return append(events, w.region(sequence.Opt, "?. only when the receiver is not null or undefined", n, inner, nil)...)
	}
	switch n.Kind() {
	case "arrow_function", "function_expression", "function", "generator_function", "class", "method_definition",
		"identifier", "this", "super", "comment", "shorthand_property_identifier", "property_identifier":
		return nil
	case "parenthesized_expression", "non_null_expression", "as_expression", "satisfies_expression":
		return w.expr(firstNonComment(n))
	case "type_assertion":
		return w.expr(lastNamed(n))
	case "call_expression":
		return w.invocation(n)
	case "new_expression":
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
	case "member_expression":
		events := w.expr(n.ChildByFieldName("object"))
		if e := w.accessorEvent(n, getMember); e != nil {
			events = append(events, *e)
		}
		return events
	case "assignment_expression", "augmented_assignment_expression":
		return w.assignment(n)
	case "binary_expression":
		left, right := n.ChildByFieldName("left"), n.ChildByFieldName("right")
		events := w.expr(left)
		op := strings.TrimSpace(w.text(n.ChildByFieldName("operator")))
		rhs := w.expr(right)
		if op == "&&" || op == "||" || op == "??" {
			return append(events, w.region(sequence.Opt, "short-circuit "+op+" right operand", right, rhs, nil)...)
		}
		return append(events, rhs...)
	case "ternary_expression":
		cond := n.ChildByFieldName("condition")
		events := w.expr(cond)
		return append(events, w.region(sequence.Alt, "?: "+labelText(w.text(cond)), n, w.expr(n.ChildByFieldName("consequence")), w.expr(n.ChildByFieldName("alternative")))...)
	case "jsx_element", "jsx_self_closing_element", "jsx_fragment":
		return w.jsx(n)
	}
	var events []sequence.Event
	for i := uint(0); i < n.NamedChildCount(); i++ {
		if c := n.NamedChild(i); !typeish(c.Kind()) {
			events = append(events, w.expr(c)...)
		}
	}
	return events
}

func (w *walker) assignment(n *sitter.Node) []sequence.Event {
	left, right := unwrap(n.ChildByFieldName("left")), n.ChildByFieldName("right")
	op := "="
	if operator := n.ChildByFieldName("operator"); operator != nil {
		op = strings.TrimSpace(w.text(operator))
	}
	var events []sequence.Event
	member := left != nil && left.Kind() == "member_expression"
	switch {
	case member:
		events = w.expr(left.ChildByFieldName("object"))
		if op != "=" {
			if e := w.accessorEvent(left, getMember); e != nil {
				events = append(events, *e)
			}
		}
	case left != nil && left.Kind() == "subscript_expression":
		events = w.expr(left)
	}
	rhs := w.expr(right)
	if op == "||=" || op == "&&=" || op == "??=" {
		events = append(events, w.region(sequence.Opt, "short-circuit "+op+" right operand", right, rhs, nil)...)
	} else {
		events = append(events, rhs...)
	}
	if member {
		if e := w.accessorEvent(left, setMember); e != nil {
			events = append(events, *e)
		}
	}
	return events
}

// accessorEvent is the call of a getter or setter of a resolved class that has
// a selected body. A plain property is not a call.
func (w *walker) accessorEvent(n *sitter.Node, k memberKind) *sequence.Event {
	object := n.ChildByFieldName("object")
	name := w.propName(n.ChildByFieldName("property"))
	if object == nil || name == "" || object.Kind() == "super" {
		return nil
	}
	recv := w.typeOf(object)
	if recv.class == nil || recv.static || recv.promise {
		return nil
	}
	b, ok := w.a.bindMember(recv, k, name)
	if !ok {
		return nil
	}
	e := w.eventFor(n, w.callLabel(callInfo{b: b, label: labelText(w.text(n))}), b)
	return &e
}

func (w *walker) eventFor(n *sitter.Node, label string, b callBinding) sequence.Event {
	e := w.event(sequence.Call, label, n)
	e.Dispatch, e.Evidence = b.dispatch, b.evidence
	if e.Dispatch == "" {
		e.Dispatch = dispatchUnresolved
	}
	if t := b.target; t != nil && t.id != "" && b.dispatch == dispatchDirect {
		e.Target = t.id
		if t.async {
			e.Kind = sequence.Async
		}
	} else if e.Dispatch == dispatchDirect {
		e.Dispatch = dispatchUnresolved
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

func (w *walker) callLabel(ci callInfo) string {
	switch {
	case ci.b.target != nil:
		return ci.b.target.local
	case ci.b.decl != nil && (ci.b.dispatch == dispatchVirtual || ci.b.dispatch == dispatchInterface):
		return ci.b.decl.local
	}
	return ci.label
}

// ---- calls ----

func (w *walker) argEvents(list *sitter.Node) []sequence.Event {
	if list == nil {
		return nil
	}
	if list.Kind() != "arguments" {
		return w.expr(list)
	}
	return w.exprs(list)
}

func (w *walker) invocation(n *sitter.Node) []sequence.Event {
	ci := w.bindCall(n)
	var events []sequence.Event
	if ci.receiver != nil {
		events = w.expr(ci.receiver)
	}
	events = append(events, w.argEvents(n.ChildByFieldName("arguments"))...)
	if ci.none {
		return events
	}
	return append(events, w.eventFor(n, w.callLabel(ci), ci.b))
}

func (w *walker) bindCall(call *sitter.Node) callInfo {
	fn := call.ChildByFieldName("function")
	inner := unwrap(fn)
	ci := callInfo{label: labelText(w.text(fn))}
	if inner == nil {
		ci.b = unresolved("the call has no statically named callee")
		return ci
	}
	switch inner.Kind() {
	case "super":
		ci.label = "super(...)"
		ci.b, ci.none = w.superCall()
	case "import":
		ci.b = callBinding{dispatch: dispatchImport, evidence: "import(): the module is loaded at run time"}
	case "identifier":
		ci.b = w.identifierCall(w.text(inner))
	case "member_expression":
		ci.receiver, ci.b = w.memberCall(call, inner)
	case "subscript_expression":
		ci.receiver = inner
		ci.b = callBinding{dispatch: dispatchDynamic, evidence: "computed member name: the callee is chosen at run time"}
	case "arrow_function", "function_expression", "function", "generator_function":
		ci.b = callBinding{dispatch: dispatchFunction, evidence: "immediately invoked function expression: its body is not expanded"}
	case "call_expression":
		ci.receiver = inner
		ci.b = callBinding{dispatch: dispatchFunction, evidence: "the called function is the result of another call"}
	default:
		ci.receiver = inner
		ci.b = unresolved("the called expression is not a statically named function")
	}
	return ci
}

func (w *walker) identifierCall(name string) callBinding {
	if _, local, ok := w.lookupLexical(name); ok {
		if local != nil {
			return classifyValue(local)
		}
		return callBinding{dispatch: dispatchFunction, evidence: "a parameter or local variable holds the function"}
	}
	return w.valueBinding(w.a.ref(w.f, w.c.scope, name))
}

// valueBinding binds a call of a name that the linker resolved.
func (w *walker) valueBinding(b binding) callBinding {
	switch d := w.a.declOf(b); {
	case d != nil && d.value != nil:
		return classifyValue(d.value)
	case d != nil:
		return unresolved("a class or interface is not called without new")
	case b.external != "":
		return callBinding{dispatch: dispatchExternal, evidence: "imported from " + b.external + ", which is not a selected source"}
	}
	return unresolved("the name is not declared in the selected sources")
}

func (w *walker) memberCall(call, inner *sitter.Node) (*sitter.Node, callBinding) {
	object := inner.ChildByFieldName("object")
	name := w.propName(inner.ChildByFieldName("property"))
	if object == nil || name == "" {
		return nil, unresolved("the member name is not a plain identifier")
	}
	if object.Kind() == "super" {
		return nil, w.superMember(name)
	}
	rt := w.typeOf(object)
	switch {
	case rt.promise && (name == "then" || name == "catch" || name == "finally"):
		b := callBinding{dispatch: dispatchPromise, evidence: "Promise callback: the microtask queue runs it later"}
		if args := call.ChildByFieldName("arguments"); args != nil {
			for i := uint(0); i < args.NamedChildCount(); i++ {
				if fn := w.typeOf(args.NamedChild(i)).fn; fn != nil {
					b.candidates = append(b.candidates, fn)
				}
			}
		}
		return object, b
	case rt.promise:
		return object, unresolved("member of a Promise")
	case rt.ns != nil:
		return object, w.valueBinding(w.a.nsMember(*rt.ns, name))
	case rt.class != nil:
		return object, w.classMember(rt, name)
	case rt.fn != nil:
		return object, callBinding{dispatch: dispatchFunction, evidence: "member of a function value"}
	case rt.text != "":
		return object, callBinding{dispatch: dispatchExternal, evidence: "member of an " + rt.text}
	}
	return object, unresolved("the receiver type is not proven")
}

func (w *walker) classMember(rt typeInfo, name string) callBinding {
	k := methodMember
	if rt.static {
		k = staticMember
	}
	if b, ok := w.a.bindMember(rt, k, name); ok {
		return b
	}
	if field, _ := w.a.lookupField(rt.class, name, rt.static); field != nil {
		arrow := field.arrow
		switch {
		case arrow == nil:
			return callBinding{dispatch: dispatchFunction, evidence: "property of function type: the function value is not known"}
		case field.private && field.readonly && !field.assigned && !field.static && arrow.body != nil:
			return callBinding{dispatch: dispatchDirect, target: arrow, decl: arrow, evidence: "private readonly arrow function field that the constructor does not reassign"}
		}
		return callBinding{dispatch: dispatchFunction, decl: arrow, candidates: []*seqCallable{arrow}, evidence: "arrow function field: the property may hold another function"}
	}
	if _, open := w.a.lookup(rt.class, k, name); open {
		return unresolved("member lookup reaches a base class that is not a selected declaration")
	}
	return unresolved("the member is not declared by the selected class")
}

func (w *walker) superMember(name string) callBinding {
	owner := w.c.owner
	if owner == nil || owner.base == nil {
		return unresolved("the base class is not a selected declaration")
	}
	k := methodMember
	if w.c.static {
		k = staticMember
	}
	if b, ok := w.a.bindMember(typeInfo{class: owner.base, static: w.c.static, exact: true}, k, name); ok {
		return b
	}
	return unresolved("the member is not declared along the base chain")
}

// superCall binds super(...) to the nearest explicit base constructor. An
// absent one is the implicit default constructor, which has no event.
func (w *walker) superCall() (callBinding, bool) {
	owner := w.c.owner
	if owner == nil || w.c.kind != "ctor" {
		return unresolved("super call outside a constructor"), false
	}
	if owner.base == nil {
		if owner.openBase {
			return unresolved("the base class is not a selected declaration"), false
		}
		return callBinding{}, true
	}
	ctor, open := w.a.findCtor(owner.base)
	switch {
	case ctor != nil && ctor.body != nil:
		return callBinding{dispatch: dispatchDirect, target: ctor, decl: ctor, evidence: "explicit base class constructor"}, false
	case open:
		return unresolved("the base constructor lookup leaves the selected declarations"), false
	}
	return callBinding{}, true
}

func (w *walker) creation(n *sitter.Node) []sequence.Event {
	events := w.argEvents(n.ChildByFieldName("arguments"))
	constructor := unwrap(n.ChildByFieldName("constructor"))
	label := "new " + labelText(w.text(constructor))
	rt := w.typeOf(constructor)
	var b callBinding
	switch {
	case rt.class != nil && rt.static && !rt.exact:
		b = unresolved("the runtime constructor is not proven")
	case rt.class != nil && rt.static && rt.class.kind == "class":
		label = "new " + rt.class.local
		ctor, open := w.a.findCtor(rt.class)
		switch {
		case ctor != nil && ctor.body != nil:
			b = callBinding{dispatch: dispatchDirect, target: ctor, decl: ctor, evidence: "nearest explicit constructor of a fully resolved class chain"}
		case open:
			b = unresolved("the constructor lookup leaves the selected declarations")
		default:
			return events
		}
	case rt.class != nil && rt.static:
		b = unresolved("an abstract class cannot be constructed")
	case rt.text != "":
		b = callBinding{dispatch: dispatchExternal, evidence: "constructs an " + rt.text}
	default:
		b = unresolved("the constructed class is not a selected declaration")
	}
	return append(events, w.eventFor(n, label, b))
}

// ---- JSX ----

func (w *walker) jsx(n *sitter.Node) []sequence.Event {
	var events []sequence.Event
	var name *sitter.Node
	switch n.Kind() {
	case "jsx_element":
		open := n.ChildByFieldName("open_tag")
		if open != nil {
			name = open.ChildByFieldName("name")
			events = w.jsxChildren(open, name)
		}
		for i := uint(0); i < n.NamedChildCount(); i++ {
			if c := n.NamedChild(i); !sameNode(c, open) && c.Kind() != "jsx_closing_element" {
				events = append(events, w.expr(c)...)
			}
		}
	case "jsx_self_closing_element":
		name = n.ChildByFieldName("name")
		events = w.jsxChildren(n, name)
	default:
		return w.exprs(n)
	}
	return append(events, w.jsxComponent(n, name)...)
}

// jsxChildren lowers the attribute expressions of a tag.
func (w *walker) jsxChildren(tag, name *sitter.Node) []sequence.Event {
	var events []sequence.Event
	for i := uint(0); i < tag.NamedChildCount(); i++ {
		if c := tag.NamedChild(i); !sameNode(c, name) && !typeish(c.Kind()) {
			events = append(events, w.expr(c)...)
		}
	}
	return events
}

func (w *walker) jsxComponent(n, name *sitter.Node) []sequence.Event {
	if name == nil {
		return nil
	}
	text := compact(w.text(name))
	first, _ := firstRune(text)
	if !unicode.IsUpper(first) && !strings.Contains(text, ".") {
		return nil
	}
	b := callBinding{dispatch: dispatchJSX, evidence: "JSX component: the framework renders it later; its body is not expanded"}
	if root, _, _ := strings.Cut(text, "."); !w.shadowed(root) {
		if d := w.a.declOf(w.a.ref(w.f, w.c.scope, text)); d != nil {
			switch {
			case d.value != nil:
				b.candidates = []*seqCallable{d.value}
			case d.class != nil:
				if m, _ := w.a.lookup(d.class, methodMember, "render"); m != nil {
					b.candidates = []*seqCallable{m}
				}
			}
		}
	}
	return []sequence.Event{w.eventFor(n, "<"+text+">", b)}
}

func firstRune(s string) (rune, bool) {
	for _, r := range s {
		return r, true
	}
	return 0, false
}

func (w *walker) shadowed(name string) bool {
	_, _, ok := w.lookupLexical(name)
	return ok
}

// ---- types ----

// typeOf is what the walker proves about an expression.
func (w *walker) typeOf(n *sitter.Node) typeInfo {
	if n == nil {
		return typeInfo{}
	}
	switch n.Kind() {
	case "parenthesized_expression", "non_null_expression", "satisfies_expression":
		return w.typeOf(firstNonComment(n))
	case "as_expression":
		if t := lastNamed(n); t != nil && n.NamedChildCount() > 1 {
			if text := compact(w.text(t)); text != "const" {
				return w.typeFromAnnotation(text)
			}
		}
		return w.typeOf(firstNonComment(n))
	case "type_assertion":
		if t := firstNonComment(n); t != nil && n.NamedChildCount() > 1 {
			return w.typeFromAnnotation(strings.TrimSuffix(strings.TrimPrefix(compact(w.text(t)), "<"), ">"))
		}
	case "identifier":
		name := w.text(n)
		if name == "undefined" {
			return typeInfo{}
		}
		if t, _, ok := w.lookupLexical(name); ok {
			return t
		}
		return w.a.bindType(w.a.ref(w.f, w.c.scope, name))
	case "this":
		return w.this
	case "new_expression":
		if rt := w.typeOf(unwrap(n.ChildByFieldName("constructor"))); rt.class != nil && rt.static && rt.class.kind == "class" {
			return typeInfo{class: rt.class, exact: rt.exact}
		}
	case "await_expression":
		t := w.typeOf(firstNonComment(n))
		t.promise = false
		return t
	case "member_expression":
		object, name := n.ChildByFieldName("object"), w.propName(n.ChildByFieldName("property"))
		if object == nil || name == "" || object.Kind() == "super" {
			return typeInfo{}
		}
		return w.memberType(w.typeOf(object), name)
	case "subscript_expression":
		if rt := w.typeOf(n.ChildByFieldName("object")); rt.elem != nil {
			t := *rt.elem
			t.exact = false
			return t
		}
	case "call_expression":
		fn := unwrap(n.ChildByFieldName("function"))
		if fn == nil {
			return typeInfo{}
		}
		if fn.Kind() == "member_expression" {
			if object := fn.ChildByFieldName("object"); object != nil && object.Kind() == "identifier" && w.text(object) == "Promise" && !w.shadowed("Promise") {
				return typeInfo{promise: true}
			}
		}
		ci := w.bindCall(n)
		c := ci.b.target
		if c == nil {
			c = ci.b.decl
		}
		if c != nil {
			return w.a.returnType(c)
		}
	}
	return typeInfo{}
}

func (w *walker) memberType(recv typeInfo, name string) typeInfo {
	switch {
	case recv.ns != nil:
		return w.a.bindType(w.a.nsMember(*recv.ns, name))
	case recv.class != nil && recv.promise:
		return typeInfo{}
	case recv.class != nil:
		if field, owner := w.a.lookupField(recv.class, name, recv.static); field != nil {
			return w.a.fieldType(field, owner)
		}
		if recv.static {
			if m, _ := w.a.lookup(recv.class, staticMember, name); m != nil {
				return typeInfo{fn: m}
			}
			return typeInfo{}
		}
		if g, _ := w.a.lookup(recv.class, getMember, name); g != nil {
			return w.a.returnType(g)
		}
		if m, _ := w.a.lookup(recv.class, methodMember, name); m != nil {
			return typeInfo{fn: m}
		}
	case recv.text != "":
		return typeInfo{text: recv.text}
	}
	return typeInfo{}
}

// fieldType is the type of a property. A private readonly field initialized
// with new C that the constructor never assigns holds exactly a C.
func (a *seqAnalysis) fieldType(field *seqField, owner *seqClass) typeInfo {
	if field.arrow != nil {
		return typeInfo{fn: field.arrow}
	}
	var created *seqClass
	if field.newClass != "" {
		if d := a.declOf(a.ref(owner.file, owner.scope, field.newClass)); d != nil && d.class != nil && d.class.kind == "class" {
			created = d.class
		}
	}
	if created != nil && field.private && field.readonly && !field.static && !field.assigned {
		return typeInfo{class: created, exact: true}
	}
	if field.typ != "" {
		return a.parseType(owner.file, owner.scope, owner.tparams, field.typ)
	}
	if created != nil {
		return typeInfo{class: created}
	}
	return typeInfo{}
}
