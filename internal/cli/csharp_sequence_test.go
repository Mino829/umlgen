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

func TestCSharpSequenceMissingEntryKeepsOutput(t *testing.T) {
	prior := filepath.Join(t.TempDir(), "out.puml")
	packageCLIWrite(t, prior, "prior\n")
	missing := packageCLIRun("sequence", filepath.Join("..", "..", "testdata", "sequence", "csharp"), "--language", "csharp", "--entry", "Shop.Checkout.Nope", "-o", prior)
	if missing.err == nil || packageCLIRead(t, prior) != "prior\n" {
		t.Fatalf("missing entry must fail and keep prior output: err=%v", missing.err)
	}
}
