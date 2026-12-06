package python

import (
	"slices"
	"strings"

	"github.com/Mino829/umlgen/internal/model"
)

// maxLinkDepth bounds the chains of re-exports and aliases Link follows, so
// modules that import each other in a cycle terminate.
const maxLinkDepth = 16

// Link binds the imports of the types of bound units through the modules
// they import from, as Python binds names at run time: an imported name that
// an analysed module binds by an import of its own (a re-export such as
// "from .v2 import Model as Model", or one of its "from x import *") is
// replaced by the name that import binds, an analysed declaration or an
// external name, and a type alias whose target is a class stands for the
// class. Each module's own aliases of classes become bindings of its types
// too. A unit's Imports stay as written: they are the module's dependencies.
func Link(units []*model.SourceUnit) {
	l := linker{modules: make(map[string][]*model.SourceUnit), declared: make(map[*model.SourceUnit]map[string]model.Type)}
	for _, unit := range units {
		l.modules[unit.Package.Name] = append(l.modules[unit.Package.Name], unit)
		declared := make(map[string]model.Type, len(unit.Types))
		for _, typ := range unit.Types {
			declared[typ.QualifiedName()] = typ
		}
		l.declared[unit] = declared
	}
	for _, unit := range units {
		if len(unit.Types) == 0 {
			continue
		}
		var imports []model.Import
		for n, imported := range unit.Imports {
			if imported.Name == "" || strings.HasPrefix(imported.Name, ".") {
				continue
			}
			if imported.Wildcard {
				if source, _ := l.module(unit.PackageContext, imported.Name); source != nil {
					if imports == nil {
						imports = slices.Clone(unit.Imports)
					}
					imports[n].PythonStar = l.starBindings(source)
				}
				continue
			}
			name := l.follow(unit.PackageContext, imported.Name, 0)
			if name == imported.Name {
				continue
			}
			if imports == nil {
				imports = slices.Clone(unit.Imports)
			}
			if imported.Alias == "" && lastSegment(name) != lastSegment(imported.Name) {
				// The import binds its own last segment, not the target's.
				imports[n].Alias = lastSegment(imported.Name)
			}
			imports[n].Name = name
		}
		for _, typ := range unit.Types {
			if typ.Kind != model.Alias || len(typ.Extends) == 0 {
				continue
			}
			if class := l.follow(unit.PackageContext, typ.QualifiedName(), 0); class != typ.QualifiedName() {
				if imports == nil {
					imports = slices.Clone(unit.Imports)
				}
				imports = append(imports, model.Import{Name: class, Alias: typ.Name})
			}
		}
		if imports != nil {
			for i := range unit.Types {
				unit.Types[i].Imports = imports
			}
		}
	}
}

type linker struct {
	// modules holds the units of each module name, from every context.
	modules map[string][]*model.SourceUnit
	// declared holds each unit's declarations by qualified name.
	declared map[*model.SourceUnit]map[string]model.Type
	stars    map[*model.SourceUnit]*model.PythonStarImport
}

func (l *linker) starBindings(unit *model.SourceUnit) *model.PythonStarImport {
	if star := l.stars[unit]; star != nil {
		return star
	}
	star := &model.PythonStarImport{Bindings: make(map[string]string, len(unit.PythonAll))}
	bind := func(name string) {
		candidate := unit.Package.Name + "." + name
		target := l.follow(unit.PackageContext, candidate, 0)
		if _, declared := l.declared[unit][candidate]; target != candidate || declared {
			star.Bindings[name] = target
		} else if _, analysed := l.module(unit.PackageContext, target); analysed {
			star.Bindings[name] = target
		}
	}
	if unit.PythonAll != nil {
		for _, name := range unit.PythonAll {
			bind(name)
		}
	} else {
		names := make(map[string]bool)
		l.collectExportNames(unit, names, make(map[*model.SourceUnit]bool))
		for name := range names {
			if exportsName(unit, name) {
				bind(name)
			}
		}
	}
	if l.stars == nil {
		l.stars = make(map[*model.SourceUnit]*model.PythonStarImport)
	}
	l.stars[unit] = star
	return star
}

// collectExportNames gathers possible bindings; follow checks each re-export along its path.
func (l *linker) collectExportNames(unit *model.SourceUnit, names map[string]bool, seen map[*model.SourceUnit]bool) {
	if seen[unit] {
		return
	}
	seen[unit] = true
	if unit.PythonAll != nil {
		for _, name := range unit.PythonAll {
			names[name] = true
		}
		return
	}
	for _, typ := range unit.Types {
		if len(typ.Enclosing) == 0 && exportsName(unit, typ.Name) {
			names[typ.Name] = true
		}
	}
	for _, imported := range unit.Imports {
		if imported.Wildcard {
			if source, _ := l.module(unit.PackageContext, imported.Name); source != nil {
				l.collectExportNames(source, names, seen)
			}
		} else if name := boundName(imported); name != "" && exportsName(unit, name) {
			names[name] = true
		}
	}
}

func exportsName(unit *model.SourceUnit, name string) bool {
	if unit.PythonAll != nil {
		return slices.Contains(unit.PythonAll, name)
	}
	return !strings.HasPrefix(name, "_")
}

// module returns the unit of the analysed module name, preferring context,
// and whether the name is analysed at all; the unit is nil when several
// contexts declare the module and none is context.
func (l *linker) module(context, name string) (*model.SourceUnit, bool) {
	units := l.modules[name]
	if len(units) == 1 {
		return units[0], true
	}
	var found *model.SourceUnit
	for _, unit := range units {
		if unit.PackageContext == context {
			if found != nil {
				return nil, true
			}
			found = unit
		}
	}
	return found, len(units) != 0
}

// follow returns the name that the fully qualified name denotes: a module or
// a declaration as is, a type alias the class its target resolves to, and a
// name an analysed module binds by an import what that import binds. Names
// that nothing analysed binds are returned as is.
func (l *linker) follow(context, name string, depth int) string {
	if depth > maxLinkDepth {
		return name
	}
	for module := name; module != ""; module = parentModule(module) {
		unit, analysed := l.module(context, module)
		if !analysed {
			continue
		}
		if unit == nil || module == name {
			return name
		}
		member := name[len(module)+1:]
		if typ, ok := l.declared[unit][name]; ok {
			if typ.Kind == model.Alias && len(typ.Extends) != 0 {
				target := l.follow(unit.PackageContext, module+"."+typ.Extends[0].Name, depth+1)
				if class, ok := l.declaration(unit.PackageContext, target); ok && class.Kind != model.Alias {
					return target
				}
			}
			return name
		}
		head, rest, _ := strings.Cut(member, ".")
		if rest != "" {
			rest = "." + rest
		}
		for _, imported := range unit.Imports {
			if imported.Wildcard || boundName(imported) != head {
				continue
			}
			if imported.Name == "" || strings.HasPrefix(imported.Name, ".") {
				return name
			}
			return l.follow(unit.PackageContext, imported.Name+rest, depth+1)
		}
		for _, imported := range unit.Imports {
			if !imported.Wildcard {
				continue
			}
			source, _ := l.module(unit.PackageContext, imported.Name)
			if source == nil || !exportsName(source, head) {
				continue
			}
			candidate := imported.Name + "." + member
			if target := l.follow(unit.PackageContext, candidate, depth+1); target != candidate {
				return target
			} else if _, ok := l.declaration(unit.PackageContext, candidate); ok {
				return candidate
			}
		}
		return name
	}
	return name
}

// declaration returns the analysed declaration of a qualified name.
func (l *linker) declaration(context, name string) (model.Type, bool) {
	for module := parentModule(name); module != ""; module = parentModule(module) {
		if unit, analysed := l.module(context, module); analysed {
			typ, ok := l.declared[unit][name]
			return typ, ok
		}
	}
	return model.Type{}, false
}

// boundName returns the name bound by a non-wildcard import. The syntax model
// spells "import a.b" like "from a import b"; both bind b here.
func boundName(imported model.Import) string {
	if imported.Alias != "" {
		return imported.Alias
	}
	return lastSegment(imported.Name)
}
