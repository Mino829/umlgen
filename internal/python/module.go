package python

import (
	"path/filepath"
	"strings"

	"github.com/Mino829/umlgen/internal/language/langspec"
	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/scanner"
)

const packageMarker = "__init__.py"

// Module returns the dotted module name of the Python file path and the source
// root it is relative to, without importing anything. A file in a regular
// package (a directory with __init__.py) is named from the parent of its
// outermost enclosing package, the convention of pylint and mypy. Other files,
// including namespace packages, are named from the nearest ancestor holding a
// project marker (pyproject.toml, setup.py, setup.cfg), or from its src
// directory for files below it; without a marker, a file is a top-level
// module. exists reports whether a file exists; the marker search stops at
// boundary when it is not empty.
func Module(path string, exists func(string) bool, boundary string) (module, root string) {
	directory := filepath.Dir(path)
	root = directory
	if exists(filepath.Join(directory, packageMarker)) {
		outermost := directory
		for {
			parent := filepath.Dir(outermost)
			if parent == outermost || outermost == boundary || !exists(filepath.Join(parent, packageMarker)) {
				break
			}
			outermost = parent
		}
		root = filepath.Dir(outermost)
	} else if marked, ok := projectRoot(directory, exists, boundary); ok {
		root = marked
		if source := filepath.Join(marked, "src"); within(source, path) {
			root = source
		}
	}
	relative, err := filepath.Rel(root, path)
	if err != nil {
		relative = filepath.Base(path)
	}
	relative = strings.TrimSuffix(relative, filepath.Ext(relative))
	parts := strings.Split(filepath.ToSlash(relative), "/")
	if len(parts) > 1 && parts[len(parts)-1] == "__init__" {
		parts = parts[:len(parts)-1]
	}
	return strings.Join(parts, "."), root
}

func projectRoot(directory string, exists func(string) bool, boundary string) (string, bool) {
	for current := directory; ; current = filepath.Dir(current) {
		for _, marker := range langspec.Python.ProjectMarkers {
			if exists(filepath.Join(current, marker)) {
				return current, true
			}
		}
		if current == boundary || filepath.Dir(current) == current {
			return "", false
		}
	}
}

func within(root, path string) bool {
	relative, err := filepath.Rel(root, path)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

// DeclaredName returns the last segment of path's module name: the file name,
// or the package directory of an __init__.py. Python declares no module name,
// so it is always recoverable from the path.
func DeclaredName(path string) string {
	name := filepath.Base(path)
	name = strings.TrimSuffix(name, filepath.Ext(name))
	if name == "__init__" {
		return filepath.Base(filepath.Dir(path))
	}
	return name
}

// BindContext binds a file's declarations to the module named by its location
// in the working tree. Package and project markers are regular files, never
// symbolic links, searched up to the enclosing Git repository root, or up to
// root (the scan target directory) outside a repository, like the snapshot
// of a commit.
func BindContext(unit *model.SourceUnit, root string) {
	directory := filepath.Dir(unit.Path)
	boundary, ok := scanner.GitRoot(directory)
	if !ok {
		boundary = root
	}
	if boundary == "" || !within(boundary, directory) {
		boundary = directory
	}
	Bind(unit, scanner.IsRegularFile, boundary)
}

// Bind names unit's module from its path (see Module), stores it as the package
// of the unit and its types, and resolves relative imports against it. A
// relative import beyond the top-level package keeps its leading dots and so
// never resolves.
func Bind(unit *model.SourceUnit, exists func(string) bool, boundary string) {
	module, root := Module(unit.Path, exists, boundary)
	unit.Package.Name, unit.PackagePath, unit.PackageContext = module, module, root
	isPackage := filepath.Base(unit.Path) == packageMarker
	imports := make([]model.Import, len(unit.Imports))
	for i, imported := range unit.Imports {
		if name, ok := absoluteImport(imported.Name, module, isPackage); ok {
			imported.Name = name
		}
		imports[i] = imported
	}
	unit.Imports = imports
	for i := range unit.Types {
		unit.Types[i].Package = module
		unit.Types[i].Imports = imports
	}
}

func absoluteImport(name, module string, isPackage bool) (string, bool) {
	dots := len(name) - len(strings.TrimLeft(name, "."))
	if dots == 0 {
		return name, true
	}
	base := module
	if !isPackage {
		base = parentModule(module)
	}
	for range dots - 1 {
		if base == "" {
			return "", false
		}
		base = parentModule(base)
	}
	if base == "" {
		return "", false
	}
	if rest := name[dots:]; rest != "" {
		return base + "." + rest, true
	}
	return base, true
}

func parentModule(module string) string {
	if dot := strings.LastIndexByte(module, '.'); dot >= 0 {
		return module[:dot]
	}
	return ""
}
