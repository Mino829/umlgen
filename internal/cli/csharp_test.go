package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const csharpFixture = "../../testdata/csharp/compatibility"

func csharpGolden(t *testing.T, got, name string) {
	t.Helper()
	want, err := os.ReadFile(filepath.Join(csharpFixture, "expected", name))
	if err != nil {
		t.Fatal(err)
	}
	if got != strings.ReplaceAll(string(want), "\r\n", "\n") {
		t.Fatalf("%s does not match golden file\n--- got ---\n%s\n--- want ---\n%s", name, got, want)
	}
}

func TestCSharpFixtureGoldenDiagrams(t *testing.T) {
	t.Setenv("UMLGEN_CACHE_DIR", filepath.Join(t.TempDir(), "cache"))
	project := filepath.Join(csharpFixture, "project")
	work := t.TempDir()
	classOutput := filepath.Join(work, "class.puml")
	// The csproj marker and .cs sources both select C#; the cache is cold
	// on the first run and warm on the second.
	for _, run := range []string{"cold", "warm"} {
		result := packageCLISuccess(t, "class", project, "--show-relation-labels", "-o", classOutput)
		if !strings.Contains(result.stdout, "Found 13 C# files") || !strings.Contains(result.stdout, "Detected 14 classes and 4 interfaces") {
			t.Fatalf("%s stdout = %s", run, result.stdout)
		}
		csharpGolden(t, packageCLIRead(t, classOutput), "class-diagram.puml")
	}
	packageOutput := filepath.Join(work, "package.puml")
	packageCLISuccess(t, "package", project, "--language", "csharp", "--dependency-source=both", "--cycles=off", "--no-cache", "-o", packageOutput)
	csharpGolden(t, packageCLIRead(t, packageOutput), "package-diagram.puml")
}

func TestCSharpClassSkipsMSBuildOutput(t *testing.T) {
	root := t.TempDir()
	app := filepath.Join(root, "src", "MyApp")
	bin := filepath.Join(app, "bin", "Generated.cs")
	obj := filepath.Join(app, "obj", "Generated.cs")
	packageCLIWrite(t, filepath.Join(app, "Reviewed.cs"), "namespace App; public class Reviewed { }")
	packageCLIWrite(t, bin, "namespace App; public class FromBin { }")
	packageCLIWrite(t, obj, "namespace App; public class FromObj { }")

	output := filepath.Join(t.TempDir(), "class.puml")
	packageCLISuccess(t, "class", root, "--no-cache", "-o", output)
	if diagram := packageCLIRead(t, output); !strings.Contains(diagram, `class "Reviewed"`) ||
		strings.Contains(diagram, `class "FromBin"`) || strings.Contains(diagram, `class "FromObj"`) {
		t.Fatalf("directory scan should include only reviewed source:\n%s", diagram)
	}
	for file, name := range map[string]string{bin: "FromBin", obj: "FromObj"} {
		packageCLISuccess(t, "class", file, "--no-cache", "-o", output)
		if diagram := packageCLIRead(t, output); !strings.Contains(diagram, `class "`+name+`"`) {
			t.Errorf("explicit target %q omitted %s:\n%s", file, name, diagram)
		}
	}
}

func TestCSharpParameterModifiersInClassDiagram(t *testing.T) {
	root := t.TempDir()
	packageCLIWrite(t, filepath.Join(root, "Items.cs"), `namespace Shop;
public class Item { }
public class Lookup {
    public bool TryGet(int id, out Item item, ref int n, in Item candidate, params Item[] rest) { item = candidate; return true; }
}
public static class Extensions {
    public static void Extend(this Item item, scoped /* comment */ ref Item other, ref readonly int value) { }
}
`)
	output := filepath.Join(t.TempDir(), "class.puml")
	packageCLISuccess(t, "class", root, "--no-cache", "--show-relation-labels", "-o", output)
	diagram := packageCLIRead(t, output)
	for _, want := range []string{
		"+TryGet(id: int, out item: Item, ref n: int, in candidate: Item, params rest: Item<U+005B><U+005D>): bool\n",
		"+Extend(this item: Item, scoped ref other: Item, ref readonly value: int): void\n",
		`T_Shop_Lookup ..> "1" T_Shop_Item : parameter TryGet<U+0028>item<U+0029>`,
		`T_Shop_Lookup ..> "1" T_Shop_Item : parameter TryGet<U+0028>candidate<U+0029>`,
		`T_Shop_Lookup ..> "*" T_Shop_Item : parameter TryGet<U+0028>rest<U+0029>`,
		`T_Shop_Extensions ..> "1" T_Shop_Item : parameter Extend<U+0028>item<U+0029>`,
		`T_Shop_Extensions ..> "1" T_Shop_Item : parameter Extend<U+0028>other<U+0029>`,
	} {
		if !strings.Contains(diagram, want) {
			t.Errorf("class diagram lacks %q:\n%s", want, diagram)
		}
	}
}

func TestCSharpPrimaryConstructorsAndNamedTuples(t *testing.T) {
	root := t.TempDir()
	packageCLIWrite(t, filepath.Join(root, "Order.cs"), `namespace Shop;
public record Order(Guid Id, string Name);
public struct Cursor(int offset) { }
public class Item { }
public class Count { }
public class Report {
    public (int Count, Item Last) Summary() => default;
    public (Item?, (int Count, Item Last) Details)[] History() => default;
}
`)
	output := filepath.Join(t.TempDir(), "class.puml")
	packageCLISuccess(t, "class", root, "--no-cache", "-o", output)
	diagram := packageCLIRead(t, output)
	for _, want := range []string{
		"    +Id: Guid\n    +Name: string\n    +Order(Id: Guid, Name: string)\n",
		"    +Cursor(offset: int)\n  }\n",
		"    +Summary(): <U+0028>Count<U+003A> int<U+002C> Last<U+003A> Item<U+0029>\n",
		"    +History(): <U+0028>Item<U+003F><U+002C> Details<U+003A> <U+0028>Count<U+003A> int<U+002C> Last<U+003A> Item<U+0029><U+0029><U+005B><U+005D>\n",
		`T_Shop_Report ..> "1" T_Shop_Item`,
		`T_Shop_Report ..> "*" T_Shop_Item`,
	} {
		if !strings.Contains(diagram, want) {
			t.Errorf("class diagram lacks %q:\n%s", want, diagram)
		}
	}
	if strings.Contains(diagram, ` ..> "1" T_Shop_Count`) || strings.Contains(diagram, ` ..> "*" T_Shop_Count`) {
		t.Errorf("tuple label produced a relationship:\n%s", diagram)
	}
}

func TestCSharpClassExplainAndFocus(t *testing.T) {
	project := filepath.Join(csharpFixture, "project")
	output := filepath.Join(t.TempDir(), "focus.puml")
	result := packageCLISuccess(t, "class", project, "--no-cache", "--focus", "Shop.Domain.Order", "--depth", "1", "--explain", "-o", output)
	diagram := packageCLIRead(t, output)
	// SqlOrderRepository refers to Order through the project's global using
	// directive; Task<Order?> holds at most one.
	for _, want := range []string{`class "Order" as T_Shop_Domain_Order`, `T_Shop_Domain_Entity <|-- T_Shop_Domain_Order`, `T_Shop_Domain_IAggregateRoot <|.. T_Shop_Domain_Order`, `T_Shop_Infrastructure_SqlOrderRepository ..> "0..1" T_Shop_Domain_Order`} {
		if !strings.Contains(diagram, want) {
			t.Errorf("focus diagram lacks %q:\n%s", want, diagram)
		}
	}
	if strings.Contains(diagram, "T_Shop_Catalog_Product") {
		t.Errorf("focus kept a type outside depth 1:\n%s", diagram)
	}
	for _, want := range []string{
		"C# class inheritance: Shop.Domain.Order derives from base class Entity",
		"Explicit implementation: Shop.Domain.Order declares that it implements IAggregateRoot.",
		filepath.Join("Domain", "Order.Totals.cs") + ":5",
	} {
		if !strings.Contains(result.stdout, want) {
			t.Errorf("explanation lacks %q:\n%s", want, result.stdout)
		}
	}
}

func TestCSharpComponentDiagram(t *testing.T) {
	output := filepath.Join(t.TempDir(), "components.puml")
	packageCLISuccess(t, "component", filepath.Join(csharpFixture, "project"), "--boundary-config", "../../testdata/component/csharp/architecture.yaml", "--no-cache", "-o", output)
	diagram := packageCLIRead(t, output)
	for _, want := range []string{
		`component "Application\n2 source packages" as C0`,
		`component "Domain\n2 source packages" as C1`,
		// IOrderRepository : IRepository<Order> adds a supertype-argument record.
		"C0 --> C1 : source package dependencies\\ntype records 6; import declarations 3",
		"C2 --> C0 : source package dependencies\\ntype records 1; import declarations 1",
		// The global using directive binds Order, but is no import.
		"C2 --> C1 : source package dependencies\\ntype records 2; import declarations 0",
	} {
		if !strings.Contains(diagram, want) {
			t.Errorf("component diagram lacks %q:\n%s", want, diagram)
		}
	}
}

func TestCSharpDiffCommandsMergePartialTypes(t *testing.T) {
	root := packageDiffRepo(t, "csharp")
	packageCLIWrite(t, filepath.Join(root, "App.csproj"), "<Project Sdk=\"Microsoft.NET.Sdk\" />\n")
	packageCLIWrite(t, filepath.Join(root, "Order.cs"), "namespace Shop.Orders;\npublic partial class Order { Line line; }\npublic class Line { }\n")
	parts := filepath.Join(root, "Order.Pricing.cs")
	packageCLIWrite(t, parts, "using Shop.Pricing;\nnamespace Shop.Orders;\npublic partial class Order { Money total; }\n")
	packageCLIWrite(t, filepath.Join(root, "Pricing.cs"), "namespace Shop.Pricing { public class Money { } public class Tax { } }\nnamespace Shop.Audit { public class Entry { } }\n")
	base := packageDiffCommit(t, root, "base")
	packageCLIWrite(t, parts, "using Shop.Pricing;\nnamespace Shop.Orders;\npublic partial class Order { Tax tax; }\n")
	head := packageDiffCommit(t, root, "change a partial part")

	output := filepath.Join(root, "class-diff.puml")
	packageCLISuccess(t, "diff", base+".."+head, "-o", output)
	diagram := packageCLIRead(t, output)
	if !strings.Contains(diagram, `class "Order" as T_Shop_Orders_Order #lightyellow`) || strings.Count(diagram, `class "Order"`) != 1 {
		t.Fatalf("partial type was not one modified class:\n%s", diagram)
	}

	code, err, report, stderr := runRelationshipCLI("diff", base+".."+head, "--report", "relationships", "--language", "csharp")
	if code != exitOK || err != nil {
		t.Fatalf("partial parts treated as duplicates: code %d, error %v\n%s", code, err, stderr)
	}
	for _, want := range []string{
		"removed Shop.Orders.Order -> Shop.Pricing.Money [field]",
		"added Shop.Orders.Order -> Shop.Pricing.Tax [field]",
	} {
		if !strings.Contains(report, want) {
			t.Errorf("relationship report lacks %q:\n%s", want, report)
		}
	}
	if strings.Contains(report, "Shop.Orders.Line") {
		t.Errorf("unchanged relationship reported:\n%s", report)
	}
	// --include selects declarations by namespace even when one file
	// declares several.
	code, err, report, _ = runRelationshipCLI("diff", base+".."+head, "--report", "relationships", "--include", "Shop.Audit")
	if code != exitOK || err != nil || strings.Contains(report, "Shop.Orders.Order ->") {
		t.Fatalf("include did not scope by namespace: code %d, error %v\n%s", code, err, report)
	}

	packageOutput := filepath.Join(root, "package-diff.puml")
	packageCLISuccess(t, "diff", base+".."+head, "--diagram", "package", "-o", packageOutput)
	if diagram := packageCLIRead(t, packageOutput); !strings.Contains(diagram, "Shop<U+002E>Orders") || !strings.Contains(diagram, "Shop<U+002E>Pricing") {
		t.Fatalf("package diff lacks namespaces:\n%s", diagram)
	}
}

func TestCSharpGlobalUsingsApplyWithinTheirProject(t *testing.T) {
	root := packageDiffRepo(t, "csharp")
	for path, content := range map[string]string{
		"Domain/Domain.csproj":    "<Project Sdk=\"Microsoft.NET.Sdk\" />\n",
		"Domain/Order.cs":         "namespace Shop.Domain;\npublic class Order { }\n",
		"Api/Api.csproj":          "<Project Sdk=\"Microsoft.NET.Sdk\" />\n",
		"Api/GlobalUsings.cs":     "global using Shop.Domain;\n",
		"Api/Handlers/Handler.cs": "namespace Shop.Api;\npublic class Handler { }\n",
		"Web/Web.csproj":          "<Project Sdk=\"Microsoft.NET.Sdk\" />\n",
		"Web/Page.cs":             "namespace Shop.Web;\npublic class Page { }\n",
	} {
		packageCLIWrite(t, filepath.Join(root, filepath.FromSlash(path)), content)
	}
	base := packageDiffCommit(t, root, "base")
	packageCLIWrite(t, filepath.Join(root, "Api", "Handlers", "Handler.cs"), "namespace Shop.Api;\npublic class Handler { Order order; }\n")
	packageCLIWrite(t, filepath.Join(root, "Web", "Page.cs"), "namespace Shop.Web;\npublic class Page { Order order; }\n")
	head := packageDiffCommit(t, root, "refer to Order")

	// The Web project does not see the Api project's global using directive.
	output := filepath.Join(t.TempDir(), "class.puml")
	packageCLISuccess(t, "class", root, "--no-cache", "-o", output)
	diagram := packageCLIRead(t, output)
	if !strings.Contains(diagram, `T_Shop_Api_Handler --> "1" T_Shop_Domain_Order`) || strings.Contains(diagram, "T_Shop_Web_Page -->") {
		t.Fatalf("working tree class diagram:\n%s", diagram)
	}
	code, err, report, stderr := runRelationshipCLI("diff", base+".."+head, "--report", "relationships", "--language", "csharp")
	if code != exitOK || err != nil {
		t.Fatalf("relationship diff: code %d, error %v\n%s", code, err, stderr)
	}
	if !strings.Contains(report, "added Shop.Api.Handler -> Shop.Domain.Order [field]") || strings.Contains(report, "Shop.Web.Page ->") {
		t.Fatalf("Git snapshot relationship report:\n%s", report)
	}
}

func TestCSharpRelationshipReportAcceptsNamesakes(t *testing.T) {
	root := packageDiffRepo(t, "csharp")
	widget := filepath.Join(root, "Widget.cs")
	packageCLIWrite(t, widget, "namespace App;\n#if NET8_0\npublic class Widget { Gadget modern; }\n#else\npublic class Widget { Gadget legacy; }\n#endif\npublic class Gadget { }\nfile class Helper { }\n")
	packageCLIWrite(t, filepath.Join(root, "Other.cs"), "namespace App;\nfile class Helper { Gadget gadget; }\n")
	base := packageDiffCommit(t, root, "base")
	packageCLIWrite(t, widget, "namespace App;\n#if NET8_0\npublic class Widget { Gadget modern; }\n#else\npublic class Widget { }\n#endif\npublic class Gadget { }\nfile class Helper { }\n")
	head := packageDiffCommit(t, root, "drop a branch field")
	packageCLIWrite(t, filepath.Join(root, "Duplicate.cs"), "namespace App;\npublic class Gadget { }\n")
	duplicate := packageDiffCommit(t, root, "duplicate declaration")

	code, err, report, stderr := runRelationshipCLI("diff", base+".."+head, "--report", "relationships", "--language", "csharp")
	if code != exitOK || err != nil {
		t.Fatalf("namesakes treated as duplicates: code %d, error %v\n%s", code, err, stderr)
	}
	if !strings.Contains(report, "evidence-changed App.Widget -> App.Gadget [field] (evidence: 2 -> 1)") || strings.Contains(report, "App.Helper") {
		t.Fatalf("namesake relationships not joined by name:\n%s", report)
	}
	code, err, _, _ = runRelationshipCLI("diff", head+".."+duplicate, "--report", "relationships", "--language", "csharp")
	if code != exitParse || err == nil || !strings.Contains(err.Error(), `ambiguous type "App.Gadget"`) {
		t.Fatalf("duplicate declaration joined snapshots: code %d, error %v", code, err)
	}
}

func TestCSharpAntiConstraintsAndFileLocalTypesInDiagrams(t *testing.T) {
	root := t.TempDir()
	packageCLIWrite(t, filepath.Join(root, "Holder.cs"), "namespace N; public class Item { } public class Holder<T> where T : allows ref struct { public Item I; }\n")
	packageCLIWrite(t, filepath.Join(root, "a.cs"), "namespace N; file class Helper { public int A; } public class UsesA { private Helper h; }\n")
	packageCLIWrite(t, filepath.Join(root, "b.cs"), "namespace N; file class Helper { public string B; } public class UsesB { private Helper h; }\n")
	output := filepath.Join(t.TempDir(), "class.puml")
	packageCLISuccess(t, "class", root, "--no-cache", "-o", output)
	var edges []string
	for _, line := range strings.Split(packageCLIRead(t, output), "\n") {
		if strings.Contains(line, "-->") {
			edges = append(edges, strings.TrimSpace(line))
		}
	}
	want := []string{`T_N_Holder_1 --> "1" T_N_Item`, `T_N_UsesA --> "1" T_N_Helper`, `T_N_UsesB --> "1" T_N_Helper_2`}
	if strings.Join(edges, "\n") != strings.Join(want, "\n") {
		t.Fatalf("edges = %q, want %q", edges, want)
	}
}

func TestCSharpActivityAndStateAreUnsupported(t *testing.T) {
	root := t.TempDir()
	packageCLIWrite(t, filepath.Join(root, "Flow.cs"), "namespace App; public class Flow { public void Run() { } }\n")
	definition := filepath.Join(root, "machine.yaml")
	packageCLIWrite(t, definition, "version: 1\ntype: Connection\nfield: phase\ninitial: closed\nstates:\n  - name: closed\n    value: CLOSED\n  - name: open\n    value: OPEN\ntransitions:\n  - from: closed\n    to: open\n    event: Connect\n")
	output := filepath.Join(t.TempDir(), "out.puml")
	for _, args := range [][]string{
		{"activity", root, "--function=Run"},
		{"state", root, "--state-config", definition},
	} {
		result := packageCLIRun(append(args, "-o", output)...)
		want := args[0] + " diagrams do not support C# sources; supported languages: java and go"
		if result.code != exitArgs || result.err == nil || result.err.Error() != want {
			t.Errorf("%s: code=%d err=%v, want exit %d and %q", args[0], result.code, result.err, exitArgs, want)
		}
	}
}

func TestCSharpProjectMarkerSelectsLanguage(t *testing.T) {
	root := t.TempDir()
	// The work tree bounds the marker search above the target.
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	packageCLIWrite(t, filepath.Join(root, "src", "App.cs"), "namespace App; public class App { }\n")
	packageCLIWrite(t, filepath.Join(root, "src", "Tool.java"), "class Tool { }\n")
	output := filepath.Join(t.TempDir(), "class.puml")
	if result := packageCLIRun("class", filepath.Join(root, "src"), "--no-cache", "-o", output); result.err == nil || !strings.Contains(result.err.Error(), "--language java or --language csharp") {
		t.Fatalf("mixed sources without a marker: %+v", result)
	}
	packageCLIWrite(t, filepath.Join(root, "App.csproj"), "<Project />\n")
	packageCLISuccess(t, "class", filepath.Join(root, "src"), "--no-cache", "-o", output)
	if diagram := packageCLIRead(t, output); !strings.Contains(diagram, `class "App" as T_App_App`) {
		t.Fatalf("csproj marker did not select C#:\n%s", diagram)
	}
}

func TestWatchCSharpScopeIgnoresGeneratedFiles(t *testing.T) {
	root := watchTestRoot(t)
	t.Chdir(root)
	packageCLIWrite(t, "src/Order.cs", "namespace Shop; class Order { }")
	req := watchTestRequest(t, "src")
	plan := watchTestPlan(t, req)
	if _, exists := plan.snapshot[filepath.Join(root, "src/Order.cs")]; !exists {
		t.Fatalf("C# source not observed: %v", plan.snapshot)
	}
	for _, generated := range []string{"src/Order.g.cs", "src/Form1.Designer.cs", "src/obj/App.AssemblyInfo.cs", "src/View.g.i.cs"} {
		packageCLIWrite(t, generated, "namespace Shop; partial class Order { }")
	}
	after := watchTestPlan(t, req)
	if len(after.snapshot) != len(plan.snapshot) {
		t.Fatalf("generated C# files changed the observed scope: %v", after.snapshot)
	}
	packageCLIWrite(t, "src/Customer.cs", "namespace Shop; class Customer { }")
	if _, exists := watchTestPlan(t, req).snapshot[filepath.Join(root, "src/Customer.cs")]; !exists {
		t.Fatal("new C# source not observed")
	}
}

func TestWatchObservesCSharpProjectMarkerPatterns(t *testing.T) {
	root := watchTestRoot(t)
	t.Chdir(root)
	packageCLIWrite(t, "src/Order.cs", "namespace Shop; class Order { }")
	req := watchTestRequest(t, "src")
	before := watchTestPlan(t, req)
	packageCLIWrite(t, "src/Shop.csproj", "<Project />\n")
	after := watchTestPlan(t, req)
	key := filepath.Join(root, "src", "*.csproj")
	if after.snapshot[key] == before.snapshot[key] {
		t.Fatal("adding a .csproj marker did not change the watch observation")
	}
	if err := os.Remove(filepath.Join(root, "src", "Shop.csproj")); err != nil {
		t.Fatal(err)
	}
	if removed := watchTestPlan(t, req); removed.snapshot[key] != before.snapshot[key] {
		t.Fatal("removing the .csproj marker was not observed")
	}
}
