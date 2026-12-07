package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/Mino829/umlgen/internal/scanner"
)

var pythonSequenceFixture = filepath.Join("..", "..", "testdata", "sequence", "python")

// pythonSequence runs the Python fixture and returns the decoded diagram.
// Output is written under t.TempDir().
func pythonSequence(t *testing.T, dir, entry string, extra ...string) (packageCLIResult, string) {
	t.Helper()
	output := filepath.Join(t.TempDir(), "out.puml")
	args := append([]string{"sequence", dir, "--language", "python", "--entry", entry, "-o", output}, extra...)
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

func TestPythonSequenceDirectCallsAndControlRegions(t *testing.T) {
	result, out := pythonSequence(t, pythonSequenceFixture, "Checkout.place_order")
	if result.err != nil {
		t.Fatalf("err=%v", result.err)
	}
	requireInOrder(t, out, ": subtotal", "order.compute_total", ": discount", ": rate", "opt short-circuit and right operand",
		": Checkout.__check", "alt if express and self.__check(order)", ": Checkout.__notify", "alt elif order.priority > 1",
		": Checkout.__reject", ": log", "loop for line in order.lines", ": log", "self.repo.save", ": Receipt.__init__",
		": Receipt.stamp", ": Receipt.describe", ": Checkout.place_order/stamp", ": now")
	requireAll(t, out,
		"[interface; body not expanded]",
		"seqshop.repository.MemoryRepository.save(self,order)",
		"seqshop.repository.SqlRepository.save(self,order)",
		"[virtual; body not expanded]",
		"Python: binding is Tree-sitter source analysis, not an interpreter or type checker",
	)
}

func TestPythonSequenceRegionsComprehensionsAndLambdas(t *testing.T) {
	result, out := pythonSequence(t, pythonSequenceFixture, "Checkout.regions")
	if result.err != nil {
		t.Fatalf("err=%v", result.err)
	}
	requireInOrder(t, out, "group match order.priority", "alt case 0", ": log", "else case _", ": log",
		"loop while order.priority > 0", ": log", "path ends in current callable/region: break",
		"opt while-else: only when the loop ends without break", ": log",
		"loop comprehension for line in order.lines", ": check",
		"generator expression: elements are evaluated only when the generator is iterated",
		"alt conditional expression if order.priority", ": log", "else otherwise", ": now",
		": Checkout.regions/lambda@", ": log")
	// Creating the lambda does not run it; only the call does, once.
	if got := strings.Count(out, "Checkout.regions/lambda@"); got != 1 {
		t.Errorf("the lambda body must run only at its call, got %d messages:\n%s", got, out)
	}
}

func TestPythonSequenceExceptionRegionsRecursionAndLimits(t *testing.T) {
	result, out := pythonSequence(t, pythonSequenceFixture, "Checkout.exceptional")
	if result.err != nil {
		t.Fatalf("err=%v", result.err)
	}
	requireInOrder(t, out, "try/except source regions", "opt source region only; execution/transfer NOT simulated: try", ": Checkout.__notify",
		"except ValueError as error", ": Checkout.__reject", "finally (on normal and exceptional exits)", ": log",
		"Unsupported control/body; continuation is not projected")
	if strings.Contains(out, "self.cleanup") {
		t.Errorf("continuation after the try barrier must not be drawn as unconditional:\n%s", out)
	}
	result, out = pythonSequence(t, pythonSequenceFixture, "Checkout.recur")
	if result.err != nil || !strings.Contains(out, "Recursive call body omitted") {
		t.Fatalf("recursion must be reported as omitted: err=%v\n%s", result.err, out)
	}
	result, out = pythonSequence(t, pythonSequenceFixture, "Checkout.place_order", "--max-call-depth", "0")
	if result.err != nil || strings.Contains(out, "order.compute_total") || !strings.Contains(out, ": subtotal") {
		t.Fatalf("depth 0 keeps entry calls only: err=%v out=%s", result.err, out)
	}
	result, out = pythonSequence(t, pythonSequenceFixture, "Checkout.place_order", "--max-messages", "2")
	if result.code != exitOK || result.err != nil {
		t.Fatalf("message cap: code=%d err=%v", result.code, result.err)
	}
	requireInOrder(t, out, ": subtotal", "order.compute_total", "Message budget reached; remaining source projection omitted")
	if strings.Count(out, " -> ") != 2 {
		t.Fatalf("expected exactly two messages:\n%s", out)
	}
	result, out = pythonSequence(t, pythonSequenceFixture, "Checkout.place_order", "--max-participants", "1")
	if result.code != exitOK || result.err != nil {
		t.Fatalf("participant cap: code=%d err=%v", result.code, result.err)
	}
	if strings.Count(out, "\nparticipant ") != 1 || strings.Contains(out, ": subtotal") ||
		!strings.Contains(out, "Participant budget reached; calls requiring additional participants omitted") {
		t.Fatalf("only the entry participant may appear:\n%s", out)
	}
}

func TestPythonSequenceAsync(t *testing.T) {
	result, out := pythonSequence(t, pythonSequenceFixture, "seqshop.sync.sync")
	if result.err != nil {
		t.Fatalf("err=%v", result.err)
	}
	requireInOrder(t, out, "await fetch", "await asyncio.sleep",
		"async; coroutine or task created, not run here: notify", "async; coroutine or task created, not run here: asyncio.create_task",
		"async; coroutine or task created, not run here: fetch", "async; coroutine or task created, not run here: notify",
		"async; awaited, may suspend: asyncio.gather", "await task: may suspend",
		`Session\n[external; body not expanded]`, "await Session.__aenter__", "async with: body between __aenter__ and __aexit__",
		"await fetch", "await Session.__aexit__", "await notify", " : print",
		"Python: await marks a possible suspension; an async def call creates a coroutine")
	// A created coroutine is not run in place: notify's body (print) runs
	// only where __aexit__ awaits it.
	if got := strings.Count(out, " : print"); got != 1 {
		t.Errorf("coroutine bodies must not run where they are created, got %d prints:\n%s", got, out)
	}
	_, out = pythonSequence(t, pythonSequenceFixture, "consume")
	requireAll(t, out, "[generator; body not expanded]", "seqshop.sync.numbers(limit)")
}

func TestPythonSequenceDecoratorsAndProperties(t *testing.T) {
	result, out := pythonSequence(t, pythonSequenceFixture, "use_ledger", "--max-call-depth", "1")
	if result.err != nil {
		t.Fatalf("err=%v", result.err)
	}
	requireInOrder(t, out, "audited", "[unresolved; body not expanded]", ": Ledger.open", ": Ledger.create", "cls",
		"Ledger", ": Ledger.balance.get", "self.recompute", ": print", ": Ledger.balance.set", "Order.total.set", "[virtual; body not expanded]")
	requireAll(t, out, "seqshop.decorated.audited(order)", "seqshop.models.Order.total.set(self,value)")
	for _, entry := range []string{"Ledger.balance.get", "Ledger.balance.set", "seqshop.decorated.Ledger.balance.get"} {
		if result, out := pythonSequence(t, pythonSequenceFixture, entry); result.err != nil || !strings.Contains(out, "self.recompute") {
			t.Errorf("entry %q: err=%v\n%s", entry, result.err, out)
		}
	}
}

func TestPythonSequenceInheritanceAndSuper(t *testing.T) {
	result, out := pythonSequence(t, pythonSequenceFixture, "shapes", "--max-call-depth", "4")
	if result.err != nil {
		t.Fatalf("err=%v", result.err)
	}
	requireInOrder(t, out, ": Leaf.__init__", ": Base.__init__", "self.prepare", ": Leaf.describe", ": Middle.describe",
		"super().describe", "seqshop.hierarchy.Base.describe(self)", ": Base.__init__", ": Left.describe",
		": Base.describe", ": Base.__init__", ": Middle.describe")
}

func TestPythonSequenceDynamicCandidatesAndUnresolved(t *testing.T) {
	result, out := pythonSequence(t, pythonSequenceFixture, "dynamic", "--explain")
	if result.err != nil {
		t.Fatalf("err=%v", result.err)
	}
	requireInOrder(t, out, "[dynamic; body not expanded]", "[dynamic-import; body not expanded]", "anything.save",
		"maybe_order.audit", "repo.save", "[interface; body not expanded]", "store.refresh", "[virtual; body not expanded]",
		"order.audit", "maybe", "helper")
	requireAll(t, result.stdout,
		"Binding reason: precision gate: Any annotation",
		"Binding reason: precision gate: union or optional",
		"Binding reason: precision gate: nominal receiver",
		"Binding reason: precision gate: conditional definition",
		"Binding reason: precision gate: argument shape",
		"Binding reason: getattr is not expanded",
		"Python binding uses selected sources with Tree-sitter",
	)
	if strings.Contains(out, "s0 -> s0 : ") || strings.Contains(out, "group direct selected-source body") {
		t.Errorf("unproved calls must not expand:\n%s", out)
	}
}

func TestPythonSequenceExplain(t *testing.T) {
	result, _ := pythonSequence(t, pythonSequenceFixture, "Checkout.place_order", "--explain")
	if result.err != nil {
		t.Fatalf("err=%v", result.err)
	}
	requireAll(t, result.stdout,
		"Binding reason: name-mangled private member Checkout.__check of the calling class",
		"Selected declaration: seqshop.checkout.Checkout.place_order/stamp()",
		"Binding reason: exact receiver Receipt (constructed here); MRO lookup finds Receipt.stamp",
		"Binding reason: construction of Receipt: ordinary metaclass and allocation; MRO lookup finds Receipt.__init__",
		"amount = pricing.subtotal(order)",
	)
}

func TestPythonSequenceEntryForms(t *testing.T) {
	absolute, err := filepath.Abs(pythonSequenceFixture)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range [][2]string{
		{"place_order", ": subtotal"},
		{"Checkout.place_order", ": subtotal"},
		{"seqshop.checkout.Checkout.place_order", ": subtotal"},
		{"seqshop.checkout.Checkout.place_order(self,order,express)", ": subtotal"},
		{absolute + "::seqshop.checkout.Checkout.place_order(self,order,express)", ": subtotal"},
		{"Checkout.place_order/stamp", ": now"},
		{"seqshop.checkout.Checkout.place_order/stamp", ": now"},
		{"Checkout.__init__", "Checkout.__init__"},
		{"Order.total.get", "self.compute_total"},
		{"Order.total.set", "self.audit"},
		{"seqshop.pricing.discount", ": rate"},
		{"main", ": Checkout.__init__"},
	} {
		entry, want := tc[0], tc[1]
		result, out := pythonSequence(t, pythonSequenceFixture, entry)
		if result.err != nil || !strings.Contains(out, want) {
			t.Errorf("entry %q: err=%v, want %q in:\n%s", entry, result.err, want, out)
		}
	}
	// The re-export in seqshop/__init__.py proves the class, so main
	// constructs and calls Checkout through it.
	_, out := pythonSequence(t, pythonSequenceFixture, "main")
	requireInOrder(t, out, "MemoryRepository", ": Checkout.__init__", ": Checkout.cleanup", ": log")
	missing := filepath.Join(t.TempDir(), "out.puml")
	packageCLIWrite(t, missing, "prior\n")
	result := packageCLIRun("sequence", pythonSequenceFixture, "--language", "python", "--entry", "Checkout.nope", "-o", missing)
	if result.err == nil || packageCLIRead(t, missing) != "prior\n" {
		t.Fatalf("missing entry must fail and keep prior output: err=%v", result.err)
	}
}

func TestPythonSequenceAmbiguousEntry(t *testing.T) {
	root := t.TempDir()
	packageCLIWrite(t, filepath.Join(root, "a.py"), "def run():\n    pass\n")
	packageCLIWrite(t, filepath.Join(root, "b.py"), "def run():\n    pass\n")
	output := filepath.Join(t.TempDir(), "out.puml")
	result := packageCLIRun("sequence", root, "--language", "python", "--entry", "run", "-o", output)
	if result.code != exitArgs || result.err == nil || !strings.Contains(result.err.Error(), "::a.run()") || !strings.Contains(result.err.Error(), "::b.run()") {
		t.Fatalf("code=%d err=%v, want an ambiguity error listing both candidates", result.code, result.err)
	}
	result = packageCLIRun("sequence", root, "--language", "python", "--entry", "a.run", "-o", output)
	if result.err != nil {
		t.Fatalf("a qualified selector must pick one: %v", result.err)
	}
}

func TestPythonSequenceAutoAndRejectedOptions(t *testing.T) {
	output := filepath.Join(t.TempDir(), "out.puml")
	auto := filepath.Join(t.TempDir(), "auto.puml")
	packageCLISuccess(t, "sequence", pythonSequenceFixture, "--language", "auto", "--entry", "Checkout.place_order", "-o", auto, "--quiet")
	if text := packageCLIRead(t, auto); !strings.Contains(text, "language: python") {
		t.Fatalf("auto must select Python:\n%s", text)
	}
	rejected := packageCLIRun("sequence", pythonSequenceFixture, "--language", "python", "--entry", "Checkout.place_order", "--java-release", "21", "-o", output)
	if rejected.code != exitArgs || rejected.err == nil {
		t.Fatalf("--java-release must be rejected: code=%d err=%v", rejected.code, rejected.err)
	}
}

// copyPythonSequenceFixture copies the fixture package into a temporary root.
func copyPythonSequenceFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	source := filepath.Join(pythonSequenceFixture, "seqshop")
	entries, err := os.ReadDir(source)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		content, err := os.ReadFile(filepath.Join(source, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		packageCLIWrite(t, filepath.Join(root, "seqshop", entry.Name()), string(content))
	}
	return root
}

func TestPythonSequencePerSourceByteCap(t *testing.T) {
	root := copyPythonSequenceFixture(t)
	big := filepath.Join(root, "seqshop", "big.py")
	packageCLIWrite(t, big, "def big():\n    pass\n")
	if err := os.Truncate(big, scanner.MaxSourceBytes+1); err != nil {
		t.Fatal(err)
	}
	result, out := pythonSequence(t, root, "Checkout.place_order")
	if result.code != exitParse || !strings.Contains(out, ": subtotal") || !strings.Contains(out, "source-read-error") || !strings.Contains(out, "too large") {
		t.Fatalf("an oversized source must be skipped with a diagnostic and exit 3: code=%d err=%v\n%s", result.code, result.err, out)
	}
}

func TestPythonSequenceSyntaxErrorKeepsPartialDiagram(t *testing.T) {
	root := copyPythonSequenceFixture(t)
	packageCLIWrite(t, filepath.Join(root, "seqshop", "broken.py"), "def broken(:\n    pass\n")
	result, out := pythonSequence(t, root, "Checkout.place_order")
	if result.code != exitParse || result.err == nil || !strings.Contains(out, ": subtotal") || !strings.Contains(out, "syntax-error") {
		t.Fatalf("a syntax error must give exit 3 with a partial diagram: code=%d err=%v\n%s", result.code, result.err, out)
	}
	output := filepath.Join(t.TempDir(), "out.puml")
	packageCLIWrite(t, output, "prior\n")
	result = packageCLIRun("sequence", root, "--language", "python", "--entry", "broken", "-o", output)
	if result.code != exitParse || packageCLIRead(t, output) != "prior\n" {
		t.Fatalf("an entry in the broken file must fail and keep prior output: code=%d err=%v", result.code, result.err)
	}
}

func TestPythonSequenceSelectionLimitsAndDeadline(t *testing.T) {
	output := filepath.Join(t.TempDir(), "out.puml")
	packageCLIWrite(t, output, "prior\n")
	result := packageCLIRun("sequence", pythonSequenceFixture, "--language", "python", "--entry", "Checkout.place_order", "--analysis-timeout", "1ns", "-o", output)
	if result.code != exitError || result.err == nil || !strings.Contains(result.err.Error(), "deadline") || packageCLIRead(t, output) != "prior\n" {
		t.Fatalf("the deadline must apply to Python: code=%d err=%v", result.code, result.err)
	}
	previousFiles, previousBytes := maxSelectedSources, maxSelectedSourceBytes
	t.Cleanup(func() { maxSelectedSources, maxSelectedSourceBytes = previousFiles, previousBytes })
	maxSelectedSources = 2
	result = packageCLIRun("sequence", pythonSequenceFixture, "--language", "python", "--entry", "Checkout.place_order", "-o", output)
	if result.code != exitError || result.err == nil || !strings.Contains(result.err.Error(), "analysis limit") {
		t.Fatalf("the file limit must apply to Python: code=%d err=%v", result.code, result.err)
	}
	maxSelectedSources, maxSelectedSourceBytes = previousFiles, 64
	result = packageCLIRun("sequence", pythonSequenceFixture, "--language", "python", "--entry", "Checkout.place_order", "-o", output)
	if result.code != exitError || result.err == nil || !strings.Contains(result.err.Error(), "in total") || packageCLIRead(t, output) != "prior\n" {
		t.Fatalf("the byte limit must apply to Python: code=%d err=%v", result.code, result.err)
	}
}

// TestPythonSequenceDocumentedSelectorsResolve runs every Python entry
// selector the detailed reference and the READMEs name against the bundled
// fixture: the entry-format sentence, the entry table of the examples and the
// --entry of each Python sequence command. Every document is scanned for
// commands; only the documents carrying the detailed selector reference must
// contain the entry-format sentence.
func TestPythonSequenceDocumentedSelectorsResolve(t *testing.T) {
	ticks := regexp.MustCompile("`([^`]+)`")
	entryFlag := regexp.MustCompile(`--entry\s+'?([^\s']+)`)
	selectors := map[string][]string{}
	for _, document := range []struct {
		path         string
		wantSentence bool
	}{
		{filepath.Join("docs", "usage.md"), true},
		{"README.en.md", true},
		{"README.md", false},
		{filepath.Join("examples", "sequence", "README.md"), true},
	} {
		doc := document.path
		data, err := os.ReadFile(filepath.Join("..", "..", doc))
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(string(data), "\n")
		python, sentence := false, false
		for i, line := range lines {
			if strings.HasPrefix(line, "## ") {
				python = line == "## Python"
			}
			if strings.Contains(line, "sequence") && strings.Contains(line, "--language python") || strings.Contains(line, "--language python --entry") {
				if m := entryFlag.FindStringSubmatch(line + " " + lines[min(i+1, len(lines)-1)]); m != nil && !strings.Contains(m[1], "<") {
					selectors[doc] = append(selectors[doc], m[1])
				}
			}
			if python && strings.HasPrefix(line, "| `") {
				selectors[doc] = append(selectors[doc], ticks.FindStringSubmatch(line)[1])
			}
			// The entry-format sentence runs from the simple name to the
			// <import-root>:: form; `.set` abbreviates the previous selector.
			start := strings.Index(line, "`place_order`")
			end := strings.Index(line, "`<import-root>::")
			if start < 0 || end < start || !strings.Contains(line, "Checkout.place_order/stamp") {
				continue
			}
			sentence = true
			previous := ""
			for _, m := range ticks.FindAllStringSubmatch(line[start:end], -1) {
				selector := strings.Trim(m[1], "'")
				if strings.HasPrefix(selector, ".") {
					selector = previous[:strings.LastIndex(previous, ".")] + selector
				}
				selectors[doc] = append(selectors[doc], selector)
				previous = selector
			}
		}
		if document.wantSentence && !sentence {
			t.Fatalf("%s: no Python entry-format sentence found", doc)
		}
	}
	for doc, list := range selectors {
		for _, selector := range list {
			if result, _ := pythonSequence(t, pythonSequenceFixture, selector); result.err != nil {
				t.Errorf("%s: selector %q does not resolve: %v", doc, selector, result.err)
			}
		}
	}
	if len(selectors["README.en.md"]) < 8 {
		t.Errorf("too few selectors found: %v", selectors)
	}
}
