package plantuml

import (
	"strings"
	"testing"

	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/packagediff"
	"github.com/Mino829/umlgen/internal/packagegraph"
	"github.com/Mino829/umlgen/internal/relations"
)

func TestClassAndPlaceholderTitlesCannotIntroducePlantUMLSyntax(t *testing.T) {
	payload := "review\r\n@enduml\n!include local.puml\n@startuml\n} [[link]] <img:local.png> %date()"
	for _, diagram := range []string{
		Generate(relations.Analysis{Project: model.Project{Types: []model.Type{{Name: "Visible", Kind: model.Class}}}}, Options{Title: payload}),
		Placeholder(payload, Options{}),
	} {
		if strings.Count(diagram, "@startuml") != 1 || strings.Count(diagram, "@enduml") != 1 {
			t.Fatalf("title changed diagram boundaries:\n%s", diagram)
		}
		for _, syntax := range []string{"!include", "[[link]]", "<img:", "%date()"} {
			if strings.Contains(diagram, syntax) {
				t.Errorf("title retained executable/markup syntax %q:\n%s", syntax, diagram)
			}
		}
	}
}

func TestPackageTitlesAreEscapedOnce(t *testing.T) {
	const want = "\ntitle Pkg<U+003A> api<U+002D>v2\n"
	pkg, err := GeneratePackage(diagramView(t, packagegraph.Graph{Source: packagegraph.Imports}, packagegraph.ViewOptions{}), PackageOptions{Title: "Pkg: api-v2"})
	if err != nil {
		t.Fatal(err)
	}
	empty := diffDiagramSnapshot(t, "empty", packagegraph.Graph{Source: packagegraph.Imports}, true)
	diff, err := GeneratePackageDiff(packagediff.Compare(empty, empty), PackageOptions{Title: "Pkg: api-v2"})
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"package": pkg, "package-diff": diff} {
		if !strings.Contains(text, want) {
			t.Errorf("%s title not escaped exactly once:\n%s", name, text)
		}
	}
}
