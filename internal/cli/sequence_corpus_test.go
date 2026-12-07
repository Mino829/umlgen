package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Mino829/umlgen/internal/config"
	"github.com/Mino829/umlgen/internal/explain"
	"github.com/Mino829/umlgen/internal/plantuml"
	"github.com/Mino829/umlgen/internal/sequence"
)

// TestSequenceCorpus sweeps every entry a real code base offers. It is skipped
// unless UMLGEN_SEQUENCE_CORPUS lists language:directory pairs, for example
//
//	UMLGEN_SEQUENCE_CORPUS=typescript:/work/typeorm/packages/typeorm/src,typescript:/work/excalidraw/packages
//	UMLGEN_SEQUENCE_CORPUS=kotlin:/work/Exposed,kotlin:/work/nowinandroid UMLGEN_SEQUENCE_CORPUS_MAX=400
//	UMLGEN_SEQUENCE_CORPUS=python:/work/requests/src,python:/work/fastapi/fastapi UMLGEN_SEQUENCE_CORPUS_MAX=400
//
// UMLGEN_SEQUENCE_CORPUS_MAX caps the entries of one corpus by stride sampling
// over the sorted canonical IDs (0 means all). A panic, a failing analysis or
// a structurally invalid diagram fails the test and names the entry. Every
// sampled entry also runs through the sequence command with --explain, and
// the log reports the CLI attempts, successes, partial (exit 3) runs, other
// errors, panics, deadline failures, invalid diagrams and the longest run.
func TestSequenceCorpus(t *testing.T) {
	spec := os.Getenv("UMLGEN_SEQUENCE_CORPUS")
	if spec == "" {
		t.Skip("UMLGEN_SEQUENCE_CORPUS is not set")
	}
	limit := 0
	if value := os.Getenv("UMLGEN_SEQUENCE_CORPUS_MAX"); value != "" {
		var err error
		if limit, err = strconv.Atoi(value); err != nil || limit < 0 {
			t.Fatalf("UMLGEN_SEQUENCE_CORPUS_MAX=%q is not a count", value)
		}
	}
	for _, item := range strings.Split(spec, ",") {
		name, dir, ok := strings.Cut(item, ":")
		if !ok {
			t.Fatalf("UMLGEN_SEQUENCE_CORPUS item %q is not language:directory", item)
		}
		t.Run(name+"/"+filepath.Base(dir), func(t *testing.T) { sweepSequenceCorpus(t, name, dir, limit, true) })
	}
}

// TestSequenceSweepsBundledTypeScript runs the same sweep over the TypeScript
// sources shipped in testdata, which need no download.
func TestSequenceSweepsBundledTypeScript(t *testing.T) {
	for _, dir := range []string{"typescript", filepath.Join("sequence", "typescript")} {
		t.Run(dir, func(t *testing.T) {
			sweepSequenceCorpus(t, "typescript", filepath.Join("..", "..", "testdata", dir), 0, false)
		})
	}
}

// TestSequenceSweepsBundledKotlin runs the same sweep over the Kotlin sources
// shipped in testdata, including a file with a syntax error.
func TestSequenceSweepsBundledKotlin(t *testing.T) {
	for _, dir := range []string{"kotlin", filepath.Join("sequence", "kotlin")} {
		t.Run(dir, func(t *testing.T) {
			sweepSequenceCorpus(t, "kotlin", filepath.Join("..", "..", "testdata", dir), 0, false)
		})
	}
}

// TestSequenceSweepsBundledPython runs the same sweep over the Python sources
// shipped in testdata: the sequence fixture and the class-diagram projects.
func TestSequenceSweepsBundledPython(t *testing.T) {
	for _, dir := range []string{"python", filepath.Join("sequence", "python")} {
		t.Run(dir, func(t *testing.T) {
			sweepSequenceCorpus(t, "python", filepath.Join("..", "..", "testdata", dir), 0, false)
		})
	}
}

func sweepSequenceCorpus(t *testing.T, name, dir string, limit int, cliAll bool) {
	selected, _, err := readSelectedSources(context.Background(), "sequence", config.Config{Language: name}, []string{dir}, false, false, true, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	program, err := selected.semantic.sequence(context.Background(), selected.sources, 17)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("analyzed %d files into %d callables in %s; %d diagnostics", len(selected.sources), len(program.Callables), time.Since(started).Round(time.Millisecond), len(program.Diagnostics))
	ids := make([]string, 0, len(program.Callables))
	for _, c := range program.Callables {
		ids = append(ids, c.ID)
	}
	sort.Strings(ids)
	if limit > 0 && len(ids) > limit {
		stride := (len(ids) + limit - 1) / limit
		var sampled []string
		for i := 0; i < len(ids); i += stride {
			sampled = append(sampled, ids[i])
		}
		ids = sampled
	}
	invalid, panics := 0, 0
	for _, id := range ids {
		problem := sweepEntry(program, id, selected.captured)
		if problem == "" {
			continue
		}
		if strings.HasPrefix(problem, "panic") {
			panics++
		} else {
			invalid++
		}
		if panics+invalid <= 20 {
			t.Errorf("entry %q: %s", id, problem)
		}
	}
	t.Logf("entries=%d panics=%d invalid=%d", len(ids), panics, invalid)

	// Every capped entry of an opt-in corpus goes through the whole command,
	// including --explain; the bundled sweeps run a sample of 25.
	step := 1
	if !cliAll {
		step = max(1, len(ids)/25)
	}
	runs, failures := 0, 0
	counts := map[cliOutcome]int{}
	var longest time.Duration
	longestID := ""
	for i := 0; i < len(ids); i += step {
		runs++
		started := time.Now()
		outcome, problem := sweepCLIEntry(t, name, dir, ids[i])
		if elapsed := time.Since(started); elapsed > longest {
			longest, longestID = elapsed, ids[i]
		}
		counts[outcome]++
		if outcome == cliSuccess || outcome == cliPartial {
			continue
		}
		failures++
		if failures <= 20 {
			t.Errorf("CLI entry %q: %s: %s", ids[i], outcome, problem)
		}
	}
	t.Logf("cli entries=%d success=%d partial(exit 3)=%d errors=%d panics=%d deadline=%d invalid=%d longest=%s (%s)",
		runs, counts[cliSuccess], counts[cliPartial], counts[cliError], counts[cliPanic], counts[cliDeadline], counts[cliInvalid],
		longest.Round(time.Millisecond), longestID)
}

// cliOutcome classifies one CLI run of the sweep.
type cliOutcome string

const (
	cliSuccess  cliOutcome = "success"
	cliPartial  cliOutcome = "partial"
	cliError    cliOutcome = "error"
	cliPanic    cliOutcome = "panic"
	cliDeadline cliOutcome = "deadline"
	cliInvalid  cliOutcome = "invalid diagram"
)

// sweepCLIEntry runs one entry through the sequence command with --explain
// and returns its outcome and, for a failure, a description.
func sweepCLIEntry(t *testing.T, name, dir, id string) (outcome cliOutcome, problem string) {
	defer func() {
		if r := recover(); r != nil {
			outcome, problem = cliPanic, fmt.Sprintf("%v", r)
		}
	}()
	output := filepath.Join(t.TempDir(), "out.puml")
	result := packageCLIRun("sequence", dir, "--language", name, "--entry", id, "--explain", "-o", output)
	if result.code != exitOK && result.code != exitParse {
		if result.err != nil && (errors.Is(result.err, context.DeadlineExceeded) || strings.Contains(result.err.Error(), "deadline")) {
			return cliDeadline, result.err.Error()
		}
		return cliError, fmt.Sprintf("exit %d err=%v", result.code, result.err)
	}
	text, err := os.ReadFile(output)
	if err != nil {
		return cliError, err.Error()
	}
	if problem := validateSequenceDiagram(string(text)); problem != "" {
		return cliInvalid, problem
	}
	if result.code == exitParse {
		return cliPartial, ""
	}
	return cliSuccess, ""
}

// sweepEntry runs one entry through selection, projection and both renderers
// and returns a description of what went wrong, or "".
func sweepEntry(program sequence.Program, id string, sources map[string]explain.Source) (problem string) {
	defer func() {
		if r := recover(); r != nil {
			problem = fmt.Sprintf("panic: %v", r)
		}
	}()
	entry, err := sequence.Select(program, id)
	if err != nil {
		return err.Error()
	}
	view, err := sequence.Project(program, entry, sequence.DefaultLimits())
	if err != nil {
		return err.Error()
	}
	text, err := plantuml.GenerateSequence(view, plantuml.SequenceOptions{})
	if err != nil {
		return err.Error()
	}
	if explained := explain.FormatSequence(explain.SequenceReport{View: view, Sources: sources}); explained == "" {
		return "empty explanation"
	}
	return validateSequenceDiagram(text)
}

var sequenceMessage = regexp.MustCompile(`^(s\d+) (?:->>|->|-->) (s\d+) : `)

// validateSequenceDiagram checks the structure PlantUML needs: one document
// and one legend, balanced fragments, else only inside alt, and messages
// between declared participants.
func validateSequenceDiagram(text string) string {
	if strings.Count(text, "@startuml\n") != 1 || strings.Count(text, "@enduml") != 1 || !strings.HasSuffix(text, "@enduml\n") {
		return "diagram is not one @startuml/@enduml document"
	}
	if strings.Count(text, "\nlegend bottom\n") != 1 || strings.Count(text, "\nendlegend\n") != 1 {
		return "diagram does not have exactly one legend"
	}
	declared := map[string]bool{}
	var stack []string
	inLegend := false
	for _, line := range strings.Split(text, "\n") {
		switch {
		case line == "legend bottom":
			inLegend = true
		case line == "endlegend":
			inLegend = false
		case inLegend:
		case strings.HasPrefix(line, "participant "):
			alias := line[strings.LastIndex(line, " as ")+4:]
			declared[alias] = true
		case strings.HasPrefix(line, "alt "), strings.HasPrefix(line, "opt "), strings.HasPrefix(line, "loop "), strings.HasPrefix(line, "group "):
			stack = append(stack, strings.Fields(line)[0])
		case line == "else" || strings.HasPrefix(line, "else "):
			if len(stack) == 0 || stack[len(stack)-1] != "alt" {
				return "else outside alt: " + line
			}
		case line == "end":
			if len(stack) == 0 {
				return "end without a fragment"
			}
			stack = stack[:len(stack)-1]
		default:
			if m := sequenceMessage.FindStringSubmatch(line); m != nil && (!declared[m[1]] || !declared[m[2]]) {
				return "message between undeclared participants: " + line
			}
		}
	}
	if len(stack) != 0 {
		return "unclosed fragment " + stack[len(stack)-1]
	}
	return ""
}
