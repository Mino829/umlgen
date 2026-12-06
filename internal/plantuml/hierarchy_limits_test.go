package plantuml

import (
	"strings"
	"testing"

	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/relations"
)

func TestHierarchicalGroupingBoundsNesting(t *testing.T) {
	segments := strings.Repeat("p.", 5000) + "last"
	types := []model.Type{
		{Package: segments, Name: "Deep", Kind: model.Class, Source: "Deep.java"},
		{Package: "a.b", Name: "Shallow", Kind: model.Class, Source: "Shallow.java"},
	}
	got := Generate(relations.Analyze(relations.Input{Types: types}, false), Options{PackageGrouping: "hierarchical"})
	if boxes := strings.Count(got, "package \""); boxes != maxPackageNesting+2 {
		t.Fatalf("%d package boxes, want %d", boxes, maxPackageNesting+2)
	}
	// Output stays linear in the package name instead of quadratic.
	if len(got) > 10*len(segments) {
		t.Fatalf("%d bytes generated for a %d-byte package name", len(got), len(segments))
	}
	if !strings.Contains(got, "last") || !strings.Contains(got, "Deep") || !strings.Contains(got, "Shallow") {
		t.Fatalf("declarations or the deepest segment are missing:\n%.2000s", got)
	}
}
