package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/Mino829/umlgen/internal/activity"
	"github.com/Mino829/umlgen/internal/explain"
	"github.com/Mino829/umlgen/internal/plantuml"
	"github.com/Mino829/umlgen/internal/sequence"
	"github.com/Mino829/umlgen/internal/textsafe"
)

type activityOptions struct {
	commonOptions
	diagramFlags
	function, title       string
	maxNodes, javaRelease int
	analysisTimeout       time.Duration
	explain               bool
}

func runActivity(args []string, inherited commonOptions, stdout, stderr io.Writer) (int, error) {
	o := activityOptions{commonOptions: inherited}
	fs := flag.NewFlagSet("activity", flag.ContinueOnError)
	fs.StringVar(&o.function, "function", "", "")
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
		printActivityHelp(stdout)
		return exitOK, nil
	}
	if err != nil {
		return exitArgs, err
	}
	if o.quiet && o.verbose {
		return exitArgs, errors.New("--verbose and --quiet cannot be used together")
	}
	if fs.NArg() > 1 {
		return exitArgs, errors.New("activity accepts at most one target")
	}
	cfg, _, err := loadConfig(o.configPath, "activity-diagram.puml", suppliedPaths(set, fs.NArg() > 0)...)
	if err != nil {
		return exitArgs, err
	}
	settings := cfg.Diagrams.Activity
	if set["function"] {
		settings.Function = o.function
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
	if strings.TrimSpace(settings.Function) == "" {
		return exitArgs, errors.New("activity requires a non-empty --function or diagrams.activity.function")
	}
	if settings.MaxNodes < 1 {
		return exitArgs, errors.New("activity max-nodes must be positive")
	}
	if settings.JavaRelease < 17 || settings.AnalysisTimeout <= 0 {
		return exitArgs, errors.New("activity java-release must be at least 17 and analysis-timeout must be positive")
	}
	renderOpts, err := applyDiagramFlags(o.ctx, &cfg, o.diagramFlags, set)
	if err != nil {
		return exitArgs, err
	}
	ctx, cancel := analysisContext(o.ctx, settings.AnalysisTimeout)
	defer cancel()
	selected, code, err := readSelectedSources(ctx, "activity", cfg, fs.Args(), set["java-release"], o.verbose, o.explain, stdout)
	if err != nil {
		return code, err
	}
	graph := activity.Graph{Language: selected.backend.Name()}
	if len(selected.sources) > 0 {
		graph, err = selected.semantic.activity(ctx, selected.sources, settings.Function, settings.MaxNodes, settings.JavaRelease)
	} else {
		err = fmt.Errorf("%w: no readable selected sources", activity.ErrSelection)
	}
	failed := selected.report(&graph.Diagnostics, &graph.Files, stderr)
	if err != nil {
		if o.explain {
			fmt.Fprint(stdout, explain.FormatActivity(explain.ActivityReport{Graph: graph, MaxNodes: settings.MaxNodes, Sources: selected.captured}))
		}
		if errors.Is(err, activity.ErrSelection) {
			if failed && !errors.Is(err, sequence.ErrAmbiguousEntry) {
				return exitParse, fmt.Errorf("activity analysis is incomplete and the selected function could not be analyzed: %w", err)
			}
			return exitArgs, err
		}
		if errors.Is(err, activity.ErrLimit) {
			return exitArgs, err
		}
		return exitError, err
	}
	result := diagramResult{summary: textsafe.Sprintf("Activity backend: %s\nFunction: %s\nSelected files: %d; nodes: %d; edges: %d\n", graph.Backend, graph.Function.Selector, len(selected.files), len(graph.Nodes), len(graph.Edges))}
	if result.content, err = plantuml.GenerateActivity(graph, plantuml.ActivityOptions{Title: o.title, MaxNodes: settings.MaxNodes}); err != nil {
		return exitError, err
	}
	if o.explain {
		result.explanation = explain.FormatActivity(explain.ActivityReport{Graph: graph, MaxNodes: settings.MaxNodes, Sources: selected.captured})
	}
	if failed {
		result.incomplete = errors.New("activity analysis is incomplete; diagram and diagnostics were preserved")
	}
	return finishDiagram(cfg, renderOpts, o.quiet, result, stdout, stderr)
}

func printActivityHelp(w io.Writer) {
	fmt.Fprint(w, `Draw source-backed control-flow possibilities inside one selected function.

Usage:
  umlgen activity [target] [flags]

Specify the function with --function or set diagrams.activity.function in .umlgen.yaml.

Flags:
      --function string           unique name, qualified name/signature, or context::selector (YAML: diagrams.activity.function)
      --language string           `+semanticLanguageChoices("activity")+` (YAML: language)
      --max-nodes int             hard CFG node cap including entry/exit (default 500) (YAML: diagrams.activity.max_nodes)
      --java-release int          Java source release >=17 (default 17); Java only (YAML: diagrams.activity.java_release)
      --analysis-timeout duration analysis deadline (default 30s; cooperative for Go) (YAML: diagrams.activity.analysis_timeout)
      --exclude string            replace configured excludes (repeatable) (YAML: exclude)
      --explain                   nodes, edges, captured source snippets and limitations
  -o, --output string             output file (default activity-diagram.puml) (YAML: output.file)
  -f, --format string             plantuml, svg, or png (YAML: output.format)
      --title string              safe diagram title
      --renderer string           auto, local, jar, or server (YAML: renderer.type)
      --server-url string         URL only for explicitly selected server renderer (YAML: renderer.server_url)
      --render-timeout duration   rendering timeout (default 30s; 0 disables timeout) (YAML: renderer.timeout)
      --config string             YAML configuration file
  -q, --quiet                     suppress progress, not requested explanations
  -v, --verbose                   verbose source progress

Explicit nodes and labeled CFG edges retain short-circuit branches, loop targets
and early exits; graph layout does not imply execution order or reachability.
Unsupported transfers are located terminal analysis barriers, not normal exits.
Calls and implicit exceptions/panics are not expanded. No target code is executed.
Go uses only captured local sources; Java requires JDK>=17 with project classpath,
processors, implicit source loading and code generation disabled. Analysis is fresh.
Class/package/sequence-only controls are rejected. Node cap/selection errors preserve
prior output. Partial parse/type failures preserve an available graph with exit 3.
`)
}
