package explain

import (
	"fmt"
	"strings"

	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/relations"
	"github.com/Mino829/umlgen/internal/sequence"
	"github.com/Mino829/umlgen/internal/textsafe"
)

// SequenceReport contains captured inputs only; formatting never rereads files.
type SequenceReport struct {
	View    sequence.View
	Sources map[string]Source
}

// FormatSequence explains source evidence and the boundaries of the projection.
func FormatSequence(report SequenceReport) string {
	var out strings.Builder
	view := report.View
	fmt.Fprintln(&out, "Static sequence explanation (not a runtime trace):")
	textsafe.Fprintf(&out, "Entry: %s\nCanonical ID: %s\nDeclared return types: %s\n", view.Entry.Selector, view.Entry.ID, specified(view.Entry.Returns, "none declared"))
	textsafe.Fprintf(&out, "Backend: %s; language: %s\nSelected source files: %d; selected-source callables: %d\n", view.Program.Backend, view.Program.Language, len(view.Program.Files), len(view.Program.Callables))
	textsafe.Fprintf(&out, "Limits: call depth=%d, participants=%d, messages=%d\nProjected messages: %d; visible omissions: %d\n", view.Limits.MaxCallDepth, view.Limits.MaxParticipants, view.Limits.MaxMessages, view.Messages, view.Omissions)
	fmt.Fprintln(&out, "Only statically direct selected-source calls can expand. External/unresolved/dynamic bodies are unknown; candidate targets are alternatives, not sequential executions.")
	fmt.Fprintln(&out, "Branches/loops preserve source regions, not observed paths, values, iteration counts or implicit initialization. Return/path-end markers apply to their source callable or region.")
	fmt.Fprintln(&out, "Async launches have no inferred join. Defer registers only; conditional LIFO execution at exit/panic is not simulated. Channel peers and runtime values are not inferred.")
	fmt.Fprintln(&out, "Selected-source semantic diagnostics and unsupported constructs can leave partial analysis; this does not establish build/compiler correctness or absent calls.")
	if view.Program.Language == "csharp" {
		fmt.Fprintln(&out, "C# binding uses selected sources with Tree-sitter, not Roslyn or MSBuild. An await marks a possible suspension, not a guaranteed yield, thread or completion order. Unproven overloads, delegates, events, LINQ and reflection stay unexpanded.")
	}
	if view.Program.Language == "typescript" {
		fmt.Fprintln(&out, "TypeScript binding uses selected sources with Tree-sitter, not tsc, Node or npm. An await marks a possible suspension, not a guaranteed yield or completion order. Interface and overridable methods, function values, computed members, JSX components and Promise callbacks stay unexpanded.")
	}
	if view.Program.Language == "kotlin" {
		fmt.Fprintln(&out, "Kotlin binding uses selected sources with Tree-sitter, not kotlinc, Gradle, kapt or KSP. A suspend call marks a possible suspension, not a guaranteed one; launch and async start coroutines that are not joined. Open, abstract and interface members, function values, delegated and lazy properties, unproven overloads and calls through implicit receivers of unknown type stay unexpanded.")
	}
	if view.Program.Language == "python" {
		fmt.Fprintln(&out, "Python binding uses selected sources with Tree-sitter; nothing is imported or run, and no interpreter, mypy or pyright is used. A call expands only when the precision gate proves one body: stable module, nested and imported functions, exact construction, an exact class qualifier, typing.final contracts and name-mangled private members. Annotations are contracts that admit subclasses, so self, cls and annotated receivers give candidates; decorators, getattr, dynamic imports, rebound names and lookup hooks stay unexpanded with a \"precision gate\" reason. An await marks a possible suspension; calling an async def creates a coroutine without running it, and create_task/gather schedule work that is joined only where awaited.")
	}
	if view.Program.Language == "go" {
		fmt.Fprintln(&out, "Go ordering covers lexical calls/receives only, not non-call operand evaluation order. Imports outside the selected sources (standard library, external modules) are not loaded; calls into them are external. Files are selected by build constraints for the host GOOS/GOARCH with cgo disabled and no extra tags; files named as targets are always selected.")
	}
	renderer := sequenceExplainer{
		out:       &out,
		source:    sourceRenderer{sources: report.Sources, lines: make(map[string][]string, len(report.Sources))},
		callables: make(map[string]*sequence.Callable, len(view.Program.Callables)),
	}
	for i := range view.Program.Callables {
		c := &view.Program.Callables[i]
		renderer.callables[c.ID] = c
	}
	out.WriteString("\nEntry declaration: ")
	renderer.location(view.Entry.File, view.Entry.Span)
	renderer.source.snippet(&out, relations.Evidence{Source: view.Entry.File, Line: view.Entry.Span.Start.Line})
	out.WriteString("\nProjected source regions:\n")
	renderer.steps(view.Steps, "  ")
	textsafe.Fprintf(&out, "\nSelected-source diagnostics (%d):\n", len(view.Program.Diagnostics))
	for _, diagnostic := range view.Program.Diagnostics {
		severity := "limitation"
		if diagnostic.Error {
			severity = "error"
		}
		textsafe.Fprintf(&out, "  %s [%s]: %s\n    ", severity, diagnostic.Code, diagnostic.Message)
		renderer.location(diagnostic.File, diagnostic.Span)
		renderer.source.snippet(&out, relations.Evidence{Source: diagnostic.File, Line: diagnostic.Span.Start.Line})
	}
	return out.String()
}

type sequenceExplainer struct {
	out       *strings.Builder
	source    sourceRenderer
	callables map[string]*sequence.Callable
}

func (r *sequenceExplainer) location(file string, span model.SourceSpan) {
	textsafe.Fprintf(r.out, "%s", specified(file, "(source unknown)"))
	if span.Start.Line > 0 {
		textsafe.Fprintf(r.out, ":%d:%d-%d:%d [bytes %d:%d, half-open]", span.Start.Line, span.Start.Column, span.End.Line, span.End.Column, span.Start.Offset, span.End.Offset)
	}
	r.out.WriteByte('\n')
}

func (r *sequenceExplainer) steps(steps []sequence.Step, indent string) {
	for _, step := range steps {
		event := step.Event
		textsafe.Fprintf(r.out, "%s%s: %s\n", indent, event.Kind, event.Label)
		if step.To != "" {
			textsafe.Fprintf(r.out, "%s  Participants: %s -> %s\n", indent, step.From, step.To)
		}
		if event.Dispatch != "" {
			textsafe.Fprintf(r.out, "%s  Binding: %s\n", indent, event.Dispatch)
		}
		if event.Evidence != "" {
			textsafe.Fprintf(r.out, "%s  Binding reason: %s\n", indent, event.Evidence)
		}
		if event.Await {
			textsafe.Fprintf(r.out, "%s  Awaited: possible suspension point, not a guaranteed yield or completion order\n", indent)
		}
		if target := r.callables[event.Target]; target != nil {
			textsafe.Fprintf(r.out, "%s  Selected declaration: %s; declared return types: %s\n", indent, target.Selector, specified(target.Returns, "none declared"))
		}
		if len(event.Candidates) > 0 {
			shown, omitted := sequence.ShownCandidates(event.Candidates)
			textsafe.Fprintf(r.out, "%s  Possible dispatch targets (open-world alternatives, never sequential calls): %s\n", indent, strings.Join(shown, ", "))
			if omitted > 0 {
				textsafe.Fprintf(r.out, "%s  %d more possible targets omitted\n", indent, omitted)
			}
		}
		fmt.Fprint(r.out, indent+"  ")
		r.location(event.File, event.Span)
		r.source.snippet(r.out, relations.Evidence{Source: event.File, Line: event.Span.Start.Line})
		if len(step.Children) > 0 {
			fmt.Fprintln(r.out, indent+"  Nested source region:")
			r.steps(step.Children, indent+"    ")
		}
		if len(step.Else) > 0 {
			fmt.Fprintln(r.out, indent+"  Otherwise:")
			r.steps(step.Else, indent+"    ")
		}
		for _, branch := range step.Branches {
			textsafe.Fprintf(r.out, "%s  Alternative: %s\n", indent, branch.Label)
			r.steps(branch.Steps, indent+"    ")
		}
	}
}
