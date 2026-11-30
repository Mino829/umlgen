package cli

import (
	"fmt"
	"io"
	"path/filepath"

	"github.com/Mino829/umlgen/internal/config"
	"github.com/Mino829/umlgen/internal/explain"
	"github.com/Mino829/umlgen/internal/gitdiff"
	"github.com/Mino829/umlgen/internal/language"
	"github.com/Mino829/umlgen/internal/model"
)

type classSourceResult struct {
	types, knownTypes              []model.Type
	warnings, changedParseFailures int
}

func collectClassSources(files []string, o classOptions, cfg config.Config, sourceParser language.Parser, diffSelection *gitdiff.Result, explanation *explain.Report, stdout, stderr io.Writer) (classSourceResult, error) {
	analysis := newSourceAnalysis(sourceAnalysisOptions{
		Config: cfg, Parser: sourceParser, NoCache: o.noCache,
		CaptureSource: o.explain, Verbose: o.verbose,
	}, stdout, stderr)
	var result classSourceResult
	var liveNames map[string]bool
	if diffSelection != nil {
		liveNames = make(map[string]bool)
	}
	for _, file := range files {
		if o.ctx != nil && o.ctx.Err() != nil {
			return result, o.ctx.Err()
		}
		changedFile := false
		if diffSelection != nil {
			_, changedFile = diffSelection.ChangeFor(file)
		}
		parsed := analysis.parseFile(file)
		unit, parseErr := parsed.Unit, parsed.Err
		if o.explain && parsed.Captured {
			explanation.Sources[file] = explain.Source{Content: parsed.Content, Origin: "working tree"}
		}
		if parseErr != nil {
			result.warnings++
			if changedFile {
				result.changedParseFailures++
			}
			fmt.Fprintf(stderr, "Warning: failed to parse %s: %v\n", file, parseErr)
			if o.explain {
				explanation.Failures = append(explanation.Failures, explain.Failure{
					Source: file, Message: parseErr.Error(), Origin: "working tree",
				})
			}
			continue
		}
		found := unit.Types
		if o.explain {
			result.knownTypes = append(result.knownTypes, found...)
		}
		for _, t := range found {
			if liveNames != nil {
				liveNames[t.QualifiedName()] = true
			}
			if includePackage(t.Package, o.include) && !excludePackage(t.Package, cfg.Exclude) {
				if diffSelection != nil {
					if change, ok := diffSelection.ChangeFor(t.Source); ok {
						t.Change = change
					}
				}
				result.types = append(result.types, t)
				if o.verbose {
					fmt.Fprintf(stdout, "Detected %s: %s\n", t.Kind, t.QualifiedName())
				}
			}
		}
	}
	analysis.reportCache()
	if diffSelection == nil {
		return result, nil
	}
	// A base declaration whose name still exists moved between files (or is one
	// part of a split Go type): the current type changed and the copy is stale.
	liveCount := len(result.types)
	moved := map[string]bool{}
	for _, deleted := range diffSelection.Deleted {
		content, err := diffSelection.ReadDeleted(deleted)
		if err != nil {
			return result, err
		}
		path := filepath.Join(diffSelection.Root, filepath.FromSlash(deleted))
		if o.explain {
			explanation.Scope.Files++
			explanation.Sources[path] = explain.Source{Content: content, Origin: "Git base"}
		}
		unit, parseErr := sourceParser.ParseSource(path, content)
		if parseErr != nil {
			result.warnings++
			result.changedParseFailures++
			fmt.Fprintf(stderr, "Warning: failed to parse deleted file %s: %v\n", path, parseErr)
			if o.explain {
				explanation.Failures = append(explanation.Failures, explain.Failure{
					Source: path, Message: parseErr.Error(), Origin: "Git base",
				})
			}
			continue
		}
		sourceParser.BindContext(unit)
		for _, t := range unit.Types {
			name := t.QualifiedName()
			if liveNames[name] {
				moved[name] = true
				continue
			}
			if o.explain {
				result.knownTypes = append(result.knownTypes, t)
			}
			if includePackage(t.Package, o.include) && !excludePackage(t.Package, cfg.Exclude) {
				t.Change = model.Deleted
				result.types = append(result.types, t)
			}
		}
	}
	if len(moved) != 0 {
		for i := range result.types[:liveCount] {
			if moved[result.types[i].QualifiedName()] {
				result.types[i].Change = model.Modified
			}
		}
	}
	return result, nil
}
