package kotlin

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/relations"
)

// Link resolves callable initializers against the analysed source signatures.
// Top-level functions participate in lookup without becoming diagram members.
func Link(units []*model.SourceUnit) {
	var size int
	var needed, partial bool
	for _, unit := range units {
		size += len(unit.Types)
		for _, owner := range unit.Types {
			partial = partial || owner.Partial
			needed = needed || slices.ContainsFunc(owner.Fields, func(field model.Field) bool { return field.InitializerCall != nil })
		}
	}
	if !needed {
		return
	}
	types := make([]model.Type, 0, size)
	lookup := callableIndex{
		top: make(map[string][]callable), imports: make(map[string][]model.Import), companions: make(map[string]model.Type),
	}
	for _, unit := range units {
		types = append(types, unit.Types...)
		if unit.Language != "kotlin" {
			continue
		}
		lookup.imports[unit.Path] = unit.Imports
		scope := model.Type{Package: unit.Package.Name, Source: unit.Path, Imports: unit.Imports}
		for _, method := range unit.KotlinFunctions {
			key := qualify(scope.Package, method.Name)
			lookup.top[key] = append(lookup.top[key], callable{scope, method})
		}
		for _, owner := range unit.Types {
			if slices.Contains(owner.Stereotypes, "companion") {
				key := qualify(owner.Package, strings.Join(owner.Enclosing, "."))
				lookup.companions[key] = owner
			}
		}
	}
	if partial {
		types = mergeParts(types)
	}
	lookup.types = relations.NewIndex(types)
	for _, unit := range units {
		for i := range unit.Types {
			owner := &unit.Types[i]
			copied := false
			for j, field := range owner.Fields {
				call := field.InitializerCall
				if call == nil || field.Type != "" || constructorType(*owner, call, lookup.types) != "" {
					continue
				}
				result := lookup.resolveCall(*owner, *call)
				if call.Delegated && result.text != "" && !strings.HasSuffix(result.text, "?") {
					if name, ok := lookup.types.Resolve(result.scope, result.text, relations.Return); ok {
						delegate, _ := lookup.types.Type(name)
						result = lookup.memberResult(*owner, delegate, model.PropertyCall{Name: "getValue"}, true)
					} else {
						result = callResult{}
					}
				} else if call.Delegated {
					continue
				}
				if result.text == "" {
					continue
				}
				if !copied {
					owner.Fields = slices.Clone(owner.Fields)
					copied = true
				}
				field.Type, field.TypeReferenceText, field.Inferred = result.text, result.bound, true
				owner.Fields[j] = field
			}
		}
	}
}

func qualify(prefix, name string) string {
	if prefix == "" {
		return name
	}
	return prefix + "." + name
}

func constructorType(owner model.Type, call *model.PropertyCall, index *relations.Index) string {
	initial, _ := utf8.DecodeRuneInString(call.Name)
	if call.Delegated || !unicode.IsUpper(initial) {
		return ""
	}
	candidate := qualify(call.Receiver, call.Name)
	name, ok := index.Resolve(owner, candidate, relations.Field)
	if !ok {
		return ""
	}
	target, ok := index.Type(name)
	if !ok || (target.Kind != model.Class && target.Kind != model.Record) || target.Abstract || target.Sealed ||
		slices.Contains(target.Stereotypes, "object") || slices.Contains(target.Stereotypes, "companion") {
		return ""
	}
	return candidate
}

func inferConstructorTypes(owner *model.Type, index *relations.Index) {
	copied := false
	for i, field := range owner.Fields {
		if field.Type != "" || field.InitializerCall == nil {
			continue
		}
		if inferred := constructorType(*owner, field.InitializerCall, index); inferred != "" {
			if !copied {
				owner.Fields = slices.Clone(owner.Fields)
				copied = true
			}
			field.Type, field.Inferred, field.InitializerCall = inferred, true, nil
			owner.Fields[i] = field
		}
	}
}

type callable struct {
	scope  model.Type
	method model.Method
}

type callableIndex struct {
	types      *relations.Index
	top        map[string][]callable
	imports    map[string][]model.Import
	companions map[string]model.Type
}

type callResult struct {
	found bool
	text  string
	bound string
	scope model.Type
}

// Unknown or conflicting returns in the same lookup tier veto inference.
func (r *callResult) add(index *relations.Index, scope model.Type, method model.Method) {
	if r.found && r.text == "" {
		return
	}
	scope.TypeParameterNames = method.TypeParameterNames
	bound, ok := index.BindKotlinReturn(scope, method.ReturnType)
	if !ok || r.found && (r.text != method.ReturnType || r.bound != bound) {
		*r = callResult{found: true}
		return
	}
	*r = callResult{true, method.ReturnType, bound, scope}
}

func (l callableIndex) resolveCall(owner model.Type, call model.PropertyCall) callResult {
	receiver := owner
	if call.Receiver != "" {
		var ok bool
		receiver, ok = l.receiverType(owner, call.Receiver)
		if !ok {
			// A dotted callee can also be a package-qualified top-level function.
			return l.topResult(owner, model.Type{}, call, []string{qualify(call.Receiver, call.Name)})
		}
	}
	if result := l.memberResult(owner, receiver, call, false); result.found {
		return result
	}
	if call.Receiver == "" {
		if companion, ok := l.companions[owner.QualifiedName()]; ok {
			if result := l.memberResult(owner, companion, call, false); result.found {
				return result
			}
		}
	} else if result := l.extensionResult(owner, receiver, call); result.found {
		return result
	}

	var names []string
	for _, imported := range owner.Imports {
		simple := imported.Name[strings.LastIndexByte(imported.Name, '.')+1:]
		if !imported.Wildcard && (imported.Alias == call.Name || imported.Alias == "" && simple == call.Name) {
			names = append(names, imported.Name)
		}
	}
	if result := l.topResult(owner, receiver, call, names); result.found {
		return result
	}
	if result := l.topResult(owner, receiver, call, []string{qualify(owner.Package, call.Name)}); result.found {
		return result
	}
	names = names[:0]
	for _, imported := range owner.Imports {
		if imported.Wildcard {
			names = append(names, qualify(imported.Name, call.Name))
		}
	}
	return l.topResult(owner, receiver, call, names)
}

func (l callableIndex) receiverType(owner model.Type, name string) (model.Type, bool) {
	for _, field := range owner.Fields {
		if field.Name == name && field.Receiver == "" {
			if field.Inferred || strings.HasSuffix(field.Type, "?") {
				return model.Type{}, false
			}
			target, ok := l.types.Resolve(owner, field.Type, relations.Field)
			if !ok {
				return model.Type{}, false
			}
			return l.types.Type(target)
		}
	}
	target, ok := l.types.Resolve(owner, name, relations.Field)
	if !ok {
		return model.Type{}, false
	}
	if companion, ok := l.companions[target]; ok {
		return companion, true
	}
	typ, ok := l.types.Type(target)
	return typ, ok && (slices.Contains(typ.Stereotypes, "object") || slices.Contains(typ.Stereotypes, "companion"))
}

func (l callableIndex) memberResult(owner, receiver model.Type, call model.PropertyCall, getter bool) callResult {
	var result callResult
	l.walk(receiver, func(scope model.Type) bool {
		for _, method := range scope.Methods {
			if method.Name != call.Name || method.Constructor || method.Receiver != "" || call.Infix && !method.Infix ||
				getter && len(method.Parameters) != 2 || method.Visibility == model.Private && scope.QualifiedName() != owner.QualifiedName() {
				continue
			}
			result.add(l.types, l.methodScope(scope, method), method)
		}
		return result.found && result.text == ""
	})
	return result
}

func (l callableIndex) extensionResult(owner, receiver model.Type, call model.PropertyCall) callResult {
	var result callResult
	l.walk(owner, func(scope model.Type) bool {
		for _, method := range scope.Methods {
			if method.Name == call.Name && method.Receiver != "" && (!call.Infix || method.Infix) &&
				(method.Visibility != model.Private || scope.QualifiedName() == owner.QualifiedName()) {
				scope := l.methodScope(scope, method)
				if l.acceptsReceiver(scope, receiver, method) {
					result.add(l.types, scope, method)
				}
			}
		}
		return result.found && result.text == ""
	})
	return result
}

func (l callableIndex) topResult(owner, receiver model.Type, call model.PropertyCall, names []string) callResult {
	var result callResult
	for _, name := range names {
		for _, entry := range l.top[name] {
			method := entry.method
			if (call.Infix && !method.Infix) || (method.Visibility == model.Private && entry.scope.Source != owner.Source) {
				continue
			}
			if method.Receiver == "" && (call.Receiver == "" || receiver.Name == "") ||
				method.Receiver != "" && receiver.Name != "" && l.acceptsReceiver(entry.scope, receiver, method) {
				result.add(l.types, entry.scope, method)
			}
		}
	}
	return result
}

func (l callableIndex) methodScope(scope model.Type, method model.Method) model.Type {
	if method.Source != scope.Source {
		// An expect/actual merge can bring in a method from another file.
		scope.Source, scope.Imports = method.Source, l.imports[method.Source]
	}
	return scope
}

func (l callableIndex) acceptsReceiver(scope, receiver model.Type, method model.Method) bool {
	scope.TypeParameterNames = method.TypeParameterNames
	name, ok := l.types.Resolve(scope, method.Receiver, relations.Parameter)
	return ok && l.walk(receiver, func(typ model.Type) bool { return typ.QualifiedName() == name })
}

func (l callableIndex) walk(start model.Type, visit func(model.Type) bool) bool {
	if visit(start) {
		return true
	}
	name := start.QualifiedName()
	parents := l.types.DirectSupertypes(name)
	if len(parents) == 0 {
		return false
	}
	seen := map[string]bool{name: true}
	var walk func([]string) bool
	walk = func(parents []string) bool {
		for _, parent := range parents {
			if seen[parent] {
				continue
			}
			seen[parent] = true
			typ, _ := l.types.Type(parent)
			if visit(typ) || walk(l.types.DirectSupertypes(parent)) {
				return true
			}
		}
		return false
	}
	return walk(parents)
}
