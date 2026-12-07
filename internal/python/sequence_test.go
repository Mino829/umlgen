package python

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/Mino829/umlgen/internal/sequence"
)

// virtualRoot holds the in-memory sources of these tests; no file is read.
const virtualRoot = "/virtual-python-sequence"

func analyzePython(t *testing.T, files map[string]string) sequence.Program {
	t.Helper()
	paths := make([]string, 0, len(files))
	for path := range files {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	var sources []sequence.Source
	for _, path := range paths {
		sources = append(sources, sequence.Source{Path: filepath.Join(virtualRoot, path), Root: virtualRoot, Content: []byte(files[path])})
	}
	program, err := AnalyzeSequence(context.Background(), sources)
	if err != nil {
		t.Fatal(err)
	}
	return program
}

// analyzePythonOnDisk writes the files under t.TempDir(), so that package
// and project markers exist for module naming, and analyzes the .py files.
func analyzePythonOnDisk(t *testing.T, files map[string]string) sequence.Program {
	t.Helper()
	root := t.TempDir()
	paths := make([]string, 0, len(files))
	for path := range files {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	var sources []sequence.Source
	for _, path := range paths {
		full := filepath.Join(root, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(files[path]), 0o644); err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(path, ".py") {
			sources = append(sources, sequence.Source{Path: full, Root: root, Content: []byte(files[path])})
		}
	}
	program, err := AnalyzeSequence(context.Background(), sources)
	if err != nil {
		t.Fatal(err)
	}
	return program
}

func byLocal(t *testing.T, p sequence.Program, local string) sequence.Callable {
	t.Helper()
	var found []sequence.Callable
	for _, c := range p.Callables {
		if c.Local == local {
			found = append(found, c)
		}
	}
	if len(found) != 1 {
		var all []string
		for _, c := range p.Callables {
			all = append(all, c.Local)
		}
		t.Fatalf("want one callable %q, found %d among %v", local, len(found), all)
	}
	return found[0]
}

func flatten(events []sequence.Event) []sequence.Event {
	var out []sequence.Event
	for _, e := range events {
		out = append(out, e)
		out = append(out, flatten(e.Children)...)
		out = append(out, flatten(e.Else)...)
		for _, b := range e.Branches {
			out = append(out, flatten(b.Events)...)
		}
	}
	return out
}

// callLabeled returns the only message event whose label is label.
func callLabeled(t *testing.T, events []sequence.Event, label string) sequence.Event {
	t.Helper()
	var found []sequence.Event
	for _, e := range flatten(events) {
		if (e.Kind == sequence.Call || e.Kind == sequence.Async) && e.Label == label {
			found = append(found, e)
		}
	}
	if len(found) != 1 {
		var labels []string
		for _, e := range flatten(events) {
			labels = append(labels, string(e.Kind)+":"+e.Label)
		}
		t.Fatalf("want one call %q, found %d in %v", label, len(found), labels)
	}
	return found[0]
}

func labels(events []sequence.Event) []string {
	var out []string
	for _, e := range flatten(events) {
		out = append(out, string(e.Kind)+":"+e.Label)
	}
	return out
}

func TestPythonSequenceEvaluationOrder(t *testing.T) {
	p := analyzePython(t, map[string]string{"a.py": `class Box:
    def put(self, x, y):
        pass

def make() -> Box:
    return Box()

def first():
    pass

def second():
    pass

def use():
    make().put(first(), y=second())
`})
	got := labels(byLocal(t, p, "use").Body)
	want := []string{"call:make", "call:first", "call:second", "call:make().put"}
	if !slices.Equal(got, want) {
		t.Fatalf("events = %v, want %v (callee, then arguments, then the call)", got, want)
	}
}

func TestPythonSequenceCreationDoesNotRunBodies(t *testing.T) {
	p := analyzePython(t, map[string]string{"a.py": `def work():
    pass

def gen():
    yield work()

async def job():
    work()

def use():
    f = lambda: work()
    g = gen()
    c = job()
    e = (work() for _ in range(3))
`})
	body := byLocal(t, p, "use").Body
	for _, e := range flatten(body) {
		if e.Label == "work" {
			t.Fatalf("a lambda, generator, coroutine or generator expression body ran eagerly: %v", labels(body))
		}
	}
	if e := callLabeled(t, body, "gen"); e.Dispatch != "generator" || e.Target != "" {
		t.Errorf("generator call: dispatch=%s target=%s", e.Dispatch, e.Target)
	}
	if e := callLabeled(t, body, "job"); e.Kind != sequence.Async || e.Await {
		t.Errorf("coroutine creation: kind=%s await=%v", e.Kind, e.Await)
	}
	lambda := byLocal(t, p, "use/lambda@11:9")
	if e := callLabeled(t, lambda.Body, "work"); e.Dispatch != "direct" {
		t.Errorf("the lambda is an entry of its own: %+v", e)
	}
	if gen := byLocal(t, p, "gen"); !slices.Contains(labels(gen.Body), "note:yield: suspends here; the code after it runs only if the consumer resumes the generator") {
		t.Errorf("yield must mark a suspension: %v", labels(gen.Body))
	}
}

// TestPythonSequenceDirectTargetsAreSelectedBodies checks the release
// invariant over a program with every binding form: a direct event names
// exactly one selected body, and no other event carries a target.
func TestPythonSequenceDirectTargetsAreSelectedBodies(t *testing.T) {
	p := analyzePython(t, map[string]string{
		"a.py": `import asyncio
from b import helper, Base

class Leaf(Base):
    def __init__(self):
        super().__init__()
    @property
    def size(self) -> int:
        return helper()
    def __enter__(self):
        return self
    def __exit__(self, *exc):
        return False

async def job():
    pass

async def use(x: Base, y):
    leaf = Leaf()
    for i in [x]:
        helper()
    await job()
    asyncio.create_task(job())
    y.anything()
    x.run()
    with leaf as l:
        leaf.size
`,
		"b.py": `def helper():
    pass

class Base:
    def __init__(self):
        pass
    def run(self):
        pass
`})
	ids := map[string]bool{}
	for _, c := range p.Callables {
		if ids[c.ID] {
			t.Fatalf("duplicate callable ID %s", c.ID)
		}
		ids[c.ID] = true
	}
	for _, c := range p.Callables {
		for _, e := range flatten(c.Body) {
			switch {
			case e.Dispatch == "direct" && !ids[e.Target]:
				t.Errorf("%s: direct event %q targets %q, not a selected body", c.Local, e.Label, e.Target)
			case e.Dispatch != "direct" && e.Target != "":
				t.Errorf("%s: %s event %q carries target %q", c.Local, e.Dispatch, e.Label, e.Target)
			}
			if e.Kind == sequence.Call && e.Dispatch == "" {
				t.Errorf("%s: call %q has no dispatch", c.Local, e.Label)
			}
		}
	}
	use := byLocal(t, p, "use").Body
	for _, label := range []string{"Leaf.__init__", "Leaf.__enter__", "Leaf.size.get", "Leaf.__exit__"} {
		if e := callLabeled(t, use, label); e.Dispatch != "direct" {
			t.Errorf("%s: dispatch=%s evidence=%q", label, e.Dispatch, e.Evidence)
		}
	}
	var kinds []string
	for _, e := range flatten(use) {
		if e.Label == "job" {
			kinds = append(kinds, string(e.Kind)+"/"+e.Dispatch)
		}
	}
	if want := []string{"call/direct", "async/direct"}; !slices.Equal(kinds, want) {
		t.Errorf("job events = %v, want %v (awaited call, then a created coroutine)", kinds, want)
	}
	if e := callLabeled(t, byLocal(t, p, "Leaf.__init__").Body, "super().__init__"); e.Dispatch == "direct" || !strings.Contains(e.Evidence, "super from nominal self") {
		t.Errorf("super() from a non-final class: dispatch=%s evidence=%q", e.Dispatch, e.Evidence)
	}
}

func TestPythonSequenceSelectorsAndIDs(t *testing.T) {
	p := analyzePython(t, map[string]string{
		"pkg/__init__.py": "",
		"pkg/mod.py": `class Shop:
    def place(self, order, *items, **options):
        def stamp():
            pass
        stamp()
    @property
    def total(self):
        return 1
    @total.setter
    def total(self, value):
        pass
`,
		"other.py": "def place():\n    pass\n",
	})
	place := byLocal(t, p, "Shop.place")
	if place.Name != "place" || place.Participant == "" || !strings.HasSuffix(place.Selector, ".Shop.place(self,order,*items,**options)") || !strings.Contains(place.ID, "::") {
		t.Errorf("callable = %+v", place)
	}
	if place.Span.Start.Line != 2 || place.Span.Start.Column != 5 {
		t.Errorf("span = %+v", place.Span)
	}
	for _, local := range []string{"Shop.place/stamp", "Shop.total.get", "Shop.total.set"} {
		byLocal(t, p, local)
	}
	if _, err := sequence.Select(p, "place"); !errors.Is(err, sequence.ErrAmbiguousEntry) {
		t.Errorf("a short selector naming two declarations must be ambiguous: %v", err)
	}
	if c, err := sequence.Select(p, place.ID); err != nil || c.ID != place.ID {
		t.Errorf("canonical selection: %v", err)
	}
}

func TestPythonSequenceCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := AnalyzeSequence(ctx, []sequence.Source{{Path: filepath.Join(virtualRoot, "a.py"), Root: virtualRoot, Content: []byte("def f():\n    pass\n")}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

// cancelAfter is a context whose Err reports cancellation after a number of
// calls, so cancellation lands inside the analysis rather than before it.
type cancelAfter struct {
	context.Context
	calls, after int
}

func (c *cancelAfter) Err() error {
	c.calls++
	if c.calls > c.after {
		return context.Canceled
	}
	return nil
}

func TestPythonSequenceCancellationDuringIndexing(t *testing.T) {
	source := strings.Repeat("x = 1\n", 2000) + "def f():\n    pass\n"
	// The first two checks (reading and the start of indexing the file)
	// pass; the next one comes from within the indexing walk.
	ctx := &cancelAfter{Context: context.Background(), after: 2}
	_, err := AnalyzeSequence(ctx, []sequence.Source{{Path: filepath.Join(virtualRoot, "a.py"), Root: virtualRoot, Content: []byte(source)}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestPythonSequenceUnprovedAsyncCandidateIsNotCreation(t *testing.T) {
	p := analyzePython(t, map[string]string{"a.py": "def wrap(f):\n    return lambda: None\n\n@wrap\nasync def job():\n    pass\n\ndef use():\n    job()\n"})
	e := callLabeled(t, byLocal(t, p, "use").Body, "job")
	if e.Kind != sequence.Call || e.Dispatch != "unresolved" || e.Target != "" || !strings.Contains(e.Evidence, "precision gate: decorator") {
		t.Fatalf("a decorated async def may be replaced by a synchronous function: kind=%s dispatch=%s evidence=%q", e.Kind, e.Dispatch, e.Evidence)
	}
}

func TestPythonSequenceAugmentedAssignmentOrder(t *testing.T) {
	p := analyzePython(t, map[string]string{"a.py": `class Box:
    @property
    def value(self) -> int:
        return 1
    @value.setter
    def value(self, v: int) -> None:
        pass

def get_box() -> Box:
    return Box()

def rhs() -> int:
    return 1

def use():
    get_box().value += rhs()
`})
	got := labels(byLocal(t, p, "use").Body)
	want := []string{"call:get_box", "call:Box.value.get", "call:rhs", "call:Box.value.set"}
	if !slices.Equal(got, want) {
		t.Fatalf("events = %v, want %v (target once, its read, the value, then the write)", got, want)
	}
}

func TestPythonSequenceLiteralMatchPatternsAreRefutable(t *testing.T) {
	p := analyzePython(t, map[string]string{"a.py": `def work():
    pass

def literal(x: int):
    match x:
        case None:
            return
    work()

def wildcard(x: int):
    match x:
        case _:
            return
    work()

def capture(x: int):
    match x:
        case True:
            return
        case other:
            return
    work()
`})
	if e := callLabeled(t, byLocal(t, p, "literal").Body, "work"); e.Dispatch != "direct" {
		t.Errorf("work after a refutable case: %+v", e)
	}
	for _, entry := range []string{"wildcard", "capture"} {
		if got := labels(byLocal(t, p, entry).Body); slices.Contains(got, "call:work") {
			t.Errorf("%s: an irrefutable case that returns ends the body: %v", entry, got)
		}
	}
}

func TestPythonSequencePropertyValueCallRunsGetterFirst(t *testing.T) {
	p := analyzePython(t, map[string]string{"a.py": `class Box:
    @property
    def cb(self):
        return print

def arg():
    pass

def use():
    Box().cb(arg())
`})
	body := byLocal(t, p, "use").Body
	got := labels(body)
	want := []string{"call:Box", "call:Box.cb.get", "call:arg", "call:Box().cb"}
	if !slices.Equal(got, want) {
		t.Fatalf("events = %v, want %v (getter while evaluating the callee, then arguments, then the call)", got, want)
	}
	if e := callLabeled(t, body, "Box.cb.get"); e.Dispatch != "direct" {
		t.Errorf("getter: dispatch=%s evidence=%q", e.Dispatch, e.Evidence)
	}
	if e := callLabeled(t, body, "Box().cb"); e.Dispatch != "unresolved" || e.Target != "" {
		t.Errorf("returned callable: dispatch=%s target=%s", e.Dispatch, e.Target)
	}
}

// TestPythonSequenceStackedDescriptorsInventNoGetter checks that
// @staticmethod over @property, whose read returns the property object
// itself, is not drawn as a getter call; a plain property read is (see the
// gate table).
func TestPythonSequenceStackedDescriptorsInventNoGetter(t *testing.T) {
	p := analyzePython(t, map[string]string{"a.py": "class C:\n    @staticmethod\n    @property\n    def value(self):\n        return 1\n\ndef use():\n    C().value\n"})
	got := labels(byLocal(t, p, "use").Body)
	if slices.ContainsFunc(got, func(l string) bool { return strings.Contains(l, "value") }) {
		t.Fatalf("a stacked descriptor read must not invent a getter call: %v", got)
	}
}

func TestPythonSequenceSyntaxErrorDiagnostic(t *testing.T) {
	p := analyzePython(t, map[string]string{"a.py": "def ok():\n    pass\n", "b.py": "def broken(:\n"})
	if len(p.Diagnostics) != 1 || p.Diagnostics[0].Code != "syntax-error" || !p.Diagnostics[0].Error || !strings.HasSuffix(p.Diagnostics[0].File, "b.py") {
		t.Fatalf("diagnostics = %+v", p.Diagnostics)
	}
	byLocal(t, p, "ok")
	if len(p.Files) != 2 {
		t.Errorf("files = %+v", p.Files)
	}
}

func TestPythonSequenceControlRegions(t *testing.T) {
	p := analyzePython(t, map[string]string{"a.py": `def f():
    pass

def use(x: int):
    if x:
        f()
    elif x > 1:
        f()
    for i in range(x):
        f()
    else:
        f()
    try:
        f()
    except ValueError:
        f()
    f()
`})
	body := byLocal(t, p, "use").Body
	var kinds []string
	for _, e := range body {
		kinds = append(kinds, string(e.Kind))
	}
	want := []string{"alt", "call", "loop", "opt", "unsupported"}
	if !slices.Equal(kinds, want) {
		t.Fatalf("top-level kinds = %v, want %v (the code after try is not lowered)", kinds, want)
	}
	if alt := body[0]; len(alt.Else) != 1 || alt.Else[0].Kind != sequence.Alt || alt.Else[0].Label != "elif x > 1" || !alt.Exhaustive {
		t.Errorf("elif must be a nested alternative: %+v", alt)
	}
	if try := body[4]; len(try.Branches) != 2 || try.Branches[1].Label != "except ValueError" {
		t.Errorf("try branches = %+v", try.Branches)
	}
}

func TestPythonSequenceLambdaDefaultsRunAtCreation(t *testing.T) {
	p := analyzePython(t, map[string]string{"a.py": `def load() -> int:
    return 1

def work(x):
    pass

def use():
    f = lambda x=load(): work(x)
    f()
`})
	got := labels(byLocal(t, p, "use").Body)
	if len(got) != 2 || got[0] != "call:load" || !strings.HasPrefix(got[1], "call:use/lambda@") {
		t.Fatalf("events = %v, want load at creation, then the lambda call", got)
	}
	var lambda sequence.Callable
	for _, c := range p.Callables {
		if strings.HasPrefix(c.Local, "use/lambda@") {
			lambda = c
		}
	}
	if body := labels(lambda.Body); !slices.Equal(body, []string{"call:work"}) {
		t.Errorf("lambda body = %v, want only work", body)
	}
}

func TestPythonSequenceChainedComparisonShortCircuits(t *testing.T) {
	p := analyzePython(t, map[string]string{"a.py": `def a() -> int:
    return 1

def b() -> int:
    return 2

def c() -> int:
    return 3

def d() -> int:
    return 4

def use():
    a() < b() < c() < d()
`})
	body := byLocal(t, p, "use").Body
	if got, want := labels(body), []string{"call:a", "call:b", "opt:chained comparison: only when the previous comparison holds", "call:c", "opt:chained comparison: only when the previous comparison holds", "call:d"}; !slices.Equal(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
	if len(body) != 3 || len(body[2].Children) != 2 || body[2].Children[1].Kind != sequence.Opt {
		t.Errorf("each later operand must be nested in the region of the one before: %+v", body)
	}
}

// TestPythonSequenceNamespacePackageImports checks every import spelling of
// a module inside a package directory without __init__.py.
func TestPythonSequenceNamespacePackageImports(t *testing.T) {
	p := analyzePythonOnDisk(t, map[string]string{
		"pyproject.toml":          "",
		"app/services/billing.py": "def charge():\n    pass\n",
		"app/main.py":             "from app.services import billing\nfrom .services import billing as b2\nimport app.services.billing\nimport app.services as svc\n\ndef checkout():\n    billing.charge()\n    b2.charge()\n    app.services.billing.charge()\n    svc.billing.charge()\n",
	})
	var calls int
	for _, e := range flatten(byLocal(t, p, "checkout").Body) {
		if e.Kind != sequence.Call {
			continue
		}
		calls++
		if e.Dispatch != "direct" || !strings.HasSuffix(e.Target, "::app.services.billing.charge()") {
			t.Errorf("%s: dispatch=%s target=%s evidence=%q", e.Label, e.Dispatch, e.Target, e.Evidence)
		}
	}
	if calls != 4 {
		t.Fatalf("calls = %d, want 4", calls)
	}
}
