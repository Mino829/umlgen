package language

import (
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"

	"github.com/Mino829/umlgen/internal/golang"
	"github.com/Mino829/umlgen/internal/java"
	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/scanner"
)

type Parser interface {
	Name() string
	DisplayName() string
	Extensions() []string
	MatchesPath(string) bool
	CacheSchema() string
	ParseFile(string) (*model.SourceUnit, error)
	ParseSource(string, []byte) (*model.SourceUnit, error)
	// BindContext applies filesystem context to one file's syntax declarations.
	// Call after cache storage and before filtering or Finalize.
	BindContext(*model.SourceUnit)
	Finalize([]model.Type, bool) []model.Type
}

type javaParser struct{}
type goParser struct{}

func ForName(name string) (Parser, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "java":
		return javaParser{}, nil
	case "go":
		return goParser{}, nil
	default:
		return nil, fmt.Errorf("unsupported language %q; supported languages: auto, java, go", name)
	}
}

// RecoverDeclaredPackage independently verifies a package declaration when a
// full parse fails. An empty result means the package cannot be identified.
func RecoverDeclaredPackage(name, path string, source []byte) string {
	switch name {
	case "java":
		return java.RecoverDeclaredPackage(source)
	case "go":
		file, err := parser.ParseFile(token.NewFileSet(), path, source, parser.PackageClauseOnly|parser.DeclarationErrors)
		if err == nil {
			return file.Name.Name
		}
	}
	return ""
}

func Select(configured string, targets, excludes, changedPaths []string) (Parser, error) {
	configured = strings.ToLower(strings.TrimSpace(configured))
	if configured != "" && configured != "auto" {
		return ForName(configured)
	}
	name, err := detect(targets, excludes, changedPaths)
	if err != nil {
		return nil, err
	}
	return ForName(name)
}

func detect(targets, excludes, changedPaths []string) (string, error) {
	if len(changedPaths) > 0 {
		if detected, ok, err := detectPaths(changedPaths); ok || err != nil {
			return detected, err
		}
	}
	files, err := scanner.SourceFiles(targets, excludes, ".java", ".go")
	if err != nil {
		return "", err
	}
	if detected, ok, detectErr := detectPaths(files); ok && detectErr == nil {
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
	javaFound, goFound := false, false
	for _, path := range paths {
		switch strings.ToLower(filepath.Ext(path)) {
		case ".java":
			javaFound = true
		case ".go":
			if !strings.HasSuffix(strings.ToLower(path), "_test.go") {
				goFound = true
			}
		}
	}
	switch {
	case javaFound && goFound:
		return "", true, fmt.Errorf("both Java and Go sources were found; select one with --language java or --language go")
	case javaFound:
		return "java", true, nil
	case goFound:
		return "go", true, nil
	default:
		return "", false, nil
	}
}

func detectProjectMarker(targets []string) string {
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
		for current := directory; ; current = filepath.Dir(current) {
			if exists(filepath.Join(current, "go.mod")) {
				return "go"
			}
			if exists(filepath.Join(current, "pom.xml")) ||
				exists(filepath.Join(current, "build.gradle")) ||
				exists(filepath.Join(current, "build.gradle.kts")) {
				return "java"
			}
			parent := filepath.Dir(current)
			if parent == current {
				break
			}
		}
	}
	return ""
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func errorsForDetection() error {
	return fmt.Errorf("no Java or Go source files found; select a source directory or set --language")
}

func (javaParser) Name() string         { return "java" }
func (javaParser) DisplayName() string  { return "Java" }
func (javaParser) Extensions() []string { return []string{".java"} }
func (javaParser) MatchesPath(path string) bool {
	return strings.EqualFold(filepath.Ext(path), ".java")
}
func (javaParser) CacheSchema() string { return java.SchemaVersion }
func (javaParser) ParseFile(path string) (*model.SourceUnit, error) {
	return java.ParseFile(path)
}
func (javaParser) ParseSource(path string, source []byte) (*model.SourceUnit, error) {
	return java.ParseSource(path, source)
}
func (javaParser) BindContext(unit *model.SourceUnit) {
	unit.PackagePath = unit.Package.Name
}
func (javaParser) Finalize(types []model.Type, _ bool) []model.Type {
	java.SortTypes(types)
	return types
}

func (goParser) Name() string         { return "go" }
func (goParser) DisplayName() string  { return "Go" }
func (goParser) Extensions() []string { return []string{".go"} }
func (goParser) MatchesPath(path string) bool {
	lower := strings.ToLower(path)
	return strings.HasSuffix(lower, ".go") && !strings.HasSuffix(lower, "_test.go")
}
func (goParser) CacheSchema() string { return golang.SchemaVersion }
func (goParser) ParseFile(path string) (*model.SourceUnit, error) {
	return golang.ParseFile(path)
}
func (goParser) ParseSource(path string, source []byte) (*model.SourceUnit, error) {
	return golang.ParseSource(path, source)
}
func (goParser) BindContext(unit *model.SourceUnit) {
	golang.BindContext(unit)
}
func (goParser) Finalize(types []model.Type, explain bool) []model.Type {
	if explain {
		return golang.FinalizeWithEvidence(types)
	}
	return golang.Finalize(types)
}
