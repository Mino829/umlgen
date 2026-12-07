package sequencego

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/build"
	"io"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/Mino829/umlgen/internal/sequence"
)

// buildContext selects files as the go command does for the host platform
// with cgo disabled and no extra build tags, without running it: `//go:build`
// and `// +build` lines and _GOOS/_GOARCH file-name suffixes. Files named as
// targets are kept regardless, as `go run file.go` keeps them.
type buildContext struct {
	context build.Context
	content []byte
}

func newBuildContext() *buildContext {
	b := &buildContext{context: build.Default}
	b.context.GOOS, b.context.GOARCH = runtime.GOOS, runtime.GOARCH
	b.context.CgoEnabled = false
	b.context.BuildTags = nil
	b.context.UseAllFiles = false
	b.context.OpenFile = func(string) (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(b.content)), nil }
	return b
}

// matches reports whether the build context selects source by its name and
// build constraints. A header go/build cannot read is selected, so the parser
// reports its errors.
func (b *buildContext) matches(source sequence.Source) bool {
	if source.Named {
		return true
	}
	b.content = source.Content
	match, err := b.context.MatchFile(filepath.Dir(source.Path), filepath.Base(source.Path))
	b.content = nil
	return match || err != nil
}

// usesCgo reports whether file imports "C", which the build context excludes
// with cgo disabled.
func usesCgo(file *ast.File) bool {
	for _, spec := range file.Imports {
		if path, err := strconv.Unquote(spec.Path.Value); err == nil && path == "C" {
			return true
		}
	}
	return false
}

// reportExcluded records the files the build context excluded, so --explain
// shows the selection boundary.
func (a *analyzer) reportExcluded(excluded []sequence.Source) {
	if len(excluded) == 0 {
		return
	}
	const shown = 20
	names := make([]string, 0, min(len(excluded), shown))
	for _, source := range excluded[:min(len(excluded), shown)] {
		name := source.Path
		if rel, err := filepath.Rel(source.Root, source.Path); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			name = filepath.ToSlash(rel)
		}
		names = append(names, name)
	}
	list := strings.Join(names, ", ")
	if len(excluded) > shown {
		list += fmt.Sprintf(", and %d more", len(excluded)-shown)
	}
	files := "files"
	if len(excluded) == 1 {
		files = "file"
	}
	message := fmt.Sprintf("Excluded by build constraints (%s/%s, cgo disabled, no extra tags): %d %s: %s", runtime.GOOS, runtime.GOARCH, len(excluded), files, list)
	a.program.Diagnostics = append(a.program.Diagnostics, sequence.Diagnostic{Code: "build-constraints", Message: message, File: excluded[0].Path})
}
