package cli

import (
	"fmt"
	"io"
	"os"

	"github.com/Mino829/umlgen/internal/javacache"
	"github.com/Mino829/umlgen/internal/language"
	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/scanner"
)

type sourceAnalysisOptions struct {
	Parser                          language.Parser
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
	cache            *javacache.Cache
	capture, verbose bool
	stdout, stderr   io.Writer
	hits, misses     int
}

func scanSourceFiles(targets, excludes []string, parser language.Parser) ([]string, error) {
	files, err := scanner.SourceFiles(targets, excludes, parser.Extensions()...)
	if err != nil {
		return nil, err
	}
	return matchingFiles(files, parser.MatchesPath), nil
}

func newSourceAnalysis(opts sourceAnalysisOptions, stdout, stderr io.Writer) *sourceAnalysis {
	a := &sourceAnalysis{parser: opts.Parser, capture: opts.CaptureSource, verbose: opts.Verbose, stdout: stdout, stderr: stderr}
	if opts.NoCache {
		if opts.Verbose {
			fmt.Fprintln(stdout, "Cache: disabled")
		}
		return a
	}
	cache, err := javacache.OpenFor(Version, opts.Parser.Name(), opts.Parser.CacheSchema(), opts.Parser.ParseSource)
	if err != nil {
		fmt.Fprintf(stderr, "Warning: cache disabled: %v\n", err)
	} else {
		a.cache = cache
	}
	return a
}

func (a *sourceAnalysis) parseFile(path string) sourceFileResult {
	if a.verbose {
		fmt.Fprintf(a.stdout, "Parsing: %s\n", path)
	}
	var parsed sourceFileResult
	if a.capture {
		parsed.Content, parsed.Err = os.ReadFile(path)
		if parsed.Err != nil {
			return parsed
		}
		parsed.Captured = true
	}
	if a.cache == nil {
		if a.capture {
			parsed.Unit, parsed.Err = a.parser.ParseSource(path, parsed.Content)
		} else {
			parsed.Unit, parsed.Err = a.parser.ParseFile(path)
		}
	} else {
		var result javacache.Result
		if a.capture {
			result, parsed.Err = a.cache.ParseSource(path, parsed.Content)
		} else {
			result, parsed.Err = a.cache.ParseFile(path)
		}
		parsed.Unit = result.Unit
		if result.Hit {
			a.hits++
		} else {
			a.misses++
		}
		if result.CacheError != nil {
			fmt.Fprintf(a.stderr, "Warning: cache entry was refreshed for %s: %v\n", path, result.CacheError)
		}
	}
	if parsed.Err == nil {
		a.parser.BindContext(parsed.Unit)
	}
	return parsed
}

func (a *sourceAnalysis) reportCache() {
	if a.verbose && a.cache != nil {
		fmt.Fprintf(a.stdout, "Cache hits: %d, misses: %d\n", a.hits, a.misses)
	}
}
