package deployment

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/Mino829/umlgen/internal/scanner"
)

func TestLoadManifestBoundsInput(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	large := write("large.yaml", "services: {}\n")
	if err := os.Truncate(large, scanner.MaxManifestBytes+1); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadManifest(large, "auto"); !errors.Is(err, scanner.ErrTooLarge) {
		t.Fatalf("oversized manifest: %v", err)
	}
	if _, err := LoadManifest(dir, "auto"); !errors.Is(err, scanner.ErrNotRegular) {
		t.Fatalf("directory manifest: %v", err)
	}
	for name, tt := range map[string]struct{ content, want string }{
		"documents": {strings.Repeat("---\n{}\n", maxYAMLDocuments+1), "YAML documents"},
		"depth":     {"services:\n  api:\n    labels: " + strings.Repeat("[", maxYAMLDepth) + strings.Repeat("]", maxYAMLDepth) + "\n", "nesting"},
		"nodes":     {"services:\n  api:\n    labels: [" + strings.Repeat("0,", maxYAMLNodes) + "0]\n", "nodes"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := LoadManifest(write(name+".yaml", tt.content), "auto")
			if !errors.Is(err, ErrInput) || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
		})
	}
	// Within the limits, a manifest still loads.
	if _, err := LoadManifest(write("ok.yaml", "services:\n  api:\n    image: example/api:1\n"), "auto"); err != nil {
		t.Fatal(err)
	}
}

// Input over the node, depth or document budget is rejected before it is
// decoded: the heap it costs is a small multiple of its bytes, not of its
// decoded nodes.
func TestOverBudgetYAMLIsRejectedBeforeDecoding(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	// More than the node budget once decoded.
	dense := strings.Repeat("0,", maxYAMLNodes) + "0"
	// Over the depth budget near the start, then 300,000 nodes: within the
	// node and byte budgets, so only the depth check stops their decoding.
	deep := strings.Repeat("[", maxYAMLDepth) + strings.Repeat("]", maxYAMLDepth) + ", [" + strings.Repeat("0,", 300_000) + "0]"
	// Empty documents up to the document budget, then a dense one beyond it,
	// within the node budget.
	documents := strings.Repeat("---\n", maxYAMLDocuments) + "---\n[" + strings.Repeat("0,", 300_000) + "0]\n"
	boundary := write("architecture.yaml", "version: 1\ncomponents:\n  - name: api\n    match: [{language: java, package_prefix: api}]\n")
	loadManifest := func(path string) error {
		_, err := LoadManifest(path, "auto")
		return err
	}
	loadMapping := func(path string) error {
		_, err := BindComponents(Graph{}, boundary, path)
		return err
	}
	loadBoundary := func(path string) error {
		_, err := BindComponents(Graph{}, path, "")
		return err
	}
	for name, tt := range map[string]struct {
		content, want string
		load          func(path string) error
	}{
		"manifest nodes": {"services: {api: {labels: [" + dense + "]}}\n", "nodes", loadManifest},
		"manifest depth": {"services: {api: {labels: [" + deep + "]}}\n", "nesting", loadManifest},
		"mapping nodes":  {"version: 1\nbindings: [" + dense + "]\n", "nodes", loadMapping},
		"mapping depth":  {"version: 1\nbindings: [" + deep + "]\n", "nesting", loadMapping},
		"boundary nodes": {"version: 1\ncomponents: [" + dense + "]\n", "nodes", loadBoundary},
		"boundary depth": {"version: 1\ncomponents: [" + deep + "]\n", "nesting", loadBoundary},
		// Document counts are each loader's rule, not a YAML structure error.
		"manifest documents": {documents, "documents", loadManifest},
		"mapping documents":  {documents, "documents", loadMapping},
		"boundary documents": {"version: 1\ncomponents: []\n---\n[" + strings.Repeat("0,", 300_000) + "0]\n", "one YAML document", loadBoundary},
	} {
		t.Run(name, func(t *testing.T) {
			path := write(strings.ReplaceAll(name, " ", "-")+".yaml", tt.content)
			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			err := tt.load(path)
			runtime.ReadMemStats(&after)
			structure := !strings.HasSuffix(name, "documents")
			if !errors.Is(err, ErrInput) || errors.Is(err, scanner.ErrYAMLStructure) != structure || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want invalid input over the %s budget", err, tt.want)
			}
			// Reading the file costs a few times its size; decoding hundreds of
			// thousands of nodes would cost far more.
			if allocated, limit := after.TotalAlloc-before.TotalAlloc, uint64(8*len(tt.content)); allocated > limit {
				t.Fatalf("allocated %d bytes for %d input bytes, want at most %d", allocated, len(tt.content), limit)
			}
		})
	}
}

// Punctuation in a ConfigMap payload or a comment is no YAML structure, so it
// neither trips the node budget nor changes the resources drawn beside it.
func TestScalarPunctuationKeepsKubernetesGraph(t *testing.T) {
	const resources = "---\napiVersion: apps/v1\nkind: Deployment\nmetadata: {name: web}\nspec:\n  template:\n    metadata: {labels: {app: web}}\n    spec: {containers: [{name: web, image: web:1}]}\n---\napiVersion: v1\nkind: Service\nmetadata: {name: web}\nspec:\n  selector: {app: web}\n  ports: [{port: 8080}]\n"
	path := filepath.Join(t.TempDir(), "cluster.yaml")
	load := func(rows string) Graph {
		t.Helper()
		return loadWithoutHashes(t, path, "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: rows}\ndata:\n  rows.csv: |\n    "+rows+"\n  # "+rows+"\n"+resources)
	}
	want := load("a,b")
	if len(want.Nodes) == 0 || len(want.Edges) == 0 {
		t.Fatalf("resources not drawn: %+v", want)
	}
	// A million commas in the payload and as many in the comment.
	if got := load(strings.Repeat("a,b,[c]: {d}, ", maxYAMLNodes/4)); !reflect.DeepEqual(got, want) {
		t.Fatalf("punctuation changed the graph:\n got %+v\nwant %+v", got, want)
	}
}

// A dense Compose extension within the node budget is counted by the nodes it
// decodes to, not by its punctuation, so the services beside it still load.
func TestDenseComposeExtensionWithinBudgetKeepsGraph(t *testing.T) {
	const services = "services:\n  api:\n    image: example/api:1\n    depends_on: [db]\n  db:\n    image: example/db:1\n"
	path := filepath.Join(t.TempDir(), "compose.yaml")
	want := loadWithoutHashes(t, path, services)
	if len(want.Nodes) == 0 || len(want.Edges) == 0 {
		t.Fatalf("services not drawn: %+v", want)
	}
	// 130,000 small mappings: about 390,000 decoded nodes in under 1 MiB.
	dense := "x-data: [" + strings.Repeat("{a: b}, ", 130_000) + "{a: b}]\n"
	if got := loadWithoutHashes(t, path, services+dense); !reflect.DeepEqual(got, want) {
		t.Fatalf("extension changed the graph:\n got %+v\nwant %+v", got, want)
	}
	// 210,000 explicit pairs: 630,000 decoded nodes, within the budget only
	// when each pair counts once across its "?" and ":".
	explicit := "x-data:\n" + strings.Repeat("  - ? a\n    : b\n", 210_000)
	if got := loadWithoutHashes(t, path, services+explicit); !reflect.DeepEqual(got, want) {
		t.Fatalf("explicit pairs changed the graph:\n got %+v\nwant %+v", got, want)
	}
}

// loadWithoutHashes loads content as a manifest at path, then clears the file
// hash, which alone tells contents apart that draw the same graph.
func loadWithoutHashes(t *testing.T, path, content string) Graph {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	graph, err := LoadManifest(path, "auto")
	if err != nil {
		t.Fatal(err)
	}
	for i := range graph.Sources {
		graph.Sources[i].Hash = ""
	}
	for i := range graph.Nodes {
		graph.Nodes[i].Origin.Hash = ""
		for j := range graph.Nodes[i].Ports {
			graph.Nodes[i].Ports[j].Origin.Hash = ""
		}
	}
	for i := range graph.Edges {
		graph.Edges[i].Origin.Hash = ""
	}
	for i := range graph.Diagnostics {
		graph.Diagnostics[i].Origin.Hash = ""
	}
	return graph
}

func TestYAMLBudgetChecksChildrenBeforeSizingDuplicateKeySet(t *testing.T) {
	wide := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	for i := range 1000 {
		wide.Content = append(wide.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: strconv.Itoa(i)}, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null"})
	}
	allocs := func(n *yaml.Node, nodes int) float64 {
		return testing.AllocsPerRun(10, func() {
			budget := yamlBudget{nodes: nodes}
			if budget.validate(n, 0) == nil {
				t.Fatal("over-budget YAML accepted")
			}
		})
	}
	// Rejecting the wide mapping costs only the error, as rejecting a scalar does.
	if got, want := allocs(wide, 10), allocs(&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str"}, 0); got != want {
		t.Fatalf("over-budget mapping: %v allocations, want %v", got, want)
	}
}
