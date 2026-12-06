package typescript

import (
	"context"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/Mino829/umlgen/internal/sequence"
)

func runSequence(t *testing.T, files map[string]string) sequence.Program {
	t.Helper()
	root := filepath.FromSlash("/repo")
	project := newProject(root, files)
	var paths []string
	for path := range project.files {
		if ext := extension(path); ext == ".ts" || ext == ".tsx" {
			paths = append(paths, path)
		}
	}
	sort.Strings(paths)
	var sources []sequence.Source
	for _, path := range paths {
		sources = append(sources, sequence.Source{Path: path, Root: root, Content: []byte(project.files[path])})
	}
	program, err := analyzeSequence(context.Background(), sources, func(string) Files { return project })
	if err != nil {
		t.Fatal(err)
	}
	return program
}

func single(t *testing.T, source string) sequence.Program {
	t.Helper()
	return runSequence(t, map[string]string{"a.ts": source})
}

func byLocal(t *testing.T, program sequence.Program, local string) sequence.Callable {
	t.Helper()
	for _, c := range program.Callables {
		if c.Local == local {
			return c
		}
	}
	var locals []string
	for _, c := range program.Callables {
		locals = append(locals, c.Local)
	}
	t.Fatalf("no callable %q among %v (diagnostics %v)", local, locals, program.Diagnostics)
	return sequence.Callable{}
}

func flatten(events []sequence.Event) []sequence.Event {
	var all []sequence.Event
	for _, e := range events {
		all = append(all, e)
		all = append(all, flatten(e.Children)...)
		all = append(all, flatten(e.Else)...)
		for _, branch := range e.Branches {
			all = append(all, flatten(branch.Events)...)
		}
	}
	return all
}

// callNamed returns the first call or async event with the label.
func callNamed(t *testing.T, c sequence.Callable, label string) sequence.Event {
	t.Helper()
	for _, e := range flatten(c.Body) {
		if (e.Kind == sequence.Call || e.Kind == sequence.Async) && e.Label == label {
			return e
		}
	}
	t.Fatalf("%s has no call %q in %+v", c.Local, label, flatten(c.Body))
	return sequence.Event{}
}

func kindsOf(c sequence.Callable, kind sequence.Kind) []sequence.Event {
	var found []sequence.Event
	for _, e := range flatten(c.Body) {
		if e.Kind == kind {
			found = append(found, e)
		}
	}
	return found
}

func TestSequenceDispatchRules(t *testing.T) {
	type dispatchCase struct {
		name       string
		source     string
		entry      string
		label      string
		dispatch   string
		direct     bool
		candidates int
	}
	for _, tc := range []dispatchCase{
		{"const arrow", "const g = () => 1; function f() { g(); }", "f", "g", "direct", true, 0},
		{"let value", "let g = () => 1; function f() { g(); }", "f", "g", "function-value", false, 1},
		{"parameter", "function f(cb: () => void) { cb(); }", "f", "cb", "function-value", false, 0},
		{"public method on this", "class C { m() {} f() { this.m(); } } class D extends C { m() {} }", "C.f", "C.m", "virtual", false, 2},
		{"private method on this", "class C { private m() {} f() { this.m(); } }", "C.f", "C.m", "direct", true, 0},
		{"hash private method", "class C { #m() {} f() { this.#m(); } }", "C.f", "C.#m", "direct", true, 0},
		{"static through the class", "class C { static s() {} } function f() { C.s(); }", "f", "C.s", "direct", true, 0},
		{"static through this", "class C { static s() {} static f() { this.s(); } } class D extends C { static s() {} }", "C.f", "C.s", "virtual", false, 2},
		{"interface", "interface I { m(): void } class A implements I { m() {} } function f(i: I) { i.m(); }", "f", "I.m", "interface", false, 1},
		{"abstract member", "abstract class B { abstract m(): void; f() { this.m(); } } class D extends B { m() {} }", "B.f", "B.m", "virtual", false, 1},
		{"computed member", "function f(o: any, k: string) { o[k](); }", "f", "o[k]", "dynamic", false, 0},
		{"immediately invoked", "function f() { (() => {})(); }", "f", "(() => {})", "function-value", false, 0},
		{"generator", "function* g() {} function f() { g(); }", "f", "g", "generator", false, 1},
		{"dynamic import", "async function f() { await import('./x'); }", "f", "import", "dynamic-import", false, 0},
		{"external import", "import { x } from 'lodash'; function f() { x(); }", "f", "x", "external", false, 0},
		{"unbound name", "function f() { missing(); }", "f", "missing", "unresolved", false, 0},
		{"new C().m()", "class C { m() {} } function f() { new C().m(); }", "f", "C.m", "direct", true, 0},
		{"const initialized with new", "class C { m() {} } function f() { const c = new C(); c.m(); }", "f", "C.m", "direct", true, 0},
		{"let initialized with new", "class C { m() {} } function f() { let c = new C(); c.m(); }", "f", "C.m", "virtual", false, 1},
		{"private readonly field", "class C { m() {} } class U { private readonly c = new C(); f() { this.c.m(); } }", "U.f", "C.m", "direct", true, 0},
		{"hash readonly field", "class C { m() {} } class U { readonly #c = new C(); f() { this.#c.m(); } }", "U.f", "C.m", "direct", true, 0},
		{"field reassigned by the constructor", "class C { m() {} } class U { private readonly c = new C(); constructor(o: C) { this.c = o; } f() { this.c.m(); } }", "U.f", "C.m", "virtual", false, 1},
		{"public field", "class C { m() {} } class U { readonly c = new C(); f() { this.c.m(); } }", "U.f", "C.m", "virtual", false, 1},
		{"super method", "class B { m() {} } class D extends B { m() { super.m(); } }", "D.m", "B.m", "direct", true, 0},
		{"inherited constructor", "class B { constructor() {} } class D extends B {} function f() { new D(); }", "f", "new D", "direct", true, 0},
		{"mixin base", "declare function mixin(b: any): any; class B {} class D extends mixin(B) { f() { this.g(); } }", "D.f", "this.g", "unresolved", false, 0},
		{"unresolved base", "import { Ext } from 'lib'; class D extends Ext { f() { this.g(); } }", "D.f", "this.g", "unresolved", false, 0},
		{"arrow field", "class C { private readonly h = () => {}; f() { this.h(); } }", "C.f", "C.h", "direct", true, 0},
		{"public arrow field", "class C { h = () => {}; f() { this.h(); } }", "C.f", "this.h", "function-value", false, 1},
		{"promise callback", "async function load(): Promise<number> { return 1; } function cb(x: number) {} function f() { load().then(cb); }", "f", "load().then", "promise-callback", false, 1},
		{"awaited async", "async function load() {} async function f() { await load(); }", "f", "load", "direct", true, 0},
		{"local function", "function f() { g(); function g() {} }", "f", "f/g", "direct", true, 0},
		{"cyclic interface lookup", "interface A extends B, C {} interface B extends A, C {} interface C extends A, B {} function f(a: A) { a.x(); }", "f", "a.x", "unresolved", false, 0},
		{"local class shadows module class", "class Foo { m() {} } function f() { class Foo { m() {} } new Foo().m(); }", "f", "new Foo().m", "unresolved", false, 0},
		{"nested block var shadows module function", "function g() {} function h() {} function f(c: boolean) { if (c) { var g = h; } g(); }", "f", "g", "function-value", false, 0},
		{"for-of var shadows module function", "function g() {} function f(xs: (() => void)[]) { for (var g of xs) {} g(); }", "f", "g", "function-value", false, 0},
		{"nested callable var does not shadow", "function g() {} function f() { function inner() { var g = 1; } g(); }", "f", "g", "direct", true, 0},
		{"parameter shadows outer local function", "function f() { function g() {} function inner(g: () => void) { g(); } }", "f/inner", "g", "function-value", false, 0},
		{"block const shadows outer local function", "function f(other: () => void) { function g() {} { const g = other; g(); } }", "f", "g", "function-value", false, 0},
		{"shadowing parameter", "function g() {} function f(g: () => void) { g(); }", "f", "g", "function-value", false, 0},
		{"namespace function", "namespace NS { export function h() {} export function f() { h(); } }", "NS.f", "NS.h", "direct", true, 0},
		{"getter on this", "class C { get v() { return 1; } f() { return this.v; } }", "C.f", "C.v.get", "virtual", false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := byLocal(t, single(t, tc.source), tc.entry)
			e := callNamed(t, c, tc.label)
			if e.Dispatch != tc.dispatch || (e.Target != "") != tc.direct || len(e.Candidates) != tc.candidates {
				t.Fatalf("dispatch=%q target=%q candidates=%v, want %q direct=%v candidates=%d (%q)", e.Dispatch, e.Target, e.Candidates, tc.dispatch, tc.direct, tc.candidates, e.Evidence)
			}
		})
	}
}

func TestSequenceNewWithUnprovenConstructor(t *testing.T) {
	for _, tc := range []struct {
		name, body, entry, constructor string
	}{
		{"static this", `class C { constructor() {} m() {} static f() { new this().m(); } } class D extends C { constructor() { super(); } m() {} }`, "C.f", "new this"},
		{"mutable alias", `class C { constructor() {} m() {} } class D extends C { constructor() { super(); } m() {} } function f() { let K = C; K = D; new K().m(); }`, "f", "new K"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entry := byLocal(t, single(t, tc.body), tc.entry)
			ctor := callNamed(t, entry, tc.constructor)
			if ctor.Dispatch != "unresolved" || ctor.Target != "" {
				t.Fatalf("unproven constructor must not expand: %+v", ctor)
			}
			method := callNamed(t, entry, "C.m")
			if method.Dispatch != "virtual" || method.Target != "" || len(method.Candidates) != 2 {
				t.Fatalf("method on the constructed value must retain both candidates: %+v", method)
			}
		})
	}
}

func TestSequenceAsyncAndAwait(t *testing.T) {
	program := single(t, `async function load() {}
async function f(p: Promise<number>) { await load(); await p; load(); for await (const x of p) {} }`)
	f := byLocal(t, program, "f")
	calls := kindsOf(f, sequence.Async)
	if len(calls) != 2 || !calls[0].Await || calls[1].Await || calls[0].Target == "" {
		t.Fatalf("want an awaited and a plain async call with targets, got %+v", calls)
	}
	var notes int
	for _, n := range kindsOf(f, sequence.Note) {
		if n.Await {
			notes++
		}
	}
	if notes != 2 {
		t.Fatalf("await on a non-call and for await each add a note, got %d", notes)
	}
}

func TestSequenceResolvesImportsThroughTheClassDiagramLinker(t *testing.T) {
	program := runSequence(t, map[string]string{
		"package.json":          `{"name": "app"}`,
		"tsconfig.json":         `{"compilerOptions": {"baseUrl": ".", "paths": {"@lib/*": ["lib/*"]}}}`,
		"lib/util.ts":           "export function util() {}",
		"pkgs/dep/package.json": `{"name": "@acme/dep"}`,
		"pkgs/dep/index.ts":     "export function dep() {}",
		"barrel/index.ts":       "export * from './impl';",
		"barrel/impl.ts":        "export function viaBarrel() {}",
		"def.ts":                "export default function () {}",
		"named.ts":              "export default function named() {}",
		"ns.ts":                 "export namespace NS { export function inner() {} }",
		"main.ts": `import { util } from '@lib/util';
import { dep } from '@acme/dep';
import { viaBarrel } from './barrel';
import dflt from './def';
import other from './named';
import * as ns from './ns';
import { NS } from './ns';
export function f() { util(); dep(); viaBarrel(); dflt(); other(); ns.NS.inner(); NS.inner(); }`,
	})
	f := byLocal(t, program, "f")
	var targets []string
	for _, e := range f.Body {
		if e.Dispatch != "direct" || e.Target == "" {
			t.Fatalf("every import must bind directly: %+v", e)
		}
		targets = append(targets, e.Label)
	}
	want := "util dep viaBarrel default named NS.inner NS.inner"
	if strings.Join(targets, " ") != want {
		t.Fatalf("targets %q, want %q", strings.Join(targets, " "), want)
	}
}

func TestSequenceControlRegions(t *testing.T) {
	program := single(t, `function a() {} function b() {} function c() {} function d() {}
function f(x: any, o: any) {
  o?.m();
  x && a();
  x ?? b();
  switch (x) { case 1: a(); case 2: b(); break; case 3: case 4: c(); default: d(); }
  try { a(); } catch (e) { b(); } finally { c(); }
  d();
}`)
	f := byLocal(t, program, "f")
	var labels []string
	for _, e := range f.Body {
		labels = append(labels, string(e.Kind)+":"+e.Label)
	}
	got := strings.Join(labels, "|")
	for _, want := range []string{"opt:?. only when", "opt:short-circuit && right operand", "opt:short-circuit ?? right operand", "alt:switch (x)", "unsupported:try/catch/finally"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	if n := len(f.Body); n != 6 || f.Body[n-1].Label != "d" {
		t.Errorf("the IR keeps the call after the try barrier; the projector hides it: %s", got)
	}
	sw := kindsOf(f, sequence.Alt)[0]
	if !sw.Exhaustive || len(sw.Branches) != 4 || sw.Branches[2].Label != "case 3, case 4" {
		t.Fatalf("switch branches: %+v", sw.Branches)
	}
	var fall bool
	for _, n := range kindsOf(f, sequence.Note) {
		fall = fall || strings.Contains(n.Label, "falls through")
	}
	if !fall {
		t.Error("a case that ends without break must note the fall-through")
	}
	try := kindsOf(f, sequence.Unsupported)[0]
	if len(try.Branches) != 3 {
		t.Fatalf("try/catch/finally branches: %+v", try.Branches)
	}
}

func TestSequenceNestedOptionalChain(t *testing.T) {
	f := byLocal(t, single(t, `function f(o: any) { o?.b()?.c(); }`), "f")
	if len(f.Body) != 1 || f.Body[0].Kind != sequence.Opt {
		t.Fatalf("want one outer optional region: %+v", f.Body)
	}
	outer := f.Body[0].Children
	if len(outer) != 2 || outer[0].Kind != sequence.Call || outer[0].Label != "o?.b" || outer[1].Kind != sequence.Opt {
		t.Fatalf("want b() followed by an inner optional region: %+v", outer)
	}
	inner := outer[1].Children
	if len(inner) != 1 || inner[0].Kind != sequence.Call || inner[0].Label != "o?.b()?.c" {
		t.Fatalf("want c() only inside the inner optional region: %+v", inner)
	}
}

func TestSequenceAccessors(t *testing.T) {
	program := single(t, `class C { get v() { return 1; } set v(x: number) {} }
function f() { const c = new C(); c.v = 2; return c.v; }`)
	f := byLocal(t, program, "f")
	set, get := callNamed(t, f, "C.v.set"), callNamed(t, f, "C.v.get")
	if set.Dispatch != "direct" || get.Dispatch != "direct" {
		t.Fatalf("accessors of an exact receiver are direct: %+v %+v", set, get)
	}
}

func TestSequenceJSXOrder(t *testing.T) {
	program := runSequence(t, map[string]string{"v.tsx": `function Panel(p: { t: string }) { return <div>{p.t}</div>; }
function label(s: string) { return s; }
export function View() { return <Panel t={label('a')}><b>{label('b')}</b></Panel>; }`})
	view := byLocal(t, program, "View")
	var labels []string
	for _, e := range flatten(view.Body) {
		if e.Kind == sequence.Call {
			labels = append(labels, e.Label)
		}
	}
	if strings.Join(labels, " ") != "label label <Panel>" {
		t.Fatalf("props calls come before the component and intrinsic tags have no event: %v", labels)
	}
	if e := callNamed(t, view, "<Panel>"); e.Dispatch != "jsx-component" || len(e.Candidates) != 1 {
		t.Fatalf("component event: %+v", e)
	}
}

func TestSequenceSyntaxErrorKeepsOtherFiles(t *testing.T) {
	program := runSequence(t, map[string]string{"bad.ts": "function (", "good.ts": "export function ok() {}"})
	if len(program.Diagnostics) != 1 || !program.Diagnostics[0].Error || program.Diagnostics[0].Code != "syntax-error" {
		t.Fatalf("diagnostics: %+v", program.Diagnostics)
	}
	byLocal(t, program, "ok")
}

func TestSequenceCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := analyzeSequence(ctx, []sequence.Source{{Path: "/repo/a.ts", Root: "/repo", Content: []byte("function f() {}")}}, func(string) Files { return newProject("/repo", nil) }); err == nil {
		t.Fatal("a cancelled context must return its error")
	}
}

func TestSequenceIdentities(t *testing.T) {
	program := single(t, `class C { m(a: string, b?: number, ...r: boolean[]) { function inner() {} } get v() { return 1; } }
export default function () {}`)
	m := byLocal(t, program, "C.m")
	// The ID's context is the analysis root in the OS's path form.
	if m.Qualified != "repo/a.C.m" || m.Selector != "repo/a.C.m(string,number?,...boolean[])" || m.ID != filepath.FromSlash("/repo")+"::"+m.Selector || m.Participant != "repo/a.C" {
		t.Fatalf("identity: %+v", m)
	}
	if inner := byLocal(t, program, "C.m/inner"); inner.Qualified != "repo/a.C.m/inner" {
		t.Fatalf("nested identity: %+v", inner)
	}
	if getter := byLocal(t, program, "C.v.get"); getter.Name != "v.get" {
		t.Fatalf("getter name: %+v", getter)
	}
	if def := byLocal(t, program, "default"); def.Qualified != "repo/a.default" {
		t.Fatalf("default export: %+v", def)
	}
}
