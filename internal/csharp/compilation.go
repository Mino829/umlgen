package csharp

import (
	"slices"

	"github.com/Mino829/umlgen/internal/language/langspec"
	"github.com/Mino829/umlgen/internal/model"
)

// Link applies project-supplied imports and the source global usings from each
// compilation a unit belongs to. Only source directives contribute globals:
// a linked file must not forward its received imports to its other projects.
func Link(units []*model.SourceUnit) {
	globals := make(map[string][]model.Import)
	addGlobal := func(project string, imported model.Import) {
		if !slices.Contains(globals[project], imported) {
			globals[project] = append(globals[project], imported)
		}
	}
	for _, unit := range units {
		if unit == nil || unit.Language != langspec.CSharp.Name {
			continue
		}
		if unit.UnlinkedImports == nil {
			unit.UnlinkedImports = unit.Imports
			if unit.UnlinkedImports == nil {
				unit.UnlinkedImports = []model.Import{}
			}
		}
		for _, imported := range unit.UnlinkedImports {
			if !imported.Global {
				continue
			}
			if len(unit.Compilations) == 0 {
				addGlobal(unit.PackageContext, imported)
			}
			for _, project := range unit.Compilations {
				addGlobal(project.Path, imported)
			}
		}
	}
	for _, unit := range units {
		if unit == nil || unit.Language != langspec.CSharp.Name {
			continue
		}
		imports := slices.Clip(unit.UnlinkedImports)
		add := func(directives []model.Import) {
			for _, imported := range directives {
				if !slices.Contains(imports, imported) {
					imports = append(imports, imported)
				}
			}
		}
		if len(unit.Compilations) == 0 {
			add(globals[unit.PackageContext])
		}
		for _, project := range unit.Compilations {
			add(globals[project.Path])
			add(project.Imports)
		}
		if !slices.Equal(imports, unit.Imports) {
			unit.Imports = imports
			for i := range unit.Types {
				unit.Types[i].Imports = imports
			}
		}
	}
}
