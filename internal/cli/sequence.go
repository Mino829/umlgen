package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Mino829/umlgen/internal/config"
	"github.com/Mino829/umlgen/internal/csharp"
	"github.com/Mino829/umlgen/internal/explain"
	"github.com/Mino829/umlgen/internal/language"
	"github.com/Mino829/umlgen/internal/language/langspec"
	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/plantuml"
	"github.com/Mino829/umlgen/internal/scanner"
	"github.com/Mino829/umlgen/internal/sequence"
	"github.com/Mino829/umlgen/internal/textsafe"
)

type sequenceOptions struct {
	commonOptions
	diagramFlags
	entry, title                                            string
	maxCallDepth, maxParticipants, maxMessages, javaRelease int
	analysisTimeout                                         time.Duration
	explain                                                 bool
}

func runSequence(args []string, inherited commonOptions, stdout, stderr io.Writer) (int, error) {
	o := sequenceOptions{commonOptions: inherited}
	fs := flag.NewFlagSet("sequence", flag.ContinueOnError)
	fs.StringVar(&o.entry, "entry", "", "")
	fs.IntVar(&o.maxCallDepth, "max-call-depth", 0, "")
	fs.IntVar(&o.maxParticipants, "max-participants", 0, "")
	fs.IntVar(&o.maxMessages, "max-messages", 0, "")
	fs.IntVar(&o.javaRelease, "java-release", 0, "")
	fs.DurationVar(&o.analysisTimeout, "analysis-timeout", 0, "")
	fs.StringVar(&o.title, "title", "", "")
	fs.BoolVar(&o.explain, "explain", false, "")
	o.registerOutput(fs)
	o.registerSources(fs)
	registerCommonFlags(fs, &o.commonOptions)
	set, err := parseDiagramFlags(fs, args)
	if errors.Is(err, flag.ErrHelp) {
		printSequenceHelp(stdout)
		return exitOK, nil
	}
	if err != nil {
		return exitArgs, err
	}
	if o.quiet && o.verbose {
		return exitArgs, errors.New("--verbose and --quiet cannot be used together")
	}
	if fs.NArg() > 1 {
		return exitArgs, errors.New("sequence accepts at most one target")
	}
	cfg, _, err := loadConfig(o.configPath, "sequence-diagram.puml", suppliedPaths(set, fs.NArg() > 0)...)
	if err != nil {
		return exitArgs, err
	}
	settings := cfg.Diagrams.Sequence
	if set["entry"] {
		settings.Entry = o.entry
	}
	if set["max-call-depth"] {
		settings.MaxCallDepth = o.maxCallDepth
	}
	if set["max-participants"] {
		settings.MaxParticipants = o.maxParticipants
	}
	if set["max-messages"] {
		settings.MaxMessages = o.maxMessages
	}
	if set["java-release"] {
		settings.JavaRelease = o.javaRelease
	}
	if set["analysis-timeout"] {
		settings.AnalysisTimeout = o.analysisTimeout
	}
	if strings.TrimSpace(settings.Entry) == "" {
		return exitArgs, errors.New("sequence requires a non-empty --entry or diagrams.sequence.entry")
	}
	if settings.MaxCallDepth < 0 || settings.MaxParticipants < 1 || settings.MaxMessages < 1 {
		return exitArgs, errors.New("sequence max-call-depth must be nonnegative and max-participants/max-messages must be positive")
	}
	if settings.JavaRelease < 17 || settings.AnalysisTimeout <= 0 {
		return exitArgs, errors.New("sequence java-release must be at least 17 and analysis-timeout must be positive")
	}
	renderOpts, err := applyDiagramFlags(o.ctx, &cfg, o.diagramFlags, set)
	if err != nil {
		return exitArgs, err
	}
	ctx, cancel := analysisContext(o.ctx, settings.AnalysisTimeout)
	defer cancel()
	selected, code, err := readSelectedSources(ctx, "sequence", cfg, fs.Args(), set["java-release"], o.verbose, o.explain, stdout)
	if err != nil {
		return code, err
	}
	limits := sequence.Limits{MaxCallDepth: settings.MaxCallDepth, MaxParticipants: settings.MaxParticipants, MaxMessages: settings.MaxMessages}
	program := sequence.Program{Language: selected.backend.Name()}
	if len(selected.sources) > 0 {
		program, err = selected.semantic.sequence(ctx, selected.sources, settings.JavaRelease)
		if err != nil {
			return exitError, err
		}
	}
	failed := selected.report(&program.Diagnostics, &program.Files, stderr)
	entry, err := sequence.Select(program, settings.Entry)
	if err != nil {
		if o.explain {
			fmt.Fprint(stdout, explain.FormatSequence(explain.SequenceReport{View: sequence.View{Program: program, Limits: limits}, Sources: selected.captured}))
		}
		if failed && !errors.Is(err, sequence.ErrAmbiguousEntry) {
			return exitParse, fmt.Errorf("sequence analysis is incomplete and the selected entry could not be analyzed: %w", err)
		}
		return exitArgs, err
	}
	view, err := sequence.Project(program, entry, limits)
	if err != nil {
		return exitArgs, err
	}
	result := diagramResult{summary: textsafe.Sprintf("Sequence backend: %s\nEntry: %s\nSelected files: %d; callables: %d; messages: %d; omissions: %d\n", program.Backend, entry.Selector, len(selected.files), len(program.Callables), view.Messages, view.Omissions)}
	if result.content, err = plantuml.GenerateSequence(view, plantuml.SequenceOptions{Title: o.title}); err != nil {
		return exitError, err
	}
	if o.explain {
		result.explanation = explain.FormatSequence(explain.SequenceReport{View: view, Sources: selected.captured})
	}
	if failed {
		result.incomplete = errors.New("sequence analysis is incomplete; diagram and diagnostics were preserved")
	}
	return finishDiagram(cfg, renderOpts, o.quiet, result, stdout, stderr)
}

// selectedSources are the sources of one semantic analysis, read once so the
// analysis and --explain see identical bytes.
type selectedSources struct {
	backend  language.Parser
	semantic semanticBackend
	files    []string
	sources  []sequence.Source
	failures []sequence.Diagnostic
	// projectWarnings report project metadata that was not evaluated.
	projectWarnings []sequence.Diagnostic
	captured        map[string]explain.Source
}

// analysisContext starts the --analysis-timeout deadline from the command's
// context before sources are collected, so collection counts against it too.
func analysisContext(parent context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if parent == nil {
		parent = context.Background()
	}
	return context.WithTimeout(parent, timeout)
}

// One semantic analysis holds every selected source in memory, so the
// selection is bounded in files and total bytes, beyond the per-file limit.
var (
	maxSelectedSources     = 50_000
	maxSelectedSourceBytes = int64(128 << 20)
)

// readSelectedSources selects the parser and semantic backend and reads every
// selected source of a sequence, activity or state analysis. A language without
// a semantic backend is an argument error. Unreadable or non-regular files
// become source-read-error diagnostics instead of aborting the analysis.
// Collection stops when ctx ends or the selection exceeds its limits.
func readSelectedSources(ctx context.Context, kind string, cfg config.Config, positional []string, javaRelease, verbose, capture bool, stdout io.Writer) (selectedSources, int, error) {
	if err := ctx.Err(); err != nil {
		return selectedSources{}, exitError, fmt.Errorf("%s source collection: %w", kind, err)
	}
	targets := diagramTargets(cfg.Source, positional)
	backend, err := language.SelectContext(ctx, cfg.Language, targets, cfg.Exclude, nil)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return selectedSources{}, exitError, fmt.Errorf("%s source collection: %w", kind, ctxErr)
	}
	if err != nil {
		return selectedSources{}, exitArgs, err
	}
	semantic, err := semanticBackendFor(kind, backend)
	if err != nil {
		return selectedSources{}, exitArgs, err
	}
	if !semantic.javaRelease && javaRelease {
		return selectedSources{}, exitArgs, fmt.Errorf("--java-release is only supported for Java %s analysis", kind)
	}
	// The walk itself stops at the deadline or the file limit.
	files, err := scanSourceFilesContext(ctx, maxSelectedSources, targets, cfg.Exclude, backend)
	if errors.Is(err, scanner.ErrTooManyFiles) {
		return selectedSources{}, exitError, fmt.Errorf("%s files exceed the %s analysis limit of %d; narrow the target or use --exclude", backend.DisplayName(), kind, maxSelectedSources)
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return selectedSources{}, exitError, fmt.Errorf("%s source collection: %w", kind, ctxErr)
	}
	if err != nil {
		return selectedSources{}, exitError, err
	}
	if len(files) == 0 {
		return selectedSources{}, exitError, fmt.Errorf("no %s files found in: %s", backend.DisplayName(), strings.Join(targets, ", "))
	}
	roots, err := packageSourceRoots(targets)
	if err != nil {
		return selectedSources{}, exitError, err
	}
	s := selectedSources{backend: backend, semantic: semantic, files: files, sources: make([]sequence.Source, 0, len(files))}
	named := make(map[string]bool)
	for _, target := range targets {
		if info, err := os.Stat(target); err == nil && !info.IsDir() {
			if absolute, err := filepath.Abs(target); err == nil {
				named[absolute] = true
			}
		}
	}
	if capture {
		s.captured = make(map[string]explain.Source, len(files))
	}
	var projects map[string]int
	var metadata *csharp.WorkingProjects
	var warned map[model.CompilationWarning]bool
	warn := func(warnings []model.CompilationWarning) {
		for _, warning := range warnings {
			if !warned[warning] {
				warned[warning] = true
				s.projectWarnings = append(s.projectWarnings, sequence.Diagnostic{Code: "project-metadata", Message: warning.Message, File: warning.Path, Span: model.SourceSpan{Start: model.SourcePosition{Line: warning.Line}}})
			}
		}
	}
	// projectFiles holds the project file of each source's compilation.
	var projectFiles []string
	if backend.Name() == langspec.CSharp.Name {
		projects = make(map[string]int)
		metadata = &csharp.WorkingProjects{}
		for _, root := range roots {
			metadata.Index(root)
		}
		warned = make(map[model.CompilationWarning]bool)
	}
	var total int64
	for _, path := range files {
		if err := ctx.Err(); err != nil {
			return selectedSources{}, exitError, fmt.Errorf("%s source collection: %w", kind, err)
		}
		if verbose {
			textsafe.Fprintf(stdout, "Reading %s source: %s\n", kind, path)
		}
		info, readErr := os.Lstat(path)
		if readErr == nil && !info.Mode().IsRegular() {
			readErr = fmt.Errorf("%s sources must be regular files; source symlinks and special files are not supported", kind)
		}
		if readErr == nil && total+info.Size() > maxSelectedSourceBytes {
			return selectedSources{}, exitError, selectionTooLarge(kind)
		}
		var content []byte
		if readErr == nil {
			content, readErr = scanner.ReadRegular(path, scanner.MaxSourceBytes)
		}
		if total += int64(len(content)); total > maxSelectedSourceBytes {
			return selectedSources{}, exitError, selectionTooLarge(kind)
		}
		// Java validates content in the bridge preflight, preserving its fatal
		// input error without scanning valid source twice.
		if readErr == nil && backend.Name() != langspec.Java.Name {
			readErr = scanner.ValidateSourceEncoding(content)
		}
		if readErr != nil {
			s.failures = append(s.failures, sequence.Diagnostic{Code: "source-read-error", File: path, Message: readErr.Error(), Error: true})
			continue
		}
		source := sequence.Source{Path: path, Root: packageSourceContext(path, roots), Content: content, Named: named[path]}
		if projects != nil {
			source.Compilation = csharpCompilation(path, source.Root, projects)
			unit := model.SourceUnit{Path: path}
			metadata.Bind(&unit, source.Root)
			metadata.Link(&unit)
			// A source outside every project directory that exactly one
			// project links with <Compile Include>, from any selected root,
			// belongs to that project;
			// other memberships keep the marker-only compilation.
			if len(unit.Compilations) == 2 && unit.Compilations[0].Path == "" {
				source.Compilation = filepath.Dir(unit.Compilations[1].Path)
			}
			var projectFile string
			for _, project := range unit.Compilations {
				if project.Path != "" && filepath.Dir(project.Path) == source.Compilation {
					source.Imports = project.Imports
					projectFile = project.Path
				}
			}
			projectFiles = append(projectFiles, projectFile)
			warn(unit.ProjectWarnings)
		}
		s.sources = append(s.sources, source)
		if capture {
			s.captured[path] = explain.Source{Content: content, Origin: "working tree"}
		}
	}
	// References resolve once every bound source has loaded its metadata.
	closures := make(map[string][]string)
	for i, project := range projectFiles {
		if project == "" {
			continue
		}
		references, done := closures[project]
		if !done {
			files, warnings := metadata.References(project)
			for _, file := range files {
				references = append(references, filepath.Dir(file))
			}
			closures[project] = references
			warn(warnings)
		}
		s.sources[i].References = references
	}
	return s, exitOK, nil
}

func selectionTooLarge(kind string) error {
	return fmt.Errorf("selected sources exceed the %s analysis limit of %d MiB in total; narrow the target or use --exclude", kind, maxSelectedSourceBytes>>20)
}

// csharpCompilation uses marker names only, not MSBuild project membership.
// With multiple nearest markers, no cross-file membership can be inferred.
func csharpCompilation(path, root string, projects map[string]int) string {
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return path
	}
	for dir := filepath.Dir(rel); ; dir = filepath.Dir(dir) {
		absolute := filepath.Join(root, dir)
		count, cached := projects[absolute]
		if !cached {
			entries, err := os.ReadDir(absolute)
			if err != nil {
				return path
			}
			for _, entry := range entries {
				if !strings.EqualFold(filepath.Ext(entry.Name()), ".csproj") {
					continue
				}
				if info, err := entry.Info(); err == nil && info.Mode().IsRegular() {
					count++
				}
			}
			projects[absolute] = count
		}
		if count > 1 {
			return path
		}
		if count == 1 || dir == "." {
			return absolute
		}
	}
}

// report appends read failures to an analysis result's diagnostics and files,
// prints every diagnostic as a warning and reports whether any is an error.
func (s selectedSources) report(diagnostics *[]sequence.Diagnostic, files *[]sequence.File, stderr io.Writer) bool {
	*diagnostics = append(*diagnostics, s.projectWarnings...)
	*diagnostics = append(*diagnostics, s.failures...)
	for _, failure := range s.failures {
		*files = append(*files, sequence.File{Path: failure.File})
	}
	failed := false
	for _, d := range *diagnostics {
		failed = failed || d.Error
		textsafe.Fprintf(stderr, "Warning: %s:%d:%d: %s: %s\n", d.File, d.Span.Start.Line, d.Span.Start.Column, d.Code, d.Message)
	}
	return failed
}

func printSequenceHelp(w io.Writer) {
	fmt.Fprint(w, `Project source-backed static calls and control regions, not an execution trace.

Usage:
  umlgen sequence [target] [flags]

Specify the entry with --entry or set diagrams.sequence.entry in .umlgen.yaml.

Flags:
      --entry string              unique simple name, qualified name/signature, or context::selector (YAML: diagrams.sequence.entry)
      --language string           `+semanticLanguageChoices("sequence")+` (YAML: language)
      --max-call-depth int        direct-call expansion depth; 0 keeps entry calls only (default 3) (YAML: diagrams.sequence.max_call_depth)
      --max-participants int      participant cap including entry (default 30) (YAML: diagrams.sequence.max_participants)
      --max-messages int          call/async/defer/channel message cap (default 200) (YAML: diagrams.sequence.max_messages)
      --java-release int          Java source release >=17 (default 17); Java only (YAML: diagrams.sequence.java_release)
      --analysis-timeout duration analysis deadline (default 30s; cooperative for Go, C#, TypeScript, Kotlin and Python) (YAML: diagrams.sequence.analysis_timeout)
      --exclude string            replace configured path excludes (repeatable) (YAML: exclude)
      --explain                   source positions/snippets, candidates, diagnostics and omissions
  -o, --output string             output file (default sequence-diagram.puml) (YAML: output.file)
  -f, --format string             plantuml, svg, or png (YAML: output.format)
      --title string              safe diagram title
      --renderer string           auto, local, jar, or server (YAML: renderer.type)
      --server-url string         URL only for explicitly selected server renderer (YAML: renderer.server_url)
      --render-timeout duration   rendering timeout (default 30s; 0 disables timeout) (YAML: renderer.timeout)
      --config string             YAML configuration file
  -q, --quiet                     suppress progress, not requested explanations
  -v, --verbose                   verbose source progress

Go uses go/types with selected local sources only: no go command, downloads, drivers or cgo.
C# reads selected .cs sources with Tree-sitter only: no dotnet, MSBuild, restore, NuGet, analyzers or
source generators. Calls it cannot prove are shown unexpanded; await marks a possible suspension.
TypeScript reads selected .ts/.tsx sources with Tree-sitter only: no tsc, Node or npm, and no
downloads. Imports resolve as in class diagrams (relative, index, tsconfig paths, workspace packages).
Interface, overridable and function-value calls, computed members, JSX and Promise callbacks stay
unexpanded; await marks a possible suspension.
Kotlin reads selected .kt sources with Tree-sitter only: no kotlinc, Gradle, kapt or KSP, and no
downloads. Final members, private, object and companion members, constructors, top-level and local
functions expand; open/abstract/interface members, function values, delegated properties, unproven
overloads and implicit receivers of unknown type stay unexpanded. A suspend call marks a possible
suspension; launch/async start coroutines that are not joined. Java calls stay external.
Python reads selected .py sources with Tree-sitter only: no interpreter, mypy or pyright, no imports
and no downloads. A call expands only when one body is proved: stable module, nested and imported
functions, exact construction, an exact class qualifier, typing.final contracts and private names.
self/cls, annotated receivers, decorators, getattr, dynamic imports and rebound names stay unexpanded.
await marks a possible suspension; calling an async def creates a coroutine, not a run.
Java requires JDK>=17 and runs only the trusted embedded javac analysis helper with
annotation processing, implicit source loading, project classpath and code generation disabled.
Dynamic calls are alternatives; go/defer are not synchronous execution. Values and loop
counts are unknown. Recursion/limits and unsupported regions remain visible.
Sequence semantic analysis is always fresh; class/package --no-cache and layout flags do not apply.
Partial analysis errors produce a diagram with exit 3; unavailable entry preserves prior output.
`)
}
