package cli

import (
	"context"
	"fmt"

	"github.com/Mino829/umlgen/internal/activity"
	"github.com/Mino829/umlgen/internal/csharp"
	"github.com/Mino829/umlgen/internal/kotlin"
	"github.com/Mino829/umlgen/internal/language"
	"github.com/Mino829/umlgen/internal/language/langspec"
	"github.com/Mino829/umlgen/internal/python"
	"github.com/Mino829/umlgen/internal/sequence"
	"github.com/Mino829/umlgen/internal/sequencego"
	"github.com/Mino829/umlgen/internal/sequencejava"
	"github.com/Mino829/umlgen/internal/state"
	"github.com/Mino829/umlgen/internal/typescript"
)

// semanticBackend holds one language's behavioural analyses. release is the
// --java-release value; backends that do not accept it ignore it.
type semanticBackend struct {
	// javaRelease reports whether --java-release applies to the backend.
	javaRelease bool
	sequence    func(ctx context.Context, sources []sequence.Source, release int) (sequence.Program, error)
	activity    func(ctx context.Context, sources []sequence.Source, function string, maxNodes, release int) (activity.Graph, error)
	state       func(ctx context.Context, sources []sequence.Source, typeName, field string, maxNodes, release int) (state.Analysis, error)
}

// semanticBackends selects the sequence, activity and state analyses by
// language name. A registered language without an entry is rejected with an
// argument error instead of falling through to another language's backend.
var semanticBackends = map[string]semanticBackend{
	langspec.Java.Name: {
		javaRelease: true,
		sequence: func(ctx context.Context, sources []sequence.Source, release int) (sequence.Program, error) {
			return sequencejava.Analyze(ctx, sources, sequencejava.Options{Release: release})
		},
		activity: func(ctx context.Context, sources []sequence.Source, function string, maxNodes, release int) (activity.Graph, error) {
			return sequencejava.AnalyzeActivity(ctx, sources, function, maxNodes, sequencejava.Options{Release: release})
		},
		state: func(ctx context.Context, sources []sequence.Source, typeName, field string, maxNodes, release int) (state.Analysis, error) {
			return sequencejava.AnalyzeState(ctx, sources, typeName, field, maxNodes, sequencejava.Options{Release: release})
		},
	},
	langspec.Go.Name: {
		sequence: func(ctx context.Context, sources []sequence.Source, _ int) (sequence.Program, error) {
			return sequencego.Analyze(ctx, sources)
		},
		activity: func(ctx context.Context, sources []sequence.Source, function string, maxNodes, _ int) (activity.Graph, error) {
			return sequencego.AnalyzeActivity(ctx, sources, function, maxNodes)
		},
		state: func(ctx context.Context, sources []sequence.Source, typeName, field string, maxNodes, _ int) (state.Analysis, error) {
			return sequencego.AnalyzeState(ctx, sources, typeName, field, maxNodes)
		},
	},
	// C# has a sequence analysis only; activity and state stay unsupported.
	langspec.CSharp.Name: {
		sequence: func(ctx context.Context, sources []sequence.Source, _ int) (sequence.Program, error) {
			return csharp.AnalyzeSequence(ctx, sources)
		},
	},
	// TypeScript has a sequence analysis only; activity and state stay unsupported.
	langspec.TypeScript.Name: {
		sequence: func(ctx context.Context, sources []sequence.Source, _ int) (sequence.Program, error) {
			return typescript.AnalyzeSequence(ctx, sources)
		},
	},
	// Kotlin has a sequence analysis only; activity and state stay unsupported.
	// The jvm group has no entry, so Java and Kotlin are never analysed together.
	langspec.Kotlin.Name: {
		sequence: func(ctx context.Context, sources []sequence.Source, _ int) (sequence.Program, error) {
			return kotlin.AnalyzeSequence(ctx, sources)
		},
	},
	// Python has a sequence analysis only; activity and state stay unsupported.
	langspec.Python.Name: {
		sequence: func(ctx context.Context, sources []sequence.Source, _ int) (sequence.Program, error) {
			return python.AnalyzeSequence(ctx, sources)
		},
	},
}

// languageChoices is the --language help value of commands that support every
// registered language.
func languageChoices() string {
	return language.Enumerate(append([]string{"auto"}, language.Names()...), "or")
}

// languageGroupNote appends the language groups to a languageChoices help
// value, e.g. "; jvm analyses Java and Kotlin together".
func languageGroupNote() string {
	var note string
	for _, group := range langspec.Groups() {
		note += "; " + group.Name + " analyses " + group.DisplayName + " together"
	}
	return note
}

// languageList names every registered language in help prose, e.g. "Java or Go".
func languageList(conjunction string) string {
	return language.Enumerate(language.DisplayNames(), conjunction)
}

// supports reports whether the backend implements the analysis of a command
// kind: sequence, activity or state.
func (b semanticBackend) supports(kind string) bool {
	switch kind {
	case "sequence":
		return b.sequence != nil
	case "activity":
		return b.activity != nil
	case "state":
		return b.state != nil
	}
	return false
}

// semanticLanguages lists the registered languages that implement the kind's
// analysis, in registration order.
func semanticLanguages(kind string) []string {
	var names []string
	for _, spec := range langspec.All() {
		if backend, ok := semanticBackends[spec.Name]; ok && backend.supports(kind) {
			names = append(names, spec.Name)
		}
	}
	return names
}

// semanticLanguageChoices is the --language help value of a sequence, activity
// or state command.
func semanticLanguageChoices(kind string) string {
	return language.Enumerate(append([]string{"auto"}, semanticLanguages(kind)...), "or")
}

func semanticBackendFor(kind string, parser language.Parser) (semanticBackend, error) {
	backend, ok := semanticBackends[parser.Name()]
	if !ok || !backend.supports(kind) {
		return semanticBackend{}, fmt.Errorf("%s diagrams do not support %s sources; supported languages: %s", kind, parser.DisplayName(), language.Enumerate(semanticLanguages(kind), "and"))
	}
	return backend, nil
}
