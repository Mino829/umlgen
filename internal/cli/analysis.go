package cli

import (
	"context"
	"fmt"
	"io"
	"slices"

	"github.com/Mino829/umlgen/internal/gitsnapshot"
	"github.com/Mino829/umlgen/internal/javacache"
	"github.com/Mino829/umlgen/internal/language"
	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/scanner"
	"github.com/Mino829/umlgen/internal/textsafe"
)

type sourceAnalysisOptions struct {
	Parser language.Parser
	// Targets are the working-tree scan targets; they bound the project
	// marker search of files outside a Git repository.
	Targets                         []string
	NoCache, CaptureSource, Verbose bool
}

type sourceFileResult struct {
	Unit     *model.SourceUnit
	Content  []byte
	Captured bool
	Err      error
}

type sourceAnalysis struct {
	parser           language.Parser
	caches           map[string]*javacache.Cache
	roots            []string
	capture, verbose bool
	stdout, stderr   io.Writer
	hits, misses     int
	warned           map[compilationWarning]bool
}

type compilationWarning struct {
	model.CompilationWarning
	origin string
}

func scanSourceFiles(targets, excludes []string, parser language.Parser) ([]string, error) {
	return scanSourceFilesContext(context.Background(), 0, targets, excludes, parser)
}

// scanSourceFilesContext stops scanning when ctx ends or, for a positive
// limit, once more than limit candidate files are found.
func scanSourceFilesContext(ctx context.Context, limit int, targets, excludes []string, parser language.Parser) ([]string, error) {
	files, err := scanner.SourceFilesContext(ctx, limit, targets, excludes, parser.Extensions()...)
	if err != nil {
		return nil, err
	}
	return matchingFiles(files, parser.MatchesPath), nil
}

func newSourceAnalysis(opts sourceAnalysisOptions, stdout, stderr io.Writer) *sourceAnalysis {
	a := &sourceAnalysis{parser: language.ForRun(opts.Parser), capture: opts.CaptureSource, verbose: opts.Verbose, stdout: stdout, stderr: stderr}
	for _, target := range opts.Targets {
		// A target that no longer exists has no working-tree files to bind.
		if roots, err := packageSourceRoots([]string{target}); err == nil {
			a.roots = append(a.roots, roots...)
		}
	}
	slices.SortFunc(a.roots, func(x, y string) int { return len(x) - len(y) })
	if opts.NoCache {
		if opts.Verbose {
			fmt.Fprintln(stdout, "Cache: disabled")
		}
		return a
	}
	for _, member := range language.Members(opts.Parser) {
		cache, err := javacache.OpenFor(Version, member.Name(), member.CacheSchema(), member.ParseSource)
		if err != nil {
			textsafe.Fprintf(stderr, "Warning: cache disabled: %v\n", err)
			continue
		}
		if a.caches == nil {
			a.caches = make(map[string]*javacache.Cache)
		}
		a.caches[member.Name()] = cache
	}
	return a
}

// parserFailure turns a parser panic into the parse error of the one file
// being parsed, so an input the parser does not handle cannot end the run.
func parserFailure(unit **model.SourceUnit, err *error) {
	if failure := recover(); failure != nil {
		*unit, *err = nil, fmt.Errorf("internal parser error: %v", failure)
	}
}

func (a *sourceAnalysis) parseFile(path string) (parsed sourceFileResult) {
	if a.verbose {
		textsafe.Fprintf(a.stdout, "Parsing: %s\n", path)
	}
	defer parserFailure(&parsed.Unit, &parsed.Err)
	if a.capture {
		parsed.Content, parsed.Err = scanner.ReadSource(path)
		if parsed.Err != nil {
			return parsed
		}
		parsed.Captured = true
	}
	if cache := a.caches[language.ForPath(a.parser, path).Name()]; cache == nil {
		if a.capture {
			parsed.Unit, parsed.Err = a.parser.ParseSource(path, parsed.Content)
		} else {
			parsed.Unit, parsed.Err = a.parser.ParseFile(path)
		}
	} else {
		var result javacache.Result
		if a.capture {
			result, parsed.Err = cache.ParseSource(path, parsed.Content)
		} else {
			result, parsed.Err = cache.ParseFile(path)
		}
		parsed.Unit = result.Unit
		if result.Hit {
			a.hits++
		} else {
			a.misses++
		}
		if result.CacheError != nil {
			textsafe.Fprintf(a.stderr, "Warning: cache entry was refreshed for %s: %v\n", path, result.CacheError)
		}
	}
	if parsed.Err == nil {
		a.parser.BindContext(parsed.Unit, packageSourceContext(path, a.roots))
		a.reportProjectWarnings(parsed.Unit, "working tree")
	}
	return parsed
}

func (a *sourceAnalysis) bindSnapshot(unit *model.SourceUnit, snapshot gitsnapshot.Snapshot) {
	snapshot.BindContext(unit)
	a.reportProjectWarnings(unit, "Git "+snapshot.Revision)
}

func (a *sourceAnalysis) reportProjectWarnings(unit *model.SourceUnit, origin string) {
	if unit == nil {
		return
	}
	for _, warning := range unit.ProjectWarnings {
		key := compilationWarning{warning, origin}
		if a.warned[key] {
			continue
		}
		if a.warned == nil {
			a.warned = make(map[compilationWarning]bool)
		}
		a.warned[key] = true
		if warning.Line != 0 {
			textsafe.Fprintf(a.stderr, "Warning: %s:%d (%s): %s\n", warning.Path, warning.Line, origin, warning.Message)
		} else {
			textsafe.Fprintf(a.stderr, "Warning: %s (%s): %s\n", warning.Path, origin, warning.Message)
		}
	}
}

func (a *sourceAnalysis) reportCache() {
	if a.verbose && len(a.caches) > 0 {
		textsafe.Fprintf(a.stdout, "Cache hits: %d, misses: %d\n", a.hits, a.misses)
	}
}
