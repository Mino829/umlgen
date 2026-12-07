package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Mino829/umlgen/internal/component"
	"github.com/Mino829/umlgen/internal/config"
	"github.com/Mino829/umlgen/internal/explain"
	"github.com/Mino829/umlgen/internal/golang"
	"github.com/Mino829/umlgen/internal/language"
	"github.com/Mino829/umlgen/internal/language/langspec"
	"github.com/Mino829/umlgen/internal/packagegraph"
	"github.com/Mino829/umlgen/internal/plantuml"
	"github.com/Mino829/umlgen/internal/scanner"
	"github.com/Mino829/umlgen/internal/textsafe"
)

type componentOptions struct {
	commonOptions
	diagramFlags
	boundary, title, mode, external string
	noCache, explain                bool
}

func runComponent(args []string, inherited commonOptions, stdout, stderr io.Writer) (int, error) {
	o := componentOptions{commonOptions: inherited}
	fs := flag.NewFlagSet("component", flag.ContinueOnError)
	fs.StringVar(&o.boundary, "boundary-config", "", "")
	fs.StringVar(&o.mode, "dependency-source", "", "")
	fs.StringVar(&o.external, "external", "", "")
	fs.StringVar(&o.title, "title", "", "")
	fs.BoolVar(&o.noCache, "no-cache", false, "")
	fs.BoolVar(&o.explain, "explain", false, "")
	o.registerOutput(fs)
	o.registerSources(fs)
	registerCommonFlags(fs, &o.commonOptions)
	set, err := parseDiagramFlags(fs, args)
	if errors.Is(err, flag.ErrHelp) {
		printComponentHelp(stdout)
		return exitOK, nil
	}
	if err != nil {
		return exitArgs, err
	}
	if o.quiet && o.verbose {
		return exitArgs, errors.New("--verbose and --quiet cannot be used together")
	}
	if fs.NArg() > 1 {
		return exitArgs, errors.New("component accepts at most one target")
	}
	cfg, _, err := loadConfig(o.configPath, "component-diagram.puml", suppliedPaths(set, fs.NArg() > 0, "boundary-config", config.KeyComponentBoundary)...)
	if err != nil {
		return exitArgs, err
	}
	settings := cfg.Diagrams.Component
	if set["boundary-config"] {
		settings.BoundaryConfig = o.boundary
	}
	if set["dependency-source"] {
		settings.DependencySource = o.mode
	}
	if set["external"] {
		settings.External = o.external
	}
	if settings.BoundaryConfig == "" {
		return exitArgs, errors.New("component requires --boundary-config or diagrams.component.boundary_config; architecture ownership is never inferred")
	}
	definition, err := component.LoadDefinition(settings.BoundaryConfig)
	if err != nil {
		if errors.Is(err, component.ErrBoundary) {
			return exitArgs, err
		}
		return exitError, err
	}
	mode := packagegraph.DependencySource(strings.ToLower(strings.TrimSpace(settings.DependencySource)))
	if mode != packagegraph.DeclaredTypes && mode != packagegraph.Imports && mode != packagegraph.Both {
		return exitArgs, fmt.Errorf("unsupported dependency source %q", mode)
	}
	external := strings.ToLower(strings.TrimSpace(settings.External))
	if external != "hide" && external != "show" {
		return exitArgs, fmt.Errorf("unsupported external visibility %q", external)
	}
	renderOpts, err := applyDiagramFlags(o.ctx, &cfg, o.diagramFlags, set)
	if err != nil {
		return exitArgs, err
	}
	targets := diagramTargets(cfg.Source, fs.Args())
	backend, err := language.Select(cfg.Language, targets, cfg.Exclude, nil)
	if err != nil {
		return exitArgs, err
	}
	report := explain.ComponentReport{Scope: explain.Scope{Targets: targets, Excludes: cfg.Exclude, Language: backend.DisplayName()}}
	files, err := scanSourceFiles(targets, cfg.Exclude, backend)
	if err != nil {
		return exitError, err
	}
	if len(files) == 0 {
		return exitError, fmt.Errorf("no %s files found in: %s", backend.DisplayName(), strings.Join(targets, ", "))
	}
	report.Scope.Files = len(files)
	if o.explain {
		report.Sources = make(map[string]explain.Source, len(files))
	}
	roots, err := packageSourceRoots(targets)
	if err != nil {
		return exitError, err
	}
	analysis := newSourceAnalysis(sourceAnalysisOptions{Parser: backend, Targets: targets, NoCache: o.noCache, CaptureSource: o.explain, Verbose: o.verbose}, stdout, stderr)
	sources := make([]packagegraph.Source, 0, len(files))
	var failures []packagegraph.Diagnostic
	contexts := make(map[string]string)
	for _, file := range files {
		result := analysis.parseFile(file)
		if o.explain && result.Captured {
			report.Sources[file] = explain.Source{Content: result.Content, Origin: "working tree"}
		}
		context := packageSourceContext(file, roots)
		if result.Err != nil {
			textsafe.Fprintf(stderr, "Warning: failed to parse %s: %v\n", file, result.Err)
			report.Failures = append(report.Failures, explain.Failure{Source: file, Message: result.Err.Error(), Origin: "working tree"})
			failedFile := packagegraph.File{Path: file}
			if result.Unit != nil {
				failedFile.ContentHash = result.Unit.ContentHash
			}
			failures = append(failures, packagegraph.Diagnostic{From: packagegraph.PackageID{Language: backend.Name(), Context: context}, Status: packagegraph.Unresolved, Code: "source-parse-error", File: failedFile})
			continue // Recovered/invalid declarations cannot prove a boundary dependency.
		}
		if backend.Spec().ModulePackages() {
			context = result.Unit.PackageContext
		}
		// Definition roots use physical identity, not invocation-path aliases
		// such as /var versus /private/var or a symlinked source directory.
		physical, ok := contexts[context]
		if !ok {
			physical, err = filepath.EvalSymlinks(context)
			if err != nil {
				return exitError, fmt.Errorf("resolve component source context %q: %w", context, err)
			}
			contexts[context] = physical
		}
		context = physical
		sources = append(sources, packagegraph.Source{Context: context, Unit: result.Unit, Language: backend.Name()})
	}
	analysis.reportCache()
	linkSources(sources, backend)
	if backend.Spec().StructuralImplementations {
		packageImplementations(sources, backend, o.explain)
	}
	known, err := packagegraph.Build(sources, mode)
	if err != nil {
		return exitError, err
	}
	known.Diagnostics = append(known.Diagnostics, failures...)
	if len(sources) == 0 {
		report.Graph = component.Graph{Definition: definition, Source: known}
		if o.explain {
			fmt.Fprint(stdout, explain.FormatComponent(report))
		}
		return exitParse, fmt.Errorf("failed to parse all %s files; previous component diagram preserved", backend.DisplayName())
	}
	modules, err := captureComponentModules(known)
	if err != nil {
		return exitError, err
	}
	graph, err := component.Project(known, definition, modules, component.Options{ShowExternal: external == "show"})
	report.Graph = graph
	if err != nil {
		if o.explain {
			report.Graph.Definition = definition
			report.Graph.Source = known
			report.Graph.Modules = modules
			fmt.Fprint(stdout, explain.FormatComponent(report))
		}
		if errors.Is(err, component.ErrBoundary) {
			return exitArgs, err
		}
		return exitError, err
	}
	for _, d := range graph.Diagnostics {
		textsafe.Fprintf(stderr, "Warning: %s:%d: %s: %s\n", definition.Source, d.Line, d.Code, d.Message)
	}
	result := diagramResult{summary: textsafe.Sprintf("Configured components: %d; displayed nodes: %d; inter-boundary dependencies: %d\n", len(definition.Components), len(graph.Nodes), len(graph.Dependencies))}
	if result.content, err = plantuml.GenerateComponent(graph, plantuml.ComponentOptions{Title: o.title, ContextLabel: workingDirectoryContext()}); err != nil {
		return exitError, err
	}
	if o.explain {
		result.explanation = explain.FormatComponent(report)
	}
	if len(report.Failures) > 0 {
		result.incomplete = errors.New("component source analysis is incomplete; diagram and diagnostics were preserved")
	}
	return finishDiagram(cfg, renderOpts, o.quiet, result, stdout, stderr)
}

func captureComponentModules(graph packagegraph.Graph) ([]component.Module, error) {
	seen := make(map[string]bool)
	var modules []component.Module
	for _, pkg := range graph.Packages {
		if pkg.Kind != packagegraph.InternalPackage || pkg.ID.Language != langspec.Go.Name || seen[pkg.ID.Context] {
			continue
		}
		seen[pkg.ID.Context] = true
		path := filepath.Join(pkg.ID.Context, langspec.Go.ModuleFile)
		content, err := scanner.ReadConfig(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("capture Go module metadata %s: %w", path, err)
		}
		name := golang.ModuleName(content)
		if name == "" {
			return nil, fmt.Errorf("cannot determine lexical Go module name from %s", path)
		}
		hash := sha256.Sum256(content)
		modules = append(modules, component.Module{Context: pkg.ID.Context, Name: name, File: path, Hash: hex.EncodeToString(hash[:])})
	}
	return modules, nil
}

func printComponentHelp(w io.Writer) {
	fmt.Fprint(w, `Aggregate package dependencies into explicitly configured architecture boundaries.

Usage:
  umlgen component [target] [flags]

Specify the boundary definition with --boundary-config or set
diagrams.component.boundary_config in .umlgen.yaml.

Flags:
      --boundary-config string   strict version: 1 boundary YAML (YAML: diagrams.component.boundary_config)
      --dependency-source string declared-types, imports, or both (default both) (YAML: diagrams.component.dependency_source)
      --external string          hide or show external package identities (default hide) (YAML: diagrams.component.external)
      --language string          `+languageChoices()+languageGroupNote()+` (YAML: language)
      --exclude string           replace configured file/path excludes (repeatable) (YAML: exclude)
      --no-cache                 disable syntax cache, not boundary validation
      --explain                  boundary ownership, original package/type/import evidence
  -o, --output string            output file (default component-diagram.puml) (YAML: output.file)
  -f, --format string            plantuml, svg, or png (YAML: output.format)
      --title string             safe diagram title
      --renderer string          auto, local, jar, or server (YAML: renderer.type)
      --server-url string        URL only for explicitly selected server renderer (YAML: renderer.server_url)
      --render-timeout duration  rendering timeout (default 30s; 0 disables timeout) (YAML: renderer.timeout)
      --config string            shared YAML configuration file
  -q, --quiet                    suppress progress, not requested explanations
  -v, --verbose                  verbose source/cache progress

Boundary selectors explicitly combine language with package_prefix, source_root,
or go_module. Prefixes match package separators, not text prefixes or globs.
source_root is an exact physical analysis-context root; go_module is an exact
captured Go module path, not a Java/Maven/Gradle module or dependency declaration.
Multiple component owners are errors, never first-match or longest-prefix wins.
Unassigned internal packages remain distinct nodes; external packages never acquire
source ownership. Internal dependencies retain evidence but do not draw self-arrows.
Provides/requires are configured display contracts: same names do not auto-connect.
No runtime communication, deployment, target build, processors or scripts are inferred
or executed. Existing class/package syntax parsers are used; Java needs no JDK.
Invalid boundaries preserve prior output. Partial failed files are excluded with
source diagnostics and exit 3; an all-failed analysis preserves the prior diagram.
Class/package focus, include, cycles, relation and layout controls do not apply.
`)
}
