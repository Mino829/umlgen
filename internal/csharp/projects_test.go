package csharp

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"unicode/utf16"

	"github.com/Mino829/umlgen/internal/model"
)

func TestProjectSDKImplicitNamespaces(t *testing.T) {
	base := []string{"System", "System.Collections.Generic", "System.IO", "System.Linq", "System.Net.Http", "System.Threading", "System.Threading.Tasks"}
	for sdk, extra := range map[string][]string{
		"Microsoft.NET.Sdk":                   nil,
		"Microsoft.NET.Sdk.Razor":             nil,
		"Microsoft.NET.Sdk.Web/9.0.0":         {"System.Net.Http.Json", "Microsoft.AspNetCore.Builder", "Microsoft.AspNetCore.Hosting", "Microsoft.AspNetCore.Http", "Microsoft.AspNetCore.Routing", "Microsoft.Extensions.Configuration", "Microsoft.Extensions.DependencyInjection", "Microsoft.Extensions.Hosting", "Microsoft.Extensions.Logging"},
		"Microsoft.NET.Sdk.Worker":            {"Microsoft.Extensions.Configuration", "Microsoft.Extensions.DependencyInjection", "Microsoft.Extensions.Hosting", "Microsoft.Extensions.Logging"},
		"Microsoft.NET.Sdk.BlazorWebAssembly": {"System.Net.Http.Json", "Microsoft.AspNetCore.Components.WebAssembly.Hosting", "Microsoft.Extensions.Configuration", "Microsoft.Extensions.DependencyInjection", "Microsoft.Extensions.Logging"},
		"Custom.Tools.Sdk":                    nil,
	} {
		t.Run(sdk, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, "Test.csproj")
			// MSBuild XML can use either UTF-8 or UTF-16 with a BOM.
			text := `<?xml version="1.0" encoding="utf-16"?><Project><Sdk Name="` + sdk + `"/><PropertyGroup><ImplicitUsings>enable</ImplicitUsings></PropertyGroup></Project>`
			content := []byte{0xff, 0xfe}
			for _, word := range utf16.Encode([]rune(text)) {
				content = binary.LittleEndian.AppendUint16(content, word)
			}
			if err := os.WriteFile(path, content, 0o644); err != nil {
				t.Fatal(err)
			}
			var projects WorkingProjects
			unit := parse(t, filepath.Join(root, "App.cs"), "namespace App; class Consumer {}")
			projects.Bind(unit, root)
			Link([]*model.SourceUnit{unit})
			var got []string
			for _, imported := range unit.Types[0].Imports {
				got = append(got, imported.Name)
			}
			slices.Sort(got)
			want := slices.Concat(base, extra)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("linked namespaces = %v, want %v", got, want)
			}
		})
	}
}

func TestProjectReferencesAreTransitiveAndLiteral(t *testing.T) {
	root := t.TempDir()
	web := filepath.Join(root, "Web", "Web.csproj")
	app := filepath.Join(root, "App", "App.csproj")
	domain := filepath.Join(root, "Domain", "Domain.csproj")
	other := filepath.Join(root, "Other", "Other.csproj")
	for path, content := range map[string]string{
		web: `<Project><ItemGroup><ProjectReference Include="..\App\App.csproj" /><ProjectReference Include="../Other/Other.csproj" Condition="'$(X)' == ''" /><ProjectReference Include="$(Root)/Other/Other.csproj" /><ProjectReference Include="../Other/Other.csproj" ReferenceOutputAssembly="False" /></ItemGroup></Project>`,
		// App has no selected source; its skipped reference is still reported.
		app:    `<Project><ItemGroup><ProjectReference Include="../Domain/Domain.csproj;../Missing/Missing.csproj" /><ProjectReference Include="../Other/Other.csproj" Condition="'$(Y)' == ''" /></ItemGroup></Project>`,
		domain: `<Project><ItemGroup><ProjectReference Include="../Web/Web.csproj" /></ItemGroup></Project>`,
		other:  `<Project />`,
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Each project is a separate source root outside Git.
	var projects WorkingProjects
	for _, project := range []string{app, domain, other, web} {
		projects.Index(filepath.Dir(project))
	}
	unit := parse(t, filepath.Join(root, "Web", "Main.cs"), "class Main {}")
	projects.Bind(unit, filepath.Join(root, "Web"))
	if len(unit.Compilations) != 1 || unit.Compilations[0].Path != web {
		t.Fatalf("compilations = %v", unit.Compilations)
	}
	messages := func(warnings []model.CompilationWarning) []string {
		var result []string
		for _, warning := range warnings {
			result = append(result, filepath.Base(warning.Path)+": "+warning.Message)
		}
		return result
	}
	if got, want := messages(unit.ProjectWarnings), []string{"Web.csproj: ignored MSBuild ProjectReference (Condition is not evaluated)", "Web.csproj: ignored MSBuild ProjectReference (property references are not expanded)"}; !slices.Equal(got, want) {
		t.Errorf("warnings = %q, want %q", got, want)
	}
	// The cycle back to Web is cut; Other is behind a Condition, a property,
	// and a build-only reference.
	references, warnings := projects.References(web)
	if want := []string{app, domain}; !slices.Equal(references, want) {
		t.Errorf("references = %q, want %q", references, want)
	}
	if got, want := messages(warnings), []string{"App.csproj: ignored MSBuild ProjectReference (Condition is not evaluated)"}; !slices.Equal(got, want) {
		t.Errorf("visited warnings = %q, want %q", got, want)
	}
}

func TestLinkedSourceDoesNotForwardReceivedUsings(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "Web", "Web.csproj")
	sharedProject := filepath.Join(root, "Shared", "Shared.csproj")
	projects := NewProjects(root, []string{sharedProject, project}, func(path string) ([]byte, error) {
		if path == project {
			return []byte(`<Project><ItemGroup><Compile Include="../Shared/Link.cs" /><Using Include="Hosted" /></ItemGroup></Project>`), nil
		}
		return []byte(`<Project />`), nil
	})
	units := []*model.SourceUnit{
		parse(t, filepath.Join(root, "Web", "Usings.cs"), "global using Domain;"),
		parse(t, filepath.Join(root, "Shared", "Link.cs"), "namespace Shared; class Link { Target target; Host host; }"),
		parse(t, filepath.Join(root, "Shared", "Other.cs"), "namespace Shared; class Other { Target target; Host host; }"),
		parse(t, filepath.Join(root, "Types.cs"), "namespace Domain { class Target {} } namespace Hosted { class Host {} }"),
	}
	for _, unit := range units {
		projects.Bind(unit)
	}
	Link(units)
	Link(units)
	var types []model.Type
	for _, unit := range units {
		types = append(types, unit.Types...)
	}
	want := []string{"Shared.Link -field-> Domain.Target target", "Shared.Link -field-> Hosted.Host host"}
	if got := edges(types); !slices.Equal(got, want) {
		t.Fatalf("relationships = %q, want %q", got, want)
	}
}
