package typescript

import (
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/Mino829/umlgen/internal/language/langspec"
	"github.com/Mino829/umlgen/internal/model"
)

// maxAliasDepth bounds resolution through chains of plain type aliases.
const maxAliasDepth = 16

// maxCycleRounds bounds the passes over modules that import each other in a
// cycle. A name needs one more pass for every import, on its way to a module,
// that points back at an earlier module of the cycle; names that would need
// more stay unbound.
const maxCycleRounds = 32

// binding is what one name denotes: a declaration (qualified name and its
// file), a module namespace, or a symbol of a module outside the project.
// scope names a namespace declared in the file at path (dotted); a class and a
// namespace of one name merge, so name and scope may both be set.
type binding struct {
	name, path string
	scope      string
	namespace  *model.SourceUnit
	external   string // module specifier
	symbol     string
}

func (b binding) found() bool {
	return b.name != "" || b.scope != "" || b.namespace != nil || b.external != ""
}

type linker struct {
	files   map[string]*model.SourceUnit
	exports map[*model.SourceUnit]map[string]binding
}

// Link binds the names each bound TypeScript unit imports across units, which
// must be from one snapshot. It replaces every type's Imports with resolved
// bindings (see model.Import.Path): named, default and namespace imports,
// re-exports (export { X } from, export * from), plain type aliases
// (type X = Y), the dotted members of exported namespaces (NS.Inner) and the
// members of enums (E.Member), which denote their enum. Units' own Imports
// are kept for package dependencies. Names a
// unit cannot bind, ambiguous export * names and modules outside the units
// get no binding; nothing is guessed from same-directory declarations.
// Modules that re-export each other in a cycle export the names of the cycle.
func Link(units []*model.SourceUnit) {
	l := newLinker(units)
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

// newLinker indexes the TypeScript units by path and computes their module
// exports.
func newLinker(units []*model.SourceUnit) *linker {
	l := &linker{
		files:   make(map[string]*model.SourceUnit, len(units)),
		exports: make(map[*model.SourceUnit]map[string]binding, len(units)),
	}
	for _, unit := range units {
		if unit != nil && unit.Language == langspec.TypeScript.Name {
			l.files[unit.Path] = unit
		}
	}
	l.resolveExports(units)
	return l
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
	// members binds each member of the enum b names, as alias.Member.
	members := func(alias string, b binding, span model.SourceSpan) {
		if typ, ok := l.declaration(b); ok && typ.Kind == model.Enum {
			for _, value := range typ.EnumValues {
				result = append(result, model.Import{Alias: alias + "." + value, Name: b.name, Path: b.path, Span: span})
			}
		}
	}
	leaf := func(alias string, b binding, span model.SourceSpan) {
		switch {
		case b.name != "":
			result = append(result, model.Import{Alias: alias, Name: b.name, Path: b.path, Span: span})
			members(alias, b, span)
		case b.external != "":
			result = append(result, model.Import{Alias: alias, Name: b.external, Symbol: b.symbol, Wildcard: b.symbol == "", Span: span})
		}
	}
	// A namespace binds every declaration below it by its dotted path. Its
	// aliases are followed once, never expanded, so the walk always ends.
	add := func(alias string, b binding, span model.SourceSpan) {
		leaf(alias, b, span)
		if b.scope == "" {
			return
		}
		for _, typ := range l.files[b.path].Types {
			if path := strings.Join(append(slices.Clone(typ.Enclosing), typ.Name), "."); strings.HasPrefix(path, b.scope+".") {
				leaf(alias+path[len(b.scope):], l.follow(binding{name: typ.QualifiedName(), path: b.path}, 0), span)
			}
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
	// The file's own aliases and enum members are bound by their dotted path
	// from the top level, which a reference reaches from its namespace.
	for _, typ := range unit.Types {
		path := strings.Join(append(slices.Clone(typ.Enclosing), typ.Name), ".")
		switch typ.Kind {
		case model.Alias:
			add(path, l.follow(binding{name: typ.QualifiedName(), path: unit.Path}, 0), model.SourceSpan{})
		case model.Enum:
			members(path, binding{name: typ.QualifiedName(), path: unit.Path}, model.SourceSpan{})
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

// local binds a name written in scope (the enclosing namespaces) of unit: a
// declaration of the innermost namespace that has one, then of the top
// level, then an import.
func (l *linker) local(unit *model.SourceUnit, scope []string, name string) binding {
	for depth := len(scope); depth >= 0; depth-- {
		if b := l.member(unit, strings.Join(scope[:depth], "."), name); b.found() {
			return b
		}
	}
	for _, imported := range unit.Imports {
		if !imported.Export && imported.Alias == name {
			return l.imported(unit, imported)
		}
	}
	return binding{}
}

// member binds name declared directly in namespace scope of unit ("" is the
// top level): a type, a namespace below scope, or both when they merge.
// Namespace members need not be exported: code reaching an unexported one
// does not compile, and an ambient namespace exports every member.
func (l *linker) member(unit *model.SourceUnit, scope, name string) binding {
	nested := name
	if scope != "" {
		nested = scope + "." + name
	}
	var b binding
	for _, typ := range unit.Types {
		enclosing := strings.Join(typ.Enclosing, ".")
		if enclosing == scope && typ.Name == name {
			b.name, b.path = typ.QualifiedName(), unit.Path
		}
		if enclosing == nested || strings.HasPrefix(enclosing, nested+".") {
			b.scope, b.path = nested, unit.Path
		}
	}
	return b
}

// reference binds a possibly dotted type reference written in scope of unit.
// A member of an enum (E.Member) binds the enum.
func (l *linker) reference(unit *model.SourceUnit, scope []string, text string) binding {
	text = strings.TrimSpace(text)
	if generic := strings.IndexByte(text, '<'); generic >= 0 {
		text = strings.TrimSpace(text[:generic])
	}
	head, rest, dotted := strings.Cut(text, ".")
	b := l.local(unit, scope, head)
	for dotted && b.found() {
		var name string
		name, rest, dotted = strings.Cut(rest, ".")
		switch {
		case l.enumMember(b, name):
			if dotted {
				return binding{}
			}
			return binding{name: b.name, path: b.path}
		case b.namespace != nil:
			b = l.exportsOf(b.namespace)[name]
		case b.scope != "":
			b = l.member(l.files[b.path], b.scope, name)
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

// declaration returns the type of the project that b names.
func (l *linker) declaration(b binding) (model.Type, bool) {
	if unit := l.files[b.path]; unit != nil && b.name != "" {
		for _, typ := range unit.Types {
			if typ.QualifiedName() == b.name {
				return typ, true
			}
		}
	}
	return model.Type{}, false
}

// enumMember reports whether b names an enum declaring member.
func (l *linker) enumMember(b binding, member string) bool {
	typ, ok := l.declaration(b)
	return ok && typ.Kind == model.Enum && slices.Contains(typ.EnumValues, member)
}

// follow resolves a binding to a type alias through its plain target, which
// is resolved in the alias's own namespace. An alias of a structural type
// (a union, object or primitive type) or of a name nothing binds denotes
// itself: no class declaration, yet a known declaration of the project.
func (l *linker) follow(b binding, depth int) binding {
	if depth > maxAliasDepth {
		return b
	}
	typ, ok := l.declaration(b)
	if !ok || typ.Kind != model.Alias || len(typ.Extends) == 0 {
		return b
	}
	if target := l.follow(l.reference(l.files[b.path], typ.Enclosing, typ.Extends[0].Name), depth+1); target.found() {
		return target
	}
	return b
}

// exportsOf returns unit's module exports, which resolveExports computed.
func (l *linker) exportsOf(unit *model.SourceUnit) map[string]binding {
	return l.exports[unit]
}

// resolveExports computes the module exports of every unit once. Units are
// grouped into the strongly connected components of the import graph and
// handled dependencies first, so the cost stays proportional to the imports
// however many paths lead to a module. Modules that import each other in a
// cycle start without exports and are recomputed until none changes.
func (l *linker) resolveExports(units []*model.SourceUnit) {
	type state struct {
		index, low int
		stacked    bool
	}
	states := make(map[*model.SourceUnit]*state, len(l.files))
	var stack []*model.SourceUnit
	var visit func(unit *model.SourceUnit) *state
	visit = func(unit *model.SourceUnit) *state {
		current := &state{index: len(states), low: len(states), stacked: true}
		states[unit] = current
		stack = append(stack, unit)
		cyclic := false
		for _, imported := range unit.Imports {
			target := Lookup(l.files, imported.Path)
			if target == nil {
				continue
			}
			cyclic = cyclic || target == unit
			if next, seen := states[target]; !seen {
				current.low = min(current.low, visit(target).low)
			} else if next.stacked {
				current.low = min(current.low, next.index)
			}
		}
		if current.low != current.index {
			return current
		}
		first := len(stack) - 1
		for stack[first] != unit {
			first--
		}
		// Members were pushed importers first; reversing them computes most
		// imports before their importers.
		members := slices.Clone(stack[first:])
		slices.Reverse(members)
		stack = stack[:first]
		for _, member := range members {
			states[member].stacked = false
		}
		if len(members) == 1 && !cyclic {
			l.exports[unit] = l.moduleExports(unit)
			return current
		}
		for _, member := range members {
			l.exports[member] = map[string]binding{}
		}
		for changed, round := true, 0; changed && round < maxCycleRounds; round++ {
			changed = false
			for _, member := range members {
				if exports := l.moduleExports(member); !maps.Equal(exports, l.exports[member]) {
					l.exports[member], changed = exports, true
				}
			}
		}
		return current
	}
	for _, unit := range units {
		if unit != nil && l.files[unit.Path] == unit && states[unit] == nil {
			visit(unit)
		}
	}
}

// moduleExports returns unit's exports from the exports known for the modules
// it imports. Explicit exports win over export *; a name two export *
// declarations bind differently is ambiguous and omitted, as in TypeScript.
func (l *linker) moduleExports(unit *model.SourceUnit) map[string]binding {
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
			if b := l.local(unit, nil, entry.Symbol); b.found() {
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
	return exports
}
