package csharp

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/plantuml"
	"github.com/Mino829/umlgen/internal/sequence"
)

func analyzeSequenceTest(t *testing.T, files ...string) sequence.Program {
	t.Helper()
	var sources []sequence.Source
	for i, text := range files {
		sources = append(sources, sequence.Source{Root: "src", Path: "src/" + string(rune('A'+i)) + ".cs", Content: []byte(text)})
	}
	p, err := AnalyzeSequence(context.Background(), sources)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func selectSequenceTest(t *testing.T, p sequence.Program, selector string) sequence.Callable {
	t.Helper()
	c, err := sequence.Select(p, selector)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestAnalyzeSequenceOverloadProof(t *testing.T) {
	p := analyzeSequenceTest(t, `class Order { public void Add(string value) {} }
static class Ext { public static void Add(this Order order, int value) {} }
class App : ExternalBase {
    void Log(string value) {}
    void Run() { Log(Mystery()); }
}
class Test {
    void Log(string value) {}
    void Run(Order order) { Log(Mystery()); order.Add(1); }
}`)
	body := selectSequenceTest(t, p, "Test.Run").Body
	log := selectSequenceTest(t, p, "Test.Log").ID
	ext := selectSequenceTest(t, p, "Ext.Add").ID
	if len(body) != 3 || body[1].Target != "" || len(body[1].Candidates) != 1 || body[1].Candidates[0] != log || body[2].Target != ext {
		t.Fatalf("expected unexpanded Log and direct extension: %+v", body)
	}
	body = selectSequenceTest(t, p, "App.Run").Body
	if len(body) != 2 || body[1].Target != "" || !strings.Contains(body[1].Evidence, "base type") {
		t.Fatalf("expected incomplete inherited lookup: %+v", body)
	}
}

func TestAnalyzeSequenceNamespaceLookupOrder(t *testing.T) {
	p := analyzeSequenceTest(t, `
namespace Shop {
    public class Helper { public static void Go() {} }
    public class Order {}
    public static class Extensions { public static void Submit(this Order order) {} }
}
namespace Other { public class Helper { public static void Go() {} } }
namespace Another { public class Helper { public static void Go() {} } }`, `
using Other;
namespace Shop.Orders;
class FileScoped { void Run(Order order) { Helper.Go(); order.Submit(); } }`, `
namespace Shop.Orders;
using Other;
class InnerUsing { void Run() { Helper.Go(); } }`, `
using Other;
namespace Shop.Orders {
    class BlockScoped { void Run() { Helper.Go(); } }
}
namespace Shop.Ambiguous {
    using Other;
    using Another;
    class BlockScoped { void Run() { Helper.Go(); } }
}`, `
namespace Shop.Orders;
using External.Shipping;
class OpaqueUsing { void Run() { Helper.Go(); } }`)
	for _, tc := range []struct{ entry, target string }{
		{"Shop.Orders.FileScoped.Run", "Shop.Helper.Go"},
		{"Shop.Orders.BlockScoped.Run", "Shop.Helper.Go"},
		{"Shop.Orders.InnerUsing.Run", "Other.Helper.Go"},
		{"Shop.Ambiguous.BlockScoped.Run", ""},
		// External.Shipping may declare Helper, which would shadow Shop.Helper.
		{"Shop.Orders.OpaqueUsing.Run", ""},
	} {
		body := selectSequenceTest(t, p, tc.entry).Body
		var target string
		if tc.target != "" {
			target = selectSequenceTest(t, p, tc.target).ID
		}
		if len(body) == 0 || body[0].Target != target {
			t.Errorf("%s: want target %q, got %+v", tc.entry, target, body)
		}
	}
	body := selectSequenceTest(t, p, "Shop.Orders.FileScoped.Run").Body
	if len(body) != 2 || body[1].Target != selectSequenceTest(t, p, "Shop.Extensions.Submit").ID {
		t.Fatalf("expected extension from enclosing namespace: %+v", body)
	}
}

func TestAnalyzeSequenceReferencedProjects(t *testing.T) {
	source := func(compilation, path, text string, references ...string) sequence.Source {
		return sequence.Source{Root: "src", Compilation: compilation, References: references, Path: "src/" + path, Content: []byte(text)}
	}
	p, err := AnalyzeSequence(context.Background(), []sequence.Source{
		source("src/A", "A/Helper.cs", `namespace Lib { public class Helper { public static void Go() {} } public interface IRepo { void Save(); } }`),
		source("src/B", "B/Helper.cs", `namespace Lib { public class Helper { public static void Go() {} } }`),
		source("src/C", "C/Main.cs", `using Lib; class Both { void Run() { Helper.Go(); } }`, "src/A", "src/B"),
		source("src/D", "D/Main.cs", `using Lib; namespace Lib { class Helper { public static void Go() {} } } class Own { void Run(IRepo repo) { Helper.Go(); repo.Save(); } }`, "src/A"),
		source("src/E", "E/Repo.cs", `using Lib; class Repo : IRepo { public void Save() {} }`, "src/A"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if body := selectSequenceTest(t, p, "Both.Run").Body; len(body) != 1 || body[0].Target != "" {
		t.Fatalf("a type declared by two referenced projects must stay unbound: %+v", body)
	}
	body := selectSequenceTest(t, p, "Own.Run").Body
	var own string
	for _, c := range p.Callables {
		if c.Selector == "Lib.Helper.Go()" && strings.HasPrefix(c.File, "src/D/") {
			own = c.ID
		}
	}
	if len(body) != 2 || own == "" || body[0].Target != own || strings.Contains(body[0].Evidence, "referenced project") {
		t.Fatalf("the compilation's own declaration must win: %+v", body)
	}
	if len(body[1].Candidates) != 1 || body[1].Candidates[0] != selectSequenceTest(t, p, "Repo.Save").ID {
		t.Fatalf("an implementation in a referencing project is a dispatch candidate: %+v", body[1])
	}
	if body[1].Target != "" || body[1].Dispatch != "interface" || !strings.Contains(body[1].Evidence, "declared in referenced project src/A") {
		t.Fatalf("an interface call names the project of its declaration without expanding: %+v", body[1])
	}
}

func TestAnalyzeSequenceAwaitedReturnKeepsDeclarationProject(t *testing.T) {
	p, err := AnalyzeSequence(context.Background(), []sequence.Source{
		{Root: "src", Compilation: "src/Dom", Path: "src/Dom/Order.cs", Content: []byte(`namespace Dom { public class Order { public void Submit() {} } }`)},
		// App names Order through its project's global using.
		{Root: "src", Compilation: "src/App", Path: "src/App/Factory.cs", References: []string{"src/Dom"}, Imports: []model.Import{{Name: "Dom", Wildcard: true, Global: true}},
			Content: []byte(`using System.Threading.Tasks; namespace App { public class Factory { public Task<Order> GetAsync() { return null; } } }`)},
		{Root: "src", Compilation: "src/Web", Path: "src/Web/Controller.cs", References: []string{"src/App", "src/Dom"},
			Content: []byte(`namespace Web { public class Order { public void Submit() {} } class Controller { async System.Threading.Tasks.Task Run(App.Factory factory) { (await factory.GetAsync()).Submit(); } } }`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := selectSequenceTest(t, p, "Dom.Order.Submit").ID
	var targets []string
	for _, e := range selectSequenceTest(t, p, "Web.Controller.Run").Body {
		if strings.Contains(e.Label, "Submit") {
			targets = append(targets, e.Target)
		}
	}
	if len(targets) != 1 || targets[0] != want {
		t.Fatalf("awaited Task<Order> must resolve Order in App's project: targets %q, want %q", targets, want)
	}
}

func TestAnalyzeSequenceCrossProjectOverrideMatchesResolvedParameters(t *testing.T) {
	p, err := AnalyzeSequence(context.Background(), []sequence.Source{
		{Root: "src", Compilation: "src/Dom", Path: "src/Dom/Order.cs", Content: []byte(`namespace Domain { public class Order {} }`)},
		{Root: "src", Compilation: "src/App", Path: "src/App/Handler.cs", References: []string{"src/Dom"},
			Content: []byte(`using Domain; namespace App { public class Handler { public virtual void Handle(Order order) {} } }`)},
		{Root: "src", Compilation: "src/Web", Path: "src/Web/Main.cs", References: []string{"src/App", "src/Dom"},
			Content: []byte(`namespace Web { sealed class Special : App.Handler { public override void Handle(Domain.Order order) {} } class Main { void Run(Special special, Domain.Order order) { special.Handle(order); } } }`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := selectSequenceTest(t, p, "Web.Special.Handle").ID
	if body := selectSequenceTest(t, p, "Web.Main.Run").Body; len(body) != 1 || body[0].Target != want {
		t.Fatalf("the sealed override must be the target, want %q: %+v", want, body)
	}
}

func TestAnalyzeSequenceNestedTypeStaysInEnclosingDeclaration(t *testing.T) {
	p, err := AnalyzeSequence(context.Background(), []sequence.Source{
		{Root: "src", Compilation: "src/A", Path: "src/A/Main.cs", References: []string{"src/B"},
			Content: []byte(`namespace Lib { public class Base { public class Inner { public static void Run() {} public void Step() {} } } public class Container : Base {} class Main { void Go(Container.Inner inner) { Container.Inner.Run(); inner.Step(); new Container.Inner().Step(); } } }`)},
		{Root: "src", Compilation: "src/B", Path: "src/B/Container.cs",
			Content: []byte(`namespace Lib { public class Container { public class Inner { public static void Run() {} public void Step() {} } } }`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{selectSequenceTest(t, p, "Lib.Base.Inner.Run").ID, selectSequenceTest(t, p, "Lib.Base.Inner.Step").ID, selectSequenceTest(t, p, "Lib.Base.Inner.Step").ID}
	var targets []string
	for _, e := range selectSequenceTest(t, p, "Lib.Main.Go").Body {
		if strings.Contains(e.Label, "Run") || strings.Contains(e.Label, "Step") {
			targets = append(targets, e.Target)
		}
	}
	if !slices.Equal(targets, want) {
		t.Fatalf("Container.Inner is inherited from Base in expressions and type spellings: targets %q, want %q", targets, want)
	}
}

func TestAnalyzeSequenceOverrideKeepsNullableValueSlot(t *testing.T) {
	p := analyzeSequenceTest(t, `class A { public virtual void M(int? x) {} }
class B : A { public virtual void M(int x) {} }
sealed class C : B { public override void M(int? x) {} }
class Main { void Run(C c) { c.M(1); } }`)
	want := selectSequenceTest(t, p, "B.M").ID
	if body := selectSequenceTest(t, p, "Main.Run").Body; len(body) != 1 || body[0].Target != want {
		t.Fatalf("C.M(int?) overrides A.M(int?), not B.M(int); want %q: %+v", want, body)
	}
}

func TestAnalyzeSequenceSameNamedTypesKeepSeparateLifelines(t *testing.T) {
	p, err := AnalyzeSequence(context.Background(), []sequence.Source{
		{Root: "src", Compilation: "src/A", Path: "src/A/Worker.cs", References: []string{"src/B"}, Content: []byte(`namespace Lib { public class Worker { public void Run() { Api.Call(); } } }`)},
		{Root: "src", Compilation: "src/B", Path: "src/B/Api.cs", Content: []byte(`namespace Lib { public static class Api { public static void Call() { new Worker().Run(); } } public class Worker { public void Run() {} } }`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	var entry sequence.Callable
	for _, c := range p.Callables {
		if c.Selector == "Lib.Worker.Run()" && strings.HasPrefix(c.File, "src/A/") {
			entry = c
		}
	}
	view, err := sequence.Project(p, entry, sequence.Limits{MaxCallDepth: 3, MaxParticipants: 5, MaxMessages: 5})
	if err != nil {
		t.Fatal(err)
	}
	if view.Messages != 2 || len(view.Participants) != 3 || view.Participants[0].Label != "src/A::Lib.Worker" || view.Participants[2].Label != "src/B::Lib.Worker" {
		t.Fatalf("both Lib.Worker bodies need their own lifeline: messages=%d %+v", view.Messages, view.Participants)
	}
}

func TestAnalyzeSequenceDerivedOverloadPrecedence(t *testing.T) {
	p := analyzeSequenceTest(t, `
class B { public void M(int value) {} public void N(int value) {} }
class D : B {
    public void M(object value) {}
    public void N(string value) {}
    void Run() { M(1); N(1); base.M(1); }
}`)
	body := selectSequenceTest(t, p, "D.Run").Body
	derived := selectSequenceTest(t, p, "D.M").ID
	if len(body) != 3 || body[0].Target != "" || len(body[0].Candidates) != 1 || body[0].Candidates[0] != derived {
		t.Fatalf("potentially applicable derived overload must block the base overload: %+v", body)
	}
	if body[1].Target != selectSequenceTest(t, p, "B.N").ID || body[2].Target != selectSequenceTest(t, p, "B.M").ID {
		t.Fatalf("expected base targets when derived overload is inapplicable or bypassed: %+v", body)
	}
}

func TestAnalyzeSequenceUnresolvedBaseLookup(t *testing.T) {
	p := analyzeSequenceTest(t, `class Base {}
static class Ext { public static void Submit(this Handler h) {} }
class Context : ExternalContext {
    public void Rollback() {}
    public void Commit() { Rollback(); }
}
class Outer {
    static void Log() {}
    class Inner : ExternalBase { void Run() { Log(); } }
}
class Handler : Base, IExternalHandler {
    void Run(Handler h) { h.Submit(); }
}`)
	for _, tc := range []struct{ entry, target string }{
		// An applicable overload of the class hides every base class overload.
		{"Context.Commit", "Context.Rollback"},
		// ExternalBase may declare Log, which hides the outer type's Log.
		{"Outer.Inner.Run", ""},
		// Only the first base can be a class; class lookup never reaches interfaces.
		{"Handler.Run", "Ext.Submit"},
	} {
		body := selectSequenceTest(t, p, tc.entry).Body
		var target string
		if tc.target != "" {
			target = selectSequenceTest(t, p, tc.target).ID
		}
		if len(body) != 1 || body[0].Target != target {
			t.Errorf("%s: want target %q, got %+v", tc.entry, target, body)
		}
	}
}

func TestAnalyzeSequenceInterfaceCandidatesMatchSignature(t *testing.T) {
	p := analyzeSequenceTest(t, `class Item {}
interface IAi { void Embed(Item item); void Embed(string text); }
class Ai : IAi { public void Embed(Item item) {} public void Embed(string text) {} }
class C { void Run(IAi ai, Item item) { ai.Embed(item); } }`)
	body := selectSequenceTest(t, p, "C.Run").Body
	want := selectSequenceTest(t, p, "Ai.Embed(Item)").ID
	if len(body) != 1 || body[0].Dispatch != "interface" || len(body[0].Candidates) != 1 || body[0].Candidates[0] != want {
		t.Fatalf("expected only the implementation with the called signature: %+v", body)
	}
}

func TestAnalyzeSequencePartialRecoveryAndByteSpan(t *testing.T) {
	source := "partial class C {\r\n    partial void Work();\r\n    void Run() { /* é */ Work(); }\r\n}"
	p := analyzeSequenceTest(t, source, `partial class C { partial void Work() { Done(); } void Done() {} }`, `class Broken { void Bad( {`)
	if len(p.Diagnostics) != 1 || !p.Diagnostics[0].Error || p.Diagnostics[0].File != "src/C.cs" {
		t.Fatalf("expected located syntax diagnostic: %+v", p.Diagnostics)
	}
	if _, err := sequence.Select(p, "Broken.Bad"); err == nil {
		t.Fatal("malformed callable is selectable")
	}
	work := selectSequenceTest(t, p, "C.Work")
	run := selectSequenceTest(t, p, "C.Run")
	if work.File != "src/B.cs" || len(work.Body) != 1 || work.Body[0].Target != selectSequenceTest(t, p, "C.Done").ID || len(run.Body) != 1 || run.Body[0].Target != work.ID {
		t.Fatalf("partial implementation did not bind: run=%+v work=%+v", run, work)
	}
	span := run.Body[0].Span
	start := strings.Index(source, "Work(); }")
	if span.Start.Offset != start || span.End.Offset != start+len("Work()") || span.Start.Line != 3 || span.Start.Column != len("    void Run() { /* é */ ")+1 {
		t.Fatalf("expected physical byte span for Work(): %+v", span)
	}
}

func TestAnalyzeSequenceAccessorsAndConditionalArguments(t *testing.T) {
	p := analyzeSequenceTest(t, `class C {
    int Value { get { return 1; } set {} }
    C Receiver() { return this; }
    int Arg() { return 2; }
    void Use(int value) {}
    void Run(C other) { Receiver().Value += Arg(); other?.Use(Arg()); }
}`)
	body := selectSequenceTest(t, p, "C.Run").Body
	if len(body) != 5 {
		t.Fatalf("expected receiver, getter, RHS, setter and conditional: %+v", body)
	}
	for i, selector := range []string{"C.Receiver", "C.Value.get", "C.Arg", "C.Value.set"} {
		if body[i].Target != selectSequenceTest(t, p, selector).ID {
			t.Fatalf("event %d should target %s: %+v", i, selector, body[i])
		}
	}
	opt := body[4]
	if opt.Kind != sequence.Opt || len(opt.Children) != 2 || opt.Children[0].Target != body[2].Target || opt.Children[1].Target != selectSequenceTest(t, p, "C.Use").ID {
		t.Fatalf("conditional must contain argument then invocation: %+v", opt)
	}
}

func TestAnalyzeSequenceLocalScopeAfterUsing(t *testing.T) {
	p := analyzeSequenceTest(t, `using System;
class C {
    void Local() {}
    void Done() {}
    void Run(IDisposable resource) {
        { Action Local = () => Done(); Local(); }
        using var owned = resource;
        { }
        void Work() { Done(); }
        Work();
    }
}`)
	local := selectSequenceTest(t, p, "C.Run/Work")
	body := selectSequenceTest(t, p, "C.Run").Body
	if len(local.Body) != 1 || local.Body[0].Target != selectSequenceTest(t, p, "C.Done").ID || len(body) != 2 || body[0].Dispatch != "delegate" || body[0].Target != "" || len(body[1].Children) != 1 || body[1].Children[0].Target != local.ID {
		t.Fatalf("expected shadowed member and unique local function after using: body=%+v local=%+v", body, local)
	}
}

func TestAnalyzeSequenceLocalFunctionCapturesShadowingLocals(t *testing.T) {
	p := analyzeSequenceTest(t, `using System;
class C {
    void Notify() {}
    int Value { get { return 0; } }
    void Use(int value) {}
    void Run() {
        Action Notify = () => {};
        void Local() { Notify(); Use(Value); }
        int Value = 1;
        Local();
    }
}`)
	local := selectSequenceTest(t, p, "C.Run/Local")
	run := selectSequenceTest(t, p, "C.Run")
	if len(run.Body) != 1 || run.Body[0].Target != local.ID {
		t.Fatalf("expected direct call to local function: %+v", run.Body)
	}
	if len(local.Body) != 2 || local.Body[0].Target != "" || local.Body[0].Dispatch != "delegate" || local.Body[1].Target != selectSequenceTest(t, p, "C.Use").ID {
		t.Fatalf("expected captured delegate and typed local, without calls to shadowed members: %+v", local.Body)
	}
}

func TestAnalyzeSequenceAwaitNonCallOperand(t *testing.T) {
	p := analyzeSequenceTest(t, `using System.Threading.Tasks;
class C {
    void Done() {}
    Task Get() { return null; }
    async Task Run(Task task, bool flag) { await task; await (flag ? Get() : Get()); Done(); }
}`)
	entry := selectSequenceTest(t, p, "C.Run")
	body := entry.Body
	if len(body) != 4 || body[0].Kind != sequence.Note || !body[0].Await || body[1].Kind != sequence.Alt || body[2].Kind != sequence.Note || !body[2].Await || body[3].Target != selectSequenceTest(t, p, "C.Done").ID {
		t.Fatalf("expected await notes in operand order: %+v", body)
	}
	view, err := sequence.Project(p, entry, sequence.Limits{MaxParticipants: 1, MaxMessages: 3})
	if err != nil || view.Messages != 3 || len(view.Steps) != 4 || !view.Steps[2].Event.Await {
		t.Fatalf("await notes should survive projection without consuming messages: %+v, %v", view.Steps, err)
	}
}

func TestAnalyzeSequenceAwaitConfigureAwait(t *testing.T) {
	p := analyzeSequenceTest(t, `using System.Threading.Tasks;
class C {
    async Task SaveAsync() { await Task.Delay(1); }
    async Task Run() { await SaveAsync().ConfigureAwait(false); }
}`)
	entry := selectSequenceTest(t, p, "C.Run")
	body := entry.Body
	if len(body) != 2 || body[0].Kind != sequence.Async || body[0].Target != selectSequenceTest(t, p, "C.SaveAsync").ID || body[1].Target != "" || !body[1].Await || !strings.Contains(body[1].Label, "ConfigureAwait") {
		t.Fatalf("expected async receiver followed by the awaited wrapper: %+v", body)
	}
	view, err := sequence.Project(p, entry, sequence.Limits{MaxParticipants: 3, MaxMessages: 3})
	if err != nil {
		t.Fatal(err)
	}
	diagram, err := plantuml.GenerateSequence(view, plantuml.SequenceOptions{})
	if err != nil || !strings.Contains(diagram, "async call: C<U+002E>SaveAsync") || strings.Contains(diagram, "not awaited") {
		t.Fatalf("diagram must not claim the async receiver was not awaited: %v\n%s", err, diagram)
	}
}

func TestAnalyzeSequenceDeconstructingDeclaration(t *testing.T) {
	// The declarator of var (a, b) = e has a tuple pattern and no name field.
	p := analyzeSequenceTest(t, `class C {
    int Code { get { return 1; } }
    (int, string) Pair() { return (1, ""); }
    void Use(int code) {}
    void Run(object e) {
        var (Code, detail) = e switch { string s => Pair(), _ => (0, "") };
        Use(Code);
    }
}`)
	if len(p.Diagnostics) != 0 {
		t.Fatalf("unexpected diagnostics: %+v", p.Diagnostics)
	}
	body := selectSequenceTest(t, p, "C.Run").Body
	// Code is the untyped deconstructed local: no getter call, and Use stays unproven.
	if len(body) != 2 || body[0].Kind != sequence.Alt || len(body[0].Branches) == 0 || len(body[0].Branches[0].Events) != 1 ||
		body[0].Branches[0].Events[0].Target != selectSequenceTest(t, p, "C.Pair").ID || body[1].Label != "Use" || body[1].Target != "" {
		t.Fatalf("expected the initializer, then Use reading the deconstructed local rather than the property: %+v", body)
	}
}

func TestAnalyzeSequenceCreationArgumentsAndMemberInitializers(t *testing.T) {
	p := analyzeSequenceTest(t, `record R(int Code);
class C {
    int Code { get { return 1; } }
    int Make() { return 2; }
    void Run(R r) {
        R made = new(Make());
        var o = new { Code = Make() };
        var copy = r with { Code = Make() };
    }
}`)
	body := selectSequenceTest(t, p, "C.Run").Body
	makeID := selectSequenceTest(t, p, "C.Make").ID
	if len(body) != 4 || body[0].Target != makeID || body[1].Label != "new(...)" || body[2].Target != makeID || body[3].Target != makeID {
		t.Fatalf("expected target-typed new arguments and no reads of initialized member names: %+v", body)
	}
}

func TestAnalyzeSequencePreCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := AnalyzeSequence(ctx, []sequence.Source{{Path: "A.cs", Content: []byte("class C {}")}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}
