package csharp

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/relations"
)

func edges(types []model.Type) []string {
	var result []string
	for _, relation := range relations.Analyze(relations.Input{Types: Finalize(types)}, false).Relations {
		result = append(result, relation.From+" -"+string(relation.Kind)+"-> "+relation.To+" "+relation.Label)
	}
	slices.Sort(result)
	return result
}

func TestLinkAppliesGlobalUsingsWithinTheirCompilation(t *testing.T) {
	domain := parse(t, "/repo/Domain/Order.cs", "namespace Shop.Domain;\npublic class Order { }\n")
	domain.PackageContext = "/repo/Domain"
	globals := parse(t, "/repo/Api/GlobalUsings.cs", "global using Shop.Domain;\nglobal using Orders = System.Collections.Generic.List<Shop.Domain.Order>;\n")
	api := parse(t, "/repo/Api/Handler.cs", "namespace Shop.Api;\npublic class Handler { Order order; Orders all; }\n")
	globals.PackageContext, api.PackageContext = "/repo/Api", "/repo/Api"
	// Another project does not see the global using directives of Api.
	web := parse(t, "/repo/Web/Page.cs", "namespace Shop.Web;\npublic class Page { Order order; }\n")
	web.PackageContext = "/repo/Web"
	units := []*model.SourceUnit{domain, globals, api, web}
	Link(units)
	Link(units)

	var types []model.Type
	for _, unit := range units {
		types = append(types, unit.Types...)
	}
	want := []string{
		"Shop.Api.Handler -field-> Shop.Domain.Order all",
		"Shop.Api.Handler -field-> Shop.Domain.Order order",
	}
	if got := edges(types); !slices.Equal(got, want) {
		t.Fatalf("edges = %q, want %q", got, want)
	}
	if len(api.Imports) != 2 || !api.Imports[0].Global || len(web.Imports) != 0 {
		t.Fatalf("linked imports: api %+v, web %+v", api.Imports, web.Imports)
	}
}

func TestProjectDirectoryFindsNearestProjectWithinBoundary(t *testing.T) {
	root := t.TempDir()
	for _, file := range []string{"App/App.csproj", "App/Sub/Lib/Lib.csproj", "Outside.csproj", "App/Sub/Code.cs", "App/Sub/Lib/Deep/Code.cs", "Loose/Code.cs"} {
		path := filepath.Join(root, "repo", filepath.FromSlash(file))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// A directory named like a project file is not one.
	if err := os.MkdirAll(filepath.Join(root, "repo", "Loose", "Fake.csproj"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(root, "repo", "Outside.csproj"), filepath.Join(root, "Outside.csproj")); err != nil {
		t.Fatal(err)
	}
	boundary := filepath.Join(root, "repo")
	var projects WorkingProjects
	for file, want := range map[string]string{
		"App/Sub/Code.cs":          filepath.Join(boundary, "App"),
		"App/Sub/Lib/Deep/Code.cs": filepath.Join(boundary, "App", "Sub", "Lib"),
		"Loose/Code.cs":            "",
	} {
		unit := &model.SourceUnit{Path: filepath.Join(boundary, filepath.FromSlash(file))}
		projects.Bind(unit, boundary)
		if unit.PackageContext != want {
			t.Errorf("project directory of %s = %q, want %q", file, unit.PackageContext, want)
		}
	}
}

func TestConditionalOutsideDeclarationsKeepsFirstBranch(t *testing.T) {
	unit := parse(t, "Generated.cs", `namespace Shop;
public sealed partial class Request : IMessage<Request>
#if !COMPATIBILITY_MODE
    , IBufferMessage
#else
    , ILegacyMessage
#endif
{
    public void Build(Builder builder)
    {
        builder
            .UseA()
#if !WINDOWS
            .UseMaps()
#endif
            .UseB();
    }
#if DEBUG
    public void Trace() { }
#else
    public void Release() { }
#endif
}
public interface IBufferMessage { }
public interface ILegacyMessage { }
`)
	request := find(t, unit.Types, "Shop.Request")
	var bases []string
	for _, base := range slices.Concat(request.Extends, request.Implements) {
		bases = append(bases, base.Name)
	}
	if !slices.Contains(bases, "IBufferMessage") || slices.Contains(bases, "ILegacyMessage") {
		t.Fatalf("bases = %q", bases)
	}
	// The member-level conditional parses where it stands, so both of its
	// branches are kept.
	var methods []string
	for _, method := range request.Methods {
		methods = append(methods, method.Name)
	}
	if !slices.Equal(methods, []string{"Build", "Trace", "Release"}) {
		t.Fatalf("methods = %q", methods)
	}
	var lines []int
	for _, diagnostic := range unit.Diagnostics {
		if diagnostic.Code == DiagnosticConditionalFirstBranch {
			lines = append(lines, diagnostic.Span.Start.Line)
		}
	}
	if !slices.Equal(lines, []int{3, 13}) {
		t.Fatalf("first-branch diagnostics at lines %v", lines)
	}
}

func TestAliasQualifiedNameBindsUsingAliasOnly(t *testing.T) {
	unit := parse(t, "Alias.cs", `using Dom = Shop.Domain;
namespace Shop.Domain { public class Order { } }
namespace Shop.App
{
    public class Dom { public class Order { } }
    public class Service { Dom::Order order; Dom.Order nested; Ext::Order external; }
}
`)
	want := []string{
		"Shop.App.Service -field-> Shop.App.Dom.Order nested",
		"Shop.App.Service -field-> Shop.Domain.Order order",
	}
	if got := edges(unit.Types); !slices.Equal(got, want) {
		t.Fatalf("edges = %q, want %q", got, want)
	}
}
