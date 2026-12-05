// Package gitsnapshot loads complete source sets from immutable Git commits.
// It never reads source or module content from the index or working tree, and
// disables mutable replacement refs when reading pinned objects.
package gitsnapshot

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Mino829/umlgen/internal/csharp"
	"github.com/Mino829/umlgen/internal/fsidentity"
	"github.com/Mino829/umlgen/internal/gitcmd"
	"github.com/Mino829/umlgen/internal/golang"
	"github.com/Mino829/umlgen/internal/language/langspec"
	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/python"
	"github.com/Mino829/umlgen/internal/scanner"
	"github.com/Mino829/umlgen/internal/typescript"
)

// File contains repository-stable absolute paths, not extraction paths. Content
// is owned by the pair and must be treated as read-only; identical blobs can share
// storage. Context is the selected source root (used for Java package identity).
type File struct {
	Path    string
	Content []byte
	Context string
}

// Snapshot contains one complete selected source set and its immutable commit.
type Snapshot struct {
	Revision string
	Files    []File
	root     string
	modules  map[string]string
	// tree and configs serve TypeScript binding: file existence for module
	// resolution and the project markers, tsconfig files and workspace
	// package manifests it reads; workspace caches the manifests.
	tree      map[string]entry
	configs   map[string][]byte
	workspace *typescript.Workspace
	// pythonPaths holds the absolute paths of the __init__.py and project
	// marker files that name the snapshot's Python modules.
	pythonPaths map[string]bool
	// csharpProjects holds the absolute directories holding a C# project
	// file that encloses a selected C# file.
	csharpProjects map[string]bool
}

type Pair struct {
	Root          string
	Before, After Snapshot
}

type entry struct {
	mode, kind, oid string
}

type target struct {
	path     string // slash-separated repository-relative path; empty denotes root
	scanPath string // invocation spelling, matching scanner exclusion semantics
}

type selection struct {
	files          []File
	oids           []string
	modules        map[string]string // absolute module directory to blob ID
	pythonPaths    map[string]bool
	csharpProjects map[string]bool
	// configs maps absolute TypeScript marker and tsconfig paths to blob IDs;
	// it is nil when no TypeScript source is selected.
	configs map[string]string
	tree    map[string]entry
}

// Load interprets rev as rev..HEAD, A..B as explicit endpoints, and A...B as
// merge-base(A,B)..B. Omitted range endpoints mean HEAD. Targets are checked in
// both trees, so deleted paths work without consulting the current filesystem.
// Directory scanning follows scanner exclusions, including its explicit-file
// override. Selected source symlinks and submodules are rejected, never followed.
// Without targets, the invocation directory is selected.
func Load(rangeSpec string, targets, excludes []string) (Pair, error) {
	return load(rangeSpec, targets, excludes, false)
}

// LoadFromRepositoryRoot is Load, except that without targets the whole
// repository is selected.
func LoadFromRepositoryRoot(rangeSpec string, targets, excludes []string) (Pair, error) {
	return load(rangeSpec, targets, excludes, true)
}

func load(rangeSpec string, targets, excludes []string, fromRoot bool) (Pair, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return Pair{}, fmt.Errorf("find invocation directory: %w", err)
	}
	rootOutput, err := runGit(cwd, "--no-replace-objects", "rev-parse", "--show-toplevel")
	if err != nil {
		return Pair{}, fmt.Errorf("not inside a Git working tree: %w", err)
	}
	root := strings.TrimSuffix(string(rootOutput), "\n")
	if !filepath.IsAbs(root) || root == "" {
		return Pair{}, fmt.Errorf("Git returned an invalid repository root %q", root)
	}
	// Resolve only the existing invocation/root directories. Target identities
	// themselves are lexical Git paths and may not exist in the working tree.
	physicalCwd, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return Pair{}, fmt.Errorf("resolve invocation directory: %w", err)
	}
	physicalRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return Pair{}, fmt.Errorf("resolve repository root: %w", err)
	}
	// Git probes the checkout's filesystem at init/clone (Windows, default macOS
	// volumes); the invocation and target spelling may then differ in case
	// from both the root Git reports and the tree's own paths.
	foldCase, err := ignoresCase(physicalRoot)
	if err != nil {
		return Pair{}, err
	}
	if fromRoot && len(targets) == 0 {
		targets = []string{physicalRoot}
	}
	selectedTargets, err := normalizeTargets(cwd, physicalCwd, root, physicalRoot, targets, foldCase)
	if err != nil {
		return Pair{}, err
	}
	root = physicalRoot
	before, after, err := resolveRange(root, rangeSpec)
	if err != nil {
		return Pair{}, err
	}
	beforeTree, err := readTree(root, before)
	if err != nil {
		return Pair{}, err
	}
	afterTree := beforeTree
	if after != before {
		afterTree, err = readTree(root, after)
		if err != nil {
			return Pair{}, err
		}
	}
	var oldTargets, newTargets []target
	for _, target := range selectedTargets {
		oldTarget, inBefore, err := treeTarget(beforeTree, target, foldCase)
		if err != nil {
			return Pair{}, fmt.Errorf("snapshot %s: %w", before, err)
		}
		newTarget, inAfter, err := treeTarget(afterTree, target, foldCase)
		if err != nil {
			return Pair{}, fmt.Errorf("snapshot %s: %w", after, err)
		}
		if !inBefore && !inAfter {
			return Pair{}, fmt.Errorf("target does not exist in either Git snapshot: %s", target.scanPath)
		}
		if inBefore {
			oldTargets = append(oldTargets, oldTarget)
		}
		if inAfter {
			newTargets = append(newTargets, newTarget)
		}
	}
	oldSelection, err := selectFiles(root, beforeTree, oldTargets, excludes)
	if err != nil {
		return Pair{}, fmt.Errorf("snapshot %s: %w", before, err)
	}
	newSelection, err := selectFiles(root, afterTree, newTargets, excludes)
	if err != nil {
		return Pair{}, fmt.Errorf("snapshot %s: %w", after, err)
	}
	needed := map[string]bool{}
	for _, selected := range []selection{oldSelection, newSelection} {
		for _, oid := range selected.oids {
			needed[oid] = true
		}
		for _, oid := range selected.modules {
			needed[oid] = true
		}
		for _, oid := range selected.configs {
			needed[oid] = true
		}
	}
	blobs, err := readBlobs(root, needed)
	if err != nil {
		return Pair{}, err
	}
	for _, selected := range []selection{oldSelection, newSelection} {
		if err := readTypeScriptConfigs(root, selected, blobs); err != nil {
			return Pair{}, err
		}
	}
	makeSnapshot := func(revision string, selected selection) Snapshot {
		snapshot := Snapshot{Revision: revision, Files: selected.files, root: root, modules: map[string]string{}, pythonPaths: selected.pythonPaths, csharpProjects: selected.csharpProjects}
		for i := range snapshot.Files {
			snapshot.Files[i].Content = blobs[selected.oids[i]]
		}
		for directory, oid := range selected.modules {
			snapshot.modules[directory] = golang.ModuleName(blobs[oid])
		}
		if selected.configs != nil {
			snapshot.tree, snapshot.workspace = selected.tree, typescript.NewWorkspace()
			snapshot.configs = make(map[string][]byte, len(selected.configs))
			for path, oid := range selected.configs {
				snapshot.configs[path] = blobs[oid]
			}
		}
		return snapshot
	}
	return Pair{Root: root, Before: makeSnapshot(before, oldSelection), After: makeSnapshot(after, newSelection)}, nil
}

// readTypeScriptConfigs adds the tsconfig files that the selected ones extend
// by path within the commit, reading further blobs until the chain closes.
func readTypeScriptConfigs(root string, selected selection, blobs map[string][]byte) error {
	if selected.configs == nil {
		return nil
	}
	files := snapshotFiles{root: root, tree: selected.tree}
	done := make(map[string]bool)
	for {
		pending := false
		needed := map[string]bool{}
		paths := make([]string, 0, len(selected.configs))
		for path := range selected.configs {
			if !done[path] {
				paths = append(paths, path)
			}
		}
		sort.Strings(paths)
		for _, path := range paths {
			if filepath.Base(path) == "package.json" {
				done[path] = true
				continue
			}
			content, read := blobs[selected.configs[path]]
			if !read {
				pending = true
				continue
			}
			done[path] = true
			for _, parent := range typescript.ConfigExtends(path, content, files) {
				if _, known := selected.configs[parent]; known || !files.IsFile(parent) {
					continue
				}
				relative, _ := within(root, parent)
				oid := selected.tree[filepath.ToSlash(relative)].oid
				selected.configs[parent] = oid
				pending = true
				if _, read := blobs[oid]; !read {
					needed[oid] = true
				}
			}
		}
		if !pending {
			return nil
		}
		if len(needed) != 0 {
			more, err := readBlobs(root, needed)
			if err != nil {
				return err
			}
			for oid, content := range more {
				blobs[oid] = content
			}
		}
	}
}

func normalizeTargets(cwd, physicalCwd, root, physicalRoot string, targets []string, foldCase bool) ([]target, error) {
	if len(targets) == 0 {
		targets = []string{"."}
	}
	result := make([]target, 0, len(targets))
	for _, path := range targets {
		absolute := path
		if !filepath.IsAbs(path) && filepath.VolumeName(path) == "" && (path == "" || !os.IsPathSeparator(path[0])) {
			absolute = filepath.Join(physicalCwd, path)
		} else {
			if !filepath.IsAbs(path) {
				// Windows \dir and C:dir are rooted elsewhere, not below the cwd.
				var err error
				if absolute, err = filepath.Abs(path); err != nil {
					return nil, fmt.Errorf("resolve target %s: %w", path, err)
				}
			}
			// Accommodate an invocation through a symlinked repository root
			// without resolving possibly deleted target paths on disk.
			for _, alias := range [][2]string{{cwd, physicalCwd}, {root, physicalRoot}} {
				if relative, ok := fsidentity.Within(alias[0], absolute, foldCase); ok {
					absolute = filepath.Join(alias[1], relative)
					break
				}
			}
		}
		relative, ok := fsidentity.Within(physicalRoot, absolute, foldCase)
		if !ok {
			relative, ok = throughRootAlias(physicalRoot, absolute, foldCase)
		}
		if !ok {
			return nil, fmt.Errorf("target is outside the Git repository: %s", path)
		}
		if relative == "." {
			relative = ""
		}
		result = append(result, target{path: filepath.ToSlash(relative), scanPath: path})
	}
	return result, nil
}

func within(root, path string) (string, bool) {
	relative, err := filepath.Rel(root, path)
	return relative, err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

// ignoresCase reports Git's core.ignorecase, which init and clone set from a
// probe of the checkout's filesystem.
func ignoresCase(root string) (bool, error) {
	output, err := runGit(root, "config", "--type=bool", "--default=false", "core.ignorecase")
	if err != nil {
		return false, fmt.Errorf("read Git core.ignorecase: %w", err)
	}
	return strings.TrimSpace(string(output)) == "true", nil
}

// treeTarget maps target to its spelling in tree. An exact entry always wins;
// with foldCase, a sole case variant is used and several are ambiguous.
func treeTarget(tree map[string]entry, t target, foldCase bool) (target, bool, error) {
	if _, ok := tree[t.path]; ok || !foldCase {
		return t, ok, nil
	}
	var matches []string
	for path := range tree {
		if strings.EqualFold(path, t.path) {
			matches = append(matches, path)
		}
	}
	switch len(matches) {
	case 0:
		return t, false, nil
	case 1:
		t.path = matches[0]
		return t, true, nil
	}
	sort.Strings(matches)
	return t, false, fmt.Errorf("target %s matches Git paths differing only in case: %s", t.scanPath, strings.Join(matches, ", "))
}

// Absolute configuration paths can use a different alias of the repository
// root (for example /var versus /private/var on macOS). Resolve only an alias
// of the entire repository, preserving every Git-relative component below it.
// Check parents first so a selected source symlink back to the root is still
// selected as that symlink, not silently widened to the entire repository.
func throughRootAlias(root, absolute string, foldCase bool) (string, bool) {
	isRoot := func(path string) bool {
		physical, err := filepath.EvalSymlinks(path)
		if err != nil {
			return false
		}
		relative, ok := fsidentity.Within(root, physical, foldCase)
		return ok && relative == "."
	}
	for ancestor := filepath.Dir(absolute); ; ancestor = filepath.Dir(ancestor) {
		if isRoot(ancestor) {
			relative, err := filepath.Rel(ancestor, absolute)
			return relative, err == nil
		}
		if filepath.Dir(ancestor) == ancestor {
			break
		}
	}
	if isRoot(absolute) {
		return ".", true
	}
	return "", false
}

func resolveRange(root, spec string) (string, string, error) {
	if spec == "" {
		return "", "", fmt.Errorf("Git revision range must not be empty")
	}
	left, right, mergeBase := spec, "HEAD", false
	if a, b, ok := strings.Cut(spec, "..."); ok {
		left, right, mergeBase = a, b, true
	} else if a, b, ok := strings.Cut(spec, ".."); ok {
		left, right = a, b
	}
	if strings.Contains(left, "..") || strings.Contains(right, "..") {
		return "", "", fmt.Errorf("invalid Git revision range %q", spec)
	}
	if left == "" {
		left = "HEAD"
	}
	if right == "" {
		right = "HEAD"
	}
	resolved := map[string]string{}
	resolve := func(revision string) (string, error) {
		if sha, ok := resolved[revision]; ok {
			return sha, nil
		}
		output, err := runGit(root, "--no-replace-objects", "rev-parse", "--verify", "--end-of-options", revision+"^{commit}")
		if err != nil {
			return "", fmt.Errorf("resolve Git revision %q: %w", revision, err)
		}
		sha := strings.TrimSuffix(string(output), "\n")
		if !validOID(sha) {
			return "", fmt.Errorf("Git returned an invalid commit ID for %q", revision)
		}
		resolved[revision] = sha
		return sha, nil
	}
	before, err := resolve(left)
	if err != nil {
		return "", "", err
	}
	after, err := resolve(right)
	if err != nil {
		return "", "", err
	}
	if mergeBase {
		output, err := runGit(root, "--no-replace-objects", "merge-base", "--all", before, after)
		if err != nil {
			return "", "", fmt.Errorf("find Git merge base for %q: %w", spec, err)
		}
		before = strings.TrimSuffix(string(output), "\n")
		if !validOID(before) {
			return "", "", fmt.Errorf("Git range %q does not have one unambiguous merge base", spec)
		}
	}
	return before, after, nil
}

func validOID(value string) bool {
	if len(value) != 40 && len(value) != 64 {
		return false
	}
	for _, c := range value {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func readTree(root, revision string) (map[string]entry, error) {
	output, err := runGit(root, "--no-replace-objects", "ls-tree", "-r", "-t", "-z", "--full-tree", revision)
	if err != nil {
		return nil, fmt.Errorf("read Git tree %s: %w", revision, err)
	}
	tree := map[string]entry{"": {mode: "040000", kind: "tree"}}
	for len(output) > 0 {
		record, rest, ok := bytes.Cut(output, []byte{0})
		if !ok {
			return nil, fmt.Errorf("invalid unterminated Git tree entry")
		}
		output = rest
		header, name, ok := bytes.Cut(record, []byte{'\t'})
		fields := bytes.Fields(header)
		if !ok || len(fields) != 3 || len(name) == 0 || !validOID(string(fields[2])) {
			return nil, fmt.Errorf("invalid Git tree entry %q", record)
		}
		tree[string(name)] = entry{mode: string(fields[0]), kind: string(fields[1]), oid: string(fields[2])}
	}
	return tree, nil
}

func supported(path string) bool {
	return langspec.ForSource(path) != nil
}

func selectFiles(root string, tree map[string]entry, targets []target, excludes []string) (selection, error) {
	selected := map[string]bool{}
	treePaths := make([]string, 0, len(tree))
	for path := range tree {
		treePaths = append(treePaths, path)
	}
	sort.Strings(treePaths)
	var roots []string
	for _, target := range targets {
		item, exists := tree[target.path]
		if !exists {
			continue
		}
		absolute := filepath.Join(root, filepath.FromSlash(target.path))
		if item.kind != "tree" {
			if item.mode != "100644" && item.mode != "100755" {
				return selection{}, fmt.Errorf("unsupported Git input %q (mode %s; symlinks and submodules are not supported)", target.scanPath, item.mode)
			}
			// Explicit _test.go files are valid targets, but never source inputs.
			if langspec.ForExtension(target.path) == nil {
				return selection{}, fmt.Errorf("target is not a supported source file or directory: %s", target.scanPath)
			}
			roots = append(roots, filepath.Dir(absolute))
			if supported(target.path) {
				selected[target.path] = true
			}
			continue
		}
		roots = append(roots, absolute)
		prefix := target.path
		if prefix != "" {
			prefix += "/"
		}
		// Decide src ancestry from the repository path, as the live scanner does.
		scope := scanner.NewScope(target.scanPath, excludes)
		scope.SourceAncestry(target.path)
		for _, path := range treePaths {
			child := tree[path]
			if path == target.path || !strings.HasPrefix(path, prefix) || child.kind == "tree" {
				continue
			}
			relative := filepath.FromSlash(strings.TrimPrefix(path, prefix))
			if scope.ExcludedPath(relative) {
				continue
			}
			ignored := false
			for directory := filepath.Dir(relative); directory != "."; directory = filepath.Dir(directory) {
				if scope.ExcludedDirectory(directory) {
					ignored = true
					break
				}
			}
			if ignored {
				continue
			}
			if child.kind == "commit" || supported(path) {
				if child.mode != "100644" && child.mode != "100755" {
					return selection{}, fmt.Errorf("unsupported Git input %q (mode %s; symlinks and submodules are not supported)", path, child.mode)
				}
				selected[path] = true
			}
		}
	}
	sort.Slice(roots, func(i, j int) bool {
		if len(roots[i]) != len(roots[j]) {
			return len(roots[i]) < len(roots[j])
		}
		return roots[i] < roots[j]
	})
	paths := make([]string, 0, len(selected))
	for path := range selected {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	result := selection{modules: map[string]string{}, pythonPaths: map[string]bool{}, csharpProjects: map[string]bool{}}
	// projects holds the slash-separated directories of the tree's C# project
	// files; it is built for the first selected C# file.
	var projects map[string]bool
	for _, path := range paths {
		absolute := filepath.Join(root, filepath.FromSlash(path))
		context := filepath.Dir(absolute)
		for _, candidate := range roots {
			if _, ok := within(candidate, absolute); ok {
				context = candidate
				break
			}
		}
		result.files = append(result.files, File{Path: absolute, Context: context})
		result.oids = append(result.oids, tree[path].oid)
		if langspec.ForExtension(path) == langspec.Go {
			for directory := filepath.Dir(filepath.FromSlash(path)); ; directory = filepath.Dir(directory) {
				modulePath := filepath.ToSlash(filepath.Join(directory, langspec.Go.ModuleFile))
				if module, ok := tree[modulePath]; ok {
					if module.mode != "100644" && module.mode != "100755" {
						return selection{}, fmt.Errorf("unsupported Git module file %q (mode %s)", modulePath, module.mode)
					}
					result.modules[filepath.Join(root, directory)] = module.oid
				}
				if directory == "." {
					break
				}
			}
		}
		if langspec.ForExtension(path) == langspec.TypeScript {
			if result.configs == nil {
				result.configs, result.tree = make(map[string]string), tree
			}
			for directory := filepath.Dir(filepath.FromSlash(path)); ; directory = filepath.Dir(directory) {
				for _, marker := range langspec.TypeScript.ProjectMarkers {
					markerPath := filepath.ToSlash(filepath.Join(directory, marker))
					if file, ok := tree[markerPath]; ok && file.kind == "blob" && (file.mode == "100644" || file.mode == "100755") {
						result.configs[filepath.Join(root, filepath.FromSlash(markerPath))] = file.oid
					}
				}
				if directory == "." {
					break
				}
			}
		}
		if langspec.ForExtension(path) == langspec.Python {
			// Module names depend on which ancestors hold __init__.py or a
			// project marker in this tree, never on the working tree.
			names := append([]string{"__init__.py"}, langspec.Python.ProjectMarkers...)
			for directory := filepath.Dir(filepath.FromSlash(path)); ; directory = filepath.Dir(directory) {
				for _, name := range names {
					candidate := filepath.Join(directory, name)
					if item, ok := tree[filepath.ToSlash(candidate)]; ok && item.kind == "blob" {
						result.pythonPaths[filepath.Join(root, candidate)] = true
					}
				}
				if directory == "." {
					break
				}
			}
		}
		if langspec.ForExtension(path) == langspec.CSharp {
			if projects == nil {
				projects = map[string]bool{}
				for candidate, item := range tree {
					if item.kind == "blob" && strings.HasSuffix(candidate, csharp.ProjectFileExtension) {
						directory := "."
						if slash := strings.LastIndexByte(candidate, '/'); slash >= 0 {
							directory = candidate[:slash]
						}
						projects[directory] = true
					}
				}
			}
			// The nearest project file in this tree delimits the compilation.
			for directory := filepath.Dir(filepath.FromSlash(path)); ; directory = filepath.Dir(directory) {
				if projects[filepath.ToSlash(directory)] {
					result.csharpProjects[filepath.Join(root, directory)] = true
					break
				}
				if directory == "." {
					break
				}
			}
		}
	}
	if result.configs != nil {
		// Bare imports resolve to the workspace packages of the commit, whose
		// build output maps back to source through the tsconfig beside them.
		for path, file := range tree {
			if file.kind != "blob" || (file.mode != "100644" && file.mode != "100755") || !typescript.IsWorkspaceManifest(path) {
				continue
			}
			result.configs[filepath.Join(root, filepath.FromSlash(path))] = file.oid
			config := strings.TrimSuffix(path, "package.json") + "tsconfig.json"
			if file, ok := tree[config]; ok && file.kind == "blob" && (file.mode == "100644" || file.mode == "100755") {
				result.configs[filepath.Join(root, filepath.FromSlash(config))] = file.oid
			}
		}
	}
	return result, nil
}

// snapshotFiles presents one commit's tree to TypeScript binding. Only the
// collected project markers, tsconfig files and package manifests have
// content.
type snapshotFiles struct {
	root    string
	tree    map[string]entry
	configs map[string][]byte
}

func (f snapshotFiles) IsFile(path string) bool {
	relative, ok := within(f.root, path)
	if !ok || relative == "." {
		return false
	}
	file, exists := f.tree[filepath.ToSlash(relative)]
	return exists && file.kind == "blob" && (file.mode == "100644" || file.mode == "100755")
}

func (f snapshotFiles) ReadFile(path string) ([]byte, bool) {
	content, ok := f.configs[path]
	return content, ok
}

func (f snapshotFiles) Boundary(string) string { return f.root }

// Manifests lists the collected package manifests below directory.
func (f snapshotFiles) Manifests(directory string) []string {
	var result []string
	for path := range f.configs {
		if relative, ok := within(directory, path); ok && typescript.IsWorkspaceManifest(filepath.ToSlash(relative)) && f.IsFile(path) {
			result = append(result, path)
		}
	}
	sort.Strings(result)
	return result
}

// readBlobs uses object IDs only, so newline/tab bytes in paths never enter the
// line-oriented batch protocol. Both snapshots share a single Git process and
// a single allocation for each distinct selected source/module blob.
func readBlobs(root string, needed map[string]bool) (map[string][]byte, error) {
	blobs := make(map[string][]byte, len(needed))
	if len(needed) == 0 {
		return blobs, nil
	}
	oids := make([]string, 0, len(needed))
	for oid := range needed {
		oids = append(oids, oid)
	}
	sort.Strings(oids)
	command := gitcmd.Command(root, "--no-replace-objects", "cat-file", "--batch")
	command.Stdin = strings.NewReader(strings.Join(oids, "\n") + "\n")
	var stderr bytes.Buffer
	command.Stderr = &stderr
	command.WaitDelay = time.Second
	stdout, err := command.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("open Git blob reader: %w", err)
	}
	if err := command.Start(); err != nil {
		return nil, fmt.Errorf("start Git blob reader: %w", err)
	}
	fail := func(err error) (map[string][]byte, error) {
		// Killing a Git launcher may leave its child writing to stdout.
		// Close our read end first so that writer can exit and close stderr.
		_ = stdout.Close()
		_ = command.Process.Kill()
		_ = command.Wait()
		return nil, fmt.Errorf("read Git blobs: %w", err)
	}
	reader := bufio.NewReader(stdout)
	for _, oid := range oids {
		header, err := reader.ReadString('\n')
		if err != nil {
			return fail(err)
		}
		fields := strings.Fields(header)
		if len(fields) != 3 || fields[0] != oid || fields[1] != "blob" {
			return fail(fmt.Errorf("unexpected object response %q", header))
		}
		size, err := strconv.ParseInt(fields[2], 10, 0)
		if err != nil || size < 0 {
			return fail(fmt.Errorf("invalid blob size %q", fields[2]))
		}
		if size > scanner.MaxSourceBytes {
			return fail(fmt.Errorf("Git blob %s exceeds the %d MiB limit", oid, scanner.MaxSourceBytes>>20))
		}
		content := make([]byte, int(size))
		if _, err := io.ReadFull(reader, content); err != nil {
			return fail(err)
		}
		terminator, err := reader.ReadByte()
		if err != nil || terminator != '\n' {
			return fail(fmt.Errorf("invalid blob terminator for %s", oid))
		}
		blobs[oid] = content
	}
	if err := command.Wait(); err != nil {
		return nil, fmt.Errorf("read Git blobs: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return blobs, nil
}

// BindContext applies snapshot module identities after parsing/cache retrieval.
// It is pure: no disk reads, current go.mod probing, or temporary extraction.
// An empty/malformed nearest module masks parent modules, like the Go parser.
// Python modules are named from the snapshot's own __init__.py and project
// marker files, searched up to the repository root, and C# compilations
// from the snapshot's own project files.
func (s Snapshot) BindContext(unit *model.SourceUnit) {
	if unit == nil {
		return
	}
	if unit.Language == langspec.TypeScript.Name {
		typescript.BindContext(unit, snapshotFiles{root: s.root, tree: s.tree, configs: s.configs}, s.workspace)
		return
	}
	if unit.Language == langspec.Python.Name {
		python.Bind(unit, func(path string) bool { return s.pythonPaths[path] }, s.root)
		return
	}
	unit.PackagePath = unit.Package.Name
	unit.PackageContext = ""
	if unit.Language == langspec.CSharp.Name {
		unit.PackageContext = csharp.ProjectDirectory(unit.Path, func(directory string) bool { return s.csharpProjects[directory] }, s.root)
	}
	if unit.Language == langspec.Go.Name {
		directory := filepath.Dir(unit.Path)
		unit.PackageContext = directory
		if _, ok := within(s.root, directory); s.root != "" && ok {
			for current := directory; ; current = filepath.Dir(current) {
				if module, exists := s.modules[current]; exists {
					if module != "" {
						relative, _ := filepath.Rel(current, directory)
						unit.PackagePath, unit.PackageContext = module, current
						if relative != "." {
							unit.PackagePath = strings.TrimSuffix(module, "/") + "/" + filepath.ToSlash(relative)
						}
					}
					break
				}
				if current == s.root {
					break
				}
			}
		}
	}
	// Every type takes the bound package, except in languages whose files
	// may declare several namespaces, where each type keeps its own.
	if spec := langspec.ByName(unit.Language); spec == nil || !spec.Namespaces {
		for i := range unit.Types {
			unit.Types[i].Package = unit.PackagePath
		}
	}
}

func runGit(root string, args ...string) ([]byte, error) {
	command := gitcmd.Command(root, args...)
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	if err := command.Run(); err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}
