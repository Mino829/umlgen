package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Mino829/umlgen/internal/fsidentity"
	"github.com/Mino829/umlgen/internal/gitdiff"
	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/scanner"
)

type classDiffTarget struct {
	path, physical string
	file, missing  bool
	deleted        bool
	scope          scanner.Scope
}

// Match Git paths against the physical target, but apply traversal exclusions
// to the spelling the live scanner would have seen from that target.
func (t classDiffTarget) relative(path string) (string, bool) {
	rel, err := filepath.Rel(t.physical, path)
	return rel, err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && (!t.file || rel == ".")
}

func (t classDiffTarget) includes(relative string) bool {
	if relative == "." {
		return true // Explicit source targets bypass traversal exclusions.
	}
	if t.scope.ExcludedPath(relative) {
		return false
	}
	for dir := filepath.Dir(relative); dir != "."; dir = filepath.Dir(dir) {
		if t.scope.ExcludedDirectory(dir) {
			return false
		}
	}
	return true
}

func scopeClassDiff(selection *gitdiff.Result, targets, excludes []string) (live, changed, deleted []string, err error) {
	root, err := fsidentity.Resolve(selection.Root)
	if err != nil {
		return nil, nil, nil, err
	}
	scopes := make([]classDiffTarget, 0, len(targets))
	for _, path := range targets {
		info, statErr := os.Stat(path)
		missing := os.IsNotExist(statErr)
		if statErr != nil && !missing {
			return nil, nil, nil, statErr
		}
		physical, err := fsidentity.Resolve(path)
		if err != nil {
			return nil, nil, nil, err
		}
		// Match Git paths with Git's spelling of the target, not the invocation's.
		if physical, err = selection.Spelling(root, physical); err != nil {
			return nil, nil, nil, err
		}
		scopes = append(scopes, classDiffTarget{path: path, physical: physical, file: !missing && !info.IsDir(), missing: missing, scope: scanner.NewScope(path, excludes)})
		if !missing {
			live = append(live, path)
		}
	}
	// A base path also establishes that a now-missing explicit target existed.
	includesBase := func(path string) bool {
		included := false
		for i := range scopes {
			target := &scopes[i]
			if rel, ok := target.relative(path); ok {
				target.deleted = true
				included = included || target.includes(rel)
			}
		}
		return included
	}
	for _, name := range selection.Deleted {
		path := filepath.Join(root, filepath.FromSlash(name))
		if includesBase(path) {
			deleted = append(deleted, name)
			changed = append(changed, path)
		}
	}
	deletionCount := len(deleted)
	for name := range selection.Current {
		path := filepath.Join(root, filepath.FromSlash(name))
		included := false
		for _, target := range scopes {
			if rel, ok := target.relative(path); !target.missing && ok && target.includes(rel) {
				included = true
				changed = append(changed, path)
				break
			}
		}
		// Compare a rename like a deletion plus an addition: base declarations
		// still present become modified, vanished names deleted, new names added.
		if from, ok := selection.RenamedFrom[name]; ok {
			basePath := filepath.Join(root, filepath.FromSlash(from))
			if includesBase(basePath) {
				deleted = append(deleted, from)
				changed = append(changed, basePath)
			}
			if included {
				selection.Current[name] = model.Added
			}
		}
	}
	if len(deleted) != deletionCount {
		slices.Sort(deleted)
	}
	for _, target := range scopes {
		if target.missing && !target.deleted {
			return nil, nil, nil, fmt.Errorf("target does not exist: %s", target.path)
		}
	}
	return live, changed, deleted, nil
}
