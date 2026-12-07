package cli

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

var kotlinSequenceFixture = filepath.Join("..", "..", "testdata", "sequence", "kotlin")

// kotlinSequence runs the Kotlin fixture and returns the decoded diagram.
// Output is written under t.TempDir().
func kotlinSequence(t *testing.T, dir, entry string, extra ...string) (packageCLIResult, string) {
	t.Helper()
	output := filepath.Join(t.TempDir(), "out.puml")
	args := append([]string{"sequence", dir, "--language", "kotlin", "--entry", entry, "-o", output}, extra...)
	result := packageCLIRun(args...)
	if result.err != nil && result.code != exitParse {
		return result, ""
	}
	text := packageCLIRead(t, output)
	return result, plantumlEscape.ReplaceAllStringFunc(text, func(m string) string {
		n, _ := strconv.ParseInt(m[3:7], 16, 32)
		return string(rune(n))
	})
}

func requireAll(t *testing.T, out string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

func TestKotlinSequenceDirectCallsAndControlRegions(t *testing.T) {
	result, out := kotlinSequence(t, kotlinSequenceFixture, "Checkout.placeOrder")
	if result.err != nil {
		t.Fatalf("err=%v", result.err)
	}
	requireInOrder(t, out, ": Checkout.input", ": total", ": discount", "Checkout.check", "Checkout.notify", "Checkout.reject",
		"Checkout.log", ": Repository.save", "Checkout.express", "Checkout.standard", "Checkout.placeOrder/stamp", ": now")
	requireAll(t, out,
		"opt short-circuit && right operand",
		"alt if valid && check(order)",
		"loop for line in order.lines",
		"group when (order.priority)",
		"else 2, 3",
		"[interface; body not expanded]",
		"seqshop.MemoryRepository.save(Order)",
		"seqshop.SqlRepository.save(Order)",
		"Kotlin: binding is Tree-sitter source analysis, not kotlinc",
	)
}

func TestKotlinSequenceExceptionRegionsRecursionAndLimits(t *testing.T) {
	result, out := kotlinSequence(t, kotlinSequenceFixture, "Checkout.exceptional")
	if result.err != nil {
		t.Fatalf("err=%v", result.err)
	}
	requireInOrder(t, out, "try/catch/finally", "Checkout.notify", "catch e: IllegalStateException", "Checkout.reject", "finally (on normal and exceptional exits)", "Checkout.done")
	if strings.Contains(out, "Checkout.cleanup") {
		t.Errorf("continuation after the try barrier must not be drawn as unconditional:\n%s", out)
	}
	result, out = kotlinSequence(t, kotlinSequenceFixture, "Checkout.recur")
	if result.err != nil || !strings.Contains(out, "Recursive call body omitted") {
		t.Fatalf("recursion must be reported as omitted: err=%v\n%s", result.err, out)
	}
	result, out = kotlinSequence(t, kotlinSequenceFixture, "Checkout.placeOrder", "--max-call-depth", "0")
	if result.err != nil || strings.Contains(out, ": now") || !strings.Contains(out, ": total") {
		t.Fatalf("depth 0 keeps entry calls only: err=%v out=%s", result.err, out)
	}
	result, out = kotlinSequence(t, kotlinSequenceFixture, "Checkout.placeOrder", "--max-messages", "2")
	if result.code != exitOK || result.err != nil {
		t.Fatalf("message cap: code=%d err=%v", result.code, result.err)
	}
	requireInOrder(t, out, "Checkout.input", ": total", "Message budget reached; remaining source projection omitted")
	if strings.Count(out, " -> ") != 2 {
		t.Fatalf("expected exactly two messages:\n%s", out)
	}
	result, out = kotlinSequence(t, kotlinSequenceFixture, "Checkout.placeOrder", "--max-participants", "1")
	if result.code != exitOK || result.err != nil {
		t.Fatalf("participant cap: code=%d err=%v", result.code, result.err)
	}
	requireInOrder(t, out, "Participant budget reached; calls requiring additional participants omitted")
	if strings.Count(out, "\nparticipant ") != 1 || strings.Contains(out, ": total") {
		t.Fatalf("only the entry participant may appear:\n%s", out)
	}
}

func TestKotlinSequenceSuspendAndCoroutines(t *testing.T) {
	result, out := kotlinSequence(t, kotlinSequenceFixture, "Checkout.sync")
	if result.err != nil {
		t.Fatalf("err=%v", result.err)
	}
	requireInOrder(t, out, "suspend call; may suspend: Checkout.fetch", "suspend call; may suspend: delay",
		"async launch; no join: launch", "async launch; no join: async", "suspend call; may suspend: deferred.await",
		"suspend call; may suspend: withContext", ": Checkout.log",
		"Kotlin: a suspend call may suspend; launch/async start coroutines that are not joined")
	// A launched coroutine is not joined: its body is not expanded in place.
	if strings.Contains(out, "Checkout.notify") {
		t.Errorf("the launch body must not run in place:\n%s", out)
	}
	result, out = kotlinSequence(t, kotlinSequenceFixture, "Checkout.sync/lambda@64:22")
	if result.err != nil || !strings.Contains(out, ": Checkout.notify") {
		t.Fatalf("the launched lambda is an entry of its own: err=%v\n%s", result.err, out)
	}
}

func TestKotlinSequenceScopeFunctions(t *testing.T) {
	result, out := kotlinSequence(t, kotlinSequenceFixture, "Checkout.scoped")
	if result.err != nil {
		t.Fatalf("err=%v", result.err)
	}
	requireInOrder(t, out, "opt ?. only when the receiver is not null", ": Checkout.notify", ": Receipt.constructor", ": Receipt.stamp",
		": Audit.record", "loop repeat(2)", ": Checkout.log", "return@also leaves only the inlined lambda", ": Checkout.express")
}

func TestKotlinSequenceDynamicCandidatesAndHierarchy(t *testing.T) {
	_, out := kotlinSequence(t, kotlinSequenceFixture, "Checkout.dynamic")
	requireInOrder(t, out, "[function-value; body not expanded]", "[virtual; body not expanded]", "Checkout.dynamic/lambda@48:22",
		"[lazy; body not expanded]", ": Order.summarize", ": Derived.constructor", ": Derived.describe")
	requireAll(t, out, "possible targets, not a trace", "seqshop.Derived.describe()", "seqshop.Checkout.rates.lazy()")
	_, out = kotlinSequence(t, kotlinSequenceFixture, "seqshop.Derived.constructor()")
	requireInOrder(t, out, ": Derived.constructor", ": Base.constructor", ": Base.format", ": Base.prepare", ": Base.finalMember")
	_, out = kotlinSequence(t, kotlinSequenceFixture, "shapes")
	requireInOrder(t, out, ": Square.constructor", ": Shape.constructor", ": Shape.render", "[virtual; body not expanded]", "seqshop.Square.area()",
		"seqshop.Failure.show()", "seqshop.Mode.FAST.speed()", ": Mode.FAST.speed")
	_, out = kotlinSequence(t, kotlinSequenceFixture, "Formatter.use")
	// Literal kinds decide five calls, including the named format(value = 3);
	// the type of "x".length is not proven, so that call keeps candidates.
	if got := strings.Count(out, "s0 -> s0 : Formatter.format"); got != 5 {
		t.Errorf("want 5 direct format calls, got %d:\n%s", got, out)
	}
	requireAll(t, out, "[unresolved; body not expanded]", "seqshop.Formatter.format(Int)", "seqshop.Formatter.format(String,Boolean)")
	_, out = kotlinSequence(t, kotlinSequenceFixture, "Checkout.pricing")
	requireInOrder(t, out, ": Money.plus", ": Money.merge", ": Checkout.Companion.create", ": Registry.register", ": Order.total.get", ": Order.note.set")
}

func TestKotlinSequenceExplain(t *testing.T) {
	result, _ := kotlinSequence(t, kotlinSequenceFixture, "Checkout.sync", "--explain")
	if result.err != nil {
		t.Fatalf("err=%v", result.err)
	}
	requireAll(t, result.stdout, "Kotlin binding uses selected sources with Tree-sitter, not kotlinc", "Binding reason: final member",
		"Selected declaration: seqshop.Checkout.fetch(Order)", "Awaited", "Binding reason: kotlinx.coroutines launch starts a coroutine")
}

func TestKotlinSequenceEntryForms(t *testing.T) {
	absolute, err := filepath.Abs(kotlinSequenceFixture)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range [][2]string{
		{"placeOrder", ": total"},
		{"Checkout.placeOrder", ": total"},
		{"seqshop.Checkout.placeOrder", ": total"},
		{"seqshop.Checkout.placeOrder(Order,Boolean)", ": total"},
		{absolute + "::seqshop.Checkout.placeOrder(Order,Boolean)", ": total"},
		{"Checkout.placeOrder/stamp", ": now"},
		{"seqshop.Checkout.constructor(Repository,Audit)", "Checkout.constructor"},
		{"Order.total.get", ": Order.computeTotal"},
		{"Order.note.set", ": Order.audit"},
		{"Checkout.Companion.create", ": Checkout.constructor"},
		{"Checkout.rates.lazy", ": Checkout.loadRates"},
		{"Registry.init", ": Registry.reset"},
		{"Money.merge", ": Money.plus"},
		{"seqshop.merge(this Money,Money)", ": Money.plus"},
		{"Checkout.dynamic/lambda@48:22", ": Checkout.log"},
		{"seqshop.total", ": Money.constructor"},
	} {
		entry, want := tc[0], tc[1]
		result, out := kotlinSequence(t, kotlinSequenceFixture, entry)
		if result.err != nil || !strings.Contains(out, want) {
			t.Errorf("entry %q: err=%v, want %q in:\n%s", entry, result.err, want, out)
		}
	}
	missing := filepath.Join(t.TempDir(), "out.puml")
	packageCLIWrite(t, missing, "prior\n")
	result := packageCLIRun("sequence", kotlinSequenceFixture, "--language", "kotlin", "--entry", "Checkout.nope", "-o", missing)
	if result.err == nil || packageCLIRead(t, missing) != "prior\n" {
		t.Fatalf("missing entry must fail and keep prior output: err=%v", result.err)
	}
}

func TestKotlinSequenceAmbiguousEntry(t *testing.T) {
	root := t.TempDir()
	packageCLIWrite(t, filepath.Join(root, "A.kt"), "package a\n\nfun run() {}\n")
	packageCLIWrite(t, filepath.Join(root, "B.kt"), "package b\n\nfun run() {}\n")
	output := filepath.Join(t.TempDir(), "out.puml")
	result := packageCLIRun("sequence", root, "--language", "kotlin", "--entry", "run", "-o", output)
	if result.code != exitArgs || result.err == nil || !strings.Contains(result.err.Error(), "a.run()") || !strings.Contains(result.err.Error(), "b.run()") {
		t.Fatalf("code=%d err=%v, want an ambiguity error listing both candidates", result.code, result.err)
	}
}

func TestKotlinSequenceConfigAutoAndJavaRelease(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "umlgen.yaml")
	output := filepath.Join(t.TempDir(), "out.puml")
	fixture, err := filepath.Abs(kotlinSequenceFixture)
	if err != nil {
		t.Fatal(err)
	}
	packageCLIWrite(t, cfg, "language: kotlin\nsource: ["+filepath.ToSlash(fixture)+"]\ndiagrams:\n  sequence:\n    entry: Checkout.placeOrder\n")
	packageCLISuccess(t, "--config", cfg, "sequence", "-o", output, "--quiet")
	if !strings.Contains(packageCLIRead(t, output), ": total") {
		t.Fatalf("configured entry was not used:\n%s", packageCLIRead(t, output))
	}
	auto := filepath.Join(t.TempDir(), "auto.puml")
	packageCLISuccess(t, "sequence", kotlinSequenceFixture, "--language", "auto", "--entry", "Checkout.placeOrder", "-o", auto, "--quiet")
	if text := packageCLIRead(t, auto); !strings.Contains(text, "language: kotlin") {
		t.Fatalf("auto must select Kotlin:\n%s", text)
	}
	rejected := packageCLIRun("sequence", kotlinSequenceFixture, "--language", "kotlin", "--entry", "Checkout.placeOrder", "--java-release", "21", "-o", output)
	if rejected.code != exitArgs || rejected.err == nil {
		t.Fatalf("--java-release must be rejected: code=%d err=%v", rejected.code, rejected.err)
	}
	jvm := packageCLIRun("sequence", kotlinSequenceFixture, "--language", "jvm", "--entry", "Checkout.placeOrder", "-o", output)
	if jvm.code != exitArgs || jvm.err == nil || !strings.HasSuffix(jvm.err.Error(), "supported languages: java, go, csharp, typescript, kotlin, and python") {
		t.Fatalf("--language jvm must stay unsupported: code=%d err=%v", jvm.code, jvm.err)
	}
}

func TestKotlinSequenceSyntaxErrorKeepsPartialDiagram(t *testing.T) {
	root := t.TempDir()
	entries, err := os.ReadDir(kotlinSequenceFixture)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		content, err := os.ReadFile(filepath.Join(kotlinSequenceFixture, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		packageCLIWrite(t, filepath.Join(root, entry.Name()), string(content))
	}
	packageCLIWrite(t, filepath.Join(root, "Broken.kt"), "package seqshop\n\nclass Broken {\n    fun broken( {\n}\n")
	result, out := kotlinSequence(t, root, "Checkout.placeOrder")
	if result.code != exitParse || result.err == nil || !strings.Contains(out, ": total") || !strings.Contains(out, "syntax-error") {
		t.Fatalf("a syntax error must give exit 3 with a partial diagram: code=%d err=%v\n%s", result.code, result.err, out)
	}
}
