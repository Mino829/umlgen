package python

import (
	"maps"
	"strings"
	"unicode/utf8"

	sitter "github.com/tree-sitter/go-tree-sitter"

	"github.com/Mino829/umlgen/internal/sequence"
)

// walker lowers one callable body to ordered events in Python evaluation
// order: callee and receiver, then arguments, then the call. env holds the
// definite facts of local names along straight-line code; branches join
// conservatively and loops forget what they rebind. attrs holds facts of
// self attributes assigned in this body until the next call.
type walker struct {
	a     *seqAnalysis
	f     *pyFunc
	m     *pyModule
	env   map[string]value
	attrs map[string]value
	comps []*pyScope
	// self and cls name the first parameter of a method or classmethod
	// while it is not rebound.
	self, cls string
	depth     int
}

func (a *seqAnalysis) lower(f *pyFunc) {
	w := &walker{a: a, f: f, m: f.m, env: map[string]value{}}
	w.declareParams()
	var body []sequence.Event
	if f.kind == "lambda" {
		body, _ = w.expr(f.body)
	} else {
		body, _ = w.block(f.body)
	}
	returns := ""
	if f.returns != nil {
		returns = compactText(f.returns, f.m.src)
	}
	a.program.Callables = append(a.program.Callables, sequence.Callable{
		ID: f.id, Selector: f.selector, Qualified: f.qualified, Local: f.local, Name: f.name, Participant: f.participant,
		Returns: returns, File: f.m.path, Span: nodeSpan(f.node), Body: body,
	})
}

// declareParams gives each parameter its annotation contract; self and cls
// are nominal unless their class is a verified typing.final class.
func (w *walker) declareParams() {
	f := w.f
	static, classMethod := false, false
	if f.owner != nil && f.kind != "lambda" {
		for _, d := range w.a.decorators(f) {
			static = static || d.kind == decStatic
			classMethod = classMethod || d.kind == decClassMethod
		}
	}
	for i, p := range f.params {
		var v value
		switch {
		case i == 0 && f.owner != nil && f.kind != "lambda" && !static && p.kind <= paramNormal:
			v = w.a.instanceOf(f.owner)
			if classMethod {
				v.kind, w.cls = vClass, p.name
			} else {
				w.self = p.name
			}
		case p.kind == paramStar || p.kind == paramDoubleStar:
			v = unknown(blockNoAnnotation, "variadic parameter "+p.name)
		case p.annotation != nil:
			v = w.a.annotationValue(decorScope(f), p.annotation, 0)
		default:
			v = unknown(blockNoAnnotation, "parameter "+p.name+" has no annotation")
		}
		w.env[p.name] = v
	}
}

func (w *walker) text(n *sitter.Node) string { return w.m.text(n) }

// labelText is source text joined to one line and cut for a diagram label.
func labelText(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > 72 {
		return string([]rune(s)[:72]) + "..."
	}
	return s
}

func (w *walker) event(kind sequence.Kind, label string, n *sitter.Node) sequence.Event {
	return sequence.Event{Kind: kind, Label: label, File: w.m.path, Span: nodeSpan(n)}
}

func (w *walker) region(kind sequence.Kind, label string, n *sitter.Node, children, other []sequence.Event, exhaustive bool) []sequence.Event {
	if len(children) == 0 && len(other) == 0 {
		return nil
	}
	e := w.event(kind, label, n)
	e.Children, e.Else, e.Exhaustive = children, other, exhaustive && kind == sequence.Alt
	return []sequence.Event{e}
}

// callEvent is the event of a gated binding; a direct one is labeled with
// its body's path, any other with the written callee.
func (w *walker) callEvent(n *sitter.Node, label string, b callBinding) sequence.Event {
	e := w.event(b.kind, label, n)
	e.Dispatch, e.Evidence, e.Await = b.dispatch, b.evidence, b.await
	if b.dispatch == dispatchDirect && b.target != nil {
		e.Target, e.Label = b.target.id, b.target.local
	}
	e.Candidates = candidateIDs(b.cands)
	return e
}

// ---- names and flow facts ----

func (w *walker) name(name string) value {
	for i := len(w.comps) - 1; i >= 0; i-- {
		if _, ok := w.comps[i].names[name]; ok {
			return unknown(blockLocal, "comprehension variable "+name)
		}
	}
	sc := w.f.scope
	switch {
	case sc.globals[name]:
		return w.a.global(w.m, name, false, 0)
	case sc.nonlocals[name]:
		return unknown(blockRebound, name+" is declared nonlocal and may be rebound")
	case sc.rebound[name]:
		return unknown(blockRebound, name+" is rebound by a nested function through nonlocal")
	}
	if _, local := sc.names[name]; local {
		if v, ok := w.env[name]; ok {
			return v
		}
		return unknown(blockLocal, "local "+name+" has no definite value here")
	}
	return w.a.lookup(sc.parent, name, false, 0)
}

func (w *walker) setLocal(name string, v value) {
	sc := w.f.scope
	if sc.globals[name] || sc.nonlocals[name] {
		return
	}
	w.rebind(name)
	w.env[name] = v
}

// rebind drops the facts tied to the first parameter when it is rebound:
// the self-attribute facts described the old object, and super() reads it.
func (w *walker) rebind(name string) {
	switch {
	case name == "":
	case name == w.self:
		w.self, w.attrs = "", nil
	case name == w.cls:
		w.cls = ""
	}
}

func (w *walker) snapshot() map[string]value { return maps.Clone(w.env) }

// join keeps the facts that hold on both paths.
func (w *walker) join(other map[string]value) {
	for k, v := range w.env {
		if o, ok := other[k]; !ok || !sameValue(v, o) {
			delete(w.env, k)
		}
	}
}

// joinEnv is a new map of the facts that hold in both x and y.
func joinEnv(x, y map[string]value) map[string]value {
	out := make(map[string]value, len(x))
	for k, v := range x {
		if o, ok := y[k]; ok && sameValue(v, o) {
			out[k] = v
		}
	}
	return out
}

// forget drops the facts of every name a statement may rebind.
func (w *walker) forget(n *sitter.Node) {
	w.attrs = nil
	w.boundNames(n, 0, func(name string) {
		w.rebind(name)
		delete(w.env, name)
	})
}

func (w *walker) boundNames(n *sitter.Node, depth int, visit func(string)) {
	if n == nil || depth > maxSyntaxDepth {
		return
	}
	switch n.Kind() {
	case "function_definition", "class_definition":
		visit(w.text(n.ChildByFieldName("name")))
		return
	case "lambda":
		return
	case "list_comprehension", "set_comprehension", "dictionary_comprehension", "generator_expression":
		// Iteration variables are the comprehension's own, but a walrus
		// inside it binds in the enclosing function.
		walrusNames(w.m, n, depth+1, visit)
		return
	case "named_expression":
		visit(w.text(n.ChildByFieldName("name")))
	case "assignment", "augmented_assignment":
		targetNames(w.m, n.ChildByFieldName("left"), 0, visit)
	case "for_statement":
		targetNames(w.m, n.ChildByFieldName("left"), 0, visit)
	case "as_pattern":
		targetNames(w.m, n.ChildByFieldName("alias"), 0, visit)
	case "delete_statement", "case_pattern":
		targetNames(w.m, n, 0, visit)
	case "import_statement", "import_from_statement":
		for _, name := range fieldChildren(n, "name") {
			dotted, alias := importedNameOf(w.m, name)
			if alias != "" {
				visit(alias)
			} else {
				first, _, _ := strings.Cut(dotted, ".")
				visit(first)
			}
		}
	case "except_clause", "except_group_clause":
		for i := uint(0); i < n.NamedChildCount(); i++ {
			if child := n.NamedChild(i); exceptAlias(n, child) {
				targetNames(w.m, child, 0, visit)
			}
		}
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		w.boundNames(n.NamedChild(i), depth+1, visit)
	}
}

// walrusNames visits the names that walrus expressions inside n bind,
// skipping lambdas, whose walrus targets are their own locals.
func walrusNames(m *pyModule, n *sitter.Node, depth int, visit func(string)) {
	if n == nil || depth > maxSyntaxDepth {
		return
	}
	switch n.Kind() {
	case "lambda":
		return
	case "named_expression":
		visit(m.text(n.ChildByFieldName("name")))
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		walrusNames(m, n.NamedChild(i), depth+1, visit)
	}
}

func targetNames(m *pyModule, n *sitter.Node, depth int, visit func(string)) {
	if n == nil || depth > maxSyntaxDepth {
		return
	}
	switch n.Kind() {
	case "identifier":
		visit(m.text(n))
	case "attribute", "subscript":
	default:
		for i := uint(0); i < n.NamedChildCount(); i++ {
			targetNames(m, n.NamedChild(i), depth+1, visit)
		}
	}
}

// ---- statements ----

// block lowers statements in order; ends reports an unconditional exit or
// an unsupported barrier, after which nothing is lowered.
func (w *walker) block(n *sitter.Node) ([]sequence.Event, bool) {
	if n == nil || w.depth > maxSyntaxDepth {
		return nil, false
	}
	w.depth++
	defer func() { w.depth-- }()
	var events []sequence.Event
	for i := uint(0); i < n.NamedChildCount(); i++ {
		if w.a.ctx.Err() != nil {
			break
		}
		evs, ends := w.stmt(n.NamedChild(i))
		events = append(events, evs...)
		if ends {
			return events, true
		}
	}
	return events, false
}

func (w *walker) blockEvents(n *sitter.Node) []sequence.Event {
	events, _ := w.block(n)
	return events
}

func (w *walker) stmt(n *sitter.Node) ([]sequence.Event, bool) {
	switch n.Kind() {
	case "comment", "pass_statement", "global_statement", "nonlocal_statement", "future_import_statement",
		"type_alias_statement", "print_statement", "exec_statement":
		return nil, false
	case "expression_statement":
		var events []sequence.Event
		for i := uint(0); i < n.NamedChildCount(); i++ {
			evs, _ := w.expr(n.NamedChild(i))
			events = append(events, evs...)
		}
		return events, false
	case "return_statement":
		evs, _ := w.expr(firstNamedNode(n))
		return append(evs, w.event(sequence.Return, "return", n)), true
	case "raise_statement":
		var events []sequence.Event
		for i := uint(0); i < n.NamedChildCount(); i++ {
			evs, _ := w.expr(n.NamedChild(i))
			events = append(events, evs...)
		}
		return append(events, w.event(sequence.Return, "raise", n)), true
	case "break_statement":
		return []sequence.Event{w.event(sequence.Return, "break", n)}, true
	case "continue_statement":
		return []sequence.Event{w.event(sequence.Return, "continue", n)}, true
	case "delete_statement":
		var events []sequence.Event
		for i := uint(0); i < n.NamedChildCount(); i++ {
			events = append(events, w.deleteTarget(n.NamedChild(i))...)
		}
		return events, false
	case "assert_statement":
		cond := firstNamedNode(n)
		events, _ := w.expr(cond)
		var message []sequence.Event
		for i := uint(0); i < n.NamedChildCount(); i++ {
			if child := n.NamedChild(i); child.Id() != cond.Id() && child.Kind() != "comment" {
				evs, _ := w.expr(child)
				message = append(message, evs...)
			}
		}
		return append(events, w.region(sequence.Opt, "only when the assertion fails", n, message, nil, false)...), false
	case "if_statement":
		return w.ifStatement(n)
	case "while_statement":
		return w.whileStatement(n), false
	case "for_statement":
		return w.forStatement(n), false
	case "try_statement":
		return w.tryStatement(n), true
	case "with_statement":
		return w.withStatement(n), true
	case "match_statement":
		return w.matchStatement(n)
	case "function_definition", "class_definition", "decorated_definition":
		return w.definition(n), false
	case "import_statement", "import_from_statement":
		w.localImport(n)
		return nil, false
	}
	evs, _ := w.expr(n)
	return evs, false
}

func (w *walker) deleteTarget(n *sitter.Node) []sequence.Event {
	switch n.Kind() {
	case "identifier":
		w.rebind(w.text(n))
		delete(w.env, w.text(n))
		return nil
	case "attribute":
		w.attrs = nil
		evs, _ := w.expr(n.ChildByFieldName("object"))
		return evs
	case "subscript":
		evs, _ := w.expr(n.ChildByFieldName("value"))
		more, _ := w.expr(n.ChildByFieldName("subscript"))
		return append(evs, more...)
	}
	var events []sequence.Event
	for i := uint(0); i < n.NamedChildCount(); i++ {
		events = append(events, w.deleteTarget(n.NamedChild(i))...)
	}
	return events
}

// localImport binds the names of an import inside a function; the imported
// module's code is not modeled.
func (w *walker) localImport(n *sitter.Node) {
	module := ""
	if n.Kind() == "import_from_statement" {
		module = moduleNameOf(w.m, n.ChildByFieldName("module_name"))
	}
	for _, name := range fieldChildren(n, "name") {
		dotted, alias := importedNameOf(w.m, name)
		var v value
		bound := alias
		if n.Kind() == "import_statement" {
			target := dotted
			if alias == "" {
				target, _, _ = strings.Cut(dotted, ".")
				bound = target
			}
			v = w.a.importModule(w.m, &pyBinding{kind: bindImport, module: target})
		} else {
			if bound == "" {
				bound = dotted
			}
			v = w.a.fromImport(w.m, &pyBinding{kind: bindFrom, module: module, name: dotted}, false, 0)
		}
		w.setLocal(bound, v)
	}
}

func (w *walker) ifStatement(n *sitter.Node) ([]sequence.Event, bool) {
	cond := n.ChildByFieldName("condition")
	events, _ := w.expr(cond)
	pre, preAttrs := w.snapshot(), maps.Clone(w.attrs)
	then, thenEnds := w.block(n.ChildByFieldName("consequence"))
	thenEnv := w.snapshot()
	// The alternative starts from the facts before the branch.
	w.env, w.attrs = pre, preAttrs
	other, otherEnds, exhaustive := w.elseChain(fieldChildren(n, "alternative"))
	w.merge(thenEnv, thenEnds, otherEnds)
	events = append(events, w.region(sequence.Alt, "if "+labelText(w.text(cond)), n, then, other, exhaustive)...)
	return events, thenEnds && otherEnds && exhaustive
}

// merge joins the facts after two alternatives; a path that ended does not
// reach the join.
func (w *walker) merge(thenEnv map[string]value, thenEnds, otherEnds bool) {
	w.attrs = nil
	switch {
	case thenEnds && !otherEnds:
	case otherEnds && !thenEnds:
		w.env = thenEnv
	default:
		w.join(thenEnv)
	}
}

// elseChain lowers the elif and else clauses of an if statement; an elif is
// a nested alternative in the else region.
func (w *walker) elseChain(alts []*sitter.Node) ([]sequence.Event, bool, bool) {
	if len(alts) == 0 {
		return nil, false, false
	}
	alt := alts[0]
	if alt.Kind() == "else_clause" {
		events, ends := w.block(alt.ChildByFieldName("body"))
		return events, ends, true
	}
	cond := alt.ChildByFieldName("condition")
	events, _ := w.expr(cond)
	pre, preAttrs := w.snapshot(), maps.Clone(w.attrs)
	then, thenEnds := w.block(alt.ChildByFieldName("consequence"))
	thenEnv := w.snapshot()
	w.env, w.attrs = pre, preAttrs
	other, otherEnds, exhaustive := w.elseChain(alts[1:])
	w.merge(thenEnv, thenEnds, otherEnds)
	events = append(events, w.region(sequence.Alt, "elif "+labelText(w.text(cond)), alt, then, other, exhaustive)...)
	return events, thenEnds && otherEnds && exhaustive, true
}

func (w *walker) whileStatement(n *sitter.Node) []sequence.Event {
	w.forget(n)
	cond := n.ChildByFieldName("condition")
	inner, _ := w.expr(cond)
	body, _ := w.block(n.ChildByFieldName("body"))
	inner = append(inner, body...)
	w.forget(n)
	events := w.region(sequence.Loop, "while "+labelText(w.text(cond)), n, inner, nil, false)
	return append(events, w.loopElse(n, "while-else")...)
}

// loopElse lowers a loop's else clause as a separate region: it runs only
// when the loop ends without break.
func (w *walker) loopElse(n *sitter.Node, label string) []sequence.Event {
	alt := n.ChildByFieldName("alternative")
	if alt == nil {
		return nil
	}
	pre := w.snapshot()
	body, ends := w.block(alt.ChildByFieldName("body"))
	w.merge(pre, false, ends)
	return w.region(sequence.Opt, label+": only when the loop ends without break", alt, body, nil, false)
}

func (w *walker) forStatement(n *sitter.Node) []sequence.Event {
	var events []sequence.Event
	var iterable value
	rights := fieldChildren(n, "right")
	for _, right := range rights {
		evs, v := w.expr(right)
		events, iterable = append(events, evs...), v
	}
	if len(rights) != 1 {
		iterable = value{kind: vUnknown}
	}
	async := hasToken(n, "async")
	protocol := "__iter__"
	if async {
		protocol = "__aiter__"
	}
	events = append(events, w.protocol(n, iterable, protocol, false, false)...)
	w.forget(n)
	body, _ := w.block(n.ChildByFieldName("body"))
	w.forget(n)
	label := "for "
	if async {
		label = "async for "
	}
	label += labelText(w.text(n.ChildByFieldName("left"))) + " in " + labelText(joinText(w, rights))
	events = append(events, w.region(sequence.Loop, label, n, body, nil, false)...)
	return append(events, w.loopElse(n, "for-else")...)
}

func joinText(w *walker, nodes []*sitter.Node) string {
	texts := make([]string, len(nodes))
	for i, n := range nodes {
		texts[i] = w.text(n)
	}
	return strings.Join(texts, ", ")
}

// protocol emits the gated lookup of a protocol method (__iter__,
// __enter__, ...) on a receiver of a selected class. An unknown receiver
// gets an unresolved event when always is set, as context managers do.
func (w *walker) protocol(n *sitter.Node, recv value, name string, always, awaited bool) []sequence.Event {
	label := name
	if recv.kind == vInstance {
		label = recv.class.local + "." + name
		if _, found, why := w.a.lookupMember(recv.class, name); !found && why == nil && !always {
			return nil
		}
	} else if !always {
		return nil
	}
	s := callSite{node: n, label: label, awaited: awaited}
	if name == "__exit__" || name == "__aexit__" {
		// The exception type, value and traceback.
		s.positional = 3
	}
	b := w.a.finish(s, w.memberCall(recv, nil, name, s))
	if b.silent {
		return nil
	}
	w.attrs = nil
	return []sequence.Event{w.callEvent(n, label, b)}
}

func (w *walker) tryStatement(n *sitter.Node) []sequence.Event {
	w.forget(n)
	pre := w.snapshot()
	e := w.event(sequence.Unsupported, "try/except source regions; exceptional transfer and the continuation are not modeled", n)
	branch := func(label string, body *sitter.Node, prefix []sequence.Event) {
		w.env, w.attrs = maps.Clone(pre), nil
		events := append(prefix, w.blockEvents(body)...)
		e.Branches = append(e.Branches, sequence.Branch{Label: label, Events: events})
	}
	branch("try", n.ChildByFieldName("body"), nil)
	for i := uint(0); i < n.NamedChildCount(); i++ {
		switch c := n.NamedChild(i); c.Kind() {
		case "except_clause", "except_group_clause":
			w.env, w.attrs = maps.Clone(pre), nil
			label := "except"
			if c.Kind() == "except_group_clause" {
				label = "except*"
			}
			var prefix []sequence.Event
			var body *sitter.Node
			for j := uint(0); j < c.NamedChildCount(); j++ {
				child := c.NamedChild(j)
				switch {
				case child.Kind() == "block":
					body = child
				case exceptAlias(c, child):
					label += " as " + w.text(child)
				case child.Kind() != "comment":
					evs, _ := w.expr(child)
					prefix = append(prefix, evs...)
					label += " " + w.text(child)
				}
			}
			branch(labelText(label), body, prefix)
		case "else_clause":
			branch("else (only when the try body raised no exception)", c.ChildByFieldName("body"), nil)
		case "finally_clause":
			var body *sitter.Node
			for j := uint(0); j < c.NamedChildCount(); j++ {
				if child := c.NamedChild(j); child.Kind() == "block" {
					body = child
				}
			}
			branch("finally (on normal and exceptional exits)", body, nil)
		}
	}
	w.env, w.attrs = pre, nil
	return []sequence.Event{e}
}

// withStatement evaluates each context expression and its gated __enter__
// (or awaited __aenter__) in order, then shows the body and the __exit__
// calls in reverse order as captured regions: suppression of exceptions and
// the continuation are not modeled.
func (w *walker) withStatement(n *sitter.Node) []sequence.Event {
	async := hasToken(n, "async")
	enter, exit := "__enter__", "__exit__"
	if async {
		enter, exit = "__aenter__", "__aexit__"
	}
	var events []sequence.Event
	var managers []value
	var nodes []*sitter.Node
	for _, item := range withItems(n) {
		value := item.ChildByFieldName("value")
		expr, alias := value, (*sitter.Node)(nil)
		if value != nil && value.Kind() == "as_pattern" {
			expr, alias = value.NamedChild(0), value.ChildByFieldName("alias")
		}
		evs, v := w.expr(expr)
		events = append(events, evs...)
		events = append(events, w.protocol(item, v, enter, true, async)...)
		targetNames(w.m, alias, 0, func(name string) { delete(w.env, name) })
		managers, nodes = append(managers, v), append(nodes, item)
	}
	body := w.blockEvents(n.ChildByFieldName("body"))
	var exits []sequence.Event
	for i := len(managers) - 1; i >= 0; i-- {
		exits = append(exits, w.protocol(nodes[i], managers[i], exit, true, async)...)
	}
	label := "with: body between __enter__ and __exit__; exception suppression and the continuation are not modeled"
	if async {
		label = "async with: body between __aenter__ and __aexit__; exception suppression and the continuation are not modeled"
	}
	e := w.event(sequence.Unsupported, label, n)
	e.Branches = []sequence.Branch{{Label: "body", Events: body}, {Label: exit + " in reverse order (on normal and exceptional exits)", Events: exits}}
	return append(events, e)
}

func (w *walker) matchStatement(n *sitter.Node) ([]sequence.Event, bool) {
	var events []sequence.Event
	subjects := fieldChildren(n, "subject")
	for _, subject := range subjects {
		evs, _ := w.expr(subject)
		events = append(events, evs...)
	}
	// next holds the facts entering the next case: its pattern failed, or
	// its guard ran (with any walrus writes) and was false.
	next := w.snapshot()
	var after []map[string]value
	exhaustive, allEnd := false, true
	var branches []sequence.Branch
	for _, clause := range matchCases(n) {
		w.env = maps.Clone(next)
		w.attrs = nil
		var patterns []string
		var patternNodes []*sitter.Node
		var guard, body *sitter.Node
		for i := uint(0); i < clause.NamedChildCount(); i++ {
			switch child := clause.NamedChild(i); child.Kind() {
			case "case_pattern":
				patterns = append(patterns, w.text(child))
				patternNodes = append(patternNodes, child)
				targetNames(w.m, child, 0, func(name string) { delete(w.env, name) })
			case "if_clause":
				guard = child
			case "block":
				body = child
			}
		}
		if guard == nil {
			guard = clause.ChildByFieldName("guard")
		}
		if body == nil {
			body = clause.ChildByFieldName("consequence")
		}
		label := "case " + strings.Join(patterns, ", ")
		var branch []sequence.Event
		next = w.snapshot()
		if guard != nil {
			label += " " + w.text(guard)
			evs, _ := w.expr(firstNamedNode(guard))
			branch = append(branch, evs...)
			next = joinEnv(next, w.env)
		} else if len(patternNodes) == 1 && irrefutable(w.m, patternNodes[0], 0) {
			exhaustive = true
		}
		evs, ends := w.block(body)
		branches = append(branches, sequence.Branch{Label: labelText(label), Events: append(branch, evs...)})
		allEnd = allEnd && ends
		if !ends {
			after = append(after, w.snapshot())
		}
	}
	w.env = next
	w.attrs = nil
	if !exhaustive {
		after = append(after, maps.Clone(next))
	}
	for i, env := range after {
		if i == 0 {
			w.env = env
			continue
		}
		w.join(env)
	}
	if !hasEvents(branches) {
		return events, false
	}
	e := w.event(sequence.Alt, "match "+labelText(joinText(w, subjects)), n)
	e.Branches, e.Exhaustive = branches, exhaustive
	return append(events, e), exhaustive && allEnd
}

// irrefutable reports a wildcard or capture pattern from its syntax kinds: a
// bare `_`, a single-name dotted_name (a capture), or such a pattern with
// `as`. Literal patterns (None, True, False, numbers, strings) and value
// patterns (dotted names) are refutable.
func irrefutable(m *pyModule, pattern *sitter.Node, depth int) bool {
	if pattern == nil || depth > maxSyntaxDepth {
		return false
	}
	inner := firstNamedNode(pattern)
	if inner == nil {
		return strings.TrimSpace(m.text(pattern)) == "_"
	}
	if lastNamedNode(pattern).Id() != inner.Id() {
		// More than one sub-pattern: an open sequence pattern.
		return pattern.Kind() == "as_pattern" && irrefutable(m, inner, depth+1)
	}
	switch inner.Kind() {
	case "case_pattern", "as_pattern":
		return irrefutable(m, inner, depth+1)
	case "dotted_name":
		name := firstNamedNode(inner)
		if name == nil || lastNamedNode(inner).Id() != name.Id() || name.Kind() != "identifier" {
			return false
		}
		switch m.text(name) {
		case "None", "True", "False":
			return false
		}
		return true
	}
	return false
}

func hasEvents(branches []sequence.Branch) bool {
	for _, b := range branches {
		if len(b.Events) > 0 {
			return true
		}
	}
	return false
}

// definition lowers a nested def or class statement: decorators, defaults
// and bases are evaluated, decorators applied bottom-up, and the name bound.
// The body does not run.
func (w *walker) definition(n *sitter.Node) []sequence.Event {
	def, decorators := definition(n)
	if def == nil {
		return nil
	}
	var events []sequence.Event
	values := make([]value, len(decorators))
	for i, d := range decorators {
		events, values[i] = w.append(events, firstNamedNode(d))
	}
	name := w.text(def.ChildByFieldName("name"))
	var v value
	if def.Kind() == "function_definition" {
		if params := def.ChildByFieldName("parameters"); params != nil {
			for i := uint(0); i < params.NamedChildCount(); i++ {
				if p := params.NamedChild(i); p.Kind() == "default_parameter" || p.Kind() == "typed_default_parameter" {
					events, _ = w.append(events, p.ChildByFieldName("value"))
				}
			}
		}
		f := w.a.defs[def.Id()]
		v = value{kind: vFunc, fn: f, proof: "nested function defined in this body"}
		if f == nil {
			v = value{kind: vUnknown}
		} else if why := w.a.functionBlocker(f); why != nil {
			v = withBlocker(v, *why)
		}
	} else {
		if supers := def.ChildByFieldName("superclasses"); supers != nil {
			for i := uint(0); i < supers.NamedChildCount(); i++ {
				arg := supers.NamedChild(i)
				if arg.Kind() == "keyword_argument" {
					arg = arg.ChildByFieldName("value")
				}
				events, _ = w.append(events, arg)
			}
		}
		c := w.a.classDefs[def.Id()]
		v = value{kind: vClass, class: c, exact: true, proof: "class defined in this body"}
		if c == nil {
			v = value{kind: vUnknown}
		} else if why := w.a.classDecorator(c); why != nil {
			v = withBlocker(v, *why)
		}
	}
	for i := len(decorators) - 1; i >= 0; i-- {
		label := "@" + labelText(w.text(firstNamedNode(decorators[i])))
		s := callSite{node: decorators[i], label: label, positional: 1}
		b := w.a.finish(s, w.valueCall(values[i], s))
		if !b.silent {
			events = append(events, w.callEvent(decorators[i], label, b))
		}
	}
	w.attrs = nil
	w.setLocal(name, v)
	return events
}

// append lowers n after events and returns its value.
func (w *walker) append(events []sequence.Event, n *sitter.Node) ([]sequence.Event, value) {
	evs, v := w.expr(n)
	return append(events, evs...), v
}

// ---- expressions ----

func (w *walker) expr(n *sitter.Node) ([]sequence.Event, value) {
	if n == nil || w.a.ctx.Err() != nil {
		return nil, value{kind: vUnknown}
	}
	if w.depth > maxSyntaxDepth {
		return nil, unknown(blockExpression, "expression nesting exceeds the analysis limit")
	}
	w.depth++
	defer func() { w.depth-- }()
	switch n.Kind() {
	case "comment", "integer", "float", "true", "false", "none", "ellipsis", "string_start", "string_content",
		"string_end", "escape_sequence", "type", "type_conversion", "keyword_separator", "positional_separator":
		return nil, value{kind: vUnknown}
	case "identifier", "keyword_identifier":
		return nil, w.name(w.text(n))
	case "parenthesized_expression":
		return w.expr(firstNamedNode(n))
	case "attribute":
		return w.attribute(n)
	case "call":
		return w.call(n, false)
	case "await":
		return w.await(n)
	case "assignment":
		return w.assign(n)
	case "augmented_assignment":
		return w.augmented(n), value{kind: vUnknown}
	case "named_expression":
		events, v := w.expr(n.ChildByFieldName("value"))
		w.setLocal(w.text(n.ChildByFieldName("name")), v)
		return events, v
	case "boolean_operator":
		events, _ := w.expr(n.ChildByFieldName("left"))
		pre := w.snapshot()
		right, _ := w.expr(n.ChildByFieldName("right"))
		// The right operand may not run: a walrus in it is not definite.
		w.join(pre)
		op := w.text(n.ChildByFieldName("operator"))
		return append(events, w.region(sequence.Opt, "short-circuit "+op+" right operand", n.ChildByFieldName("right"), right, nil, false)...), value{kind: vUnknown}
	case "conditional_expression":
		return w.conditional(n)
	case "lambda":
		// Defaults are evaluated where the lambda is created; the body runs
		// only when it is called.
		var events []sequence.Event
		if params := n.ChildByFieldName("parameters"); params != nil {
			for i := uint(0); i < params.NamedChildCount(); i++ {
				if p := params.NamedChild(i); p.Kind() == "default_parameter" || p.Kind() == "typed_default_parameter" {
					events, _ = w.append(events, p.ChildByFieldName("value"))
				}
			}
		}
		if f := w.a.lambdas[n.Id()]; f != nil {
			return events, value{kind: vFunc, fn: f, proof: "lambda created here"}
		}
		return events, value{kind: vUnknown}
	case "comparison_operator":
		return w.comparison(n), value{kind: vUnknown}
	case "list_comprehension", "set_comprehension", "dictionary_comprehension":
		return w.comprehension(n, true), value{kind: vUnknown}
	case "generator_expression":
		return w.comprehension(n, false), value{kind: vUnknown}
	case "yield":
		return w.yield(n), value{kind: vUnknown}
	case "binary_operator":
		return w.operator(n), value{kind: vUnknown}
	}
	var events []sequence.Event
	for i := uint(0); i < n.NamedChildCount(); i++ {
		evs, _ := w.expr(n.NamedChild(i))
		events = append(events, evs...)
	}
	return events, unknown(blockExpression, "value of "+strings.ReplaceAll(n.Kind(), "_", " "))
}

// comparison lowers a chained comparison a < b < c: the first two operands
// always run, each later one only when the comparison before it holds.
func (w *walker) comparison(n *sitter.Node) []sequence.Event {
	var operands []*sitter.Node
	for i := uint(0); i < n.NamedChildCount(); i++ {
		if child := n.NamedChild(i); child.Kind() != "comment" {
			operands = append(operands, child)
		}
	}
	var events []sequence.Event
	for i := 0; i < len(operands) && i < 2; i++ {
		events, _ = w.append(events, operands[i])
	}
	if len(operands) > 2 {
		events = append(events, w.chained(operands[2:])...)
	}
	return events
}

// chained lowers the remaining operands of a comparison chain, each in a
// region that runs only when the previous comparison holds.
func (w *walker) chained(operands []*sitter.Node) []sequence.Event {
	if len(operands) == 0 {
		return nil
	}
	pre := w.snapshot()
	events, _ := w.expr(operands[0])
	events = append(events, w.chained(operands[1:])...)
	// The operand may not run: a walrus in it is not definite.
	w.join(pre)
	return w.region(sequence.Opt, "chained comparison: only when the previous comparison holds", operands[0], events, nil, false)
}

func (w *walker) conditional(n *sitter.Node) ([]sequence.Event, value) {
	var parts []*sitter.Node
	for i := uint(0); i < n.NamedChildCount(); i++ {
		if child := n.NamedChild(i); child.Kind() != "comment" {
			parts = append(parts, child)
		}
	}
	if len(parts) != 3 {
		var events []sequence.Event
		for _, p := range parts {
			events, _ = w.append(events, p)
		}
		return events, value{kind: vUnknown}
	}
	events, _ := w.expr(parts[1])
	pre := w.snapshot()
	then, tv := w.expr(parts[0])
	thenEnv := w.snapshot()
	w.env = pre
	other, ov := w.expr(parts[2])
	w.merge(thenEnv, false, false)
	events = append(events, w.region(sequence.Alt, "conditional expression if "+labelText(w.text(parts[1])), n, then, other, true)...)
	if sameValue(tv, ov) {
		return events, tv
	}
	return events, value{kind: vUnknown}
}

// comprehension lowers an eager comprehension as a loop over its clauses.
// For a generator expression only the first iterable is evaluated where it
// is written; the elements are computed when the generator is iterated.
func (w *walker) comprehension(n *sitter.Node, eager bool) []sequence.Event {
	var clauses []*sitter.Node
	for i := uint(0); i < n.NamedChildCount(); i++ {
		if c := n.NamedChild(i); c.Kind() == "for_in_clause" || c.Kind() == "if_clause" {
			clauses = append(clauses, c)
		}
	}
	if len(clauses) == 0 || clauses[0].Kind() != "for_in_clause" {
		return nil
	}
	var events []sequence.Event
	var iterable value
	rights := fieldChildren(clauses[0], "right")
	for _, right := range rights {
		events, iterable = w.append(events, right)
	}
	events = append(events, w.protocol(clauses[0], iterable, "__iter__", false, false)...)
	if !eager {
		return append(events, w.event(sequence.Note, "generator expression: elements are evaluated only when the generator is iterated", n))
	}
	if sc := w.a.comprehends[n.Id()]; sc != nil {
		w.comps = append(w.comps, sc)
		defer func() { w.comps = w.comps[:len(w.comps)-1] }()
	}
	// A walrus in one iteration reaches the next, as in an explicit loop:
	// its names have no definite value anywhere in the repeated region.
	walrusNames(w.m, n, 0, func(name string) { delete(w.env, name) })
	pre := w.snapshot()
	inner := w.clauses(clauses[1:], n.ChildByFieldName("body"))
	// The elements may be evaluated any number of times, including none.
	w.join(pre)
	if len(inner) > 0 {
		w.attrs = nil
	}
	label := "comprehension for " + labelText(w.text(clauses[0].ChildByFieldName("left"))) + " in " + labelText(joinText(w, rights))
	return append(events, w.region(sequence.Loop, label, n, inner, nil, false)...)
}

func (w *walker) clauses(clauses []*sitter.Node, body *sitter.Node) []sequence.Event {
	if len(clauses) == 0 {
		events, _ := w.expr(body)
		return events
	}
	c := clauses[0]
	if c.Kind() == "if_clause" {
		events, _ := w.expr(firstNamedNode(c))
		rest := w.clauses(clauses[1:], body)
		return append(events, w.region(sequence.Opt, labelText(w.text(c)), c, rest, nil, false)...)
	}
	var events []sequence.Event
	rights := fieldChildren(c, "right")
	for _, right := range rights {
		events, _ = w.append(events, right)
	}
	rest := w.clauses(clauses[1:], body)
	label := "for " + labelText(w.text(c.ChildByFieldName("left"))) + " in " + labelText(joinText(w, rights))
	return append(events, w.region(sequence.Loop, label, c, rest, nil, false)...)
}

func (w *walker) yield(n *sitter.Node) []sequence.Event {
	var events []sequence.Event
	for i := uint(0); i < n.NamedChildCount(); i++ {
		events, _ = w.append(events, n.NamedChild(i))
	}
	label := "yield: suspends here; the code after it runs only if the consumer resumes the generator"
	if hasToken(n, "from") || strings.HasPrefix(strings.TrimSpace(strings.TrimPrefix(w.text(n), "yield")), "from") {
		label = "yield from: delegates to the sub-iterator; the code after it runs only if it is resumed to exhaustion"
	}
	w.attrs = nil
	return append(events, w.event(sequence.Note, label, n))
}

var binaryDunders = map[string][2]string{
	"+": {"__add__", "__radd__"}, "-": {"__sub__", "__rsub__"}, "*": {"__mul__", "__rmul__"}, "/": {"__truediv__", "__rtruediv__"},
	"//": {"__floordiv__", "__rfloordiv__"}, "%": {"__mod__", "__rmod__"}, "**": {"__pow__", "__rpow__"}, "@": {"__matmul__", "__rmatmul__"},
	"&": {"__and__", "__rand__"}, "|": {"__or__", "__ror__"}, "^": {"__xor__", "__rxor__"}, "<<": {"__lshift__", "__rlshift__"}, ">>": {"__rshift__", "__rrshift__"},
}

// operator lowers an implicit binary operator: when an operand's selected
// class defines the dunder, the call stays unresolved with the dunders as
// candidates, as reflected and subclass dispatch is not proved.
func (w *walker) operator(n *sitter.Node) []sequence.Event {
	events, left := w.expr(n.ChildByFieldName("left"))
	right := value{}
	events, right = w.append(events, n.ChildByFieldName("right"))
	op := w.text(n.ChildByFieldName("operator"))
	dunders, ok := binaryDunders[op]
	if !ok {
		return events
	}
	var cands []*pyFunc
	if left.kind == vInstance {
		if m, found, why := w.a.lookupMember(left.class, dunders[0]); why == nil && found && m.fn != nil {
			cands = append(cands, m.fn)
		}
	}
	if right.kind == vInstance {
		if m, found, why := w.a.lookupMember(right.class, dunders[1]); why == nil && found && m.fn != nil {
			cands = append(cands, m.fn)
		}
	}
	if len(cands) == 0 {
		return events
	}
	why := blocker{blockOperator, "operator " + op + " may dispatch to the reflected " + dunders[1] + " or a subclass method"}
	label := "operator " + op
	w.attrs = nil
	return append(events, w.callEvent(n, label, callBinding{kind: sequence.Call, dispatch: dispatchUnresolved, cands: cands, evidence: why.evidence()}))
}

func (w *walker) await(n *sitter.Node) ([]sequence.Event, value) {
	inner := firstNamedNode(n)
	for inner != nil && inner.Kind() == "parenthesized_expression" {
		inner = firstNamedNode(inner)
	}
	if inner != nil && inner.Kind() == "call" {
		return w.call(inner, true)
	}
	events, _ := w.expr(inner)
	e := w.event(sequence.Note, "await "+labelText(w.text(inner))+": may suspend until the awaitable completes", n)
	e.Await = true
	w.attrs = nil
	return append(events, e), value{kind: vUnknown}
}

// ---- assignment ----

func (w *walker) assign(n *sitter.Node) ([]sequence.Event, value) {
	left, right, typ := n.ChildByFieldName("left"), n.ChildByFieldName("right"), n.ChildByFieldName("type")
	if right == nil {
		return nil, value{kind: vUnknown}
	}
	events, v := w.expr(right)
	if typ != nil {
		// Python does not enforce a local annotation: a proved value stays
		// the fact, a contradicting one proves nothing, and only an unknown
		// value takes the annotation's contract.
		declared := w.a.annotationValue(w.annotationScope(), typ, 0)
		switch {
		case v.kind == vUnknown:
			v = declared
		case v.kind == vInstance && declared.kind == vInstance && !w.a.isSubclass(v.class, declared.class):
			v = unknown(blockCapture, "the assigned "+v.class.local+" contradicts the annotation "+labelText(w.text(typ)))
		}
	}
	return append(events, w.store(left, v, true)...), v
}

func (w *walker) annotationScope() *pyScope {
	return w.f.scope
}

func (a *seqAnalysis) isSubclass(c, base *pyClass) bool {
	list, why := a.mro(c)
	if why != nil {
		return c == base
	}
	for _, k := range list {
		if k == base {
			return true
		}
	}
	return false
}

// store assigns v to a target; a property setter is a call.
func (w *walker) store(target *sitter.Node, v value, assigned bool) []sequence.Event {
	if target == nil {
		return nil
	}
	switch target.Kind() {
	case "identifier", "keyword_identifier":
		w.setLocal(w.text(target), v)
		return nil
	case "attribute":
		object := target.ChildByFieldName("object")
		events, recv := w.expr(object)
		return append(events, w.attrStore(target, object, w.attrName(target), recv, v, assigned)...)
	case "subscript":
		events, _ := w.expr(target.ChildByFieldName("value"))
		events, _ = w.append(events, target.ChildByFieldName("subscript"))
		return events
	}
	var events []sequence.Event
	for i := uint(0); i < target.NamedChildCount(); i++ {
		events = append(events, w.store(target.NamedChild(i), value{kind: vUnknown}, false)...)
	}
	return events
}

// attrStore assigns v to attribute attr of an already evaluated receiver: a
// property write is a gated setter call, which a __setattr__ hook may
// intercept.
func (w *walker) attrStore(target, object *sitter.Node, attr string, recv value, v value, assigned bool) []sequence.Event {
	if recv.kind == vInstance {
		if m, found, why := w.a.lookupMember(recv.class, attr); why == nil && found && m.kind == memProperty {
			if m.set == nil {
				return nil
			}
			label := recv.class.local + "." + attr + ".set"
			s := callSite{node: target, label: label, positional: 1}
			b := w.onInstance(recv, object, attr, m, m.set)
			if why := w.a.hookBlocker(recv.class, "__setattr__", "intercepts attribute assignment"); why != nil && b.dispatch == dispatchDirect {
				b.blockers = append(b.blockers, *why)
			}
			b = w.a.finish(s, b)
			w.attrs = nil
			return []sequence.Event{w.callEvent(target, label, b)}
		}
	}
	// A fact needs a proved receiver class: on a nominal self a subclass may
	// define attr as a descriptor that intercepts the write or the read. A
	// class-level binding of attr in the MRO may be such a descriptor too.
	if object.Kind() == "identifier" && w.text(object) == w.self && w.self != "" && recv.kind == vInstance && recv.exact && assigned && w.stableAttrs(recv.class) {
		if _, found, why := w.a.lookupMember(recv.class, attr); why != nil || found {
			w.attrs = nil
			return nil
		}
		if w.attrs == nil {
			w.attrs = map[string]value{}
		}
		w.attrs[attr] = v
		return nil
	}
	w.attrs = nil
	return nil
}

// augmented lowers `target op= value` in Python order: the target's
// receiver (or container and key) once, the read of the target, the value,
// then the write through the same receiver.
func (w *walker) augmented(n *sitter.Node) []sequence.Event {
	left, right := n.ChildByFieldName("left"), n.ChildByFieldName("right")
	if left == nil {
		events, _ := w.expr(right)
		return events
	}
	switch left.Kind() {
	case "attribute":
		object := left.ChildByFieldName("object")
		attr := w.attrName(left)
		events, recv := w.expr(object)
		read, _ := w.attrRead(left, object, attr, recv)
		events = append(events, read...)
		events, _ = w.append(events, right)
		return append(events, w.attrStore(left, object, attr, recv, value{kind: vUnknown}, false)...)
	case "subscript":
		events, _ := w.expr(left.ChildByFieldName("value"))
		events, _ = w.append(events, left.ChildByFieldName("subscript"))
		events, _ = w.append(events, right)
		return events
	}
	events, _ := w.expr(left)
	events, _ = w.append(events, right)
	return append(events, w.store(left, value{kind: vUnknown}, false)...)
}

// stableAttrs reports a class whose attribute assignments and lookups no
// hook intercepts and whose instances no visible __class__ assignment
// retypes. Other writes run only inside calls, which end the facts.
func (w *walker) stableAttrs(c *pyClass) bool {
	return w.a.hookBlocker(c, "__setattr__", "") == nil && w.a.hookBlocker(c, "__getattribute__", "") == nil && w.a.retyped(c) == nil
}

// retyped is the visible __class__ assignment that may retype an instance
// of c, including through an alias.
func (a *seqAnalysis) retyped(c *pyClass) []blocker {
	why := a.patched("__class__", c)
	if why == nil {
		return nil
	}
	why.detail += "; it may change the class of the receiver"
	return []blocker{*why}
}

// ---- attributes and calls ----

// attrName is the attribute key of an attribute node as Python stores it:
// a private name is mangled with the lexical class of the code.
func (w *walker) attrName(n *sitter.Node) string {
	return mangle(w.lexicalClass(), w.text(n.ChildByFieldName("attribute")))
}

// private reports an attribute key that name mangling produced in the
// lexical class of the code.
func (w *walker) private(key string) bool {
	lex := w.lexicalClass()
	if lex == nil {
		return false
	}
	stripped := strings.TrimLeft(lex.name, "_")
	return stripped != "" && strings.HasPrefix(key, "_"+stripped+"__") && !strings.HasSuffix(key, "__")
}

func (w *walker) attribute(n *sitter.Node) ([]sequence.Event, value) {
	object := n.ChildByFieldName("object")
	events, recv := w.expr(object)
	evs, v := w.attrRead(n, object, w.attrName(n), recv)
	return append(events, evs...), v
}

// attrRead reads attribute attr of an already evaluated receiver recv: a
// property read is a gated getter call.
func (w *walker) attrRead(n, object *sitter.Node, attr string, recv value) ([]sequence.Event, value) {
	switch recv.kind {
	case vModule, vExternal:
		return nil, w.a.attrOf(w.m, recv, attr, false, 0)
	case vClass:
		m, found, why := w.a.lookupMember(recv.class, attr)
		if why == nil && found && m.kind == memClass {
			return nil, w.a.attrOf(w.m, recv, attr, false, 0)
		}
		return nil, unknown(blockExpression, "attribute "+attr+" of class "+recv.class.local)
	case vInstance:
		if object.Kind() == "identifier" && w.text(object) == w.self && w.self != "" {
			if v, ok := w.attrs[attr]; ok {
				return nil, v
			}
		}
		m, found, why := w.a.lookupMember(recv.class, attr)
		if why == nil && found && m.kind == memProperty && m.get != nil {
			label := recv.class.local + "." + attr + ".get"
			s := callSite{node: n, label: label}
			b := w.a.finish(s, w.onInstance(recv, object, attr, m, m.get))
			w.attrs = nil
			return []sequence.Event{w.callEvent(n, label, b)}, b.result
		}
		if why == nil && !found {
			if ann, ok := w.a.attrAnnotation(recv.class, attr); ok {
				return nil, w.a.annotationValue(ann.scope, ann.node, 0)
			}
		}
		return nil, unknown(blockCapture, "attribute "+attr+" of "+recv.class.local+" has no proved value")
	}
	if recv.kind == vUnknown && recv.why != nil {
		// The receiver's own reason explains why its attribute is unknown.
		return nil, unknownValue(*recv.why)
	}
	return nil, unknown(blockExpression, "attribute "+attr+" of "+labelText(w.text(object)))
}

// isProperty reports a property found on an instance receiver.
func (w *walker) isProperty(recv value, attr string) bool {
	if recv.kind != vInstance {
		return false
	}
	m, found, why := w.a.lookupMember(recv.class, attr)
	return why == nil && found && m.kind == memProperty
}

// attrAnnotation finds the annotation of an instance attribute in the MRO.
func (a *seqAnalysis) attrAnnotation(c *pyClass, attr string) (annotated, bool) {
	list, why := a.mro(c)
	if why != nil {
		list = []*pyClass{c}
	}
	for _, k := range list {
		if ann, ok := k.attrAnnotations[attr]; ok {
			return ann, true
		}
	}
	// self.x = param is the contract of .x only when it is the only write.
	if len(a.patches[attr]) == 1 {
		for _, k := range list {
			if ann, ok := k.paramAttrs[attr]; ok {
				return ann, true
			}
		}
	}
	return annotated{}, false
}

// call lowers a call: callee (with its receiver and any property access),
// then arguments in order, then the gated call itself.
func (w *walker) call(n *sitter.Node, awaited bool) ([]sequence.Event, value) {
	callee := n.ChildByFieldName("function")
	label := labelText(w.text(callee))
	var events []sequence.Event
	var resolve func(callSite) callBinding
	if callee != nil && callee.Kind() == "attribute" {
		object := callee.ChildByFieldName("object")
		name := w.attrName(callee)
		evs, recv := w.expr(object)
		events = evs
		if w.isProperty(recv, name) {
			// Calling a property's value runs its getter while the callee
			// is evaluated, before the arguments; the returned value is
			// called afterwards.
			evs, v := w.attrRead(callee, object, name, recv)
			events = append(events, evs...)
			resolve = func(s callSite) callBinding { return w.valueCall(v, s) }
		} else {
			resolve = func(s callSite) callBinding { return w.memberCall(recv, object, name, s) }
		}
	} else {
		evs, v := w.expr(callee)
		events = evs
		resolve = func(s callSite) callBinding { return w.valueCall(v, s) }
	}
	s := callSite{node: n, label: label, awaited: awaited}
	events = append(events, w.arguments(n, &s)...)
	b := w.a.finish(s, resolve(s))
	if b.silent {
		return events, b.result
	}
	w.attrs = nil
	return append(events, w.callEvent(n, label, b)), b.result
}

func (w *walker) arguments(n *sitter.Node, s *callSite) []sequence.Event {
	args := n.ChildByFieldName("arguments")
	if args == nil {
		return nil
	}
	if args.Kind() == "generator_expression" {
		s.positional = 1
		events, _ := w.expr(args)
		return events
	}
	var events []sequence.Event
	for i := uint(0); i < args.NamedChildCount(); i++ {
		arg := args.NamedChild(i)
		switch arg.Kind() {
		case "comment":
			continue
		case "keyword_argument":
			s.keywords = append(s.keywords, w.text(arg.ChildByFieldName("name")))
			events, _ = w.append(events, arg.ChildByFieldName("value"))
		case "list_splat", "dictionary_splat", "parenthesized_list_splat":
			s.star = true
			events, _ = w.append(events, firstNamedNode(arg))
		default:
			s.positional++
			events, _ = w.append(events, arg)
		}
	}
	return events
}

// lexicalClass is the class whose body holds the method that encloses the
// lowered code, which name mangling and super() use.
func (w *walker) lexicalClass() *pyClass {
	for f := w.f; f != nil; f = f.parent {
		if f.owner != nil {
			return f.owner
		}
	}
	return nil
}

func (w *walker) memberCall(recv value, object *sitter.Node, name string, s callSite) callBinding {
	switch recv.kind {
	case vModule, vExternal:
		return w.valueCall(w.a.attrOf(w.m, recv, name, false, 0), s)
	case vSuper:
		return w.onSuper(recv, name)
	case vClass:
		m, found, why := w.a.lookupMember(recv.class, name)
		switch {
		case why != nil:
			return unresolved(*why, w.a.ownMembers(recv.class, name)...)
		case !found:
			return unresolved(blocker{blockMissingMember, "class " + recv.class.local + " has no selected member " + name})
		}
		return w.onClass(recv, name, m, s)
	case vInstance:
		m, found, why := w.a.lookupMember(recv.class, name)
		switch {
		case why != nil:
			return unresolved(*why, w.a.ownMembers(recv.class, name)...)
		case !found:
			if why := w.a.hookBlocker(recv.class, "__getattr__", "may supply "+name); why != nil {
				return unresolved(*why)
			}
			return unresolved(blocker{blockMissingMember, recv.class.local + " has no selected member " + name + "; it may be an instance attribute or come from outside the selected sources"})
		}
		switch m.kind {
		case memMethod, memStatic, memClassMethod:
			return w.onInstance(recv, object, name, m, m.fn)
		case memClass:
			blockers := append(append(append([]blocker(nil), recv.blockers...), m.blockers...), w.a.lookupBlockers(recv.class, name, false)...)
			if !recv.exact {
				blockers = append(blockers, blocker{blockNominal, "receiver " + labelText(w.text(object)) + " is " + recv.class.local + " or a subclass, which may rebind " + name})
			}
			return w.valueCall(value{kind: vClass, class: m.class, exact: true, blockers: blockers}, s)
		case memProperty:
			return unresolved(blocker{blockNotCallable, "calling the value of property " + m.owner.local + "." + name}, m.get)
		}
		return unresolved(blocker{blockNotCallable, m.owner.local + "." + name + " is a class attribute, not a function definition"}, m.cands...)
	case vFunc:
		return unresolved(blocker{blockNotCallable, "attribute " + name + " of function " + recv.fn.local})
	case vBuiltin:
		return external(recv.name+"."+name, s)
	}
	if recv.why != nil {
		return unresolved(*recv.why, recv.cands...)
	}
	return unresolved(blocker{blockExpression, "receiver of " + name + " has no proved type"})
}

// ownMembers are the same-named definitions of c's own body, shown as
// candidates when the MRO is not proved.
func (a *seqAnalysis) ownMembers(c *pyClass, name string) []*pyFunc {
	var out []*pyFunc
	for _, b := range c.scope.names[name] {
		if b.fn != nil {
			out = append(out, b.fn)
		}
	}
	return out
}

func unresolved(why blocker, cands ...*pyFunc) callBinding {
	return callBinding{kind: sequence.Call, dispatch: dispatchUnresolved, cands: cands, evidence: why.evidence(), result: unknownValue(why)}
}

// onInstance binds a method or property accessor found on an instance: an
// exact receiver, a typing.final method or class, or a name-mangled private
// member proves the body; a nominal receiver gives candidates.
func (w *walker) onInstance(recv value, object *sitter.Node, name string, m member, fn *pyFunc) callBinding {
	c := recv.class
	b := callBinding{kind: sequence.Call, dispatch: dispatchDirect, target: fn, blockers: append(append([]blocker(nil), recv.blockers...), m.blockers...)}
	if m.kind == memMethod || m.kind == memClassMethod || m.kind == memProperty {
		b.implicit = 1
	}
	if fn != nil && fn.kind == "set" {
		b.implicit = 1
	}
	b.blockers = append(b.blockers, w.a.lookupBlockers(c, name, m.kind == memProperty)...)
	b.blockers = append(b.blockers, m.accessorWhy[fn]...)
	b.blockers = append(b.blockers, w.a.retyped(c)...)
	mangled := w.private(name)
	switch {
	case mangled && w.lexicalClass() != m.owner:
		b.blockers = append(b.blockers, blocker{blockMangled, "private name " + name + " is mangled with the class of the calling code, not " + m.owner.local})
	case mangled:
		if why := w.a.mangledOverride(c, m.owner, name); why != nil {
			b.blockers = append(b.blockers, *why)
		}
	}
	if m.abstract {
		b.blockers = append(b.blockers, blocker{blockAbstract, fn.local + " is abstract"})
	}
	switch {
	case recv.exact:
		b.evidence = "exact receiver " + c.local + recv.proof + "; MRO lookup finds " + fn.local
	case w.a.finalMethod(m, name):
		b.evidence = "typing.final method " + fn.local + " cannot be overridden"
	case mangled:
		b.evidence = "name-mangled private member " + fn.local + " of the calling class"
	default:
		dispatch := dispatchVirtual
		if m.abstract || m.owner.protocol {
			dispatch = dispatchInterface
		}
		why := blocker{blockNominal, "receiver " + labelText(w.text(object)) + " is " + c.local + " or a subclass, which may override " + name}
		if object == nil {
			why.detail = c.local + " or a subclass may override " + name
		}
		return callBinding{kind: sequence.Call, dispatch: dispatch, cands: w.a.overrides(c, name, fn), evidence: why.evidence(), blockers: nil}
	}
	return b
}

// mangledOverride is the reason a selected subclass of c may reach another
// body under the mangled key than owner's: its effective MRO lookup of the
// key, which a differently named class can satisfy by spelling the mangled
// name, or an unproved MRO.
func (a *seqAnalysis) mangledOverride(c, owner *pyClass, key string) *blocker {
	descendants := a.descendantsOf(c)
	if len(descendants) >= descendantsPerClass {
		return &blocker{blockMangled, c.local + " has too many selected subclasses to check the mangled name " + key}
	}
	for _, d := range descendants {
		dm, found, why := a.lookupMember(d, key)
		switch {
		case why != nil:
			return &blocker{blockMangled, "the MRO of subclass " + d.local + " is not proved: " + why.detail}
		case found && dm.owner != owner:
			return &blocker{blockMangled, "subclass " + d.local + " reaches the mangled name " + key + " in " + dm.owner.local}
		}
	}
	return nil
}

// lookupBlockers are the hooks and visible writes that may change what an
// attribute lookup on an instance of c reaches. An instance attribute write
// cannot shadow a data descriptor (property), so for one only writes that
// are not proved to target an instance count.
func (a *seqAnalysis) lookupBlockers(c *pyClass, name string, descriptor bool) []blocker {
	var out []blocker
	if why := a.hookBlocker(c, "__getattribute__", "intercepts attribute lookup"); why != nil {
		out = append(out, *why)
	}
	recv := c
	if descriptor {
		recv = nil
	}
	if why := a.patched(name, recv); why != nil {
		out = append(out, *why)
	}
	return out
}

// onClass binds a member reached through a class object: an exact class
// qualifier proves it, cls gives candidates.
func (w *walker) onClass(recv value, name string, m member, s callSite) callBinding {
	c := recv.class
	if m.kind == memClass {
		blockers := append(append(append([]blocker(nil), recv.blockers...), m.blockers...), w.a.classAttrBlockers(c, name)...)
		return w.valueCall(value{kind: vClass, class: m.class, exact: recv.exact, blockers: blockers}, s)
	}
	if m.fn == nil || m.kind == memProperty {
		return unresolved(blocker{blockNotCallable, m.owner.local + "." + name + " is not a function definition"}, m.cands...)
	}
	b := callBinding{kind: sequence.Call, dispatch: dispatchDirect, target: m.fn, blockers: append(append([]blocker(nil), recv.blockers...), m.blockers...)}
	if m.kind == memClassMethod {
		b.implicit = 1
	}
	b.blockers = append(b.blockers, w.a.classAttrBlockers(c, name)...)
	if m.abstract && m.kind != memMethod {
		b.blockers = append(b.blockers, blocker{blockAbstract, m.fn.local + " is abstract"})
	}
	switch {
	case recv.exact:
		b.evidence = "class " + c.local + " named directly; MRO lookup finds " + m.fn.local
	case w.a.finalMethod(m, name):
		b.evidence = "typing.final method " + m.fn.local
	default:
		why := blocker{blockNominal, "cls may be a subclass of " + c.local + " that overrides " + name}
		return callBinding{kind: sequence.Call, dispatch: dispatchVirtual, cands: w.a.overrides(c, name, m.fn), evidence: why.evidence()}
	}
	return b
}

// onSuper binds super().name from the lexical owner L: the next class after L
// in the receiver's C3 MRO. Only a typing.final L proves the receiver's
// class; otherwise a subclass may insert classes after L. From a classmethod
// the receiver is the class, so an instance method is a plain function.
func (w *walker) onSuper(recv value, name string) callBinding {
	l := recv.class
	m, found, why := w.a.lookupFrom(l, name, 1)
	switch {
	case why != nil:
		return unresolved(*why)
	case !found && name == "__init__":
		return callBinding{kind: sequence.Call, dispatch: dispatchExternal, evidence: "super().__init__ after " + l.local + " reaches object.__init__, which has no selected body"}
	case !found:
		return unresolved(blocker{blockMissingMember, "no class after " + l.local + " in its MRO defines " + name})
	case m.fn == nil || m.kind == memProperty:
		return unresolved(blocker{blockNotCallable, m.owner.local + "." + name + " is not a function definition"}, m.cands...)
	}
	b := callBinding{kind: sequence.Call, dispatch: dispatchDirect, target: m.fn, blockers: append([]blocker(nil), m.blockers...)}
	switch {
	case m.kind == memClassMethod, m.kind == memMethod && recv.name != "cls":
		b.implicit = 1
	}
	b.blockers = append(b.blockers, w.a.lookupBlockers(l, name, false)...)
	b.blockers = append(b.blockers, w.a.retyped(l)...)
	if !recv.exact {
		b.blockers = append(b.blockers, blocker{blockSuper, "self may be a subclass of " + l.local + " whose MRO places another class before " + m.owner.local})
	}
	b.evidence = "super() in typing.final class " + l.local + ": the next class defining " + name + " in its C3 MRO is " + m.owner.local
	return b
}

// valueCall binds a call of a value: a function, a class (construction), a
// callable instance (__call__), an external or builtin name.
func (w *walker) valueCall(v value, s callSite) callBinding {
	switch v.kind {
	case vFunc:
		b := callBinding{kind: sequence.Call, dispatch: dispatchDirect, target: v.fn, blockers: append([]blocker(nil), v.blockers...), evidence: v.proof}
		if v.fn.kind != "lambda" {
			if why := w.a.functionBlocker(v.fn); why != nil && v.fn.owner == nil {
				b.blockers = append(b.blockers, *why)
			}
		}
		return b
	case vClass:
		return w.construction(v, s)
	case vInstance:
		m, found, why := w.a.lookupMember(v.class, "__call__")
		switch {
		case why != nil:
			return unresolved(*why)
		case !found || m.fn == nil:
			return unresolved(blocker{blockMissingMember, v.class.local + " has no selected __call__"})
		}
		return w.onInstance(v, nil, "__call__", m, m.fn)
	case vExternal:
		return external(v.name, s)
	case vBuiltin:
		return w.builtin(v.name, s)
	}
	if v.why != nil {
		return unresolved(*v.why, v.cands...)
	}
	return unresolved(blocker{blockExpression, "callee " + s.label + " has no proved value"}, v.cands...)
}

// construction proves C(...): an exact class object, ordinary metaclass and
// allocation, then the __init__ of its MRO. The instance is exact only when
// nothing blocks the proof.
func (w *walker) construction(v value, s callSite) callBinding {
	c := v.class
	if !v.exact {
		why := blocker{blockNominal, "cls may be a subclass of " + c.local + " with another __init__"}
		var init *pyFunc
		if m, found, _ := w.a.lookupMember(c, "__init__"); found {
			init = m.fn
		}
		return callBinding{kind: sequence.Call, dispatch: dispatchVirtual, cands: w.a.overrides(c, "__init__", init), evidence: why.evidence()}
	}
	init, note, blockers := w.a.construct(c)
	b := callBinding{kind: sequence.Call, blockers: append(append([]blocker(nil), v.blockers...), blockers...),
		result: value{kind: vInstance, class: c, exact: true, proof: " (constructed here)"}}
	if init != nil {
		b.dispatch, b.target, b.implicit = dispatchDirect, init, 1
		b.evidence = "construction of " + c.local + ": ordinary metaclass and allocation; MRO lookup finds " + init.local
		return b
	}
	if s.positional > 0 || len(s.keywords) > 0 || s.star {
		if !strings.HasPrefix(note, "the dataclass") {
			b.blockers = append(b.blockers, blocker{blockArguments, "object.__init__ of " + c.local + " takes no arguments"})
		}
	}
	b.dispatch, b.evidence = dispatchExternal, "construction of "+c.local+": "+note
	return b
}

// external binds a name from outside the selected sources; the asyncio
// helpers are recognized only through canonical imports.
func external(name string, s callSite) callBinding {
	b := callBinding{kind: sequence.Call, dispatch: dispatchExternal, evidence: name + " is outside the selected sources", result: value{kind: vUnknown}}
	switch name {
	case "asyncio.create_task", "asyncio.ensure_future":
		b.kind = sequence.Async
		b.evidence = name + " schedules the coroutine as a task; it starts at a later suspension point and is joined only where awaited"
	case "asyncio.gather":
		b.kind = sequence.Async
		b.evidence = "asyncio.gather schedules the awaitables; it waits for all of them only when awaited; completion order is not inferred"
	case "importlib.import_module":
		b.dispatch, b.evidence = dispatchImport, "dynamic import is not expanded"
	}
	return b
}

// builtin binds a builtin call; super() yields the lexical owner.
func (w *walker) builtin(name string, s callSite) callBinding {
	switch name {
	case "super":
		// Zero-argument super() binds the first parameter: the instance of a
		// method or the class of a classmethod, while it is not rebound.
		owner := w.f.owner
		if owner == nil || s.positional > 0 || len(s.keywords) > 0 || s.star || w.self == "" && w.cls == "" {
			return unresolved(blocker{blockExpression, "super() outside a method, with explicit arguments, or without its first parameter is not proved"})
		}
		recv := value{kind: vSuper, class: owner, exact: w.a.isFinal(owner)}
		if w.self == "" {
			recv.name = "cls"
		}
		return callBinding{silent: true, result: recv}
	case "getattr", "setattr", "delattr", "hasattr", "eval", "exec", "vars", "globals", "locals", "__import__", "compile":
		dispatch := dispatchDynamic
		if name == "__import__" {
			dispatch = dispatchImport
		}
		return callBinding{kind: sequence.Call, dispatch: dispatch, evidence: name + " is not expanded: its target is computed at run time", result: value{kind: vUnknown}}
	}
	return callBinding{kind: sequence.Call, dispatch: dispatchExternal, evidence: "builtin " + name, result: value{kind: vUnknown}}
}
