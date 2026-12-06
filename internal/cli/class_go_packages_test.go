package cli

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

// Class and package diagrams must agree on Go packages whose declared names
// differ from their import paths, under a quoted module directive, and must
// skip the directories the go tool ignores.
func TestGoClassDiagramMatchesPackageDiagram(t *testing.T) {
	root := t.TempDir()
	for path, content := range map[string]string{
		"go.mod":                "module \"example.com/app\"\n\ngo 1.25\n",
		"m/v2/model.go":         "package m\n\ntype Model struct{}\n",
		"go-client/client.go":   "package client\n\ntype Client struct{}\n",
		"testdata/fixture.go":   "package fixture\n\ntype Fixture struct{}\n",
		"_hidden/hidden.go":     "package hidden\n\ntype Hidden struct{}\n",
		".cache/cached.go":      "package cache\n\ntype Cached struct{}\n",
		"service/_generated.go": "package service\n\ntype Generated struct{}\n",
		"service/service.go": `package service

import (
	"example.com/app/go-client"
	"example.com/app/m/v2"
)

type Service struct {
	model   *m.Model
	client  *client.Client
	onClose func(code int) error
}
`,
	} {
		packageCLIWrite(t, filepath.Join(root, filepath.FromSlash(path)), content)
	}
	run := func(command string) (string, string) {
		t.Helper()
		output := filepath.Join(t.TempDir(), "diagram.puml")
		var stdout, stderr bytes.Buffer
		code, err := Run([]string{command, root, "--language", "go", "--no-cache", "--output", output}, &stdout, &stderr)
		if err != nil || code != exitOK {
			t.Fatalf("%s: code=%d err=%v stderr=%s", command, code, err, stderr.String())
		}
		return stdout.String(), packageCLIRead(t, output)
	}

	classStdout, class := run("class")
	for _, want := range []string{
		`T_example_com_app_service_Service --> "1" T_example_com_app_m_v2_Model`,
		`T_example_com_app_service_Service --> "1" T_example_com_app_go_client_Client`,
		`-onClose: func<U+0028>code int<U+0029> error`,
	} {
		if !strings.Contains(class, want) {
			t.Errorf("class diagram lacks %q:\n%s", want, class)
		}
	}
	packageStdout, packages := run("package")
	for _, ignored := range []string{"Fixture", "Hidden", "Cached", "Generated", "testdata"} {
		if strings.Contains(class, ignored) || strings.Contains(packages, ignored) {
			t.Errorf("go-tool-ignored source %q was analysed:\n%s\n%s", ignored, class, packages)
		}
	}
	if !strings.Contains(classStdout, "Found 3 Go files") || !strings.Contains(packageStdout, "Selected 3 packages and 2 dependencies") {
		t.Fatalf("class stdout=%s\npackage stdout=%s", classStdout, packageStdout)
	}
}

func TestGoClassDiagramShowsExternalEmbeddingsAndUnnamedParameters(t *testing.T) {
	root := t.TempDir()
	packageCLIWrite(t, filepath.Join(root, "types.go"), `package sample
import ("io"; "net/http"; "sync")
type Base struct{}
type Wrapper struct {
	n int; http.FileSystem; m int
	sync.Mutex
	*Base
}
type RW interface { io.Reader; Close() error }
type Extended interface { RW }
type Binder interface { BindBody([]byte, any) error; Ignore(_ string); BindBase(Base) }
`)
	output := filepath.Join(t.TempDir(), "diagram.puml")
	result := packageCLISuccess(t, "class", root, "--language", "go", "--no-cache", "--explain", "--relations", "inheritance,parameter", "--show-relation-labels", "-o", output)
	diagram := packageCLIRead(t, output)
	for _, want := range []string{
		`class "Wrapper" as T_sample_Wrapper <<struct>> {
    -n: int
    {field} <U+007B>embedded<U+007D> http<U+002E>FileSystem
    -m: int
    {field} <U+007B>embedded<U+007D> sync<U+002E>Mutex
  }`,
		`interface "RW" as T_sample_RW {
    {field} <U+007B>embedded<U+007D> io<U+002E>Reader
    +Close(): error
  }`,
		`interface "Extended" as T_sample_Extended {
  }`,
		"T_sample_RW <|-- T_sample_Extended",
		"T_sample_Base <|-- T_sample_Wrapper",
		"+BindBody(<U+005B><U+005D>byte, any): error",
		"+Ignore(<U+005F>: string)",
		"T_sample_Binder ..> \"1\" T_sample_Base : parameter BindBase\n",
	} {
		if !strings.Contains(diagram, want) {
			t.Errorf("class diagram lacks %q:\n%s", want, diagram)
		}
	}
	for _, want := range []string{
		`sample.Wrapper [inheritance, unresolved]: reference="http.FileSystem"`,
		`sample.Wrapper [inheritance, unresolved]: reference="sync.Mutex"`,
	} {
		if !strings.Contains(result.stdout, want) {
			t.Errorf("explanation lacks %q:\n%s", want, result.stdout)
		}
	}
}

func TestGoClassDiagramShowsTypeSetsWithoutInheritance(t *testing.T) {
	root := t.TempDir()
	packageCLIWrite(t, filepath.Join(root, "items.go"), `package sample
 type Item struct{}
 func (Item) Mark() {}
`)
	packageCLIWrite(t, filepath.Join(root, "constraints.go"), `package sample
 type Number interface { ~int | ~float64 }
 type Only interface { Item }
 type Marked interface { int; ~int; comparable; Mark() }
 type Derived interface { Marked }
`)
	output := filepath.Join(t.TempDir(), "diagram.puml")
	result := packageCLISuccess(t, "class", root, "--language", "go", "--no-cache", "--explain", "--relations", "inheritance,implementation", "-o", output)
	diagram := packageCLIRead(t, output)
	for _, want := range []string{
		`interface "Number" as T_sample_Number {
    {field} <U+007B>constraint<U+007D> <U+007E>int <U+007C> <U+007E>float64
  }`,
		`interface "Only" as T_sample_Only {
    {field} <U+007B>constraint<U+007D> Item
  }`,
		`interface "Marked" as T_sample_Marked {
    {field} <U+007B>constraint<U+007D> int
    {field} <U+007B>constraint<U+007D> <U+007E>int
    {field} <U+007B>constraint<U+007D> comparable
    +Mark()
  }`,
		"T_sample_Marked <|-- T_sample_Derived",
	} {
		if !strings.Contains(diagram, want) {
			t.Errorf("class diagram lacks %q:\n%s", want, diagram)
		}
	}
	for _, unwanted := range []string{"T_sample_Item <|-- T_sample_Only", "<|.. T_sample_Item"} {
		if strings.Contains(diagram, unwanted) {
			t.Errorf("type set created relation %q:\n%s", unwanted, diagram)
		}
	}
	for _, reference := range []string{"~int | ~float64", "Item", "int", "~int", "comparable"} {
		if strings.Contains(result.stdout, `reference="`+reference+`"`) {
			t.Errorf("type restriction %q was reported as a relation:\n%s", reference, result.stdout)
		}
	}
}

func TestGoClassDiagramNormalizesImplementationSignatures(t *testing.T) {
	root := t.TempDir()
	for file, source := range map[string]string{
		"go.mod": "module example.com/signatures\n",
		"a/v2/store.go": `package a
 type Item struct{}
 type Store interface { Put(func(item Item), map[string][]*Item) (Item, error) }
 type Sink interface { Write(any) error }
 type Writer struct{}
 func (Writer) Write(interface{}) error { return nil }
`,
		"other/item.go": "package other\ntype Item struct{}\n",
		"b/decl.go": `package b
 import a "example.com/signatures/other"
 type Mem struct { Item a.Item }
 type Wrong struct{}
 func (Wrong) Put(func(input a.Item), map[string][]*a.Item) (a.Item, error) { panic("") }
`,
		"b/method.go": `package b
 import "example.com/signatures/a/v2"
 func (*Mem) Put(func(input a.Item), map[string][]*a.Item) (a.Item, error) { panic("") }
`,
		"b/dot.go": `package b
 import . "example.com/signatures/a/v2"
 type Dot struct{}
 func (Dot) Put(func(Item), map[string][]*Item) (Item, error) { panic("") }
`,
		"b/ambiguous.go": `package b
 import (. "example.com/signatures/a/v2"; . "example.com/unanalysed")
 type Ambiguous struct{}
 func (Ambiguous) Put(func(Item), map[string][]*Item) (Item, error) { panic("") }
`,
		"extra/types.go": `package extra
 import ("example.com/x/v5"; "gopkg.in/yaml.v3"; "example.com/go-client")
 type External interface { Put(x.T, yaml.Node, client.Item) }
 type Client struct{}
 func (Client) Put(x.T, yaml.Node, client.Item) {}
 type Repo[T any] interface { Get(string) (T, error) }
 type Memory[T any] struct{}
 func (*Memory[U]) Get(string) (U, error) { panic("") }
`,
		"shadow/writer.go": `package shadow
 type any struct{}
 type Shadow struct{}
 func (Shadow) Write(any) error { return nil }
`,
	} {
		packageCLIWrite(t, filepath.Join(root, filepath.FromSlash(file)), source)
	}
	t.Setenv("UMLGEN_CACHE_DIR", t.TempDir())
	output := filepath.Join(t.TempDir(), "diagram.puml")
	args := []string{"class", root, "--language", "go", "--verbose", "--explain", "-o", output}
	packageCLISuccess(t, args...)
	cold := packageCLIRead(t, output)
	warm := packageCLISuccess(t, args...)
	requireContains(t, warm.stdout, "Cache hits: 8, misses: 0")
	diagram := packageCLIRead(t, output)
	if diagram != cold {
		t.Fatalf("cached diagram differs from uncached diagram:\ncached:\n%s\nuncached:\n%s", diagram, cold)
	}
	for _, want := range []string{
		"T_example_com_signatures_a_v2_Store <|.. T_example_com_signatures_b_Mem",
		"T_example_com_signatures_a_v2_Store <|.. T_example_com_signatures_b_Dot",
		"T_example_com_signatures_a_v2_Sink <|.. T_example_com_signatures_a_v2_Writer",
		"T_example_com_signatures_extra_External <|.. T_example_com_signatures_extra_Client",
		"T_example_com_signatures_extra_Repo <|.. T_example_com_signatures_extra_Memory",
	} {
		if !strings.Contains(diagram, want) {
			t.Errorf("class diagram lacks %q:\n%s", want, diagram)
		}
	}
	for _, unwanted := range []string{
		"T_example_com_signatures_a_v2_Store <|.. T_example_com_signatures_b_Wrong",
		"T_example_com_signatures_a_v2_Store <|.. T_example_com_signatures_b_Ambiguous",
		"T_example_com_signatures_a_v2_Sink <|.. T_example_com_signatures_shadow_Shadow",
	} {
		if strings.Contains(diagram, unwanted) {
			t.Errorf("class diagram has an unsupported implementation %q:\n%s", unwanted, diagram)
		}
	}
}
