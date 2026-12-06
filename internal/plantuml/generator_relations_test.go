package plantuml

import (
	"strings"
	"testing"

	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/relations"
)

func TestGenerateShowsMethodTypeParametersAfterTheName(t *testing.T) {
	analysis := relations.Analysis{Project: model.Project{Types: []model.Type{{
		Package: "p", Name: "Factory", Kind: model.Class,
		Methods: []model.Method{
			{
				Name: "create", TypeParameters: "<T extends Base>", Visibility: model.Public,
				Parameters: []model.Parameter{{Name: "type", Type: "TypeToken<T>"}}, ReturnType: "TypeAdapter<T>",
			},
			{Name: "plain", Visibility: model.Public, ReturnType: "int"},
		},
	}}}}
	got := Generate(analysis, Options{ShowMethods: true, ShowPublic: true})
	for _, want := range []string{
		"  +create<U+003C>T extends Base<U+003E>(type: TypeToken<U+003C>T<U+003E>): TypeAdapter<U+003C>T<U+003E>\n",
		"  +plain(): int\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q:\n%s", want, got)
		}
	}
}

func TestGenerateDrawsSelfAssociationsAndSupertypeArguments(t *testing.T) {
	analysis := relations.Analysis{
		Project: model.Project{Types: []model.Type{
			{Package: "p", Name: "Command", Kind: model.Class},
			{Package: "p", Name: "Handler", Kind: model.Class},
			{Package: "p", Name: "Cmd", Kind: model.Class},
		}},
		Relations: []relations.Relation{
			{From: "p.Command", To: "p.Command", Kind: relations.Field, Label: "commands", Multiplicity: "*"},
			{From: "p.Command", To: "p.Command", Kind: relations.Field, Label: "parent", Multiplicity: "1"},
			{From: "p.Handler", To: "p.Cmd", Kind: relations.SupertypeArgument, Label: "IHandler"},
		},
	}
	opts := Options{ShowRelations: true, FieldDependency: true, SupertypeArgumentDependency: true, ShowRelationLabels: true}
	got := Generate(analysis, opts)
	for _, want := range []string{
		"  T_p_Command --> \"*\" T_p_Command : field commands\n",
		"  T_p_Command --> \"1\" T_p_Command : field parent\n",
		"  T_p_Handler ..> T_p_Cmd : IHandler\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q:\n%s", want, got)
		}
	}
	opts.SupertypeArgumentDependency = false
	if got := Generate(analysis, opts); strings.Contains(got, "IHandler") {
		t.Errorf("supertype argument drawn while disabled:\n%s", got)
	}
}
