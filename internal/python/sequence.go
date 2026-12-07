package python

import (
	"cmp"
	"context"
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"

	"github.com/Mino829/umlgen/internal/language/langspec"
	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/scanner"
	"github.com/Mino829/umlgen/internal/sequence"
)

// SequenceBackend names the Python sequence analysis in diagrams and
// diagnostics.
const SequenceBackend = "tree-sitter-python"

// AnalyzeSequence lowers the selected Python sources to a static sequence
// program. It reads only the supplied bytes (and the existence of package and
// project markers, for module names, as class diagrams do): it never imports
// or runs the code, never invokes Python, mypy or pyright and never downloads
// anything. A call is bound to a selected body only when the precision gate
// (sequence_gate.go) proves that exactly one body is reached; every other call
// stays unresolved, with the known alternatives as candidates and the reason
// as evidence. Cancellation is checked per file, class and statement.
func AnalyzeSequence(ctx context.Context, sources []sequence.Source) (sequence.Program, error) {
	a := &seqAnalysis{
		ctx:         ctx,
		program:     sequence.Program{Language: langspec.Python.Name, Backend: SequenceBackend},
		modules:     map[string][]*pyModule{},
		packages:    map[string]bool{},
		lambdas:     map[uintptr]*pyFunc{},
		comprehends: map[uintptr]*pyScope{},
		ids:         map[string]int{},
		defs:        map[uintptr]*pyFunc{},
		classDefs:   map[uintptr]*pyClass{},
		patches:     map[string][]*patchSite{},
		boundaries:  map[string]string{},
		descendants: map[*pyClass][]*pyClass{},
		classifying: map[uintptr]bool{},
	}
	defer a.close()
	for _, source := range sources {
		if err := ctx.Err(); err != nil {
			return sequence.Program{}, err
		}
		a.addFile(source)
	}
	for _, m := range a.files {
		if err := ctx.Err(); err != nil {
			return sequence.Program{}, err
		}
		a.visitBlock(m, m.node, indexCtx{sc: m.scope})
	}
	a.resolveMutators()
	for _, c := range a.classes {
		if err := ctx.Err(); err != nil {
			return sequence.Program{}, err
		}
		a.resolveBases(c)
	}
	for _, c := range a.classes {
		for _, base := range c.direct {
			base.subs = append(base.subs, c)
		}
	}
	for _, f := range a.funcs {
		a.identify(f)
	}
	for _, f := range a.funcs {
		if err := ctx.Err(); err != nil {
			return sequence.Program{}, err
		}
		a.lower(f)
	}
	if err := ctx.Err(); err != nil {
		return sequence.Program{}, err
	}
	return a.program, nil
}

type seqAnalysis struct {
	ctx     context.Context
	program sequence.Program
	trees   []*sitter.Tree
	files   []*pyModule
	// modules holds the modules of one import root by root and dotted name;
	// duplicates stay separate records.
	modules map[string][]*pyModule
	// packages holds, by root and dotted name, every proper prefix of a
	// selected module name: the packages, regular or namespace, that hold
	// selected modules.
	packages map[string]bool
	classes  []*pyClass
	funcs    []*pyFunc
	lambdas  map[uintptr]*pyFunc
	// comprehends are the scopes of comprehensions and generator expressions.
	comprehends map[uintptr]*pyScope
	ids         map[string]int
	defs        map[uintptr]*pyFunc
	classDefs   map[uintptr]*pyClass
	// patches holds the visible contradictions of the static assumptions
	// (see sequence_gate.go) by attribute name: attribute assignments and
	// deletions, setattr and delattr with a literal name. anyPatches are
	// setattr and delattr calls with a computed name and __dict__
	// mutations, which may rebind any attribute.
	patches    map[string][]*patchSite
	anyPatches []*patchSite
	// mutators are the calls that may be setattr or delattr, resolved
	// through their module's own imports once indexing is done.
	mutators    []mutatorCall
	boundaries  map[string]string
	descendants map[*pyClass][]*pyClass
	// classifying holds the definitions (by first decorator) whose
	// decorators are being resolved, the cycle guard of decorator and name
	// resolution.
	classifying map[uintptr]bool
	// steps counts syntax steps between cancellation checks; cancelled
	// stops indexing and hierarchy work once the context ended.
	steps     uint
	cancelled bool
}

// stopped checks cancellation every 256 syntax or hierarchy steps.
func (a *seqAnalysis) stopped() bool {
	if a.cancelled {
		return true
	}
	a.steps++
	if a.steps&255 == 0 && a.ctx.Err() != nil {
		a.cancelled = true
	}
	return a.cancelled
}

// patchSite is one write in the selected sources that may rebind an
// attribute at run time: `x.name = ...`, `del x.name`, setattr, delattr or a
// __dict__ mutation.
type patchSite struct {
	what, at string
	// fn is the function holding the write and self marks a written object
	// spelled as fn's first parameter; object is the written object of an
	// attribute target, read in scope.
	fn     *pyFunc
	self   bool
	object *sitter.Node
	scope  *pyScope
	// instance caches instanceClass, the class of a proved instance: 0
	// unknown, 1 in progress or not proved, 2 proved.
	instance uint8
	class    *pyClass
	// target caches classTarget for a computed-name write.
	target uint8
}

// mutatorCall is a call whose callee may name setattr or delattr; self marks
// a first argument spelled as the first parameter of the method fn.
type mutatorCall struct {
	m    *pyModule
	call *sitter.Node
	fn   *pyFunc
	self bool
	sc   *pyScope
}

func siteOf(m *pyModule, n *sitter.Node) string {
	return filepath.Base(m.path) + ":" + strconv.Itoa(int(n.StartPosition().Row)+1)
}

// pyModule is one selected source file.
type pyModule struct {
	path, root, name string
	isPackage, stub  bool
	src              []byte
	node             *sitter.Node
	scope            *pyScope
	// wildcard is the module of a star import; dynamic a reason the module
	// namespace may change at run time (globals()).
	wildcard, dynamic string
	// imported holds the dotted names of `import a.b` statements.
	imported map[string]bool
	// mutatorNames are the names this module's imports bind to the builtins
	// setattr and delattr; builtinsNames those bound to module builtins.
	mutatorNames, builtinsNames map[string]bool
}

func (m *pyModule) text(n *sitter.Node) string {
	if n == nil {
		return ""
	}
	return n.Utf8Text(m.src)
}

type scopeKind uint8

const (
	scopeModule scopeKind = iota
	scopeClass
	scopeFunction
	scopeComprehension
)

// pyScope records every binding site of one namespace.
type pyScope struct {
	kind   scopeKind
	mod    *pyModule
	parent *pyScope
	fn     *pyFunc
	class  *pyClass
	names  map[string][]*pyBinding
	// globals and nonlocals are the names declared global or nonlocal;
	// rebound are the names a nested function rebinds through nonlocal.
	globals, nonlocals, rebound map[string]bool
}

func newScope(kind scopeKind, m *pyModule, parent *pyScope) *pyScope {
	return &pyScope{kind: kind, mod: m, parent: parent, names: map[string][]*pyBinding{}, globals: map[string]bool{}, nonlocals: map[string]bool{}, rebound: map[string]bool{}}
}

type bindKind uint8

const (
	bindDef bindKind = iota
	bindClass
	bindImport
	bindFrom
	bindAssign
	bindParam
	bindTypeAlias
	bindOther
)

// pyBinding is one binding site of a name.
type pyBinding struct {
	kind bindKind
	// conditional marks a site in a branch, loop, try or match.
	conditional bool
	// guard is the condition of an enclosing `if TYPE_CHECKING:` and
	// guardScope the scope it is read in; the site binds for annotations
	// only when the guard is proved to be typing.TYPE_CHECKING.
	guard      *sitter.Node
	guardScope *pyScope
	node       *sitter.Node
	fn         *pyFunc
	class      *pyClass
	// module is the imported module as written (relative imports keep their
	// dots); name the imported name of a from-import.
	module, name string
	// value is the right-hand side of a single-name assignment or the value
	// of a type alias statement.
	value *sitter.Node
}

// pyFunc is a function, method, property accessor, nested function or lambda.
type pyFunc struct {
	m          *pyModule
	node, body *sitter.Node
	decorators []*sitter.Node
	name       string
	// local is the path inside the module ("Checkout.place_order",
	// "Checkout.place_order/stamp", "Order.total.get").
	local, qualified, selector, id, participant string
	// kind is function, method, nested, lambda, get, set or del.
	kind   string
	owner  *pyClass
	parent *pyFunc
	scope  *pyScope
	params []pyParam
	// returns is the return annotation.
	returns          *sitter.Node
	async, generator bool
}

type paramKind uint8

const (
	paramPositionalOnly paramKind = iota
	paramNormal
	paramStar
	paramKeywordOnly
	paramDoubleStar
)

type pyParam struct {
	name       string
	kind       paramKind
	hasDefault bool
	annotation *sitter.Node
}

// pyClass is one class statement.
type pyClass struct {
	m                         *pyModule
	node                      *sitter.Node
	decorators                []*sitter.Node
	name, local, qualified    string
	scope                     *pyScope
	bases, keywords           []*sitter.Node
	direct, subs              []*pyClass
	baseWhy                   *blocker
	protocol, abc, metaclass  bool
	metaclassText             string
	mroState, basesState      uint8
	mroList                   []*pyClass
	mroWhy                    *blocker
	attrAnnotations           map[string]annotated
	paramAttrs                map[string]annotated
	finalState, finalResolved bool
	// subscripted are the direct bases written subscripted (Base[int]),
	// which name Base only when the subscription is proved ordinary.
	subscripted []*pyClass
}

// annotated is an attribute annotation and the scope it is evaluated in.
type annotated struct {
	node  *sitter.Node
	scope *pyScope
}

func (a *seqAnalysis) close() {
	for _, tree := range a.trees {
		tree.Close()
	}
}

func (a *seqAnalysis) diagnose(code, message, file string, span model.SourceSpan, isError bool) {
	a.program.Diagnostics = append(a.program.Diagnostics, sequence.Diagnostic{Code: code, Message: message, File: file, Span: span, Error: isError})
}

func (a *seqAnalysis) addFile(source sequence.Source) {
	a.program.Files = append(a.program.Files, sequence.File{Path: source.Path, Hash: fmt.Sprintf("%x", sha256.Sum256(source.Content))})
	tree, err := parseTree(source.Content)
	if err != nil {
		a.diagnose("parse-error", err.Error(), source.Path, model.SourceSpan{}, true)
		return
	}
	root := tree.RootNode()
	if root.HasError() {
		span, err := syntaxError(root, source.Content)
		a.diagnose("syntax-error", err.Error()+"; the file's callables are not analyzed", source.Path, span, true)
		tree.Close()
		return
	}
	a.trees = append(a.trees, tree)
	name, importRoot := a.moduleOf(source)
	m := &pyModule{path: source.Path, root: importRoot, name: name, src: source.Content, node: root, imported: map[string]bool{},
		isPackage: filepath.Base(source.Path) == packageMarker, stub: filepath.Ext(source.Path) == ".pyi"}
	m.scope = newScope(scopeModule, m, nil)
	a.files = append(a.files, m)
	key := importRoot + "\x00" + name
	a.modules[key] = append(a.modules[key], m)
	for i := strings.LastIndexByte(name, '.'); i > 0; i = strings.LastIndexByte(name[:i], '.') {
		a.packages[importRoot+"\x00"+name[:i]] = true
	}
}

// moduleOf names a source's module with the class-diagram rules: regular
// packages, then project markers and src layouts, searched up to the Git
// worktree or the source root.
func (a *seqAnalysis) moduleOf(source sequence.Source) (string, string) {
	path, err := filepath.Abs(source.Path)
	if err != nil {
		path = source.Path
	}
	directory := filepath.Dir(path)
	boundary, cached := a.boundaries[directory]
	if !cached {
		if root, ok := scanner.GitRoot(directory); ok {
			boundary = root
		} else if source.Root != "" {
			boundary, _ = filepath.Abs(source.Root)
		}
		if boundary == "" || !within(boundary, directory) {
			boundary = directory
		}
		a.boundaries[directory] = boundary
	}
	return Module(path, scanner.IsRegularFile, boundary)
}

// findModule returns the only runtime module of name in root. A stub stands
// for a module only without an implementation file.
func (a *seqAnalysis) findModule(root, name string) (*pyModule, *blocker) {
	found := a.modules[root+"\x00"+name]
	var runtime []*pyModule
	for _, m := range found {
		if !m.stub {
			runtime = append(runtime, m)
		}
	}
	if len(runtime) == 0 {
		runtime = found
	}
	switch len(runtime) {
	case 0:
		return nil, nil
	case 1:
		return runtime[0], nil
	}
	return nil, &blocker{blockDuplicateModule, "module " + name + " is selected " + strconv.Itoa(len(runtime)) + " times in one import root"}
}

// ---- indexing ----

// indexCtx is the position of the indexing walk: the scope receiving
// bindings, the innermost function, the class whose body is walked and the
// local path prefix of declarations.
type indexCtx struct {
	sc    *pyScope
	fn    *pyFunc
	class *pyClass
	path  string
	cond  bool
	// guard is the condition of an enclosing `if TYPE_CHECKING:`, read in
	// guardScope.
	guard      *sitter.Node
	guardScope *pyScope
	self       string
}

// lexicalClass is the class whose body holds the indexed code, directly or
// through enclosing functions; private names are mangled with it.
func (c indexCtx) lexicalClass() *pyClass {
	if c.class != nil {
		return c.class
	}
	for f := c.fn; f != nil; f = f.parent {
		if f.owner != nil {
			return f.owner
		}
	}
	return nil
}

// mangle applies Python's private name mangling: in the body of class cls,
// a name __x that does not end in __ is stored and looked up as _cls__x.
func mangle(cls *pyClass, name string) string {
	if cls == nil || !strings.HasPrefix(name, "__") || strings.HasSuffix(name, "__") {
		return name
	}
	stripped := strings.TrimLeft(cls.name, "_")
	if stripped == "" {
		return name
	}
	return "_" + stripped + name
}

func (c indexCtx) conditional() indexCtx {
	c.cond = true
	return c
}

func (a *seqAnalysis) visitBlock(m *pyModule, n *sitter.Node, c indexCtx) {
	if n == nil {
		return
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		a.visit(m, n.NamedChild(i), c, 0)
	}
}

// maxSyntaxDepth bounds recursive syntax walks; deeper nesting is skipped.
const maxSyntaxDepth = 400

func (a *seqAnalysis) visitChildren(m *pyModule, n *sitter.Node, c indexCtx, depth int) {
	for i := uint(0); i < n.NamedChildCount(); i++ {
		a.visit(m, n.NamedChild(i), c, depth+1)
	}
}

// visit records the bindings, declarations and namespace mutations of one
// statement or expression.
func (a *seqAnalysis) visit(m *pyModule, n *sitter.Node, c indexCtx, depth int) {
	if n == nil || depth > maxSyntaxDepth || a.stopped() {
		return
	}
	switch n.Kind() {
	case "comment":
	case "function_definition":
		a.defineFunc(m, n, n, nil, c, depth)
	case "class_definition":
		a.defineClass(m, n, n, nil, c, depth)
	case "decorated_definition":
		def, decorators := definition(n)
		for _, d := range decorators {
			a.visitChildren(m, d, c, depth)
		}
		switch {
		case def == nil:
		case def.Kind() == "function_definition":
			a.defineFunc(m, def, n, decorators, c, depth)
		case def.Kind() == "class_definition":
			a.defineClass(m, def, n, decorators, c, depth)
		}
	case "lambda":
		a.defineLambda(m, n, c, depth)
	case "list_comprehension", "set_comprehension", "dictionary_comprehension", "generator_expression":
		a.comprehension(m, n, c, depth)
	case "named_expression":
		a.visit(m, n.ChildByFieldName("value"), c, depth+1)
		if name := n.ChildByFieldName("name"); name != nil {
			target := c
			for target.sc.kind == scopeComprehension {
				target.sc = target.sc.parent
			}
			a.bind(target, m.text(name), &pyBinding{kind: bindOther, node: n})
		}
	case "assignment":
		a.assignment(m, n, c, depth)
	case "augmented_assignment":
		a.visit(m, n.ChildByFieldName("right"), c, depth+1)
		a.bindTargets(m, n.ChildByFieldName("left"), c, nil, depth)
	case "for_statement":
		for _, right := range fieldChildren(n, "right") {
			a.visit(m, right, c, depth+1)
		}
		inner := c.conditional()
		a.bindTargets(m, n.ChildByFieldName("left"), inner, nil, depth)
		a.visit(m, n.ChildByFieldName("body"), inner, depth+1)
		a.visit(m, n.ChildByFieldName("alternative"), inner, depth+1)
	case "while_statement":
		a.visit(m, n.ChildByFieldName("condition"), c, depth+1)
		inner := c.conditional()
		a.visit(m, n.ChildByFieldName("body"), inner, depth+1)
		a.visit(m, n.ChildByFieldName("alternative"), inner, depth+1)
	case "if_statement":
		cond := n.ChildByFieldName("condition")
		a.visit(m, cond, c, depth+1)
		inner := c.conditional()
		then := inner
		if text := compactText(cond, m.src); text == "TYPE_CHECKING" || text == "typing.TYPE_CHECKING" {
			// Its provenance is proved at lookup time (typeOnly).
			then.guard, then.guardScope = cond, c.sc
		}
		a.visit(m, n.ChildByFieldName("consequence"), then, depth+1)
		for _, alt := range fieldChildren(n, "alternative") {
			a.visit(m, alt, inner, depth+1)
		}
	case "elif_clause":
		a.visit(m, n.ChildByFieldName("condition"), c, depth+1)
		a.visit(m, n.ChildByFieldName("consequence"), c, depth+1)
	case "else_clause", "finally_clause", "block":
		a.visitChildren(m, n, c, depth)
	case "try_statement", "except_clause", "except_group_clause":
		inner := c.conditional()
		for i := uint(0); i < n.NamedChildCount(); i++ {
			child := n.NamedChild(i)
			if alias := exceptAlias(n, child); alias {
				a.bindTargets(m, child, inner, nil, depth)
				continue
			}
			a.visit(m, child, inner, depth+1)
		}
	case "with_statement":
		for _, item := range withItems(n) {
			value := item.ChildByFieldName("value")
			if value != nil && value.Kind() == "as_pattern" {
				a.visit(m, value.NamedChild(0), c, depth+1)
				a.bindTargets(m, value.ChildByFieldName("alias"), c, nil, depth)
				continue
			}
			a.visit(m, value, c, depth+1)
		}
		a.visit(m, n.ChildByFieldName("body"), c, depth+1)
	case "match_statement":
		for _, subject := range fieldChildren(n, "subject") {
			a.visit(m, subject, c, depth+1)
		}
		inner := c.conditional()
		for _, clause := range matchCases(n) {
			for i := uint(0); i < clause.NamedChildCount(); i++ {
				switch child := clause.NamedChild(i); child.Kind() {
				case "case_pattern":
					a.bindPatternNames(m, child, inner, depth)
				default:
					a.visit(m, child, inner, depth+1)
				}
			}
		}
	case "case_clause":
		a.visitChildren(m, n, c, depth)
	case "as_pattern":
		a.visit(m, n.NamedChild(0), c, depth+1)
		a.bindTargets(m, n.ChildByFieldName("alias"), c, nil, depth)
	case "import_statement":
		for _, name := range fieldChildren(n, "name") {
			dotted, alias := importedNameOf(m, name)
			// Only an unconditional module-level import proves that the
			// submodule is loaded whenever the module's code runs.
			if c.sc.kind == scopeModule && !c.cond && c.guard == nil {
				m.imported[dotted] = true
			}
			if dotted == "builtins" {
				m.builtinsNames = addName(m.builtinsNames, cmp.Or(alias, dotted))
			}
			if alias != "" {
				a.bind(c, alias, &pyBinding{kind: bindImport, node: n, module: dotted})
				continue
			}
			first, _, _ := strings.Cut(dotted, ".")
			a.bind(c, first, &pyBinding{kind: bindImport, node: n, module: first})
		}
	case "import_from_statement":
		module := moduleNameOf(m, n.ChildByFieldName("module_name"))
		for i := uint(0); i < n.NamedChildCount(); i++ {
			if n.NamedChild(i).Kind() == "wildcard_import" {
				if c.sc.kind == scopeModule {
					m.wildcard = module
				}
			}
		}
		for _, name := range fieldChildren(n, "name") {
			dotted, alias := importedNameOf(m, name)
			bound := alias
			if bound == "" {
				bound = dotted
			}
			if module == "builtins" && (dotted == "setattr" || dotted == "delattr") {
				m.mutatorNames = addName(m.mutatorNames, bound)
			}
			a.bind(c, bound, &pyBinding{kind: bindFrom, node: n, module: module, name: dotted})
		}
	case "future_import_statement":
	case "global_statement":
		for i := uint(0); i < n.NamedChildCount(); i++ {
			if id := n.NamedChild(i); id.Kind() == "identifier" {
				c.sc.globals[m.text(id)] = true
			}
		}
	case "nonlocal_statement":
		for i := uint(0); i < n.NamedChildCount(); i++ {
			if id := n.NamedChild(i); id.Kind() == "identifier" {
				c.sc.nonlocals[m.text(id)] = true
			}
		}
	case "delete_statement":
		for i := uint(0); i < n.NamedChildCount(); i++ {
			a.bindTargets(m, n.NamedChild(i), c, nil, depth)
		}
	case "type_alias_statement":
		left := n.ChildByFieldName("left")
		if left != nil {
			name := left
			if name.Kind() == "type" && name.NamedChildCount() > 0 {
				name = name.NamedChild(0)
			}
			if name.Kind() == "identifier" {
				a.bind(c, m.text(name), &pyBinding{kind: bindTypeAlias, node: n, value: n.ChildByFieldName("right")})
			}
		}
	case "call":
		a.dynamicCall(m, n, c)
		a.visitChildren(m, n, c, depth)
	case "attribute":
		if m.text(n.ChildByFieldName("attribute")) == "__dict__" && dictMutation(n) {
			object := n.ChildByFieldName("object")
			self := c.self != "" && object != nil && object.Kind() == "identifier" && m.text(object) == c.self
			a.anyPatches = append(a.anyPatches, &patchSite{what: "__dict__ mutation " + labelText(m.text(n.Parent())), at: siteOf(m, n), fn: c.fn, self: self, object: object, scope: c.sc})
		}
		a.visitChildren(m, n, c, depth)
	case "yield":
		if c.fn != nil && c.sc.kind == scopeFunction {
			c.fn.generator = true
		}
		a.visitChildren(m, n, c, depth)
	default:
		a.visitChildren(m, n, c, depth)
	}
}

// exceptAlias reports the `as` target of an except clause.
func exceptAlias(clause, child *sitter.Node) bool {
	if clause.Kind() == "try_statement" {
		return false
	}
	if clause.FieldNameForChild(uint32(childIndex(clause, child))) == "alias" {
		return true
	}
	prev := child.PrevSibling()
	return prev != nil && prev.Kind() == "as"
}

func childIndex(parent, child *sitter.Node) int {
	for i := uint(0); i < parent.ChildCount(); i++ {
		if parent.Child(i).Id() == child.Id() {
			return int(i)
		}
	}
	return -1
}

// dictMutation reports `x.__dict__[k] = v`, `del x.__dict__[k]` and calls
// of a mutating dict method on `x.__dict__`.
func dictMutation(n *sitter.Node) bool {
	parent := n.Parent()
	if parent == nil {
		return false
	}
	switch parent.Kind() {
	case "attribute":
		return true
	case "subscript":
		grand := parent.Parent()
		return grand != nil && (grand.Kind() == "assignment" || grand.Kind() == "augmented_assignment" || grand.Kind() == "delete_statement")
	}
	return false
}

// dynamicCall records globals() calls and the calls that may be setattr or
// delattr: a bare name (the builtin, or an alias that the module's own
// imports bind) or an attribute of the module builtins.
func (a *seqAnalysis) dynamicCall(m *pyModule, n *sitter.Node, c indexCtx) {
	callee := n.ChildByFieldName("function")
	if callee == nil {
		return
	}
	switch callee.Kind() {
	case "identifier":
		if m.text(callee) == "globals" && m.dynamic == "" {
			m.dynamic = "globals() is called in module " + m.name + " and may rebind any module name"
		}
	case "attribute":
		if attr := m.text(callee.ChildByFieldName("attribute")); attr != "setattr" && attr != "delattr" {
			return
		}
	default:
		return
	}
	args := argumentNodes(n)
	self := c.self != "" && len(args) > 0 && args[0].Kind() == "identifier" && m.text(args[0]) == c.self
	a.mutators = append(a.mutators, mutatorCall{m: m, call: n, fn: c.fn, self: self, sc: c.sc})
}

// resolveMutators records the setattr and delattr calls once every import
// is indexed; aliases are recognized only through the module's own imports.
func (a *seqAnalysis) resolveMutators() {
	for _, c := range a.mutators {
		m, callee := c.m, c.call.ChildByFieldName("function")
		switch callee.Kind() {
		case "identifier":
			if name := m.text(callee); name != "setattr" && name != "delattr" && !m.mutatorNames[name] {
				continue
			}
		case "attribute":
			if object := callee.ChildByFieldName("object"); object.Kind() != "identifier" || !m.builtinsNames[m.text(object)] {
				continue
			}
		}
		args := argumentNodes(c.call)
		site := &patchSite{what: labelText(m.text(c.call)), at: siteOf(m, c.call), fn: c.fn, self: c.self, scope: c.sc}
		if len(args) > 0 {
			site.object = args[0]
		}
		if len(args) >= 2 && args[1].Kind() == "string" {
			if name, ok := stringLiteral(m, args[1]); ok {
				a.patches[name] = append(a.patches[name], site)
				continue
			}
		}
		a.anyPatches = append(a.anyPatches, site)
	}
	a.mutators = nil
}

func addName(set map[string]bool, name string) map[string]bool {
	if set == nil {
		set = map[string]bool{}
	}
	set[name] = true
	return set
}

func argumentNodes(call *sitter.Node) []*sitter.Node {
	args := call.ChildByFieldName("arguments")
	if args == nil {
		return nil
	}
	var out []*sitter.Node
	for i := uint(0); i < args.NamedChildCount(); i++ {
		if child := args.NamedChild(i); child.Kind() != "comment" {
			out = append(out, child)
		}
	}
	return out
}

func stringLiteral(m *pyModule, n *sitter.Node) (string, bool) {
	p := fileParser{source: m.src}
	return p.stringContent(n)
}

func importedNameOf(m *pyModule, n *sitter.Node) (string, string) {
	p := fileParser{source: m.src}
	return p.importedName(n)
}

func moduleNameOf(m *pyModule, n *sitter.Node) string {
	p := fileParser{source: m.src}
	return p.moduleName(n)
}

func withItems(n *sitter.Node) []*sitter.Node {
	var items []*sitter.Node
	for i := uint(0); i < n.NamedChildCount(); i++ {
		if clause := n.NamedChild(i); clause.Kind() == "with_clause" {
			for j := uint(0); j < clause.NamedChildCount(); j++ {
				if item := clause.NamedChild(j); item.Kind() == "with_item" {
					items = append(items, item)
				}
			}
		}
	}
	return items
}

func matchCases(n *sitter.Node) []*sitter.Node {
	var cases []*sitter.Node
	body := n.ChildByFieldName("body")
	if body == nil {
		return nil
	}
	for i := uint(0); i < body.NamedChildCount(); i++ {
		if clause := body.NamedChild(i); clause.Kind() == "case_clause" {
			cases = append(cases, clause)
		}
	}
	return cases
}

// bindPatternNames binds every identifier of a case pattern, which over-
// approximates the capture names: a spurious binding only blocks a proof.
func (a *seqAnalysis) bindPatternNames(m *pyModule, n *sitter.Node, c indexCtx, depth int) {
	if depth > maxSyntaxDepth {
		return
	}
	if n.Kind() == "identifier" {
		a.bind(c, m.text(n), &pyBinding{kind: bindOther, node: n})
		return
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		a.bindPatternNames(m, n.NamedChild(i), c, depth+1)
	}
}

func (a *seqAnalysis) assignment(m *pyModule, n *sitter.Node, c indexCtx, depth int) {
	left, right, typ := n.ChildByFieldName("left"), n.ChildByFieldName("right"), n.ChildByFieldName("type")
	a.visit(m, right, c, depth+1)
	if left == nil {
		return
	}
	if c.fn != nil && c.fn.owner != nil && c.self != "" && left.Kind() == "attribute" {
		if object := left.ChildByFieldName("object"); object != nil && object.Kind() == "identifier" && m.text(object) == c.self {
			attr := mangle(c.lexicalClass(), m.text(left.ChildByFieldName("attribute")))
			switch {
			case typ != nil:
				c.fn.owner.annotate(attr, typ, decorScope(c.fn))
			case right != nil && right.Kind() == "identifier":
				// self.x = param takes the parameter's annotation as a
				// contract when this is the only write of .x (see
				// attrAnnotation).
				for _, p := range c.fn.params {
					if p.name == m.text(right) && p.annotation != nil && p.kind <= paramKeywordOnly && p.kind != paramStar {
						if c.fn.owner.paramAttrs == nil {
							c.fn.owner.paramAttrs = map[string]annotated{}
						}
						c.fn.owner.paramAttrs[attr] = annotated{node: p.annotation, scope: decorScope(c.fn)}
					}
				}
			}
		}
	}
	if c.sc.kind == scopeClass && typ != nil && left.Kind() == "identifier" {
		c.sc.class.annotate(mangle(c.sc.class, m.text(left)), typ, c.sc.parent)
	}
	if right == nil && typ != nil {
		// An annotation without a value declares but does not bind; in a
		// function it still makes the name local, without a value.
		if c.sc.kind == scopeFunction && left.Kind() == "identifier" {
			a.bind(c, m.text(left), &pyBinding{kind: bindOther, node: n})
		}
		return
	}
	value := right
	if left.Kind() != "identifier" {
		value = nil
	}
	a.bindTargets(m, left, c, value, depth)
}

func (c *pyClass) annotate(name string, typ *sitter.Node, scope *pyScope) {
	if c.attrAnnotations == nil {
		c.attrAnnotations = map[string]annotated{}
	}
	if _, ok := c.attrAnnotations[name]; !ok {
		c.attrAnnotations[name] = annotated{node: typ, scope: scope}
	}
}

// bindTargets binds the names of an assignment, for, with, except or del
// target. value is the assigned expression of a single-name target.
func (a *seqAnalysis) bindTargets(m *pyModule, n *sitter.Node, c indexCtx, value *sitter.Node, depth int) {
	if n == nil || depth > maxSyntaxDepth {
		return
	}
	switch n.Kind() {
	case "identifier", "keyword_identifier":
		kind := bindOther
		if value != nil {
			kind = bindAssign
		}
		a.bind(c, m.text(n), &pyBinding{kind: kind, node: n, value: value})
	case "attribute":
		name := mangle(c.lexicalClass(), m.text(n.ChildByFieldName("attribute")))
		object := n.ChildByFieldName("object")
		self := c.self != "" && object != nil && object.Kind() == "identifier" && m.text(object) == c.self
		a.patches[name] = append(a.patches[name], &patchSite{what: "write of " + labelText(m.text(n)), at: siteOf(m, n), fn: c.fn, self: self, object: object, scope: c.sc})
		a.visit(m, n.ChildByFieldName("object"), c, depth+1)
	case "subscript":
		a.visitChildren(m, n, c, depth)
	case "as_pattern_target":
		for i := uint(0); i < n.NamedChildCount(); i++ {
			a.bindTargets(m, n.NamedChild(i), c, nil, depth+1)
		}
	default:
		for i := uint(0); i < n.NamedChildCount(); i++ {
			a.bindTargets(m, n.NamedChild(i), c, nil, depth+1)
		}
	}
}

// bind records a binding site in the scope that the name belongs to.
func (a *seqAnalysis) bind(c indexCtx, name string, b *pyBinding) {
	sc := c.sc
	b.conditional, b.guard, b.guardScope = b.conditional || c.cond, c.guard, c.guardScope
	switch {
	case sc.globals[name]:
		// A write through `global` rebinds the module name from a function.
		sc = sc.mod.scope
		b = &pyBinding{kind: bindOther, node: b.node, conditional: true}
	case sc.nonlocals[name]:
		// Every enclosing function that may own the name loses its facts.
		var target *pyScope
		for outer := sc.parent; outer != nil && outer.kind != scopeModule; outer = outer.parent {
			if outer.kind != scopeFunction {
				continue
			}
			outer.rebound[name] = true
			if _, ok := outer.names[name]; ok && target == nil {
				target = outer
			}
		}
		if target == nil {
			return
		}
		sc = target
		b = &pyBinding{kind: bindOther, node: b.node, conditional: true}
	}
	if sc.kind == scopeClass {
		name = mangle(sc.class, name)
	}
	sc.names[name] = append(sc.names[name], b)
}

// lexicalParent is the scope a function or comprehension nested in sc sees:
// class bodies, however deeply nested, are not visible to the functions they
// contain.
func lexicalParent(sc *pyScope) *pyScope {
	for sc != nil && sc.kind == scopeClass {
		sc = sc.parent
	}
	return sc
}

func joinPath(prefix, sep, name string) string {
	if prefix == "" {
		return name
	}
	return prefix + sep + name
}

func (a *seqAnalysis) defineFunc(m *pyModule, n, stmt *sitter.Node, decorators []*sitter.Node, c indexCtx, depth int) {
	nameNode := n.ChildByFieldName("name")
	if nameNode == nil {
		return
	}
	fn := &pyFunc{m: m, node: n, body: n.ChildByFieldName("body"), decorators: decorators, name: m.text(nameNode),
		returns: n.ChildByFieldName("return_type"), async: hasToken(n, "async"), parent: c.fn}
	fn.scope = newScope(scopeFunction, m, lexicalParent(c.sc))
	fn.scope.fn = fn
	switch {
	case c.class != nil:
		fn.owner, fn.kind = c.class, "method"
		fn.local = joinPath(c.path, ".", fn.name)
		if accessor := accessorKind(m, fn.name, decorators); accessor != "" {
			fn.kind = accessor
			fn.local += "." + accessor
		}
	case c.fn != nil:
		fn.kind = "nested"
		fn.local = joinPath(c.path, "/", fn.name)
	default:
		fn.kind = "function"
		fn.local = joinPath(c.path, ".", fn.name)
	}
	// Defaults and annotations are evaluated where the def runs.
	fn.params = a.parameters(m, n.ChildByFieldName("parameters"), c, depth)
	a.bind(c, fn.name, &pyBinding{kind: bindDef, node: stmt, fn: fn})
	a.funcs = append(a.funcs, fn)
	a.defs[n.Id()] = fn
	for _, p := range fn.params {
		fn.scope.names[p.name] = append(fn.scope.names[p.name], &pyBinding{kind: bindParam, node: n})
	}
	inner := indexCtx{sc: fn.scope, fn: fn, path: fn.local}
	if fn.owner != nil && len(fn.params) > 0 && fn.params[0].kind <= paramNormal {
		inner.self = fn.params[0].name
	}
	a.visit(m, fn.body, inner, depth+1)
}

// accessorKind names a property accessor by its decorator syntax; whether the
// decorator really is the builtin property is proved at binding time.
func accessorKind(m *pyModule, name string, decorators []*sitter.Node) string {
	for _, d := range decorators {
		switch text := compactText(d.NamedChild(0), m.src); text {
		case "property", name + ".getter":
			return "get"
		case name + ".setter":
			return "set"
		case name + ".deleter":
			return "del"
		}
	}
	return ""
}

func hasToken(n *sitter.Node, token string) bool {
	for i := uint(0); i < n.ChildCount(); i++ {
		child := n.Child(i)
		if child.Kind() == token && !child.IsNamed() {
			return true
		}
		if child.IsNamed() {
			return false
		}
	}
	return false
}

// parameters reads a parameter list and visits its defaults and annotations
// in the enclosing context.
func (a *seqAnalysis) parameters(m *pyModule, n *sitter.Node, c indexCtx, depth int) []pyParam {
	if n == nil {
		return nil
	}
	var params []pyParam
	keywordOnly := false
	for i := uint(0); i < n.NamedChildCount(); i++ {
		child := n.NamedChild(i)
		p := pyParam{kind: paramNormal}
		if keywordOnly {
			p.kind = paramKeywordOnly
		}
		node := child
		switch child.Kind() {
		case "comment":
			continue
		case "positional_separator":
			for j := range params {
				if params[j].kind == paramNormal {
					params[j].kind = paramPositionalOnly
				}
			}
			continue
		case "keyword_separator":
			keywordOnly = true
			continue
		case "default_parameter", "typed_default_parameter":
			p.hasDefault = true
			a.visit(m, child.ChildByFieldName("value"), c, depth+1)
			p.annotation = child.ChildByFieldName("type")
			node = child.ChildByFieldName("name")
		case "typed_parameter":
			p.annotation = child.ChildByFieldName("type")
			node = firstNamedNode(child)
		}
		if node == nil {
			continue
		}
		switch node.Kind() {
		case "list_splat_pattern":
			p.kind, keywordOnly = paramStar, true
			node = firstNamedNode(node)
		case "dictionary_splat_pattern":
			p.kind = paramDoubleStar
			node = firstNamedNode(node)
		}
		if node == nil || node.Kind() != "identifier" {
			continue
		}
		p.name = m.text(node)
		params = append(params, p)
	}
	return params
}

func firstNamedNode(n *sitter.Node) *sitter.Node {
	if n == nil {
		return nil
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		if child := n.NamedChild(i); child.Kind() != "comment" {
			return child
		}
	}
	return nil
}

func lastNamedNode(n *sitter.Node) *sitter.Node {
	if n == nil {
		return nil
	}
	for i := int(n.NamedChildCount()) - 1; i >= 0; i-- {
		if child := n.NamedChild(uint(i)); child.Kind() != "comment" {
			return child
		}
	}
	return nil
}

func (a *seqAnalysis) defineLambda(m *pyModule, n *sitter.Node, c indexCtx, depth int) {
	pos := n.StartPosition()
	name := fmt.Sprintf("lambda@%d:%d", pos.Row+1, pos.Column+1)
	fn := &pyFunc{m: m, node: n, body: n.ChildByFieldName("body"), name: name, kind: "lambda", parent: c.fn, local: joinPath(c.path, "/", name)}
	fn.scope = newScope(scopeFunction, m, lexicalParent(c.sc))
	fn.scope.fn = fn
	fn.params = a.parameters(m, n.ChildByFieldName("parameters"), c, depth)
	for _, p := range fn.params {
		fn.scope.names[p.name] = append(fn.scope.names[p.name], &pyBinding{kind: bindParam, node: n})
	}
	a.lambdas[n.Id()] = fn
	a.funcs = append(a.funcs, fn)
	a.visit(m, fn.body, indexCtx{sc: fn.scope, fn: fn, path: fn.local}, depth+1)
}

// comprehension gives a comprehension its own scope: its first iterable is
// evaluated outside, its targets bind inside, and a walrus binds in the
// enclosing function.
func (a *seqAnalysis) comprehension(m *pyModule, n *sitter.Node, c indexCtx, depth int) {
	sc := newScope(scopeComprehension, m, lexicalParent(c.sc))
	a.comprehends[n.Id()] = sc
	inner := c
	inner.sc, inner.class = sc, nil
	first := true
	for i := uint(0); i < n.NamedChildCount(); i++ {
		child := n.NamedChild(i)
		if child.Kind() != "for_in_clause" {
			continue
		}
		for _, right := range fieldChildren(child, "right") {
			if first {
				a.visit(m, right, c, depth+1)
			} else {
				a.visit(m, right, inner, depth+1)
			}
		}
		first = false
		a.comprehensionTargets(m, sc, child.ChildByFieldName("left"), depth)
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		if child := n.NamedChild(i); child.Kind() != "for_in_clause" {
			a.visit(m, child, inner, depth+1)
		}
	}
}

func (a *seqAnalysis) comprehensionTargets(m *pyModule, sc *pyScope, n *sitter.Node, depth int) {
	if n == nil || depth > maxSyntaxDepth {
		return
	}
	if n.Kind() == "identifier" {
		sc.names[m.text(n)] = append(sc.names[m.text(n)], &pyBinding{kind: bindOther, node: n})
		return
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		a.comprehensionTargets(m, sc, n.NamedChild(i), depth+1)
	}
}

func (a *seqAnalysis) defineClass(m *pyModule, n, stmt *sitter.Node, decorators []*sitter.Node, c indexCtx, depth int) {
	nameNode := n.ChildByFieldName("name")
	if nameNode == nil {
		return
	}
	cl := &pyClass{m: m, node: n, decorators: decorators, name: m.text(nameNode)}
	switch {
	case c.class != nil:
		cl.local = joinPath(c.path, ".", cl.name)
	case c.fn != nil:
		cl.local = joinPath(c.path, "/", cl.name)
	default:
		cl.local = joinPath(c.path, ".", cl.name)
	}
	cl.qualified = qualify(m.name, cl.local)
	if supers := n.ChildByFieldName("superclasses"); supers != nil {
		for i := uint(0); i < supers.NamedChildCount(); i++ {
			switch arg := supers.NamedChild(i); arg.Kind() {
			case "comment":
			case "keyword_argument":
				cl.keywords = append(cl.keywords, arg)
				a.visit(m, arg.ChildByFieldName("value"), c, depth+1)
			default:
				cl.bases = append(cl.bases, arg)
				a.visit(m, arg, c, depth+1)
			}
		}
	}
	cl.scope = newScope(scopeClass, m, c.sc)
	cl.scope.class = cl
	a.bind(c, cl.name, &pyBinding{kind: bindClass, node: stmt, class: cl})
	a.classes = append(a.classes, cl)
	a.classDefs[n.Id()] = cl
	a.visit(m, n.ChildByFieldName("body"), indexCtx{sc: cl.scope, class: cl, path: cl.local}, depth+1)
}

func qualify(module, local string) string {
	if module == "" {
		return local
	}
	return module + "." + local
}

// identify gives a callable its selector, participant and canonical ID.
func (a *seqAnalysis) identify(f *pyFunc) {
	params := make([]string, 0, len(f.params))
	for _, p := range f.params {
		switch p.kind {
		case paramStar:
			params = append(params, "*"+p.name)
		case paramDoubleStar:
			params = append(params, "**"+p.name)
		default:
			params = append(params, p.name)
		}
	}
	f.qualified = qualify(f.m.name, f.local)
	f.selector = f.qualified + "(" + strings.Join(params, ",") + ")"
	switch {
	case f.owner != nil:
		f.participant = f.owner.qualified
	case f.parent != nil:
		f.participant = f.parent.participant
	case f.m.name != "":
		f.participant = f.m.name + " (module)"
	default:
		f.participant = "(module)"
	}
	f.id = f.m.root + "::" + f.selector
	a.ids[f.id]++
	if a.ids[f.id] > 1 {
		f.id += "@" + f.m.path + ":" + strconv.Itoa(int(f.node.StartByte()))
	}
}
