package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCSharpProjectUsingsFollowMetadataWithWarmCache(t *testing.T) {
	root := t.TempDir()
	t.Setenv("UMLGEN_CACHE_DIR", filepath.Join(t.TempDir(), "cache"))
	for path, content := range map[string]string{
		"Directory.Build.props": `<Project><PropertyGroup><ImplicitUsings>true</ImplicitUsings></PropertyGroup>
<ItemGroup><Using Include="Domain.Aux" /></ItemGroup></Project>`,
		"Directory.Build.targets": `<Project><ItemGroup>
<Using Remove="System.IO" /><Using Include="Domain.Order" Alias="Purchase" />
<Using Include="Domain.Outer" Static="true" /><Using Include="Domain.Dynamic" Alias="$(Alias)" />
<Using Include="Domain.Dynamic" Condition="true" />
</ItemGroup><ItemGroup Condition="true"><Using Include="Domain.Conditional" /></ItemGroup></Project>`,
		"Web/Web.csproj": "\ufeff" + `<Project Sdk="Microsoft.NET.Sdk.Web/9.0.0">
<PropertyGroup Condition="true"><ImplicitUsings>disable</ImplicitUsings></PropertyGroup>
<PropertyGroup><ImplicitUsings>$(UsingMode)</ImplicitUsings></PropertyGroup></Project>`,
		"Plain/Plain.csproj": `<Project Sdk="Microsoft.NET.Sdk.Web">
<PropertyGroup><ImplicitUsings>disable</ImplicitUsings></PropertyGroup></Project>`,
		"Domain/Domain.csproj": `<Project />`,
		"Domain/Types.cs": `namespace Microsoft.Extensions.DependencyInjection { public interface IEventBusBuilder {} }
namespace System.IO { public class FileMarker {} }
namespace Domain { public class Order {} public class Outer { public class Nested {} } }
namespace Domain.Aux { public class Helper {} }
namespace Domain.Dynamic { public class DynamicMarker {} }
namespace Domain.Conditional { public class ConditionalMarker {} }`,
		"Web/Endpoint.cs": `namespace Web; class Endpoint {
IEventBusBuilder bus; Purchase order; Nested nested; Helper helper; FileMarker missing;
DynamicMarker dynamicMarker; ConditionalMarker conditionalMarker; }`,
		"Web/Local.cs":      `namespace Web.Local; interface IEventBusBuilder {} class LocalEndpoint { IEventBusBuilder bus; }`,
		"Plain/Endpoint.cs": `namespace Plain; class Endpoint { IEventBusBuilder bus; }`,
	} {
		packageCLIWrite(t, filepath.Join(root, filepath.FromSlash(path)), content)
	}
	output := filepath.Join(t.TempDir(), "class.puml")
	run := func() (string, string) {
		result := packageCLISuccess(t, "class", root, "--language", "csharp", "--explain", "-o", output)
		return packageCLIRead(t, output), result.stderr
	}
	diagram, warnings := run()
	for _, edge := range []string{
		`T_Web_Endpoint --> "1" T_Microsoft_Extensions_DependencyInjection_IEventBusBuilder`,
		`T_Web_Endpoint --> "1" T_Domain_Order`,
		`T_Web_Endpoint --> "1" T_Domain_Outer_Nested`,
		`T_Web_Endpoint --> "1" T_Domain_Aux_Helper`,
		`T_Web_Local_LocalEndpoint --> "1" T_Web_Local_IEventBusBuilder`,
	} {
		if !strings.Contains(diagram, edge) {
			t.Errorf("missing %s:\n%s", edge, diagram)
		}
	}
	for _, edge := range []string{
		`T_Plain_Endpoint -->`,
		`T_Web_Endpoint --> "1" T_System_IO_FileMarker`,
		`T_Web_Endpoint --> "1" T_Domain_Dynamic_DynamicMarker`,
		`T_Web_Endpoint --> "1" T_Domain_Conditional_ConditionalMarker`,
	} {
		if strings.Contains(diagram, edge) {
			t.Errorf("unexpected %s:\n%s", edge, diagram)
		}
	}
	for _, diagnostic := range []string{
		"ignored MSBuild PropertyGroup (Condition is not evaluated)",
		"ignored MSBuild ItemGroup (Condition is not evaluated)",
		"ignored MSBuild Using (Condition is not evaluated)",
		"ignored MSBuild Using (property references are not expanded)",
		"ignored MSBuild ImplicitUsings (property references are not expanded)",
	} {
		if !strings.Contains(warnings, diagnostic) {
			t.Errorf("missing warning %q:\n%s", diagnostic, warnings)
		}
	}

	packageCLIWrite(t, filepath.Join(root, "Directory.Build.props"), `<Project><PropertyGroup><ImplicitUsings>false</ImplicitUsings></PropertyGroup></Project>`)
	updated, _ := run()
	for _, removed := range []string{
		`T_Web_Endpoint --> "1" T_Microsoft_Extensions_DependencyInjection_IEventBusBuilder`,
		`T_Web_Endpoint --> "1" T_Domain_Aux_Helper`,
	} {
		if strings.Contains(updated, removed) {
			t.Errorf("warm cache retained %s:\n%s", removed, updated)
		}
	}
	if !strings.Contains(updated, `T_Web_Endpoint --> "1" T_Domain_Order`) {
		t.Errorf("warm cache lost the independent alias binding:\n%s", updated)
	}
	packageCLIWrite(t, filepath.Join(root, "Web", "Web.csproj"), `<Project><Sdk Name="Microsoft.NET.Sdk.Web" /><PropertyGroup><ImplicitUsings>enable</ImplicitUsings></PropertyGroup></Project>`)
	packageCLIWrite(t, filepath.Join(root, "Directory.Build.targets"), `<Project />`)
	updated, _ = run()
	if !strings.Contains(updated, `T_Web_Endpoint --> "1" T_Microsoft_Extensions_DependencyInjection_IEventBusBuilder`) ||
		!strings.Contains(updated, `T_Web_Endpoint --> "1" T_System_IO_FileMarker`) ||
		strings.Contains(updated, `T_Web_Endpoint --> "1" T_Domain_Order`) {
		t.Fatalf("warm cache did not use edited project and targets:\n%s", updated)
	}
}

func TestCSharpProjectWarningsFollowCompilationMembership(t *testing.T) {
	root := packageDiffRepo(t, "csharp")
	packageCLIWrite(t, "Shared/Hook.cs", `namespace Shared; class Hook {}`)
	packageCLIWrite(t, "Directory.Build.props", `<Project>
<PropertyGroup Condition="true"><TargetFramework>net9.0</TargetFramework></PropertyGroup>
<ItemGroup Condition="true"><PackageReference Include="Unrelated" /></ItemGroup>
<ItemGroup><PackageReference Include="Unrelated" Condition="true" /></ItemGroup>
</Project>`)
	packageCLIWrite(t, "Web/Web.csproj", `<Project><ItemGroup><Compile Include="../Shared/Hook.cs" /></ItemGroup></Project>`)
	packageCLIWrite(t, "Web/Directory.Build.targets", `<Project><ItemGroup Condition="true"><Using Include="Relevant" /></ItemGroup></Project>`)
	packageCLIWrite(t, "Other/Other.csproj", `<Project><ItemGroup><Using Include="Unrelated" Condition="true" /></ItemGroup></Project>`)
	output := filepath.Join(t.TempDir(), "class.puml")
	result := packageCLISuccess(t, "class", filepath.Join(root, "Shared"), "--language", "csharp", "--explain", "-o", output)
	if !strings.Contains(result.stderr, "Directory.Build.targets") || !strings.Contains(result.stderr, "ignored MSBuild ItemGroup (Condition is not evaluated)") {
		t.Fatalf("missing warning from the including project's targets:\n%s", result.stderr)
	}
	for _, unwanted := range []string{"Directory.Build.props", "Other.csproj"} {
		if strings.Contains(result.stderr, unwanted) {
			t.Errorf("unexpected warning from %s:\n%s", unwanted, result.stderr)
		}
	}
}

func TestCSharpProjectMetadataComesFromEachSnapshot(t *testing.T) {
	root := packageDiffRepo(t, "csharp")
	for path, content := range map[string]string{
		"Directory.Build.props":       `<Project><PropertyGroup><ImplicitUsings>disable</ImplicitUsings></PropertyGroup></Project>`,
		"Domain/Domain.csproj":        `<Project />`,
		"Domain/Types.cs":             `namespace Microsoft.AspNetCore.Hosting { public interface IDbSeeder {} } namespace First { public class One {} } namespace Second { public class Two {} }`,
		"Web/Web.csproj":              `<Project Sdk="Microsoft.NET.Sdk" />`,
		"Web/Globals.cs":              `global using First; global using Chosen = First.One;`,
		"Web/Endpoint.cs":             `namespace Web; class Endpoint { IDbSeeder seed; Two doNotImport; }`,
		"Worker/Worker.csproj":        `<Project><ItemGroup><Compile Include="../Shared/Hook.cs" /></ItemGroup></Project>`,
		"Worker/Globals.cs":           `global using Second; global using Chosen = Second.Two;`,
		"Shared/Shared.csproj":        `<Project />`,
		"Shared/Hook.cs":              `namespace Shared; class Hook { One first; Two second; IDbSeeder seed; Chosen ambiguous; }`,
		"Shared/NotIncluded.cs":       `namespace Shared; class NotIncluded { One first; Two second; }`,
		"Web/Directory.Build.targets": `<Project />`,
	} {
		packageCLIWrite(t, filepath.Join(root, filepath.FromSlash(path)), content)
	}
	base := packageDiffCommit(t, root, "before web imports")
	props := filepath.Join(root, "Directory.Build.props")
	targets := filepath.Join(root, "Web", "Directory.Build.targets")
	project := filepath.Join(root, "Web", "Web.csproj")
	packageCLIWrite(t, project, `<Project Sdk="Microsoft.NET.Sdk.Web" />`)
	packageCLIWrite(t, props, `<Project><PropertyGroup><ImplicitUsings>enable</ImplicitUsings></PropertyGroup></Project>`)
	packageCLIWrite(t, targets, `<Project><ItemGroup>
<Compile Include="..\Shared\Hook.cs" Link="Hook.cs" /><Compile Include="..\Shared\*.cs" />
<Compile Include="..\Shared\NotIncluded.cs" Condition="true" />
<Compile Include="..\Shared\NotIncluded.cs;$(MoreSources)" />
</ItemGroup></Project>`)
	head := packageDiffCommit(t, root, "include shared C# source in the web project")
	packageCLIWrite(t, project, `<Project Sdk="Microsoft.NET.Sdk" />`)
	packageCLIWrite(t, props, `<Project><PropertyGroup><ImplicitUsings>false</ImplicitUsings></PropertyGroup></Project>`)
	packageCLIWrite(t, targets, `<Project />`)

	code, err, report, stderr := runRelationshipCLI("diff", base+".."+head, "--report", "relationships", "--language", "csharp", "--explain")
	if code != exitOK || err != nil {
		t.Fatalf("relationship diff: code %d, error %v\n%s", code, err, stderr)
	}
	for _, want := range []string{
		"uncertain Web.Endpoint -> Microsoft.AspNetCore.Hosting.IDbSeeder [field] (evidence: 0 -> 1)",
		"uncertain Shared.Hook -> Microsoft.AspNetCore.Hosting.IDbSeeder [field] (evidence: 0 -> 1)",
		"uncertain Shared.Hook -> First.One [field] (evidence: 0 -> 1)",
		"uncertain Shared.Hook -> Second.Two [field] (evidence: 2 -> 1)", // the Chosen alias becomes ambiguous
	} {
		if !strings.Contains(report, want) {
			t.Errorf("missing %q:\n%s", want, report)
		}
	}
	for _, unwanted := range []string{"Web.Endpoint -> Second.Two", "Shared.NotIncluded ->"} {
		if strings.Contains(report, unwanted) {
			t.Errorf("unexpected %q:\n%s", unwanted, report)
		}
	}

	// A working-tree class diff must bind this deleted declaration using the
	// base project and its globals, not the edited checkout.
	if err := os.Remove(filepath.Join(root, "Shared", "Hook.cs")); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(t.TempDir(), "deleted.puml")
	packageCLISuccess(t, "diff", head, "--language", "csharp", "--depth", "1", "-o", output)
	diagram := packageCLIRead(t, output)
	for _, pair := range []string{
		`T_Shared_Hook --> "1" T_First_One`,
		`T_Shared_Hook --> "1" T_Second_Two`,
		`T_Shared_Hook --> "1" T_Microsoft_AspNetCore_Hosting_IDbSeeder`,
	} {
		if !strings.Contains(diagram, pair) {
			t.Errorf("deleted source lost base binding %q:\n%s", pair, diagram)
		}
	}
}

func TestWatchObservesCSharpProjectMetadataContent(t *testing.T) {
	root := packageDiffRepo(t, "csharp")
	packageCLIWrite(t, "Shared/Link.cs", "namespace Shared; class Link {}")
	metadata := map[string][2]string{
		"Web/Web.csproj":              {`<Project><ItemGroup><Compile Include="../Shared/Link.cs" /></ItemGroup></Project>`, `<Project><ItemGroup><Compile Include="../Shared/Other.cs" /></ItemGroup></Project>`},
		"Directory.Build.props":       {`<Project><PropertyGroup><ImplicitUsings>true</ImplicitUsings></PropertyGroup></Project>`, `<Project><PropertyGroup><ImplicitUsings>false</ImplicitUsings></PropertyGroup></Project>`},
		"Web/Directory.Build.targets": {`<Project><ItemGroup><Using Include="First" /></ItemGroup></Project>`, `<Project><ItemGroup><Using Include="Other" /></ItemGroup></Project>`},
	}
	for path, versions := range metadata {
		packageCLIWrite(t, path, versions[0])
	}
	req := watchTestRequest(t, "Shared", "--language", "csharp")
	before := watchTestPlan(t, req)
	for path, versions := range metadata {
		packageCLIWrite(t, path, versions[1])
		key := filepath.Join(root, filepath.FromSlash(path))
		if watchTestPlan(t, req).snapshot[key] == before.snapshot[key] {
			t.Errorf("watch missed a content change to %s", path)
		}
	}
}
