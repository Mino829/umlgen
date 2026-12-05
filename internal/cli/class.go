package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/Mino829/umlgen/internal/explain"
	"github.com/Mino829/umlgen/internal/focus"
	"github.com/Mino829/umlgen/internal/gitdiff"
	"github.com/Mino829/umlgen/internal/gitsnapshot"
	"github.com/Mino829/umlgen/internal/language"
	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/plantuml"
	"github.com/Mino829/umlgen/internal/relations"
	"github.com/Mino829/umlgen/internal/textsafe"
)

func runClass(args []string, inherited commonOptions, stdout, stderr io.Writer) (int, error) {
	return runClassMode(args, inherited, stdout, stderr, "")
}

// runClassMode generates a class diagram or, given a revision, a class diff.
func runClassMode(
	args []string,
	inherited commonOptions,
	stdout, stderr io.Writer,
	revision string,
) (int, error) {
	diff := revision != ""
	o, positional, direction, err := parseClassRequest(args, inherited, diff)
	if errors.Is(err, flag.ErrHelp) {
		printClassHelp(stdout)
		return exitOK, nil
	}
	if err != nil {
		return exitArgs, err
	}
	settings, err := loadClassConfiguration(o, len(positional) > 0, diff)
	if err != nil {
		return exitArgs, err
	}
	cfg, opts := settings.cfg, settings.opts
	targets := cfg.Source
	if len(positional) == 1 {
		targets = positional
	}
	var diffSelection *gitdiff.Result
	var snapshots *gitsnapshot.Pair
	if diff {
		if diffSelection, snapshots, err = analyzeClassDiff(revision, targets, cfg.Exclude); err != nil {
			return exitError, err
		}
	}
	if len(targets) == 0 {
		if diff {
			targets = []string{diffSelection.Root}
		} else {
			targets = []string{"."}
		}
	}
	if o.watchTargets != nil {
		targets = o.watchTargets
	}
	liveTargets := targets
	var changedPaths []string
	var sourceParser language.Parser
	if snapshots != nil {
		liveTargets = nil
		changedPaths, diffSelection.Deleted = scopeSnapshotClassDiff(diffSelection, snapshots)
		// Detect the language from the pinned sources only, never from the
		// working tree or its project markers.
		if len(changedPaths) != 0 {
			sourceParser, err = language.Select(cfg.Language, nil, nil, changedPaths)
		} else {
			sourceParser, err = snapshotLanguage(cfg.Language, *snapshots, "class diff")
		}
	} else {
		if diff {
			liveTargets, changedPaths, diffSelection.Deleted, err = scopeClassDiff(diffSelection, targets, cfg.Exclude)
			if err != nil {
				return exitError, err
			}
		}
		sourceParser, err = language.Select(cfg.Language, liveTargets, cfg.Exclude, changedPaths)
	}
	if err != nil {
		return exitArgs, err
	}
	if diff {
		diffSelection.Deleted = matchingFiles(diffSelection.Deleted, sourceParser.MatchesPath)
	}
	if o.verbose {
		if settings.loadedPath != "" {
			textsafe.Fprintf(stdout, "Config file: %s\n", settings.loadedPath)
		}
		for _, target := range targets {
			textsafe.Fprintf(stdout, "Target: %s\n", target)
		}
		textsafe.Fprintf(stdout, "Language: %s\n", sourceParser.DisplayName())
		if snapshots != nil {
			textsafe.Fprintf(stdout, "Before commit: %s\nAfter commit: %s\n", snapshots.Before.Revision, snapshots.After.Revision)
		}
		textsafe.Fprintf(stdout, "Scanning %s files...\n", sourceParser.DisplayName())
	}
	var explanation explain.Report
	if o.explain {
		explanation.Scope = explain.Scope{
			Targets: targets, Excludes: cfg.Exclude, Include: o.include,
			Language: sourceParser.DisplayName(),
		}
		explanation.Sources = make(map[string]explain.Source)
	}
	var files []string
	if snapshots == nil {
		files, err = scanSourceFiles(liveTargets, cfg.Exclude, sourceParser)
		if err != nil {
			if o.explain {
				explanation.Failures = append(explanation.Failures, explain.Failure{
					Source: strings.Join(targets, ", "), Message: err.Error(), Origin: "working tree",
				})
				writeExplanation(stdout, explanation, relations.Analysis{}, opts)
			}
			return exitError, err
		}
		if o.verbose {
			for _, file := range files {
				textsafe.Fprintf(stdout, "Found: %s\n", file)
			}
		}
	}

	sources, err := collectClassSources(targets, files, snapshots, revision, o, cfg, sourceParser, diffSelection, &explanation, stdout, stderr)
	if err != nil {
		return exitError, err
	}
	explanation.Scope.Files = sources.files + sources.removed
	if explanation.Scope.Files == 0 {
		if o.explain {
			writeExplanation(stdout, explanation, relations.Analysis{}, opts)
		}
		return exitError, fmt.Errorf("no %s files found in: %s", sourceParser.DisplayName(), strings.Join(targets, ", "))
	}
	types, knownTypes := sources.types, sources.knownTypes
	warnings, changedParseFailures := sources.warnings, sources.changedParseFailures
	if !diff && len(types) == 0 && warnings == sources.files {
		if o.explain {
			writeExplanation(stdout, explanation, relations.Analysis{}, opts)
		}
		return exitParse, fmt.Errorf("failed to parse all %s files", sourceParser.DisplayName())
	}
	if o.strictParse && warnings > 0 {
		if o.explain {
			analysis := relations.Analysis{}
			if opts.ShowRelations {
				analysis = relations.Analyze(relations.Input{Types: types, Known: knownTypes}, true)
			}
			writeExplanation(stdout, explanation, analysis, opts)
		}
		return exitParse, fmt.Errorf("watch preserves the previous diagram because %d source file(s) failed to parse", warnings)
	}
	types = sourceParser.Finalize(types, o.explain)
	var noChanges bool
	var analysis relations.Analysis
	if diffSelection != nil {
		var changed []string
		for i := range types {
			if types[i].Change != model.Unchanged {
				changed = append(changed, types[i].QualifiedName())
				continue
			}
			if change, ok := diffSelection.ChangeFor(types[i].Source); ok {
				types[i].Change = change
				changed = append(changed, types[i].QualifiedName())
			}
		}
		if len(changed) == 0 {
			if changedParseFailures > 0 {
				if o.explain {
					writeExplanation(stdout, explanation, relations.Analysis{}, opts)
				}
				return exitParse, fmt.Errorf("failed to parse changed %s files; no changed types could be generated", sourceParser.DisplayName())
			}
			noChanges = true
		} else {
			analysis = relations.Analyze(relations.Input{Types: types, Known: knownTypes}, o.explain && opts.ShowRelations)
			analysis, err = focus.ApplyMany(analysis, changed, o.depth, direction)
			if err != nil {
				return exitArgs, err
			}
			types = analysis.Project.Types
			if o.verbose {
				textsafe.Fprintf(stdout, "Focused on %d changed types with depth %d (%d types)\n", len(changed), o.depth, len(types))
			}
		}
	} else if o.focus != "" {
		analysis = relations.Analyze(relations.Input{Types: types, Known: knownTypes}, o.explain && opts.ShowRelations)
		analysis, err = focus.Apply(analysis, o.focus, o.depth, direction)
		if err != nil {
			return exitArgs, err
		}
		types = analysis.Project.Types
		if o.verbose {
			textsafe.Fprintf(stdout, "Focused on %s with depth %d (%d types)\n", o.focus, o.depth, len(types))
		}
	} else if opts.ShowRelations {
		analysis = relations.Analyze(relations.Input{Types: types, Known: knownTypes}, o.explain)
	} else {
		analysis.Project.Types = types
	}
	pumlPath := diagramOutputPath(cfg.Output.File)
	var content string
	if noChanges {
		content = plantuml.Placeholder(o.title, opts)
	} else {
		content = plantuml.Generate(analysis, opts)
	}
	if err := writeDiagram(pumlPath, content); err != nil {
		return exitOutput, err
	}
	classes, interfaces := countKinds(types)
	if !o.quiet {
		textsafe.Fprintf(stdout, "Found %d %s files\n", sources.files, sourceParser.DisplayName())
		textsafe.Fprintf(stdout, "Detected %d classes and %d interfaces\n", classes, interfaces)
		if noChanges {
			fmt.Fprintln(stdout, "No displayable changed types; generated placeholder diagram")
		}
		textsafe.Fprintf(stdout, "Generated %s\n", pumlPath)
		if warnings > 0 {
			textsafe.Fprintf(stdout, "%d warning(s)\n", warnings)
		}
	}
	if o.explain {
		writeExplanation(stdout, explanation, analysis, opts)
	}
	return renderDiagram(cfg.Output.Format, pumlPath, settings.render, o.quiet, stdout, stderr)
}

// analyzeClassDiff compares a single revision with the working tree, and a
// range A..B or A...B between its pinned commits, ignoring the checkout, index
// and untracked files. Git revision names cannot contain "..".
func analyzeClassDiff(revision string, targets, excludes []string) (*gitdiff.Result, *gitsnapshot.Pair, error) {
	if !strings.Contains(revision, "..") {
		cwd, err := os.Getwd()
		if err != nil {
			return nil, nil, err
		}
		selection, err := gitdiff.Analyze(cwd, revision)
		if err != nil {
			return nil, nil, err
		}
		return &selection, nil, nil
	}
	pair, err := gitsnapshot.LoadFromRepositoryRoot(revision, targets, excludes)
	if err != nil {
		return nil, nil, err
	}
	selection, err := gitdiff.AnalyzeCommits(pair.Root, revision, pair.Before.Revision, pair.After.Revision)
	if err != nil {
		return nil, nil, err
	}
	return &selection, &pair, nil
}
