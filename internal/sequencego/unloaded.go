package sequencego

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	pathpkg "path"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// nameUnloadedImports records the import specs the selection cannot satisfy
// and binds each unnamed one before checking. go/types names an unloaded
// package after the last path element; name it as goimports assumes
// (gopkg.in/yaml.v3 is yaml, .../validator/v10 is validator), which leaves
// the explicit name whenever the real package name differs. A non-standard
// import whose bound name collides with a declaration of the importing
// package must have another real name in valid Go, so it binds nothing.
func (a *analyzer) nameUnloadedImports() {
	declared := map[*sourcePackage]map[string]bool{}
	for _, sf := range a.files {
		for _, spec := range sf.ast.Imports {
			path, err := strconv.Unquote(spec.Path.Value)
			if err != nil || path == "unsafe" || len(a.imports[path]) != 0 {
				continue
			}
			a.unloadedSpecs[spec.Path.Pos()] = path
			if spec.Name != nil {
				continue
			}
			name := pathpkg.Base(path)
			if assumed := assumedPackageName(path); assumed != "" && assumed != name {
				name = assumed
				spec.Name = &ast.Ident{NamePos: spec.Path.Pos(), Name: name}
			}
			if first, _, _ := strings.Cut(path, "/"); !strings.Contains(first, ".") {
				continue
			}
			a.unnamed[spec] = true
			names, ok := declared[sf.pkg]
			if !ok {
				names = packageDeclarations(sf.pkg)
				declared[sf.pkg] = names
			}
			if names[name] {
				spec.Name = &ast.Ident{NamePos: spec.Path.Pos(), Name: "_"}
				a.blank[spec] = true
			}
		}
	}
}

// packageDeclarations is the set of package-scope names p declares.
func packageDeclarations(p *sourcePackage) map[string]bool {
	names := map[string]bool{}
	for _, sf := range p.files {
		for _, decl := range sf.ast.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if d.Recv == nil {
					names[d.Name.Name] = true
				}
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					switch s := spec.(type) {
					case *ast.TypeSpec:
						names[s.Name.Name] = true
					case *ast.ValueSpec:
						for _, name := range s.Names {
							names[name.Name] = true
						}
					}
				}
			}
		}
	}
	return names
}

// reportUnloaded records the selection boundary once. An import outside the
// selection (standard library, external module) is not an analysis failure:
// go/types substitutes an empty package and suppresses errors on its members,
// and calls into it are drawn as external.
func (a *analyzer) reportUnloaded() {
	if len(a.unloaded) == 0 {
		return
	}
	paths := make([]string, 0, len(a.unloaded))
	first := token.NoPos
	for path, pos := range a.unloaded {
		paths = append(paths, path)
		if first == token.NoPos || pos < first {
			first = pos
		}
	}
	sort.Strings(paths)
	a.diagnosticAt("unloaded-import", fmt.Sprintf("Imports outside the selected sources are not loaded (%d); calls into them are external: %s", len(paths), strings.Join(paths, ", ")), first, false)
}

// classifyErrors reports the type errors of the checked packages that are
// not cascades of imports outside the selection. go/types itself suppresses
// errors on members of an unloaded package, but not on references only the
// missing package could prove: a qualifier whose package name differs from
// every path-derived name, an exported dot-imported name, an exported member
// promoted through an embedded type of an unloaded import, an interface
// satisfied through such an embedding, and a missing return after a panic
// whose argument comes from an unloaded import. Each is dropped only when the
// unloaded imports alone explain it; any other error stays a failure.
func (a *analyzer) classifyErrors(keys []string) {
	var c cascades
	if len(a.unloadedSpecs) != 0 {
		c = cascades{a: a, names: a.unloadedReferences(keys), selectors: map[token.Pos]*ast.SelectorExpr{}}
		for _, sf := range a.files {
			ast.Inspect(sf.ast, func(n ast.Node) bool {
				if sel, ok := n.(*ast.SelectorExpr); ok && ast.IsExported(sel.Sel.Name) {
					c.selectors[sel.Sel.Pos()] = sel
				}
				return true
			})
		}
	}
	for _, key := range keys {
		p := a.packages[key]
		c.operands, c.bodies, c.interfaces = nil, nil, nil
		for _, e := range p.pending {
			if c.a == nil || !c.explains(p, e) {
				a.diagnosticAt("type-error", e.Msg, e.Pos, true)
			}
		}
		p.pending = nil
	}
}

// cascades classifies the type errors of one package at a time; operands,
// bodies and interfaces are indexed lazily for that package.
type cascades struct {
	a          *analyzer
	names      map[token.Pos]foreignName
	selectors  map[token.Pos]*ast.SelectorExpr
	operands   map[token.Pos]ast.Expr
	bodies     map[token.Pos]*ast.BlockStmt
	interfaces map[string][]types.Type
}

func (c *cascades) explains(p *sourcePackage, e types.Error) bool {
	if f, ok := c.names[e.Pos]; ok && e.Msg == "undefined: "+f.ident.Name {
		c.a.foreign[f.ident] = f
		return true
	}
	if sel := c.selectors[e.Pos]; sel != nil && strings.Contains(e.Msg, "has no field or method "+sel.Sel.Name) && hasUnloadedEmbedding(p.info.TypeOf(sel.X)) {
		return true
	}
	if strings.Contains(e.Msg, "(missing method ") {
		if c.operands == nil {
			c.operands = outermostExprs(p.info)
		}
		if operand := c.operands[e.Pos]; operand != nil {
			return c.promotable(p, e.Msg, p.info.TypeOf(operand))
		}
	}
	if e.Msg == "missing return" {
		if c.bodies == nil {
			c.bodies = map[token.Pos]*ast.BlockStmt{}
			for _, sf := range p.files {
				ast.Inspect(sf.ast, func(n ast.Node) bool {
					switch n := n.(type) {
					case *ast.FuncDecl:
						if n.Body != nil {
							c.bodies[n.Body.Rbrace] = n.Body
						}
					case *ast.FuncLit:
						c.bodies[n.Body.Rbrace] = n.Body
					}
					return true
				})
			}
		}
		if body := c.bodies[e.Pos]; body != nil {
			return terminatesList(p.info, body.List)
		}
	}
	return false
}

// outermostExprs indexes the typed expressions of info by start position,
// keeping the widest one: the operand go/types reports an error at.
func outermostExprs(info *types.Info) map[token.Pos]ast.Expr {
	exprs := make(map[token.Pos]ast.Expr, len(info.Types))
	for expr := range info.Types {
		if old := exprs[expr.Pos()]; old == nil || expr.End() > old.End() {
			exprs[expr.Pos()] = expr
		}
	}
	return exprs
}

// promotable reports whether an interface-satisfaction error ("V does not
// implement T (missing method M)") on an operand of type v is a cascade: v
// may hold methods promoted from an unloaded embedding, and each method of T
// that v does not provably have is exported, so the embedding could supply
// it. An unexported method of the selected package, a method v has with
// another signature, or a T that cannot be identified keeps the error.
func (c *cascades) promotable(p *sourcePackage, msg string, v types.Type) bool {
	if v == nil || !hasUnloadedEmbedding(v) {
		return false
	}
	var target string
	for _, verb := range []string{" does not implement ", " does not satisfy "} {
		if _, rest, ok := strings.Cut(msg, verb); ok {
			target, _, _ = strings.Cut(rest, " (missing method ")
			break
		}
	}
	iface := c.requiredInterface(p, target)
	if iface == nil {
		return false
	}
	for i := range iface.NumMethods() {
		m := iface.Method(i)
		obj, index, indirect := types.LookupFieldOrMethod(v, false, m.Pkg(), m.Name())
		if obj == nil {
			if index != nil || indirect || !m.Exported() {
				return false
			}
			continue
		}
		if fn, ok := obj.(*types.Func); !ok || !types.Identical(fn.Type(), m.Type()) {
			return false
		}
	}
	return true
}

// requiredInterface is the single interface type of p that go/types spells
// as name in its messages, or nil.
func (c *cascades) requiredInterface(p *sourcePackage, name string) *types.Interface {
	if name == "" {
		return nil
	}
	if c.interfaces == nil {
		c.interfaces = map[string][]types.Type{}
		qualifier := func(other *types.Package) string {
			if other == p.checked {
				return ""
			}
			return other.Name()
		}
		add := func(t types.Type) {
			if t == nil {
				return
			}
			if _, ok := t.Underlying().(*types.Interface); !ok {
				return
			}
			key := types.TypeString(t, qualifier)
			for _, known := range c.interfaces[key] {
				if types.Identical(known, t) {
					return
				}
			}
			c.interfaces[key] = append(c.interfaces[key], t)
		}
		for _, tv := range p.info.Types {
			add(tv.Type)
		}
		for _, obj := range p.info.Defs {
			if name, ok := obj.(*types.TypeName); ok {
				add(name.Type())
			}
		}
		for _, obj := range p.info.Uses {
			if name, ok := obj.(*types.TypeName); ok {
				add(name.Type())
			}
		}
	}
	if found := c.interfaces[name]; len(found) == 1 {
		return found[0].Underlying().(*types.Interface)
	}
	return nil
}

// terminatesList reports whether a statement list ends in a terminating
// statement (Go spec), counting every call of the builtin panic: go/types
// does not count a panic whose argument is invalid, as a value from an
// unloaded import is. Other statements follow the spec as go/types does.
func terminatesList(info *types.Info, list []ast.Stmt) bool {
	for i := len(list) - 1; i >= 0; i-- {
		if _, ok := list[i].(*ast.EmptyStmt); !ok {
			return terminates(info, list[i], "")
		}
	}
	return false
}

func terminates(info *types.Info, s ast.Stmt, label string) bool {
	switch s := s.(type) {
	case *ast.ReturnStmt:
		return true
	case *ast.BranchStmt:
		return s.Tok == token.GOTO || s.Tok == token.FALLTHROUGH
	case *ast.ExprStmt:
		call, ok := unparen(s.X).(*ast.CallExpr)
		if !ok {
			return false
		}
		ident, ok := unparen(call.Fun).(*ast.Ident)
		if !ok {
			return false
		}
		builtin, ok := info.Uses[ident].(*types.Builtin)
		return ok && builtin.Name() == "panic"
	case *ast.BlockStmt:
		return terminatesList(info, s.List)
	case *ast.IfStmt:
		return s.Else != nil && terminates(info, s.Body, "") && terminates(info, s.Else, "")
	case *ast.LabeledStmt:
		return terminates(info, s.Stmt, s.Label.Name)
	case *ast.ForStmt:
		return s.Cond == nil && !breaks(s.Body, label, false)
	case *ast.SwitchStmt:
		return clausesTerminate(info, s.Body, label, true)
	case *ast.TypeSwitchStmt:
		return clausesTerminate(info, s.Body, label, true)
	case *ast.SelectStmt:
		return clausesTerminate(info, s.Body, label, false)
	}
	return false
}

// clausesTerminate reports whether every clause of a switch or select body
// ends in a terminating statement, none breaks out of it and, for a switch,
// one clause is the default.
func clausesTerminate(info *types.Info, body *ast.BlockStmt, label string, needDefault bool) bool {
	hasDefault := !needDefault
	for _, clause := range body.List {
		var list []ast.Stmt
		switch c := clause.(type) {
		case *ast.CaseClause:
			hasDefault = hasDefault || c.List == nil
			list = c.Body
		case *ast.CommClause:
			list = c.Body
		}
		if !terminatesList(info, list) || breaks(clause, label, false) {
			return false
		}
	}
	return hasDefault
}

// breaks reports whether n holds a break out of the enclosing statement
// labeled label: an unlabeled break outside nested breakable statements, or
// a break naming label.
func breaks(n ast.Node, label string, nested bool) bool {
	found := false
	ast.Inspect(n, func(m ast.Node) bool {
		if found {
			return false
		}
		switch m := m.(type) {
		case *ast.FuncLit:
			return false
		case *ast.BranchStmt:
			found = m.Tok == token.BREAK && (m.Label == nil && !nested || m.Label != nil && m.Label.Name == label)
		case *ast.ForStmt, *ast.RangeStmt, *ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.SelectStmt:
			if m != n {
				found = label != "" && breaks(m, label, true)
				return false
			}
		}
		return true
	})
	return found
}

// importFile holds the unloaded imports of one file and the undefined
// identifiers that may refer to them.
type importFile struct {
	// qualifiers are the unnamed non-standard imports no reference binds by
	// their path-derived name; unmatched maps each undefined qualifier name
	// (other than a possibly dot-imported one) to its references.
	qualifiers []*ast.ImportSpec
	dots       []string
	unmatched  map[string][]*ast.Ident
	dotted     []*ast.Ident
}

// unloadedReferences indexes, by position, the undefined identifiers that the
// unloaded imports alone explain. Any exported name may come from a dot
// import. A qualifier names an unnamed non-standard import that nothing
// references by its path-derived name, under one constraint: a package has
// one name, every import in a file needs a reference and binds one name.
// Every import path takes the qualifiers common to the files where it needs
// one, a name another import of such a file must take is removed, and a
// file's qualifiers are accepted only when they match its imports one to one.
func (a *analyzer) unloadedReferences(keys []string) map[token.Pos]foreignName {
	names := map[token.Pos]foreignName{}
	var files []importFile
	candidates := map[string]map[string]bool{}
	proven := map[string]bool{}
	for _, key := range keys {
		p := a.packages[key]
		used := map[types.Object]bool{}
		for _, obj := range p.info.Uses {
			if name, ok := obj.(*types.PkgName); ok {
				used[name] = true
			}
		}
		for _, sf := range p.files {
			f := importFile{unmatched: map[string][]*ast.Ident{}}
			for _, spec := range sf.ast.Imports {
				path, ok := a.unloadedSpecs[spec.Path.Pos()]
				switch {
				case !ok:
				case spec.Name != nil && spec.Name.Name == ".":
					f.dots = append(f.dots, path)
				case a.blank[spec]:
					f.qualifiers = append(f.qualifiers, spec)
				case a.unnamed[spec]:
					obj := p.info.Implicits[spec]
					if spec.Name != nil {
						obj = p.info.Defs[spec.Name]
					}
					if obj != nil && used[obj] {
						proven[path] = true
					} else {
						f.qualifiers = append(f.qualifiers, spec)
					}
				}
			}
			if len(f.qualifiers) == 0 && len(f.dots) == 0 {
				continue
			}
			ast.Inspect(sf.ast, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.SelectorExpr:
					x, ok := n.X.(*ast.Ident)
					if ok && len(f.qualifiers) != 0 && ast.IsExported(n.Sel.Name) && p.info.Uses[x] == nil && !(len(f.dots) != 0 && ast.IsExported(x.Name)) {
						f.unmatched[x.Name] = append(f.unmatched[x.Name], x)
					}
				case *ast.Ident:
					if len(f.dots) != 0 && ast.IsExported(n.Name) && p.info.Uses[n] == nil && p.info.Defs[n] == nil {
						f.dotted = append(f.dotted, n)
					}
				}
				return true
			})
			for _, spec := range f.qualifiers {
				path := a.unloadedSpecs[spec.Path.Pos()]
				if known, ok := candidates[path]; ok {
					for name := range known {
						if len(f.unmatched[name]) == 0 {
							delete(known, name)
						}
					}
					continue
				}
				known := map[string]bool{}
				for name := range f.unmatched {
					known[name] = true
				}
				candidates[path] = known
			}
			files = append(files, f)
		}
	}
	for path := range proven {
		if known := candidates[path]; known != nil {
			clear(known)
		}
	}
	// A name an import of a file must take is no other import's there.
	for changed := true; changed; {
		changed = false
		for _, f := range files {
			for _, spec := range f.qualifiers {
				known := candidates[a.unloadedSpecs[spec.Path.Pos()]]
				if len(known) != 1 {
					continue
				}
				for name := range known {
					for _, other := range f.qualifiers {
						if peer := candidates[a.unloadedSpecs[other.Path.Pos()]]; other != spec && peer[name] {
							delete(peer, name)
							changed = true
						}
					}
				}
			}
		}
	}
	for _, f := range files {
		for _, x := range f.dotted {
			names[x.Pos()] = foreignName{ident: x, paths: f.dots, dot: true}
		}
		if len(f.qualifiers) == 0 {
			continue
		}
		paths := make([]string, len(f.qualifiers))
		for i, spec := range f.qualifiers {
			paths[i] = a.unloadedSpecs[spec.Path.Pos()]
		}
		if len(f.unmatched) != len(paths) || !matchQualifiers(paths, f.unmatched, candidates) {
			// The unloaded imports do not explain these references; a blank
			// binding then hides a declaration conflict or an unused import.
			for i, spec := range f.qualifiers {
				if a.blank[spec] {
					a.diagnostic("type-error", fmt.Sprintf("import %q would be named %s, which this package declares, and no reference proves another package name", paths[i], assumedOrBase(paths[i])), spec, true)
				}
			}
			continue
		}
		for name, refs := range f.unmatched {
			var from []string
			for _, path := range paths {
				if candidates[path][name] {
					from = append(from, path)
				}
			}
			sort.Strings(from)
			for _, x := range refs {
				names[x.Pos()] = foreignName{ident: x, paths: from}
			}
		}
	}
	return names
}

// matchQualifiers reports whether each import path can take a distinct name
// of unmatched among its candidates.
func matchQualifiers(paths []string, unmatched map[string][]*ast.Ident, candidates map[string]map[string]bool) bool {
	owner := map[string]string{}
	var assign func(path string, seen map[string]bool) bool
	assign = func(path string, seen map[string]bool) bool {
		for name := range candidates[path] {
			if len(unmatched[name]) == 0 || seen[name] {
				continue
			}
			seen[name] = true
			if other, taken := owner[name]; !taken || assign(other, seen) {
				owner[name] = path
				return true
			}
		}
		return false
	}
	for _, path := range paths {
		if !assign(path, map[string]bool{}) {
			return false
		}
	}
	return true
}

// assumedOrBase is the name nameUnloadedImports would bind for path.
func assumedOrBase(path string) string {
	if assumed := assumedPackageName(path); assumed != "" {
		return assumed
	}
	return pathpkg.Base(path)
}

// hasUnloadedEmbedding reports whether the method set of t (or *t) may hold
// members promoted from an embedded type of an unloaded import, which
// go/types leaves invalid, or whether t is defined as such a type.
func hasUnloadedEmbedding(t types.Type) bool {
	return unloadedEmbedding(t, map[types.Type]bool{})
}

func unloadedEmbedding(t types.Type, seen map[types.Type]bool) bool {
	if t == nil {
		return false
	}
	if pointer, ok := t.Underlying().(*types.Pointer); ok {
		t = pointer.Elem()
	}
	if seen[t] {
		return false
	}
	seen[t] = true
	switch u := t.Underlying().(type) {
	case *types.Basic:
		return u.Kind() == types.Invalid
	case *types.Interface:
		for i := range u.NumEmbeddeds() {
			if e := u.EmbeddedType(i); invalidType(e) || unloadedEmbedding(e, seen) {
				return true
			}
		}
	case *types.Struct:
		for i := range u.NumFields() {
			if f := u.Field(i); f.Embedded() && (invalidType(f.Type()) || unloadedEmbedding(f.Type(), seen)) {
				return true
			}
		}
	}
	return false
}

// assumedPackageName is the package name goimports assumes for an import path.
func assumedPackageName(path string) string {
	base := pathpkg.Base(path)
	if strings.HasPrefix(base, "v") {
		if _, err := strconv.Atoi(base[1:]); err == nil {
			if dir := pathpkg.Dir(path); dir != "." {
				base = pathpkg.Base(dir)
			}
		}
	}
	base = strings.TrimPrefix(base, "go-")
	if i := strings.IndexFunc(base, func(r rune) bool { return r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r) }); i >= 0 {
		base = base[:i]
	}
	return base
}
