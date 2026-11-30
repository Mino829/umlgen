package sequencego

import (
	"fmt"
	"go/ast"
	"go/types"
	"sort"
	"strconv"
	"strings"
)

// candidateIndex holds the open-world dispatch alternatives of the whole
// selected program. Each half is built once per analyzer from every checked
// package (packages share one types.Info across their files) and answers are
// memoized, so candidate lookup stays roughly linear in calls.
type candidateIndex struct {
	// signatures buckets declared callables and compiler-observed instances or
	// selections of them by a key that types.Identical signatures always share.
	signatures      map[string][]signatureCandidate
	signatureAnswer map[*types.Signature][]string
	// methods are declared methods by name. receivers are compiler-observed
	// types whose value (or, for named types, pointer) method set selects a
	// declared method of that name.
	methods         map[string][]*declaration
	receivers       map[string][]*receiverType
	interfaceAnswer map[interfaceMethod][]string
}
type signatureCandidate struct {
	signature types.Type
	id        string
}
type receiverType struct {
	value, pointer       types.Type // pointer is nil unless value is *types.Named
	valueSet, pointerSet *types.MethodSet
}
type interfaceMethod struct {
	iface  *types.Interface
	method *types.Func
}

// checkedPackages returns each source package once, in selected-file order.
func (a *analyzer) checkedPackages() []*sourcePackage {
	seen := map[*sourcePackage]bool{}
	var packages []*sourcePackage
	for _, sf := range a.files {
		if !seen[sf.pkg] {
			seen[sf.pkg] = true
			packages = append(packages, sf.pkg)
		}
	}
	return packages
}

func (b builder) functionCandidates(sig *types.Signature) []string {
	index := &b.a.candidates
	if index.signatures == nil {
		b.a.indexSignatures()
	}
	if ids, ok := index.signatureAnswer[sig]; ok {
		return ids
	}
	known := map[string]bool{}
	for _, candidate := range index.signatures[signatureKey(sig)] {
		if types.Identical(sig, candidate.signature) {
			known[candidate.id] = true
		}
	}
	ids := sortedIDs(known)
	index.signatureAnswer[sig] = ids
	return ids
}

func (a *analyzer) indexSignatures() {
	index := &a.candidates
	index.signatures = map[string][]signatureCandidate{}
	index.signatureAnswer = map[*types.Signature][]string{}
	add := func(signature types.Type, id string) {
		if sig, ok := signature.(*types.Signature); ok {
			key := signatureKey(sig)
			index.signatures[key] = append(index.signatures[key], signatureCandidate{signature: sig, id: id})
		}
	}
	for _, d := range a.declarations {
		if d.object != nil {
			add(d.object.Type(), d.callable.ID)
		} else if lit, ok := d.node.(*ast.FuncLit); ok {
			add(d.pkg.info.TypeOf(lit), d.callable.ID)
		}
	}
	// Instantiated signatures are compiler-provided; never infer type arguments
	// from spelling or guess a generic function's specialization.
	for _, pkg := range a.checkedPackages() {
		for ident, instance := range pkg.info.Instances {
			if fn, ok := pkg.info.Uses[ident].(*types.Func); ok {
				if d := a.functions[fn.Origin()]; d != nil {
					add(instance.Type, d.callable.ID)
				}
			}
		}
		for _, selection := range pkg.info.Selections {
			if fn, ok := selection.Obj().(*types.Func); ok {
				if d := a.functions[fn.Origin()]; d != nil {
					add(selection.Type(), d.callable.ID)
				}
			}
		}
	}
}

// signatureKey must be equal for signatures that types.Identical accepts. Both
// ignore receivers and parameter names, and match type parameters by position.
func signatureKey(sig *types.Signature) string {
	var key strings.Builder
	key.WriteString(strconv.Itoa(sig.TypeParams().Len()))
	if sig.Variadic() {
		key.WriteByte('.')
	}
	for _, tuple := range []*types.Tuple{sig.Params(), sig.Results()} {
		key.WriteByte('(')
		for i := range tuple.Len() {
			key.WriteString(typeShape(tuple.At(i).Type()))
			key.WriteByte(',')
		}
		key.WriteByte(')')
	}
	return key.String()
}
func typeShape(t types.Type) string {
	switch t := types.Unalias(t).(type) {
	case *types.Basic:
		return strconv.Itoa(int(t.Kind()))
	case *types.Named:
		return t.Origin().Obj().Name()
	case *types.Pointer:
		return "*" + typeShape(t.Elem())
	case *types.Slice:
		return "[]" + typeShape(t.Elem())
	default:
		return fmt.Sprintf("%T", t)
	}
}

func (b builder) interfaceCandidates(selection *types.Selection, method *types.Func) []string {
	iface, ok := selection.Recv().Underlying().(*types.Interface)
	if !ok {
		return nil
	}
	index := &b.a.candidates
	if index.receivers == nil {
		b.a.indexReceivers()
	}
	key := interfaceMethod{iface: iface, method: method}
	if ids, ok := index.interfaceAnswer[key]; ok {
		return ids
	}
	known := map[string]bool{}
	for _, d := range index.methods[method.Name()] {
		sig := d.object.Type().(*types.Signature)
		recv := sig.Recv().Type()
		if !types.Implements(recv, iface) {
			if _, pointer := recv.(*types.Pointer); pointer || !types.Implements(types.NewPointer(recv), iface) {
				continue
			}
		}
		if types.Identical(sig, method.Type()) {
			known[d.callable.ID] = true
		}
	}
	// Compiler-observed instantiated receivers can implement an interface even
	// when their generic declaration's unsubstituted signature does not.
	for _, r := range index.receivers[method.Name()] {
		recv, methods := r.value, r.valueSet
		if !types.Implements(recv, iface) {
			if r.pointer == nil {
				continue
			}
			recv, methods = r.pointer, r.pointerSet
			if !types.Implements(recv, iface) {
				continue
			}
		}
		if selected := methods.Lookup(method.Pkg(), method.Name()); selected != nil {
			if fn, ok := selected.Obj().(*types.Func); ok {
				if d := b.a.functions[fn.Origin()]; d != nil {
					known[d.callable.ID] = true
				}
			}
		}
	}
	ids := sortedIDs(known)
	index.interfaceAnswer[key] = ids
	return ids
}

func (a *analyzer) indexReceivers() {
	index := &a.candidates
	index.methods = map[string][]*declaration{}
	index.receivers = map[string][]*receiverType{}
	index.interfaceAnswer = map[interfaceMethod][]string{}
	for _, d := range a.declarations {
		if d.object == nil {
			continue
		}
		if sig, ok := d.object.Type().(*types.Signature); ok && sig.Recv() != nil {
			index.methods[d.object.Name()] = append(index.methods[d.object.Name()], d)
		}
	}
	seen := map[types.Type]bool{}
	for _, pkg := range a.checkedPackages() {
		for _, value := range pkg.info.Types {
			if value.Type == nil || seen[value.Type] {
				continue
			}
			seen[value.Type] = true
			r := &receiverType{value: value.Type, valueSet: types.NewMethodSet(value.Type)}
			if _, named := value.Type.(*types.Named); named {
				r.pointer = types.NewPointer(value.Type)
				r.pointerSet = types.NewMethodSet(r.pointer)
			}
			// A receiver contributes only through a declared method selected
			// from one of these sets, so index it under those names alone.
			names := map[string]bool{}
			for _, methods := range []*types.MethodSet{r.valueSet, r.pointerSet} {
				if methods == nil {
					continue
				}
				for i := range methods.Len() {
					if fn, ok := methods.At(i).Obj().(*types.Func); ok && a.functions[fn.Origin()] != nil && !names[fn.Name()] {
						names[fn.Name()] = true
						index.receivers[fn.Name()] = append(index.receivers[fn.Name()], r)
					}
				}
			}
		}
	}
}

func sortedIDs(known map[string]bool) []string {
	ids := make([]string, 0, len(known))
	for id := range known {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}
