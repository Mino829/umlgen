package csharp

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Mino829/umlgen/internal/model"
)

func usingNames(t *testing.T, root string, project string) []string {
	t.Helper()
	path := filepath.Join(root, "App.csproj")
	projects := NewProjects(root, []string{path}, func(string) ([]byte, error) { return []byte(project), nil })
	unit := &model.SourceUnit{Path: filepath.Join(root, "App.cs")}
	projects.Bind(unit)
	if len(unit.Compilations) != 1 {
		t.Fatalf("compilations = %#v", unit.Compilations)
	}
	var names []string
	for _, imported := range unit.Compilations[0].Imports {
		names = append(names, imported.Name)
	}
	return names
}

func TestUsingItemsKeepOrder(t *testing.T) {
	got := usingNames(t, t.TempDir(), `<Project><ItemGroup><Using Include="A" /><Using Include="B" /><Using Include="A" /><Using Include="C" /><Using Remove="B" /><Using Include="B" /><Using Remove="D" /></ItemGroup></Project>`)
	if want := []string{"A", "C", "B"}; !slices.Equal(got, want) {
		t.Fatalf("imports = %v, want %v", got, want)
	}
}

// Using items cost linear time: a project of many distinct items, each later
// removed, must not take quadratic time.
func TestManyUsingItemsStayLinear(t *testing.T) {
	var project strings.Builder
	project.WriteString("<Project><ItemGroup>")
	const items = 100_000
	for i := range items {
		fmt.Fprintf(&project, `<Using Include="N%d" />`, i)
	}
	for i := range items - 1 {
		fmt.Fprintf(&project, `<Using Remove="N%d" />`, i)
	}
	project.WriteString("</ItemGroup></Project>")
	start := time.Now()
	got := usingNames(t, t.TempDir(), project.String())
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("%d Using items took %v", items, elapsed)
	}
	if want := []string{fmt.Sprintf("N%d", items-1)}; !slices.Equal(got, want) {
		t.Fatalf("imports = %v, want %v", got, want)
	}
}

// ProjectReference items are deduplicated in linear time: a project of many
// distinct references, each repeated, must not take quadratic time.
func TestManyProjectReferencesStayLinear(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "App", "App.csproj")
	var project strings.Builder
	project.WriteString("<Project><ItemGroup>")
	const references = 100_000
	for range 2 {
		for i := range references {
			fmt.Fprintf(&project, `<ProjectReference Include="../P%d/P.csproj" />`, i)
		}
	}
	project.WriteString("</ItemGroup></Project>")
	start := time.Now()
	projects := NewProjects(root, []string{path}, func(string) ([]byte, error) { return []byte(project.String()), nil })
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("%d ProjectReference items took %v", 2*references, elapsed)
	}
	got := projects.references[path]
	if len(got) != references || got[0] != filepath.Join(root, "P0", "P.csproj") {
		t.Fatalf("%d references, first %q", len(got), got[0])
	}
}
