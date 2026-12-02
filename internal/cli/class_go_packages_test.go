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
