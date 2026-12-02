package plantuml

import (
	"regexp"
	"strings"
	"testing"

	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/relations"
)

// Text PlantUML would interpret rather than display if written as is.
var markupPayloads = []string{
	"%example('x')", "!example x", "@example",
	"[[example]]", "<size:40>", "<b>", "__u__", "{static}",
	"a\nb", "a\rb", "a\x1bb", "a\tb", `a"b`, `a\"b`, "--", "..", "'", "",
}

const escapedText = `(?:[\p{L}\p{N} ]|<U\+[0-9A-F]{4,6}>)*`

// Every line Generate may emit: fixed syntax around escaped text only.
var classDiagramLine = regexp.MustCompile(`^(?:` + strings.Join([]string{
	``, `@startuml`, `@enduml`, ` *\}`, `title ` + escapedText,
	` *package "` + escapedText + `" as P_\d+ \{`,
	` *(?:abstract class|class|interface|enum|annotation) "` + escapedText + `(?:<` + escapedText + `>|&#\d+;)?" as T_[\p{L}\p{N}_]+(?: <<(?:[\p{L}\p{N}\-, ]|<U\+[0-9A-F]{4,6}>)*>>)?(?: #[a-z]+)? \{`,
	` +` + escapedText,
	` +(?:\{static\} )?(?:\{abstract\} )?[-+#~]` + escapedText + `(?:: ` + escapedText + `)?`,
	` +(?:\{static\} )?(?:\{abstract\} )?[-+#~]` + escapedText + `\((?:` + escapedText + `(?:: ` + escapedText + `)?(?:, )?)*\)(?:: ` + escapedText + `)?`,
	`  T_[\p{L}\p{N}_]+ <\|(?:--|\.\.) T_[\p{L}\p{N}_]+(?: : ` + escapedText + `)?`,
	`  T_[\p{L}\p{N}_]+ (?:-->|\.\.>) "(?:1|0\.\.1|\*|` + escapedText + `)" T_[\p{L}\p{N}_]+(?: : (?:field|parameter|returns) ` + escapedText + `)?`,
}, "|") + `)$`)

func requireLiteralClassDiagram(t *testing.T, diagram string) {
	t.Helper()
	if !strings.HasPrefix(diagram, "@startuml\n") || !strings.HasSuffix(diagram, "\n@enduml\n") ||
		strings.Count(diagram, "@startuml") != 1 || strings.Count(diagram, "@enduml") != 1 {
		t.Fatalf("diagram delimiters are not unique:\n%q", diagram)
	}
	for _, line := range strings.Split(strings.TrimSuffix(diagram, "\n"), "\n") {
		if !classDiagramLine.MatchString(line) {
			t.Errorf("line carries unescaped text: %q", line)
		}
	}
}

func TestGenerateRendersSourceTextLiterally(t *testing.T) {
	everything := Options{
		ShowFields: true, ShowMethods: true, ShowPrivate: true, ShowPublic: true,
		ShowProtected: true, ShowPackage: true, ShowRelations: true,
		Inheritance: true, Implementation: true, FieldDependency: true,
		ParamDependency: true, ReturnDependency: true, ShowRelationLabels: true,
	}
	for _, payload := range markupPayloads {
		for _, grouping := range []string{"flat", "hierarchical", "none"} {
			// Both spellings of type parameters, with the payload in every slot that originates in analysed sources.
			types := []model.Type{
				{
					Package: "p." + payload, Name: payload, Enclosing: []string{payload}, Kind: model.Class,
					TypeParameters: "<" + payload + ">", Stereotypes: []string{payload, "data"},
					Source: "a.kt", Line: 1,
					Fields: []model.Field{
						{Name: payload, Type: payload, Visibility: model.Public},
						{Name: "plain", Type: "Target", Visibility: model.Private, Static: true},
					},
					Methods: []model.Method{{
						Name: payload, ReturnType: payload, Visibility: model.Protected, Abstract: true, Static: true,
						Parameters: []model.Parameter{{Name: payload, Type: payload}, {Name: "plain", Type: "Target"}},
					}},
				},
				{Package: "p/" + payload, Name: "Generic", Kind: model.Struct, TypeParameters: "[" + payload + "]", Source: "a.py", Line: 1},
				{Package: payload, Name: "Py" + payload, Kind: model.Enum, EnumValues: []string{payload, "PLAIN"}, Source: "a.py", Line: 1},
				{Name: "Target", Kind: model.Interface, Final: true, Sealed: true, NonSealed: true, Change: model.Added},
			}
			owner := types[0].QualifiedName()
			analysis := relations.Analysis{Project: model.Project{Types: types}, Relations: []relations.Relation{
				{From: owner, To: "Target", Kind: relations.Field, Label: payload, Multiplicity: payload},
				{From: owner, To: "Target", Kind: relations.Parameter, Label: payload + "(" + payload + ")", Multiplicity: "*"},
				{From: owner, To: "Target", Kind: relations.Return, Label: payload, Multiplicity: "0..1"},
				{From: owner, To: "Target", Kind: relations.Implementation, Label: payload},
				{From: owner, To: "Target", Kind: relations.Inheritance, Label: payload},
			}}
			options := everything
			options.PackageGrouping = grouping
			options.Title = payload
			diagram := Generate(analysis, options)
			requireLiteralClassDiagram(t, diagram)
			if t.Failed() {
				t.Fatalf("payload %q, grouping %s:\n%s", payload, grouping, diagram)
			}
		}
	}
}

// Ordinary declarations keep the text PlantUML displays: the generic box of
// angle-bracketed type parameters, bracketed Python parameters as part of
// the name, and member types character for character.
func TestGenerateKeepsOrdinaryTypeTextReadable(t *testing.T) {
	types := []model.Type{
		{Name: "Box", Kind: model.Class, TypeParameters: "<K, V extends List<K>>", Fields: []model.Field{
			{Name: "items", Type: "Map<String, List<U>>", Visibility: model.Private},
			{Name: "optional", Type: "T?", Visibility: model.Public},
			{Name: "untyped", Visibility: model.Public},
		}, Methods: []model.Method{{
			Name: "__init__", ReturnType: "int[]", Visibility: model.Public,
			Parameters: []model.Parameter{{Name: "handler", Type: "func(int) string"}, {Name: "self"}},
		}}},
		{Name: "Inner", Enclosing: []string{"Outer"}, Kind: model.Interface, TypeParameters: "<T>"},
		{Name: "Stack", Kind: model.Class, TypeParameters: "[T]"},
		{Name: "名前", Kind: model.Class, Stereotypes: []string{"data"}, NonSealed: true},
	}
	diagram := Generate(relations.Analysis{Project: model.Project{Types: types}}, Options{
		ShowFields: true, ShowMethods: true, ShowPrivate: true, ShowPublic: true, PackageGrouping: "none",
	})
	requireLiteralClassDiagram(t, diagram)
	for _, want := range []string{
		`class "Box<K<U+002C> V extends List<U+003C>K<U+003E>>" as T_Box {`,
		`  -items: Map<U+003C>String<U+002C> List<U+003C>U<U+003E><U+003E>` + "\n",
		`  +optional: T<U+003F>` + "\n",
		`  +untyped` + "\n",
		`  +<U+005F><U+005F>init<U+005F><U+005F>(handler: func<U+0028>int<U+0029> string, self): int<U+005B><U+005D>` + "\n",
		`interface "Outer<U+002E>Inner<T>" as T_Outer_Inner {`,
		// A name must not end in ">" unless that closes its type parameters.
		`class "Stack<U+005B>T&#93;" as T_Stack {`,
		`class "名前" as T_名前 <<non-sealed,data>> {`,
	} {
		if !strings.Contains(diagram, want) {
			t.Errorf("output does not contain %q:\n%s", want, diagram)
		}
	}
}

// Escaping must not reorder relations: PlantUML lays arrows out in file order.
func TestGenerateOrdersRelationsByUnescapedText(t *testing.T) {
	types := []model.Type{{Name: "A", Kind: model.Class}, {Name: "B", Kind: model.Class}}
	analysis := relations.Analysis{Project: model.Project{Types: types}, Relations: []relations.Relation{
		{From: "A", To: "B", Kind: relations.Field, Label: "b", Multiplicity: "1"},
		{From: "A", To: "B", Kind: relations.Field, Label: "_a", Multiplicity: "1"},
		{From: "A", To: "B", Kind: relations.Field, Label: "Z", Multiplicity: "1"},
	}}
	diagram := Generate(analysis, Options{ShowRelations: true, FieldDependency: true, ShowRelationLabels: true})
	z, underscore, b := strings.Index(diagram, "field Z"), strings.Index(diagram, "field <U+005F>a"), strings.Index(diagram, "field b")
	if z < 0 || z >= underscore || underscore >= b {
		t.Fatalf("relations are not in unescaped order:\n%s", diagram)
	}
}
