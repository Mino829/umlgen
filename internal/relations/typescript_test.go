package relations

import (
	"strings"
	"testing"

	"github.com/Mino829/umlgen/internal/language/langspec"
	"github.com/Mino829/umlgen/internal/model"
)

func TestMultiplicityTypeScriptUnionsAndCollections(t *testing.T) {
	for text, want := range map[string]string{
		"User":                      "1",
		"User[]":                    "*",
		"readonly User[]":           "*",
		"Array<User>":               "*",
		"ReadonlyArray<User>":       "*",
		"Map<string, User>":         "*",
		"Record<string, User>":      "*",
		"User | undefined":          "0..1",
		"User | null":               "0..1",
		"null | User | undefined":   "0..1",
		"User[] | undefined":        "*",
		"| User | null":             "0..1",
		"Promise<User | undefined>": "1",
		"A | B":                     "1",
		"A | B | null":              "0..1",
	} {
		if got := Multiplicity(langspec.TypeScript, text); got != want {
			t.Errorf("Multiplicity(%q) = %q, want %q", text, got, want)
		}
	}
	// Java and Go spell no unions; "|" never changes their multiplicity.
	if got := Multiplicity(langspec.Java, "List<String>"); got != "*" {
		t.Fatalf("Java multiplicity = %q", got)
	}
}

func TestResolveFileScopedNamesUsesBindingsAndOwnFileOnly(t *testing.T) {
	ts := func(module, name string, imports []model.Import, fields ...model.Field) model.Type {
		return model.Type{
			Package: "app/models", Module: module, Name: name, Kind: model.Class,
			Source: "/p/" + module + ".ts", Imports: imports, Fields: fields,
		}
	}
	types := []model.Type{
		ts("app/models/a", "Props", nil),
		ts("app/models/b", "Props", nil),
		ts("app/models/user", "User", nil),
		ts("app/models/card", "Card",
			[]model.Import{
				{Alias: "Member", Name: "app/models/user.User", Path: "/p/app/models/user.ts"},
				{Alias: "React", Name: "react", Symbol: "default"},
				{Alias: "Gone", Name: "app/models/gone.Gone", Path: "/p/app/models/gone.ts"},
			},
			model.Field{Name: "props", Type: "Props"},
			model.Field{Name: "owner", Type: "Member | undefined"},
			model.Field{Name: "component", Type: "React"},
			model.Field{Name: "gone", Type: "Gone"},
			model.Field{Name: "self", Type: "Card"},
		),
		ts("app/models/b", "Box", nil, model.Field{Name: "props", Type: "Props"}),
	}
	analysis := Analyze(Input{Types: types}, true)
	var got []string
	for _, relation := range analysis.Relations {
		got = append(got, relation.From+" -> "+relation.To+" "+relation.Multiplicity)
	}
	want := []string{
		"app/models/b.Box -> app/models/b.Props 1",
		"app/models/card.Card -> app/models/user.User 0..1",
	}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("relations = %q, want %q", got, want)
	}
	unresolved := map[string]bool{}
	for _, diagnostic := range analysis.Diagnostics {
		unresolved[diagnostic.Reference] = true
	}
	// Props is declared only in sibling files of Card's directory, React is
	// outside the project and Gone was not analysed.
	if len(unresolved) != 3 || !unresolved["Props"] || !unresolved["React"] || !unresolved["Gone"] {
		t.Fatalf("unresolved = %v", unresolved)
	}
}

// A name declared in an enclosing namespace, or an alias bound there, hides an
// import and the file's top-level declarations of the same name.
func TestResolveFileScopedSearchesNamespacesInnermostFirst(t *testing.T) {
	imports := []model.Import{
		{Alias: "Item", Name: "app/lib.Item", Path: "/p/app/lib.ts"},
		{Alias: "NS.R", Name: "app/main.NS.Real", Path: "/p/app/main.ts"},
	}
	ts := func(enclosing []string, name string, fields ...model.Field) model.Type {
		return model.Type{
			Package: "app", Module: "app/main", Enclosing: enclosing, Name: name, Kind: model.Class,
			Source: "/p/app/main.ts", Imports: imports, Fields: fields,
		}
	}
	types := []model.Type{
		{Package: "app", Module: "app/lib", Name: "Item", Kind: model.Class, Source: "/p/app/lib.ts"},
		ts([]string{"NS"}, "Item"),
		ts([]string{"NS"}, "Real"),
		ts(nil, "Real"),
		ts([]string{"NS", "Deep"}, "Holder", model.Field{Name: "item", Type: "Item"}, model.Field{Name: "r", Type: "R"}),
		ts(nil, "Top", model.Field{Name: "item", Type: "Item"}, model.Field{Name: "r", Type: "NS.R"}),
	}
	var got []string
	for _, relation := range Analyze(Input{Types: types}, false).Relations {
		got = append(got, relation.From+" "+relation.Label+" -> "+relation.To)
	}
	want := []string{
		"app/main.NS.Deep.Holder item -> app/main.NS.Item",
		"app/main.NS.Deep.Holder r -> app/main.NS.Real",
		"app/main.Top item -> app/lib.Item",
		"app/main.Top r -> app/main.NS.Real",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("relations =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
