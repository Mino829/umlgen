package gitdiff

import (
	"bytes"
	"fmt"
	"maps"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Mino829/umlgen/internal/fsidentity"
	"github.com/Mino829/umlgen/internal/language"
	"github.com/Mino829/umlgen/internal/language/langspec"
	"github.com/Mino829/umlgen/internal/model"
)

type Result struct {
	Root    string
	Current map[string]model.ChangeKind
	// RenamedFrom maps current paths to their original, unmodified Git paths.
	RenamedFrom map[string]string
	// Deleted holds repository-relative Git paths; their blobs are loaded on demand.
	Deleted []string
	base    string
	// foldCase mirrors core.ignorecase: working-tree spellings may then differ
	// in case from Git's paths. folded maps lower-cased Current paths to their
	// Git spelling, or to "" when several differ only in case.
	foldCase bool
	folded   map[string]string
}

func Analyze(workingDir, rangeSpec string) (Result, error) {
	rootOutput, err := runGit(workingDir, "rev-parse", "--show-toplevel")
	if err != nil {
		return Result{}, fmt.Errorf("not inside a Git repository: %w", err)
	}
	root := string(bytes.TrimSuffix(rootOutput, []byte{'\n'}))
	// Match the class parsers, including their case-insensitive exclusions
	// such as Go tests.
	var sourcePatterns []string
	for _, spec := range langspec.All() {
		for _, extension := range spec.Extensions {
			sourcePatterns = append(sourcePatterns, ":(icase)*"+extension)
		}
		for _, suffix := range spec.ExcludedSuffixes {
			sourcePatterns = append(sourcePatterns, ":(exclude,icase)*"+suffix)
		}
	}
	statusOutput, err := runGit(root, append([]string{"diff", "--name-status", "-z", "--find-renames", rangeSpec, "--"}, sourcePatterns...)...)
	if err != nil {
		return Result{}, fmt.Errorf("failed to inspect Git diff %q: %w", rangeSpec, err)
	}
	base, err := baseRevision(root, rangeSpec)
	if err != nil {
		return Result{}, err
	}

	result := Result{Root: root, Current: map[string]model.ChangeKind{}, base: base}
	for len(statusOutput) != 0 {
		status, rest, statusOK := bytes.Cut(statusOutput, []byte{0})
		path, rest, pathOK := bytes.Cut(rest, []byte{0})
		if !statusOK || !pathOK || len(status) == 0 || len(path) == 0 {
			return Result{}, fmt.Errorf("invalid Git diff status for %q", rangeSpec)
		}
		statusOutput = rest
		switch status[0] {
		case 'A':
			result.Current[relative(string(path))] = model.Added
		case 'M', 'T':
			result.Current[relative(string(path))] = model.Modified
		case 'R', 'C':
			destination, rest, ok := bytes.Cut(statusOutput, []byte{0})
			if !ok || len(destination) == 0 {
				return Result{}, fmt.Errorf("missing Git diff destination for %q", rangeSpec)
			}
			statusOutput = rest
			to := relative(string(destination))
			result.Current[to] = model.Modified
			if status[0] == 'R' {
				if result.RenamedFrom == nil {
					result.RenamedFrom = make(map[string]string)
				}
				result.RenamedFrom[to] = string(path)
			}
		case 'D':
			result.Deleted = append(result.Deleted, string(path))
		}
	}
	untracked, err := runGit(root, append([]string{"ls-files", "-z", "--others", "--exclude-standard", "--"}, sourcePatterns...)...)
	if err != nil {
		return Result{}, fmt.Errorf("failed to inspect untracked source files: %w", err)
	}
	for path := range bytes.SplitSeq(untracked, []byte{0}) {
		if len(path) != 0 {
			result.Current[relative(string(path))] = model.Added
		}
	}
	if len(result.Current) == 0 && len(result.Deleted) == 0 {
		return Result{}, fmt.Errorf("no changed %s files found in Git diff: %s", language.Enumerate(language.DisplayNames(), "or"), rangeSpec)
	}
	ignoreCase, err := runGit(root, "config", "--type=bool", "--default=false", "core.ignorecase")
	if err != nil {
		return Result{}, fmt.Errorf("read Git core.ignorecase: %w", err)
	}
	if result.foldCase = strings.TrimSpace(string(ignoreCase)) == "true"; result.foldCase {
		result.folded = make(map[string]string, len(result.Current))
		for path := range result.Current {
			key := strings.ToLower(path)
			if _, seen := result.folded[key]; seen {
				path = ""
			}
			result.folded[key] = path
		}
	}
	return result, nil
}

func (r Result) ChangeFor(path string) (model.ChangeKind, bool) {
	if change, ok := r.changeFor(r.Root, path); ok {
		return change, true
	}

	root, rootErr := filepath.EvalSymlinks(r.Root)
	source, sourceErr := filepath.EvalSymlinks(path)
	if rootErr != nil || sourceErr != nil {
		return "", false
	}
	return r.changeFor(root, source)
}

func (r Result) changeFor(root, path string) (model.ChangeKind, bool) {
	rel, ok := fsidentity.Within(root, path, r.foldCase)
	if !ok {
		return "", false
	}
	name := relative(rel)
	if change, ok := r.Current[name]; ok || !r.foldCase {
		return change, ok
	}
	if name = r.folded[strings.ToLower(name)]; name == "" {
		return "", false
	}
	return r.Current[name], true
}

// Spelling returns path, an absolute working-tree path below root (Root
// resolved), spelled as Git spells the changed paths at or below it. Under
// core.ignorecase an exact spelling wins and several case variants are an error.
func (r Result) Spelling(root, path string) (string, error) {
	rel, ok := fsidentity.Within(root, path, r.foldCase)
	if !ok || !r.foldCase {
		return path, nil
	}
	if rel == "." {
		return root, nil
	}
	target := filepath.ToSlash(rel)
	depth := strings.Count(target, "/") + 1
	variants := map[string]bool{}
	add := func(name string) {
		parts := strings.SplitN(name, "/", depth+1)
		if len(parts) < depth {
			return
		}
		if prefix := strings.Join(parts[:depth], "/"); strings.EqualFold(prefix, target) {
			variants[prefix] = true
		}
	}
	for name := range r.Current {
		add(name)
	}
	for _, name := range r.Deleted {
		add(name)
	}
	for _, name := range r.RenamedFrom {
		add(name)
	}
	switch matches := slices.Sorted(maps.Keys(variants)); {
	case len(matches) == 1:
		target = matches[0]
	case len(matches) > 1 && !variants[target]:
		return "", fmt.Errorf("target %s matches Git paths differing only in case: %s", path, strings.Join(matches, ", "))
	}
	return filepath.Join(root, filepath.FromSlash(target)), nil
}

func baseRevision(root, rangeSpec string) (string, error) {
	if before, after, ok := strings.Cut(rangeSpec, "..."); ok {
		if before == "" {
			before = "HEAD"
		}
		if after == "" {
			after = "HEAD"
		}
		output, err := runGit(root, "merge-base", before, after)
		if err != nil {
			return "", fmt.Errorf("failed to find merge base for %q: %w", rangeSpec, err)
		}
		return strings.TrimSpace(string(output)), nil
	}
	if before, _, ok := strings.Cut(rangeSpec, ".."); ok {
		if before == "" {
			return "HEAD", nil
		}
		return before, nil
	}
	return rangeSpec, nil
}

func relative(path string) string {
	return filepath.ToSlash(filepath.Clean(filepath.FromSlash(path)))
}

// ReadDeleted loads a deleted or renamed-away source from the base revision.
func (r Result) ReadDeleted(path string) ([]byte, error) {
	content, err := runGit(r.Root, "show", r.base+":"+path)
	if err != nil {
		return nil, fmt.Errorf("failed to load deleted source file %q: %w", path, err)
	}
	return content, nil
}

func runGit(dir string, args ...string) ([]byte, error) {
	command := exec.Command("git", args...)
	command.Dir = dir
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		message := strings.TrimSpace(stderr.String())
		if message != "" {
			return nil, fmt.Errorf("%s", message)
		}
		return nil, err
	}
	return stdout.Bytes(), nil
}
