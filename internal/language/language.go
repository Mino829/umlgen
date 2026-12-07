package language

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Mino829/umlgen/internal/csharp"
	"github.com/Mino829/umlgen/internal/golang"
	"github.com/Mino829/umlgen/internal/java"
	"github.com/Mino829/umlgen/internal/kotlin"
	"github.com/Mino829/umlgen/internal/language/langspec"
	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/python"
	"github.com/Mino829/umlgen/internal/scanner"
	"github.com/Mino829/umlgen/internal/typescript"
)

// Parser parses one registered language. Name, DisplayName, Extensions and
// MatchesPath report the corresponding facts of Spec.
type Parser interface {
	Spec() *langspec.Spec
	Name() string
	DisplayName() string
	Extensions() []string
	MatchesPath(string) bool
	CacheSchema() string
	ParseFile(string) (*model.SourceUnit, error)
	ParseSource(string, []byte) (*model.SourceUnit, error)
	// RecoverDeclaredPackage independently verifies a package declaration when
	// a full parse fails. An empty result means the package cannot be
	// identified.
	RecoverDeclaredPackage(path string, source []byte) string
	// BindContext applies filesystem context to one file's syntax declarations.
	// Call after cache storage and before filtering or Finalize. root is the
	// scan target directory holding the file: languages that name packages
	// from project markers search them up to the enclosing Git repository
	// root, or up to root outside a repository.
	BindContext(unit *model.SourceUnit, root string)
	// Link binds names across the bound units of one snapshot. Languages whose
	// Spec is Linked need it before types are filtered, copied or finalized;
	// it does nothing for the others.
	Link([]*model.SourceUnit)
	Finalize([]model.Type, bool) []model.Type
}

type javaParser struct{}
type goParser struct{}
type csharpParser struct{ projects *csharp.WorkingProjects }

// typeScriptParser binds through workspace, the package manifests of one
// analysis run (see ForRun); the registered parser has none and reads them
// for every file.
type typeScriptParser struct {
	workspace *typescript.Workspace
	bounds    *typescript.Bounds
}
type kotlinParser struct{}
type pythonParser struct{}

// jvmParser parses Java and Kotlin files of one run; each file goes to the
// member parser that matches its path.
type jvmParser struct{}

// parsers holds the parser of every langspec language.
var parsers = map[string]Parser{
	langspec.Java.Name:       javaParser{},
	langspec.Go.Name:         goParser{},
	langspec.CSharp.Name:     csharpParser{},
	langspec.TypeScript.Name: typeScriptParser{},
	langspec.Kotlin.Name:     kotlinParser{},
	langspec.Python.Name:     pythonParser{},
	langspec.JVM.Name:        jvmParser{},
}

// Register adds p and its Spec to the registries until the returned function
// is called. It lets tests exercise registry-driven plumbing with a language
// that lacks optional support; it is not safe for concurrent use.
func Register(p Parser) (unregister func()) {
	name := p.Spec().Name
	undo := langspec.Register(p.Spec())
	parsers[name] = p
	return func() {
		delete(parsers, name)
		undo()
	}
}

// Names returns the registered language names in registration order.
func Names() []string {
	names := make([]string, 0, len(langspec.All()))
	for _, spec := range langspec.All() {
		names = append(names, spec.Name)
	}
	return names
}

// DisplayNames returns the registered display names in registration order.
func DisplayNames() []string {
	names := make([]string, 0, len(langspec.All()))
	for _, spec := range langspec.All() {
		names = append(names, spec.DisplayName)
	}
	return names
}

// Enumerate joins items as an English list: "a", "a or b", "a, b, or c".
func Enumerate(items []string, conjunction string) string {
	switch len(items) {
	case 0:
		return ""
	case 1:
		return items[0]
	case 2:
		return items[0] + " " + conjunction + " " + items[1]
	default:
		return strings.Join(items[:len(items)-1], ", ") + ", " + conjunction + " " + items[len(items)-1]
	}
}

// selectionFlags lists the --language flags that choose among specs.
func selectionFlags(specs []*langspec.Spec) string {
	flags := make([]string, len(specs))
	for i, spec := range specs {
		flags[i] = "--language " + spec.Name
	}
	return Enumerate(flags, "or")
}

// SelectionHint names the --language flags of every registered language.
func SelectionHint() string { return selectionFlags(langspec.All()) }

func ForName(name string) (Parser, error) {
	if spec := langspec.ByName(strings.ToLower(strings.TrimSpace(name))); spec != nil {
		if p := parsers[spec.Name]; p != nil {
			return p, nil
		}
	}
	if strings.Contains(name, ",") {
		var listed []string
		for _, part := range strings.Split(name, ",") {
			listed = append(listed, strings.ToLower(strings.TrimSpace(part)))
		}
		for _, group := range langspec.Groups() {
			if len(listed) == len(group.Members) && !slices.ContainsFunc(group.Members, func(m *langspec.Spec) bool { return !slices.Contains(listed, m.Name) }) {
				return nil, fmt.Errorf("%q is not a language; use --language %s to analyse %s together", name, group.Name, group.DisplayName)
			}
		}
	}
	return nil, fmt.Errorf("unsupported language %q; supported languages: auto, %s", name, strings.Join(Names(), ", "))
}

// Members returns the parsers that parse the files of p: the member parsers
// of a language group, otherwise p itself.
func Members(p Parser) []Parser {
	if _, ok := p.(jvmParser); ok {
		return []Parser{javaParser{}, kotlinParser{}}
	}
	return []Parser{p}
}

// ForPath returns the member of p that parses path, or p when none does.
func ForPath(p Parser, path string) Parser {
	for _, m := range Members(p) {
		if m.MatchesPath(path) {
			return m
		}
	}
	return p
}

// ForRun scopes project metadata caches to one analysis run.
func ForRun(p Parser) Parser {
	switch p.(type) {
	case csharpParser:
		return csharpParser{projects: &csharp.WorkingProjects{}}
	case typeScriptParser:
		return typeScriptParser{workspace: typescript.NewWorkspace(), bounds: typescript.NewBounds()}
	default:
		return p
	}
}

func Select(configured string, targets, excludes, changedPaths []string) (Parser, error) {
	return SelectContext(context.Background(), configured, targets, excludes, changedPaths)
}

// SelectContext is Select with automatic detection stopping when ctx ends.
// Detection keeps the languages it found, never the paths it walked.
func SelectContext(ctx context.Context, configured string, targets, excludes, changedPaths []string) (Parser, error) {
	configured = strings.ToLower(strings.TrimSpace(configured))
	if configured != "" && configured != "auto" {
		return ForName(configured)
	}
	name, err := detect(ctx, targets, excludes, changedPaths)
	if err != nil {
		return nil, err
	}
	return ForName(name)
}

func detect(ctx context.Context, targets, excludes, changedPaths []string) (string, error) {
	if len(changedPaths) > 0 {
		if detected, ok, err := detectPaths(changedPaths); ok || err != nil {
			return detected, err
		}
	}
	var extensions []string
	for _, spec := range langspec.All() {
		extensions = append(extensions, spec.Extensions...)
	}
	var found []*langspec.Spec
	err := scanner.WalkSourceFiles(ctx, targets, excludes, func(path string) error {
		found = addLanguage(found, path)
		return nil
	}, extensions...)
	if err != nil {
		return "", err
	}
	if detected, ok, detectErr := reportLanguages(found); ok && detectErr == nil {
		return detected, detectErr
	} else if detectErr != nil {
		if marker := detectProjectMarker(targets); marker != "" {
			return marker, nil
		}
		return "", detectErr
	}
	if marker := detectProjectMarker(targets); marker != "" {
		return marker, nil
	}
	return "", errorsForDetection()
}

func detectPaths(paths []string) (string, bool, error) {
	var found []*langspec.Spec
	for _, path := range paths {
		found = addLanguage(found, path)
	}
	return reportLanguages(found)
}

func addLanguage(found []*langspec.Spec, path string) []*langspec.Spec {
	if spec := langspec.ForSource(path); spec != nil && !slices.Contains(found, spec) {
		found = append(found, spec)
	}
	return found
}

func reportLanguages(found []*langspec.Spec) (string, bool, error) {
	switch len(found) {
	case 0:
		return "", false, nil
	case 1:
		return found[0].Name, true, nil
	}
	// Report languages in registration order, not discovery order.
	slices.SortFunc(found, func(a, b *langspec.Spec) int {
		return slices.Index(langspec.All(), a) - slices.Index(langspec.All(), b)
	})
	names := make([]string, len(found))
	for i, spec := range found {
		names[i] = spec.DisplayName
	}
	subject := Enumerate(names, "and")
	if len(found) == 2 {
		subject = "both " + subject
	}
	return "", true, fmt.Errorf("%s sources were found; select one with %s", subject, selectionFlags(found))
}

func detectProjectMarker(targets []string) string {
	specs := slices.Clone(langspec.All())
	slices.SortStableFunc(specs, func(a, b *langspec.Spec) int { return cmp.Compare(b.MarkerPrecedence, a.MarkerPrecedence) })
	for _, target := range targets {
		info, err := os.Stat(target)
		if err != nil {
			continue
		}
		directory := target
		if !info.IsDir() {
			directory = filepath.Dir(target)
		}
		absolute, err := filepath.Abs(directory)
		if err == nil {
			directory = absolute
		}
		// Markers above the target's Git work tree (or the target itself
		// outside one) belong to unrelated projects.
		boundary := scanner.Boundary(directory, directory)
		for current := directory; ; current = filepath.Dir(current) {
			for _, spec := range specs {
				for _, marker := range spec.ProjectMarkers {
					if markerExists(current, marker) {
						return spec.Name
					}
				}
			}
			if current == boundary {
				break
			}
			parent := filepath.Dir(current)
			if parent == current {
				break
			}
		}
	}
	return ""
}

// markerExists reports whether directory holds marker, a file name or a
// filepath.Match pattern matched against its entry names (never the path, so
// metacharacters in the directory name stay literal), as a regular file.
func markerExists(directory, marker string) bool {
	if !langspec.IsMarkerPattern(marker) {
		return scanner.IsRegularFile(filepath.Join(directory, marker))
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if matched, _ := filepath.Match(marker, entry.Name()); matched && entry.Type().IsRegular() {
			return true
		}
	}
	return false
}

func errorsForDetection() error {
	return errors.New("no " + Enumerate(DisplayNames(), "or") + " source files found; select a source directory or set --language")
}

func (javaParser) Spec() *langspec.Spec         { return langspec.Java }
func (javaParser) Name() string                 { return langspec.Java.Name }
func (javaParser) DisplayName() string          { return langspec.Java.DisplayName }
func (javaParser) Extensions() []string         { return langspec.Java.Extensions }
func (javaParser) MatchesPath(path string) bool { return langspec.Java.MatchesPath(path) }
func (javaParser) CacheSchema() string          { return java.SchemaVersion }
func (javaParser) ParseFile(path string) (*model.SourceUnit, error) {
	return java.ParseFile(path)
}
func (javaParser) ParseSource(path string, source []byte) (*model.SourceUnit, error) {
	return java.ParseSource(path, source)
}
func (javaParser) RecoverDeclaredPackage(_ string, source []byte) string {
	return java.RecoverDeclaredPackage(source)
}
func (javaParser) BindContext(unit *model.SourceUnit, _ string) {
	unit.PackagePath = unit.Package.Name
}
func (javaParser) Finalize(types []model.Type, _ bool) []model.Type {
	java.SortTypes(types)
	return types
}

func (goParser) Spec() *langspec.Spec         { return langspec.Go }
func (goParser) Name() string                 { return langspec.Go.Name }
func (goParser) DisplayName() string          { return langspec.Go.DisplayName }
func (goParser) Extensions() []string         { return langspec.Go.Extensions }
func (goParser) MatchesPath(path string) bool { return langspec.Go.MatchesPath(path) }
func (goParser) CacheSchema() string          { return golang.SchemaVersion }
func (goParser) ParseFile(path string) (*model.SourceUnit, error) {
	return golang.ParseFile(path)
}
func (goParser) ParseSource(path string, source []byte) (*model.SourceUnit, error) {
	return golang.ParseSource(path, source)
}
func (goParser) RecoverDeclaredPackage(path string, source []byte) string {
	file, err := parser.ParseFile(token.NewFileSet(), path, source, parser.PackageClauseOnly|parser.DeclarationErrors)
	if err == nil {
		return file.Name.Name
	}
	return ""
}
func (goParser) BindContext(unit *model.SourceUnit, root string) {
	golang.BindContext(unit, root)
}
func (goParser) Finalize(types []model.Type, explain bool) []model.Type {
	if explain {
		return golang.FinalizeWithEvidence(types)
	}
	return golang.Finalize(types)
}

func (csharpParser) Spec() *langspec.Spec         { return langspec.CSharp }
func (csharpParser) Name() string                 { return langspec.CSharp.Name }
func (csharpParser) DisplayName() string          { return langspec.CSharp.DisplayName }
func (csharpParser) Extensions() []string         { return langspec.CSharp.Extensions }
func (csharpParser) MatchesPath(path string) bool { return langspec.CSharp.MatchesPath(path) }
func (csharpParser) CacheSchema() string          { return csharp.SchemaVersion }
func (csharpParser) ParseFile(path string) (*model.SourceUnit, error) {
	return csharp.ParseFile(path)
}
func (csharpParser) ParseSource(path string, source []byte) (*model.SourceUnit, error) {
	return csharp.ParseSource(path, source)
}
func (csharpParser) RecoverDeclaredPackage(_ string, source []byte) string {
	return csharp.RecoverDeclaredPackage(source)
}

// BindContext keeps declared namespaces and looks up the file's compilations.
func (p csharpParser) BindContext(unit *model.SourceUnit, root string) {
	if p.projects == nil {
		p.projects = &csharp.WorkingProjects{}
	}
	p.projects.Bind(unit, root)
}
func (csharpParser) Finalize(types []model.Type, _ bool) []model.Type {
	return csharp.Finalize(types)
}

func (javaParser) Link([]*model.SourceUnit)         {}
func (goParser) Link([]*model.SourceUnit)           {}
func (csharpParser) Link(units []*model.SourceUnit) { csharp.Link(units) }

func (typeScriptParser) Spec() *langspec.Spec         { return langspec.TypeScript }
func (typeScriptParser) Name() string                 { return langspec.TypeScript.Name }
func (typeScriptParser) DisplayName() string          { return langspec.TypeScript.DisplayName }
func (typeScriptParser) Extensions() []string         { return langspec.TypeScript.Extensions }
func (typeScriptParser) MatchesPath(path string) bool { return langspec.TypeScript.MatchesPath(path) }
func (typeScriptParser) CacheSchema() string          { return typescript.SchemaVersion }
func (typeScriptParser) ParseFile(path string) (*model.SourceUnit, error) {
	return typescript.ParseFile(path)
}
func (typeScriptParser) ParseSource(path string, source []byte) (*model.SourceUnit, error) {
	return typescript.ParseSource(path, source)
}

// TypeScript has no package declaration; packages are directories.
func (typeScriptParser) RecoverDeclaredPackage(string, []byte) string { return "" }
func (p typeScriptParser) BindContext(unit *model.SourceUnit, root string) {
	typescript.BindContext(unit, typescript.WorkingTree{Root: root, Bounds: p.bounds}, p.workspace)
}
func (typeScriptParser) Link(units []*model.SourceUnit) { typescript.Link(units) }
func (typeScriptParser) Finalize(types []model.Type, _ bool) []model.Type {
	return typescript.Finalize(types)
}

func (kotlinParser) Spec() *langspec.Spec         { return langspec.Kotlin }
func (kotlinParser) Name() string                 { return langspec.Kotlin.Name }
func (kotlinParser) DisplayName() string          { return langspec.Kotlin.DisplayName }
func (kotlinParser) Extensions() []string         { return langspec.Kotlin.Extensions }
func (kotlinParser) MatchesPath(path string) bool { return langspec.Kotlin.MatchesPath(path) }
func (kotlinParser) CacheSchema() string          { return kotlin.SchemaVersion }
func (kotlinParser) ParseFile(path string) (*model.SourceUnit, error) {
	return kotlin.ParseFile(path)
}
func (kotlinParser) ParseSource(path string, source []byte) (*model.SourceUnit, error) {
	return kotlin.ParseSource(path, source)
}
func (kotlinParser) RecoverDeclaredPackage(_ string, source []byte) string {
	return kotlin.RecoverDeclaredPackage(source)
}
func (kotlinParser) BindContext(unit *model.SourceUnit, _ string) {
	unit.PackagePath = unit.Package.Name
}
func (kotlinParser) Link(units []*model.SourceUnit) { kotlin.Link(units) }
func (kotlinParser) Finalize(types []model.Type, _ bool) []model.Type {
	return kotlin.Finalize(types)
}

func (jvmParser) Spec() *langspec.Spec         { return langspec.JVM }
func (jvmParser) Name() string                 { return langspec.JVM.Name }
func (jvmParser) DisplayName() string          { return langspec.JVM.DisplayName }
func (jvmParser) Extensions() []string         { return langspec.JVM.Extensions }
func (jvmParser) MatchesPath(path string) bool { return langspec.JVM.MatchesPath(path) }

// CacheSchema is not used for caching: each member keeps its own cache.
func (jvmParser) CacheSchema() string { return java.SchemaVersion + "+" + kotlin.SchemaVersion }
func (p jvmParser) member(path string) (Parser, error) {
	if m := ForPath(p, path); m != Parser(p) {
		return m, nil
	}
	return nil, fmt.Errorf("%s is not a %s source", path, langspec.JVM.DisplayName)
}
func (p jvmParser) ParseFile(path string) (*model.SourceUnit, error) {
	m, err := p.member(path)
	if err != nil {
		return nil, err
	}
	return m.ParseFile(path)
}
func (p jvmParser) ParseSource(path string, source []byte) (*model.SourceUnit, error) {
	m, err := p.member(path)
	if err != nil {
		return nil, err
	}
	return m.ParseSource(path, source)
}
func (p jvmParser) RecoverDeclaredPackage(path string, source []byte) string {
	m, err := p.member(path)
	if err != nil {
		return ""
	}
	return m.RecoverDeclaredPackage(path, source)
}
func (jvmParser) BindContext(unit *model.SourceUnit, root string) {
	if m := parsers[unit.Language]; m != nil {
		m.BindContext(unit, root)
	}
}
func (jvmParser) Link(units []*model.SourceUnit) { kotlin.Link(units) }

// Finalize classifies Kotlin supertypes against Java types too, because the
// run shares one type index.
func (jvmParser) Finalize(types []model.Type, _ bool) []model.Type {
	return kotlin.Finalize(types)
}

func (pythonParser) Spec() *langspec.Spec         { return langspec.Python }
func (pythonParser) Name() string                 { return langspec.Python.Name }
func (pythonParser) DisplayName() string          { return langspec.Python.DisplayName }
func (pythonParser) Extensions() []string         { return langspec.Python.Extensions }
func (pythonParser) MatchesPath(path string) bool { return langspec.Python.MatchesPath(path) }
func (pythonParser) CacheSchema() string          { return python.SchemaVersion }
func (pythonParser) ParseFile(path string) (*model.SourceUnit, error) {
	return python.ParseFile(path)
}
func (pythonParser) ParseSource(path string, source []byte) (*model.SourceUnit, error) {
	return python.ParseSource(path, source)
}

// RecoverDeclaredPackage names the module from its path, which Python
// derives the module from even when the source does not parse.
func (pythonParser) RecoverDeclaredPackage(path string, _ []byte) string {
	return python.DeclaredName(path)
}
func (pythonParser) BindContext(unit *model.SourceUnit, root string) {
	python.BindContext(unit, root)
}
func (pythonParser) Link(units []*model.SourceUnit) { python.Link(units) }
func (pythonParser) Finalize(types []model.Type, _ bool) []model.Type {
	return python.Finalize(types)
}
