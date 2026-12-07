package typescript

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/Mino829/umlgen/internal/language/langspec"
	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/scanner"
)

// Files is the project content visible to binding: the working tree or an
// immutable Git snapshot. Only project markers, tsconfig files, package
// manifests and the existence of module files are consulted; node_modules is
// never read.
type Files interface {
	// IsFile reports whether path names a regular file.
	IsFile(path string) bool
	// ReadFile returns the content of a project marker or tsconfig file.
	ReadFile(path string) ([]byte, bool)
	// Boundary returns the repository root containing directory, or "" when
	// unknown; project marker lookup, tsconfig lookup and extends never
	// leave it.
	Boundary(directory string) string
	// Manifests lists the package.json files below directory, a boundary,
	// that IsWorkspaceManifest accepts, in sorted order.
	Manifests(directory string) []string
}

// WorkingTree reads the current filesystem. Root is the absolute scan target
// directory: it bounds the search outside a Git repository, where the project
// marker and tsconfig lookups never leave it.
type WorkingTree struct {
	Root string
	// Bounds, when set, memoizes the directory boundary checks across the
	// files of one analysis run.
	Bounds *Bounds
}

// Bounds caches, per scan target, the paths of its boundary roots and the
// directories found outside them, and the resolution of each directory and
// root. A resolution is reused only while its path still names the same
// directory, checked on every access: a retargeted link is resolved again
// and never keeps authorizing its former target. One serves one analysis run:
// later runs must see changed links.
type Bounds struct {
	mu       sync.Mutex
	roots    map[string][]string
	outside  map[[2]string]bool
	resolved map[string]resolution
}

// resolution is a directory path with symbolic links resolved and the
// directory it named.
type resolution struct {
	physical string
	info     os.FileInfo
}

// NewBounds returns an empty cache for one analysis run.
func NewBounds() *Bounds {
	return &Bounds{roots: map[string][]string{}, outside: map[[2]string]bool{}, resolved: map[string]resolution{}}
}

// physical returns directory with symbolic links resolved, reusing an earlier
// resolution while directory names the same directory as then; one stat
// replaces the walk of every path component.
func (b *Bounds) physical(directory string) (string, error) {
	info, err := os.Stat(directory)
	if err != nil {
		return "", err
	}
	b.mu.Lock()
	cached, ok := b.resolved[directory]
	b.mu.Unlock()
	if ok && os.SameFile(cached.info, info) {
		return cached.physical, nil
	}
	physical, err := filepath.EvalSymlinks(directory)
	if err != nil {
		return "", err
	}
	// Cache only a resolution naming the directory stated above, not one
	// retargeted in between.
	if resolved, err := os.Stat(physical); err == nil && os.SameFile(resolved, info) {
		b.mu.Lock()
		b.resolved[directory] = resolution{physical: physical, info: info}
		b.mu.Unlock()
	}
	return physical, nil
}

// IsFile accepts regular files only whose directory lies, with symbolic links
// resolved, inside the scan target or its repository; a symbolic link is
// never one, and a file outside the boundary is treated as absent. A missing
// file is absent on either side of the boundary, so only a file found
// resolves its directory: most resolution candidates are missing. The path is
// cleaned first so that both probes name the same file: `link/../x.ts` is
// `x.ts` beside link, never x.ts beside link's target.
func (w WorkingTree) IsFile(path string) bool {
	path = filepath.Clean(path)
	if !scanner.IsRegularFile(path) {
		return false
	}
	physical, ok := w.resolve(path)
	return ok && scanner.IsRegularFile(physical)
}

// ReadFile reads a regular file of at most scanner.MaxConfigBytes whose
// directory lies, with symbolic links resolved, inside the scan target or its
// repository.
func (w WorkingTree) ReadFile(path string) ([]byte, bool) {
	physical, ok := w.resolve(path)
	if !ok {
		return nil, false
	}
	content, err := scanner.ReadConfig(physical)
	return content, err == nil
}

// resolve returns path within its directory as resolved and checked just now,
// so that the access uses the checked directory rather than path's links.
func (w WorkingTree) resolve(path string) (string, bool) {
	directory, ok := w.contains(filepath.Dir(path))
	if !ok {
		return "", false
	}
	return filepath.Join(directory, filepath.Base(path)), true
}

// contains returns directory with symbolic links resolved when it lies inside
// the scan target or its repository.
func (w WorkingTree) contains(directory string) (string, bool) {
	if w.Root == "" {
		return "", false
	}
	b := w.Bounds
	if b == nil {
		return insideRoots(rootPaths(w.Root), directory, filepath.EvalSymlinks)
	}
	key := [2]string{w.Root, directory}
	b.mu.Lock()
	if b.outside[key] {
		b.mu.Unlock()
		return "", false
	}
	roots, ok := b.roots[w.Root]
	if !ok {
		roots = rootPaths(w.Root)
		b.roots[w.Root] = roots
	}
	b.mu.Unlock()
	physical, inside := insideRoots(roots, directory, b.physical)
	if !inside {
		b.mu.Lock()
		b.outside[key] = true
		b.mu.Unlock()
	}
	return physical, inside
}

// rootPaths returns root and its repository, symbolic links unresolved.
func rootPaths(root string) []string {
	if repository, ok := scanner.GitRoot(root); ok {
		return []string{root, repository}
	}
	return []string{root}
}

// insideRoots resolves directory and roots with resolve on every access, so
// that a retargeted link never keeps authorizing its former target.
func insideRoots(roots []string, directory string, resolve func(string) (string, error)) (string, bool) {
	physical, err := resolve(directory)
	if err != nil {
		return "", false
	}
	for _, root := range roots {
		if root, err := resolve(root); err == nil && within(root, physical) {
			return physical, true
		}
	}
	return "", false
}

func (w WorkingTree) Boundary(directory string) string {
	if repository, ok := scanner.GitRoot(directory); ok {
		return repository
	}
	return w.Root
}

// Manifests walks directory without following symbolic links below it.
func (WorkingTree) Manifests(directory string) []string {
	var result []string
	_ = scanner.WalkDir(directory, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || path == directory {
			return nil
		}
		relative, err := filepath.Rel(directory, path)
		if err != nil {
			return nil
		}
		if entry.IsDir() {
			if excludedDirectory(relative) {
				return filepath.SkipDir
			}
		} else if entry.Name() == "package.json" && entry.Type().IsRegular() {
			result = append(result, path)
		}
		return nil
	})
	return result
}

// BindContext places unit in its directory package below the nearest
// directory holding package.json or tsconfig.json (the package context), named
// by package.json's "name" or that directory, and resolves each import
// specifier to the project file it names: relative paths with .ts, .tsx and
// index inference, then tsconfig paths and baseUrl, then the packages of the
// workspace (see Workspace). Other package imports keep an empty Path.
// workspace caches the package manifests across the files of one run; nil
// reads them for every file.
func BindContext(unit *model.SourceUnit, files Files, workspace *Workspace) {
	directory := filepath.Dir(unit.Path)
	root, name := ProjectRoot(directory, files)
	pkg := name
	if relative, err := filepath.Rel(root, directory); err == nil && relative != "." {
		pkg += "/" + filepath.ToSlash(relative)
	}
	unit.PackagePath, unit.PackageContext = pkg, root
	module := pkg + "/" + moduleName(unit.Path)
	for i := range unit.Types {
		unit.Types[i].Package = pkg
		unit.Types[i].Module = module
	}
	b := binder{files: files, from: unit.Path, root: root, workspace: workspace}
	for i := range unit.Imports {
		if unit.Imports[i].Name != "" {
			unit.Imports[i].Path = b.resolve(unit.Imports[i].Name)
		}
	}
}

// ProjectRoot returns the nearest ancestor of directory holding a TypeScript
// project marker and its package name, or directory itself when none exists.
// The search stops at files.Boundary, and at directory when that is unknown.
func ProjectRoot(directory string, files Files) (string, string) {
	boundary := files.Boundary(directory)
	if boundary == "" || !within(boundary, directory) {
		boundary = directory
	}
	for current := directory; ; current = filepath.Dir(current) {
		for _, marker := range langspec.TypeScript.ProjectMarkers {
			if files.IsFile(filepath.Join(current, marker)) {
				name := ""
				if content, ok := files.ReadFile(filepath.Join(current, "package.json")); ok {
					name = packageName(content)
				}
				if name == "" {
					name = filepath.Base(current)
				}
				return current, name
			}
		}
		if parent := filepath.Dir(current); current == boundary || parent == current {
			break
		}
	}
	return directory, filepath.Base(directory)
}

func packageName(content []byte) string {
	var manifest struct {
		Name string `json:"name"`
	}
	if json.Unmarshal(stripJSONC(content), &manifest) != nil {
		return ""
	}
	name := strings.TrimSpace(manifest.Name)
	if strings.ContainsAny(name, " \t\r\n\"") {
		return ""
	}
	return name
}

func moduleName(path string) string {
	base := filepath.Base(path)
	return base[:len(base)-len(extension(base))]
}

// extension returns a lower-case TypeScript or JavaScript extension of path,
// or "" for any other name.
func extension(path string) string {
	lower := strings.ToLower(path)
	for _, ext := range []string{".tsx", ".ts", ".jsx", ".mjs", ".cjs", ".js"} {
		if strings.HasSuffix(lower, ext) {
			return ext
		}
	}
	return ""
}

type binder struct {
	files      Files
	from, root string
	workspace  *Workspace
	loaded     bool
	config     *config
}

func isRelative(specifier string) bool {
	return specifier == "." || specifier == ".." || strings.HasPrefix(specifier, "./") || strings.HasPrefix(specifier, "../")
}

func (b *binder) resolve(specifier string) string {
	if isRelative(specifier) {
		return modulePath(b.files, filepath.Join(filepath.Dir(b.from), filepath.FromSlash(specifier)))
	}
	if !b.loaded {
		b.loaded = true
		b.config = governingConfig(b.files, filepath.Dir(b.from), b.root)
	}
	var conditions []string
	if b.config != nil {
		// Like tsc, a matching paths pattern whose substitutions name no file
		// falls through to baseUrl and then to a package.
		if substitutions, ok := b.config.match(specifier); ok {
			for _, substitution := range substitutions {
				if candidate := modulePath(b.files, substitution); b.files.IsFile(candidate) {
					return candidate
				}
			}
		}
		if b.config.baseURL != "" {
			if candidate := modulePath(b.files, filepath.Join(b.config.baseURL, filepath.FromSlash(specifier))); b.files.IsFile(candidate) {
				return candidate
			}
		}
		conditions = b.config.conditions
	}
	return b.workspace.resolve(b.files, boundaryOf(b.files, b.root), specifier, conditions)
}

// modulePath returns the first existing file a module path names, trying it
// as written, with a .js family extension replaced, then with .ts, .tsx and
// index files. Without one it returns the extensionless path.
func modulePath(files Files, base string) string {
	stem := base
	switch ext := extension(base); ext {
	case ".ts", ".tsx":
		if files.IsFile(base) {
			return base
		}
		stem = base[:len(base)-len(ext)]
	case ".js", ".jsx", ".mjs", ".cjs":
		stem = base[:len(base)-len(ext)]
	}
	for _, candidate := range Candidates(stem) {
		if files.IsFile(candidate) {
			return candidate
		}
	}
	return stem
}

// Candidates lists the analysable files an extensionless module path may
// name, in TypeScript's lookup order.
func Candidates(stem string) []string {
	return []string{stem + ".ts", stem + ".tsx", filepath.Join(stem, "index.ts"), filepath.Join(stem, "index.tsx")}
}

type config struct {
	baseURL   string
	pathsBase string
	paths     []mapping
	// conditions are customConditions, nil when unset.
	conditions []string
	// directory holds the tsconfig itself; rootDir, outDir, declarationDir
	// and include are absolute, include nil when unset.
	directory                       string
	rootDir, outDir, declarationDir string
	include                         []string
}

type mapping struct {
	prefix, suffix string
	wildcard       bool
	targets        []string
}

// boundaryOf returns the directory that configuration and workspace lookups
// for the project rooted at root never leave: its repository, else root.
func boundaryOf(files Files, root string) string {
	boundary := files.Boundary(root)
	if boundary == "" || !within(boundary, root) {
		return root
	}
	return boundary
}

// governingConfig loads the nearest tsconfig.json at or above directory,
// staying within the repository (else the project root).
func governingConfig(files Files, directory, root string) *config {
	boundary := boundaryOf(files, root)
	for current := directory; within(boundary, current); current = filepath.Dir(current) {
		path := filepath.Join(current, "tsconfig.json")
		if files.IsFile(path) {
			return loadConfig(files, path, boundary, map[string]bool{})
		}
		if parent := filepath.Dir(current); parent == current {
			break
		}
	}
	return nil
}

type rawConfig struct {
	Extends         json.RawMessage `json:"extends"`
	Include         *[]string       `json:"include"`
	CompilerOptions struct {
		BaseURL          *string             `json:"baseUrl"`
		Paths            map[string][]string `json:"paths"`
		CustomConditions *[]string           `json:"customConditions"`
		RootDir          *string             `json:"rootDir"`
		OutDir           *string             `json:"outDir"`
		DeclarationDir   *string             `json:"declarationDir"`
	} `json:"compilerOptions"`
}

// loadConfig reads the tsconfig at path with what it inherits: a setting of
// the file wins over its extends, a later extends over an earlier one, and
// paths are relative to the file that sets them.
func loadConfig(files Files, path, boundary string, seen map[string]bool) *config {
	if seen[path] {
		return nil
	}
	seen[path] = true
	content, ok := files.ReadFile(path)
	if !ok {
		return nil
	}
	var raw rawConfig
	if json.Unmarshal(stripJSONC(content), &raw) != nil {
		return nil
	}
	result := &config{}
	for _, parent := range ExtendedConfigs(path, raw.Extends, files) {
		if !within(boundary, parent) {
			continue
		}
		if base := loadConfig(files, parent, boundary, seen); base != nil {
			if base.baseURL != "" {
				result.baseURL = base.baseURL
			}
			if base.paths != nil {
				result.paths, result.pathsBase = base.paths, base.pathsBase
			}
			if base.conditions != nil {
				result.conditions = base.conditions
			}
			for _, setting := range [][2]*string{{&base.rootDir, &result.rootDir}, {&base.outDir, &result.outDir}, {&base.declarationDir, &result.declarationDir}} {
				if *setting[0] != "" {
					*setting[1] = *setting[0]
				}
			}
			if base.include != nil {
				result.include = base.include
			}
		}
	}
	directory := filepath.Dir(path)
	result.directory = directory
	options := raw.CompilerOptions
	if options.BaseURL != nil {
		result.baseURL = filepath.Join(directory, filepath.FromSlash(*options.BaseURL))
	}
	if options.Paths != nil {
		result.paths, result.pathsBase = mappings(options.Paths), directory
	}
	if options.CustomConditions != nil {
		result.conditions = *options.CustomConditions
	}
	for _, setting := range []struct{ value, own *string }{
		{options.RootDir, &result.rootDir}, {options.OutDir, &result.outDir}, {options.DeclarationDir, &result.declarationDir},
	} {
		if setting.value != nil {
			*setting.own = filepath.Join(directory, filepath.FromSlash(*setting.value))
		}
	}
	if raw.Include != nil {
		result.include = make([]string, 0, len(*raw.Include))
		for _, pattern := range *raw.Include {
			result.include = append(result.include, filepath.Join(directory, filepath.FromSlash(pattern)))
		}
	}
	return result
}

// ExtendedConfigs returns the files a tsconfig's extends names by path, in
// order. Package names (resolved from node_modules) are ignored.
func ExtendedConfigs(path string, extends json.RawMessage, files Files) []string {
	var names []string
	if len(extends) != 0 {
		var single string
		if json.Unmarshal(extends, &single) == nil {
			names = []string{single}
		} else {
			_ = json.Unmarshal(extends, &names)
		}
	}
	var result []string
	for _, name := range names {
		if !isRelative(name) && !filepath.IsAbs(name) {
			continue
		}
		target := filepath.Join(filepath.Dir(path), filepath.FromSlash(name))
		if !strings.EqualFold(filepath.Ext(target), ".json") && !files.IsFile(target) {
			target += ".json"
		}
		result = append(result, target)
	}
	return result
}

// ConfigExtends parses a tsconfig file's content and returns ExtendedConfigs.
func ConfigExtends(path string, content []byte, files Files) []string {
	var raw rawConfig
	if json.Unmarshal(stripJSONC(content), &raw) != nil {
		return nil
	}
	return ExtendedConfigs(path, raw.Extends, files)
}

func mappings(paths map[string][]string) []mapping {
	result := make([]mapping, 0, len(paths))
	for pattern, targets := range paths {
		prefix, suffix, wildcard := strings.Cut(pattern, "*")
		result = append(result, mapping{prefix: prefix, suffix: suffix, wildcard: wildcard, targets: targets})
	}
	// TypeScript prefers an exact pattern, then the longest prefix.
	sort.Slice(result, func(i, j int) bool {
		a, b := result[i], result[j]
		if a.wildcard != b.wildcard {
			return !a.wildcard
		}
		if len(a.prefix) != len(b.prefix) {
			return len(a.prefix) > len(b.prefix)
		}
		return a.prefix+"*"+a.suffix < b.prefix+"*"+b.suffix
	})
	return result
}

func (c *config) match(specifier string) ([]string, bool) {
	base := c.baseURL
	if base == "" {
		base = c.pathsBase
	}
	for _, m := range c.paths {
		var captured string
		switch {
		case !m.wildcard && specifier == m.prefix:
		case m.wildcard && len(specifier) >= len(m.prefix)+len(m.suffix) &&
			strings.HasPrefix(specifier, m.prefix) && strings.HasSuffix(specifier, m.suffix):
			captured = specifier[len(m.prefix) : len(specifier)-len(m.suffix)]
		default:
			continue
		}
		// Like exports targets, the substitutions are bounded before they
		// are built (see targetBudget).
		var substitutions []string
		budget := newTargetBudget()
		for _, target := range m.targets {
			if budget.exhausted() {
				break
			}
			if target, ok := budget.substitute(target, captured, false); ok {
				substitutions = append(substitutions, filepath.Join(base, filepath.FromSlash(target)))
			}
		}
		return substitutions, len(substitutions) != 0
	}
	return nil, false
}

func within(root, path string) bool {
	relative, err := filepath.Rel(root, path)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

// stripJSONC removes comments and trailing commas that tsconfig and
// package.json readers accept, leaving strings intact.
func stripJSONC(content []byte) []byte {
	content = bytes.TrimPrefix(content, []byte("\xef\xbb\xbf"))
	out := make([]byte, 0, len(content))
	for i := 0; i < len(content); i++ {
		c := content[i]
		switch {
		case c == '"':
			start := i
			for i++; i < len(content) && content[i] != '"'; i++ {
				if content[i] == '\\' {
					i++
				}
			}
			end := min(i+1, len(content))
			out = append(out, content[start:end]...)
		case c == '/' && i+1 < len(content) && content[i+1] == '/':
			for i < len(content) && content[i] != '\n' {
				i++
			}
			if i < len(content) {
				out = append(out, '\n')
			}
		case c == '/' && i+1 < len(content) && content[i+1] == '*':
			i += 2
			for i+1 < len(content) && !(content[i] == '*' && content[i+1] == '/') {
				i++
			}
			i++
			out = append(out, ' ')
		default:
			out = append(out, c)
		}
	}
	return trailingCommas(out)
}

// trailingCommas removes commas left before a closing bracket once comments
// are gone.
func trailingCommas(content []byte) []byte {
	out := content[:0]
	inString := false
	for i := 0; i < len(content); i++ {
		c := content[i]
		if inString {
			out = append(out, c)
			if c == '\\' && i+1 < len(content) {
				i++
				out = append(out, content[i])
			} else if c == '"' {
				inString = false
			}
			continue
		}
		if c == '"' {
			inString = true
		}
		if c == ',' {
			next := i + 1
			for next < len(content) && strings.ContainsRune(" \t\r\n", rune(content[next])) {
				next++
			}
			if next < len(content) && (content[next] == '}' || content[next] == ']') {
				continue
			}
		}
		out = append(out, c)
	}
	return out
}
