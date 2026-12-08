package sequencego

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Mino829/umlgen/internal/sequence"
)

func selected(t *testing.T, files map[string]string) []sequence.Source {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.test/app\n\ngo 1.25\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var sources []sequence.Source
	for name, content := range files {
		sources = append(sources, sequence.Source{Path: filepath.Join(root, name), Root: root, Content: []byte(content)})
	}
	return sources
}

// namedTargets marks the selected files at rels as named targets, which
// build constraints do not exclude.
func namedTargets(sources []sequence.Source, rels ...string) []sequence.Source {
	for i := range sources {
		for _, rel := range rels {
			if strings.HasSuffix(sources[i].Path, string(filepath.Separator)+filepath.FromSlash(rel)) {
				sources[i].Named = true
			}
		}
	}
	return sources
}
func analyze(t *testing.T, sources []sequence.Source) sequence.Program {
	t.Helper()
	p, err := Analyze(context.Background(), sources)
	if err != nil {
		t.Fatal(err)
	}
	return p
}
func named(t *testing.T, p sequence.Program, name string) sequence.Callable {
	t.Helper()
	var matches []sequence.Callable
	for _, c := range p.Callables {
		if c.Name == name {
			matches = append(matches, c)
		}
	}
	if len(matches) != 1 {
		t.Fatalf("%s: got %d declarations", name, len(matches))
	}
	return matches[0]
}
func clean(t *testing.T, p sequence.Program) {
	t.Helper()
	for _, d := range p.Diagnostics {
		if d.Error {
			t.Errorf("unexpected diagnostic: %s: %s", d.Code, d.Message)
		}
	}
}
func walk(events []sequence.Event, fn func(sequence.Event)) {
	for _, e := range events {
		fn(e)
		walk(e.Children, fn)
		walk(e.Else, fn)
		for _, branch := range e.Branches {
			walk(branch.Events, fn)
		}
	}
}
func calls(events []sequence.Event) []sequence.Event {
	var result []sequence.Event
	walk(events, func(e sequence.Event) {
		if e.Kind == sequence.Call || e.Kind == sequence.Async || e.Kind == sequence.Defer {
			result = append(result, e)
		}
	})
	return result
}

func TestSemanticBindingsAcrossFilesAndSelectedImports(t *testing.T) {
	sources := selected(t, map[string]string{
		"main.go": `package app
import "example.test/app/local"
func Run() { var s Service; s.Handle(local.Value()); Generic[int](1); f := Helper; f(); { Helper := func() {}; Helper() }; Helper() }
`,
		"service.go": `package app
type Service struct{}
func (*Service) Handle(v int) {}
func Generic[T any](v T) T { return v }
func Helper() {}
`,
		"local/local.go": `package local
func Value() int { return 1 }
`,
	})
	p := analyze(t, sources)
	clean(t, p)
	run := named(t, p, "Run")
	events := calls(run.Body)
	if len(events) != 6 {
		t.Fatalf("calls = %#v", events)
	}
	if events[0].Target != named(t, p, "Value").ID || events[1].Target != named(t, p, "Handle").ID || events[2].Target != named(t, p, "Generic").ID {
		t.Fatalf("semantic direct bindings lost: %#v", events[:3])
	}
	if events[3].Dispatch != "function-value" || events[3].Target != "" {
		t.Fatalf("function value bound directly: %#v", events[3])
	}
	if events[4].Dispatch != "function-value" || events[4].Target != "" {
		t.Fatalf("shadowed literal variable bound to named function: %#v", events[4])
	}
	if events[5].Target != named(t, p, "Helper").ID {
		t.Fatalf("outer binding not restored: %#v", events[5])
	}
	if !strings.Contains(named(t, p, "Handle").Selector, ".(*Service).Handle(int)") {
		t.Fatalf("pointer method selector: %s", named(t, p, "Handle").Selector)
	}
	// Input ordering cannot affect identities, candidates, locations or diagnostics.
	for i, j := 0, len(sources)-1; i < j; i, j = i+1, j-1 {
		sources[i], sources[j] = sources[j], sources[i]
	}
	if other := analyze(t, sources); !reflect.DeepEqual(p, other) {
		t.Fatal("analysis depends on source iteration order")
	}
}

func TestUnloadedImportTypesKeepSourceSpelling(t *testing.T) {
	sources := selected(t, map[string]string{
		"engine.go": `package app
import (
	"net"
	"net/http"
	mp "mime/multipart"
	"github.com/ext/render"
)
type Engine struct{}
func (*Engine) RunListener(listener net.Listener) error { return nil }
func (*Engine) Save(file *mp.FileHeader, dst string, rest ...render.Render) (map[string][]*net.TCPConn, error) { return nil, nil }
func Serve(w http.ResponseWriter, n int) { _ = func(c chan<- net.Conn, xs [2]render.Render) {} }
func Wrap(s struct{ Listener net.Listener; render.Render }, i interface{ Accept(c net.Conn) error; render.Render }, c chan (<-chan net.Conn), f func(net.Conn, int) (net.Addr, error)) {}
`,
		"mixed.go": `package app
import (
	"crypto/sha256"
	"net"
	k "example.test/app/keys"
)
func Mixed(v map[k.ID]net.Listener, id k.ID) {}
func Digest(digest [sha256.Size]byte) {}
`,
		"keys/keys.go": "package keys\ntype ID string\n",
	})
	p := analyze(t, sources)
	want := map[string]string{
		"RunListener": "example.test/app.(*Engine).RunListener(net.Listener)",
		"Save":        "example.test/app.(*Engine).Save(*mp.FileHeader,string,...render.Render)",
		"Serve":       "example.test/app.Serve(http.ResponseWriter,int)",
		"Wrap":        "example.test/app.Wrap(struct{Listener net.Listener; render.Render},interface{Accept(c net.Conn) error; render.Render},chan (<-chan net.Conn),func(net.Conn, int) (net.Addr, error))",
		"Mixed":       "example.test/app.Mixed(map[k.ID]net.Listener,example.test/app/keys.ID)",
		"Digest":      "example.test/app.Digest([sha256.Size]byte)",
	}
	for name, selector := range want {
		if got := named(t, p, name).Selector; got != selector {
			t.Errorf("%s selector = %s, want %s", name, got, selector)
		}
		if entry, err := sequence.Select(p, selector); err != nil || entry.Name != name {
			t.Errorf("select %s by source signature: %v %v", name, entry.ID, err)
		}
	}
	if got := named(t, p, "Save").Returns; got != "map[string][]*net.TCPConn, error" {
		t.Errorf("Save returns = %s", got)
	}
	if got := named(t, p, "func").Selector; !strings.HasSuffix(got, "(chan<- net.Conn,[2]render.Render)") {
		t.Errorf("literal selector = %s", got)
	}
	for _, c := range p.Callables {
		if strings.Contains(c.ID+c.Returns, "invalid type") {
			t.Errorf("unresolved type leaked: %s -> %s", c.ID, c.Returns)
		}
	}
	if _, err := AnalyzeActivity(context.Background(), sources, "example.test/app.(*Engine).Save(*mp.FileHeader,string,...render.Render)", 500); err != nil {
		t.Fatalf("activity function by source signature: %v", err)
	}
}

func TestReceiverArgumentsAndLiteralBodies(t *testing.T) {
	p := analyze(t, selected(t, map[string]string{"a.go": `package app
type S struct{}
func receiver() *S { return nil }
func argument() int { return 1 }
func (*S) Method(int) {}
func inner() {}
func Run() { receiver().Method(argument()); literal := func() { inner() }; _ = literal; func() { inner() }() }
`}))
	clean(t, p)
	events := calls(named(t, p, "Run").Body)
	if len(events) != 4 {
		t.Fatalf("literal body executed on creation: %#v", events)
	}
	for i, name := range []string{"receiver", "argument", "Method"} {
		if events[i].Target != named(t, p, name).ID {
			t.Fatalf("evaluation order %d: %#v", i, events)
		}
	}
	var target *sequence.Callable
	for i := range p.Callables {
		if p.Callables[i].ID == events[3].Target {
			target = &p.Callables[i]
		}
	}
	if target == nil || target.Name != "func" || len(calls(target.Body)) != 1 {
		t.Fatalf("immediate literal not represented as separate direct body: %#v", events[3])
	}
}

func TestDynamicInterfaceAndFunctionAlternatives(t *testing.T) {
	p := analyze(t, selected(t, map[string]string{"a.go": `package app
type I interface { M(int) }
type A struct{}
type B struct{}
func (*A) M(int) {}
func (B) M(int) {}
func known(int) {}
func Generic[T any](v T) {}
func Run(i I, f func(int)) { i.M(1); f(1); g := Generic[int]; g(1) }
`}))
	clean(t, p)
	events := calls(named(t, p, "Run").Body)
	if len(events) != 3 || events[0].Dispatch != "interface" || events[0].Target != "" || len(events[0].Candidates) != 2 {
		t.Fatalf("interface alternatives = %#v", events)
	}
	for _, e := range events {
		if e.Target != "" {
			t.Fatalf("dynamic dispatch acquired synchronous target: %#v", e)
		}
	}
	if events[1].Dispatch != "function-value" || len(events[1].Candidates) < 1 {
		t.Fatalf("missing function alternatives: %#v", events[1])
	}
	generic := named(t, p, "Generic").ID
	found := false
	for _, id := range events[2].Candidates {
		if id == generic {
			found = true
		}
	}
	if !found {
		t.Fatalf("compiler-instantiated generic candidate missing: %#v", events[2])
	}
}

// Candidate lookup must not rescan the package per call (or per file): 2,000
// functions with 6,000 dynamic calls finish far inside the 30s default
// analysis deadline, with every alternative still reported.
func TestDynamicAlternativesScaleWithPackageSize(t *testing.T) {
	files := map[string]string{"store.go": "package app\ntype Store interface { Get(int) int; Put(int) }\n"}
	for i := range 40 {
		var source strings.Builder
		fmt.Fprintf(&source, "package app\ntype T%02d struct{ v int }\nfunc (t *T%02d) Get(k int) int { return t.v + k }\nfunc (t T%02d) Put(int) {}\n", i, i, i)
		for j := range 50 {
			fmt.Fprintf(&source, "func F%02d_%02d(s Store, fn func(int) int) { s.Put(fn(s.Get(%d))) }\n", i, j, j)
		}
		files[fmt.Sprintf("f%02d.go", i)] = source.String()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	p, err := Analyze(ctx, selected(t, files))
	if err != nil {
		t.Fatal(err)
	}
	clean(t, p)
	want := map[string][]string{}
	for _, c := range p.Callables {
		want[c.Name] = append(want[c.Name], c.ID)
	}
	if len(want["Get"]) != 40 || len(want["Put"]) != 40 {
		t.Fatalf("implementations = %d Get, %d Put", len(want["Get"]), len(want["Put"]))
	}
	dispatched := 0
	for _, c := range p.Callables {
		for _, e := range calls(c.Body) {
			var expected []string
			switch e.Label {
			case "s.Get", "fn":
				expected = want["Get"]
			case "s.Put":
				expected = want["Put"]
			default:
				t.Fatalf("unexpected call %#v", e)
			}
			if !reflect.DeepEqual(e.Candidates, expected) {
				t.Fatalf("%s %s candidates = %v, want %v", c.Name, e.Label, e.Candidates, expected)
			}
			dispatched++
		}
	}
	if dispatched != 40*50*3 {
		t.Fatalf("dynamic calls = %d", dispatched)
	}
}

func TestStructuredBranchesLoopsShortCircuitAndTermination(t *testing.T) {
	p := analyze(t, selected(t, map[string]string{"a.go": `package app
func test() bool { return true }
func next() {}
func start() {}
func Run() { if test() && test() { next() } else { start() }; for start(); test(); next() { if test() { return }; start() }; switch test() { case test(): next(); default: return }; return; next() }
`}))
	clean(t, p)
	body := named(t, p, "Run").Body
	if len(body) != 9 {
		t.Fatalf("unexpected root regions: %#v", body)
	}
	if body[0].Kind != sequence.Call || body[1].Kind != sequence.Opt || len(body[1].Children) != 1 || body[2].Kind != sequence.Alt {
		t.Fatalf("short circuit flattened: %#v", body)
	}
	if len(body[2].Children) != 1 || len(body[2].Else) != 1 {
		t.Fatal("if branches missing")
	}
	if body[3].Target != named(t, p, "start").ID || body[4].Kind != sequence.Loop || body[4].Children[0].Target != named(t, p, "test").ID {
		t.Fatalf("loop condition/init placement: %#v", body)
	}
	if body[6].Kind != sequence.Opt || body[7].Kind != sequence.Alt || len(body[7].Branches) != 2 || !body[7].Exhaustive {
		t.Fatalf("switch alternatives flattened: %#v", body)
	}
	if body[len(body)-1].Kind != sequence.Return {
		t.Fatal("return did not terminate root block")
	}
}

func TestAsyncDeferChannelsSelectAndControlBarriers(t *testing.T) {
	p := analyze(t, selected(t, map[string]string{"a.go": `package app
func value() int { return 1 }
func channel() chan int { return nil }
func work(int) {}
func Run() { go work(value()); defer work(value()); channel() <- value(); x := <-channel(); _ = x; select {case channel() <- value(): work(1); case x := <-channel(): work(x); default: work(0)}; for { break; work(2) }; work(3) }
`}))
	cleanErrors := 0
	for _, d := range p.Diagnostics {
		if d.Error && d.Code != "unsupported" {
			t.Errorf("unexpected diagnostic: %s", d.Message)
		}
		if d.Code == "unsupported" {
			cleanErrors++
		}
	}
	if cleanErrors != 1 {
		t.Fatalf("break barrier diagnostics = %d", cleanErrors)
	}
	body := named(t, p, "Run").Body
	if body[0].Kind != sequence.Call || body[1].Kind != sequence.Async || body[2].Kind != sequence.Call || body[3].Kind != sequence.Defer {
		t.Fatalf("launch/registration evaluation order: %#v", body)
	}
	for _, i := range []int{1, 3} {
		if len(body[i].Children) != 0 {
			t.Fatal("async/defer contains synchronous body")
		}
	}
	var selectEvent *sequence.Event
	for i := range body {
		if body[i].Kind == sequence.Alt {
			selectEvent = &body[i]
		}
	}
	if selectEvent == nil || len(selectEvent.Branches) != 3 {
		t.Fatalf("select branches missing: %#v", body)
	}
	if selectEvent.Branches[0].Events[0].Kind != sequence.Send || selectEvent.Branches[1].Events[0].Kind != sequence.Receive {
		t.Fatalf("select operations not conditional: %#v", selectEvent)
	}
	var loop sequence.Event
	for _, e := range body {
		if e.Kind == sequence.Loop {
			loop = e
		}
	}
	if len(loop.Children) != 1 || loop.Children[0].Kind != sequence.Unsupported {
		t.Fatalf("calls past control barrier leaked: %#v", loop)
	}
}

func TestSnapshotsLocationsInitAndErrors(t *testing.T) {
	sources := selected(t, map[string]string{"a.go": `package app
import "missing.test/go-dependency/v2"
import "unsafe"
func init() {}
func init() {}
func local() {}
func Run() { /* é */ local(); dependency.Nope(); _ = unsafe.Sizeof(0) }
`})
	p := analyze(t, sources)
	run := named(t, p, "Run")
	var localCall sequence.Event
	for _, e := range calls(run.Body) {
		if e.Target == named(t, p, "local").ID {
			localCall = e
		}
	}
	if localCall.Target == "" {
		t.Fatal("external import error erased valid local binding")
	}
	captured := sources[0].Content[localCall.Span.Start.Offset:localCall.Span.End.Offset]
	if string(captured) != "local()" || localCall.Span.Start.Line != 7 {
		t.Fatalf("snapshot position wrong: %q %#v", captured, localCall.Span)
	}
	lineStart := strings.LastIndex(string(sources[0].Content[:localCall.Span.Start.Offset]), "\n") + 1
	if localCall.Span.Start.Column != localCall.Span.Start.Offset-lineStart+1 {
		t.Fatal("column is not a byte column")
	}
	hash := sha256.Sum256(sources[0].Content)
	if p.Files[0].Hash != fmt.Sprintf("%x", hash) {
		t.Fatal("snapshot hash mismatch")
	}
	count, ids := 0, map[string]bool{}
	for _, c := range p.Callables {
		if c.Name == "init" {
			count++
			ids[c.ID] = true
		}
	}
	if count != 2 || len(ids) != 2 {
		t.Fatal("init declarations collapsed")
	}
	boundary := false
	for _, d := range p.Diagnostics {
		if d.Error {
			t.Fatalf("unloaded import reported as analysis failure: %#v", d)
		}
		boundary = boundary || d.Code == "unloaded-import" && strings.Contains(d.Message, "missing.test/go-dependency/v2") && d.Span.Start.Line == 2
	}
	if !boundary {
		t.Fatalf("missing unloaded-import boundary diagnostic: %#v", p.Diagnostics)
	}
	external := false
	for _, e := range calls(run.Body) {
		external = external || e.Dispatch == "external" && e.Label == "missing.test/go-dependency/v2.Nope"
	}
	if !external {
		t.Fatalf("call into unloaded import not drawn as external: %#v", calls(run.Body))
	}
	if other := analyze(t, sources); !reflect.DeepEqual(p, other) {
		t.Fatal("error diagnostics are nondeterministic")
	}
}

const unloadedImportsFixture = `package app
import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"example.test/app/api"
	"github.com/acme/kit"
	"gopkg.in/yaml.v3"
)
type Server struct {
	client *http.Client
	log    kit.Logger
	http.Handler
}
type Named interface{ fmt.Stringer }
func (s *Server) Serve(ctx context.Context, url string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("request: %w", err)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	for _, part := range strings.Split(url, "/") {
		s.log.Info(part)
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}
	switch e := err.(type) {
	case *kit.Error:
		return e
	}
	_ = &http.Server{Addr: url}
	api.Client().CloseIdleConnections()
	local()
	_, _ = yaml.Marshal(url)
	return errors.New("done")
}
func local() {}
`

func TestUnloadedImportsAreExternalNotFailures(t *testing.T) {
	p := analyze(t, selected(t, map[string]string{
		"app.go":     unloadedImportsFixture,
		"api/api.go": "package api\nimport \"net/http\"\nfunc Client() *http.Client { return http.DefaultClient }\n",
	}))
	clean(t, p)
	var boundaries []sequence.Diagnostic
	for _, d := range p.Diagnostics {
		if d.Code == "unloaded-import" {
			boundaries = append(boundaries, d)
		}
	}
	if len(boundaries) != 1 || !strings.HasSuffix(boundaries[0].Message, "(7); calls into them are external: context, errors, fmt, github.com/acme/kit, gopkg.in/yaml.v3, net/http, strings") {
		t.Fatalf("unloaded imports not summarized once: %#v", boundaries)
	}
	labels := map[string]string{}
	for _, e := range calls(named(t, p, "Serve").Body) {
		labels[e.Label] = e.Dispatch
	}
	for _, label := range []string{"net/http.NewRequestWithContext", "fmt.Errorf", "s.client.Do", "resp.Body.Close", "strings.Split", "s.log.Info", "ctx.Err", "api.Client().CloseIdleConnections", "gopkg.in/yaml.v3.Marshal", "errors.New"} {
		if labels[label] != "external" {
			t.Errorf("%s: dispatch %q, want external (calls %v)", label, labels[label], labels)
		}
	}
	for label, dispatch := range labels {
		if dispatch == "unresolved" {
			t.Errorf("%s left unresolved", label)
		}
	}
	if labels[named(t, p, "local").Selector] != "direct" || labels[named(t, p, "Client").Selector] != "direct" {
		t.Errorf("selected calls lost their binding: %v", labels)
	}
	g, err := AnalyzeActivity(context.Background(), selected(t, map[string]string{"app.go": unloadedImportsFixture}), "Serve", 500)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range g.Diagnostics {
		if d.Error {
			t.Errorf("activity failure from unloaded import: %s: %s", d.Code, d.Message)
		}
	}
}

func TestGenuineErrorsBesideUnloadedImportsStayFailures(t *testing.T) {
	p := analyze(t, selected(t, map[string]string{"app.go": `package app
import "strings"
type Local struct{}
func Run(l Local) { _ = strings.ToUpper(undefinedName); Missing(); l.Nope() }
`}))
	codes := map[string]int{}
	for _, d := range p.Diagnostics {
		if d.Error {
			codes[d.Code]++
		}
	}
	if codes["type-error"] < 3 || codes["unresolved-call"] != 2 {
		t.Fatalf("genuine selected-source errors hidden: %#v", p.Diagnostics)
	}
}

const unloadedImportFormsHeader = `package app
import (
	"net/http"

	"github.com/charmbracelet/bubbletea"
	. "fmt"
)
type Writer interface{ http.ResponseWriter }
type Server struct{ http.Handler }
type Local struct{}
`

func TestUnloadedImportFormsAndPromotedMembers(t *testing.T) {
	p := analyze(t, selected(t, map[string]string{"app.go": unloadedImportFormsHeader + `func Run(w Writer, s *Server) {
	w.Header().Set("a", "b")
	s.ServeHTTP(w, nil)
	_ = tea.NewProgram(nil)
	Println("x")
}
`}))
	clean(t, p)
	labels := map[string]string{}
	for _, e := range calls(named(t, p, "Run").Body) {
		labels[e.Label] = e.Dispatch
	}
	for _, label := range []string{"w.Header().Set", "s.ServeHTTP", "github.com/charmbracelet/bubbletea.NewProgram", "fmt.Println"} {
		if labels[label] != "external" {
			t.Errorf("%s: dispatch %q, want external (calls %v)", label, labels[label], labels)
		}
	}

	// Beside the same import forms, names the selection must define stay
	// failures: a lowercase name a dot import cannot supply, an unexported
	// member that no unloaded embedding can promote, a missing member of a
	// fully known local type, and a qualifier while every non-standard import
	// is referenced by its own name.
	p = analyze(t, selected(t, map[string]string{"app.go": unloadedImportFormsHeader + `func Run(s *Server, l Local) {
	_ = bubbletea.NewProgram(nil)
	missing()
	s.serve()
	l.Header()
	cfg.Load()
}
`}))
	var errors []string
	for _, d := range p.Diagnostics {
		if d.Error && d.Code == "type-error" {
			errors = append(errors, d.Message)
		}
	}
	want := []string{"undefined: missing", "s.serve undefined", "l.Header undefined", "undefined: cfg"}
	if len(errors) != len(want) {
		t.Fatalf("genuine errors beside unloaded import forms: got %q, want %q", errors, want)
	}
	for i, message := range want {
		if !strings.HasPrefix(errors[i], message) {
			t.Errorf("error %d: got %q, want prefix %q", i, errors[i], message)
		}
	}
}

func TestUnloadedEmbeddingSatisfiesInterfaces(t *testing.T) {
	p := analyze(t, selected(t, map[string]string{"app.go": `package app
import "io"
type Reader interface{ io.Reader }
type Source struct{ io.Reader }
func Adapt(r Reader) interface{ Read([]byte) (int, error) } { return r }
func Wrap(s *Source) interface{ Read([]byte) (int, error) } { return s }
`}))
	clean(t, p)

	p = analyze(t, selected(t, map[string]string{"app.go": `package app
import "io"
type Reader interface{ io.Reader }
type Local struct{}
func Adapt(r Reader) interface{ read() } { return r }
func Wrap(l Local) interface{ Read([]byte) (int, error) } { return l }
`}))
	var errors []string
	for _, d := range p.Diagnostics {
		if d.Error && d.Code == "type-error" {
			errors = append(errors, d.Message)
		}
	}
	if len(errors) != 2 || !strings.Contains(errors[0], "missing method read") || !strings.Contains(errors[1], "missing method Read") {
		t.Fatalf("missing methods no unloaded embedding can supply hidden: %q", errors)
	}
}

func TestUnloadedImportBindsOneQualifier(t *testing.T) {
	source := func(body string) string {
		return "package app\nimport \"github.com/charmbracelet/bubbletea\"\nfunc Run() { " + body + " }\n"
	}
	p := analyze(t, selected(t, map[string]string{"app.go": source("_ = tea.NewProgram(nil); _ = tea.Quit")}))
	clean(t, p)

	p = analyze(t, selected(t, map[string]string{"app.go": source("_ = tea.NewProgram(nil); helper.Run()")}))
	var errors []string
	for _, d := range p.Diagnostics {
		if d.Error && d.Code == "type-error" {
			errors = append(errors, d.Message)
		}
	}
	if !reflect.DeepEqual(errors, []string{"undefined: tea", "undefined: helper"}) {
		t.Fatalf("two qualifiers accepted for one import: %q", errors)
	}
}

func TestParseRecoveryCancellationAndImportCycles(t *testing.T) {
	t.Run("parse", func(t *testing.T) {
		p := analyze(t, selected(t, map[string]string{"a.go": "package app\nfunc Good() {}\nfunc Broken( {\n"}))
		found := false
		for _, d := range p.Diagnostics {
			found = found || d.Code == "parse-error"
		}
		if !found {
			t.Fatal("missing parser diagnostic")
		}
		named(t, p, "Good")
	})
	t.Run("cancel", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := Analyze(ctx, selected(t, map[string]string{"a.go": "package app"})); err != context.Canceled {
			t.Fatalf("cancellation = %v", err)
		}
	})
	t.Run("cycle", func(t *testing.T) {
		p := analyze(t, selected(t, map[string]string{"a/a.go": "package a\nimport \"example.test/app/b\"\nfunc A() { b.B() }", "b/b.go": "package b\nimport \"example.test/app/a\"\nfunc B() { a.A() }"}))
		found := false
		for _, d := range p.Diagnostics {
			found = found || strings.Contains(d.Message, "import cycle")
		}
		if !found {
			t.Fatalf("missing cycle diagnostic: %#v", p.Diagnostics)
		}
	})
}

func TestUnsafeConstantsDoNotEvaluateOperandsAndBodylessIsNotEntry(t *testing.T) {
	p := analyze(t, selected(t, map[string]string{"a.go": `package app
import "unsafe"
func operand() int { return 1 }
func assembly()
func Run() { _ = unsafe.Sizeof(operand()); assembly() }
`}))
	clean(t, p)
	for _, c := range p.Callables {
		if c.Name == "assembly" {
			t.Fatal("bodyless declaration exposed as entry")
		}
	}
	events := calls(named(t, p, "Run").Body)
	if len(events) != 1 || events[0].Dispatch != "external" || events[0].Target != "" {
		t.Fatalf("constant operand evaluated or assembly body fabricated: %#v", events)
	}
}

func TestMethodExpressionsAndGenericReceiversUseDeclarationIDs(t *testing.T) {
	p := analyze(t, selected(t, map[string]string{"a.go": `package app
type Box[T any] struct{}
func (*Box[T]) Put(T) {}
func Run() { b := &Box[int]{}; b.Put(1); f := (*Box[int]).Put; f(b, 2) }
`}))
	clean(t, p)
	method := named(t, p, "Put")
	events := calls(named(t, p, "Run").Body)
	if len(events) != 2 || events[0].Target != method.ID || events[1].Dispatch != "function-value" || events[1].Target != "" {
		t.Fatalf("generic method binding = %#v", events)
	}
	found := false
	for _, id := range events[1].Candidates {
		found = found || id == method.ID
	}
	if !found {
		t.Fatalf("method expression alternative omitted: %#v", events[1])
	}
}

func TestParserDamagedRegionsDoNotExposeNestedCallables(t *testing.T) {
	for _, damaged := range []string{
		"func Broken() { saved := func() { Local() }; _ = saved; Local( }\n",
		"var Broken = func() { saved := func() { Local() }; _ = saved; Local( }\n",
		"var Broken = func() { saved := func() { Local() }; _ = saved\n",
		"var Broken = (func() { saved := func() { Local() }; _ = saved\n",
	} {
		p := analyze(t, selected(t, map[string]string{"flow.go": "package app\nfunc Local() {}\nfunc Good() { Local() }\n" + damaged}))
		for _, callable := range p.Callables {
			if callable.Name != "Good" && callable.Name != "Local" {
				t.Fatalf("parser-damaged source leaked a callable: %s", callable.Selector)
			}
		}
		good := named(t, p, "Good")
		events := calls(good.Body)
		if len(events) != 1 || events[0].Target != named(t, p, "Local").ID {
			t.Fatalf("parser damage erased a valid sibling binding: %#v", events)
		}
	}
}

func TestEmbeddedInterfacePromotedMethodIsDynamic(t *testing.T) {
	p := analyze(t, selected(t, map[string]string{"a.go": `package app
type Store interface { Get() int }
type mem struct{}
func (mem) Get() int { return 1 }
type Logged struct{ Store }
type Wrapped struct{ *Logged }
func (Logged) Put() {}
func Run(l Logged, w Wrapped) { l.Get(); w.Get(); l.Put() }
`}))
	clean(t, p)
	impl := named(t, p, "Get").ID
	events := calls(named(t, p, "Run").Body)
	if len(events) != 3 {
		t.Fatalf("calls = %#v", events)
	}
	for _, e := range events[:2] {
		if e.Dispatch != "interface" || e.Target != "" || !reflect.DeepEqual(e.Candidates, []string{impl}) {
			t.Fatalf("promoted interface method dispatch = %#v", e)
		}
	}
	if events[2].Dispatch != "direct" || events[2].Target != named(t, p, "Put").ID {
		t.Fatalf("concrete method lost direct dispatch: %#v", events[2])
	}
}

func TestValueAndPointerReceiversShareParticipant(t *testing.T) {
	p := analyze(t, selected(t, map[string]string{"a.go": `package app
type T struct{}
func (T) A() {}
func (*T) B() {}
type Box[E any] struct{}
func (Box[E]) Get() {}
func (*Box[V]) Put() {}
`}))
	clean(t, p)
	a, b := named(t, p, "A"), named(t, p, "B")
	if a.Participant != b.Participant || strings.Contains(a.Participant, "*") || !strings.HasSuffix(a.Participant, "::example.test/app.T") {
		t.Fatalf("receiver participants = %q, %q", a.Participant, b.Participant)
	}
	if a.Qualified != "example.test/app.(T).A" || b.Qualified != "example.test/app.(*T).B" {
		t.Fatalf("qualified names lost receiver form: %q, %q", a.Qualified, b.Qualified)
	}
	get, put := named(t, p, "Get"), named(t, p, "Put")
	if get.Participant != put.Participant || !strings.HasSuffix(get.Participant, "::example.test/app.Box") {
		t.Fatalf("generic receiver participants = %q, %q", get.Participant, put.Participant)
	}
}

func TestMainPackageBesideLibraryDoesNotShadowImport(t *testing.T) {
	p := analyze(t, namedTargets(selected(t, map[string]string{
		"lib/lib.go": "package lib\nfunc F() {}\n",
		"lib/gen.go": "//go:build ignore\n\npackage main\nfunc main() {}\n",
		"app.go":     "package app\nimport \"example.test/app/lib\"\nfunc Run() { lib.F() }\n",
	}), "lib/gen.go"))
	clean(t, p)
	events := calls(named(t, p, "Run").Body)
	if len(events) != 1 || events[0].Dispatch != "direct" || events[0].Target != named(t, p, "F").ID {
		t.Fatalf("import beside main package = %#v", events)
	}
}

func TestMainPackageBesideLibraryKeepsDistinctCallables(t *testing.T) {
	sources := namedTargets(selected(t, map[string]string{
		"lib/lib.go": "package lib\nfunc libOnly() {}\nfunc helper() { libOnly() }\nfunc Use() { helper() }\n",
		"lib/gen.go": "//go:build ignore\n\npackage main\nfunc genOnly() {}\nfunc helper() { genOnly() }\nfunc main() { helper() }\n",
	}), "lib/gen.go")
	p := analyze(t, sources)
	clean(t, p)
	byID := map[string]sequence.Callable{}
	for _, c := range p.Callables {
		byID[c.ID] = c
	}
	expanded := func(entry string) string {
		outer := calls(named(t, p, entry).Body)
		if len(outer) != 1 {
			t.Fatalf("%s calls = %#v", entry, outer)
		}
		inner := calls(byID[outer[0].Target].Body)
		if len(inner) != 1 {
			t.Fatalf("%s helper calls = %#v", entry, inner)
		}
		return byID[inner[0].Target].Name
	}
	if got := expanded("Use"); got != "libOnly" {
		t.Fatalf("library helper expanded to %q", got)
	}
	if got := expanded("main"); got != "genOnly" {
		t.Fatalf("main helper expanded to %q", got)
	}
	root := sources[0].Root
	if use, main := named(t, p, "Use"), named(t, p, "main"); use.ID != root+"::example.test/app/lib.Use()" || main.ID != root+"#main::example.test/app/lib.main()" {
		t.Fatalf("package IDs = %q, %q", use.ID, main.ID)
	}
	if _, err := sequence.Select(p, "helper"); !errors.Is(err, sequence.ErrAmbiguousEntry) {
		t.Fatalf("same-named helpers selected silently: %v", err)
	}
}

// typeErrors lists the messages of the type errors in p.
func typeErrors(p sequence.Program) []string {
	var errors []string
	for _, d := range p.Diagnostics {
		if d.Error && d.Code == "type-error" {
			errors = append(errors, d.Message)
		}
	}
	return errors
}

func TestBuildConstraintsSelectFilesLikeTheGoCommand(t *testing.T) {
	other := "windows"
	if runtime.GOOS == other {
		other = "linux"
	}
	p := analyze(t, selected(t, map[string]string{
		"app.go":                             "package app\nfunc Run() { platform(); codec() }\n",
		"app_" + runtime.GOOS + ".go":        "package app\nfunc platform() {}\n",
		"app_" + other + ".go":               "package app\nfunc platform() {}\n",
		"app_" + runtime.GOARCH + "_test.go": "package app\n",
		"codec.go":                           "//go:build !fast\n\npackage app\nfunc codec() {}\n",
		"codec_fast.go":                      "//go:build fast\n\npackage app\nfunc codec() {}\n",
		"codec_legacy.go":                    "// +build ignore\n\npackage app\nfunc codec() {}\n",
		"codec_cgo.go":                       "package app\nimport \"C\"\nfunc codec() {}\n",
	}))
	clean(t, p)
	var excluded []sequence.Diagnostic
	for _, d := range p.Diagnostics {
		if d.Code == "build-constraints" {
			excluded = append(excluded, d)
		}
	}
	// The _test.go file matches the build context; the CLI never selects it.
	if len(excluded) != 1 || !strings.Contains(excluded[0].Message, ": 4 files: app_"+other+".go, codec_cgo.go, codec_fast.go, codec_legacy.go") {
		t.Fatalf("excluded files not reported once: %#v", excluded)
	}
	if len(p.Files) != 4 {
		t.Fatalf("selected files = %#v", p.Files)
	}
	for _, e := range calls(named(t, p, "Run").Body) {
		if e.Dispatch != "direct" {
			t.Errorf("%s: dispatch %q, want direct", e.Label, e.Dispatch)
		}
	}

	// A file named as a target is kept, as `go run gen.go` keeps it.
	p = analyze(t, namedTargets(selected(t, map[string]string{"gen.go": "//go:build ignore\n\npackage main\nfunc main() {}\n"}), "gen.go"))
	clean(t, p)
	named(t, p, "main")
	for _, d := range p.Diagnostics {
		if d.Code == "build-constraints" {
			t.Fatalf("named target excluded: %#v", d)
		}
	}
}

func TestUnloadedImportNameIsConsistentAcrossFiles(t *testing.T) {
	source := func(name, body string) string {
		return "package app\nimport \"github.com/charmbracelet/bubbletea\"\nfunc " + name + "() { " + body + " }\n"
	}
	p := analyze(t, selected(t, map[string]string{"a.go": source("A", "_ = tea.NewProgram(nil)"), "b.go": source("B", "_ = tea.Quit()")}))
	clean(t, p)
	for _, e := range calls(named(t, p, "B").Body) {
		if e.Dispatch != "external" || e.Label != "github.com/charmbracelet/bubbletea.Quit" {
			t.Errorf("qualified call = %s %q", e.Dispatch, e.Label)
		}
	}

	// One import path cannot declare both tea and helper.
	p = analyze(t, selected(t, map[string]string{"a.go": source("A", "_ = tea.NewProgram(nil)"), "b.go": source("B", "helper.Run()")}))
	if errors := typeErrors(p); !reflect.DeepEqual(errors, []string{"undefined: tea", "undefined: helper"}) {
		t.Fatalf("conflicting qualifiers across files accepted: %q", errors)
	}
}

func TestUnloadedImportNameBesideSameNamedDeclaration(t *testing.T) {
	p := analyze(t, selected(t, map[string]string{"app.go": `package app
import "github.com/charmbracelet/bubbletea"
func bubbletea() {}
func Run() { _ = tea.NewProgram(nil); bubbletea() }
`}))
	clean(t, p)
	run := calls(named(t, p, "Run").Body)
	if len(run) != 2 || run[0].Dispatch != "external" || run[0].Label != "github.com/charmbracelet/bubbletea.NewProgram" || run[1].Dispatch != "direct" || run[1].Target != named(t, p, "bubbletea").ID {
		t.Fatalf("calls beside a same-named declaration = %#v", run)
	}

	// Without another name for the import, the declaration conflicts.
	p = analyze(t, selected(t, map[string]string{"app.go": `package app
import "github.com/charmbracelet/bubbletea"
func bubbletea() {}
func Run() { bubbletea() }
`}))
	if errors := typeErrors(p); len(errors) != 1 || !strings.Contains(errors[0], `import "github.com/charmbracelet/bubbletea" would be named bubbletea`) {
		t.Fatalf("declaration conflict hidden: %q", errors)
	}
}

func TestUnloadedEmbeddingCannotSupplyLocalMethods(t *testing.T) {
	p := analyze(t, selected(t, map[string]string{"app.go": `package app
import "io"
type Reader interface{ io.Reader }
type Sealed interface {
	Read([]byte) (int, error)
	seal()
}
func Valid(r Reader) interface{ Read([]byte) (int, error) } { return r }
func Seal(r Reader) Sealed { return r }
`}))
	errors := typeErrors(p)
	if len(errors) != 1 || !strings.Contains(errors[0], "does not implement Sealed") {
		t.Fatalf("interface errors an unloaded embedding cannot explain: %q", errors)
	}
}

func TestDotImportedValueKeepsReceiver(t *testing.T) {
	p := analyze(t, selected(t, map[string]string{"app.go": `package app
import . "net/http"
func Run(url string) { DefaultClient.Get(url); Get(url) }
`}))
	clean(t, p)
	var labels []string
	for _, e := range calls(named(t, p, "Run").Body) {
		if e.Dispatch != "external" {
			t.Errorf("%s: dispatch %q, want external", e.Label, e.Dispatch)
		}
		labels = append(labels, e.Label)
	}
	if !reflect.DeepEqual(labels, []string{"net/http.DefaultClient.Get", "net/http.Get"}) {
		t.Fatalf("dot-imported labels = %q", labels)
	}
}

func TestPanicWithUnloadedArgumentTerminates(t *testing.T) {
	p := analyze(t, selected(t, map[string]string{"app.go": `package app
import (
	"fmt"
	"net/http"
)
type Request http.Request
func (r *Request) Form() any { return r.MultipartForm }
func Must(v any) any {
	if v != nil {
		return v
	}
	panic(fmt.Sprintf("missing %v", v))
}
func Kind(k int) string {
	switch k {
	case 1:
		return "one"
	default:
		panic(fmt.Sprint(k))
	}
}
func Forever() int {
	for {
		panic(fmt.Sprint())
	}
}
`}))
	clean(t, p)

	p = analyze(t, selected(t, map[string]string{"app.go": `package app
import (
	"fmt"
	"net/http"
)
type Request http.Request
func (r *Request) form() any { return r.multipartForm }
func Partial(v any) any {
	if v != nil {
		panic(fmt.Sprint(v))
	}
}
func Breaks(v bool) int {
	for {
		if v {
			break
		}
		panic(fmt.Sprint())
	}
}
`}))
	if errors := typeErrors(p); !reflect.DeepEqual(errors, []string{"r.multipartForm undefined (type *Request has no field or method multipartForm)", "missing return", "missing return"}) {
		t.Fatalf("genuine errors beside unloaded panic arguments: %q", errors)
	}
}
