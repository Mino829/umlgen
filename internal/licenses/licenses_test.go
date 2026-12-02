package licenses

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

var requirement = regexp.MustCompile(`(?m)^\s*(?:require\s+)?([\w.~-]+\.[\w.~/-]+)\s+(v\S+)`)

// Every go.mod requirement is linked into the binary today; a requirement
// used only by tests would have to be excluded here.
func TestTextCoversProjectGoAndEveryRequiredModule(t *testing.T) {
	project, err := os.ReadFile("../../LICENSE")
	if err != nil {
		t.Fatal(err)
	}
	normalized := strings.TrimSpace(strings.ReplaceAll(string(project), "\r\n", "\n"))
	at := strings.Index(Text, normalized)
	if at < 0 {
		t.Fatal("embedded notices do not contain the project LICENSE")
	}
	if first := strings.Index(Text, "\n===="); first < 0 || at < first || strings.Contains(Text[:at], "github.com/") {
		t.Fatal("the project LICENSE is not the first notice")
	}
	if !strings.Contains(Text, "Go runtime and standard library - LICENSE") || !strings.Contains(Text, "The Go Authors") {
		t.Fatal("embedded notices do not contain the Go license")
	}

	gomod, err := os.ReadFile("../../go.mod")
	if err != nil {
		t.Fatal(err)
	}
	modules := requirement.FindAllStringSubmatch(string(gomod), -1)
	if len(modules) < 8 {
		t.Fatalf("read only %d requirements from go.mod", len(modules))
	}
	for _, module := range modules {
		heading := "\n" + module[1] + " " + module[2] + " - LICENSE\n"
		if !strings.Contains(Text, heading) {
			t.Errorf("no license section for %s %s; run: python3 scripts/generate-licenses.py", module[1], module[2])
		}
	}
	// Sections are ordered by module path.
	var paths []string
	for _, line := range strings.Split(Text, "\n") {
		if name, _, ok := strings.Cut(line, " v"); ok && strings.HasSuffix(line, " - LICENSE") {
			paths = append(paths, name)
		}
	}
	for i := 1; i < len(paths); i++ {
		if paths[i-1] >= paths[i] {
			t.Errorf("sections out of order: %s before %s", paths[i-1], paths[i])
		}
	}

	for _, heading := range []string{
		"github.com/tree-sitter/go-tree-sitter v0.25.0 - src/unicode/LICENSE",
		"gopkg.in/yaml.v3 v3.0.1 - NOTICE",
	} {
		if !strings.Contains(Text, heading) {
			t.Errorf("missing nested notice %q", heading)
		}
	}
	if strings.Contains(Text, "\r") {
		t.Error("embedded notices contain carriage returns")
	}
}
