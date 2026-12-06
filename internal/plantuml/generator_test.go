package plantuml

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/relations"
)

func TestGenerate(t *testing.T) {
	project := model.Project{Types: []model.Type{
		{Package: "sample", Name: "Repository", Kind: model.Interface},
		{
			Package: "sample", Name: "Service", Kind: model.Class,
			Implements: []model.TypeReference{{Name: "UseCase"}},
			Fields:     []model.Field{{Name: "repositories", Type: "List<Repository>", Visibility: model.Private}},
			Methods: []model.Method{{
				Name: "find", ReturnType: "User", Visibility: model.Public,
				Parameters: []model.Parameter{{Name: "id", Type: "long"}},
			}},
		},
		{Package: "sample", Name: "UseCase", Kind: model.Interface},
		{Package: "sample", Name: "User", Kind: model.Class},
		{Package: "sample", Name: "GoUser", Kind: model.Struct},
		{Package: "sample", Name: "UserId", Kind: model.Record, Change: model.Added},
	}}
	got := Generate(relations.Analyze(relations.Input{Types: project.Types}, false), Options{
		ShowFields: true, ShowMethods: true, ShowPrivate: true, ShowPublic: true,
		ShowProtected: true, ShowPackage: true, ShowRelations: true,
		Inheritance: true, Implementation: true, FieldDependency: true,
		ParamDependency: true, ReturnDependency: true, ShowRelationLabels: true,
	})
	for _, want := range []string{
		`class "Service"`, `-repositories: List<U+003C>Repository<U+003E>`, `+find(id: long): User`,
		`T_sample_UseCase <|.. T_sample_Service`,
		`T_sample_Service --> "*" T_sample_Repository : field repositories`,
		`T_sample_Service ..> "1" T_sample_User : returns find`,
		`class "UserId" as T_sample_UserId <<record>> #palegreen`,
		`class "GoUser" as T_sample_GoUser <<struct>>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output does not contain %q:\n%s", want, got)
		}
	}
}

func TestGenerateGoExternalEmbeddingRespectsPublicVisibility(t *testing.T) {
	analysis := relations.Analyze(relations.Input{Types: []model.Type{{
		Package: "sample", Name: "Wrapper", Kind: model.Struct, Source: "wrapper.go",
		Imports: []model.Import{{Name: "sync"}},
		Extends: []model.TypeReference{{Name: "sync.Mutex"}},
		Fields:  []model.Field{{Name: "count", Type: "int", Visibility: model.Private}},
	}}}, false)
	const embedded = "{field} <U+007B>embedded<U+007D> sync<U+002E>Mutex"
	opts := Options{ShowFields: true, ShowPrivate: true, ShowPublic: true}
	if got := Generate(analysis, opts); !strings.Contains(got, embedded) {
		t.Fatalf("public embedding missing with public fields enabled:\n%s", got)
	}
	opts.ShowPublic = false
	if got := Generate(analysis, opts); strings.Contains(got, embedded) || !strings.Contains(got, "-count: int") {
		t.Fatalf("public embedding must be hidden while private fields remain visible:\n%s", got)
	}
}

// PlantUML nests an unaliased "com.acme" package as com › acme, so flat
// grouping must alias every box to keep one box per full package name.
func TestGenerateFlatPackagesUseFullNameBoxes(t *testing.T) {
	types := []model.Type{
		{Name: "P_1", Kind: model.Class},
		{Package: "com.acme", Name: "a", Kind: model.Class},
		{Package: "com.acme.b", Name: "X", Kind: model.Class},
		// Sorts after com.acme.b.X by qualified name, yet belongs in com.acme.
		{Package: "com.acme", Name: "c", Kind: model.Class},
		{Package: "example.com/g3", Name: "T", Kind: model.Struct, Source: "g3/t.go"},
	}
	got := Generate(relations.Analyze(relations.Input{Types: types}, false), Options{})
	want := `@startuml

class "P<U+005F>1" as T_P_1 {
}
package "com<U+002E>acme" as P_1 {
  class "a" as T_com_acme_a {
  }
  class "c" as T_com_acme_c {
  }
}

package "com<U+002E>acme<U+002E>b" as P_2 {
  class "X" as T_com_acme_b_X {
  }
}

package "example<U+002E>com<U+002F>g3" as P_3 {
  class "T" as T_example_com_g3_T <<struct>> {
  }
}

@enduml
`
	if got != want {
		t.Fatalf("flat grouping output:\n%s\nwant:\n%s", got, want)
	}
}

func TestGenerateCommonJavaModifiersAndMembers(t *testing.T) {
	project := model.Project{Types: []model.Type{
		{
			Package: "sample", Name: "Base", Kind: model.Class, Abstract: true, Sealed: true,
			TypeParameters: "<T extends Entity>",
			Fields:         []model.Field{{Name: "KIND", Type: "String", Visibility: model.Public, Static: true}},
			Methods:        []model.Method{{Name: "load", ReturnType: "T", Visibility: model.Public, Abstract: true}},
		},
		{
			Package: "sample", Name: "Status", Kind: model.Enum,
			EnumValues: []string{"ACTIVE", "INACTIVE"},
		},
		{
			Package: "sample", Name: "Configuration", Kind: model.Annotation,
			Methods: []model.Method{{Name: "value", ReturnType: "String", Visibility: model.Public, Abstract: true}},
		},
	}}
	got := Generate(relations.Analyze(relations.Input{Types: project.Types}, false), Options{
		ShowFields: true, ShowMethods: true, ShowPrivate: true, ShowPublic: true,
		ShowProtected: true, ShowPackage: true,
	})
	for _, want := range []string{
		`abstract class "Base<T extends Entity>" as T_sample_Base <<sealed>>`,
		`{static} +KIND: String`,
		`{abstract} +load(): T`,
		`enum "Status"`,
		`ACTIVE`,
		`INACTIVE`,
		`annotation "Configuration"`,
		`+value(): String`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output does not contain %q:\n%s", want, got)
		}
	}
}

func TestGenerateUsesDistinctAliasesForCollidingNames(t *testing.T) {
	types := []model.Type{
		{Package: "a_b.c", Name: "Widget", Kind: model.Class},
		{Package: "a.b_c", Name: "Widget", Kind: model.Class},
		{Package: "a.b_c", Name: "Widget_2", Kind: model.Class},
		{
			Package: "app", Name: "Consumer", Kind: model.Class,
			Fields: []model.Field{{Name: "widget", Type: "a_b.c.Widget", Visibility: model.Private}},
		},
	}
	_, names := aliasesFor(types)
	aliases := map[string]string{}
	for name, list := range names {
		aliases[name] = list[0]
	}
	seen := map[string]bool{}
	for _, typ := range types {
		alias := aliases[typ.QualifiedName()]
		if seen[alias] {
			t.Fatalf("duplicate alias %q: %#v", alias, aliases)
		}
		seen[alias] = true
	}
	if aliases["a.b_c.Widget_2"] != "T_a_b_c_Widget_2" {
		t.Fatalf("an existing base alias was reused: %#v", aliases)
	}

	for _, grouping := range []string{"flat", "hierarchical", "none"} {
		t.Run(grouping, func(t *testing.T) {
			got := Generate(relations.Analyze(relations.Input{Types: types}, false), Options{
				PackageGrouping: grouping,
				ShowRelations:   true, FieldDependency: true, ShowRelationLabels: true,
			})
			for _, typ := range types {
				declaration := `as ` + aliases[typ.QualifiedName()]
				if !strings.Contains(got, declaration) {
					t.Errorf("missing declaration %q:\n%s", declaration, got)
				}
			}
			want := `T_app_Consumer --> "1" ` + aliases["a_b.c.Widget"] + ` : field widget`
			if !strings.Contains(got, want) {
				t.Errorf("missing relation %q:\n%s", want, got)
			}
		})
	}
}

func TestGenerateGivesSameNameDeclarationsOwnAliasesAndEdges(t *testing.T) {
	types := []model.Type{
		{Package: "com.x", Name: "Foo", Kind: model.Class, Source: "m2/com/x/Foo.java", Change: model.Added,
			Fields: []model.Field{{Name: "b", Type: "Beta"}}},
		{Package: "com.x", Name: "Alpha", Kind: model.Class},
		{Package: "com.x", Name: "Beta", Kind: model.Class},
		{Package: "com.x", Name: "Foo", Kind: model.Class, Source: "m1/com/x/Foo.java",
			Fields: []model.Field{{Name: "a", Type: "Alpha"}}},
		{Package: "com.x", Name: "User", Kind: model.Class, Fields: []model.Field{{Name: "foo", Type: "Foo"}}},
	}
	analysis := relations.Analyze(relations.Input{Types: types}, false)
	for _, grouping := range []string{"flat", "hierarchical", "none"} {
		got := Generate(analysis, Options{PackageGrouping: grouping, ShowFields: true, ShowPackage: true, ShowRelations: true, FieldDependency: true})
		for _, want := range []string{
			// Source order picks the base alias deterministically.
			"class \"Foo\" as T_com_x_Foo {\n" + indentFor(grouping) + "  ~a: Alpha\n",
			"class \"Foo\" as T_com_x_Foo_2 #palegreen {\n" + indentFor(grouping) + "  ~b: Beta\n",
			"  T_com_x_Foo --> \"1\" T_com_x_Alpha\n",
			"  T_com_x_Foo_2 --> \"1\" T_com_x_Beta\n",
			"  T_com_x_User --> \"1\" T_com_x_Foo\n",
			"  T_com_x_User --> \"1\" T_com_x_Foo_2\n",
		} {
			if !strings.Contains(got, want) {
				t.Errorf("%s: missing %q:\n%s", grouping, want, got)
			}
		}
		for _, unwanted := range []string{"T_com_x_Foo --> \"1\" T_com_x_Beta", "T_com_x_Foo_2 --> \"1\" T_com_x_Alpha"} {
			if strings.Contains(got, unwanted) {
				t.Errorf("%s: edge attributed to the wrong copy %q:\n%s", grouping, unwanted, got)
			}
		}
	}
}

func TestGenerateLinksFileLocalTypesOnlyFromTheirFile(t *testing.T) {
	field := []model.Field{{Name: "h", Type: "Helper"}}
	types := []model.Type{
		{Package: "N", Name: "Helper", Kind: model.Class, Source: "a.cs", FileLocal: true, Namesake: true},
		{Package: "N", Name: "Helper", Kind: model.Class, Source: "b.cs", FileLocal: true, Namesake: true},
		{Package: "N", Name: "Helper", Kind: model.Class, Source: "c.cs"},
		{Package: "N", Name: "UsesA", Kind: model.Class, Source: "a.cs", Fields: field},
		{Package: "N", Name: "UsesB", Kind: model.Class, Source: "b.cs", Fields: field},
		{Package: "N", Name: "UsesC", Kind: model.Class, Source: "c.cs", Fields: field},
	}
	got := Generate(relations.Analyze(relations.Input{Types: types}, false), Options{ShowRelations: true, FieldDependency: true})
	var edges []string
	for _, line := range strings.Split(got, "\n") {
		if strings.Contains(line, "-->") {
			edges = append(edges, strings.TrimSpace(line))
		}
	}
	want := []string{
		`T_N_UsesA --> "1" T_N_Helper`,
		`T_N_UsesB --> "1" T_N_Helper_2`,
		`T_N_UsesC --> "1" T_N_Helper_3`,
	}
	if !slices.Equal(edges, want) {
		t.Fatalf("edges = %q, want %q", edges, want)
	}
}

func indentFor(grouping string) string {
	switch grouping {
	case "flat":
		return "  "
	case "hierarchical":
		return "    "
	default:
		return ""
	}
}

func TestGeneratePackageLayoutGolden(t *testing.T) {
	java := model.Project{Types: []model.Type{
		{Package: "org.example.api", Name: "Service", Kind: model.Class, Change: model.Modified},
		{Package: "com.acme.store", Name: "Repository", Kind: model.Interface, Change: model.Deleted},
		{
			Package: "com.acme.api", Name: "Service", Kind: model.Class, Change: model.Added,
			Implements: []model.TypeReference{{Name: "UseCase"}},
			Fields: []model.Field{{
				Name: "repository", Type: "com.acme.store.Repository", Visibility: model.Private,
			}},
		},
		{Name: "Bootstrap", Kind: model.Class},
		{Package: "com.acme.api", Name: "UseCase", Kind: model.Interface},
	}}
	goProject := model.Project{Types: []model.Type{
		{Package: "example.com", Name: "Root", Kind: model.Struct, Source: "root.go"},
		{Package: "example.com/other/api", Name: "Service", Kind: model.Struct},
		{Package: "example.com/acme/store", Name: "Repository", Kind: model.Struct, Change: model.Deleted},
		{
			Package: "example.com/acme/api", Name: "Service", Kind: model.Struct, Change: model.Added,
			Imports: []model.Import{{Name: "example.com/acme/store"}},
			Fields:  []model.Field{{Name: "repository", Type: "*store.Repository", Visibility: model.Private}},
		},
	}}
	base := Options{
		Title: "Release #13", ShowFields: true, ShowPrivate: true, ShowRelations: true,
		Implementation: true, FieldDependency: true, ShowRelationLabels: true,
	}
	hierarchical := base
	hierarchical.PackageGrouping = "hierarchical"
	hierarchical.LayoutDirection = "left-to-right"
	hierarchical.SkinParams = map[string]string{
		"shadowing": "false", "linetype": "ortho", "classAttributeIconSize": "0",
	}
	goOptions := base
	goOptions.Title = ""
	goOptions.PackageGrouping = "hierarchical"
	goOptions.LayoutDirection = "top-to-bottom"
	none := base
	none.PackageGrouping = "none"
	for _, tc := range []struct {
		name    string
		fixture string
		project model.Project
		options Options
	}{
		{"java_hierarchical", "java_hierarchical.puml", java, hierarchical},
		{"go_hierarchical", "go_hierarchical.puml", goProject, goOptions},
		{"none", "java_none.puml", java, none},
		{"default", "java_flat.puml", java, base},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.options.ValidateLayout(); err != nil {
				t.Fatal(err)
			}
			want, err := os.ReadFile(filepath.Join("testdata", tc.fixture))
			if err != nil {
				t.Fatal(err)
			}
			got := Generate(relations.Analyze(relations.Input{Types: tc.project.Types}, false), tc.options)
			if got != string(want) {
				t.Fatalf("output differs from %s:\nwant:\n%s\ngot:\n%s", tc.fixture, want, got)
			}
			reversed := append([]model.Type(nil), tc.project.Types...)
			for i, j := 0, len(reversed)-1; i < j; i, j = i+1, j-1 {
				reversed[i], reversed[j] = reversed[j], reversed[i]
			}
			if reordered := Generate(relations.Analyze(relations.Input{Types: reversed}, false), tc.options); reordered != got {
				t.Fatalf("output depends on input order:\n%s", reordered)
			}
		})
	}
}

func TestValidateLayout(t *testing.T) {
	for _, tc := range []struct {
		name    string
		options Options
	}{
		{"unknown_grouping", Options{PackageGrouping: "nested"}},
		{"grouping_case", Options{PackageGrouping: "Flat"}},
		{"grouping_directive", Options{PackageGrouping: "flat\n!include secret"}},
		{"unknown_direction", Options{LayoutDirection: "right-to-left"}},
		{"direction_whitespace", Options{LayoutDirection: " left-to-right"}},
		{"direction_directive", Options{LayoutDirection: "left-to-right\n@enduml"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.options.ValidateLayout(); err == nil {
				t.Fatal("expected an invalid layout error")
			}
		})
	}
	for key, values := range map[string][]string{
		"linetype":               {"", "ORTHO", "spline", "ortho ", "ortho\n!include secret", "ortho\r@enduml", "ortho; shadowing true"},
		"shadowing":              {"", "True", "1", "false\n@enduml", "false\x00", "false\u2028!include secret"},
		"classAttributeIconSize": {"", "-1", "+1", "1.0", "2147483648", "１２", "0\n!include secret", "0}"},
		"backgroundColor":        {"white"},
		"defaultFontName":        {"file:///secret"},
		"LineType":               {"ortho"},
		"linetype\n!include":     {"ortho"},
		"":                       {"ortho"},
	} {
		for _, value := range values {
			t.Run(key+"="+value, func(t *testing.T) {
				opts := Options{SkinParams: map[string]string{key: value}}
				if err := opts.ValidateLayout(); err == nil {
					t.Fatal("expected an invalid skinparam error")
				}
				// The string-only renderers must not expose raw options even
				// when called without the CLI's validation.
				for _, got := range []string{Generate(relations.Analysis{}, opts), Placeholder("", opts)} {
					if strings.Contains(got, "skinparam ") || strings.Contains(got, "!include") ||
						strings.Count(got, "@enduml") != 1 {
						t.Fatalf("unsafe setting reached output:\n%s", got)
					}
				}
			})
		}
	}
}

func TestPlaceholderLayout(t *testing.T) {
	opts := Options{
		LayoutDirection: "left-to-right",
		SkinParams: map[string]string{
			"shadowing": "false", "classAttributeIconSize": "0", "linetype": "polyline",
		},
	}
	got := Placeholder("Review #13\r\nsafe", opts)
	for _, want := range []string{"left to right direction\n",
		"skinparam classAttributeIconSize 0\n", "skinparam linetype polyline\n", "skinparam shadowing false\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing placeholder layout setting %q:\n%s", want, got)
		}
	}
}

func TestGenerateUsesSuppliedAnalysisWithoutReinference(t *testing.T) {
	analysis := relations.Analysis{
		Project: model.Project{Types: []model.Type{
			{Package: "sample", Name: "Service", Kind: model.Class, Fields: []model.Field{{Name: "raw", Type: "Raw"}}},
			{Package: "sample", Name: "Raw", Kind: model.Class},
			{Package: "sample", Name: "Resolved", Kind: model.Class},
		}},
		Relations: []relations.Relation{{
			From: "sample.Service", To: "sample.Resolved", Kind: relations.Field, Label: "bound", Multiplicity: "*",
		}},
	}
	opts := Options{ShowRelations: true, FieldDependency: true, ShowRelationLabels: true}
	got := Generate(analysis, opts)
	if !strings.Contains(got, `T_sample_Service --> "*" T_sample_Resolved : field bound`) ||
		strings.Contains(got, `T_sample_Service --> "1" T_sample_Raw`) {
		t.Fatalf("renderer inferred relations instead of consuming analysis:\n%s", got)
	}
	analysis.Relations = nil
	if got := Generate(analysis, opts); strings.Contains(got, " --> ") {
		t.Fatalf("renderer reconstructed missing analysis:\n%s", got)
	}
}

func TestGenerateDeduplicatesUnlabelledRelationLines(t *testing.T) {
	analysis := relations.Analysis{
		Project: model.Project{Types: []model.Type{
			{Package: "p", Name: "A", Kind: model.Class},
			{Package: "p", Name: "B", Kind: model.Class},
		}},
		Relations: []relations.Relation{
			{From: "p.A", To: "p.B", Kind: relations.Field, Label: "left", Multiplicity: "1"},
			{From: "p.A", To: "p.B", Kind: relations.Field, Label: "right", Multiplicity: "1"},
			{From: "p.A", To: "p.B", Kind: relations.Parameter, Label: "put", Multiplicity: "1"},
			{From: "p.A", To: "p.B", Kind: relations.Parameter, Label: "take", Multiplicity: "1"},
			{From: "p.A", To: "p.B", Kind: relations.Return, Label: "get", Multiplicity: "1"},
		},
	}
	opts := Options{ShowRelations: true, FieldDependency: true, ParamDependency: true, ReturnDependency: true}
	got := Generate(analysis, opts)
	if n := strings.Count(got, `T_p_A --> "1" T_p_B`+"\n"); n != 1 {
		t.Fatalf("field arrow count = %d, want 1:\n%s", n, got)
	}
	if n := strings.Count(got, `T_p_A ..> "1" T_p_B`+"\n"); n != 1 {
		t.Fatalf("dependency arrow count = %d, want 1:\n%s", n, got)
	}
	opts.ShowRelationLabels = true
	got = Generate(analysis, opts)
	if n := strings.Count(got, `T_p_A --> "1" T_p_B : `); n != 2 {
		t.Fatalf("labelled field arrow count = %d, want 2:\n%s", n, got)
	}
	if n := strings.Count(got, `T_p_A ..> "1" T_p_B : `); n != 3 {
		t.Fatalf("labelled dependency arrow count = %d, want 3:\n%s", n, got)
	}
}

// PlantUML treats any member containing "(" as a method. Function-typed
// fields are escaped like all other source text, so no "(" remains and they
// stay in the field compartment without a {field} marker.
func TestGenerateKeepsParenthesisedFieldsAsFields(t *testing.T) {
	types := []model.Type{
		{Package: "p", Name: "Conn", Kind: model.Struct, Fields: []model.Field{
			{Name: "onClose", Type: "func(code int) error", Visibility: model.Private},
			{Name: "Hooks", Type: "[]func()", Visibility: model.Public, Static: true},
			{Name: "name", Type: "string", Visibility: model.Private},
		}},
		{Package: "p", Name: "HandlerFunc", Fields: []model.Field{{Name: "value", Type: "func(w int)", Visibility: model.Private}}},
	}
	got := Generate(relations.Analyze(relations.Input{Types: types}, false), Options{ShowFields: true, ShowPrivate: true, ShowPublic: true})
	for _, want := range []string{
		"  -onClose: func<U+0028>code int<U+0029> error\n", "  {static} +Hooks: <U+005B><U+005D>func<U+0028><U+0029>\n",
		"  -name: string\n", "  -value: func<U+0028>w int<U+0029>\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q:\n%s", want, got)
		}
	}
}

// TestRelationOwnersMatchesReanalyzingEachCopy pins the shared-index
// attribution to the original semantics: re-analyzing every copy with its
// namesakes removed, including copies that are aliases or shadow an alias.
func TestRelationOwnersMatchesReanalyzingEachCopy(t *testing.T) {
	types := []model.Type{
		{Package: "com.x", Name: "Alpha", Kind: model.Class},
		{Package: "com.x", Name: "Beta", Kind: model.Class},
		{Package: "com.x", Name: "Foo", Kind: model.Class, Source: "m1/Foo.java",
			Fields: []model.Field{{Name: "a", Type: "Alpha"}, {Name: "self", Type: "com.x.Foo"}}},
		{Package: "com.x", Name: "Foo", Kind: model.Class, Source: "m2/Foo.java",
			Extends: []model.TypeReference{{Name: "Beta"}}, Fields: []model.Field{{Name: "a", Type: "Alpha"}}},
		{Package: "com.x", Name: "Foo", Kind: model.Alias, Source: "m3/Foo.go"},
		{Package: "com.x", Name: "Bar", Kind: model.Alias, Source: "m1/Bar.go"},
		{Package: "com.x", Name: "Bar", Kind: model.Class, Source: "m2/Bar.java",
			Fields: []model.Field{{Name: "f", Type: "Foo"}, {Name: "self", Type: "Bar"}}},
		{Package: "com.x", Name: "User", Kind: model.Class, Fields: []model.Field{{Name: "bar", Type: "Bar"}}},
	}
	sorted := slices.Clone(types)
	slices.SortStableFunc(sorted, compareDeclarations)
	aliases := map[string]string{}
	for i, declaration := range sorted {
		aliases[declarationKey(declaration)] = fmt.Sprint("T", i)
	}

	want := map[relationIdentity][]string{}
	for start := 0; start < len(sorted); {
		name := sorted[start].QualifiedName()
		end := start + 1
		for end < len(sorted) && sorted[end].QualifiedName() == name {
			end++
		}
		for i := start; end-start > 1 && i < end; i++ {
			subset := slices.Concat(sorted[:start], sorted[i:i+1], sorted[end:])
			for _, relation := range relations.Analyze(relations.Input{Types: subset}, false).Relations {
				if relation.From == name {
					want[identityOf(relation)] = append(want[identityOf(relation)], aliases[declarationKey(sorted[i])])
				}
			}
		}
		start = end
	}
	if len(want) == 0 {
		t.Fatal("fixture produced no attributed relations")
	}
	if got := relationOwners(sorted, aliases); !reflect.DeepEqual(got, want) {
		t.Fatalf("relationOwners =\n%v\nwant\n%v", got, want)
	}
}
