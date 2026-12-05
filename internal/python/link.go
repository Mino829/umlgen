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
			if imported.Wildcard || imported.Name == "" || strings.HasPrefix(imported.Name, ".") {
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
			if imported.Wildcard || !binds(imported, head) {
				continue
			}
			if imported.Name == "" || strings.HasPrefix(imported.Name, ".") {
				return name
			}
			return l.follow(unit.PackageContext, imported.Name+rest, depth+1)
		}
		if strings.HasPrefix(head, "_") {
			// A star import binds no private name without __all__.
			return name
		}
		for _, imported := range unit.Imports {
			if _, analysed := l.module(unit.PackageContext, imported.Name); !imported.Wildcard || !analysed {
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

// binds reports whether a module-level import binds name: "from m import X"
// and "import X" bind X, "from m import Y as X" and "import m as X" bind X.
// The syntax model spells "import a.b" like "from a import b"; both bind b
// here, as class relations resolve them.
func binds(imported model.Import, name string) bool {
	if imported.Alias != "" {
		return imported.Alias == name
	}
	return lastSegment(imported.Name) == name
}
