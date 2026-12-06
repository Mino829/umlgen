package golang

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/scanner"
	"go/token"
	"go/types"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/relations"
	sourcefiles "github.com/Mino829/umlgen/internal/scanner"
)

const SchemaVersion = "go-ast-v11"

func ParseFile(path string) (*model.SourceUnit, error) {
	source, err := sourcefiles.ReadSource(path)
	if err != nil {
		return nil, err
	}
	return ParseSource(path, source)
}

// ParseSource returns a content-dependent source unit. BindContext must run
// before package filtering, finalization or relation analysis.
func ParseSource(path string, source []byte) (*model.SourceUnit, error) {
	unit := model.NewSourceUnit("go", path, source)
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, source, parser.AllErrors)
	if err != nil {
		if syntaxErrors, ok := err.(scanner.ErrorList); ok {
			var sourceFile *token.File
			fset.Iterate(func(file *token.File) bool {
				sourceFile = file
				return false
			})
			for _, syntaxError := range syntaxErrors {
				physical := sourceFile.PositionFor(sourceFile.Pos(syntaxError.Pos.Offset), false)
				position := model.SourcePosition{Offset: physical.Offset, Line: physical.Line, Column: physical.Column}
				unit.Diagnostics = append(unit.Diagnostics, model.SourceDiagnostic{
					Code: "syntax-error", Span: model.SourceSpan{Start: position, End: position},
				})
			}
		}
		return unit, fmt.Errorf("Go syntax error: %w", err)
	}

	pkg := file.Name.Name
	unit.Package = model.PackageDeclaration{
		Name: pkg, Span: sourceSpan(fset, file.Package, file.Name.End()),
	}
	unit.Imports = parseImports(file, fset)
	var types []model.Type
	byName := map[string]int{}
	for _, declaration := range file.Decls {
		generic, ok := declaration.(*ast.GenDecl)
		if !ok || generic.Tok != token.TYPE {
			continue
		}
		for _, spec := range generic.Specs {
			typeSpec, ok := spec.(*ast.TypeSpec)
			if !ok {
				continue
			}
			parsed := parseType(typeSpec, fset, pkg, path, unit.Imports)
			byName[parsed.Name] = len(types)
			types = append(types, parsed)
		}
	}

	for _, declaration := range file.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok || function.Recv == nil || len(function.Recv.List) == 0 {
			continue
		}
		receiver := receiverName(function.Recv.List[0].Type)
		if receiver == "" {
			continue
		}
		index, declared := byName[receiver]
		if declared && types[index].Kind == model.Alias {
			continue
		}
		method := parseMethod(function.Name.Name, function.Type, fset, path, function.Pos())
		method.GoImports = unit.Imports
		method.PointerReceiver = isPointerReceiver(function.Recv.List[0].Type)
		method.TypeParameterNames = receiverParameters(function.Recv.List[0].Type)
		if declared {
			types[index].Methods = append(types[index].Methods, method)
			continue
		}
		byName[receiver] = len(types)
		types = append(types, model.Type{
			Package: pkg, PackageName: pkg, Name: receiver, Kind: model.Struct,
			Visibility: visibility(receiver), Imports: unit.Imports,
			Methods: []model.Method{method}, Source: path,
			ReceiverOnly: true,
		})
	}
	SortTypes(types)
	unit.Types = types
	return unit, nil
}

func parseType(spec *ast.TypeSpec, fset *token.FileSet, pkg, path string, imports []model.Import) model.Type {
	t := model.Type{
		Package: pkg, PackageName: pkg, Name: spec.Name.Name, Kind: model.Class,
		Visibility: visibility(spec.Name.Name), Imports: imports, Source: path,
		Line: fset.PositionFor(spec.Pos(), false).Line,
	}
	t.TypeParameterNames = typeParameterNames(spec.TypeParams)
	t.TypeParameters = typeParametersText(fset, spec.TypeParams)
	if spec.Assign.IsValid() {
		t.Kind = model.Alias
		return t
	}
	switch declared := spec.Type.(type) {
	case *ast.StructType:
		t.Kind = model.Struct
		parseStruct(&t, declared, fset)
	case *ast.InterfaceType:
		t.Kind = model.Interface
		parseInterface(&t, declared, fset)
	default:
		t.Fields = append(t.Fields, model.Field{
			Name: "value", Type: expressionText(fset, spec.Type), TypeReferenceText: referenceText(spec.Type),
			Visibility: model.Private, Source: path, Line: fset.PositionFor(spec.Pos(), false).Line,
		})
	}
	return t
}

func parseStruct(t *model.Type, declared *ast.StructType, fset *token.FileSet) {
	for _, field := range declared.Fields.List {
		fieldType := expressionText(fset, field.Type)
		if len(field.Names) == 0 {
			pos := fset.PositionFor(field.Type.Pos(), false)
			t.Extends = append(t.Extends, model.TypeReference{
				Name: fieldType, Source: t.Source, Line: pos.Line, Column: pos.Column,
			})
			continue
		}
		reference := referenceText(field.Type)
		for _, name := range field.Names {
			pos := fset.PositionFor(name.Pos(), false)
			t.Fields = append(t.Fields, model.Field{
				Name: name.Name, Type: fieldType, TypeReferenceText: reference, Visibility: visibility(name.Name),
				Source: t.Source, Line: pos.Line, Column: pos.Column,
			})
		}
	}
}

func parseInterface(t *model.Type, declared *ast.InterfaceType, fset *token.FileSet) {
	for _, field := range declared.Methods.List {
		if len(field.Names) == 0 {
			pos := fset.PositionFor(field.Type.Pos(), false)
			ref := model.TypeReference{
				Name: expressionText(fset, field.Type), Source: t.Source, Line: pos.Line, Column: pos.Column,
			}
			switch ast.Unparen(field.Type).(type) {
			case *ast.Ident, *ast.SelectorExpr, *ast.IndexExpr, *ast.IndexListExpr, *ast.InterfaceType:
				t.Extends = append(t.Extends, ref)
			default:
				// Unions, approximation terms and non-interface type literals.
				t.TypeSet = append(t.TypeSet, ref)
			}
			continue
		}
		function, ok := field.Type.(*ast.FuncType)
		if !ok {
			continue
		}
		for _, name := range field.Names {
			method := parseMethod(name.Name, function, fset, t.Source, name.Pos())
			method.GoImports = t.Imports
			method.TypeParameterNames = t.TypeParameterNames
			t.Methods = append(t.Methods, method)
		}
	}
}

func parseMethod(name string, function *ast.FuncType, fset *token.FileSet, source string, position token.Pos) model.Method {
	returnType, returnReferenceText := parseResults(function.Results, fset)
	return model.Method{
		Name: name, Visibility: visibility(name),
		Source: source, Line: fset.PositionFor(position, false).Line,
		Parameters: parseParameters(function.Params, fset),
		ReturnType: returnType, ReturnReferenceText: returnReferenceText,
	}
}

func parseParameters(fields *ast.FieldList, fset *token.FileSet) []model.Parameter {
	if fields == nil {
		return nil
	}
	var result []model.Parameter
	for _, field := range fields.List {
		parameterType := expressionText(fset, field.Type)
		reference := referenceText(field.Type)
		if len(field.Names) == 0 {
			result = append(result, model.Parameter{
				Type: parameterType, TypeReferenceText: reference,
				Line: fset.PositionFor(field.Type.Pos(), false).Line,
			})
			continue
		}
		for _, name := range field.Names {
			result = append(result, model.Parameter{
				Name: name.Name, Type: parameterType, TypeReferenceText: reference,
				Line: fset.PositionFor(name.Pos(), false).Line,
			})
		}
	}
	return result
}

// parseResults returns the displayed result types and, when a result type
// holds names that are no type references, the text to extract them from.
func parseResults(fields *ast.FieldList, fset *token.FileSet) (string, string) {
	if fields == nil || len(fields.List) == 0 {
		return "", ""
	}
	var result, references []string
	masked := false
	for _, field := range fields.List {
		resultType := expressionText(fset, field.Type)
		reference := referenceText(field.Type)
		if reference == "" {
			reference = resultType
		} else {
			masked = true
		}
		count := len(field.Names)
		if count == 0 {
			count = 1
		}
		for range count {
			result = append(result, resultType)
			references = append(references, reference)
		}
	}
	if len(result) == 1 {
		if masked {
			return result[0], references[0]
		}
		return result[0], ""
	}
	text := ""
	if masked {
		text = "(" + strings.Join(references, ", ") + ")"
	}
	return "(" + strings.Join(result, ", ") + ")", text
}

// referenceText omits names that are not type references (field, method,
// parameter and result names, tags, and array lengths) without flattening the
// type's structure. It returns "" when the display spelling needs no masking.
func referenceText(expression ast.Expr) string {
	masked := false
	ast.Inspect(expression, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.Field:
			masked = masked || len(node.Names) != 0 || node.Tag != nil
		case *ast.ArrayType:
			masked = masked || node.Len != nil
		}
		return !masked
	})
	if !masked {
		return ""
	}
	var text strings.Builder
	writeReferenceType(&text, expression)
	return text.String()
}

func writeReferenceType(text *strings.Builder, expression ast.Expr) {
	switch node := expression.(type) {
	case *ast.Ident:
		text.WriteString(node.Name)
	case *ast.SelectorExpr:
		writeReferenceType(text, node.X)
		text.WriteByte('.')
		text.WriteString(node.Sel.Name)
	case *ast.StarExpr:
		text.WriteByte('*')
		writeReferenceType(text, node.X)
	case *ast.ArrayType:
		text.WriteString("[]")
		writeReferenceType(text, node.Elt)
	case *ast.MapType:
		text.WriteString("map[")
		writeReferenceType(text, node.Key)
		text.WriteByte(']')
		writeReferenceType(text, node.Value)
	case *ast.ChanType:
		switch node.Dir {
		case ast.SEND:
			text.WriteString("chan<- ")
		case ast.RECV:
			text.WriteString("<-chan ")
		default:
			text.WriteString("chan ")
		}
		writeReferenceType(text, node.Value)
	case *ast.Ellipsis:
		text.WriteString("...")
		writeReferenceType(text, node.Elt)
	case *ast.IndexExpr:
		writeReferenceType(text, node.X)
		text.WriteByte('[')
		writeReferenceType(text, node.Index)
		text.WriteByte(']')
	case *ast.IndexListExpr:
		writeReferenceType(text, node.X)
		text.WriteByte('[')
		for i, argument := range node.Indices {
			if i > 0 {
				text.WriteByte(',')
			}
			writeReferenceType(text, argument)
		}
		text.WriteByte(']')
	case *ast.FuncType:
		text.WriteString("func(")
		writeReferenceFields(text, node.Params, ',')
		text.WriteByte(')')
		if node.Results != nil {
			text.WriteString(" (")
			writeReferenceFields(text, node.Results, ',')
			text.WriteByte(')')
		}
	case *ast.StructType:
		text.WriteString("struct{")
		writeReferenceFields(text, node.Fields, ';')
		text.WriteByte('}')
	case *ast.InterfaceType:
		text.WriteString("interface{")
		writeReferenceFields(text, node.Methods, ';')
		text.WriteByte('}')
	case *ast.ParenExpr:
		text.WriteByte('(')
		writeReferenceType(text, node.X)
		text.WriteByte(')')
	case *ast.UnaryExpr:
		text.WriteString(node.Op.String())
		writeReferenceType(text, node.X)
	case *ast.BinaryExpr:
		writeReferenceType(text, node.X)
		text.WriteString(node.Op.String())
		writeReferenceType(text, node.Y)
	}
}

func writeReferenceFields(text *strings.Builder, fields *ast.FieldList, separator byte) {
	for i, field := range fields.List {
		if i > 0 {
			text.WriteByte(separator)
		}
		writeReferenceType(text, field.Type)
	}
}

func parseImports(file *ast.File, fset *token.FileSet) []model.Import {
	var result []model.Import
	for _, imported := range file.Imports {
		path, err := strconv.Unquote(imported.Path.Value)
		if err != nil {
			continue
		}
		item := model.Import{Name: path, Span: sourceSpan(fset, imported.Pos(), imported.End())}
		if imported.Name != nil {
			item.Alias = imported.Name.Name
		}
		result = append(result, item)
	}
	return result
}

func sourceSpan(fset *token.FileSet, start, end token.Pos) model.SourceSpan {
	startPosition := fset.PositionFor(start, false)
	endPosition := fset.PositionFor(end, false)
	return model.SourceSpan{
		Start: model.SourcePosition{Offset: startPosition.Offset, Line: startPosition.Line, Column: startPosition.Column},
		End:   model.SourcePosition{Offset: endPosition.Offset, Line: endPosition.Line, Column: endPosition.Column},
	}
}

func expressionText(fset *token.FileSet, expression ast.Expr) string {
	var output bytes.Buffer
	if err := format.Node(&output, fset, expression); err != nil {
		return ""
	}
	return output.String()
}

func typeParameterNames(fields *ast.FieldList) []string {
	if fields == nil {
		return nil
	}
	var names []string
	for _, field := range fields.List {
		for _, name := range field.Names {
			names = append(names, name.Name)
		}
	}
	return names
}

// typeParametersText renders a type parameter list in the angle-bracket form
// the Java parser uses, e.g. [K comparable, V int | string] -> <K comparable, V int | string>.
func typeParametersText(fset *token.FileSet, fields *ast.FieldList) string {
	if fields == nil || len(fields.List) == 0 {
		return ""
	}
	parts := make([]string, 0, len(fields.List))
	for _, field := range fields.List {
		names := make([]string, len(field.Names))
		for i, name := range field.Names {
			names[i] = name.Name
		}
		// Collapse multi-line constraints (inline interfaces) onto one line so
		// the PlantUML class name stays single-line.
		parts = append(parts, strings.Join(names, ", ")+" "+singleLine(expressionText(fset, field.Type)))
	}
	return "<" + strings.Join(parts, ", ") + ">"
}

// singleLine joins gofmt output lines with "; " the way Go would accept it on
// one line, e.g. "interface {\n\t~int\n\tString() string\n}" ->
// "interface { ~int; String() string }".
func singleLine(text string) string {
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	joined := strings.Join(lines, "; ")
	joined = strings.ReplaceAll(joined, "{; ", "{ ")
	return strings.ReplaceAll(joined, "; }", " }")
}

func receiverParameters(expression ast.Expr) []string {
	switch value := expression.(type) {
	case *ast.StarExpr:
		return receiverParameters(value.X)
	case *ast.IndexExpr:
		if name, ok := value.Index.(*ast.Ident); ok {
			return []string{name.Name}
		}
	case *ast.IndexListExpr:
		var names []string
		for _, argument := range value.Indices {
			if name, ok := argument.(*ast.Ident); ok {
				names = append(names, name.Name)
			}
		}
		return names
	}
	return nil
}

func receiverName(expression ast.Expr) string {
	switch value := expression.(type) {
	case *ast.Ident:
		return value.Name
	case *ast.StarExpr:
		return receiverName(value.X)
	case *ast.IndexExpr:
		return receiverName(value.X)
	case *ast.IndexListExpr:
		return receiverName(value.X)
	default:
		return ""
	}
}

func isPointerReceiver(expression ast.Expr) bool {
	switch value := expression.(type) {
	case *ast.StarExpr:
		return true
	case *ast.IndexExpr:
		return isPointerReceiver(value.X)
	case *ast.IndexListExpr:
		return isPointerReceiver(value.X)
	default:
		return false
	}
}

func visibility(name string) model.Visibility {
	for _, first := range name {
		if unicode.IsUpper(first) {
			return model.Public
		}
		break
	}
	return model.Private
}

// BindContext binds one file's syntax declarations to its current module and
// directory. It must run after cache storage so module paths are never persisted.
// root is the analysed source root: go.mod is searched no higher than
// scanner.Boundary, the file's Git work tree or else root.
func BindContext(unit *model.SourceUnit, root string) {
	unit.PackagePath, unit.PackageContext = packagePath(unit.Path, unit.Package.Name, root)
	for i := range unit.Types {
		unit.Types[i].Package = unit.PackagePath
	}
}

func packagePath(sourcePath, packageName, root string) (string, string) {
	directory := filepath.Dir(sourcePath)
	absolute, err := filepath.Abs(directory)
	if err == nil {
		directory = absolute
	}
	if root != "" {
		if absolute, err := filepath.Abs(root); err == nil {
			root = absolute
		}
	}
	boundary := sourcefiles.Boundary(directory, root)
	for current := directory; ; current = filepath.Dir(current) {
		moduleFile := filepath.Join(current, "go.mod")
		if data, readErr := sourcefiles.ReadConfig(moduleFile); readErr == nil {
			module := ModuleName(data)
			if module == "" {
				break
			}
			relative, relErr := filepath.Rel(current, directory)
			if relErr != nil || relative == "." {
				return module, current
			}
			return strings.TrimSuffix(module, "/") + "/" + filepath.ToSlash(relative), current
		}
		if current == boundary {
			break
		}
		parent := filepath.Dir(current)
		if parent == current {
			break
		}
	}
	return packageName, directory
}

// ModuleName reads the parser's lexical module directive without interpreting
// build configuration. Both working-tree and Git-snapshot binding use it.
// A quoted path is unquoted as go.mod allows; a malformed quote yields "".
func ModuleName(content []byte) string {
	for len(content) > 0 {
		line, rest, _ := bytes.Cut(content, []byte{'\n'})
		content = rest
		fields := bytes.Fields(line)
		if len(fields) >= 2 && bytes.Equal(fields[0], []byte("module")) {
			module := string(fields[1])
			if module[0] == '"' || module[0] == '`' {
				module, _ = strconv.Unquote(module)
			}
			return module
		}
	}
	return ""
}

func Finalize(types []model.Type) []model.Type {
	return finalize(types, false)
}

// FinalizeWithEvidence also records the declarations supporting syntactic
// interface matches; it does not perform compiler-level verification.
func FinalizeWithEvidence(types []model.Type) []model.Type {
	return finalize(types, true)
}

func finalize(types []model.Type, withEvidence bool) []model.Type {
	merged := make([]model.Type, 0, len(types))
	indexes := map[string]int{}
	for _, current := range types {
		current.ImplementationMethods = nil
		key := current.QualifiedName()
		if index, ok := indexes[key]; ok {
			mergeType(&merged[index], current)
			continue
		}
		indexes[key] = len(merged)
		// A class projection may merge imports, but must never append into its
		// source unit's canonical slice. Defer allocation until imports grow.
		current.Imports = current.Imports[:len(current.Imports):len(current.Imports)]
		merged = append(merged, current)
	}
	declarations := merged[:0]
	for _, current := range merged {
		if current.Kind != model.Alias {
			declarations = append(declarations, current)
		}
	}
	merged = declarations
	if slices.ContainsFunc(merged, func(t model.Type) bool { return t.Kind == model.Interface }) {
		index := relations.NewIndex(merged)
		classifyInterfaceElements(merged, index)
		inferImplementations(merged, types, index, withEvidence)
	}
	SortTypes(merged)
	return merged
}

func mergeType(target *model.Type, source model.Type) {
	target.ReceiverOnly = target.ReceiverOnly && source.ReceiverOnly
	if target.Line == 0 && source.Line != 0 {
		target.Source = source.Source
		target.Line = source.Line
	}
	if !source.ReceiverOnly {
		target.TypeParameterNames = source.TypeParameterNames
		target.TypeParameters = source.TypeParameters
	}
	if target.Kind == model.Struct && source.Kind != model.Struct {
		target.Kind = source.Kind
	}
	target.Fields = appendUniqueFields(target.Fields, source.Fields...)
	target.Methods = appendUniqueMethods(target.Methods, source.Methods...)
	target.Extends = appendUnique(target.Extends, source.Extends...)
	if len(source.TypeSet) != 0 {
		target.TypeSet = appendUnique(slices.Clip(target.TypeSet), source.TypeSet...)
	}
	target.Implements = appendUnique(target.Implements, source.Implements...)
	// Parts of one type from files with different changes mean the type existed
	// before and still exists, so it was modified regardless of merge order.
	if source.Change != target.Change {
		target.Change = model.Modified
	}
	for _, imported := range source.Imports {
		found := false
		for _, existing := range target.Imports {
			if existing.Name == imported.Name && existing.Alias == imported.Alias &&
				existing.Static == imported.Static && existing.Wildcard == imported.Wildcard {
				found = true
				break
			}
		}
		if !found {
			target.Imports = append(target.Imports, imported)
		}
	}
}

// Named terms need package context. Keep unknown names as possible external
// interface embeddings; the syntax parser does not load external packages.
func classifyInterfaceElements(declarations []model.Type, index *relations.Index) {
	for i := range declarations {
		t := &declarations[i]
		if t.Kind != model.Interface {
			continue
		}
		var parents []model.TypeReference
		for j, ref := range t.Extends {
			if isNamedTypeRestriction(*t, ref.Name, index) {
				if parents == nil {
					parents = slices.Clone(t.Extends[:j:j])
					t.TypeSet = slices.Clip(t.TypeSet)
				}
				t.TypeSet = append(t.TypeSet, ref)
			} else if parents != nil {
				parents = append(parents, ref)
			}
		}
		if parents != nil {
			t.Extends = parents
			slices.SortStableFunc(t.TypeSet, func(a, b model.TypeReference) int {
				if a.Line != b.Line {
					return a.Line - b.Line
				}
				return a.Column - b.Column
			})
		}
	}
}

func isNamedTypeRestriction(owner model.Type, text string, index *relations.Index) bool {
	if resolved, ok := index.Resolve(owner, text, relations.Inheritance); ok {
		declared, _ := index.Type(resolved)
		return !declared.ReceiverOnly && declared.Kind != model.Interface
	}
	builtin, ok := types.Universe.Lookup(text).(*types.TypeName)
	if !ok {
		return false
	}
	name := text
	if owner.Package != "" {
		name = owner.Package + "." + name
	}
	if declared, ok := index.Type(name); ok && !declared.ReceiverOnly {
		return declared.Kind != model.Interface
	}
	iface, ok := builtin.Type().Underlying().(*types.Interface)
	return !ok || !iface.IsMethodSet() // comparable is a constraint, not a method set.
}

func inferImplementations(types, declarations []model.Type, index *relations.Index, withEvidence bool) {
	inference := implementationInference{
		index:      index,
		local:      make(map[string]bool, len(declarations)),
		packages:   make(map[string][]string),
		signatures: make(map[*model.Method]string),
	}
	for _, t := range declarations {
		if !t.ReceiverOnly {
			inference.local[t.QualifiedName()] = true
		}
		if t.PackageName != "" && !slices.Contains(inference.packages[t.Package], t.PackageName) {
			inference.packages[t.Package] = append(inference.packages[t.Package], t.PackageName)
		}
	}
	type contractSet struct {
		name    string
		methods []matchedMethod
	}
	var required []contractSet
	for _, contract := range types {
		if contract.Kind != model.Interface {
			continue
		}
		// Unresolved embeddings or signatures make the contract incomplete.
		methods, complete := inference.methodSet(contract, map[string]bool{}, false)
		if complete && len(methods) != 0 {
			required = append(required, contractSet{contract.QualifiedName(), methods})
		}
	}
	if len(required) == 0 {
		return
	}
	for i := range types {
		candidate := &types[i]
		if candidate.Kind == model.Interface {
			continue
		}
		source, line := candidate.Source, candidate.Line
		if line == 0 {
			for _, method := range candidate.Methods {
				if method.Line != 0 {
					source, line = method.Source, method.Line
					break
				}
			}
		}
		// UML represents both T and *T. Prefer value method evidence when possible.
		valueMethods, _ := inference.methodSet(*candidate, map[string]bool{}, false)
		pointerMethods, _ := inference.methodSet(*candidate, map[string]bool{}, true)
		value, pointer := indexMethods(valueMethods), indexMethods(pointerMethods)
		for _, contract := range required {
			matched := value
			if !implements(matched, contract.methods) {
				matched = pointer
				if !implements(matched, contract.methods) {
					continue
				}
			}
			candidate.Implements = appendUnique(candidate.Implements, model.TypeReference{
				Name: contract.name, Source: source, Line: line, Inferred: true,
			})
			if withEvidence {
				for _, requirement := range contract.methods {
					method := matched[requirement.key]
					candidate.ImplementationMethods = append(candidate.ImplementationMethods, model.ImplementationMethod{
						Interface: contract.name, Signature: methodSignature(*requirement.method), Source: method.Source, Line: method.Line,
					})
				}
			}
		}
	}
}

type matchedMethod struct {
	key    string
	method *model.Method
}

type implementationInference struct {
	index      *relations.Index
	local      map[string]bool
	packages   map[string][]string
	signatures map[*model.Method]string
}

func (inference *implementationInference) methodSet(current model.Type, seen map[string]bool, includePointer bool) ([]matchedMethod, bool) {
	qualified := current.QualifiedName()
	if seen[qualified] {
		return nil, true
	}
	seen[qualified] = true
	// Matching methods alone cannot establish satisfaction of a type set.
	complete := len(current.TypeSet) == 0
	var methods []matchedMethod
	for i := range current.Methods {
		method := &current.Methods[i]
		if !includePointer && method.PointerReceiver {
			continue
		}
		key, ok := inference.signatures[method]
		if !ok {
			key = inference.signature(current.Package, method)
			inference.signatures[method] = key
		}
		if key == "" {
			complete = false
			continue
		}
		methods = append(methods, matchedMethod{key, method})
	}
	for _, embedded := range current.Extends {
		resolved, ok := inference.index.Resolve(current, embedded.Name, relations.Inheritance)
		if !ok {
			complete = false
			continue
		}
		parent, ok := inference.index.Type(resolved)
		if !ok {
			complete = false
			continue
		}
		parentMethods, parentComplete := inference.methodSet(parent, seen, includePointer)
		complete = complete && parentComplete
		for _, method := range parentMethods {
			if !slices.ContainsFunc(methods, func(existing matchedMethod) bool { return existing.key == method.key }) {
				methods = append(methods, method)
			}
		}
	}
	return methods, complete
}

func indexMethods(methods []matchedMethod) map[string]*model.Method {
	if len(methods) == 0 {
		return nil
	}
	available := make(map[string]*model.Method, len(methods))
	for _, method := range methods {
		available[method.key] = method.method
	}
	return available
}

func implements(methods map[string]*model.Method, required []matchedMethod) bool {
	for _, method := range required {
		if methods[method.key] == nil {
			return false
		}
	}
	return true
}

// signature canonicalizes type names, without changing the displayed spelling
// or asking the Go toolchain to load packages. An empty key is not comparable.
func (inference *implementationInference) signature(pkg string, method *model.Method) string {
	raw := methodSignature(*method)
	// Parse the whole function type so variadics and multiple results keep
	// their structure. Names of top-level parameters and results are omitted.
	expr, err := parser.ParseExpr("func" + raw[len(method.Name):])
	if err != nil {
		return ""
	}
	dotImport := slices.ContainsFunc(method.GoImports, func(imp model.Import) bool { return imp.Alias == "." })
	fset := token.NewFileSet()
	emptyInterface := ast.InterfaceType{Methods: &ast.FieldList{}}
	var emptyInterfaceText string
	comparable := true
	var visit func(ast.Node) bool
	visit = func(node ast.Node) bool {
		if !comparable {
			return false
		}
		switch node := node.(type) {
		case *ast.FuncType:
			for _, fields := range []*ast.FieldList{node.Params, node.Results} {
				if fields == nil {
					continue
				}
				for i := 0; i < len(fields.List); i++ {
					field := fields.List[i]
					ast.Inspect(field.Type, visit)
					count := len(field.Names)
					field.Names = nil
					for j := 1; j < count; j++ {
						i++
						fields.List = slices.Insert(fields.List, i, field)
					}
				}
			}
			return false
		case *ast.Field:
			for _, name := range node.Names {
				if name.Name != "_" && !ast.IsExported(name.Name) {
					name.Name = qualifiedIdentifier(pkg, name.Name)
				}
			}
			ast.Inspect(node.Type, visit)
			return false
		case *ast.SelectorExpr:
			qualifier, ok := node.X.(*ast.Ident)
			if !ok {
				comparable = false
				return false
			}
			importPath := inference.importPath(method.GoImports, qualifier.Name)
			if importPath == "" {
				comparable = false
				return false
			}
			qualifier.Name = strconv.Quote(importPath)
			return false
		case *ast.Ident:
			if index := slices.Index(method.TypeParameterNames, node.Name); index >= 0 {
				node.Name = "$" + strconv.Itoa(index)
				return false
			}
			if inference.local[pkg+"."+node.Name] {
				node.Name = qualifiedIdentifier(pkg, node.Name)
			} else if dotImport && ast.IsExported(node.Name) {
				importPath := inference.dotImportPath(method.GoImports, node.Name)
				if importPath == "" {
					comparable = false
					return false
				}
				node.Name = qualifiedIdentifier(importPath, node.Name)
			} else if node.Name == "any" {
				// Use the printer's spelling, including its brace whitespace.
				if emptyInterfaceText == "" {
					emptyInterfaceText = expressionText(fset, &emptyInterface)
				}
				node.Name = emptyInterfaceText
			} else if _, builtin := types.Universe.Lookup(node.Name).(*types.TypeName); !builtin {
				node.Name = qualifiedIdentifier(pkg, node.Name)
			}
		case *ast.InterfaceType:
			if len(node.Methods.List) == 0 {
				*node = emptyInterface
			}
		}
		return true
	}
	ast.Inspect(expr, visit)
	if !comparable {
		return ""
	}
	name := method.Name
	if !ast.IsExported(name) {
		name = qualifiedIdentifier(pkg, name)
	}
	return name + expressionText(fset, expr)
}

func qualifiedIdentifier(pkg, name string) string {
	return strconv.Quote(pkg) + "." + name
}

func (inference *implementationInference) importPath(imports []model.Import, qualifier string) string {
	var match string
	for _, imp := range imports {
		switch {
		case imp.Alias != "":
			if imp.Alias != qualifier {
				continue
			}
		case len(inference.packages[imp.Name]) != 0:
			names := inference.packages[imp.Name]
			if !slices.Contains(names, qualifier) {
				continue
			}
			if len(names) != 1 {
				return ""
			}
		default:
			if path.Base(imp.Name) != qualifier && inferredImportName(imp.Name) != qualifier {
				continue
			}
		}
		if match != "" && match != imp.Name {
			return ""
		}
		match = imp.Name
	}
	return match
}

// Without a parsed package clause, use conventional import-path spellings.
func inferredImportName(importPath string) string {
	name := path.Base(importPath)
	stem, version := "", ""
	if strings.HasPrefix(importPath, "gopkg.in/") {
		if i := strings.LastIndex(name, ".v"); i > 0 {
			stem, version = name[:i], name[i+2:]
		}
	} else if strings.HasPrefix(name, "v") && strings.Contains(importPath, "/") {
		stem, version = path.Base(path.Dir(importPath)), name[1:]
	}
	if version != "" && strings.Trim(version, "0123456789") == "" {
		name = stem
	}
	return strings.TrimSuffix(strings.TrimPrefix(name, "go-"), "-go")
}

// A dot import can only bind an exported name. An unanalysed dot import
// leaves that binding uncertain, even if another import has a matching type.
func (inference *implementationInference) dotImportPath(imports []model.Import, name string) string {
	var match string
	for _, imp := range imports {
		if imp.Alias != "." {
			continue
		}
		if len(inference.packages[imp.Name]) != 1 {
			return ""
		}
		if inference.local[imp.Name+"."+name] {
			if match != "" && match != imp.Name {
				return ""
			}
			match = imp.Name
		}
	}
	return match
}

func methodSignature(method model.Method) string {
	var parameters []string
	for _, parameter := range method.Parameters {
		parameters = append(parameters, parameter.Type)
	}
	return method.Name + "(" + strings.Join(parameters, ",") + ")" + method.ReturnType
}

func appendUnique(values []model.TypeReference, additional ...model.TypeReference) []model.TypeReference {
	seen := make(map[model.TypeReference]bool, len(values)+len(additional))
	for _, value := range values {
		seen[value] = true
	}
	for _, value := range additional {
		if value.Name != "" && !seen[value] {
			values = append(values, value)
			seen[value] = true
		}
	}
	return values
}

func appendUniqueFields(fields []model.Field, additional ...model.Field) []model.Field {
	seen := map[string]bool{}
	for _, field := range fields {
		seen[field.Name+"\x00"+field.Type] = true
	}
	for _, field := range additional {
		key := field.Name + "\x00" + field.Type
		if !seen[key] {
			fields = append(fields, field)
			seen[key] = true
		}
	}
	return fields
}

func appendUniqueMethods(methods []model.Method, additional ...model.Method) []model.Method {
	seen := map[string]bool{}
	for _, method := range methods {
		seen[methodSignature(method)] = true
	}
	for _, method := range additional {
		key := methodSignature(method)
		if !seen[key] {
			methods = append(methods, method)
			seen[key] = true
		}
	}
	return methods
}

func SortTypes(types []model.Type) {
	sort.Slice(types, func(i, j int) bool {
		return types[i].QualifiedName() < types[j].QualifiedName()
	})
}
