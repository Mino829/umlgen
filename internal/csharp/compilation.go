package csharp

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Mino829/umlgen/internal/language/langspec"
	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/scanner"
)

// ProjectFileExtension names the MSBuild project files whose directories
// delimit C# compilations.
const ProjectFileExtension = ".csproj"

// ProjectDirectory returns the directory of the C# project whose compilation
// holds the file at path: the nearest ancestor directory, the file's own
// included, for which hasProject reports a project file, searched up to
// boundary. An SDK-style project compiles the files below its directory, so
// this is the project that compiles the file unless the project file says
// otherwise, which is never read. It is "" when no project file is found.
func ProjectDirectory(path string, hasProject func(directory string) bool, boundary string) string {
	for directory := filepath.Dir(path); ; directory = filepath.Dir(directory) {
		if hasProject(directory) {
			return directory
		}
		if directory == boundary || directory == filepath.Dir(directory) {
			return ""
		}
	}
}

// BindContext stores the project directory of a working-tree file in
// unit.PackageContext (see Link), searched up to the enclosing Git
// repository root, or up to root outside a repository.
func BindContext(unit *model.SourceUnit, root string) {
	directory := filepath.Dir(unit.Path)
	boundary, ok := scanner.GitRoot(directory)
	if !ok {
		boundary = root
	}
	if boundary == "" || !within(boundary, directory) {
		boundary = directory
	}
	unit.PackageContext = ProjectDirectory(unit.Path, hasProjectFile, boundary)
}

// hasProjectFile reports whether directory holds a regular *.csproj file.
func hasProjectFile(directory string) bool {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(entries, func(entry os.DirEntry) bool {
		return entry.Type().IsRegular() && strings.HasSuffix(entry.Name(), ProjectFileExtension)
	})
}

func within(root, path string) bool {
	relative, err := filepath.Rel(root, path)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

// Link applies each global using directive to every C# unit of its
// compilation, the units sharing a bound project directory
// (SourceUnit.PackageContext); units without a project file form one
// compilation. A global using directive acts as a compilation-unit level
// using directive of every file, so each unit's Imports, and its types', are
// its own directives other than global ones followed by every global
// directive of the compilation in unit order; equal directives are kept once
// and a repeated Link changes nothing. Import slices are replaced, never
// appended to in place, as they may be shared with cached units.
func Link(units []*model.SourceUnit) {
	globals := make(map[string][]model.Import)
	for _, unit := range units {
		if unit == nil || unit.Language != langspec.CSharp.Name {
			continue
		}
		for _, imported := range unit.Imports {
			if imported.Global && !slices.Contains(globals[unit.PackageContext], imported) {
				globals[unit.PackageContext] = append(globals[unit.PackageContext], imported)
			}
		}
	}
	for _, unit := range units {
		if unit == nil || unit.Language != langspec.CSharp.Name {
			continue
		}
		compilation := globals[unit.PackageContext]
		if len(compilation) == 0 {
			continue
		}
		imports := make([]model.Import, 0, len(unit.Imports)+len(compilation))
		for _, imported := range unit.Imports {
			if !imported.Global {
				imports = append(imports, imported)
			}
		}
		imports = append(imports, compilation...)
		unit.Imports = imports
		for i := range unit.Types {
			unit.Types[i].Imports = imports
		}
	}
}
