package typescript

import (
	"slices"
	"sort"
	"strings"

	"github.com/Mino829/umlgen/internal/language/langspec"
	"github.com/Mino829/umlgen/internal/model"
)

// maxAliasDepth bounds resolution through chains of plain type aliases.
const maxAliasDepth = 16

// binding is what one name denotes: a declaration (qualified name and its
// file), a module namespace, or a symbol of a module outside the project.
type binding struct {
	name, path string
	namespace  *model.SourceUnit
	external   string // module specifier
	symbol     string
}

func (b binding) found() bool {
	return b.name != "" || b.namespace != nil || b.external != ""
}

type linker struct {
	files     map[string]*model.SourceUnit
	exports   map[*model.SourceUnit]map[string]binding
	resolving map[*model.SourceUnit]bool
}

// Link binds the names each bound TypeScript unit imports across units, which
// must be from one snapshot. It replaces every type's Imports with resolved
// bindings (see model.Import.Path): named, default and namespace imports,
// re-exports (export { X } from, export * from) and plain type aliases
// (type X = Y). Units' own Imports are kept for package dependencies. Names a
// unit cannot bind, ambiguous export * names and modules outside the units
// get no binding; nothing is guessed from same-directory declarations.
func Link(units []*model.SourceUnit) {
	l := &linker{
		files:     make(map[string]*model.SourceUnit, len(units)),
		exports:   make(map[*model.SourceUnit]map[string]binding),
		resolving: make(map[*model.SourceUnit]bool),
	}
	for _, unit := range units {
		if unit != nil && unit.Language == langspec.TypeScript.Name {
			l.files[unit.Path] = unit
		}
	}
	for _, unit := range units {
		if unit == nil || unit.Language != langspec.TypeScript.Name {
			continue
		}
		bindings := l.bindings(unit)
		for i := range unit.Types {
			unit.Types[i].Imports = bindings
		}
	}
}

// Lookup returns the unit among files that path names; an extensionless path
// (a module that was missing when bound) tries TypeScript's candidates.
func Lookup(files map[string]*model.SourceUnit, path string) *model.SourceUnit {
	if unit, ok := files[path]; ok || path == "" {
		return unit
	}
	if extension(path) == "" {
		for _, candidate := range Candidates(path) {
			if unit, ok := files[candidate]; ok {
				return unit
			}
		}
	}
	return nil
}

func (l *linker) bindings(unit *model.SourceUnit) []model.Import {
	var result []model.Import
	add := func(alias string, b binding, span model.SourceSpan) {
		switch {
		case b.name != "":
			result = append(result, model.Import{Alias: alias, Name: b.name, Path: b.path, Span: span})
		case b.external != "":
			result = append(result, model.Import{Alias: alias, Name: b.external, Symbol: b.symbol, Wildcard: b.symbol == "", Span: span})
		}
	}
	for _, imported := range unit.Imports {
		if imported.Export || imported.Alias == "" {
			continue
		}
		b := l.follow(l.imported(unit, imported), 0)
		if b.namespace == nil {
			add(imported.Alias, b, imported.Span)
			continue
		}
		exports := l.exportsOf(b.namespace)
		for _, name := range sortedKeys(exports) {
			add(imported.Alias+"."+name, l.follow(exports[name], 0), imported.Span)
		}
	}
	for _, typ := range unit.Types {
		if typ.Kind == model.Alias {
			add(strings.Join(append(slices.Clone(typ.Enclosing), typ.Name), "."), l.follow(binding{name: typ.QualifiedName(), path: unit.Path}, 0), model.SourceSpan{})
		}
	}
	return result
}

func sortedKeys(m map[string]binding) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// imported binds one import or re-export entry.
func (l *linker) imported(unit *model.SourceUnit, imported model.Import) binding {
	if imported.Path == "" {
		return binding{external: imported.Name, symbol: imported.Symbol}
	}
	target := Lookup(l.files, imported.Path)
	if target == nil {
		return binding{}
	}
	if imported.Wildcard {
		return binding{namespace: target}
	}
	return l.exportsOf(target)[imported.Symbol]
}

// local binds a name in unit's top-level scope: a declaration, then an import.
func (l *linker) local(unit *model.SourceUnit, name string) binding {
	for _, typ := range unit.Types {
		if len(typ.Enclosing) == 0 && typ.Name == name {
			return binding{name: typ.QualifiedName(), path: unit.Path}
		}
	}
	for _, imported := range unit.Imports {
		if !imported.Export && imported.Alias == name {
			return l.imported(unit, imported)
		}
	}
	return binding{}
}

// reference binds a possibly dotted type reference written in unit.
func (l *linker) reference(unit *model.SourceUnit, text string) binding {
	text = strings.TrimSpace(text)
	if generic := strings.IndexByte(text, '<'); generic >= 0 {
		text = strings.TrimSpace(text[:generic])
	}
	for _, typ := range unit.Types {
		if strings.Join(append(slices.Clone(typ.Enclosing), typ.Name), ".") == text {
			return binding{name: typ.QualifiedName(), path: unit.Path}
		}
	}
	head, rest, dotted := strings.Cut(text, ".")
	b := l.local(unit, head)
	for dotted && b.found() {
		var name string
		name, rest, dotted = strings.Cut(rest, ".")
		switch {
		case b.namespace != nil:
			b = l.exportsOf(b.namespace)[name]
		case b.external != "":
			if b.symbol != "" && b.symbol != "default" {
				name = b.symbol + "." + name
			}
			b.symbol = name
		default:
			return binding{}
		}
	}
	return b
}

// follow resolves a binding to a type alias through its plain target.
func (l *linker) follow(b binding, depth int) binding {
	if b.name == "" || depth > maxAliasDepth {
		return b
	}
	unit := l.files[b.path]
	if unit == nil {
		return b
	}
	for _, typ := range unit.Types {
		if typ.Kind != model.Alias || typ.QualifiedName() != b.name {
			continue
		}
		if len(typ.Extends) == 0 {
			// An alias of a structural type is not a class declaration.
			return binding{}
		}
		return l.follow(l.reference(unit, typ.Extends[0].Name), depth+1)
	}
	return b
}

// exportsOf returns unit's module exports. Explicit exports win over export *;
// a name two export * declarations bind differently is ambiguous and omitted,
// as in TypeScript. Cyclic export * contributes nothing.
func (l *linker) exportsOf(unit *model.SourceUnit) map[string]binding {
	if exports, ok := l.exports[unit]; ok {
		return exports
	}
	if l.resolving[unit] {
		return nil
	}
	l.resolving[unit] = true
	defer delete(l.resolving, unit)
	exports := make(map[string]binding)
	for _, typ := range unit.Types {
		if len(typ.Enclosing) == 0 && typ.Visibility == model.Public {
			exports[typ.Name] = binding{name: typ.QualifiedName(), path: unit.Path}
		}
	}
	var stars []model.Import
	for _, entry := range unit.Imports {
		switch {
		case !entry.Export:
		case entry.Name == "":
			// export { Local as Alias } and export default Local.
			if b := l.local(unit, entry.Symbol); b.found() {
				exports[entry.Alias] = b
			}
		case entry.Wildcard && entry.Alias == "":
			stars = append(stars, entry)
		case entry.Wildcard:
			if b := l.imported(unit, model.Import{Path: entry.Path, Name: entry.Name, Wildcard: true}); b.found() {
				exports[entry.Alias] = b
			}
		default:
			if b := l.imported(unit, entry); b.found() {
				exports[entry.Alias] = b
			}
		}
	}
	starred := make(map[string]binding)
	ambiguous := make(map[string]bool)
	for _, entry := range stars {
		target := Lookup(l.files, entry.Path)
		if target == nil {
			continue
		}
		for name, b := range l.exportsOf(target) {
			if name == "default" {
				continue
			}
			if previous, ok := starred[name]; ok && previous != b {
				ambiguous[name] = true
			}
			starred[name] = b
		}
	}
	for name, b := range starred {
		if _, explicit := exports[name]; !explicit && !ambiguous[name] {
			exports[name] = b
		}
	}
	if !cyclic(l.resolving, unit) {
		l.exports[unit] = exports
	}
	return exports
}

// cyclic reports whether another unit is still being resolved, in which case
// unit's exports may lack names from the cycle and are not memoized.
func cyclic(resolving map[*model.SourceUnit]bool, unit *model.SourceUnit) bool {
	for other := range resolving {
		if other != unit {
			return true
		}
	}
	return false
}
