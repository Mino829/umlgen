package cli

import (
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var plantumlEscape = regexp.MustCompile(`<U\+([0-9A-F]{4})>`)

// csharpSequence runs the C# fixture and returns the decoded diagram and the
// --explain text (stdout). Output is written under t.TempDir().
func csharpSequence(t *testing.T, entry string, extra ...string) (packageCLIResult, string) {
	t.Helper()
	output := filepath.Join(t.TempDir(), "out.puml")
	args := append([]string{"sequence", filepath.Join("..", "..", "testdata", "sequence", "csharp"), "--language", "csharp", "--entry", entry, "-o", output}, extra...)
	result := packageCLIRun(args...)
	if result.err != nil {
		return result, ""
	}
	text := packageCLIRead(t, output)
	return result, plantumlEscape.ReplaceAllStringFunc(text, func(m string) string {
		n, _ := strconv.ParseInt(m[3:7], 16, 32)
		return string(rune(n))
	})
}

func requireInOrder(t *testing.T, text string, parts ...string) {
	t.Helper()
	rest := text
	for _, part := range parts {
		i := strings.Index(rest, part)
		if i < 0 {
			t.Fatalf("%q missing or out of order in:\n%s", part, text)
		}
		rest = rest[i+len(part):]
	}
}

func TestCSharpSequenceDirectCallsControlAndAsync(t *testing.T) {
	result, out := csharpSequence(t, "Shop.Checkout.PlaceOrder")
	if result.err != nil {
		t.Fatalf("err=%v", result.err)
	}
	requireInOrder(t, out, "Checkout.Input", "Pricing.Total", "Pricing.Discount", "Checkout.Check", "Checkout.Notify", "Checkout.Reject",
		"Checkout.Log", "repository.Save", "callback", "OrderExtensions.Summarize", "async call; awaited, may suspend: Shop.Checkout.SaveAsync", "Checkout.Local", "Checkout.Audit")
	for _, want := range []string{"alt if valid && Check()", "loop foreach line in order.Lines", "Shop.MemoryRepository.Save(Shop.Order)", "Shop.SqlRepository.Save(Shop.Order)", "[delegate; body not expanded]", "[unresolved; body not expanded]"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	// A lambda is created, never executed; its callee must not be a message.
	if strings.Contains(out, "Checkout.Cleanup") {
		t.Errorf("lambda body must not execute:\n%s", out)
	}
}

func TestCSharpSequenceExceptionRegionsAndRecursion(t *testing.T) {
	result, out := csharpSequence(t, "Shop.Checkout.Exceptional")
	if result.err != nil {
		t.Fatalf("err=%v", result.err)
	}
	requireInOrder(t, out, "try/catch/finally", ": try\n", "Checkout.Notify", "catch (Exception e)", "Checkout.Reject", "finally (on normal and exceptional exits)", "Checkout.Done")
	if strings.Contains(out, "Checkout.Cleanup") {
		t.Errorf("continuation after the try barrier must not be drawn as unconditional:\n%s", out)
	}
	result, out = csharpSequence(t, "Shop.Checkout.Recur")
	if result.err != nil || strings.Count(out, "Checkout.Recur") < 2 {
		t.Fatalf("err=%v out=%s", result.err, out)
	}
	if !strings.Contains(out, "Recursive call body omitted") {
		t.Errorf("recursion must be reported as omitted:\n%s", out)
	}
	result, out = csharpSequence(t, "Shop.Checkout.PlaceOrder", "--max-call-depth", "0")
	if result.err != nil || strings.Contains(out, "Pricing.Discount") || !strings.Contains(out, "Pricing.Total") {
		t.Fatalf("depth 0 keeps entry calls only: err=%v out=%s", result.err, out)
	}
}

func TestCSharpSequenceOverloadsAndExplain(t *testing.T) {
	result, out := csharpSequence(t, "Shop.Checkout.UnprovenOverload")
	if result.err != nil {
		t.Fatalf("err=%v", result.err)
	}
	if strings.Contains(out, "group direct selected-source body") || !strings.Contains(out, "Shop.Checkout.Overloaded(int)") || !strings.Contains(out, "Shop.Checkout.Overloaded(string)") {
		t.Errorf("unproven overload must list candidates and not expand:\n%s", out)
	}
	explain := packageCLIRun("sequence", filepath.Join("..", "..", "testdata", "sequence", "csharp"), "--language", "csharp", "--entry", "Shop.Checkout.ChooseOverload", "--explain", "-o", filepath.Join(t.TempDir(), "out.puml"))
	if explain.err != nil {
		t.Fatalf("err=%v", explain.err)
	}
	for _, want := range []string{"Binding reason: exact static overload", "Overloaded(1)", "Selected declaration: Shop.Checkout.Overloaded(int)"} {
		if !strings.Contains(explain.stdout, want) {
			t.Errorf("explain missing %q:\n%s", want, explain.stdout)
		}
	}
	unproven := packageCLIRun("sequence", filepath.Join("..", "..", "testdata", "sequence", "csharp"), "--language", "csharp", "--entry", "Shop.Checkout.UnprovenOverload", "--explain", "-o", filepath.Join(t.TempDir(), "out.puml"))
	if !strings.Contains(unproven.stdout, "unsupported overload conversion") {
		t.Errorf("explain lacks the unproven reason:\n%s", unproven.stdout)
	}
}

func TestCSharpSequenceConstructorChainAndBase(t *testing.T) {
	result, out := csharpSequence(t, "Shop.Derived.Run")
	if result.err != nil {
		t.Fatalf("err=%v", result.err)
	}
	requireInOrder(t, out, "virtual: Hook", "Shop.Derived.Hook()", "Shop.Derived.Prepare")
	result, out = csharpSequence(t, "Shop.Derived.Hook")
	if result.err != nil {
		t.Fatalf("err=%v", result.err)
	}
	requireInOrder(t, out, "Shop.Base.Hook")
	result, out = csharpSequence(t, "Shop.Derived.ctor")
	if result.err != nil {
		t.Fatalf("err=%v", result.err)
	}
	requireInOrder(t, out, "base Shop.Base", "Shop.Base.Init", "Shop.Derived.Prepare")
}

func TestCSharpSequenceMessageAndParticipantLimits(t *testing.T) {
	result, out := csharpSequence(t, "Shop.Checkout.PlaceOrder", "--max-messages", "2")
	if result.code != exitOK || result.err != nil {
		t.Fatalf("message cap: code=%d err=%v", result.code, result.err)
	}
	requireInOrder(t, out, "Checkout.Input", "Pricing.Total", "Message budget reached; remaining source projection omitted")
	if strings.Count(out, " -> ") != 2 || strings.Contains(out, "Checkout.Audit") {
		t.Fatalf("expected exactly two messages:\n%s", out)
	}

	result, out = csharpSequence(t, "Shop.Checkout.PlaceOrder", "--max-participants", "1")
	if result.code != exitOK || result.err != nil {
		t.Fatalf("participant cap: code=%d err=%v", result.code, result.err)
	}
	requireInOrder(t, out, "participant \"Shop.Checkout\"", "Checkout.Input", "Participant budget reached; calls requiring additional participants omitted", "Checkout.Audit")
	if strings.Count(out, "\nparticipant ") != 1 || strings.Contains(out, "Pricing.Total") {
		t.Fatalf("only the entry participant may appear:\n%s", out)
	}
}

func TestCSharpSequenceProjectPartitions(t *testing.T) {
	root := t.TempDir()
	for _, file := range []struct{ path, content string }{
		{"A/A.csproj", "not read as XML"},
		{"A/sub/Main.cs", `class Main { void Run() { Local.Hit(); Sibling.Hit(); Imported.Hit(); } }`},
		{"A/Local.cs", `class Local { public static void Hit() {} }`},
		{"A/Imported.cs", `namespace Extras { class Imported { public static void Hit() {} } }`},
		{"B/B.csproj", ""},
		{"B/Sibling.cs", `global using Extras; class Sibling { public static void Hit() {} }`},
		{"Loose.cs", `class Loose { void Run() { Local.Hit(); } }`},
		{"Multi/1.csproj", ""},
		{"Multi/2.csproj", ""},
		{"Multi/Main.cs", `class Multi { void Run() { Own(); Other.Hit(); } void Own() {} }`},
		{"Multi/Other.cs", `class Other { public static void Hit() {} }`},
	} {
		packageCLIWrite(t, filepath.Join(root, filepath.FromSlash(file.path)), file.content)
	}
	for _, tc := range []struct {
		entry string
		want  []string
		omit  []string
	}{
		{"Main.Run()", []string{"Selected declaration: Local.Hit()", "Sibling.Hit()", "Imported.Hit()"}, []string{"Selected declaration: Sibling.Hit()", "Selected declaration: Extras.Imported.Hit()"}},
		{"Loose.Run()", []string{"Local.Hit()"}, []string{"Selected declaration: Local.Hit()"}},
		{"Multi.Run()", []string{"Selected declaration: Multi.Own()", "Other.Hit()"}, []string{"Selected declaration: Other.Hit()"}},
	} {
		t.Run(tc.entry, func(t *testing.T) {
			result := packageCLIRun("sequence", root, "--language=csharp", "--entry", root+"::"+tc.entry, "--explain", "-o", filepath.Join(t.TempDir(), "out.puml"))
			if result.code != exitOK || result.err != nil {
				t.Fatalf("code=%d err=%v", result.code, result.err)
			}
			for _, want := range tc.want {
				if !strings.Contains(result.stdout, want) {
					t.Errorf("missing %q in:\n%s", want, result.stdout)
				}
			}
			for _, omit := range tc.omit {
				if strings.Contains(result.stdout, omit) {
					t.Errorf("unexpected %q in:\n%s", omit, result.stdout)
				}
			}
		})
	}
}

func TestCSharpSequenceProjectReferences(t *testing.T) {
	root := t.TempDir()
	for _, file := range []struct{ path, content string }{
		{"Web/Web.csproj", `<Project Sdk="Microsoft.NET.Sdk.Web"><ItemGroup><ProjectReference Include="..\Application\Application.csproj" /><ProjectReference Include="../Other/Other.csproj" Condition="'$(Legacy)' == 'true'" /><ProjectReference Include="$(Shared)/Shared.csproj" /></ItemGroup></Project>`},
		{"Web/Controller.cs", `using App; namespace Web; class Controller { void Run(Service service) { service.Handle(); } }`},
		{"Application/Application.csproj", `<Project><ItemGroup><ProjectReference Include="../Domain/Domain.csproj" /><Using Include="Shop.Domain" /></ItemGroup></Project>`},
		{"Application/Service.cs", `namespace App; public class Service { public void Handle() { new Order().Submit(); } }`},
		{"Domain/Domain.csproj", `<Project />`},
		{"Domain/Order.cs", `namespace Shop.Domain; public class Order { public void Submit() {} }`},
		{"Other/Other.csproj", `<Project />`},
		{"Other/Order.cs", `namespace Shop.Domain; public class Order { public void Submit() {} }`},
		{"Other/Caller.cs", `using Shop.Domain; namespace Lonely; class Caller { void Run(App.Service service, Order order) { service.Handle(); order.Submit(); } }`},
	} {
		packageCLIWrite(t, filepath.Join(root, filepath.FromSlash(file.path)), file.content)
	}
	referenced := func(project string) string {
		return "declared in referenced project " + filepath.Join(root, project)
	}
	for _, tc := range []struct {
		entry string
		want  []string
		omit  []string
	}{
		// Application is referenced directly, Domain transitively; Other's
		// same-named Shop.Domain.Order is not referenced. Order.Submit is
		// nested in the expanded Handle body, named through Application's <Using>.
		{"Web.Controller.Run(App.Service)", []string{"\n    Selected declaration: App.Service.Handle()", referenced("Application"), "\n        Selected declaration: Shop.Domain.Order.Submit()", referenced("Domain")}, []string{referenced("Other"), "does not resolve"}},
		// Other references nothing: App.Service stays external and its own Order wins.
		{"Lonely.Caller.Run(App.Service,Shop.Domain.Order)", []string{"receiver type App.Service does not resolve", "Selected declaration: Shop.Domain.Order.Submit()"}, []string{"declared in referenced project"}},
	} {
		t.Run(tc.entry, func(t *testing.T) {
			result := packageCLIRun("sequence", root, "--language=csharp", "--entry", root+"::"+tc.entry, "--explain", "-o", filepath.Join(t.TempDir(), "out.puml"))
			if result.code != exitOK || result.err != nil {
				t.Fatalf("code=%d err=%v stderr=%s", result.code, result.err, result.stderr)
			}
			for _, want := range tc.want {
				if !strings.Contains(result.stdout, want) {
					t.Errorf("missing %q in:\n%s", want, result.stdout)
				}
			}
			for _, omit := range tc.omit {
				if strings.Contains(result.stdout, omit) {
					t.Errorf("unexpected %q in:\n%s", omit, result.stdout)
				}
			}
			for _, want := range []string{"ignored MSBuild ProjectReference (Condition is not evaluated)", "ignored MSBuild ProjectReference (property references are not expanded)"} {
				if !strings.Contains(result.stderr, want) {
					t.Errorf("missing project diagnostic %q in:\n%s", want, result.stderr)
				}
			}
		})
	}
}

// Sibling projects configured as separate sources outside Git still follow
// their literal references to each other.
func TestCSharpSequenceProjectReferencesAcrossSourceRoots(t *testing.T) {
	root := t.TempDir()
	for _, file := range []struct{ path, content string }{
		{"Web/Web.csproj", `<Project><ItemGroup><ProjectReference Include="../Domain/Domain.csproj" /></ItemGroup></Project>`},
		{"Web/Controller.cs", `using Shop.Domain; namespace Web; class Controller { void Run(Order order) { order.Submit(); } }`},
		{"Domain/Domain.csproj", `<Project />`},
		{"Domain/Order.cs", `namespace Shop.Domain; public class Order { public void Submit() {} }`},
	} {
		packageCLIWrite(t, filepath.Join(root, filepath.FromSlash(file.path)), file.content)
	}
	cfg := filepath.Join(root, ".umlgen.yaml")
	packageCLIWrite(t, cfg, "language: csharp\nsource: [Web, Domain]\n")
	web := filepath.Join(root, "Web")
	result := packageCLIRun("sequence", "--config", cfg, "--entry", web+"::Web.Controller.Run(Shop.Domain.Order)", "--explain", "-o", filepath.Join(t.TempDir(), "out.puml"))
	if result.code != exitOK || result.err != nil {
		t.Fatalf("code=%d err=%v stderr=%s", result.code, result.err, result.stderr)
	}
	for _, want := range []string{"Selected declaration: Shop.Domain.Order.Submit()", "declared in referenced project " + filepath.Join(root, "Domain")} {
		if !strings.Contains(result.stdout, want) {
			t.Errorf("missing %q in:\n%s", want, result.stdout)
		}
	}
}

// Outside Git, Web reaches the selected Domain through Bridge, whose sources
// are not selected.
func TestCSharpSequenceProjectReferencesThroughUnselectedProject(t *testing.T) {
	root := t.TempDir()
	for _, file := range []struct{ path, content string }{
		{"Web/Web.csproj", `<Project><ItemGroup><ProjectReference Include="../Bridge/Bridge.csproj" /></ItemGroup></Project>`},
		{"Web/Controller.cs", `using Shop.Domain; namespace Web; class Controller { void Run(Order order) { order.Submit(); } }`},
		{"Bridge/Bridge.csproj", `<Project><ItemGroup><ProjectReference Include="../Domain/Domain.csproj" /></ItemGroup></Project>`},
		{"Bridge/Unused.cs", `namespace Bridge; class Unused {}`},
		{"Domain/Domain.csproj", `<Project />`},
		{"Domain/Order.cs", `namespace Shop.Domain; public class Order { public void Submit() {} }`},
	} {
		packageCLIWrite(t, filepath.Join(root, filepath.FromSlash(file.path)), file.content)
	}
	cfg := filepath.Join(root, ".umlgen.yaml")
	packageCLIWrite(t, cfg, "language: csharp\nsource: [Web, Domain]\n")
	web := filepath.Join(root, "Web")
	result := packageCLIRun("sequence", "--config", cfg, "--entry", web+"::Web.Controller.Run(Shop.Domain.Order)", "--explain", "-o", filepath.Join(t.TempDir(), "out.puml"))
	if result.code != exitOK || result.err != nil {
		t.Fatalf("code=%d err=%v stderr=%s", result.code, result.err, result.stderr)
	}
	for _, want := range []string{"Selected declaration: Shop.Domain.Order.Submit()", "declared in referenced project " + filepath.Join(root, "Domain")} {
		if !strings.Contains(result.stdout, want) {
			t.Errorf("missing %q in:\n%s", want, result.stdout)
		}
	}
}

// A source outside every project directory belongs to the one project that
// links it, so a project referencing that project expands into it.
func TestCSharpSequenceProjectReferenceIntoLinkedSource(t *testing.T) {
	root := t.TempDir()
	for _, file := range []struct{ path, content string }{
		{"Web/Web.csproj", `<Project><ItemGroup><ProjectReference Include="../Lib/Lib.csproj" /></ItemGroup></Project>`},
		{"Web/Controller.cs", `using Shop; namespace Web; class Controller { void Run(Worker worker) { worker.Run(); } }`},
		{"Lib/Lib.csproj", `<Project><ItemGroup><Compile Include="../Shared/Worker.cs" /></ItemGroup></Project>`},
		{"Shared/Worker.cs", `namespace Shop; public class Worker { public void Run() {} }`},
	} {
		packageCLIWrite(t, filepath.Join(root, filepath.FromSlash(file.path)), file.content)
	}
	result := packageCLIRun("sequence", root, "--language=csharp", "--entry", root+"::Web.Controller.Run(Shop.Worker)", "--explain", "-o", filepath.Join(t.TempDir(), "out.puml"))
	if result.code != exitOK || result.err != nil {
		t.Fatalf("code=%d err=%v stderr=%s", result.code, result.err, result.stderr)
	}
	for _, want := range []string{"Selected declaration: Shop.Worker.Run()", "declared in referenced project " + filepath.Join(root, "Lib")} {
		if !strings.Contains(result.stdout, want) {
			t.Errorf("missing %q in:\n%s", want, result.stdout)
		}
	}
}

// Outside Git, a source in its own root keeps the membership a project in
// another root declares with <Compile Include>.
func TestCSharpSequenceProjectReferenceIntoLinkedSourceAcrossSourceRoots(t *testing.T) {
	root := t.TempDir()
	for _, file := range []struct{ path, content string }{
		{"Web/Web.csproj", `<Project><ItemGroup><ProjectReference Include="../Lib/Lib.csproj" /></ItemGroup></Project>`},
		{"Web/Controller.cs", `using Shop; namespace Web; class Controller { void Run(Worker worker) { worker.Run(); } }`},
		{"Lib/Lib.csproj", `<Project><ItemGroup><Compile Include="../Shared/Worker.cs" /></ItemGroup></Project>`},
		{"Shared/Worker.cs", `namespace Shop; public class Worker { public void Run() {} }`},
	} {
		packageCLIWrite(t, filepath.Join(root, filepath.FromSlash(file.path)), file.content)
	}
	cfg := filepath.Join(root, ".umlgen.yaml")
	packageCLIWrite(t, cfg, "language: csharp\nsource: [Web, Lib, Shared]\n")
	web := filepath.Join(root, "Web")
	result := packageCLIRun("sequence", "--config", cfg, "--entry", web+"::Web.Controller.Run(Shop.Worker)", "--explain", "-o", filepath.Join(t.TempDir(), "out.puml"))
	if result.code != exitOK || result.err != nil {
		t.Fatalf("code=%d err=%v stderr=%s", result.code, result.err, result.stderr)
	}
	for _, want := range []string{"Selected declaration: Shop.Worker.Run()", "declared in referenced project " + filepath.Join(root, "Lib")} {
		if !strings.Contains(result.stdout, want) {
			t.Errorf("missing %q in:\n%s", want, result.stdout)
		}
	}
}

// A build-only reference (ReferenceOutputAssembly false) is not visible, so
// its same-named type neither binds nor makes the call ambiguous.
func TestCSharpSequenceBuildOnlyProjectReferenceIsNotVisible(t *testing.T) {
	root := t.TempDir()
	for _, file := range []struct{ path, content string }{
		{"Web/Web.csproj", `<Project><ItemGroup><ProjectReference Include="../Lib/Lib.csproj" /><ProjectReference Include="../Tools/Tools.csproj"><ReferenceOutputAssembly>false</ReferenceOutputAssembly></ProjectReference></ItemGroup></Project>`},
		{"Web/Controller.cs", `using Shop; namespace Web; class Controller { void Run(Worker worker) { worker.Run(); } }`},
		{"Lib/Lib.csproj", `<Project />`},
		{"Lib/Worker.cs", `namespace Shop; public class Worker { public void Run() {} }`},
		{"Tools/Tools.csproj", `<Project />`},
		{"Tools/Worker.cs", `namespace Shop; public class Worker { public void Run() {} }`},
	} {
		packageCLIWrite(t, filepath.Join(root, filepath.FromSlash(file.path)), file.content)
	}
	result := packageCLIRun("sequence", root, "--language=csharp", "--entry", root+"::Web.Controller.Run(Shop.Worker)", "--explain", "-o", filepath.Join(t.TempDir(), "out.puml"))
	if result.code != exitOK || result.err != nil {
		t.Fatalf("code=%d err=%v stderr=%s", result.code, result.err, result.stderr)
	}
	for _, want := range []string{"Selected declaration: Shop.Worker.Run()", "declared in referenced project " + filepath.Join(root, "Lib")} {
		if !strings.Contains(result.stdout, want) {
			t.Errorf("missing %q in:\n%s", want, result.stdout)
		}
	}
	if strings.Contains(result.stdout, filepath.Join(root, "Tools")) {
		t.Errorf("build-only Tools must not bind:\n%s", result.stdout)
	}
}

// ImplicitUsings and source global usings resolve names in their own project
// and never leak into a referencing caller.
func TestCSharpSequenceProjectReferenceImportsStayInProject(t *testing.T) {
	root := t.TempDir()
	for _, file := range []struct{ path, content string }{
		{"Web/Web.csproj", `<Project Sdk="Microsoft.NET.Sdk"><ItemGroup><ProjectReference Include="../Domain/Domain.csproj" /><Using Include="Shop.Domain" /></ItemGroup></Project>`},
		{"Web/Controller.cs", `namespace Web; class Controller { void Run(Order order) { order.Submit(); new Clock().Tick(); Log.Write(); } }`},
		{"Domain/Domain.csproj", `<Project Sdk="Microsoft.NET.Sdk"><PropertyGroup><ImplicitUsings>enable</ImplicitUsings></PropertyGroup></Project>`},
		{"Domain/Usings.cs", `global using Shop.Util;`},
		{"Domain/Order.cs", `namespace Shop.Domain; public class Order { public void Submit() { new Clock().Tick(); Log.Write(); } }`},
		{"Domain/Clock.cs", `namespace System.IO; public class Clock { public void Tick() {} }`},
		{"Domain/Log.cs", `namespace Shop.Util; public static class Log { public static void Write() {} }`},
	} {
		packageCLIWrite(t, filepath.Join(root, filepath.FromSlash(file.path)), file.content)
	}
	result := packageCLIRun("sequence", root, "--language=csharp", "--entry", root+"::Web.Controller.Run(Shop.Domain.Order)", "--explain", "-o", filepath.Join(t.TempDir(), "out.puml"))
	if result.code != exitOK || result.err != nil {
		t.Fatalf("code=%d err=%v stderr=%s", result.code, result.err, result.stderr)
	}
	// Web's <Using> names Order; Submit's body resolves through Domain's
	// settings, while Web's own Clock and Log calls stay unresolved.
	for want, count := range map[string]int{
		"Selected declaration: Shop.Domain.Order.Submit()": 1,
		"Selected declaration: System.IO.Clock.Tick()":     1,
		"Selected declaration: Shop.Util.Log.Write()":      1,
	} {
		if got := strings.Count(result.stdout, want); got != count {
			t.Errorf("%q occurs %d times, want %d, in:\n%s", want, got, count, result.stdout)
		}
	}
}

func TestCSharpSequenceMissingEntryKeepsOutput(t *testing.T) {
	prior := filepath.Join(t.TempDir(), "out.puml")
	packageCLIWrite(t, prior, "prior\n")
	missing := packageCLIRun("sequence", filepath.Join("..", "..", "testdata", "sequence", "csharp"), "--language", "csharp", "--entry", "Shop.Checkout.Nope", "-o", prior)
	if missing.err == nil || packageCLIRead(t, prior) != "prior\n" {
		t.Fatalf("missing entry must fail and keep prior output: err=%v", missing.err)
	}
}
