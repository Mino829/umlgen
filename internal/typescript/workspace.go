package typescript

import (
	"bytes"
	"encoding/json"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"github.com/Mino829/umlgen/internal/scanner"
)

// Workspace resolves bare module specifiers to the packages of the analysed
// repository, as a package manager links its workspace packages into
// node_modules, which is never read itself. A workspace package is a
// package.json below the boundary (the repository root, else the scan
// target) outside the directories scanning skips; its "name" claims the
// specifier and its subpaths ("@scope/pkg", "@scope/pkg/sub"). A name that
// two manifests claim stays external, as does a package whose entry names no
// analysable file. The entry is chosen like tsc: "exports" (conditions in
// key order: types, import, require, node, default and the importing
// project's customConditions), else "types"/"typings", "main" and index. A
// target that is absent build output resolves to the source file the
// package's tsconfig.json compiles to it (outDir or declarationDir mirror
// rootDir), as tsc does for project references.
//
// A Workspace caches the manifests it reads, so one serves one analysis run:
// later runs must see edited manifests.
type Workspace struct {
	mu       sync.Mutex
	packages map[string]map[string][]*workspacePackage
}

// NewWorkspace returns an empty cache for one analysis run.
func NewWorkspace() *Workspace {
	return &Workspace{packages: map[string]map[string][]*workspacePackage{}}
}

type workspacePackage struct {
	directory string
	exports   json.RawMessage
	// entries are the types, typings and main fields, as "./" paths, then
	// the index module.
	entries []string
	outputs []output
}

// output maps a directory tsc emits to (build) back to the sources it
// mirrors.
type output struct{ build, source string }

// IsWorkspaceManifest reports whether relative, a slash-separated path below
// a workspace boundary, names a package.json that workspace resolution
// reads: none below node_modules or another directory that scanning skips.
func IsWorkspaceManifest(relative string) bool {
	if path.Base(relative) != "package.json" {
		return false
	}
	for directory := path.Dir(relative); directory != "." && directory != "/"; directory = path.Dir(directory) {
		if excludedDirectory(directory) {
			return false
		}
	}
	return true
}

// excludedDirectory reports whether scanning skips relative, a directory
// below a repository root: tool directories such as node_modules, and build
// output outside src.
func excludedDirectory(relative string) bool {
	var scope scanner.Scope
	return scope.ExcludedDirectory(relative)
}

func (w *Workspace) index(files Files, boundary string) map[string][]*workspacePackage {
	if w == nil {
		return indexPackages(files, boundary)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	index, ok := w.packages[boundary]
	if !ok {
		index = indexPackages(files, boundary)
		w.packages[boundary] = index
	}
	return index
}

func indexPackages(files Files, boundary string) map[string][]*workspacePackage {
	index := map[string][]*workspacePackage{}
	for _, manifest := range files.Manifests(boundary) {
		content, ok := files.ReadFile(manifest)
		if !ok {
			continue
		}
		name := packageName(content)
		var fields struct {
			Exports json.RawMessage `json:"exports"`
			Types   json.RawMessage `json:"types"`
			Typings json.RawMessage `json:"typings"`
			Main    json.RawMessage `json:"main"`
		}
		if name == "" || json.Unmarshal(stripJSONC(content), &fields) != nil {
			continue
		}
		pkg := &workspacePackage{directory: filepath.Dir(manifest), exports: fields.Exports}
		for _, field := range []json.RawMessage{fields.Types, fields.Typings, fields.Main} {
			var entry string
			if json.Unmarshal(field, &entry) == nil && entry != "" {
				pkg.entries = append(pkg.entries, "./"+strings.TrimPrefix(entry, "./"))
			}
		}
		pkg.entries = append(pkg.entries, "./index")
		if config := filepath.Join(pkg.directory, "tsconfig.json"); files.IsFile(config) {
			if loaded := loadConfig(files, config, boundary, map[string]bool{}); loaded != nil {
				pkg.outputs = loaded.outputs()
			}
		}
		index[name] = append(index[name], pkg)
	}
	return index
}

// resolve returns the analysable file of the workspace below boundary that
// specifier names, or "".
func (w *Workspace) resolve(files Files, boundary, specifier string, custom []string) string {
	name, subpath, ok := packageSpecifier(specifier)
	if !ok {
		return ""
	}
	candidates := w.index(files, boundary)[name]
	if len(candidates) != 1 {
		return ""
	}
	pkg := candidates[0]
	var targets []string
	switch {
	case len(pkg.exports) != 0:
		conditions := map[string]bool{"types": true, "import": true, "require": true, "node": true, "default": true}
		for _, condition := range custom {
			conditions[condition] = true
		}
		targets = exportTargets(pkg.exports, subpath, conditions)
	case subpath != "":
		targets = []string{"./" + subpath}
	default:
		targets = pkg.entries
	}
	for _, target := range targets {
		if file := pkg.locate(files, target); file != "" {
			return file
		}
	}
	return ""
}

// packageSpecifier splits a bare specifier into its package name and subpath
// ("" for the package itself): "@scope/pkg/sub" is "@scope/pkg" and "sub".
// Specifiers naming no package (node:fs, #internal, absolute paths) fail.
func packageSpecifier(specifier string) (name, subpath string, ok bool) {
	if specifier == "" || strings.ContainsAny(specifier, `:\`) || strings.HasPrefix(specifier, "/") ||
		strings.HasPrefix(specifier, "#") || strings.HasPrefix(specifier, ".") {
		return "", "", false
	}
	name, subpath, _ = strings.Cut(specifier, "/")
	if strings.HasPrefix(name, "@") {
		var base string
		base, subpath, _ = strings.Cut(subpath, "/")
		if name == "@" || base == "" {
			return "", "", false
		}
		name += "/" + base
	}
	return name, subpath, true
}

// locate returns the analysable file that target, a "./" path inside the
// package, names; for absent build output, the source file it is compiled
// from.
func (p *workspacePackage) locate(files Files, target string) string {
	rest, ok := strings.CutPrefix(target, "./")
	if !ok {
		return ""
	}
	for _, segment := range strings.Split(rest, "/") {
		if segment == "." || segment == ".." || strings.EqualFold(segment, "node_modules") {
			return ""
		}
	}
	location := filepath.Join(p.directory, filepath.FromSlash(rest))
	if file := existingModule(files, location); file != "" {
		return file
	}
	for _, o := range p.outputs {
		if relative, err := filepath.Rel(o.build, location); err == nil && within(o.build, location) {
			if file := existingModule(files, filepath.Join(o.source, relative)); file != "" {
				return file
			}
		}
	}
	return ""
}

// existingModule returns the module file that location names (see
// modulePath), or for a declaration file (x.d.ts) the source beside it
// (x.ts); "" when neither exists.
func existingModule(files Files, location string) string {
	if file := modulePath(files, location); files.IsFile(file) {
		return file
	}
	lower := strings.ToLower(location)
	for _, suffix := range []string{".d.ts", ".d.mts", ".d.cts"} {
		if strings.HasSuffix(lower, suffix) {
			if file := modulePath(files, location[:len(location)-len(suffix)]); files.IsFile(file) {
				return file
			}
		}
	}
	return ""
}

// outputs maps the directories c emits to back to the source root they
// mirror: rootDir, else the common directory of the include patterns
// (approximating tsc's common directory of the input files), else the
// directory of the tsconfig.
func (c *config) outputs() []output {
	source := c.rootDir
	if source == "" {
		source = c.directory
		if c.include != nil {
			source = commonDirectory(c.include, c.directory)
		}
	}
	var result []output
	for _, build := range []string{c.outDir, c.declarationDir} {
		if build != "" && build != source {
			result = append(result, output{build: build, source: source})
		}
	}
	return result
}

// commonDirectory returns the deepest directory holding the literal part of
// every include pattern; declaration files emit nothing and are left out. A
// literal last component with an extension is a file.
func commonDirectory(patterns []string, fallback string) string {
	common := ""
	for _, pattern := range patterns {
		if strings.HasSuffix(strings.ToLower(pattern), ".d.ts") {
			continue
		}
		directory := pattern
		for strings.ContainsAny(directory, "*?") {
			directory = filepath.Dir(directory)
		}
		if directory == pattern && filepath.Ext(pattern) != "" {
			directory = filepath.Dir(pattern)
		}
		if common == "" {
			common = directory
		}
		for !within(common, directory) {
			common = filepath.Dir(common)
		}
	}
	if common == "" {
		return fallback
	}
	return common
}

// exportTargets lists the targets that a package.json "exports" value gives
// subpath ("" for the package itself), in the order tsc tries them: the
// exact subpath key, else the pattern key ("./*") with the longest prefix,
// then every target of a matching condition in key order.
func exportTargets(exports json.RawMessage, subpath string, conditions map[string]bool) []string {
	key := "."
	if subpath != "" {
		key = "./" + subpath
	}
	entries, object := members(exports)
	if !object || len(entries) == 0 || !strings.HasPrefix(entries[0].key, ".") {
		// A string, an array or conditions export the package itself.
		if key != "." {
			return nil
		}
		return expandTargets(exports, "", conditions, newTargetBudget(), 0)
	}
	best, captured := -1, ""
	for i, entry := range entries {
		if entry.key == key && !strings.Contains(key, "*") {
			return expandTargets(entry.value, "", conditions, newTargetBudget(), 0)
		}
		prefix, suffix, pattern := strings.Cut(entry.key, "*")
		if !pattern || strings.Contains(suffix, "*") || len(key) < len(entry.key) ||
			!strings.HasPrefix(key, prefix) || !strings.HasSuffix(key, suffix) {
			continue
		}
		if best < 0 || patternFirst(entry.key, entries[best].key) {
			best, captured = i, key[len(prefix):len(key)-len(suffix)]
		}
	}
	if best < 0 {
		return nil
	}
	return expandTargets(entries[best].value, captured, conditions, newTargetBudget(), 0)
}

// Targets of package.json exports and tsconfig paths are paths. A pattern
// target repeats the captured import text at its "*", so the candidates one
// import expands to are bounded before any string is built: in length
// (maxTargetBytes each, maxTargetCandidateBytes together) and in number
// (maxTargetCandidates). An exports value is followed at most maxExportDepth
// levels deep.
const (
	maxTargetBytes          = 4096
	maxTargetCandidateBytes = 64 << 10
	maxTargetCandidates     = 256
	maxExportDepth          = 32
)

type targetBudget struct{ bytes, candidates int }

func newTargetBudget() *targetBudget {
	return &targetBudget{bytes: maxTargetCandidateBytes, candidates: maxTargetCandidates}
}

func (b *targetBudget) exhausted() bool { return b.candidates <= 0 }

// substitute replaces every "*" in target (only the first unless every) with
// captured, unless the result would exceed maxTargetBytes or the remaining
// budget, which it spends.
func (b *targetBudget) substitute(target, captured string, every bool) (string, bool) {
	if b.exhausted() {
		return "", false
	}
	stars := strings.Count(target, "*")
	if !every {
		stars = min(stars, 1)
	}
	fixed := len(target) - stars
	if fixed > maxTargetBytes || stars > 0 && len(captured) > (maxTargetBytes-fixed)/stars {
		return "", false
	}
	size := fixed + stars*len(captured)
	if size > b.bytes {
		return "", false
	}
	b.bytes -= size
	b.candidates--
	if every {
		return strings.ReplaceAll(target, "*", captured), true
	}
	return strings.Replace(target, "*", captured, 1), true
}

// patternFirst orders pattern keys like Node.js: the longer prefix before
// "*", then the longer key.
func patternFirst(a, b string) bool {
	if prefixA, prefixB := strings.Index(a, "*"), strings.Index(b, "*"); prefixA != prefixB {
		return prefixA > prefixB
	}
	return len(a) > len(b)
}

// expandTargets lists the targets of an exports value at depth: a string is a
// target, an array lists alternatives, and an object lists conditions, of
// which only those in conditions are followed, in key order. Each level
// decodes the values below it, so the depth limit also bounds the passes over
// the file.
func expandTargets(value json.RawMessage, captured string, conditions map[string]bool, budget *targetBudget, depth int) []string {
	if depth > maxExportDepth || budget.exhausted() {
		return nil
	}
	var target string
	if json.Unmarshal(value, &target) == nil {
		if expanded, ok := budget.substitute(target, captured, true); ok {
			return []string{expanded}
		}
		return nil
	}
	var result []string
	var alternatives []json.RawMessage
	if json.Unmarshal(value, &alternatives) == nil {
		for _, alternative := range alternatives {
			result = append(result, expandTargets(alternative, captured, conditions, budget, depth+1)...)
		}
		return result
	}
	entries, _ := members(value)
	for _, entry := range entries {
		if conditions[entry.key] {
			result = append(result, expandTargets(entry.value, captured, conditions, budget, depth+1)...)
		}
	}
	return result
}

type member struct {
	key   string
	value json.RawMessage
}

// members decodes a JSON object in key order, which decides between export
// conditions; ok is false for any other value.
func members(raw json.RawMessage) (result []member, ok bool) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return nil, false
	}
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil, false
		}
		key, _ := token.(string)
		var value json.RawMessage
		if decoder.Decode(&value) != nil {
			return nil, false
		}
		result = append(result, member{key: key, value: value})
	}
	return result, true
}
