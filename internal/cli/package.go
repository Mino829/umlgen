package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Mino829/umlgen/internal/config"
	"github.com/Mino829/umlgen/internal/explain"
	"github.com/Mino829/umlgen/internal/language"
	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/packagegraph"
	"github.com/Mino829/umlgen/internal/plantuml"
	"github.com/Mino829/umlgen/internal/renderer"
	"github.com/Mino829/umlgen/internal/textsafe"
)

type packageOptions struct {
	commonOptions
	diagramFlags
	include, title                     string
	dependencySource, external, cycles string
	focus, direction, relationKinds    string
	depth                              int
	skinParams                         stringList
	noCache, explain                   bool
	layoutDirection                    string
	set                                map[string]bool // flags given on the command line
}

// packageSettings is the resolved package-diagram configuration shared by
// package generation, package diff and watch planning.
type packageSettings struct {
	cfg        config.Config
	loadedPath string
	mode       packagegraph.DependencySource
	view       packagegraph.ViewOptions
	plant      plantuml.PackageOptions
	render     renderer.Config
}

func registerPackageFlags(fs *flag.FlagSet, o *packageOptions) {
	o.registerOutput(fs)
	o.registerSources(fs)
	fs.StringVar(&o.include, "include", "", "")
	fs.StringVar(&o.title, "title", "", "")
	fs.StringVar(&o.dependencySource, "dependency-source", "", "")
	fs.StringVar(&o.external, "external", "", "")
	fs.StringVar(&o.cycles, "cycles", "", "")
	fs.StringVar(&o.focus, "focus", "", "")
	fs.StringVar(&o.direction, "direction", "both", "")
	fs.StringVar(&o.relationKinds, "relations", "", "")
	fs.IntVar(&o.depth, "depth", 1, "")
	fs.Var(&o.skinParams, "skinparam", "")
	fs.BoolVar(&o.noCache, "no-cache", false, "")
	fs.BoolVar(&o.explain, "explain", false, "")
	fs.StringVar(&o.layoutDirection, "layout-direction", "", "")
	registerCommonFlags(fs, &o.commonOptions)
}

func runPackage(args []string, inherited commonOptions, stdout, stderr io.Writer) (int, error) {
	return runPackageMode(args, inherited, stdout, stderr, "")
}

func runPackageMode(args []string, inherited commonOptions, stdout, stderr io.Writer, revision string) (int, error) {
	o := packageOptions{commonOptions: inherited}
	fs := flag.NewFlagSet("package", flag.ContinueOnError)
	registerPackageFlags(fs, &o)
	var err error
	o.set, err = parseDiagramFlags(fs, args)
	if errors.Is(err, flag.ErrHelp) {
		printPackageHelp(stdout)
		return exitOK, nil
	}
	if err != nil {
		return exitArgs, err
	}
	if err := validatePackageRequest(o, fs.NArg(), revision); err != nil {
		return exitArgs, err
	}
	s, err := loadPackageConfiguration(o, fs.NArg() > 0, revision)
	if err != nil {
		return exitArgs, err
	}
	targets := diagramTargets(s.cfg.Source, fs.Args())
	if o.watchTargets != nil {
		targets = o.watchTargets
	}
	if revision != "" {
		return generatePackageDiff(revision, targets, o, s, stdout, stderr)
	}
	cfg, mode, viewOpts := s.cfg, s.mode, s.view
	backend, err := language.Select(cfg.Language, targets, cfg.Exclude, nil)
	if err != nil {
		return exitArgs, err
	}
	report := explain.PackageReport{Scope: explain.Scope{Targets: targets, Excludes: cfg.Exclude, Include: o.include, Language: backend.DisplayName()}}
	if o.explain {
		report.Sources = make(map[string]explain.Source)
	}
	if o.verbose {
		if s.loadedPath != "" {
			textsafe.Fprintf(stdout, "Config file: %s\n", s.loadedPath)
		}
		for _, target := range targets {
			textsafe.Fprintf(stdout, "Target: %s\n", target)
		}
		textsafe.Fprintf(stdout, "Language: %s\nScanning %s files...\n", backend.DisplayName(), backend.DisplayName())
	}
	files, err := scanSourceFiles(targets, cfg.Exclude, backend)
	if err != nil {
		if o.explain {
			report.Failures = []explain.Failure{{Source: strings.Join(targets, ", "), Message: err.Error(), Origin: "working tree"}}
			report.View = emptyPackageView(mode, viewOpts)
			fmt.Fprint(stdout, explain.FormatPackage(report))
		}
		return exitError, err
	}
	report.Scope.Files = len(files)
	if len(files) == 0 {
		if o.explain {
			report.View = emptyPackageView(mode, viewOpts)
			fmt.Fprint(stdout, explain.FormatPackage(report))
		}
		return exitError, fmt.Errorf("no %s files found in: %s", backend.DisplayName(), strings.Join(targets, ", "))
	}
	roots, err := packageSourceRoots(targets)
	if err != nil {
		return exitError, err
	}
	if o.verbose {
		for _, file := range files {
			textsafe.Fprintf(stdout, "Found: %s\n", file)
		}
	}
	analysis := newSourceAnalysis(sourceAnalysisOptions{Parser: backend, Targets: targets, NoCache: o.noCache, CaptureSource: o.explain, Verbose: o.verbose}, stdout, stderr)
	var sources []packagegraph.Source
	var readFailures []packagegraph.Diagnostic
	warnings, succeeded := 0, 0
	for _, file := range files {
		if o.ctx != nil && o.ctx.Err() != nil {
			return exitError, o.ctx.Err()
		}
		result := analysis.parseFile(file)
		if o.explain && result.Captured {
			report.Sources[file] = explain.Source{Content: result.Content, Origin: "working tree"}
		}
		context := packageSourceContext(file, roots)
		if result.Err != nil {
			warnings++
			textsafe.Fprintf(stderr, "Warning: failed to parse %s: %v\n", file, result.Err)
			if o.explain {
				report.Failures = append(report.Failures, explain.Failure{Source: file, Message: result.Err.Error(), Origin: "working tree"})
			}
		} else {
			succeeded++
			if backend.Spec().ModulePackages() {
				context = result.Unit.PackageContext
			}
		}
		if result.Unit != nil {
			sources = append(sources, packagegraph.Source{Context: context, Unit: result.Unit, Language: backend.Name()})
		} else {
			readFailures = append(readFailures, packagegraph.Diagnostic{From: packagegraph.PackageID{Language: backend.Name(), Context: context}, Status: packagegraph.Unresolved, Code: "source-read-error", File: packagegraph.File{Path: file}})
		}
	}
	analysis.reportCache()
	if o.strictParse && warnings > 0 {
		if o.explain {
			report.View = emptyPackageView(mode, viewOpts)
			fmt.Fprint(stdout, explain.FormatPackage(report))
		}
		return exitParse, fmt.Errorf("watch preserves the previous diagram because %d source file(s) failed to parse", warnings)
	}
	linkSources(sources, backend)
	if backend.Spec().StructuralImplementations {
		packageImplementations(sources, backend, o.explain)
	}
	known, err := packagegraph.Build(sources, mode)
	if err != nil {
		return exitError, err
	}
	known.Diagnostics = append(known.Diagnostics, readFailures...)
	report.Known = known
	selected := selectPackageScope(known, o.include, cfg.Exclude)
	if succeeded == 0 {
		report.View, err = packagegraph.Analyze(selected, viewOpts)
		if err != nil {
			return exitError, err
		}
		if o.explain {
			fmt.Fprint(stdout, explain.FormatPackage(report))
		}
		return exitParse, fmt.Errorf("failed to parse all %s files", backend.DisplayName())
	}
	if o.focus != "" {
		id, err := resolvePackageFocus(selected, o.focus)
		if err != nil {
			return exitArgs, err
		}
		viewOpts.Focus = &id
	}
	view, err := packagegraph.Analyze(selected, viewOpts)
	if err != nil {
		return exitArgs, err
	}
	report.View = view
	content, err := plantuml.GeneratePackage(view, s.plant)
	if err != nil {
		return exitError, err
	}
	path := diagramOutputPath(cfg.Output.File)
	if err := writeDiagram(path, content); err != nil {
		return exitOutput, err
	}
	if !o.quiet {
		textsafe.Fprintf(stdout, "Found %d %s files\n", len(files), backend.DisplayName())
		textsafe.Fprintf(stdout, "Selected %d packages and %d dependencies; displayed %d packages and %d dependencies\n", view.Scope.PackageCount, view.Scope.DependencyCount, len(view.Graph.Packages), len(view.Graph.Dependencies))
		textsafe.Fprintf(stdout, "Generated %s\n", path)
		if warnings != 0 {
			textsafe.Fprintf(stdout, "%d warning(s)\n", warnings)
		}
	}
	if o.explain {
		fmt.Fprint(stdout, explain.FormatPackage(report))
	}
	return renderDiagram(cfg.Output.Format, path, s.render, o.quiet, stdout, stderr)
}

// validatePackageRequest checks package flags that need no configuration, for
// the package and package diff commands and for watch requests.
func validatePackageRequest(o packageOptions, targets int, revision string) error {
	if o.verbose && o.quiet {
		return errors.New("--verbose and --quiet cannot be used together")
	}
	if targets > 1 {
		return errors.New("package accepts at most one target")
	}
	if revision != "" && (o.set["focus"] || o.set["depth"] || o.set["direction"]) {
		return errors.New("package diff does not support --focus, --depth or --direction")
	}
	if o.depth < 0 {
		return errors.New("--depth must be zero or greater")
	}
	if o.set["depth"] && o.focus == "" {
		return errors.New("--depth requires --focus")
	}
	if o.set["focus"] && o.focus == "" {
		return errors.New("--focus must not be empty")
	}
	if o.direction != "in" && o.direction != "out" && o.direction != "both" {
		return fmt.Errorf("unsupported package direction %q", o.direction)
	}
	if o.direction != "both" && o.focus == "" {
		return errors.New("--direction requires --focus")
	}
	return nil
}

// loadPackageConfiguration resolves the package-diagram settings. targets
// reports that the command line, not the configuration, names the sources.
func loadPackageConfiguration(o packageOptions, targets bool, revision string) (packageSettings, error) {
	var s packageSettings
	var err error
	output := "package-diagram.puml"
	if revision != "" {
		output = "package-change-diagram.puml"
	}
	s.cfg, s.loadedPath, err = loadConfig(o.configPath, output, suppliedPaths(o.set, targets || o.watchTargets != nil)...)
	if err != nil {
		return s, err
	}
	cfg := &s.cfg
	if s.render, err = applyDiagramFlags(o.ctx, cfg, o.diagramFlags, o.set); err != nil {
		return s, err
	}
	if o.watchExcludes != nil {
		cfg.Exclude = o.watchExcludes
	}
	if o.set["dependency-source"] {
		cfg.Diagrams.Package.DependencySource = o.dependencySource
	}
	if o.set["external"] {
		cfg.Diagrams.Package.External = o.external
	}
	if o.set["cycles"] {
		cfg.Diagrams.Package.Cycles = o.cycles
	}
	s.mode = packagegraph.DependencySource(strings.ToLower(strings.TrimSpace(cfg.Diagrams.Package.DependencySource)))
	if s.mode != packagegraph.DeclaredTypes && s.mode != packagegraph.Imports && s.mode != packagegraph.Both {
		return s, fmt.Errorf("unsupported dependency source %q", s.mode)
	}
	external := strings.ToLower(strings.TrimSpace(cfg.Diagrams.Package.External))
	if external != "hide" && external != "show" {
		return s, fmt.Errorf("unsupported external visibility %q: expected hide or show", external)
	}
	cycles := packagegraph.CycleMode(strings.ToLower(strings.TrimSpace(cfg.Diagrams.Package.Cycles)))
	if cycles != packagegraph.CyclesOff && cycles != packagegraph.CyclesMark && cycles != packagegraph.CyclesOnly {
		return s, fmt.Errorf("unsupported cycle mode %q", cycles)
	}
	s.view = packagegraph.ViewOptions{Depth: o.depth, Direction: packagegraph.Direction(o.direction), ShowExternal: external == "show", Cycles: cycles}
	if o.set["relations"] {
		if s.mode == packagegraph.Imports {
			return s, errors.New("--relations cannot be combined with imports-only dependencies")
		}
		kinds, err := parseRelationKinds(o.relationKinds)
		if err != nil {
			return s, err
		}
		for kind := range kinds {
			s.view.Relations = append(s.view.Relations, kind)
		}
		slices.Sort(s.view.Relations)
	}
	if o.set["layout-direction"] {
		cfg.Layout.Direction = o.layoutDirection
	}
	style := make(map[string]string, len(cfg.Layout.SkinParams)+len(o.skinParams))
	for key, value := range cfg.Layout.SkinParams {
		if key != "classAttributeIconSize" {
			style[key] = value
		}
	}
	if style, err = applySkinParams(style, o.skinParams); err != nil {
		return s, err
	}
	s.plant = plantuml.PackageOptions{Title: o.title, LayoutDirection: cfg.Layout.Direction, SkinParams: style, ContextLabel: workingDirectoryContext()}
	return s, s.plant.Validate()
}

// workingDirectoryContext spells a package context relative to the working
// directory (forward slashes, "." for the directory itself), so that shared
// diagrams do not reveal local absolute paths; a relative spelling is also a
// valid --focus context. Git snapshot contexts have symbolic links resolved,
// so the resolved working directory is tried too and the shorter spelling
// wins. A context with no relative spelling (another Windows volume) shows
// its last element only.
func workingDirectoryContext() func(string) string {
	var bases []string
	if directory, err := os.Getwd(); err == nil {
		bases = append(bases, directory)
		if resolved, err := filepath.EvalSymlinks(directory); err == nil && resolved != directory {
			bases = append(bases, resolved)
		}
	}
	return func(context string) string {
		if !filepath.IsAbs(context) {
			return context
		}
		best := ""
		for _, base := range bases {
			if relative, err := filepath.Rel(base, context); err == nil && (best == "" || len(relative) < len(best)) {
				best = relative
			}
		}
		if best == "" {
			return filepath.Base(context)
		}
		return filepath.ToSlash(best)
	}
}

func emptyPackageView(mode packagegraph.DependencySource, opts packagegraph.ViewOptions) packagegraph.View {
	return packagegraph.View{Graph: packagegraph.Graph{Source: mode}, Scope: packagegraph.AnalysisScope{Source: mode, Relations: opts.Relations, Depth: opts.Depth, Direction: opts.Direction, ShowExternal: opts.ShowExternal, Cycles: opts.Cycles}}
}

func packageSourceRoots(targets []string) ([]string, error) {
	var roots []string
	for _, target := range targets {
		absolute, err := filepath.Abs(target)
		if err != nil {
			return nil, err
		}
		info, err := os.Stat(absolute)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			absolute = filepath.Dir(absolute)
		}
		roots = append(roots, filepath.Clean(absolute))
	}
	slices.SortFunc(roots, func(a, b string) int {
		if len(a) != len(b) {
			return len(a) - len(b)
		}
		return strings.Compare(a, b)
	})
	return slices.Compact(roots), nil
}

func packageSourceContext(path string, roots []string) string {
	for _, root := range roots {
		relative, err := filepath.Rel(root, path)
		if err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			return root
		}
	}
	return filepath.Dir(path)
}

// linkSources binds file-scoped names, compilation-wide imports and
// re-exports across one snapshot's parsed units.
func linkSources(sources []packagegraph.Source, backend language.Parser) {
	if !backend.Spec().Linked() {
		return
	}
	units := make([]*model.SourceUnit, len(sources))
	for i, source := range sources {
		units[i] = source.Unit
	}
	backend.Link(units)
}

// Preserve each file's imports/members while attaching derived implementation
// records only to its actual declaration anchor. Never merge equal names across
// independent module contexts, and collect matched methods only for --explain.
func packageImplementations(sources []packagegraph.Source, backend language.Parser, withEvidence bool) {
	groups := make(map[string][]*model.SourceUnit)
	for _, source := range sources {
		if source.Unit.PackagePath != "" {
			groups[source.Context] = append(groups[source.Context], source.Unit)
		}
	}
	for _, units := range groups {
		var types []model.Type
		for _, unit := range units {
			types = append(types, unit.Types...)
		}
		derived := make(map[string]model.Type)
		for _, typ := range backend.Finalize(types, withEvidence) {
			derived[typ.QualifiedName()] = typ
		}
		for _, unit := range units {
			for n, typ := range unit.Types {
				final := derived[typ.QualifiedName()]
				if final.Source == unit.Path {
					unit.Types[n].Implements = final.Implements
					unit.Types[n].ImplementationMethods = final.ImplementationMethods
				}
			}
		}
	}
}

func selectPackageScope(known packagegraph.Graph, include string, excludes []string) packagegraph.Graph {
	if include == "" && len(excludes) == 0 {
		return known
	}
	selected := packagegraph.Graph{Source: known.Source}
	keep := make(map[packagegraph.PackageID]bool, len(known.Packages))
	for _, pkg := range known.Packages {
		if includePackage(pkg.ID.Name, include) && !excludePackage(pkg.ID.Name, excludes) {
			keep[pkg.ID] = true
			selected.Packages = append(selected.Packages, pkg)
		}
	}
	for _, edge := range known.Dependencies {
		if keep[edge.From] && keep[edge.To] {
			selected.Dependencies = append(selected.Dependencies, edge)
		}
	}
	for _, diagnostic := range known.Diagnostics {
		if keep[diagnostic.From] || diagnostic.Code == "syntax-error" || diagnostic.Code == "source-read-error" || diagnostic.Code == "unsupported-module-declaration" {
			selected.Diagnostics = append(selected.Diagnostics, diagnostic)
		}
	}
	return selected
}

func resolvePackageFocus(graph packagegraph.Graph, selector string) (packagegraph.PackageID, error) {
	name, context := selector, ""
	if at := strings.LastIndex(selector, "::"); at >= 0 {
		context = selector[:at]
		name = selector[at+2:]
		absolute, err := filepath.Abs(context)
		if err != nil {
			return packagegraph.PackageID{}, err
		}
		context = filepath.Clean(absolute)
	}
	if name == "(unnamed package)" {
		name = ""
	}
	var matches []packagegraph.PackageID
	for _, pkg := range graph.Packages {
		if pkg.ID.Name == name && (context == "" || pkg.ID.Context == context) {
			matches = append(matches, pkg.ID)
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(matches) == 0 {
		return packagegraph.PackageID{}, fmt.Errorf("focus package not found: %s", selector)
	}
	var candidates []string
	for _, id := range matches {
		display := id.Name
		if display == "" {
			display = "(unnamed package)"
		}
		candidates = append(candidates, id.Context+"::"+display)
	}
	slices.Sort(candidates)
	return packagegraph.PackageID{}, fmt.Errorf("focus package %q is ambiguous; use one of: %s", selector, strings.Join(candidates, ", "))
}

func printPackageHelp(w io.Writer) {
	fmt.Fprint(w, `Generate a package dependency diagram from `+languageList("or")+` source code.

Usage:
  umlgen package [target] [flags]

Flags:
      --dependency-source string  declared-types, imports, or both (default declared-types)
      --external string           hide or show external import paths (default hide)
      --cycles string             off, mark, or only (default mark)
      --focus string              canonical package name or context::name
      --depth int                 package hop distance from focus (default 1)
      --direction string          in, out, or both (default both)
      --relations string          comma-separated type relation kinds (not with imports-only)
      --include string            include package prefix
      --exclude string            replace configured excludes (repeatable)
      --language string           `+languageChoices()+languageGroupNote()+`
      --no-cache                  bypass parse cache reads and writes
      --explain                   explain package evidence, snapshots and analysis limits
  -o, --output string             output path (default package-diagram.puml)
  -f, --format string             plantuml, svg, or png
      --title string              diagram title
      --layout-direction string   top-to-bottom or left-to-right
      --skinparam key=value       linetype or shadowing (repeatable)
      --renderer string           auto, local, jar, or server
      --server-url string         server URL, only for explicit server renderer
      --render-timeout duration   rendering timeout (default 30s; 0 disables timeout)
      --config string             configuration file path
  -q, --quiet                     suppress normal output (not requested explanations)
  -v, --verbose                   enable verbose output

Cycles describe the selected source model, not compiler/build validity.
Class/future-diagram-only flags are rejected. Git comparisons use diff --diagram package.
`)
}
