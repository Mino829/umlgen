package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/Mino829/umlgen/internal/activity"
	"github.com/Mino829/umlgen/internal/config"
	"github.com/Mino829/umlgen/internal/explain"
	"github.com/Mino829/umlgen/internal/plantuml"
	"github.com/Mino829/umlgen/internal/sequencego"
	"github.com/Mino829/umlgen/internal/sequencejava"
	"github.com/Mino829/umlgen/internal/state"
)

type stateOptions struct {
	commonOptions
	diagramFlags
	definition, targetType, field, title string
	maxNodes, javaRelease                int
	analysisTimeout                      time.Duration
	explain                              bool
}

func runState(args []string, inherited commonOptions, stdout, stderr io.Writer) (int, error) {
	o := stateOptions{commonOptions: inherited}
	fs := flag.NewFlagSet("state", flag.ContinueOnError)
	fs.StringVar(&o.definition, "state-config", "", "")
	fs.StringVar(&o.targetType, "type", "", "")
	fs.StringVar(&o.field, "state-field", "", "")
	fs.IntVar(&o.maxNodes, "max-nodes", 0, "")
	fs.IntVar(&o.javaRelease, "java-release", 0, "")
	fs.DurationVar(&o.analysisTimeout, "analysis-timeout", 0, "")
	fs.StringVar(&o.title, "title", "", "")
	fs.BoolVar(&o.explain, "explain", false, "")
	o.registerOutput(fs)
	o.registerSources(fs)
	registerCommonFlags(fs, &o.commonOptions)
	set, err := parseDiagramFlags(fs, args)
	if errors.Is(err, flag.ErrHelp) {
		printStateHelp(stdout)
		return exitOK, nil
	}
	if err != nil {
		return exitArgs, err
	}
	if o.quiet && o.verbose {
		return exitArgs, errors.New("--verbose and --quiet cannot be used together")
	}
	if fs.NArg() > 1 {
		return exitArgs, errors.New("state accepts at most one target")
	}
	cfg, loadedPath, err := config.Load(o.configPath, o.configPath != "")
	if err != nil {
		return exitArgs, err
	}
	if !cfg.Output.FileSet {
		cfg.Output.File = "state-diagram.puml"
	}
	config.ResolvePaths(&cfg, loadedPath)
	settings := cfg.Diagrams.State
	if set["state-config"] {
		settings.StateConfig = o.definition
	}
	if set["type"] {
		settings.Type = o.targetType
	}
	if set["state-field"] {
		settings.Field = o.field
	}
	if set["max-nodes"] {
		settings.MaxNodes = o.maxNodes
	}
	if set["java-release"] {
		settings.JavaRelease = o.javaRelease
	}
	if set["analysis-timeout"] {
		settings.AnalysisTimeout = o.analysisTimeout
	}
	if settings.StateConfig == "" {
		return exitArgs, errors.New("state requires --state-config or diagrams.state.state_config; a machine is never inferred from an enum")
	}
	if settings.MaxNodes < 1 || settings.JavaRelease < 17 || settings.AnalysisTimeout <= 0 {
		return exitArgs, errors.New("state requires positive max-nodes/analysis-timeout and java-release >=17")
	}
	definition, err := state.LoadDefinition(settings.StateConfig)
	if err != nil {
		var readError *os.PathError
		if errors.As(err, &readError) {
			return exitError, err
		}
		return exitArgs, err
	}
	if settings.Type != "" || set["type"] {
		definition.Type = settings.Type
	}
	if settings.Field != "" || set["state-field"] {
		definition.Field = settings.Field
	}
	if strings.TrimSpace(definition.Type) == "" || strings.TrimSpace(definition.Field) == "" {
		return exitArgs, errors.New("state requires an explicit type and field in its definition, diagrams.state, or --type/--state-field")
	}
	renderOpts, err := applyDiagramFlags(o.ctx, &cfg, o.diagramFlags, set)
	if err != nil {
		return exitArgs, err
	}
	selected, code, err := readSelectedSources("state", cfg, fs.Args(), set["java-release"], o.verbose, o.explain, stdout)
	if err != nil {
		return code, err
	}
	analysis := state.Analysis{Language: selected.backend.Name()}
	if len(selected.sources) > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), settings.AnalysisTimeout)
		defer cancel()
		if selected.backend.Name() == "go" {
			analysis, err = sequencego.AnalyzeState(ctx, selected.sources, definition.Type, definition.Field, settings.MaxNodes)
		} else {
			analysis, err = sequencejava.AnalyzeState(ctx, selected.sources, definition.Type, definition.Field, settings.MaxNodes, sequencejava.Options{Release: settings.JavaRelease})
		}
	} else {
		err = fmt.Errorf("%w: no readable selected sources", state.ErrSelection)
	}
	failed := selected.report(&analysis.Diagnostics, &analysis.Files, stderr)
	if err != nil {
		if o.explain {
			fmt.Fprint(stdout, explain.FormatState(explain.StateReport{View: state.View{Definition: definition, Analysis: analysis, MaxNodes: settings.MaxNodes}, Sources: selected.captured}))
		}
		if errors.Is(err, state.ErrSelection) {
			if failed && !errors.Is(err, state.ErrAmbiguous) {
				return exitParse, err
			}
			return exitArgs, err
		}
		if errors.Is(err, activity.ErrLimit) {
			return exitArgs, err
		}
		return exitError, err
	}
	view, err := state.Bind(definition, analysis, settings.MaxNodes)
	if err != nil {
		if o.explain {
			fmt.Fprint(stdout, explain.FormatState(explain.StateReport{View: view, Sources: selected.captured}))
		}
		return exitArgs, err
	}
	result := diagramResult{summary: fmt.Sprintf("State backend: %s\nTarget: %s.%s\nConfigured states: %d; transitions: %d; source assignment candidates: %d\n", analysis.Backend, analysis.Target.Qualified, analysis.Target.Field, len(definition.States), len(definition.Transitions), len(view.Candidates))}
	if result.content, err = plantuml.GenerateState(view, plantuml.StateOptions{Title: o.title}); err != nil {
		return exitError, err
	}
	if o.explain {
		result.explanation = explain.FormatState(explain.StateReport{View: view, Sources: selected.captured})
	}
	if failed {
		result.incomplete = errors.New("state source analysis is incomplete; configured diagram and source diagnostics were preserved")
	}
	return finishDiagram(cfg, renderOpts, o.quiet, result, stdout, stderr)
}

func printStateHelp(w io.Writer) {
	fmt.Fprint(w, `Draw an explicitly defined state machine and separate source assignment candidates.

Usage:
  umlgen state [target] --state-config <machine.yaml> [flags]

Flags:
      --state-config string       strict version: 1 machine YAML; never executed
      --type string               override unique type name, qualified name or context::name
      --state-field string        override explicitly selected direct state field
      --language string           auto, java, or go
      --max-nodes int             hard CFG cap per candidate-containing function (default 500)
      --java-release int          Java release >=17 (default 17); Java only
      --analysis-timeout duration analysis deadline (default 30s; cooperative for Go)
      --exclude string            replace configured excludes (repeatable)
      --explain                   configured provenance, source writes, guards, CFG coverage
  -o, --output string             output file (default state-diagram.puml)
  -f, --format string             plantuml, svg, or png
      --title string              safe diagram title
      --renderer string           auto, local, jar, or server
      --server-url string         URL only for explicitly selected server renderer
      --render-timeout duration   rendering timeout (default 30s; 0 disables timeout)
      --config string             shared YAML configuration file
  -q, --quiet                     suppress progress, not explanations
  -v, --verbose                   verbose source progress

Configured initial state/transitions are declarations, not source-proven behavior.
Source assignments never prove a previous state, instance identity, event or transition:
only dashed unknown-previous-state candidates may be shown; guards remain source text.
Optional state value selectors bind compiler constants/enum members or observed literals.
No enum-only machine inference, runtime evaluation, target build, execution or downloads.
Unknown/ambiguous bindings, invalid machines and hard limits preserve previous output.
Partial source errors preserve an available diagram with exit 3. Analysis is always fresh.
`)
}
