package cli

import (
	"bytes"
	"io"
	"path/filepath"

	"github.com/Mino829/umlgen/internal/config"
	"github.com/Mino829/umlgen/internal/explain"
	"github.com/Mino829/umlgen/internal/gitdiff"
	"github.com/Mino829/umlgen/internal/gitsnapshot"
	"github.com/Mino829/umlgen/internal/language"
	"github.com/Mino829/umlgen/internal/language/langspec"
	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/textsafe"
)

type classSourceResult struct {
	types, knownTypes              []model.Type
	warnings, changedParseFailures int
	// files counts the current sources read, removed the deleted base sources.
	files, removed int
}

// collectClassSources parses the current sources, which are the working-tree
// files or, with snapshots, the pinned head commit, and then the sources the
// comparison deleted, read from its base commit.
func collectClassSources(targets, files []string, snapshots *gitsnapshot.Pair, revision string, o classOptions, cfg config.Config, sourceParser language.Parser, diffSelection *gitdiff.Result, explanation *explain.Report, stdout, stderr io.Writer) (classSourceResult, error) {
	if snapshots != nil {
		targets = nil // pinned sources bind to their commits, never the working tree
	}
	analysis := newSourceAnalysis(sourceAnalysisOptions{
		Parser: sourceParser, Targets: targets, NoCache: o.noCache,
		CaptureSource: o.explain, Verbose: o.verbose,
	}, stdout, stderr)
	var result classSourceResult
	var liveNames map[string]bool
	if diffSelection != nil {
		liveNames = make(map[string]bool)
	}
	takeLive := func(unit *model.SourceUnit) {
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
					textsafe.Fprintf(stdout, "Detected %s: %s\n", t.Kind, t.QualifiedName())
				}
			}
		}
	}
	// accept records the evidence or parse failure of one source and returns
	// its unit, or nil when it failed to parse.
	accept := func(path, label, origin string, changed bool, parsed sourceFileResult) *model.SourceUnit {
		if o.explain && parsed.Captured {
			explanation.Sources[path] = explain.Source{Content: parsed.Content, Origin: origin}
		}
		if parsed.Err == nil {
			return parsed.Unit
		}
		result.warnings++
		if changed {
			result.changedParseFailures++
		}
		textsafe.Fprintf(stderr, "Warning: failed to parse %s: %v\n", label, parsed.Err)
		if o.explain {
			explanation.Failures = append(explanation.Failures, explain.Failure{
				Source: path, Message: parsed.Err.Error(), Origin: origin,
			})
		}
		return nil
	}
	// Link file-scoped names, compilation-wide imports and re-exports before
	// copying types. C# links the live and deleted units against separate views.
	link := sourceParser.Spec().Linked()
	var live []*model.SourceUnit
	keep := func(unit *model.SourceUnit) {
		if link {
			live = append(live, unit)
		} else {
			takeLive(unit)
		}
	}
	if snapshots != nil {
		origin := "Git head " + snapshots.After.Revision
		for _, file := range snapshots.After.Files {
			if !sourceParser.MatchesPath(file.Path) {
				continue
			}
			result.files++
			parsed := analysis.parseSnapshotSource(file.Path, file.Content)
			parsed.Content, parsed.Captured = file.Content, o.explain
			_, changedFile := diffSelection.ChangeFor(file.Path)
			if unit := accept(file.Path, file.Path+" ("+origin+")", origin, changedFile, parsed); unit != nil {
				analysis.bindSnapshot(unit, snapshots.After)
				keep(unit)
			}
		}
	}
	for _, file := range files {
		if o.ctx != nil && o.ctx.Err() != nil {
			return result, o.ctx.Err()
		}
		result.files++
		changedFile := false
		if diffSelection != nil {
			_, changedFile = diffSelection.ChangeFor(file)
		}
		if unit := accept(file, file, "working tree", changedFile, analysis.parseFile(file)); unit != nil {
			keep(unit)
		}
	}
	var deletedUnits, baseGlobals []*model.SourceUnit
	csharp := sourceParser.Spec() == langspec.CSharp
	if diffSelection != nil && len(diffSelection.Deleted) != 0 {
		var baseSnapshot *gitsnapshot.Snapshot
		if snapshots != nil {
			baseSnapshot = &snapshots.Before
		} else if csharp {
			pair, err := gitsnapshot.LoadFromRepositoryRoot(revision+".."+revision, nil, cfg.Exclude)
			if err != nil {
				return result, err
			}
			baseSnapshot = &pair.Before
		}
		var base map[string][]byte
		if baseSnapshot != nil {
			base = make(map[string][]byte, len(diffSelection.Deleted))
			for _, deleted := range diffSelection.Deleted {
				base[filepath.Join(diffSelection.Root, filepath.FromSlash(deleted))] = nil
			}
			for _, file := range baseSnapshot.Files {
				if _, deleted := base[file.Path]; deleted {
					base[file.Path] = file.Content
				} else if csharp && sourceParser.MatchesPath(file.Path) && bytes.Contains(file.Content, []byte("global")) {
					parsed := analysis.parseSnapshotSource(file.Path, file.Content)
					if parsed.Err == nil && parsed.Unit != nil {
						baseSnapshot.BindContext(parsed.Unit)
						baseGlobals = append(baseGlobals, parsed.Unit)
					}
				}
			}
		}
		for _, deleted := range diffSelection.Deleted {
			path := filepath.Join(diffSelection.Root, filepath.FromSlash(deleted))
			origin, label := "Git base", "deleted file "+path
			var content []byte
			if baseSnapshot != nil {
				origin = "Git base " + baseSnapshot.Revision
				label = path + " (" + origin + ")"
			}
			if pinned, ok := base[path]; ok && pinned != nil {
				content = pinned
			} else {
				var err error
				if content, err = diffSelection.ReadDeleted(deleted); err != nil {
					return result, err
				}
			}
			result.removed++
			parsed := analysis.parseSnapshotSource(path, content)
			parsed.Content, parsed.Captured = content, o.explain
			unit := accept(path, label, origin, true, parsed)
			if unit == nil {
				continue
			}
			if baseSnapshot != nil {
				analysis.bindSnapshot(unit, *baseSnapshot)
			} else {
				analysis.parser.BindContext(unit, diffSelection.Root)
			}
			deletedUnits = append(deletedUnits, unit)
		}
	}
	analysis.reportCache()
	if link {
		if csharp {
			sourceParser.Link(live)
			if len(deletedUnits) > 0 {
				sourceParser.Link(append(baseGlobals, deletedUnits...))
			}
		} else {
			sourceParser.Link(append(live, deletedUnits...))
		}
		for _, unit := range live {
			takeLive(unit)
		}
	}
	if diffSelection == nil {
		return result, nil
	}
	// A base declaration whose name still exists moved between files (or is one
	// part of a split Go type): the current type changed and the copy is stale.
	liveCount := len(result.types)
	moved := map[string]bool{}
	for _, unit := range deletedUnits {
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
