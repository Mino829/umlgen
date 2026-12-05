package csharp

import (
	"encoding/binary"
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
			projects := NewProjects(root, []string{path}, func(string) ([]byte, error) { return content, nil })
			unit := parse(t, filepath.Join(root, "App.cs"), "namespace App; class Consumer {}")
			projects.Bind(unit)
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
