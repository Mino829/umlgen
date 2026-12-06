package kotlin

import (
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	sitter "github.com/tree-sitter/go-tree-sitter"

	"github.com/Mino829/umlgen/internal/relations"
	"github.com/Mino829/umlgen/internal/sequence"
)

// walker lowers one callable body to ordered events. Receivers and arguments
// come before their call; a lambda runs in place only for the listed scope,
// loop and coroutine-block functions; calls it cannot prove stay unexpanded.
type walker struct {
	a       *seqAnalysis
	c       *seqCallable
	f       *seqFile
	scopes  []map[string]local
	recv    []receiver
	tparams map[string]bool
	// frames are the labels of the lambdas being inlined.
	frames []string
	// skip holds receivers whose events an enclosing ?. region already has;
	// owners holds the nodes whose ?. such a region covers.
	skip   map[uintptr]bool
	owners map[uintptr]bool
	// captured counts the scopes of the body declaring a local class whose
	// member is lowered; classRecv indexes that class's receiver in recv.
	// A member of the class hides a captured local of the same name.
	captured, classRecv int
	// exit is the label of an inlined lambda that a return@label has left
	// unconditionally; statements up to that lambda's end are not lowered.
	exit string
	// pending is the label of an inlined lambda that the last lowered
	// statement may have left, by a return@label in code that may not run;
	// the statements after it run only on the path that did not return.
	pending string
	// types holds the type typeOf proved for each node.
	types map[uintptr]typeInfo
}

// local is a parameter, variable, local function or local class.
type local struct {
	t       typeInfo
	fn      *seqCallable
	class   *seqClass
	mutable bool
}

// receiver is an implicit receiver: this of a class, of an extension, or of
// a lambda with receiver. unknown marks a receiver whose members are not
// known, which may declare any name.
type receiver struct {
	t       typeInfo
	label   string
	unknown bool
}

// argList holds the arguments of a call in written order.
type argList struct {
	values []*sitter.Node
	names  []string
	// spread marks the arguments written with the spread operator *.
	spread []bool
	// lambda is the trailing lambda and label its label without @.
	lambda   *sitter.Node
	label    string
	infix    bool
	operator bool
}

// isSpread reports whether argument i is written as *value.
func (a argList) isSpread(i int) bool { return i < len(a.spread) && a.spread[i] }

// callInfo is the resolution of one call; static marks a receiver that only
// names a type or object, which has no events of its own.
type callInfo struct {
	b      callBinding
	label  string
	static bool
}

func (a *seqAnalysis) lowerCallable(c *seqCallable, parent *walker) {
	c.lowered = true
	if c.kind == "lambda" && c.prop != nil && c.prop.fn == c && c.prop.typ != "" {
		// A property lambda adds the receiver of its declared function type.
		c.lambdaRecv = a.functionReceiver(c.file, c.owner, nil, c.prop.typ, c.prop.name)
	}
	w := &walker{a: a, c: c, f: c.file, tparams: map[string]bool{}, skip: map[uintptr]bool{}, owners: map[uintptr]bool{}}
	switch {
	case parent != nil:
		w.scopes = slices.Clone(parent.scopes)
		w.recv = slices.Clone(parent.recv)
		maps.Copy(w.tparams, parent.tparams)
		w.captured, w.classRecv = parent.captured, parent.classRecv
		if c.outer == nil && c.owner != nil {
			// A member of a local class or object expression, lowered where
			// the class is declared, also has the class as receiver.
			w.captured, w.classRecv = len(w.scopes), len(w.recv)
			w.recv = append(w.recv, receiver{t: typeInfo{class: c.owner, exact: c.owner.closed()}, label: c.owner.name})
		}
	case lexical(c.owner):
		// The locals of the declaring body are not known here and may
		// shadow any outer name, as a receiver of unknown type does.
		w.recv = classReceivers(c.owner)
		own := w.recv[len(w.recv)-1]
		w.recv = append(w.recv[:len(w.recv)-1], receiver{unknown: true, label: "local scope"}, own)
	default:
		w.recv = classReceivers(c.owner)
	}
	if c.owner != nil {
		maps.Copy(w.tparams, c.owner.tparams)
	}
	maps.Copy(w.tparams, c.tparams)
	receiverText := c.receiver
	if receiverText == "" && c.prop != nil && (c.kind == "get" || c.kind == "set") {
		// The accessors of an extension property have its receiver.
		receiverText = c.prop.receiver
	}
	if receiverText != "" {
		w.recv = append(w.recv, receiverFor(w.typeFrom(receiverText), c.name))
	}
	if c.lambdaRecv != nil {
		w.recv = append(w.recv, *c.lambdaRecv)
	}
	w.push()
	for _, p := range c.params {
		t := w.typeFrom(p.typ)
		if p.vararg {
			t = typeInfo{external: "kotlin.Array"}
		}
		w.declare(p.name, local{t: t})
	}
	var body []sequence.Event
	switch {
	case c.kind == "ctor" && c == c.owner.primary:
		body = w.primaryBody(c.owner)
	case c.kind == "ctor":
		body = w.secondaryBody(c)
	case c.kind == "init" && c.owner.kind != "entry":
		// An object expression, a named object and a companion construct
		// their superclass, then run their initializers: the expression
		// where it is evaluated, a named object on first access.
		body = w.primaryBody(c.owner)
	case c.kind == "init":
		body = w.initializers(c.owner)
	case c.body.Kind() == "lambda_literal":
		body = w.lambdaBody(c.body)
	case c.body.Kind() == "anonymous_function":
		body = w.functionBody(firstChild(c.body, "function_body"))
	default:
		body = w.functionBody(c.body)
	}
	w.pop()
	a.program.Callables = append(a.program.Callables, sequence.Callable{
		ID: c.id, Selector: c.selector, Qualified: c.qualified, Local: c.local, Name: c.name, Participant: c.participant,
		Returns: c.returns, File: c.file.path, Span: nodeSpan(c.node), Body: body,
	})
}

// classReceivers are the implicit this receivers inside members of c,
// outermost first: enclosing instances of inner, local and anonymous classes.
func classReceivers(c *seqClass) []receiver {
	if c == nil {
		return nil
	}
	var outer []receiver
	switch {
	case c.enclosing != nil:
		outer = classReceivers(c.enclosing.owner)
	case c.outer != nil && (c.kind == "entry" || c.node != nil && hasInner(c)):
		outer = classReceivers(c.outer)
	}
	return append(outer, receiver{t: typeInfo{class: c, exact: c.closed()}, label: c.name})
}

func hasInner(c *seqClass) bool { return c.file.p.modifierWords(c.node)["inner"] }

// lexical reports a class declared inside a body, or nested in one that is.
func lexical(c *seqClass) bool {
	for k := c; k != nil; k = k.outer {
		if k.enclosing != nil {
			return true
		}
	}
	return false
}

// lowerLocalClass lowers the callables of a local class or object expression
// where it is declared, so that they see the locals they capture.
func (w *walker) lowerLocalClass(c *seqClass) {
	for _, m := range c.own {
		if m.body != nil && !m.lowered {
			w.a.lowerCallable(m, w)
		}
	}
}

func (w *walker) push() { w.scopes = append(w.scopes, map[string]local{}) }

func (w *walker) pop() { w.scopes = w.scopes[:len(w.scopes)-1] }

func (w *walker) declare(name string, l local) { w.scopes[len(w.scopes)-1][name] = l }

func (w *walker) lookup(name string) (local, bool) {
	for i := len(w.scopes) - 1; i >= 0; i-- {
		if l, ok := w.scopes[i][name]; ok {
			if i < w.captured && w.memberHides(name) {
				return local{}, false
			}
			return l, true
		}
	}
	return local{}, false
}

// memberHides reports a member of a local class, or of a receiver inside
// it, that is closer than the locals the class captures.
func (w *walker) memberHides(name string) bool {
	for _, r := range w.recv[w.classRecv:] {
		if r.t.class != nil && w.declaresMember(r.t.class, name) {
			return true
		}
	}
	return false
}

func (w *walker) text(n *sitter.Node) string { return w.f.text(n) }

func (w *walker) typeFrom(text string) typeInfo {
	return w.a.resolveType(w.f, w.c.owner, w.tparams, text)
}

// labelText is source text joined to one line and cut for a diagram label.
func labelText(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > 72 {
		return string([]rune(s)[:72]) + "..."
	}
	return s
}

func (w *walker) event(kind sequence.Kind, label string, n *sitter.Node) sequence.Event {
	return sequence.Event{Kind: kind, Label: label, File: w.f.path, Span: nodeSpan(n)}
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

func (w *walker) eventFor(n *sitter.Node, label string, b callBinding) sequence.Event {
	e := w.event(sequence.Call, label, n)
	e.Dispatch, e.Evidence, e.Await = b.dispatch, b.evidence, b.await
	if e.Dispatch == "" {
		e.Dispatch = dispatchUnresolved
	}
	if t := b.target; t != nil && t.id != "" && b.dispatch == dispatchDirect {
		e.Target = t.id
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

func callLabel(ci callInfo) string {
	switch {
	case ci.b.target != nil && ci.b.dispatch == dispatchDirect:
		return ci.b.target.local
	case ci.b.decl != nil && (ci.b.dispatch == dispatchVirtual || ci.b.dispatch == dispatchInterface):
		return ci.b.decl.local
	}
	return ci.label
}

// demote keeps a binding that another declaration may shadow as a candidate.
func demote(b callBinding, reason string) callBinding {
	if b.dispatch != dispatchDirect {
		return b
	}
	u := unresolved(reason, b.target)
	u.decl, u.await = b.decl, b.await
	u.prop, u.propRecv = b.prop, b.propRecv
	return u
}

// ---- bodies and statements ----

func (w *walker) functionBody(n *sitter.Node) []sequence.Event {
	if n == nil {
		return nil
	}
	if hasToken(n, "=") {
		return w.expr(firstNamed(n))
	}
	return w.statements(firstChild(n, "statements"))
}

func (w *walker) lambdaBody(n *sitter.Node) []sequence.Event {
	// Whether the lambda takes an implicit it is not known; an unknown it
	// shadows an outer one, which is conservative.
	w.declareLambdaParams(n, typeInfo{}, true)
	return w.statements(firstChild(n, "statements"))
}

// declareLambdaParams declares the parameters of lambda n; it is the type of
// the first one. implicit reports that a lambda without a parameter list
// takes one parameter, it; a lambda without parameters leaves an enclosing
// it visible.
func (w *walker) declareLambdaParams(n *sitter.Node, it typeInfo, implicit bool) {
	params := firstChild(n, "lambda_parameters")
	if params == nil {
		if implicit {
			w.declare("it", local{t: it})
		}
		return
	}
	for i := uint(0); i < params.NamedChildCount(); i++ {
		p := params.NamedChild(i)
		t := typeInfo{}
		if i == 0 {
			t = it
		}
		switch p.Kind() {
		case "variable_declaration":
			if name := firstChild(p, "simple_identifier"); name != nil {
				if declared := w.f.p.typeAfterColon(p); declared != "" {
					t = w.typeFrom(declared)
				}
				w.declare(w.text(name), local{t: t})
			}
		case "multi_variable_declaration":
			w.declareNames(p)
		}
	}
}

func (w *walker) declareNames(n *sitter.Node) {
	for i := uint(0); i < n.NamedChildCount(); i++ {
		if v := n.NamedChild(i); v.Kind() == "variable_declaration" {
			if name := firstChild(v, "simple_identifier"); name != nil {
				w.declare(w.text(name), local{})
			}
		}
	}
}

func (w *walker) statements(n *sitter.Node) []sequence.Event {
	if n == nil {
		return nil
	}
	return w.run(statementNodes(n), w.stmt)
}

// statementNodes are the named children of n that are not comments.
func statementNodes(n *sitter.Node) []*sitter.Node {
	var nodes []*sitter.Node
	for i := uint(0); i < n.NamedChildCount(); i++ {
		if s := n.NamedChild(i); !isComment(s) {
			nodes = append(nodes, s)
		}
	}
	return nodes
}

// run lowers stmts in order until an unconditional labeled exit. After a
// statement that may have left an inlined lambda, the rest runs only on the
// path that did not return, so it is lowered inside an opt region, and the
// enclosing statements learn the exit through pending.
func (w *walker) run(stmts []*sitter.Node, lower func(*sitter.Node) []sequence.Event) []sequence.Event {
	// An exit left pending by code lowered before this list, such as the
	// other branch of an if, stays pending.
	outer := w.pending
	defer func() {
		if w.pending == "" {
			w.pending = outer
		}
	}()
	var events []sequence.Event
	for i, s := range stmts {
		if w.a.ctx.Err() != nil {
			break
		}
		w.pending = ""
		events = append(events, lower(s)...)
		if w.exit != "" {
			break
		}
		if left := w.pending; left != "" && i+1 < len(stmts) {
			rest := w.run(stmts[i+1:], lower)
			w.pending = left
			return append(events, w.region(sequence.Opt, "only when return@"+left+" did not leave the lambda", stmts[i+1], rest, nil)...)
		}
	}
	return events
}

// conditionally lowers code that may not run: a labeled exit inside it does
// not end the enclosing inlined lambda, but leaves the rest of it pending.
func (w *walker) conditionally(lower func() []sequence.Event) []sequence.Event {
	saved := w.exit
	w.exit = ""
	events := lower()
	if w.exit != "" {
		w.pending = w.exit
	}
	w.exit = saved
	return events
}

func (w *walker) block(n *sitter.Node) []sequence.Event {
	w.push()
	defer w.pop()
	return w.statements(n)
}

// controlBody lowers a control_structure_body: a block or one statement.
func (w *walker) controlBody(n *sitter.Node) []sequence.Event {
	if n == nil {
		return nil
	}
	return w.conditionally(func() []sequence.Event {
		w.push()
		defer w.pop()
		return w.run(statementNodes(n), func(s *sitter.Node) []sequence.Event {
			if s.Kind() == "statements" {
				return w.statements(s)
			}
			return w.stmt(s)
		})
	})
}

func (w *walker) stmt(n *sitter.Node) []sequence.Event {
	if n == nil || w.a.ctx.Err() != nil {
		return nil
	}
	switch n.Kind() {
	case "property_declaration":
		return w.localProperty(n)
	case "function_declaration":
		w.localFunction(n)
		return nil
	case "class_declaration", "object_declaration":
		if c := w.a.localClass[n.Id()]; c != nil {
			w.declare(c.name, local{class: c})
			w.lowerLocalClass(c)
		}
		return nil
	case "for_statement":
		return w.forStatement(n)
	case "while_statement":
		cond, body := firstNamed(n), firstChild(n, "control_structure_body")
		inner := append(w.expr(cond), w.controlBody(body)...)
		return w.region(sequence.Loop, "while "+labelText(w.text(cond)), n, inner, nil)
	case "do_while_statement":
		body := firstChild(n, "control_structure_body")
		cond := lastNamed(n)
		if cond == body {
			cond = nil
		}
		inner := append(w.controlBody(body), w.expr(cond)...)
		return w.region(sequence.Loop, "do-while "+labelText(w.text(cond)), n, inner, nil)
	case "statements":
		return w.block(n)
	case "getter", "setter", "type_alias", "label", "line_comment", "multiline_comment":
		return nil
	}
	return w.expr(n)
}

// localProperty lowers the initializer of a local variable and declares it
// afterwards. A val holding a lambda calls that lambda directly.
func (w *walker) localProperty(n *sitter.Node) []sequence.Event {
	var events []sequence.Event
	var init, delegate *sitter.Node
	assigned := false
	for i := uint(0); i < n.ChildCount(); i++ {
		child := n.Child(i)
		switch {
		case child.Kind() == "=":
			assigned = true
		case assigned && child.IsNamed() && !isComment(child):
			init, assigned = child, false
		case child.Kind() == "property_delegate":
			delegate = firstNamed(child)
		}
	}
	mutable := false
	if kind := firstChild(n, "binding_pattern_kind"); kind != nil && w.text(kind) == "var" {
		mutable = true
	}
	vd := firstChild(n, "variable_declaration")
	declared := ""
	if vd != nil {
		declared = w.f.p.typeAfterColon(vd)
	}
	var fn *seqCallable
	if init != nil && (init.Kind() == "lambda_literal" || init.Kind() == "anonymous_function") {
		// The declared function type decides the lambda's implicit receiver.
		var recv *receiver
		if declared != "" {
			recv = w.a.functionReceiver(w.f, w.c.owner, w.tparams, declared, propertyName(w.f, n))
		}
		fn = w.lambda(init, recv)
	} else {
		events = w.expr(init)
	}
	events = append(events, w.expr(delegate)...)
	if vd != nil {
		name := firstChild(vd, "simple_identifier")
		if name == nil {
			return events
		}
		var t typeInfo
		if declared != "" {
			t = w.typeFrom(declared)
		}
		if init != nil && delegate == nil {
			// A var keeps its declared static type: an assignment may replace
			// the initializer's runtime class.
			it := w.typeOf(init)
			if declared == "" || !mutable && it.exact && t.class != nil && it.class != nil && isSubclass(it.class, t.class) {
				t = it
			}
		}
		if mutable {
			t.exact = false
			if t.fn != nil {
				t = typeInfo{fnType: true}
			}
			fn = nil
		}
		w.declare(w.text(name), local{t: t, fn: fn, mutable: mutable})
	} else if multi := firstChild(n, "multi_variable_declaration"); multi != nil {
		w.declareNames(multi)
	}
	return events
}

// localFunction registers, declares and lowers a local function.
func (w *walker) localFunction(n *sitter.Node) {
	name := firstChild(n, "simple_identifier")
	if name == nil {
		return
	}
	c := w.a.newCallable(w.f, w.c.owner, w.c, n, "local", w.text(name))
	w.a.function(w.f, c, n)
	w.a.identify(c)
	w.declare(c.name, local{fn: c})
	if c.body != nil {
		w.a.lowerCallable(c, w)
	}
}

// lambda registers a lambda that does not run where it is written as its own
// callable and lowers it once.
func (w *walker) lambda(n *sitter.Node, recv *receiver) *seqCallable {
	if c := w.a.lambdas[n.Id()]; c != nil {
		return c
	}
	pos := n.StartPosition()
	c := w.a.newCallable(w.f, w.c.owner, w.c, n, "lambda", fmt.Sprintf("lambda@%d:%d", pos.Row+1, pos.Column+1))
	c.body, c.lambdaRecv = n, recv
	if n.Kind() == "anonymous_function" {
		c.params = readParams(w.f, firstChild(n, "function_value_parameters"))
		c.returns = w.f.p.typeAfterColon(n)
	}
	w.a.lambdas[n.Id()] = c
	w.a.identify(c)
	w.a.lowerCallable(c, w)
	return c
}

func (w *walker) forStatement(n *sitter.Node) []sequence.Event {
	var vars, iterable *sitter.Node
	afterIn := false
	for i := uint(0); i < n.ChildCount(); i++ {
		child := n.Child(i)
		switch {
		case child.Kind() == "in":
			afterIn = true
		case child.Kind() == "variable_declaration" || child.Kind() == "multi_variable_declaration":
			vars = child
		case afterIn && child.IsNamed() && !isComment(child) && iterable == nil:
			iterable = child
		}
	}
	events := w.expr(iterable)
	if b := w.bindOperatorOn(iterable, w.typeOf(iterable), "iterator"); b != nil {
		events = append(events, w.eventFor(n, callLabel(callInfo{b: *b, label: "iterator"}), *b))
	}
	w.push()
	switch {
	case vars != nil && vars.Kind() == "variable_declaration":
		if name := firstChild(vars, "simple_identifier"); name != nil {
			w.declare(w.text(name), local{})
		}
	case vars != nil:
		w.declareNames(vars)
	}
	inner := w.controlBody(firstChild(n, "control_structure_body"))
	w.pop()
	return append(events, w.region(sequence.Loop, "for "+labelText(w.text(vars))+" in "+labelText(w.text(iterable)), n, inner, nil)...)
}

func (w *walker) jump(n *sitter.Node) []sequence.Event {
	first := n.Child(0)
	if first == nil {
		return nil
	}
	var value *sitter.Node
	label := ""
	for i := uint(0); i < n.NamedChildCount(); i++ {
		child := n.NamedChild(i)
		switch {
		case child.Kind() == "label":
			label = strings.TrimSpace(w.text(child))
		case !isComment(child) && value == nil:
			value = child
		}
	}
	switch first.Kind() {
	case "throw":
		return append(w.expr(value), w.event(sequence.Return, "throw", n))
	case "return":
		return append(w.expr(value), w.event(sequence.Return, "return", n))
	case "return@":
		events := w.expr(value)
		if slices.Contains(w.frames, label) {
			// The exit ends the statements up to the end of the targeted
			// lambda, unless code that may not run contains it.
			w.exit = label
			return append(events, w.event(sequence.Note, "return@"+label+" leaves only the inlined lambda", n))
		}
		return append(events, w.event(sequence.Return, "return@"+label, n))
	}
	return nil
}

// inline lowers the body of a lambda that runs in place, once. it is the type
// of its first parameter and implicit whether it takes an implicit it; recv,
// if set, the receiver it adds. A return@label aimed at the lambda, also from
// a lambda inlined inside it, ends only the lambda's statements.
func (w *walker) inline(n *sitter.Node, recv *receiver, it typeInfo, implicit bool, labels ...string) []sequence.Event {
	if n.Kind() != "lambda_literal" {
		return nil
	}
	w.push()
	defer w.pop()
	if recv != nil {
		w.recv = append(w.recv, *recv)
		defer func() { w.recv = w.recv[:len(w.recv)-1] }()
	}
	w.declareLambdaParams(n, it, implicit)
	w.frames = append(w.frames, labels...)
	defer func() { w.frames = w.frames[:len(w.frames)-len(labels)] }()
	stmts := firstChild(n, "statements")
	if stmts == nil {
		return nil
	}
	events := w.run(statementNodes(stmts), w.stmt)
	// An exit aimed at this lambda, conditional or not, ends here.
	if slices.Contains(labels, w.exit) {
		w.exit = ""
	}
	if slices.Contains(labels, w.pending) {
		w.pending = ""
	}
	return events
}

// ---- expressions ----

func chainReceiver(n *sitter.Node) *sitter.Node {
	switch n.Kind() {
	case "call_expression", "navigation_expression", "postfix_expression", "indexing_expression":
		return firstNamed(n)
	}
	return nil
}

func hasOptionalChain(n *sitter.Node) bool {
	if n.Kind() != "navigation_expression" {
		return false
	}
	suffix := lastNamed(n)
	return suffix != nil && suffix.Kind() == "navigation_suffix" && suffix.Child(0) != nil && suffix.Child(0).Kind() == "?."
}

// optionalReceiver returns the receiver of the innermost ?. of a chain that no
// region covers yet, the node holding that ?., and the node the ?. guards:
// that node, or the call it names. Kotlin does not short-circuit the rest of
// the chain, which runs on the nullable result.
func (w *walker) optionalReceiver(n *sitter.Node) (cond, owner, guarded *sitter.Node) {
	var prev *sitter.Node
	for cur := n; cur != nil; prev, cur = cur, chainReceiver(cur) {
		if w.owners[cur.Id()] || cur.Id() != n.Id() && w.skip[cur.Id()] {
			break
		}
		if hasOptionalChain(cur) {
			owner, cond, guarded = cur, firstNamed(cur), cur
			// chainReceiver of a call is its callee, so prev calls cur.
			if prev != nil && prev.Kind() == "call_expression" {
				guarded = prev
			}
		}
	}
	return cond, owner, guarded
}

// typeish reports a node that only names a type or carries syntax.
func typeish(kind string) bool {
	switch kind {
	case "user_type", "nullable_type", "function_type", "type_arguments", "type_identifier", "label", "modifiers",
		"annotation", "type_constraints", "type_parameters", "line_comment", "multiline_comment", "binding_pattern_kind",
		"variable_declaration", "multi_variable_declaration", "lambda_parameters", "function_value_parameters", "type_test",
		"parenthesized_type", "not_nullable_type", "callable_reference", "this_expression", "super_expression":
		return true
	}
	return false
}

func (w *walker) expr(n *sitter.Node) []sequence.Event {
	if n == nil || w.a.ctx.Err() != nil || w.skip[n.Id()] {
		return nil
	}
	if cond, owner, guarded := w.optionalReceiver(n); cond != nil {
		if guarded.Id() != n.Id() {
			// Only the safe access is conditional; the rest of the chain
			// runs on its result, null or not.
			events := w.expr(guarded)
			w.skip[guarded.Id()] = true
			return append(events, w.expr(n)...)
		}
		events := w.expr(cond)
		w.owners[owner.Id()] = true
		w.skip[cond.Id()] = true
		inner := w.conditionally(func() []sequence.Event { return w.expr(n) })
		return append(events, w.region(sequence.Opt, "?. only when the receiver is not null", n, inner, nil)...)
	}
	switch n.Kind() {
	case "simple_identifier":
		if e := w.implicitProperty(n, false); e != nil {
			return []sequence.Event{*e}
		}
		return nil
	case "lambda_literal", "anonymous_function":
		w.lambda(n, nil)
		return nil
	case "object_literal":
		return w.objectLiteral(n)
	case "postfix_expression":
		return w.postfix(n)
	case "parenthesized_expression", "as_expression":
		return w.expr(firstNamed(n))
	case "call_expression":
		return w.call(n)
	case "navigation_expression":
		return w.navigation(n)
	case "indexing_expression":
		return w.indexing(n)
	case "if_expression":
		return w.ifExpression(n)
	case "when_expression":
		return w.when(n)
	case "try_expression":
		return w.try(n)
	case "jump_expression":
		return w.jump(n)
	case "assignment":
		return w.assignment(n)
	case "elvis_expression":
		left, right := firstNamed(n), lastNamed(n)
		events := w.expr(left)
		other := w.conditionally(func() []sequence.Event { return w.expr(right) })
		return append(events, w.region(sequence.Opt, "?: right operand only when the left is null", right, other, nil)...)
	case "conjunction_expression", "disjunction_expression":
		left, right := firstNamed(n), lastNamed(n)
		op := "&&"
		if n.Kind() == "disjunction_expression" {
			op = "||"
		}
		events := w.expr(left)
		other := w.conditionally(func() []sequence.Event { return w.expr(right) })
		return append(events, w.region(sequence.Opt, "short-circuit "+op+" right operand", right, other, nil)...)
	case "infix_expression":
		return w.infix(n)
	case "additive_expression", "multiplicative_expression", "range_expression", "comparison_expression", "check_expression", "equality_expression":
		return w.binary(n)
	case "prefix_expression":
		operand := lastNamed(n)
		if op := w.text(n.Child(0)); (op == "++" || op == "--") && operand != nil {
			// ++x and --x read x, apply inc or dec and write the result back.
			return w.update(n, operand, prefixOperators[op])
		}
		events := w.expr(operand)
		if name := prefixOperators[w.text(n.Child(0))]; name != "" {
			if b := w.bindOperatorOn(operand, w.typeOf(operand), name); b != nil {
				events = append(events, w.eventFor(n, callLabel(callInfo{b: *b, label: name}), *b))
			}
		}
		return events
	}
	var events []sequence.Event
	for i := uint(0); i < n.NamedChildCount(); i++ {
		if c := n.NamedChild(i); !typeish(c.Kind()) {
			events = append(events, w.expr(c)...)
		}
	}
	return events
}

var prefixOperators = map[string]string{"-": "unaryMinus", "+": "unaryPlus", "!": "not", "++": "inc", "--": "dec"}

var binaryOperators = map[string]string{
	"+": "plus", "-": "minus", "*": "times", "/": "div", "%": "rem", "..": "rangeTo", "..<": "rangeUntil",
	"<": "compareTo", ">": "compareTo", "<=": "compareTo", ">=": "compareTo", "in": "contains", "!in": "contains",
}

// objectLiteral initializes an object expression where it is evaluated: a
// call of its initialization, which constructs the superclass and runs the
// property initializers and init blocks.
func (w *walker) objectLiteral(n *sitter.Node) []sequence.Event {
	if c := w.a.localClass[n.Id()]; c != nil && c.init != nil {
		w.lowerLocalClass(c)
		b := direct(c.init, "object expression: the object is initialized where the expression is evaluated")
		return []sequence.Event{w.eventFor(n, callLabel(callInfo{b: b}), b)}
	}
	var events []sequence.Event
	for i := uint(0); i < n.NamedChildCount(); i++ {
		spec := n.NamedChild(i)
		if spec.Kind() != "delegation_specifier" {
			continue
		}
		if ci := firstChild(spec, "constructor_invocation"); ci != nil {
			events = append(events, w.args(valueArgs(w.f, firstChild(ci, "value_arguments")), nil)...)
		} else if d := firstChild(spec, "explicit_delegation"); d != nil {
			events = append(events, w.expr(lastNamed(d))...)
		}
	}
	return events
}

func (w *walker) binary(n *sitter.Node) []sequence.Event {
	left, right := firstNamed(n), lastNamed(n)
	op := ""
	for i := uint(0); i < n.ChildCount(); i++ {
		if c := n.Child(i); !c.IsNamed() {
			op = c.Kind()
			break
		}
	}
	name := binaryOperators[op]
	recv, arg := left, right
	if name == "contains" {
		// a in b is b.contains(a): the receiver b is evaluated first.
		recv, arg = right, left
	}
	events := append(w.expr(recv), w.expr(arg)...)
	if name == "" {
		return events
	}
	if b := w.bindOperatorOn(recv, w.typeOf(recv), name, arg); b != nil {
		events = append(events, w.eventFor(n, callLabel(callInfo{b: *b, label: name}), *b))
	}
	return events
}

// bindOperator binds an operator convention with the operands values, in
// written order, to a selected operator fun of the operand type rt, member or
// extension; built-in operators have no binding.
func (w *walker) bindOperator(rt typeInfo, name string, values ...*sitter.Node) *callBinding {
	return w.bindOperatorOn(nil, rt, name, values...)
}

// bindOperatorOn is bindOperator on the operand expression recv, when its
// syntax is at hand. The precision gate checks the binding.
func (w *walker) bindOperatorOn(recv *sitter.Node, rt typeInfo, name string, values ...*sitter.Node) *callBinding {
	b := w.operatorBinding(rt, name, values...)
	if b == nil {
		return nil
	}
	g := w.gate(callSite{name: name, args: argList{values: values, names: make([]string, len(values)), operator: true}, recv: recv, rt: rt, operator: true}, *b)
	return &g
}

func (w *walker) operatorBinding(rt typeInfo, name string, values ...*sitter.Node) *callBinding {
	// The member and extension lookup assumes a non-null operand; the gate
	// rejects a nullable one that a smart cast does not prove.
	rt.nullable = false
	args := argList{values: values, names: make([]string, len(values)), operator: true}
	if rt.class != nil && rt.dup {
		// Several declarations share the operand's name: which operator body
		// runs is not proven.
		if ops := w.a.dupOperators(rt, name); len(ops) > 0 {
			b := unresolved("expect/actual or duplicate declarations of "+rt.class.qualified, ops...)
			return &b
		}
	}
	if member, sure := w.builtinOperator(rt, name, values); member {
		// A member of the builtin type wins over every extension.
		if !sure {
			if b, ok := w.extension(rt, name, args); ok {
				u := unresolved("a built-in operator of "+rt.external+" may apply instead of the extension", bindingDecls(b)...)
				return &u
			}
		}
		return nil
	}
	if rt.class != nil {
		var ops []*seqCallable
		for _, m := range w.accessible(lookupMember(rt.class, name)) {
			if m.operator || m.override {
				ops = append(ops, m)
			}
		}
		args.operator = false
		fit, ok := w.chooseOverload(ops, args)
		switch {
		case ok:
			b := w.a.bindMember(rt, fit[0])
			return &b
		case len(fit) > 1:
			b := unresolved("overload not proven", fit...)
			return &b
		}
		args.operator = true
	}
	if !rt.known() {
		return nil
	}
	if b, ok := w.extension(rt, name, args); ok {
		return &b
	}
	return nil
}

func (w *walker) infix(n *sitter.Node) []sequence.Event {
	left, mid, right := n.NamedChild(0), n.NamedChild(1), lastNamed(n)
	if left == nil || mid == nil || right == nil || mid.Kind() != "simple_identifier" || mid == right {
		var events []sequence.Event
		for i := uint(0); i < n.NamedChildCount(); i++ {
			events = append(events, w.expr(n.NamedChild(i))...)
		}
		return events
	}
	events := append(w.expr(left), w.expr(right)...)
	ci := w.bindInfix(left, right, w.text(mid))
	ci.label = labelText(w.text(n))
	return append(events, w.eventFor(n, callLabel(ci), ci.b))
}

func (w *walker) indexing(n *sitter.Node) []sequence.Event {
	recv := firstNamed(n)
	events := w.expr(recv)
	var indices []*sitter.Node
	if suffix := firstChild(n, "indexing_suffix"); suffix != nil {
		events = append(events, w.expr(suffix)...)
		indices = expressions(suffix)
	}
	if b := w.bindOperatorOn(recv, w.typeOf(recv), "get", indices...); b != nil {
		events = append(events, w.eventFor(n, callLabel(callInfo{b: *b, label: "get"}), *b))
	}
	return events
}

func (w *walker) ifExpression(n *sitter.Node) []sequence.Event {
	cond := firstNamed(n)
	var bodies []*sitter.Node
	for i := uint(0); i < n.NamedChildCount(); i++ {
		if c := n.NamedChild(i); c.Kind() == "control_structure_body" {
			bodies = append(bodies, c)
		}
	}
	events := w.expr(cond)
	var then, other []sequence.Event
	if len(bodies) > 0 {
		then = w.controlBody(bodies[0])
	}
	kind := sequence.Opt
	if hasToken(n, "else") {
		kind = sequence.Alt
		if len(bodies) > 1 {
			other = w.controlBody(bodies[1])
		}
	}
	return append(events, w.region(kind, "if "+labelText(w.text(cond)), n, then, other)...)
}

func (w *walker) when(n *sitter.Node) []sequence.Event {
	var events []sequence.Event
	w.push()
	defer w.pop()
	subject := firstChild(n, "when_subject")
	// value is the subject expression that `in` conditions test.
	var value *sitter.Node
	if subject != nil {
		for i := uint(0); i < subject.NamedChildCount(); i++ {
			switch c := subject.NamedChild(i); c.Kind() {
			case "variable_declaration":
				if name := firstChild(c, "simple_identifier"); name != nil {
					w.declare(w.text(name), local{})
				}
			default:
				if !typeish(c.Kind()) {
					value = c
					events = append(events, w.expr(c)...)
				}
			}
		}
	}
	// Only the first condition runs unconditionally, so a labeled exit in
	// the branches does not end an enclosing inlined lambda; it leaves the
	// rest of the lambda pending.
	defer func(saved string) {
		if w.exit != "" {
			w.pending = w.exit
		}
		w.exit = saved
	}(w.exit)
	var branches []sequence.Branch
	exhaustive := false
	for i := uint(0); i < n.NamedChildCount(); i++ {
		entry := n.NamedChild(i)
		if entry.Kind() != "when_entry" {
			continue
		}
		var conditions []string
		var branch []sequence.Event
		w.push()
		if hasToken(entry, "else") {
			exhaustive = true
			conditions = append(conditions, "else")
		}
		for j := uint(0); j < entry.NamedChildCount(); j++ {
			switch c := entry.NamedChild(j); c.Kind() {
			case "when_condition":
				conditions = append(conditions, labelText(w.text(c)))
				for k := uint(0); k < c.NamedChildCount(); k++ {
					switch cond := c.NamedChild(k); cond.Kind() {
					case "range_test":
						// in r tests r.contains(subject).
						r := lastNamed(cond)
						branch = append(branch, w.expr(r)...)
						if value != nil {
							if b := w.bindOperatorOn(r, w.typeOf(r), "contains", value); b != nil {
								branch = append(branch, w.eventFor(cond, callLabel(callInfo{b: *b, label: "contains"}), *b))
							}
						}
					default:
						if !typeish(cond.Kind()) {
							branch = append(branch, w.expr(cond)...)
						}
					}
				}
			case "control_structure_body":
				branch = append(branch, w.controlBody(c)...)
			}
		}
		w.pop()
		branches = append(branches, sequence.Branch{Label: labelText(strings.Join(conditions, ", ")), Events: branch})
	}
	if !slices.ContainsFunc(branches, func(b sequence.Branch) bool { return len(b.Events) > 0 }) {
		return events
	}
	label := "when"
	if subject != nil {
		label += " " + labelText(w.text(subject))
	}
	e := w.event(sequence.Alt, label, n)
	e.Branches, e.Exhaustive = branches, exhaustive
	return append(events, e)
}

func (w *walker) try(n *sitter.Node) []sequence.Event {
	// An exception may skip a labeled exit in any branch, so every branch is
	// lowered as code that may not run.
	e := w.event(sequence.Unsupported, "try/catch/finally source regions; exceptional transfer and the continuation are not modeled", n)
	tryBlock := w.conditionally(func() []sequence.Event { return w.block(firstChild(n, "statements")) })
	e.Branches = append(e.Branches, sequence.Branch{Label: "try", Events: tryBlock})
	for i := uint(0); i < n.NamedChildCount(); i++ {
		switch c := n.NamedChild(i); c.Kind() {
		case "catch_block":
			w.push()
			label := "catch"
			if name := firstChild(c, "simple_identifier"); name != nil {
				label += " " + w.text(name)
				if typ := w.f.p.typeAfterColon(c); typ != "" {
					label += ": " + typ
				}
				w.declare(w.text(name), local{})
			}
			catch := w.conditionally(func() []sequence.Event { return w.statements(firstChild(c, "statements")) })
			e.Branches = append(e.Branches, sequence.Branch{Label: labelText(label), Events: catch})
			w.pop()
		case "finally_block":
			finally := w.conditionally(func() []sequence.Event { return w.block(firstChild(c, "statements")) })
			e.Branches = append(e.Branches, sequence.Branch{Label: "finally (on normal and exceptional exits)", Events: finally})
		}
	}
	return []sequence.Event{e}
}

func (w *walker) assignment(n *sitter.Node) []sequence.Event {
	left, right := firstChild(n, "directly_assignable_expression"), lastNamed(n)
	op := "="
	for i := uint(0); i < n.ChildCount(); i++ {
		if c := n.Child(i); !c.IsNamed() {
			op = c.Kind()
			break
		}
	}
	if left == nil || right == nil || right == left {
		return w.exprChildren(n)
	}
	base, suffix := firstNamed(left), lastNamed(left)
	if suffix == base {
		suffix = nil
	}
	if suffix != nil && !w.owners[left.Id()] {
		// A ?. in the assigned chain skips the right operand and the write
		// when its receiver is null.
		cond, owner, _ := w.optionalReceiver(base)
		if suffix.Kind() == "navigation_suffix" && suffix.Child(0) != nil && suffix.Child(0).Kind() == "?." {
			cond, owner = base, left
		}
		if cond != nil {
			events := w.expr(cond)
			w.owners[owner.Id()] = true
			w.owners[left.Id()] = true
			w.skip[cond.Id()] = true
			inner := w.conditionally(func() []sequence.Event { return w.assignment(n) })
			return append(events, w.region(sequence.Opt, "?. only when the receiver is not null", n, inner, nil)...)
		}
	}
	var events []sequence.Event
	var prop, alt *seqProp
	var rt typeInfo
	var target *sitter.Node
	// uncertain marks an extension property that a member may shadow.
	uncertain := false
	switch {
	case suffix != nil && suffix.Kind() == "navigation_suffix":
		events, rt, prop, uncertain, alt = w.propertyTarget(base, suffix)
		target = left
	case suffix != nil && suffix.Kind() == "indexing_suffix":
		return w.indexedAssignment(n, base, suffix, right, op)
	case base != nil && base.Kind() == "simple_identifier":
		if _, ok := w.lookup(w.text(base)); !ok {
			rt, prop = w.implicitProp(w.text(base))
		}
		target = base
	}
	if op != "=" && prop != nil {
		if e := w.accessEvent(rt, prop, alt, target, false, uncertain); e != nil {
			events = append(events, *e)
		}
	}
	events = append(events, w.expr(right)...)
	// A proven xAssign operator mutates the value in place; only x followed
	// by reassignment writes the property.
	mutated := false
	if name := binaryOperators[strings.TrimSuffix(op, "=")]; op != "=" && name != "" {
		lt := w.typeOf(base)
		if prop != nil {
			lt = w.a.propType(prop)
		}
		b := w.bindOperator(lt, name+"Assign", right)
		mutated = b != nil
		if b == nil {
			b = w.bindOperator(lt, name, right)
		}
		if b != nil {
			events = append(events, w.eventFor(n, callLabel(callInfo{b: *b, label: name}), *b))
		}
	}
	if prop != nil && !mutated {
		if e := w.accessEvent(rt, prop, alt, target, true, uncertain); e != nil {
			events = append(events, *e)
		}
	}
	return events
}

// accessEvent is the accessor call of a read or write of the property that
// propertyTarget resolved. An extension property that a member may shadow
// stays a candidate; when alt is set, an unproven smart cast decides
// between p and alt, so the accessors of both are candidates.
func (w *walker) accessEvent(rt typeInfo, p, alt *seqProp, n *sitter.Node, set, uncertain bool) *sequence.Event {
	if alt == nil {
		e := w.propertyEvent(rt, p, n, set)
		if e == nil {
			return nil
		}
		d := demoteEventIf(*e, uncertain)
		return &d
	}
	var candidates []*seqCallable
	for _, q := range []*seqProp{p, alt} {
		if acc := accessor(q, set); acc != nil {
			candidates = append(candidates, acc)
		}
	}
	if len(candidates) == 0 {
		return nil
	}
	e := w.eventFor(n, labelText(w.text(n)), unresolved("nullable receiver: an extension property on the nullable type applies, and a smart cast would select another property", candidates...))
	return &e
}

// accessor is the callable that a read or write of p runs, if any.
func accessor(p *seqProp, set bool) *seqCallable {
	if set {
		return p.setter
	}
	if p.getter != nil {
		return p.getter
	}
	return p.lazy
}

// propertyTarget resolves the property that base followed by the navigation
// suffix reads or writes, lowering base once. It returns the events of base,
// the receiver type, the property, and whether it is an extension property
// that a member may shadow. On a nullable receiver reached without ?. or !!,
// a member or non-null extension applies only after a smart cast, which is
// not tracked; alt is then an extension property on the nullable type that
// applies without one.
func (w *walker) propertyTarget(base, suffix *sitter.Node) (events []sequence.Event, rt typeInfo, prop *seqProp, uncertain bool, alt *seqProp) {
	name := ""
	if id := firstChild(suffix, "simple_identifier"); id != nil {
		name = w.text(id)
	}
	if base.Kind() == "super_expression" {
		// super.p runs the supertype's accessors without virtual dispatch.
		supplies := func(k *seqClass) bool {
			q := lookupProp(k, name)
			return q != nil && !q.abstract && (q.owner.kind != "interface" || q.getter != nil || q.setter != nil)
		}
		if k, dups := w.superClass(base, supplies); k != nil && len(dups) == 0 {
			rt = typeInfo{class: k, exact: true}
		}
	} else if st, static := w.staticReceiver(base); static {
		// Type.p is the property of the object or companion; the qualifier
		// has no events of its own.
		if holder := staticHolder(st); holder != nil {
			rt = typeInfo{class: holder, exact: true}
		}
	} else {
		events = w.expr(base)
		rt = w.typeOf(base)
		if c := suffix.Child(0); c != nil && c.Kind() == "?." {
			rt.nullable = false
		}
	}
	if name == "" {
		return events, rt, nil, false, nil
	}
	prop, rt, uncertain, alt = w.propertyOn(rt, name)
	return events, rt, prop, uncertain, alt
}

// propertyOn resolves the property name on a receiver of type rt as
// propertyTarget describes it. holder is the receiver the accessors dispatch
// on: the implicit receiver declaring a member extension property, rt
// otherwise.
func (w *walker) propertyOn(rt typeInfo, name string) (prop *seqProp, holder typeInfo, uncertain bool, alt *seqProp) {
	lookup := func(t typeInfo) (*seqProp, typeInfo, bool) {
		if t.class != nil {
			if p := w.prop(t.class, name); p != nil {
				return p, t, false
			}
		}
		p, certain, dispatch := w.extensionProp(t, name)
		return p, dispatch, !certain
	}
	if !rt.nullable {
		if prop, holder, uncertain = lookup(rt); prop == nil {
			return nil, rt, false, nil
		}
		return prop, holder, uncertain, nil
	}
	nonNull := rt
	nonNull.nullable = false
	prop, holder, uncertain = lookup(nonNull)
	if ext, certain, dispatch := w.extensionProp(rt, name); ext != nil && ext != prop {
		if prop == nil {
			prop, holder, uncertain = ext, dispatch, !certain
		} else {
			alt = ext
		}
	}
	if prop == nil {
		return nil, rt, false, nil
	}
	return prop, holder, uncertain, alt
}

// postfix lowers x++ and x-- as the read of x, its inc or dec operator and
// the write back, evaluating the receiver once; !! is transparent.
func (w *walker) postfix(n *sitter.Node) []sequence.Event {
	operand := firstNamed(n)
	name := ""
	if last := n.Child(n.ChildCount() - 1); last != nil {
		switch last.Kind() {
		case "++":
			name = "inc"
		case "--":
			name = "dec"
		}
	}
	if name == "" || operand == nil {
		return w.expr(operand)
	}
	return w.update(n, operand, name)
}

// update lowers the increment or decrement n of operand, prefix or postfix:
// the read, the inc or dec operator name and the write back, evaluating the
// receiver once.
func (w *walker) update(n, operand *sitter.Node, name string) []sequence.Event {
	var events []sequence.Event
	var rt typeInfo
	var prop, alt *seqProp
	uncertain := false
	switch operand.Kind() {
	case "simple_identifier":
		if _, ok := w.lookup(w.text(operand)); !ok {
			rt, prop = w.implicitProp(w.text(operand))
		}
	case "navigation_expression":
		if suffix := lastNamed(operand); suffix != nil && suffix.Kind() == "navigation_suffix" && suffix.Child(0) != nil && suffix.Child(0).Kind() != "::" {
			events, rt, prop, uncertain, alt = w.propertyTarget(firstNamed(operand), suffix)
		} else {
			events = w.expr(operand)
		}
	case "indexing_expression":
		// a[i]++ reads the element with get and writes the result with set.
		base, suffix := firstNamed(operand), firstChild(operand, "indexing_suffix")
		events = w.expr(base)
		var indices []*sitter.Node
		if suffix != nil {
			events = append(events, w.expr(suffix)...)
			indices = expressions(suffix)
		}
		bt := w.typeOf(base)
		var element typeInfo
		if b := w.bindOperator(bt, "get", indices...); b != nil {
			events = append(events, w.eventFor(operand, callLabel(callInfo{b: *b, label: "get"}), *b))
			element = w.returnType(*b)
		}
		if b := w.bindOperator(element, name); b != nil {
			events = append(events, w.eventFor(n, callLabel(callInfo{b: *b, label: name}), *b))
		}
		if b := w.bindOperator(bt, "set", append(indices, n)...); b != nil {
			events = append(events, w.eventFor(n, callLabel(callInfo{b: *b, label: "set"}), *b))
		}
		return events
	default:
		events = w.expr(operand)
	}
	var lt typeInfo
	if prop != nil {
		lt = w.a.propType(prop)
		if e := w.accessEvent(rt, prop, alt, operand, false, uncertain); e != nil {
			events = append(events, *e)
		}
	} else {
		lt = w.typeOf(operand)
	}
	if b := w.bindOperator(lt, name); b != nil {
		events = append(events, w.eventFor(n, callLabel(callInfo{b: *b, label: name}), *b))
	}
	if prop != nil {
		if e := w.accessEvent(rt, prop, alt, operand, true, uncertain); e != nil {
			events = append(events, *e)
		}
	}
	return events
}

// indexedAssignment lowers a[i] = v and a[i] op= v. The receiver and the
// indices are evaluated once. A compound assignment reads a[i] with get,
// then either mutates the element with a proven opAssign operator or
// computes op and writes the result back with set.
func (w *walker) indexedAssignment(n, base, suffix, right *sitter.Node, op string) []sequence.Event {
	events := append(w.expr(base), w.expr(suffix)...)
	bt := w.typeOf(base)
	indices := expressions(suffix)
	value := right
	if op != "=" {
		var element typeInfo
		if b := w.bindOperator(bt, "get", indices...); b != nil {
			events = append(events, w.eventFor(n, callLabel(callInfo{b: *b, label: "get"}), *b))
			element = w.returnType(*b)
		}
		events = append(events, w.expr(right)...)
		if name := binaryOperators[strings.TrimSuffix(op, "=")]; name != "" {
			if b := w.bindOperator(element, name+"Assign", right); b != nil {
				return append(events, w.eventFor(n, callLabel(callInfo{b: *b, label: name + "Assign"}), *b))
			}
			if b := w.bindOperator(element, name, right); b != nil {
				events = append(events, w.eventFor(n, callLabel(callInfo{b: *b, label: name}), *b))
			}
		}
		// The written value is the operator's result, whose type is not
		// known; the assignment node stands for it.
		value = n
	} else {
		events = append(events, w.expr(right)...)
	}
	if b := w.bindOperator(bt, "set", append(indices, value)...); b != nil {
		events = append(events, w.eventFor(n, callLabel(callInfo{b: *b, label: "set"}), *b))
	}
	return events
}

// demoteEventIf keeps a direct accessor call of an extension property that a
// member may shadow as a candidate.
func demoteEventIf(e sequence.Event, uncertain bool) sequence.Event {
	if !uncertain || e.Dispatch != dispatchDirect {
		return e
	}
	e.Candidates = []string{e.Target}
	e.Target, e.Dispatch = "", dispatchUnresolved
	e.Evidence = "extension property: the receiver's type is not proven to be its declared receiver, and a member may win"
	return e
}

// expressions are the named children of n that are not comments: the
// indices of an indexing_suffix.
func expressions(n *sitter.Node) []*sitter.Node {
	var result []*sitter.Node
	for i := uint(0); i < n.NamedChildCount(); i++ {
		if c := n.NamedChild(i); !isComment(c) {
			result = append(result, c)
		}
	}
	return result
}

func (w *walker) exprChildren(n *sitter.Node) []sequence.Event {
	var events []sequence.Event
	for i := uint(0); i < n.NamedChildCount(); i++ {
		if c := n.NamedChild(i); !typeish(c.Kind()) {
			events = append(events, w.expr(c)...)
		}
	}
	return events
}

// ---- properties ----

// implicitProp finds a property of an implicit receiver or a top-level one.
func (w *walker) implicitProp(name string) (typeInfo, *seqProp) {
	for i := len(w.recv) - 1; i >= 0; i-- {
		r := w.recv[i]
		if r.unknown {
			return typeInfo{}, nil
		}
		if r.t.class != nil {
			if p := w.prop(r.t.class, name); p != nil {
				return r.t, p
			}
		}
	}
	for _, k := range w.companions() {
		if p := k.props[name]; p != nil {
			return typeInfo{class: k, exact: true}, p
		}
	}
	if p := w.a.lookupTopProp(w.f, name); p != nil {
		return typeInfo{}, p
	}
	return typeInfo{}, nil
}

func (w *walker) implicitProperty(n *sitter.Node, set bool) *sequence.Event {
	name := w.text(n)
	if _, ok := w.lookup(name); ok {
		return nil
	}
	rt, p := w.implicitProp(name)
	if p == nil {
		return nil
	}
	return w.propertyEvent(rt, p, n, set)
}

// propertyEvent is the accessor call of a property read or write; a plain
// property is no call.
func (w *walker) propertyEvent(rt typeInfo, p *seqProp, n *sitter.Node, set bool) *sequence.Event {
	if rt.dup && rt.class != nil {
		return w.dupPropertyEvent(rt, p, n, set)
	}
	exact := rt.class != nil && (rt.exact || rt.class.closed())
	if exact {
		if q := w.prop(rt.class, p.name); q != nil && p.owner != nil && p.receiver == "" {
			p = q
		}
		if p.owner != nil && p.owner != rt.class && openWorld(rt.class) {
			// A supertype outside the selected sources may override the
			// inherited accessors.
			exact = false
		}
		if p.owner != nil && p.owner.kind == "interface" && delegates(rt.class, p.owner) {
			// The class forwards the interface's accessors to a delegate
			// object whose runtime class is not known.
			exact, rt = false, typeInfo{}
		}
	}
	label := p.name
	if p.owner != nil {
		label = p.owner.local + "." + p.name
	}
	var b callBinding
	acc := p.getter
	if set {
		acc = p.setter
	}
	switch {
	case p.overridable() && !exact:
		// Virtual dispatch comes first: an override may replace a lazy or
		// delegated property with its own accessors.
		root := p.owner
		if rt.class != nil {
			root = rt.class
		}
		candidates := w.a.propOverrides(root, p, set)
		if len(candidates) == 0 && acc == nil && p.lazy == nil && p.delegate == nil {
			return nil
		}
		dispatch := dispatchVirtual
		if p.owner.kind == "interface" {
			dispatch = dispatchInterface
		}
		b = callBinding{dispatch: dispatch, candidates: candidates, evidence: "open property: a subclass may override its accessors"}
		if acc != nil {
			label = acc.local
		}
	case !set && p.lazy != nil:
		b = callBinding{dispatch: dispatchLazy, candidates: []*seqCallable{p.lazy}, evidence: "by lazy: the initializer runs only on first access"}
	case p.delegate != nil:
		b = callBinding{dispatch: dispatchDelegate, evidence: "delegated property: the delegate's getValue/setValue runs", candidates: w.a.delegateOperators(p, set)}
	case acc != nil:
		b = direct(acc, "property accessor of a final property")
	default:
		return nil
	}
	e := w.eventFor(n, label, b)
	if b.target != nil {
		e.Label = b.target.local
	}
	return &e
}

// dupPropertyEvent is the accessor call of a property of a class whose
// qualified name several selected declarations share: which accessor runs is
// not proven, so every declaration's accessor is a candidate.
func (w *walker) dupPropertyEvent(rt typeInfo, p *seqProp, n *sitter.Node, set bool) *sequence.Event {
	var candidates []*seqCallable
	for _, k := range w.a.byQualified[rt.class.qualified] {
		q := lookupProp(k, p.name)
		if q == nil {
			continue
		}
		accessors := []*seqCallable{q.getter, q.lazy}
		if set {
			accessors = []*seqCallable{q.setter}
		}
		for _, acc := range accessors {
			if acc != nil {
				candidates = append(candidates, acc)
			}
		}
	}
	if len(candidates) == 0 {
		return nil
	}
	e := w.eventFor(n, labelText(rt.class.local+"."+p.name), unresolved("expect/actual or duplicate declarations of "+rt.class.qualified, candidates...))
	return &e
}

// lookupLike finds the most specific property of c or a selected supertype
// that p may be overridden by: a member property named like p, or for a
// member extension property one with p's name and written receiver.
func lookupLike(c *seqClass, p *seqProp) *seqProp {
	if p.receiver == "" {
		return lookupProp(c, p.name)
	}
	var best *seqProp
	for _, k := range supertypes(c) {
		for _, q := range k.memberExtProps[p.name] {
			if q.receiver == p.receiver && (best == nil || k != best.owner && isSubclass(k, best.owner)) {
				best = q
			}
		}
	}
	return best
}

func (a *seqAnalysis) propOverrides(root *seqClass, p *seqProp, set bool) []*seqCallable {
	var result []*seqCallable
	for _, k := range append([]*seqClass{root}, a.descendants(root)...) {
		q := lookupLike(k, p)
		if q == nil || q.owner.kind == "interface" && delegates(k, q.owner) {
			// A class forwarding the interface to a delegate runs the
			// delegate's accessor, which is not known.
			continue
		}
		// A lazy property's initializer or a delegate's operators run for
		// a class that does not override the accessors.
		accessors := []*seqCallable{accessor(q, set)}
		if accessors[0] == nil && q.delegate != nil {
			accessors = a.delegateOperators(q, set)
		}
		for _, acc := range accessors {
			if acc != nil && !slices.Contains(result, acc) {
				result = append(result, acc)
			}
		}
	}
	return result
}

// delegateOperators lists the selected getValue or setValue operators of a
// delegate created by a constructor call.
func (a *seqAnalysis) delegateOperators(p *seqProp, set bool) []*seqCallable {
	if p.delegate.Kind() != "call_expression" {
		return nil
	}
	callee := firstNamed(p.delegate)
	if callee == nil || callee.Kind() != "simple_identifier" {
		return nil
	}
	c := a.resolveType(p.file, p.owner, nil, p.file.text(callee)).class
	if c == nil {
		return nil
	}
	name := "getValue"
	if set {
		name = "setValue"
	}
	var ops []*seqCallable
	for _, m := range lookupMember(c, name) {
		if m.operator {
			ops = append(ops, m)
		}
	}
	return ops
}

// propType is the type a property holds. Without a declared type it is the
// type of the initializer as bound in the property's scope, so a same-named
// factory function is not mistaken for a constructor.
func (a *seqAnalysis) propType(p *seqProp) typeInfo {
	switch {
	case p.fn != nil && p.getter == nil:
		return typeInfo{fn: p.fn}
	case p.fn != nil:
		// A custom getter may return another function.
		return typeInfo{fnType: true}
	case p.typ != "":
		return a.resolveType(p.file, p.owner, nil, p.typ)
	case p.init == nil:
		return typeInfo{}
	}
	if t, ok := a.propTypes[p]; ok {
		return t
	}
	a.propTypes[p] = typeInfo{}
	host := &seqCallable{file: p.file, owner: p.owner, kind: "init", tparams: map[string]bool{}}
	w := &walker{a: a, c: host, f: p.file, recv: classReceivers(p.owner), tparams: map[string]bool{}, skip: map[uintptr]bool{}, owners: map[uintptr]bool{}}
	if p.owner != nil {
		maps.Copy(w.tparams, p.owner.tparams)
	}
	t := w.typeOf(p.init)
	switch {
	case t.fn != nil && p.mutable:
		t = typeInfo{fnType: true}
	case t.class != nil:
		t.exact = t.exact && !p.mutable && !p.overridable()
	}
	a.propTypes[p] = t
	return t
}

// companions are the companion objects visible to unqualified names: those
// of the enclosing classes and their supertypes.
func (w *walker) companions() []*seqClass {
	var result []*seqClass
	for k := w.c.owner; k != nil; {
		for _, s := range supertypes(k) {
			if s.companion != nil && !slices.Contains(result, s.companion) {
				result = append(result, s.companion)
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
	return result
}

func (w *walker) navigation(n *sitter.Node) []sequence.Event {
	recv, suffix := firstNamed(n), lastNamed(n)
	if suffix == nil || suffix.Kind() != "navigation_suffix" || suffix.Child(0) == nil || suffix.Child(0).Kind() == "::" {
		return nil
	}
	// A property the caller may not access neither binds nor shadows an
	// extension property.
	events, rt, p, uncertain, alt := w.propertyTarget(recv, suffix)
	if p != nil {
		if e := w.accessEvent(rt, p, alt, n, false, uncertain); e != nil {
			events = append(events, *e)
		}
	}
	return events
}

// ---- calls ----

func valueArgs(f *seqFile, list *sitter.Node) argList {
	var args argList
	if list == nil {
		return args
	}
	for i := uint(0); i < list.NamedChildCount(); i++ {
		v := list.NamedChild(i)
		if v.Kind() != "value_argument" {
			continue
		}
		expr := lastNamed(v)
		if expr == nil {
			continue
		}
		name := ""
		if hasToken(v, "=") {
			if id := firstNamed(v); id != nil && id.Kind() == "simple_identifier" && id != expr {
				name = f.text(id)
			}
		}
		// The grammar wraps *value in a spread_expression; the value is the
		// argument whose type a vararg parameter's element type is checked
		// against.
		spread := expr.Kind() == "spread_expression"
		if spread {
			if operand := firstNamed(expr); operand != nil {
				expr = operand
			}
		}
		args.values = append(args.values, expr)
		args.names = append(args.names, name)
		args.spread = append(args.spread, spread)
	}
	return args
}

func callArgs(f *seqFile, call *sitter.Node) argList {
	var args argList
	suffix := firstChild(call, "call_suffix")
	if suffix == nil {
		return args
	}
	if list := firstChild(suffix, "value_arguments"); list != nil {
		args = valueArgs(f, list)
	}
	if annotated := firstChild(suffix, "annotated_lambda"); annotated != nil {
		args.lambda = firstChild(annotated, "lambda_literal")
		if label := firstChild(annotated, "label"); label != nil {
			args.label = strings.TrimSuffix(strings.TrimSpace(f.text(label)), "@")
		}
	}
	return args
}

// inlineLambda is the lambda literal of a call that a scope, loop or
// coroutine-block function runs in place: the trailing lambda, or the only
// further value argument.
func inlineLambda(args argList, values int) *sitter.Node {
	switch {
	case values < 0:
	case args.lambda != nil && len(args.values) == values:
		return args.lambda
	case args.lambda == nil && len(args.values) == values+1 && args.values[values].Kind() == "lambda_literal":
		return args.values[values]
	}
	return nil
}

// paramFor is the parameter of decl that argument i (or the trailing lambda,
// for i < 0) fills.
func paramFor(decl *seqCallable, args argList, i int) *seqParam {
	if decl == nil || len(decl.params) == 0 {
		return nil
	}
	if i < 0 {
		return &decl.params[len(decl.params)-1]
	}
	// The mapping is the one that decided applicability.
	slots, ok := bindArgs(decl, args)
	if !ok {
		return nil
	}
	return &decl.params[slots[i]]
}

// lambdaReceiver is the implicit receiver that a lambda passed for p adds:
// none for a function type without receiver, the receiver of R.() -> T, and an
// unknown one when the parameter type is not known.
func (w *walker) lambdaReceiver(decl *seqCallable, p *seqParam) *receiver {
	if decl == nil || p == nil {
		return &receiver{unknown: true, label: "lambda"}
	}
	return w.a.functionReceiver(decl.file, decl.owner, decl.tparams, p.typ, decl.name)
}

// args lowers the arguments in written order. Lambda literals become
// callables that do not run here; their IDs are returned for evidence.
func (w *walker) args(args argList, decl *seqCallable) []sequence.Event {
	events, _ := w.argsWithLambdas(args, decl)
	return events
}

func (w *walker) argsWithLambdas(args argList, decl *seqCallable) ([]sequence.Event, []string) {
	var events []sequence.Event
	var lambdas []string
	for i, v := range args.values {
		if v.Kind() == "lambda_literal" || v.Kind() == "anonymous_function" {
			if c := w.lambda(v, w.lambdaReceiver(decl, paramFor(decl, args, i))); c.id != "" {
				lambdas = append(lambdas, c.id)
			}
			continue
		}
		events = append(events, w.expr(v)...)
	}
	if args.lambda != nil {
		if c := w.lambda(args.lambda, w.lambdaReceiver(decl, paramFor(decl, args, -1))); c.id != "" {
			lambdas = append(lambdas, c.id)
		}
	}
	return events, lambdas
}

// callee splits a call into its receiver, if any, and the called name.
func (w *walker) callee(n *sitter.Node) (recv *sitter.Node, name string) {
	callee := firstNamed(n)
	switch {
	case callee == nil:
	case callee.Kind() == "simple_identifier":
		name = w.text(callee)
	case callee.Kind() == "navigation_expression":
		suffix := lastNamed(callee)
		if suffix != nil && suffix.Kind() == "navigation_suffix" && suffix.Child(0) != nil && suffix.Child(0).Kind() != "::" {
			if id := firstChild(suffix, "simple_identifier"); id != nil {
				recv, name = firstNamed(callee), w.text(id)
			}
		}
	}
	return recv, name
}

func (w *walker) call(n *sitter.Node) []sequence.Event {
	callee := firstNamed(n)
	args := callArgs(w.f, n)
	recv, name := w.callee(n)
	if name == "" {
		events := w.expr(callee)
		t := w.typeOf(callee)
		b, ok := w.invokeBinding(t, args)
		b = w.gate(callSite{name: "invoke", args: args, recv: callee, rt: t, operator: true}, b)
		if !ok {
			b = callBinding{dispatch: dispatchFunction, evidence: "the called function is the value of an expression"}
			if t.fn != nil {
				b.candidates = []*seqCallable{t.fn}
			}
		}
		events = append(events, w.args(args, b.decl)...)
		return append(events, w.eventFor(n, callLabel(callInfo{b: b, label: labelText(w.text(callee))}), b))
	}
	if recv != nil && recv.Kind() == "super_expression" {
		ci := callInfo{b: w.superMember(recv, name, args), label: labelText(w.text(callee))}
		events, lambdas := w.argsWithLambdas(args, ci.b.decl)
		return append(events, w.withLambdas(w.eventFor(n, callLabel(ci), ci.b), lambdas))
	}
	if events, ok := w.special(n, recv, name, args); ok {
		return events
	}
	ci := w.bindCall(recv, name, args, hasOptionalChain(callee))
	ci.label = labelText(w.text(callee))
	var events []sequence.Event
	if recv != nil && !ci.static {
		events = w.expr(recv)
	}
	if p := ci.b.prop; p != nil {
		// The property holding the function value is read before the
		// arguments are evaluated.
		if e := w.propertyEvent(ci.b.propRecv, p, callee, false); e != nil {
			events = append(events, *e)
		}
	}
	decl := ci.b.decl
	if decl == nil {
		decl = ci.b.target
	}
	argEvents, lambdas := w.argsWithLambdas(args, decl)
	events = append(events, argEvents...)
	return append(events, w.withLambdas(w.eventFor(n, callLabel(ci), ci.b), lambdas))
}

func (w *walker) withLambdas(e sequence.Event, lambdas []string) sequence.Event {
	if len(lambdas) > 0 {
		note := "lambda arguments are separate callables and are not run here: " + strings.Join(lambdas, ", ")
		if e.Evidence != "" {
			e.Evidence += "; " + note
		} else {
			e.Evidence = note
		}
	}
	return e
}

// bindCall resolves a call of name on recv, or an unqualified call; safe
// marks recv?.name(...), which runs only on a non-null receiver. The
// precision gate checks every binding.
func (w *walker) bindCall(recv *sitter.Node, name string, args argList, safe bool) callInfo {
	s := callSite{name: name, args: args, recv: recv, safe: safe}
	if recv == nil {
		return callInfo{b: w.gate(s, w.unqualified(name, args))}
	}
	if pkg, ok := w.packageQualifier(recv); ok {
		s.pkg, s.static = pkg, true
		return callInfo{b: w.gate(s, w.packageCall(pkg, name, args)), static: true}
	}
	if t, ok := w.staticReceiver(recv); ok {
		s.rt, s.static = t, true
		ci := w.onReceiver(t, name, args)
		ci.b, ci.static = w.gate(s, ci.b), true
		return ci
	}
	s.rt = w.typeOf(recv)
	if safe {
		s.rt.nullable = false
	}
	ci := w.onReceiver(s.rt, name, args)
	ci.b = w.gate(s, ci.b)
	return ci
}

// bindInfix resolves the infix call left name right.
func (w *walker) bindInfix(left, right *sitter.Node, name string) callInfo {
	args := argList{values: []*sitter.Node{right}, names: []string{""}, infix: true}
	rt := w.typeOf(left)
	ci := w.onReceiver(rt, name, args)
	ci.b = w.gate(callSite{name: name, args: args, recv: left, rt: rt}, ci.b)
	return ci
}

// packageQualifier reports a receiver that names the package of an analyzed
// file: a chain of identifiers whose first one is not a local, a property, a
// selected or imported type, or possibly a member of an implicit receiver,
// which all win over a package name.
func (w *walker) packageQualifier(n *sitter.Node) (string, bool) {
	text, ok := qualifierText(w.f, n)
	if !ok || !w.a.packages[text] {
		return "", false
	}
	head, _, _ := strings.Cut(text, ".")
	if _, ok := w.lookup(head); ok {
		return "", false
	}
	if _, p := w.implicitProp(head); p != nil {
		return "", false
	}
	for _, r := range w.recv {
		if r.unknown {
			return "", false
		}
	}
	if t := w.typeFrom(head); t.class != nil || t.external != "" && !strings.Contains(t.external, "?") {
		return "", false
	}
	return text, true
}

// qualifierText is the dotted text of a chain of identifiers.
func qualifierText(f *seqFile, n *sitter.Node) (string, bool) {
	switch n.Kind() {
	case "simple_identifier":
		return f.text(n), true
	case "navigation_expression":
		suffix := lastNamed(n)
		if suffix == nil || suffix.Kind() != "navigation_suffix" || suffix.Child(0) == nil || suffix.Child(0).Kind() != "." {
			return "", false
		}
		id := firstChild(suffix, "simple_identifier")
		head, ok := qualifierText(f, firstNamed(n))
		if id == nil || !ok {
			return "", false
		}
		return head + "." + f.text(id), true
	}
	return "", false
}

// packageCall binds pkg.name(...): a top-level function of the package, or a
// constructor of its class with the same-named factory functions.
func (w *walker) packageCall(pkg, name string, args argList) callBinding {
	key := qualify(pkg, name)
	decls := w.accessible(w.a.top[key])
	if classes := w.a.byQualified[key]; len(classes) > 0 {
		return w.ctorCall(w.a.classInfo(classes[0]), args, decls)
	}
	if len(decls) == 0 {
		return unresolved("the package declares no such function in the selected sources")
	}
	fit, ok := w.chooseOverload(decls, args)
	if !ok {
		if len(fit) == 0 {
			fit = decls
		}
		return unresolved("overload not proven", fit...)
	}
	if fit[0].body == nil {
		return unresolved("the declaration has no body in the selected sources", fit[0])
	}
	b := direct(fit[0], "top-level function of package "+pkg)
	b.await = fit[0].suspend
	return b
}

// staticReceiver reports a receiver that names a class, object, companion or
// external type rather than a value.
func (w *walker) staticReceiver(n *sitter.Node) (typeInfo, bool) {
	switch n.Kind() {
	case "simple_identifier":
		name := w.text(n)
		if l, ok := w.lookup(name); ok {
			if l.class != nil {
				return typeInfo{class: l.class, static: true, exact: true}, true
			}
			return typeInfo{}, false
		}
		if _, p := w.implicitProp(name); p != nil {
			return typeInfo{}, false
		}
		t := w.typeFrom(name)
		first, _ := utf8.DecodeRuneInString(strings.TrimPrefix(name, "`"))
		if t.class != nil || t.external != "" && unicode.IsUpper(first) {
			t.static, t.exact = true, t.class != nil
			return t, true
		}
	case "navigation_expression":
		suffix := lastNamed(n)
		if suffix == nil || suffix.Kind() != "navigation_suffix" || suffix.Child(0) == nil || suffix.Child(0).Kind() != "." {
			return typeInfo{}, false
		}
		id := firstChild(suffix, "simple_identifier")
		if id == nil {
			return typeInfo{}, false
		}
		name := w.text(id)
		if outer, ok := w.staticReceiver(firstNamed(n)); ok {
			switch {
			case outer.class != nil && outer.class.nested[name] != nil:
				t := w.a.classInfo(outer.class.nested[name])
				t.dup = t.dup || outer.dup
				return t, true
			case outer.class != nil:
				return typeInfo{}, false
			case outer.external != "":
				return typeInfo{external: outer.external + "." + name, static: true}, true
			}
		}
		if t := w.typeFrom(w.text(n)); t.class != nil {
			t.static, t.exact = true, true
			return t, true
		}
	}
	return typeInfo{}, false
}

// onReceiver binds a call of name on a receiver of type rt.
func (w *walker) onReceiver(rt typeInfo, name string, args argList) callInfo {
	if rt.static && rt.class != nil {
		c := rt.class
		if rt.dup {
			// Several declarations share the name: each may hold the nested
			// type or companion that the call reaches.
			var candidates []*seqCallable
			for _, k := range w.a.byQualified[c.qualified] {
				switch holder := staticHolder(typeInfo{class: k}); {
				case k.nested[name] != nil:
					candidates = append(candidates, k.nested[name].ctors...)
				case holder != nil:
					candidates = append(candidates, holder.members[name]...)
				}
			}
			return callInfo{b: unresolved("expect/actual or duplicate declarations of "+c.qualified, candidates...)}
		}
		if nested := c.nested[name]; nested != nil {
			return callInfo{b: w.ctorCall(w.a.classInfo(nested), args, nil)}
		}
		switch {
		case c.kind == "object" || c.kind == "companion":
			rt = typeInfo{class: c, exact: true}
		case c.companion != nil:
			rt = typeInfo{class: c.companion, exact: true}
		case c.kind == "enum" && (name == "values" || name == "valueOf" || name == "entries"):
			return callInfo{b: callBinding{dispatch: dispatchExternal, evidence: "compiler-generated enum member"}}
		default:
			return callInfo{b: unresolved("the class has no companion object")}
		}
	}
	if rt.static {
		return callInfo{b: callBinding{dispatch: dispatchExternal, evidence: "member of " + rt.external + ", which is not a selected type"}}
	}
	if rt.nullable && !rt.dup {
		return w.onNullable(rt, name, args)
	}
	if rt.class != nil {
		if rt.dup {
			var candidates []*seqCallable
			for _, c := range w.a.byQualified[rt.class.qualified] {
				candidates = append(candidates, lookupMember(c, name)...)
			}
			return callInfo{b: unresolved("expect/actual or duplicate declarations of "+rt.class.qualified, candidates...)}
		}
		// A member the caller may not call (private to another class) does
		// not shadow an extension.
		if decls := w.accessible(lookupMember(rt.class, name)); len(decls) > 0 {
			// An applicable member always wins; otherwise an extension may
			// apply.
			if fit, _ := w.chooseOverload(decls, args); len(fit) > 0 {
				return callInfo{b: w.memberOrExtension(rt, decls, fit, name, args)}
			}
			if b, ok := w.extension(rt, name, args); ok {
				return callInfo{b: b}
			}
			return callInfo{b: unresolved("overload not proven: no member overload applies", decls...)}
		}
		if p := w.prop(rt.class, name); p != nil {
			return callInfo{b: w.propertyCall(p, rt, args)}
		}
		if b, ok := w.extension(rt, name, args); ok {
			return callInfo{b: b}
		}
		if openWorld(rt.class) {
			return callInfo{b: unresolved("member lookup reaches a supertype that is not a selected declaration")}
		}
		return callInfo{b: unresolved("the member is not declared by the selected class")}
	}
	if b, ok := w.extension(rt, name, args); ok {
		return callInfo{b: b}
	}
	switch {
	case (rt.fn != nil || rt.fnType) && name == "invoke":
		return callInfo{b: callBinding{dispatch: dispatchFunction, evidence: "invoke of a function value"}}
	case rt.external != "":
		return callInfo{b: callBinding{dispatch: dispatchExternal, evidence: "member of " + rt.external + ", which is not a selected type"}}
	}
	return callInfo{b: unresolved("the receiver type is not proven")}
}

// onNullable binds a call on a receiver whose static type is nullable, not
// reached through ?. or !!. An extension on the nullable type takes the
// receiver as it is; a member or an extension on the non-null type applies
// only after a smart cast, which is not tracked. When both are possible and
// differ, the call stays unresolved with both as candidates.
func (w *walker) onNullable(rt typeInfo, name string, args argList) callInfo {
	nonNull := rt
	nonNull.nullable = false
	cast := w.onReceiver(nonNull, name, args)
	b, ok := w.extension(rt, name, args)
	if !ok || b.dispatch == cast.b.dispatch && b.target == cast.b.target && b.decl == cast.b.decl {
		// Without an extension on the nullable type only a smart cast makes
		// the call valid.
		return cast
	}
	var candidates []*seqCallable
	for _, x := range []callBinding{b, cast.b} {
		for _, c := range []*seqCallable{x.target, x.decl} {
			if c != nil {
				candidates = append(candidates, c)
			}
		}
		candidates = append(candidates, x.candidates...)
	}
	return callInfo{b: unresolved("nullable receiver: an extension on the nullable type applies, and a smart cast would select another declaration", candidates...)}
}

// memberCall chooses among the member overloads and applies the dispatch
// rules.
func (w *walker) memberCall(rt typeInfo, decls []*seqCallable, args argList) callBinding {
	fit, _ := w.chooseOverload(decls, args)
	return w.bindFit(rt, decls, fit)
}

// bindFit binds the one applicable overload of decls; otherwise the call is
// unresolved with the applicable overloads, or all of decls, as candidates.
func (w *walker) bindFit(rt typeInfo, decls, fit []*seqCallable) callBinding {
	if len(fit) != 1 {
		if len(fit) == 0 {
			fit = decls
		}
		return unresolved("overload not proven", fit...)
	}
	return w.a.bindMember(rt, fit[0])
}

// propertyCall is a call of the value of property p read on rt. A val
// initialized with a lambda and read without a custom getter calls that
// lambda; a value whose type has a selected invoke operator calls it after
// the read; any other value is a function value.
func (w *walker) propertyCall(p *seqProp, rt typeInfo, args argList) callBinding {
	if p.fn != nil && !p.mutable && !p.overridable() && p.getter == nil {
		return direct(p.fn, "val initialized with a lambda")
	}
	if b, ok := w.invokeBinding(w.a.propType(p), args); ok {
		b.prop, b.propRecv = p, rt
		return b
	}
	b := callBinding{dispatch: dispatchFunction, evidence: "property of function type: the function value is not known", prop: p, propRecv: rt}
	if p.fn != nil {
		b.candidates = []*seqCallable{p.fn}
	}
	return b
}

// invokeBinding binds a call of a value of type t through a selected invoke
// operator, member or extension; ok is false when there is none.
func (w *walker) invokeBinding(t typeInfo, args argList) (callBinding, bool) {
	if t.fn != nil || t.fnType {
		return callBinding{}, false
	}
	if t.class != nil && t.dup {
		if ops := w.a.dupOperators(t, "invoke"); len(ops) > 0 {
			return unresolved("expect/actual or duplicate declarations of "+t.class.qualified, ops...), true
		}
		return callBinding{}, false
	}
	if t.class != nil {
		var ops []*seqCallable
		for _, m := range w.accessible(lookupMember(t.class, "invoke")) {
			if m.operator || m.override {
				ops = append(ops, m)
			}
		}
		if len(ops) > 0 {
			return w.memberCall(t, ops, args), true
		}
	}
	if !t.known() {
		return callBinding{}, false
	}
	args.operator = true
	return w.extension(t, "invoke", args)
}

// unqualified binds a call of a simple name: locals, then implicit receivers
// innermost first, companions, top-level functions and constructors. A
// receiver of unknown type may declare any name, so a binding found past it
// stays a candidate.
func (w *walker) unqualified(name string, args argList) callBinding {
	if l, ok := w.lookup(name); ok {
		switch {
		case l.fn != nil && l.fn.kind == "local":
			b := direct(l.fn, "local function")
			b.await = l.fn.suspend
			return b
		case l.fn != nil && !l.mutable:
			return direct(l.fn, "val initialized with a lambda")
		case l.class != nil:
			return w.ctorCall(w.a.classInfo(l.class), args, nil)
		default:
			if b, ok := w.invokeBinding(l.t, args); ok {
				return b
			}
		}
		return callBinding{dispatch: dispatchFunction, evidence: "a parameter or local variable holds the function"}
	}
	uncertain := ""
	// inapplicable are member overloads that cannot take the arguments; the
	// lookup continues past them as Kotlin's does.
	var inapplicable []*seqCallable
	for i := len(w.recv) - 1; i >= 0; i-- {
		r := w.recv[i]
		switch {
		case r.unknown:
			if uncertain == "" {
				uncertain = "an implicit receiver whose type is not known may declare " + name
			}
			continue
		case r.t.class != nil:
			if decls := w.accessible(lookupMember(r.t.class, name)); len(decls) > 0 {
				if fit, _ := w.chooseOverload(decls, args); len(fit) > 0 {
					return demoteIf(w.memberOrExtension(r.t, decls, fit, name, args), uncertain)
				}
				inapplicable = append(inapplicable, decls...)
			}
			if p := w.prop(r.t.class, name); p != nil {
				return demoteIf(w.propertyCall(p, r.t, args), uncertain)
			}
			if openWorld(r.t.class) && uncertain == "" {
				uncertain = "a supertype of " + r.t.class.local + " that is not selected may declare " + name
			}
		case r.t.external != "":
			if knownMembers[r.t.external][name] {
				return callBinding{dispatch: dispatchExternal, evidence: "member of " + r.t.external}
			}
		}
		if b, ok := w.extension(r.t, name, args); ok {
			return demoteIf(b, uncertain)
		}
		// An extension outside the selection may still take the call on
		// this receiver, and would win over every outer one.
		if reason := w.unseenExtension(r, name); reason != "" && uncertain == "" {
			uncertain = reason
		}
	}
	for _, k := range w.companions() {
		if decls := w.accessible(k.members[name]); len(decls) > 0 {
			if fit, _ := w.chooseOverload(decls, args); len(fit) > 0 {
				return demoteIf(w.bindFit(typeInfo{class: k, exact: true}, decls, fit), uncertain)
			}
			inapplicable = append(inapplicable, decls...)
		}
		// A callable property of a companion, such as a val holding a
		// lambda, comes before top-level functions.
		if p := k.props[name]; p != nil {
			return demoteIf(w.propertyCall(p, typeInfo{class: k, exact: true}, args), uncertain)
		}
	}
	decls, external := w.a.lookupTop(w.f, name)
	decls = w.accessible(decls)
	if t := w.typeFrom(name); t.class != nil {
		// Constructors and same-named factory functions form one overload
		// set; a member of an implicit receiver may win over both.
		return demoteIf(w.ctorCall(t, args, decls), uncertain)
	}
	// Overload resolution goes tier by tier and continues past a tier
	// without an applicable function.
	tiers, _ := w.a.topTiers(w.f, name)
	var visible []*seqCallable
	for i, tier := range tiers {
		if i > 0 && external != "" {
			// An explicitly imported declaration outside the selection may
			// apply, so the lower tiers are not reached.
			break
		}
		tier = w.accessible(tier)
		visible = append(visible, tier...)
		fit, ok := w.chooseOverload(tier, args)
		switch {
		case len(fit) == 0:
			continue
		case !ok:
			return unresolved("overload not proven", fit...)
		}
		b := direct(fit[0], "top-level function")
		if fit[0].body == nil {
			b = unresolved("the declaration has no body in the selected sources", fit[0])
		}
		b.await = fit[0].suspend
		return demoteIf(b, uncertain)
	}
	if len(visible) > 0 && external == "" {
		return unresolved("overload not proven", visible...)
	}
	if p := w.a.lookupTopProp(w.f, name); p != nil {
		return demoteIf(w.propertyCall(p, typeInfo{}, args), uncertain)
	}
	if external != "" {
		return callBinding{dispatch: dispatchExternal, evidence: "imported from " + external + ", which is not a selected source"}
	}
	if len(inapplicable) > 0 {
		return unresolved("overload not proven: no member overload applies", inapplicable...)
	}
	if uncertain != "" {
		return unresolved(uncertain)
	}
	return unresolved("the name is not declared in the selected sources")
}

// unseenExtension reports why an extension that is not a selected
// declaration may supply name on the implicit receiver r: the file imports
// the name explicitly from outside the selection, or r is an external
// receiver with an imported kotlinx.coroutines extension of the name, or a
// wildcard import of an unselected package may declare one for it.
func (w *walker) unseenExtension(r receiver, name string) string {
	for _, imp := range w.f.imports {
		if !imp.Wildcard && importBinds(imp, name) && !w.a.selectedName(imp.Name) {
			return "precision gate: " + imp.Name + ", imported from outside the selected sources, may be an extension on the implicit receiver " + r.label + " and win over outer receivers"
		}
	}
	if r.t.class != nil || r.t.external == "" {
		return ""
	}
	external := w.f.canonicalExternal(r.t.external)
	if knownExtensions[external][name] && w.f.kotlinxStar {
		return "precision gate: kotlinx.coroutines declares " + name + " on the implicit receiver " + r.label + " (" + external + "), which wins over outer receivers"
	}
	for _, imp := range w.f.imports {
		if imp.Wildcard && !w.a.packages[imp.Name] && !functionFree(imp.Name) {
			return "precision gate: " + imp.Name + ".* is outside the selected sources and may declare " + name + " on the implicit receiver " + r.label
		}
	}
	return ""
}
func demoteIf(b callBinding, reason string) callBinding {
	if reason == "" {
		return b
	}
	return demote(b, reason)
}

// ctorCall binds a call of the class t names: its constructors and the
// visible same-named factory functions form one overload set.
func (w *walker) ctorCall(t typeInfo, args argList, factories []*seqCallable) callBinding {
	c := t.class
	if t.dup {
		var candidates []*seqCallable
		for _, k := range w.a.byQualified[c.qualified] {
			fit, _ := w.chooseOverload(k.ctors, args)
			candidates = append(candidates, fit...)
		}
		fit, _ := w.chooseOverload(factories, args)
		return unresolved("expect/actual or duplicate declarations of "+c.qualified, append(candidates, fit...)...)
	}
	reason := ""
	var decls []*seqCallable
	switch {
	case c.kind == "interface":
		reason = "an interface cannot be constructed"
	case c.kind != "class" && c.kind != "enum":
		reason = "an object is not constructed by a call"
	case c.abstract:
		reason = "an abstract class cannot be constructed"
	default:
		decls = slices.Clone(c.ctors)
	}
	decls = append(decls, factories...)
	if len(decls) == 0 {
		if reason == "" {
			reason = "the class declares no constructor in the selected sources"
		}
		return unresolved(reason)
	}
	fit, ok := w.chooseOverload(decls, args)
	if !ok {
		if len(fit) == 0 {
			fit = decls
		}
		return unresolved("overload not proven", fit...)
	}
	if fit[0].kind != "ctor" {
		if fit[0].body == nil {
			return unresolved("the declaration has no body in the selected sources", fit[0])
		}
		b := direct(fit[0], "top-level function named like the class")
		b.await = fit[0].suspend
		return b
	}
	return direct(fit[0], "constructor of "+c.local)
}

// baseConstructor binds a superclass constructor delegation, which runs a
// constructor of base and never a factory function.
func (w *walker) baseConstructor(base *seqClass, args argList) callBinding {
	if dups := w.a.byQualified[base.qualified]; base.enclosing == nil && len(dups) > 1 {
		var candidates []*seqCallable
		for _, k := range dups {
			candidates = append(candidates, k.ctors...)
		}
		return unresolved("expect/actual or duplicate declarations of "+base.qualified, candidates...)
	}
	if len(base.ctors) == 0 {
		return unresolved("the class declares no constructor in the selected sources")
	}
	fit, ok := w.chooseOverload(base.ctors, args)
	if !ok {
		if len(fit) == 0 {
			fit = base.ctors
		}
		return unresolved("overload not proven", fit...)
	}
	return direct(fit[0], "superclass constructor of "+base.local)
}

// superClass is the supertype that super or super<T> in recv names, or nil;
// dups are supertypes whose name several selected declarations share, which
// leave the reached body unproven. An unqualified super names the one direct
// supertype that supplies an implementation of the member; supplies reports
// one. Without such a supertype it is the superclass or the only interface;
// with several it is nil.
func (w *walker) superClass(recv *sitter.Node, supplies func(*seqClass) bool) (k *seqClass, dups []*seqClass) {
	owner := w.c.owner
	if owner == nil {
		return nil, nil
	}
	if named := firstChild(recv, "user_type"); named != nil {
		t := w.a.resolveType(owner.file, owner, nil, typeText(named, w.f.src))
		if t.dup {
			dups = []*seqClass{t.class}
		}
		return t.class, dups
	}
	direct := owner.ifaces
	if owner.base != nil {
		direct = append([]*seqClass{owner.base}, direct...)
	}
	var supplying []*seqClass
	for _, s := range direct {
		if supplies(s) {
			supplying = append(supplying, s)
		}
	}
	switch {
	case len(supplying) == 1:
		k = supplying[0]
	case len(supplying) > 1:
	case owner.base != nil:
		k = owner.base
	case len(owner.ifaces) == 1:
		k = owner.ifaces[0]
	}
	return k, owner.dupSupers
}

// superMember binds super.name(...) or super<T>.name(...).
func (w *walker) superMember(recv *sitter.Node, name string, args argList) callBinding {
	if w.c.owner == nil {
		return unresolved("super outside a class")
	}
	supplies := func(s *seqClass) bool {
		return slices.ContainsFunc(w.accessible(lookupMember(s, name)), func(m *seqCallable) bool { return m.body != nil })
	}
	k, dups := w.superClass(recv, supplies)
	if len(dups) > 0 {
		// Several selected declarations share a supertype's name, so which
		// body super reaches is not proven.
		var candidates []*seqCallable
		for _, d := range dups {
			for _, c := range w.a.byQualified[d.qualified] {
				candidates = append(candidates, lookupMember(c, name)...)
			}
		}
		return unresolved("expect/actual or duplicate declarations of a supertype", candidates...)
	}
	if k == nil {
		return unresolved("the supertype is not proven: it is not a selected declaration, or several direct supertypes implement " + name)
	}
	decls := w.accessible(lookupMember(k, name))
	if len(decls) == 0 {
		return unresolved("the member is not declared along the supertypes")
	}
	fit, ok := w.chooseOverload(decls, args)
	if !ok {
		return unresolved("overload not proven", decls...)
	}
	if m := fit[0]; m.owner.kind == "interface" && delegates(k, m.owner) {
		// The superclass implements the interface by delegation, so super
		// runs its generated forwarder to a delegate object whose class is
		// not proven, not the interface's default body.
		return unresolved("super call: "+k.local+" forwards "+name+" to a delegate object whose class is not proven", w.a.overrides(m.owner, m)...)
	}
	m := fit[0]
	switch {
	case m.body == nil:
		return unresolved("the supertype's member has no body")
	case m.owner != k && openWorld(k):
		// An unselected supertype of k may supply its own body.
		return unresolved("precision gate: super call through "+k.local+", whose supertypes leave the selected sources: an unselected superclass may supply "+name, m)
	case m.owner != k && m.owner.kind == "interface":
		return unresolved("precision gate: super call reaches the interface default of "+m.owner.local+" through "+k.local+"; name the interface with super<"+m.owner.name+"> to prove it", m)
	}
	b := direct(m, "super call: the supertype's body")
	b.await = m.suspend
	return w.gate(callSite{name: name, args: args, rt: typeInfo{class: k, exact: true}, super: k}, b)
}

// declared reports whether a selected declaration binds name for this call,
// which disables the stdlib and kotlinx special cases.
func (w *walker) declared(recv *sitter.Node, name string) bool {
	if tiers, _ := w.a.visibleExtensions(w.f, name); len(tiers) > 0 {
		return true
	}
	// A wildcard import of a package outside the selection may supply a
	// function of the name, which wins over the stdlib default imports; a
	// Java package declares no functions.
	for _, imp := range w.f.imports {
		if imp.Wildcard && !w.a.packages[imp.Name] && !functionFree(imp.Name) {
			return true
		}
	}
	// An explicit import of another declaration of the name, qualified call
	// or not, wins over the stdlib default imports and a kotlinx wildcard.
	for _, imp := range w.f.imports {
		if !imp.Wildcard && importBinds(imp, name) && !strings.HasPrefix(imp.Name, "kotlinx.coroutines.") && !strings.HasPrefix(imp.Name, "kotlin.") {
			return true
		}
	}
	for _, r := range w.recv {
		if r.t.class != nil && len(w.accessible(lookupMemberExt(r.t.class, name))) > 0 {
			return true
		}
	}
	if recv != nil {
		if _, ok := w.packageQualifier(recv); ok {
			// pkg.name(...) calls a declaration of that package, never a
			// stdlib or kotlinx function.
			return true
		}
		if st, static := w.staticReceiver(recv); static {
			// An object or companion value takes the stdlib functions unless
			// it declares the name; any other qualifier may.
			holder := staticHolder(st)
			if st.class == nil || st.class.nested[name] != nil || holder == nil {
				return true
			}
			return w.declaresMember(holder, name) || openWorld(holder)
		}
		// A member wins over the stdlib extension: only a receiver whose
		// members are known proves that none is named name. An external
		// type outside kotlin may declare it, as java.util.function.Function
		// declares apply, and so may a receiver whose type is not proven.
		rt := w.typeOf(recv)
		switch members, known := knownMembers[w.f.canonicalExternal(rt.external)]; {
		case rt.class != nil:
			return rt.dup || w.declaresMember(rt.class, name) || openWorld(rt.class)
		case rt.fn != nil || rt.fnType || strings.HasPrefix(rt.external, "kotlin."):
			return false
		case known:
			return members[name]
		}
		if canonical, _ := w.f.coroutineName(name); canonical == "await" || canonical == "join" {
			// Whatever declares these members, the call stays external and
			// only marks a possible suspension.
			return false
		}
		return true
	}
	if _, ok := w.lookup(name); ok {
		return true
	}
	// The unqualified lookup order of unqualified: receiver members and
	// callable properties, companions, top-level properties and functions.
	// An implicit receiver of unknown type, or with a supertype outside the
	// selection, may declare the name and would win over the stdlib.
	for _, r := range w.recv {
		if r.unknown || r.t.class != nil && (w.declaresMember(r.t.class, name) || openWorld(r.t.class)) {
			return true
		}
	}
	for _, k := range w.companions() {
		if len(w.accessible(k.members[name])) > 0 || k.props[name] != nil {
			return true
		}
	}
	if w.a.lookupTopProp(w.f, name) != nil {
		return true
	}
	decls, external := w.a.lookupTop(w.f, name)
	return len(w.accessible(decls)) > 0 || external != "" && !strings.HasPrefix(external, "kotlinx.coroutines.")
}

// declaresMember reports an accessible member function or a property named
// name of c or its selected supertypes.
func (w *walker) declaresMember(c *seqClass, name string) bool {
	return len(w.accessible(lookupMember(c, name))) > 0 || lookupProp(c, name) != nil
}

// special lowers the stdlib scope and loop functions and the kotlinx
// coroutine builders, blocks and suspending functions.
func (w *walker) special(n, recv *sitter.Node, name string, args argList) ([]sequence.Event, bool) {
	// Coroutine functions are classified by the imported declaration's own
	// name, so an `as` alias neither hides nor disguises them; a kotlinx
	// import aliased to a stdlib name is not that stdlib function.
	canonical, imported := w.f.coroutineName(name)
	_, aliased := w.f.kotlinx[name]
	isScope, isLoop := scopeFns[name] && !aliased, loopFns[name] && !aliased
	isBuilder := imported && coroutineBuilders[canonical]
	suspends, isBlock := coroutineBlocks[canonical]
	isBlock = isBlock && imported
	isSuspending := suspendingExternals[canonical]
	if !isScope && !isLoop && !isBuilder && !isBlock && !isSuspending {
		return nil, false
	}
	if w.declared(recv, name) {
		return nil, false
	}
	labels := []string{name}
	if args.label != "" {
		labels = append(labels, args.label)
	}
	switch {
	case isScope && name == "with":
		lambda := inlineLambda(args, 1)
		if recv != nil || lambda == nil {
			return nil, false
		}
		events := w.expr(args.values[0])
		rt := w.typeOf(args.values[0])
		if rt.static {
			// A class name passed as the value is its companion object; an
			// object is itself.
			if holder := staticHolder(rt); holder != nil {
				rt = typeInfo{class: holder, exact: true}
			} else {
				rt = typeInfo{}
			}
		}
		r := receiverFor(rt, name)
		return append(events, w.inline(lambda, &r, typeInfo{}, false, labels...)...), true
	case isScope:
		lambda := inlineLambda(args, 0)
		if lambda == nil {
			return nil, false
		}
		var rt typeInfo
		var events []sequence.Event
		switch {
		case recv != nil:
			events = w.expr(recv)
			rt = w.typeOf(recv)
			if hasOptionalChain(firstNamed(n)) {
				// recv?.let runs only on a non-null receiver.
				rt.nullable = false
			}
			if holder := staticHolder(rt); rt.static && holder != nil {
				// An object or companion named by its class is the value.
				rt = typeInfo{class: holder, exact: true}
			}
		case len(w.recv) > 0:
			rt = w.recv[len(w.recv)-1].t
		}
		switch name {
		case "run":
			if recv == nil {
				return w.inline(lambda, nil, typeInfo{}, false, labels...), true
			}
			fallthrough
		case "apply":
			r := receiverFor(rt, name)
			return append(events, w.inline(lambda, &r, typeInfo{}, false, labels...)...), true
		}
		// let, also, takeIf and takeUnless pass the receiver as it.
		return append(events, w.inline(lambda, nil, rt, true, labels...)...), true
	case isLoop && name == "repeat":
		lambda := inlineLambda(args, 1)
		if recv != nil || lambda == nil {
			return nil, false
		}
		events := w.expr(args.values[0])
		// The loop may run zero times, so a labeled exit inside it is
		// conditional.
		inner := w.conditionally(func() []sequence.Event {
			return w.inline(lambda, nil, typeInfo{external: "kotlin.Int"}, true, labels...)
		})
		return append(events, w.region(sequence.Loop, "repeat("+labelText(w.text(args.values[0]))+")", n, inner, nil)...), true
	case isLoop:
		lambda := inlineLambda(args, 0)
		if recv == nil || lambda == nil {
			return nil, false
		}
		events := w.expr(recv)
		// forEachIndexed passes two parameters, so it has no implicit it.
		inner := w.conditionally(func() []sequence.Event {
			return w.inline(lambda, nil, typeInfo{}, name != "forEachIndexed", labels...)
		})
		return append(events, w.region(sequence.Loop, name+" over "+labelText(w.text(recv)), n, inner, nil)...), true
	case isBuilder:
		// The block is the trailing lambda or a final lambda literal in the
		// argument list, such as launch(block = { ... }).
		block := inlineLambda(args, len(args.values)-boolInt(args.lambda == nil))
		if block == nil {
			return nil, false
		}
		var events []sequence.Event
		if recv != nil {
			events = w.expr(recv)
		}
		for _, v := range args.values {
			if v != block {
				events = append(events, w.expr(v)...)
			}
		}
		r := receiver{t: typeInfo{external: coroutineScope}, label: name}
		lambda := w.lambda(block, &r)
		e := w.event(sequence.Async, name, n)
		e.Dispatch, e.Target = dispatchDirect, lambda.id
		e.Evidence = "kotlinx.coroutines " + canonical + " starts a coroutine that runs concurrently; it is not joined here"
		return append(events, e), true
	case isBlock:
		lambda := inlineLambda(args, len(args.values)-boolInt(args.lambda == nil))
		if recv != nil || lambda == nil {
			return nil, false
		}
		var events []sequence.Event
		for _, v := range args.values {
			if v != lambda {
				events = append(events, w.expr(v)...)
			}
		}
		e := w.event(sequence.Call, name, n)
		e.Dispatch, e.Await = dispatchExternal, suspends
		e.Evidence = "kotlinx.coroutines " + canonical + " runs the lambda in place and returns when it completes; the lambda is shown inline"
		if !suspends {
			e.Evidence = "kotlinx.coroutines runBlocking blocks the thread until the lambda completes; the lambda is shown inline"
		}
		events = append(events, e)
		r := receiver{t: typeInfo{external: coroutineScope}, label: name}
		return append(events, w.inline(lambda, &r, typeInfo{}, false, labels...)...), true
	case isSuspending:
		member := canonical == "await" || canonical == "join"
		if member != (recv != nil) || !w.f.kotlinxStar && len(w.f.kotlinx) == 0 || !member && !imported {
			return nil, false
		}
		var events []sequence.Event
		if recv != nil {
			events = w.expr(recv)
		}
		events = append(events, w.args(args, nil)...)
		e := w.event(sequence.Call, labelText(w.text(firstNamed(n))), n)
		e.Dispatch, e.Await = dispatchExternal, true
		e.Evidence = "kotlinx.coroutines " + canonical + " may suspend"
		return append(events, e), true
	}
	return nil, false
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// ---- constructors ----

// primaryBody is the synthesized primary constructor: the superclass
// constructor call, then the `by` delegate expressions in written order,
// wherever the header lists them, then property initializers and init
// blocks in declaration order.
func (w *walker) primaryBody(c *seqClass) []sequence.Event {
	var events, delegates []sequence.Event
	for _, spec := range c.supers {
		for i := uint(0); i < spec.NamedChildCount(); i++ {
			switch child := spec.NamedChild(i); child.Kind() {
			case "constructor_invocation":
				events = append(events, w.superConstructor(c, child, valueArgs(w.f, firstChild(child, "value_arguments")))...)
			case "explicit_delegation":
				delegates = append(delegates, w.expr(lastNamed(child))...)
			}
		}
	}
	events = append(events, delegates...)
	return append(events, w.initializers(c)...)
}

// superConstructor calls the base constructor with args; n is the syntax of
// the call.
func (w *walker) superConstructor(c *seqClass, n *sitter.Node, args argList) []sequence.Event {
	events := w.args(args, nil)
	label := "super constructor"
	if typ := firstChild(n, "user_type"); typ != nil {
		label = labelText(w.text(typ)) + "(...)"
	}
	var b callBinding
	switch {
	case c.base != nil:
		b = w.baseConstructor(c.base, args)
	case len(c.dupSupers) > 0:
		// The superclass name has several selected declarations.
		b = unresolved("expect/actual or duplicate declarations of the superclass")
		if typ := firstChild(n, "user_type"); typ != nil {
			if t := w.a.resolveTypeKind(c.file, c, nil, typeText(typ, w.f.src), relations.Inheritance); t.class != nil && t.dup {
				b = w.baseConstructor(t.class, args)
			}
		}
	case c.openBase:
		b = callBinding{dispatch: dispatchExternal, evidence: "constructor of a superclass that is not selected"}
	default:
		return events
	}
	if b.target != nil {
		b = w.gate(callSite{name: b.target.owner.name, args: args, ctors: b.target.owner}, b)
	}
	return append(events, w.eventFor(n, callLabel(callInfo{b: b, label: label}), b))
}

// secondaryBody runs this(...) or super(...), the initializers when there is
// no primary constructor, then the block.
func (w *walker) secondaryBody(ctor *seqCallable) []sequence.Event {
	c := ctor.owner
	var events []sequence.Event
	d := ctor.delegation
	delegatesThis := d != nil && hasToken(d, "this")
	switch {
	case delegatesThis:
		args := valueArgs(w.f, firstChild(d, "value_arguments"))
		events = w.args(args, nil)
		var others []*seqCallable
		for _, k := range c.ctors {
			if k != ctor {
				others = append(others, k)
			}
		}
		b := unresolved("overload not proven", others...)
		if fit, ok := w.chooseOverload(others, args); ok {
			b = w.gate(callSite{name: c.name, args: args, ctors: c}, direct(fit[0], "this(...) delegates to another constructor of "+c.local))
		}
		events = append(events, w.eventFor(d, callLabel(callInfo{b: b, label: "this(...)"}), b))
	case d != nil:
		events = w.superConstructor(c, d, valueArgs(w.f, firstChild(d, "value_arguments")))
	default:
		events = w.superConstructor(c, ctor.node, argList{})
	}
	if !delegatesThis && c.primary == nil {
		events = append(events, w.initializers(c)...)
	}
	return append(events, w.block(firstChild(ctor.node, "statements"))...)
}

// initializers lowers property initializers and init blocks in order.
func (w *walker) initializers(c *seqClass) []sequence.Event {
	var events []sequence.Event
	for _, n := range c.inits {
		switch n.Kind() {
		case "anonymous_initializer":
			events = append(events, w.block(firstChild(n, "statements"))...)
		case "property_declaration":
			p := c.props[propertyName(w.f, n)]
			if p == nil || p.node != n {
				continue
			}
			if p.init != nil {
				events = append(events, w.expr(p.init)...)
			}
			if p.delegate != nil {
				events = append(events, w.expr(p.delegate)...)
			}
		}
	}
	return events
}

func propertyName(f *seqFile, n *sitter.Node) string {
	if v := firstChild(n, "variable_declaration"); v != nil {
		return f.text(firstChild(v, "simple_identifier"))
	}
	return ""
}

// ---- types ----

var literalKinds = map[string]string{
	"integer_literal": "Int", "long_literal": "Long", "real_literal": "Double", "string_literal": "String",
	"boolean_literal": "Boolean", "character_literal": "Char", "hex_literal": "Int", "bin_literal": "Int",
}

// literalKind is the Kotlin type of a literal: a real literal is Float with
// an f or F suffix and Double otherwise.
func literalKind(f *seqFile, n *sitter.Node) string {
	if n.Kind() == "real_literal" {
		if text := f.text(n); strings.HasSuffix(text, "f") || strings.HasSuffix(text, "F") {
			return "Float"
		}
	}
	return literalKinds[n.Kind()]
}

// typeOf is what the walker proves about an expression. The result of each
// node is kept: binding a call types its arguments, whose calls type theirs,
// so nested calls would otherwise be typed again at every level, a cost
// exponential in the nesting depth. A lambda or object literal is typed
// afresh, since lowering registers its callable or class.
func (w *walker) typeOf(n *sitter.Node) typeInfo {
	if n == nil {
		return typeInfo{}
	}
	switch n.Kind() {
	case "lambda_literal", "anonymous_function", "object_literal":
		return w.typeOfNode(n)
	}
	if t, ok := w.types[n.Id()]; ok {
		return t
	}
	t := w.typeOfNode(n)
	if w.types == nil {
		w.types = map[uintptr]typeInfo{}
	}
	w.types[n.Id()] = t
	return t
}

func (w *walker) typeOfNode(n *sitter.Node) typeInfo {
	if _, ok := literalKinds[n.Kind()]; ok {
		return typeInfo{external: "kotlin." + literalKind(w.f, n)}
	}
	switch n.Kind() {
	case "parenthesized_expression":
		return w.typeOf(firstNamed(n))
	case "postfix_expression":
		t := w.typeOf(firstNamed(n))
		t.nullable = false
		return t
	case "as_expression":
		return w.typeFrom(typeText(lastNamed(n), w.f.src))
	case "simple_identifier":
		name := w.text(n)
		if l, ok := w.lookup(name); ok {
			switch {
			case l.fn != nil:
				return typeInfo{fn: l.fn}
			case l.class != nil:
				return typeInfo{class: l.class, static: true, exact: true}
			}
			return l.t
		}
		if _, p := w.implicitProp(name); p != nil {
			return w.a.propType(p)
		}
		if t, ok := w.staticReceiver(n); ok {
			return t
		}
	case "this_expression":
		if label := firstChild(n, "type_identifier"); label != nil {
			for i := len(w.recv) - 1; i >= 0; i-- {
				if w.recv[i].label == w.text(label) {
					return w.recv[i].t
				}
			}
			return typeInfo{}
		}
		if len(w.recv) > 0 {
			return w.recv[len(w.recv)-1].t
		}
	case "object_literal":
		if c := w.a.localClass[n.Id()]; c != nil {
			return typeInfo{class: c, exact: true}
		}
	case "lambda_literal", "anonymous_function":
		if c := w.a.lambdas[n.Id()]; c != nil {
			return typeInfo{fn: c}
		}
		return typeInfo{fnType: true}
	case "navigation_expression":
		if t, ok := w.staticReceiver(n); ok {
			return t
		}
		recv, suffix := firstNamed(n), lastNamed(n)
		id := firstChild(suffix, "simple_identifier")
		if id == nil {
			return typeInfo{}
		}
		name := w.text(id)
		if outer, ok := w.staticReceiver(recv); ok && outer.class != nil {
			c := outer.class
			if entry := c.entries[name]; entry != nil {
				return typeInfo{class: entry, exact: true}
			}
			if c.kind == "enum" {
				return typeInfo{class: c}
			}
			if c.companion != nil {
				c = c.companion
			}
			if p := w.prop(c, name); p != nil {
				return w.a.propType(p)
			}
			return typeInfo{}
		}
		// The property is the one whose access is lowered; an access that
		// stays unresolved proves no type. A safe access may give null.
		rt := w.typeOf(recv)
		safe := suffix.Child(0) != nil && suffix.Child(0).Kind() == "?."
		if safe {
			rt.nullable = false
		}
		p, _, uncertain, alt := w.propertyOn(rt, name)
		if p == nil || uncertain || alt != nil {
			return typeInfo{}
		}
		t := w.a.propType(p)
		t.nullable = t.nullable || safe
		return t
	case "infix_expression":
		left, mid := n.NamedChild(0), n.NamedChild(1)
		if left == nil || mid == nil || mid.Kind() != "simple_identifier" || n.NamedChildCount() != 3 {
			return typeInfo{}
		}
		return w.returnType(w.bindInfix(left, lastNamed(n), w.text(mid)).b)
	case "call_expression":
		recv, name := w.callee(n)
		if name == "" {
			return typeInfo{}
		}
		if recv != nil && (name == "apply" || name == "also") && !w.declared(recv, name) {
			return w.typeOf(recv)
		}
		canonical, imported := w.f.coroutineName(name)
		if scopeFns[name] || loopFns[name] || imported && coroutineBuilders[canonical] {
			if !w.declared(recv, name) {
				return typeInfo{}
			}
		}
		var b callBinding
		safe := hasOptionalChain(firstNamed(n))
		if recv != nil && recv.Kind() == "super_expression" {
			b = w.superMember(recv, name, callArgs(w.f, n))
		} else {
			b = w.bindCall(recv, name, callArgs(w.f, n), safe).b
		}
		// A safe call gives null when its receiver is null.
		t := w.returnType(b)
		t.nullable = t.nullable || safe
		return t
	}
	return typeInfo{}
}

// returnType is the declared result of a bound call; a constructor makes
// exactly its class. An unresolved call proves no result type.
func (w *walker) returnType(b callBinding) typeInfo {
	if b.dispatch == dispatchUnresolved {
		return typeInfo{}
	}
	c := b.target
	if c == nil {
		c = b.decl
	}
	switch {
	case c == nil:
	case c.kind == "ctor":
		return typeInfo{class: c.owner, exact: true}
	case c.returns != "":
		return w.a.resolveType(c.file, c.owner, c.tparams, c.returns)
	}
	return typeInfo{}
}
