package cli

import (
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

var typeScriptSequenceFixture = filepath.Join("..", "..", "testdata", "sequence", "typescript")

// typeScriptSequence runs the TypeScript fixture and returns the decoded
// diagram. Output is written under t.TempDir().
func typeScriptSequence(t *testing.T, entry string, extra ...string) (packageCLIResult, string) {
	t.Helper()
	output := filepath.Join(t.TempDir(), "out.puml")
	args := append([]string{"sequence", typeScriptSequenceFixture, "--language", "typescript", "--entry", entry, "-o", output}, extra...)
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

func TestTypeScriptSequenceDirectCallsControlAndAsync(t *testing.T) {
	result, out := typeScriptSequence(t, "Checkout.placeOrder")
	if result.err != nil {
		t.Fatalf("err=%v", result.err)
	}
	requireInOrder(t, out, "Checkout.input", ": total", ": discount", "Checkout.check", "Checkout.notify", "Checkout.reject",
		"Checkout.log", ": Repository.save", ": callback",
		"async call; awaited, may suspend: Checkout.saveAsync", "Checkout.placeOrder/local", ": now")
	for _, want := range []string{
		"alt if (valid && this.check())",
		"loop for line of order.lines",
		"seqshop/repository.MemoryRepository.save(Order)",
		"seqshop/repository.SqlRepository.save(Order)",
		"[interface; body not expanded]",
		"[function-value; body not expanded]",
		"[unresolved; body not expanded]",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	// An arrow function is created, never executed; its callee must not be a message.
	if strings.Contains(out, "Checkout.cleanup") {
		t.Errorf("arrow body must not execute:\n%s", out)
	}
}

func TestTypeScriptSequenceExceptionRegionsAndRecursion(t *testing.T) {
	result, out := typeScriptSequence(t, "Checkout.exceptional")
	if result.err != nil {
		t.Fatalf("err=%v", result.err)
	}
	requireInOrder(t, out, "try/catch/finally", ": try\n", "Checkout.notify", "catch e", "Checkout.reject", "finally (on normal and exceptional exits)", "Checkout.done")
	if strings.Contains(out, "Checkout.cleanup") {
		t.Errorf("continuation after the try barrier must not be drawn as unconditional:\n%s", out)
	}
	result, out = typeScriptSequence(t, "recur")
	if result.err != nil || !strings.Contains(out, "Recursive call body omitted") {
		t.Fatalf("recursion must be reported as omitted: err=%v\n%s", result.err, out)
	}
	result, out = typeScriptSequence(t, "Checkout.placeOrder", "--max-call-depth", "0")
	if result.err != nil || strings.Contains(out, ": discount") || !strings.Contains(out, ": total") {
		t.Fatalf("depth 0 keeps entry calls only: err=%v out=%s", result.err, out)
	}
}

func TestTypeScriptSequenceMessageAndParticipantLimits(t *testing.T) {
	result, out := typeScriptSequence(t, "Checkout.placeOrder", "--max-messages", "2")
	if result.code != exitOK || result.err != nil {
		t.Fatalf("message cap: code=%d err=%v", result.code, result.err)
	}
	requireInOrder(t, out, "Checkout.input", ": total", "Message budget reached; remaining source projection omitted")
	if strings.Count(out, " -> ") != 2 || strings.Contains(out, ": now") {
		t.Fatalf("expected exactly two messages:\n%s", out)
	}
	result, out = typeScriptSequence(t, "Checkout.placeOrder", "--max-participants", "1")
	if result.code != exitOK || result.err != nil {
		t.Fatalf("participant cap: code=%d err=%v", result.code, result.err)
	}
	requireInOrder(t, out, "Participant budget reached; calls requiring additional participants omitted")
	if strings.Count(out, "\nparticipant ") != 1 || strings.Contains(out, ": total") {
		t.Fatalf("only the entry participant may appear:\n%s", out)
	}
}

func TestTypeScriptSequenceDynamicCandidatesAndHierarchy(t *testing.T) {
	_, out := typeScriptSequence(t, "Checkout.dynamic")
	for _, want := range []string{"[dynamic; body not expanded]", "[virtual; body not expanded]", "possible targets, not a trace"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	_, out = typeScriptSequence(t, "View")
	requireInOrder(t, out, ": label", ": label", ": <Panel>")
	if strings.Contains(out, "<div>") || strings.Contains(out, "<b>") {
		t.Errorf("intrinsic tags are not components:\n%s", out)
	}
	_, out = typeScriptSequence(t, "Derived.constructor")
	requireInOrder(t, out, "Base.constructor", "Base.init", "Derived.prepare")
	_, out = typeScriptSequence(t, "Derived.hook")
	requireInOrder(t, out, "Base.hook")
	_, out = typeScriptSequence(t, "Derived.useAccessors")
	requireInOrder(t, out, "virtual: Base.total.set", "virtual: Base.total.get")
	_, out = typeScriptSequence(t, "Tools.helper")
	requireInOrder(t, out, "Tools.inner")
	_, out = typeScriptSequence(t, "seqshop/defaults.default")
	requireInOrder(t, out, "helper")
}

func TestTypeScriptSequenceExplain(t *testing.T) {
	result, _ := typeScriptSequence(t, "Checkout.placeOrder", "--explain")
	if result.err != nil {
		t.Fatalf("err=%v", result.err)
	}
	for _, want := range []string{"TypeScript binding uses selected sources with Tree-sitter", "Binding reason: interface member", "Selected declaration: seqshop/checkout.Checkout.saveAsync(Order)", "Awaited"} {
		if !strings.Contains(result.stdout, want) {
			t.Errorf("explain missing %q:\n%s", want, result.stdout)
		}
	}
}

func TestTypeScriptSequenceEntryForms(t *testing.T) {
	absolute, err := filepath.Abs(typeScriptSequenceFixture)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range []string{
		"placeOrder",
		"Checkout.placeOrder",
		"seqshop/checkout.Checkout.placeOrder",
		"seqshop/checkout.Checkout.placeOrder(Order,boolean)",
		absolute + "::seqshop/checkout.Checkout.placeOrder(Order,boolean)",
	} {
		result, out := typeScriptSequence(t, entry)
		if result.err != nil || !strings.Contains(out, ": total") {
			t.Errorf("entry %q: err=%v\n%s", entry, result.err, out)
		}
	}
	result, out := typeScriptSequence(t, "Checkout.placeOrder/local")
	if result.err != nil || !strings.Contains(out, ": now") {
		t.Fatalf("nested entry: err=%v\n%s", result.err, out)
	}
	missing := filepath.Join(t.TempDir(), "out.puml")
	packageCLIWrite(t, missing, "prior\n")
	result = packageCLIRun("sequence", typeScriptSequenceFixture, "--language", "typescript", "--entry", "Checkout.nope", "-o", missing)
	if result.err == nil || packageCLIRead(t, missing) != "prior\n" {
		t.Fatalf("missing entry must fail and keep prior output: err=%v", result.err)
	}
}

func TestTypeScriptSequenceAmbiguousEntry(t *testing.T) {
	root := t.TempDir()
	packageCLIWrite(t, filepath.Join(root, "package.json"), `{"name": "amb"}`)
	packageCLIWrite(t, filepath.Join(root, "a.ts"), "export function run() {}")
	packageCLIWrite(t, filepath.Join(root, "b.ts"), "export function run() {}")
	output := filepath.Join(t.TempDir(), "out.puml")
	result := packageCLIRun("sequence", root, "--language", "typescript", "--entry", "run", "-o", output)
	if result.code != exitArgs || result.err == nil || !strings.Contains(result.err.Error(), "amb/a.run") || !strings.Contains(result.err.Error(), "amb/b.run") {
		t.Fatalf("code=%d err=%v, want an ambiguity error listing both candidates", result.code, result.err)
	}
}

func TestTypeScriptSequenceConfigAutoAndJavaRelease(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "umlgen.yaml")
	output := filepath.Join(t.TempDir(), "out.puml")
	fixture, err := filepath.Abs(typeScriptSequenceFixture)
	if err != nil {
		t.Fatal(err)
	}
	packageCLIWrite(t, cfg, "language: typescript\nsource: ["+filepath.ToSlash(fixture)+"]\ndiagrams:\n  sequence:\n    entry: Checkout.placeOrder\n")
	packageCLISuccess(t, "--config", cfg, "sequence", "-o", output, "--quiet")
	if !strings.Contains(packageCLIRead(t, output), ": total") {
		t.Fatalf("configured entry was not used:\n%s", packageCLIRead(t, output))
	}
	auto := filepath.Join(t.TempDir(), "auto.puml")
	packageCLISuccess(t, "sequence", typeScriptSequenceFixture, "--language", "auto", "--entry", "Checkout.placeOrder", "-o", auto, "--quiet")
	if text := packageCLIRead(t, auto); !strings.Contains(text, "language: typescript") {
		t.Fatalf("auto must select TypeScript:\n%s", text)
	}
	rejected := packageCLIRun("sequence", typeScriptSequenceFixture, "--language", "typescript", "--entry", "Checkout.placeOrder", "--java-release", "21", "-o", output)
	if rejected.code != exitArgs || rejected.err == nil {
		t.Fatalf("--java-release must be rejected: code=%d err=%v", rejected.code, rejected.err)
	}
}
