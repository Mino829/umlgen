package scanner

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Mino829/umlgen/internal/language/langspec"
)

// Tool and dependency directories are skipped at any depth. Build output names
// are skipped only directly under a target root, where Maven, Gradle, and
// IntelliJ write them, so nested source packages such as adapter/out remain.
var (
	toolDirectories  = map[string]bool{".git": true, ".idea": true, ".vscode": true, "node_modules": true, "vendor": true}
	buildDirectories = map[string]bool{"build": true, "out": true, "target": true}
)

func JavaFiles(targets, excludes []string) ([]string, error) {
	return SourceFiles(targets, excludes, ".java")
}

func SourceFiles(targets, excludes []string, extensions ...string) ([]string, error) {
	return SourceFilesContext(context.Background(), 0, targets, excludes, extensions...)
}

// ErrTooManyFiles reports a selection above the limit of SourceFilesContext.
var ErrTooManyFiles = errors.New("too many source files")

// SourceFilesContext is SourceFiles with a walk that stops when ctx ends and,
// for a positive limit, as soon as more than limit files are selected; no
// further path is kept then.
func SourceFilesContext(ctx context.Context, limit int, targets, excludes []string, extensions ...string) ([]string, error) {
	var files []string
	seen := map[string]bool{}
	err := WalkSourceFiles(ctx, targets, excludes, func(abs string) error {
		if seen[abs] {
			return nil
		}
		if limit > 0 && len(files) == limit {
			return fmt.Errorf("%w: more than %d", ErrTooManyFiles, limit)
		}
		files, seen[abs] = append(files, abs), true
		return nil
	}, extensions...)
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	return files, nil
}

// WalkSourceFiles calls visit with the absolute path of each source file that
// SourceFiles selects, in walk order and once per target that selects it. The
// walk stops with ctx's error when ctx ends, or with visit's error.
func WalkSourceFiles(ctx context.Context, targets, excludes []string, visit func(string) error, extensions ...string) error {
	supported := make(map[string]bool, len(extensions))
	for _, extension := range extensions {
		supported[strings.ToLower(extension)] = true
	}
	languageTools := sharedToolDirectories(extensions)
	for _, target := range targets {
		if err := ctx.Err(); err != nil {
			return err
		}
		info, err := os.Stat(target)
		if err != nil {
			if os.IsNotExist(err) {
				return fmt.Errorf("target does not exist: %s", target)
			}
			return err
		}
		if !info.IsDir() {
			if supported[strings.ToLower(filepath.Ext(target))] {
				abs, err := filepath.Abs(target)
				if err != nil {
					return fmt.Errorf("resolve source path %q: %w", target, err)
				}
				if err := visit(abs); err != nil {
					return err
				}
				continue
			}
			return fmt.Errorf("target is not a supported source file or directory: %s", target)
		}
		scope := NewScope(target, excludes)
		err = WalkDir(target, func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if path == target {
				return nil
			}
			if !entry.IsDir() && !supported[strings.ToLower(filepath.Ext(entry.Name()))] {
				return nil
			}
			relative, err := filepath.Rel(target, path)
			if err != nil {
				return err
			}
			if entry.IsDir() {
				if languageTools[entry.Name()] || scope.ExcludedDirectory(relative) {
					return filepath.SkipDir
				}
				return nil
			}
			if !scope.ExcludedPath(relative) {
				abs, err := filepath.Abs(path)
				if err != nil {
					return fmt.Errorf("resolve source path %q: %w", path, err)
				}
				return visit(abs)
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// sharedToolDirectories returns the language tool directories that hold no
// input of any requested extension, so the walk need not descend into them.
func sharedToolDirectories(extensions []string) map[string]bool {
	var shared map[string]bool
	for _, extension := range extensions {
		spec := langspec.ForExtension("file" + extension)
		if spec == nil {
			return nil
		}
		names := make(map[string]bool, len(spec.ToolDirectories))
		for _, name := range spec.ToolDirectories {
			if shared == nil || shared[name] {
				names[name] = true
			}
		}
		shared = names
	}
	return shared
}

// WalkDir walks the directory target like filepath.WalkDir, but follows target
// itself when it is a symbolic link, which filepath.WalkDir never descends.
// Callbacks see paths spelled below target, so relative paths, Scope
// exclusions, and generated output keep the selected target's spelling.
// Links below target remain unfollowed.
func WalkDir(target string, fn fs.WalkDirFunc) error {
	info, err := os.Lstat(target)
	if err != nil || info.Mode()&fs.ModeSymlink == 0 {
		return filepath.WalkDir(target, fn)
	}
	root, err := filepath.EvalSymlinks(target)
	if err != nil {
		return fn(target, nil, err)
	}
	return filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if path == root {
			return fn(target, entry, walkErr)
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		return fn(filepath.Join(target, relative), entry, walkErr)
	})
}

// Scope applies exclusions below one selected target root; immutable Git
// scanning shares it. Callers preserve the explicit-target override.
type Scope struct {
	root     string // absolute slash spelling; "" when unresolved
	base     string // target root relative to the working directory; "" at or outside it
	inSource bool   // the target root lies inside a src directory
	relative []string
	absolute []string
}

// NewScope normalises exclusion patterns for the target root as spelled.
func NewScope(root string, excludes []string) Scope {
	var scope Scope
	if abs, err := filepath.Abs(root); err == nil {
		scope.root = filepath.ToSlash(abs)
		// Decide src ancestry below the repository, else the working directory,
		// so checkouts stored under a directory named src keep their defaults.
		ancestry := abs
		if cwd, err := os.Getwd(); err == nil {
			if rel, ok := below(cwd, abs); ok {
				ancestry = rel
				if rel != "." {
					scope.base = filepath.ToSlash(rel)
				}
			}
		}
		if repository, ok := GitRoot(abs); ok {
			ancestry, _ = below(repository, abs)
		}
		scope.SourceAncestry(ancestry)
	}
	for _, ex := range excludes {
		ex = strings.TrimSpace(ex)
		if ex == "" {
			continue
		}
		if filepath.IsAbs(ex) {
			scope.absolute = append(scope.absolute, strings.TrimSuffix(path.Clean(filepath.ToSlash(ex)), "/"))
		} else if ex = strings.TrimLeft(path.Clean(filepath.ToSlash(ex)), "/"); ex != "" && ex != "." {
			scope.relative = append(scope.relative, ex)
		}
	}
	return scope
}

// SourceAncestry replaces the path whose components decide whether the target
// root lies inside a src directory; Git snapshots use the repository path.
func (s *Scope) SourceAncestry(path string) {
	s.inSource = hasComponent(filepath.ToSlash(path), "src")
}

// ExcludedDirectory reports whether traversal skips relative, a directory below
// the target root. Build output names are implicit exclusions at any depth
// unless a src directory encloses them, so packages such as
// src/main/java/com/acme/adapter/out remain selected.
func (s Scope) ExcludedDirectory(relative string) bool {
	slash := filepath.ToSlash(relative)
	name := path.Base(slash)
	if toolDirectories[name] || buildDirectories[name] && !s.inSource && !hasComponent(path.Dir(slash), "src") {
		return true
	}
	return s.excludedPattern(slash)
}

// ExcludedPath reports whether the source file relative, a path below the
// target root, is excluded. Like the go tool, Go files are ignored below
// testdata directories, and when they or a directory below the root start with
// "_" or "."; files below a tool directory of their language (such as a Python
// virtualenv) are ignored too. Other sources keep only the exclusion patterns.
func (s Scope) ExcludedPath(relative string) bool {
	slash := filepath.ToSlash(relative)
	return goIgnored(slash) || inToolDirectory(slash) || s.excludedPattern(slash)
}

// inToolDirectory reports whether a directory of slash is a tool directory of
// the file's language.
func inToolDirectory(slash string) bool {
	spec := langspec.ForExtension(slash)
	if spec == nil || len(spec.ToolDirectories) == 0 {
		return false
	}
	components := strings.Split(slash, "/")
	for _, component := range components[:len(components)-1] {
		if spec.IsToolDirectory(component) {
			return true
		}
	}
	return false
}

// goIgnored reports whether the go tool ignores the Go file slash.
func goIgnored(slash string) bool {
	if !strings.EqualFold(path.Ext(slash), ".go") {
		return false
	}
	components := strings.Split(slash, "/")
	for i, component := range components {
		if strings.HasPrefix(component, "_") || strings.HasPrefix(component, ".") ||
			component == "testdata" && i < len(components)-1 {
			return true
		}
	}
	return false
}

// excludedPattern matches exclusions against slash, a path below the target
// root. Relative patterns match whole path components at any depth; dots are
// literal, and package-name selection is a separate graph filter. Patterns may
// also start with the target as spelled from the working directory, provided
// they reach below the target root, so ancestors never exclude the project.
// Absolute patterns match that location and its descendants.
func (s Scope) excludedPattern(slash string) bool {
	for _, ex := range s.relative {
		if hasComponent(slash, ex) || s.base != "" && crossesRoot(s.base, slash, ex) {
			return true
		}
	}
	if len(s.absolute) == 0 || s.root == "" {
		return false
	}
	absolute := path.Join(s.root, slash)
	for _, ex := range s.absolute {
		if absolute == ex || strings.HasPrefix(absolute, ex+"/") {
			return true
		}
	}
	return false
}

// hasComponent reports whether the component sequence part occurs in slash.
func hasComponent(slash, part string) bool {
	return slash == part || strings.HasPrefix(slash, part+"/") || strings.Contains(slash, "/"+part+"/") || strings.HasSuffix(slash, "/"+part)
}

// crossesRoot reports whether ex ends the base path and continues into slash,
// matching at least one component below the target root.
func crossesRoot(base, slash, ex string) bool {
	for i := range len(ex) {
		if ex[i] != '/' {
			continue
		}
		head, tail := ex[:i], ex[i+1:]
		if (base == head || strings.HasSuffix(base, "/"+head)) && (slash == tail || strings.HasPrefix(slash, tail+"/")) {
			return true
		}
	}
	return false
}

func below(parent, child string) (string, bool) {
	rel, err := filepath.Rel(parent, child)
	return rel, err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// Boundary returns where an upward search for project metadata from the
// absolute directory stops: its Git work tree, else root (the absolute
// analysed source root) when that contains directory, else directory itself.
// Metadata above the boundary is never read.
func Boundary(directory, root string) string {
	if boundary, ok := GitRoot(directory); ok {
		return boundary
	}
	if _, inside := below(root, directory); root != "" && inside {
		return root
	}
	return directory
}

// GitRoot finds the nearest enclosing worktree of the absolute directory,
// including linked worktrees whose .git is a file.
func GitRoot(abs string) (string, bool) {
	for directory := abs; ; directory = filepath.Dir(directory) {
		if _, err := os.Lstat(filepath.Join(directory, ".git")); err == nil {
			return directory, true
		}
		if directory == filepath.Dir(directory) {
			return "", false
		}
	}
}
