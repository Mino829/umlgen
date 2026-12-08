// Package sequencego analyzes only supplied Go source, using go/types without
// loading dependencies or executing build tools. It models lexical call/receive
// ordering, not non-call operand order, runtime values, or implicit initialization.
package sequencego

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"go/types"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Mino829/umlgen/internal/golang"
	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/sequence"
)

type sourceFile struct {
	source     sequence.Source
	ast        *ast.File
	pkg        *sourcePackage
	parseError error
}
type sourcePackage struct {
	key, path, context string
	files              []*sourceFile
	info               *types.Info
	checked            *types.Package
	state              int
	// pending holds the type errors to classify once every package is checked.
	pending []types.Error
}
type declaration struct {
	callable sequence.Callable
	node     ast.Node
	body     *ast.BlockStmt
	values   []ast.Expr
	object   *types.Func
	pkg      *sourcePackage
}
type analyzer struct {
	ctx          context.Context
	fset         *token.FileSet
	program      sequence.Program
	files        []*sourceFile
	sourceByPath map[string]sequence.Source
	packages     map[string]*sourcePackage
	imports      map[string][]*sourcePackage
	declarations []*declaration
	functions    map[*types.Func]*declaration
	literals     map[*ast.FuncLit]*declaration
	candidates   candidateIndex
	// initializers counts the package variable initializers collected;
	// firstInitializer locates their one shared diagnostic.
	initializers     int
	firstInitializer ast.Node
	// unloadedSpecs maps the path position of each import spec that the
	// selection cannot satisfy to its import path; unloaded keeps the first
	// such position of every path whose import go/types reported.
	unloadedSpecs map[token.Pos]string
	unloaded      map[string]token.Pos
	// unnamed holds the unloaded non-standard imports without a declared
	// name, whose real package name may differ from any path-derived one;
	// blank marks those bound to "_" because the path-derived name collides
	// with a declaration of the importing package. foreign maps each
	// undefined identifier accepted as a reference into unloaded imports to
	// the import paths it may come from.
	unnamed map[*ast.ImportSpec]bool
	blank   map[*ast.ImportSpec]bool
	foreign map[*ast.Ident]foreignName
}

// foreignName is an undefined identifier accepted as a reference into the
// unloaded imports at paths: the package qualifier of an import whose real
// name is unknown, or (dot) a name declared by a dot import.
type foreignName struct {
	ident *ast.Ident
	paths []string
	dot   bool
}

// Analyze performs fresh, in-process semantic analysis of the selected snapshots.
// Parse/type errors are diagnostics on a partial program; cancellation is an error.
func Analyze(ctx context.Context, sources []sequence.Source) (sequence.Program, error) {
	a, err := loadAnalyzer(ctx, sources)
	if err != nil {
		return a.program, err
	}
	for _, d := range a.declarations {
		if err := ctx.Err(); err != nil {
			return a.program, err
		}
		b := builder{a: a, pkg: d.pkg}
		if d.body != nil {
			d.callable.Body, _ = b.block(d.body.List)
		} else {
			for _, v := range d.values {
				d.callable.Body = append(d.callable.Body, b.expr(v)...)
			}
		}
		if d.body == nil && d.values == nil {
			d.callable.Body = []sequence.Event{b.unsupported(d.node, "callable has no selected source body")}
		}
		var markers []sequence.Event
		for _, diagnostic := range a.program.Diagnostics {
			if diagnostic.Error && (diagnostic.Code == "type-error" || diagnostic.Code == "parse-error") && diagnostic.File == d.callable.File && diagnostic.Span.Start.Offset >= d.callable.Span.Start.Offset && diagnostic.Span.Start.Offset < d.callable.Span.End.Offset {
				markers = append(markers, sequence.Event{Kind: sequence.Note, Label: diagnostic.Code + ": " + diagnostic.Message, File: diagnostic.File, Span: diagnostic.Span})
			}
		}
		d.callable.Body = append(markers, d.callable.Body...)
		a.program.Callables = append(a.program.Callables, d.callable)
	}
	a.sortDiagnostics()
	return a.program, ctx.Err()
}

// loadAnalyzer captures, parses, checks and indexes each supplied snapshot once.
// Both projections consume this same source-backed semantic representation.
func loadAnalyzer(ctx context.Context, sources []sequence.Source) (*analyzer, error) {
	a := &analyzer{ctx: ctx, fset: token.NewFileSet(), program: sequence.Program{Language: "go", Backend: "go/parser + go/types (selected sources only)"}, packages: map[string]*sourcePackage{}, imports: map[string][]*sourcePackage{}, functions: map[*types.Func]*declaration{}, literals: map[*ast.FuncLit]*declaration{}, unloadedSpecs: map[token.Pos]string{}, unloaded: map[string]token.Pos{}, unnamed: map[*ast.ImportSpec]bool{}, blank: map[*ast.ImportSpec]bool{}, foreign: map[*ast.Ident]foreignName{}}
	a.sourceByPath = make(map[string]sequence.Source, len(sources))
	ordered := append([]sequence.Source(nil), sources...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].Path < ordered[j].Path })
	seen := map[string]bool{}
	build := newBuildContext()
	var excluded []sequence.Source
	for _, source := range ordered {
		if err := ctx.Err(); err != nil {
			return a, err
		}
		if seen[source.Path] {
			a.program.Diagnostics = append(a.program.Diagnostics, sequence.Diagnostic{Code: "duplicate-source", Message: "duplicate selected source path", File: source.Path, Error: true})
			continue
		}
		seen[source.Path] = true
		if !build.matches(source) {
			excluded = append(excluded, source)
			continue
		}
		file, err := parser.ParseFile(a.fset, source.Path, source.Content, parser.AllErrors|parser.ParseComments|parser.SkipObjectResolution)
		if file != nil && !source.Named && usesCgo(file) {
			excluded = append(excluded, source)
			continue
		}
		a.sourceByPath[source.Path] = source
		hash := sha256.Sum256(source.Content)
		a.program.Files = append(a.program.Files, sequence.File{Path: source.Path, Hash: fmt.Sprintf("%x", hash)})
		if err != nil {
			a.parseErrors(err, source)
		}
		if file == nil || file.Name == nil {
			continue
		}
		unit := &model.SourceUnit{Path: source.Path, Package: model.PackageDeclaration{Name: file.Name.Name}}
		golang.BindContext(unit, source.Root)
		key := filepath.Dir(source.Path) + "\x00" + file.Name.Name
		pkg := a.packages[key]
		if pkg == nil {
			pkg = &sourcePackage{key: key, path: unit.PackagePath, context: unit.PackageContext, info: &types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{}, Selections: map[*ast.SelectorExpr]*types.Selection{}, Instances: map[*ast.Ident]types.Instance{}, Implicits: map[ast.Node]types.Object{}, Scopes: map[ast.Node]*types.Scope{}}}
			a.packages[key] = pkg
			// A main package (e.g. a `//go:build ignore` generator named as a
			// target beside a library) is never importable, so it must not
			// shadow its directory. It shares the directory's import path, so
			// its context carries the package name to keep callable and state
			// IDs distinct.
			if file.Name.Name == "main" {
				pkg.context += "#main"
			} else {
				a.imports[pkg.path] = append(a.imports[pkg.path], pkg)
			}
		}
		sf := &sourceFile{source: source, ast: file, pkg: pkg, parseError: err}
		pkg.files = append(pkg.files, sf)
		a.files = append(a.files, sf)
	}
	a.reportExcluded(excluded)
	a.nameUnloadedImports()
	keys := make([]string, 0, len(a.packages))
	for key := range a.packages {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if err := ctx.Err(); err != nil {
			return a, err
		}
		a.check(a.packages[key])
	}
	a.reportUnloaded()
	a.classifyErrors(keys)
	for _, sf := range a.files {
		a.collect(sf)
	}
	if a.initializers != 0 {
		a.diagnostic("implicit-initialization", fmt.Sprintf("Package variable initializers are separate source regions (%d); implicit package initialization order is not projected.", a.initializers), a.firstInitializer, false)
	}
	sort.Slice(a.declarations, func(i, j int) bool { return a.declarations[i].callable.ID < a.declarations[j].callable.ID })
	ids := map[string]bool{}
	declarations := a.declarations[:0]
	for _, d := range a.declarations {
		if err := ctx.Err(); err != nil {
			return a, err
		}
		if ids[d.callable.ID] {
			a.diagnostic("duplicate-callable", "duplicate callable identity; declaration omitted", d.node, true)
			continue
		}
		ids[d.callable.ID] = true
		// Only surviving declarations resolve calls; an omitted duplicate must
		// not redirect calls to its own body.
		if d.object != nil {
			a.functions[d.object.Origin()] = d
		}
		declarations = append(declarations, d)
	}
	a.declarations = declarations
	return a, ctx.Err()
}

func (a *analyzer) sortDiagnostics() {
	sort.SliceStable(a.program.Diagnostics, func(i, j int) bool {
		x, y := a.program.Diagnostics[i], a.program.Diagnostics[j]
		if x.File != y.File {
			return x.File < y.File
		}
		if x.Span.Start.Offset != y.Span.Start.Offset {
			return x.Span.Start.Offset < y.Span.Start.Offset
		}
		if x.Code != y.Code {
			return x.Code < y.Code
		}
		return x.Message < y.Message
	})
}

func (a *analyzer) Import(path string) (*types.Package, error) {
	if err := a.ctx.Err(); err != nil {
		return nil, err
	}
	if path == "unsafe" {
		return types.Unsafe, nil
	}
	candidates := a.imports[path]
	if len(candidates) != 1 {
		if len(candidates) > 1 {
			return nil, fmt.Errorf("selected import %q is ambiguous across source packages", path)
		}
		return nil, fmt.Errorf("import %q is not available in selected sources (external source loading disabled)", path)
	}
	p := candidates[0]
	if p.state == 1 {
		return nil, fmt.Errorf("selected-source import cycle involving %q", path)
	}
	a.check(p)
	if p.checked == nil {
		return nil, fmt.Errorf("selected package %q could not be checked", path)
	}
	return p.checked, nil
}
func (a *analyzer) check(p *sourcePackage) {
	if p.state != 0 {
		return
	}
	p.state = 1
	files := make([]*ast.File, 0, len(p.files))
	for _, sf := range p.files {
		files = append(files, sf.ast)
	}
	config := types.Config{Importer: a, Error: func(err error) {
		if e, ok := err.(types.Error); ok {
			if path, ok := a.unloadedSpecs[e.Pos]; ok && strings.HasPrefix(e.Msg, "could not import ") {
				if pos, seen := a.unloaded[path]; !seen || e.Pos < pos {
					a.unloaded[path] = e.Pos
				}
				return
			}
			p.pending = append(p.pending, e)
		} else {
			a.program.Diagnostics = append(a.program.Diagnostics, sequence.Diagnostic{Code: "type-error", Message: err.Error(), Error: true})
		}
	}}
	p.checked, _ = config.Check(p.path, a.fset, files, p.info)
	p.state = 2
}
func (a *analyzer) parseErrors(err error, source sequence.Source) {
	if list, ok := err.(scanner.ErrorList); ok {
		for _, e := range list {
			offset := e.Pos.Offset
			if offset < 0 {
				offset = 0
			}
			if offset > len(source.Content) {
				offset = len(source.Content)
			}
			prefix := source.Content[:offset]
			pos := model.SourcePosition{Offset: offset, Line: bytes.Count(prefix, []byte{'\n'}) + 1, Column: offset - bytes.LastIndexByte(prefix, '\n')}
			a.program.Diagnostics = append(a.program.Diagnostics, sequence.Diagnostic{Code: "parse-error", Message: e.Msg, File: source.Path, Span: model.SourceSpan{Start: pos, End: pos}, Error: true})
		}
		return
	}
	a.program.Diagnostics = append(a.program.Diagnostics, sequence.Diagnostic{Code: "parse-error", Message: err.Error(), File: source.Path, Error: true})
}
func (a *analyzer) position(pos token.Pos) model.SourcePosition {
	p := a.fset.PositionFor(pos, false)
	return model.SourcePosition{Offset: p.Offset, Line: p.Line, Column: p.Column}
}
func (a *analyzer) location(n ast.Node) (string, model.SourceSpan) {
	if n == nil {
		return "", model.SourceSpan{}
	}
	return a.fset.PositionFor(n.Pos(), false).Filename, model.SourceSpan{Start: a.position(n.Pos()), End: a.position(n.End())}
}
func (a *analyzer) diagnostic(code, message string, n ast.Node, bad bool) {
	file, span := a.location(n)
	a.program.Diagnostics = append(a.program.Diagnostics, sequence.Diagnostic{Code: code, Message: message, File: file, Span: span, Error: bad})
}
func (a *analyzer) diagnosticAt(code, message string, pos token.Pos, bad bool) {
	p := a.position(pos)
	a.program.Diagnostics = append(a.program.Diagnostics, sequence.Diagnostic{Code: code, Message: message, File: a.fset.PositionFor(pos, false).Filename, Span: model.SourceSpan{Start: p, End: p}, Error: bad})
}
func typeName(t types.Type) string {
	if t == nil {
		return "<?>"
	}
	return types.TypeString(t, func(p *types.Package) string { return p.Path() })
}

// sourceTypeName renders t like typeName, but when go/types could not fully
// resolve it (types or array lengths from unloaded imports) it spells the
// whole source type expression, keeping the qualifiers written in the source.
func sourceTypeName(t types.Type, expr ast.Expr) string {
	if expr == nil || !unresolved(t) {
		return typeName(t)
	}
	return exprTypeName(expr)
}

// unresolved reports whether t contains an invalid type or an array whose
// length go/types could not evaluate.
func unresolved(t types.Type) bool {
	switch t := t.(type) {
	case nil:
		return false
	case *types.Basic:
		return t.Kind() == types.Invalid
	case *types.Array:
		return t.Len() < 0 || unresolved(t.Elem())
	case *types.Slice:
		return unresolved(t.Elem())
	case *types.Pointer:
		return unresolved(t.Elem())
	case *types.Map:
		return unresolved(t.Key()) || unresolved(t.Elem())
	case *types.Chan:
		return unresolved(t.Elem())
	case *types.Tuple:
		for v := range t.Variables() {
			if unresolved(v.Type()) {
				return true
			}
		}
	case *types.Signature:
		return unresolved(t.Params()) || unresolved(t.Results())
	case *types.Struct:
		for f := range t.Fields() {
			if unresolved(f.Type()) {
				return true
			}
		}
	case *types.Interface:
		for m := range t.ExplicitMethods() {
			if unresolved(m.Type()) {
				return true
			}
		}
		for e := range t.EmbeddedTypes() {
			if unresolved(e) {
				return true
			}
		}
	case *types.Named:
		return unresolvedArgs(t.TypeArgs())
	case *types.Alias:
		return unresolvedArgs(t.TypeArgs())
	}
	return false
}
func unresolvedArgs(args *types.TypeList) bool {
	for t := range args.Types() {
		if unresolved(t) {
			return true
		}
	}
	return false
}

// exprTypeName spells a type expression as written in the source.
func exprTypeName(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.ParenExpr:
		// Keep the parentheses: chan (<-chan T) differs from chan <-chan T.
		return "(" + exprTypeName(e.X) + ")"
	case *ast.StarExpr:
		return "*" + exprTypeName(e.X)
	case *ast.Ellipsis:
		return "..." + exprTypeName(e.Elt)
	case *ast.ArrayType:
		if e.Len == nil {
			return "[]" + exprTypeName(e.Elt)
		}
		return "[" + types.ExprString(e.Len) + "]" + exprTypeName(e.Elt)
	case *ast.MapType:
		return "map[" + exprTypeName(e.Key) + "]" + exprTypeName(e.Value)
	case *ast.ChanType:
		prefix := "chan "
		switch e.Dir {
		case ast.SEND:
			prefix = "chan<- "
		case ast.RECV:
			prefix = "<-chan "
		}
		return prefix + exprTypeName(e.Value)
	case *ast.FuncType:
		return "func" + funcTypeName(e)
	case *ast.StructType:
		fields := make([]string, 0, len(e.Fields.List))
		for _, f := range e.Fields.List {
			field := fieldName(f)
			if f.Tag != nil {
				field += " " + f.Tag.Value
			}
			fields = append(fields, field)
		}
		return "struct{" + strings.Join(fields, "; ") + "}"
	case *ast.InterfaceType:
		elems := make([]string, 0, len(e.Methods.List))
		for _, f := range e.Methods.List {
			if ft, ok := f.Type.(*ast.FuncType); ok && len(f.Names) == 1 {
				elems = append(elems, f.Names[0].Name+funcTypeName(ft))
				continue
			}
			elems = append(elems, exprTypeName(f.Type))
		}
		return "interface{" + strings.Join(elems, "; ") + "}"
	case *ast.IndexExpr:
		return exprTypeName(e.X) + "[" + exprTypeName(e.Index) + "]"
	case *ast.IndexListExpr:
		args := make([]string, len(e.Indices))
		for i, index := range e.Indices {
			args[i] = exprTypeName(index)
		}
		return exprTypeName(e.X) + "[" + strings.Join(args, ", ") + "]"
	}
	return types.ExprString(expr)
}

// fieldName renders a struct field or parameter group as "a, b T" or "T".
func fieldName(f *ast.Field) string {
	typ := exprTypeName(f.Type)
	if len(f.Names) == 0 {
		return typ
	}
	names := make([]string, len(f.Names))
	for i, n := range f.Names {
		names[i] = n.Name
	}
	return strings.Join(names, ", ") + " " + typ
}

// funcTypeName renders the parameters and results of a function type.
func funcTypeName(ft *ast.FuncType) string {
	group := func(list *ast.FieldList) []string {
		if list == nil {
			return nil
		}
		parts := make([]string, len(list.List))
		for i, f := range list.List {
			parts[i] = fieldName(f)
		}
		return parts
	}
	out := "(" + strings.Join(group(ft.Params), ", ") + ")"
	results := group(ft.Results)
	if len(results) == 1 && len(ft.Results.List[0].Names) == 0 {
		return out + " " + results[0]
	}
	if len(results) > 0 {
		out += " (" + strings.Join(results, ", ") + ")"
	}
	return out
}

// fieldTypes returns the source type expression of each parameter or result
// in list, or nil when the list does not match the n checked variables.
func fieldTypes(list *ast.FieldList, n int) []ast.Expr {
	if list == nil {
		return nil
	}
	exprs := make([]ast.Expr, 0, n)
	for _, f := range list.List {
		for range max(len(f.Names), 1) {
			exprs = append(exprs, f.Type)
		}
	}
	if len(exprs) != n {
		return nil
	}
	return exprs
}
func signatureName(ftype *ast.FuncType, sig *types.Signature) string {
	parts := make([]string, sig.Params().Len())
	exprs := fieldTypes(ftype.Params, len(parts))
	for i := range parts {
		t := sig.Params().At(i).Type()
		var expr ast.Expr
		if exprs != nil {
			expr = exprs[i]
		}
		if sig.Variadic() && i == len(parts)-1 {
			if s, ok := t.(*types.Slice); ok {
				if ellipsis, ok := expr.(*ast.Ellipsis); ok {
					expr = ellipsis.Elt
				}
				parts[i] = "..." + sourceTypeName(s.Elem(), expr)
				continue
			}
		}
		parts[i] = sourceTypeName(t, expr)
	}
	return "(" + strings.Join(parts, ",") + ")"
}
func returnsName(ftype *ast.FuncType, sig *types.Signature) string {
	if sig.Results().Len() == 0 {
		return ""
	}
	parts := make([]string, sig.Results().Len())
	exprs := fieldTypes(ftype.Results, len(parts))
	for i := range parts {
		var expr ast.Expr
		if exprs != nil {
			expr = exprs[i]
		}
		parts[i] = sourceTypeName(sig.Results().At(i).Type(), expr)
	}
	return strings.Join(parts, ", ")
}

// Parser recovery can fabricate signatures, expressions and closing delimiters.
// Do not expose a damaged region (or its nested literals) as a callable body.
func (a *analyzer) parserDamaged(sf *sourceFile, node ast.Node) bool {
	if sf.parseError == nil {
		return false
	}
	// BlockStmt.End may fall back to its last statement when '}' is absent,
	// leaving the EOF diagnostic outside the recovered node's reported span.
	switch node := node.(type) {
	case *ast.FuncDecl:
		if node.Body != nil && !node.Body.Rbrace.IsValid() {
			return true
		}
	case *ast.FuncLit:
		if node.Body == nil || !node.Body.Rbrace.IsValid() {
			return true
		}
	case *ast.ValueSpec:
		for _, value := range node.Values {
			if a.parserDamaged(sf, value) {
				return true
			}
		}
	case *ast.ParenExpr:
		if a.parserDamaged(sf, node.X) {
			return true
		}
	}
	issues, ok := sf.parseError.(scanner.ErrorList)
	if !ok {
		return true
	}
	_, span := a.location(node)
	if span.Start.Line == 0 || span.End.Line == 0 || span.End.Offset < span.Start.Offset {
		return true
	}
	for _, issue := range issues {
		if issue.Pos.Offset >= span.Start.Offset && issue.Pos.Offset <= span.End.Offset {
			return true
		}
	}
	return false
}

func (a *analyzer) collect(sf *sourceFile) {
	for _, node := range sf.ast.Decls {
		if fn, ok := node.(*ast.FuncDecl); ok {
			if fn.Body == nil || a.parserDamaged(sf, fn) {
				continue
			} // A missing or parser-damaged body is not an executable entry.
			obj, _ := sf.pkg.info.Defs[fn.Name].(*types.Func)
			qualified := sf.pkg.path + "." + fn.Name.Name
			params := "(?)"
			returns := ""
			participant := sf.pkg.path
			if obj != nil {
				sig := obj.Type().(*types.Signature)
				params = signatureName(fn.Type, sig)
				returns = returnsName(fn.Type, sig)
				if sig.Recv() != nil {
					recv := typeName(sig.Recv().Type())
					short := strings.TrimPrefix(recv, sf.pkg.path+".")
					short = strings.TrimPrefix(short, "*"+sf.pkg.path+".")
					if strings.HasPrefix(recv, "*") {
						short = "*" + short
					}
					qualified = sf.pkg.path + ".(" + short + ")." + fn.Name.Name
					participant = receiverParticipant(sig.Recv().Type())
				}
			} else if fn.Recv != nil {
				qualified = sf.pkg.path + ".(unresolved@" + a.suffix(fn) + ")." + fn.Name.Name
			}
			if fn.Name.Name == "init" {
				qualified += "@" + a.suffix(fn)
			}
			a.declare(sf, fn, fn.Body, nil, fn.Name.Name, qualified, participant, params, returns, obj)
		}
		if gen, ok := node.(*ast.GenDecl); ok && gen.Tok == token.VAR {
			for _, spec := range gen.Specs {
				if v, ok := spec.(*ast.ValueSpec); ok && len(v.Values) > 0 && !a.parserDamaged(sf, v) {
					a.declare(sf, v, nil, v.Values, "<initializer>", sf.pkg.path+".<initializer>@"+a.suffix(v), sf.pkg.path, "()", "", nil)
					if a.initializers++; a.firstInitializer == nil {
						a.firstInitializer = v
					}
				}
			}
		}
	}
	ast.Inspect(sf.ast, func(n ast.Node) bool {
		switch n.(type) {
		case *ast.FuncDecl, *ast.ValueSpec, *ast.FuncLit:
			if a.parserDamaged(sf, n) {
				return false
			}
		}
		if lit, ok := n.(*ast.FuncLit); ok {
			sig, _ := sf.pkg.info.TypeOf(lit).(*types.Signature)
			params, returns := "(?)", ""
			if sig != nil {
				params = signatureName(lit.Type, sig)
				returns = returnsName(lit.Type, sig)
			}
			d := a.declare(sf, lit, lit.Body, nil, "func", sf.pkg.path+".func@"+a.suffix(lit), sf.pkg.path, params, returns, nil)
			a.literals[lit] = d
		}
		return true
	})
}
func (a *analyzer) suffix(n ast.Node) string {
	p := a.fset.PositionFor(n.Pos(), false)
	return filepath.Base(p.Filename) + fmt.Sprintf(":%d:%d", p.Line, p.Column)
}

// receiverParticipant names a method's lifeline by its receiver's base type,
// so value and pointer receivers (and every type-parameter spelling of a
// generic receiver) share one participant; Qualified keeps the exact form.
func receiverParticipant(recv types.Type) string {
	if pointer, ok := types.Unalias(recv).(*types.Pointer); ok {
		recv = pointer.Elem()
	}
	if named, ok := types.Unalias(recv).(*types.Named); ok && named.Obj().Pkg() != nil {
		return named.Obj().Pkg().Path() + "." + named.Obj().Name()
	}
	return typeName(recv)
}
func (a *analyzer) declare(sf *sourceFile, node ast.Node, body *ast.BlockStmt, values []ast.Expr, name, qualified, participant, params, returns string, obj *types.Func) *declaration {
	file, span := a.location(node)
	selector := qualified + params
	d := &declaration{callable: sequence.Callable{ID: sf.pkg.context + "::" + selector, Selector: selector, Qualified: qualified, Name: name, Participant: sf.pkg.context + "::" + participant, Returns: returns, File: file, Span: span}, node: node, body: body, values: values, object: obj, pkg: sf.pkg}
	a.declarations = append(a.declarations, d)
	return d
}
