package deployment

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Mino829/umlgen/internal/component"
)

func TestCredentialLikeDigestAuthorityIsNeverRetained(t *testing.T) {
	const secret = "PRIVATE_PASSWORD_DO_NOT_PRINT"
	path := deploymentInput(t, "compose.yaml", "services:\n  api:\n    image: 'user:"+secret+"@sha256:5000/team/image:1'\n")
	graph, err := LoadManifest(path, "auto")
	if err != nil {
		t.Fatal(err)
	}
	captured, _ := json.Marshal(graph)
	if strings.Contains(string(captured), secret) {
		t.Fatal("credential-like image reference retained in graph")
	}
	if !graph.Incomplete {
		t.Fatal("unsupported image was treated as a resolved literal artifact")
	}
}

func TestUnresolvedInheritanceCannotInventDefaultNetwork(t *testing.T) {
	path := deploymentInput(t, "compose.yaml", "services:\n  base:\n    image: app:1\n    networks: [back]\n  api:\n    image: app:1\n    extends: {service: base}\nnetworks:\n  back: {}\n")
	graph, err := LoadManifest(path, "auto")
	if err != nil {
		t.Fatal(err)
	}
	for _, edge := range graph.Edges {
		if edge.From == (ID{Kind: "compose-service", Name: "api"}) && edge.Kind == "network-member" {
			t.Fatalf("unresolved inheritance invented network membership: %+v", edge)
		}
	}
	if !graph.Incomplete {
		t.Fatal("unevaluated inheritance not diagnosed as incomplete")
	}
}

func TestComposeEmptyDocumentsKeepPhysicalProvenance(t *testing.T) {
	path := deploymentInput(t, "compose.yaml", "---\n---\nservices:\n  api: {image: app:1}\n")
	graph, err := LoadManifest(path, "auto")
	if err != nil {
		t.Fatal(err)
	}
	for _, node := range graph.Nodes {
		if node.ID.Kind == "compose-service" && node.Origin.Document != 2 {
			t.Fatalf("Compose origin uses nonphysical document ordinal: %+v", node.Origin)
		}
	}
}

func TestEmptyNetworkDeclarationCannotEraseUnresolvedInheritance(t *testing.T) {
	for _, value := range []string{"null", "[]", "{}"} {
		path := deploymentInput(t, "compose.yaml", "services:\n  base: {image: app:1, networks: [back]}\n  api:\n    image: app:1\n    extends: {service: base}\n    networks: "+value+"\nnetworks: {back: {}}\n")
		graph, err := LoadManifest(path, "auto")
		if err != nil {
			t.Fatal(err)
		}
		for _, edge := range graph.Edges {
			if edge.From == (ID{Kind: "compose-service", Name: "api"}) && edge.Kind == "network-member" {
				t.Fatalf("empty networks %s inferred membership under inheritance: %+v", value, edge)
			}
		}
	}
}

func TestUninterpretedPayloadKeysDoNotRejectManifest(t *testing.T) {
	path := deploymentInput(t, "cluster.yaml", "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: tcp-services}\ndata:\n  9000: \"default/web:8080\"\n  true: x\n---\napiVersion: apps/v1\nkind: Deployment\nmetadata: {name: web}\nspec:\n  template:\n    metadata: {labels: {app: web}}\n    spec: {containers: [{name: web, image: web:1}]}\n---\napiVersion: v1\nkind: Service\nmetadata: {name: web}\nspec:\n  selector: {app: web}\n  ports: [{port: 8080}]\n")
	graph, err := LoadManifest(path, "auto")
	if err != nil {
		t.Fatal(err)
	}
	if graph.Incomplete {
		t.Fatalf("unrelated ConfigMap payload made the graph incomplete: %+v", graph.Diagnostics)
	}
	compose := deploymentInput(t, "compose.yaml", "services:\n  api:\n    image: app:1\n    environment: {1: one}\nx-extra: {2: two}\n")
	if _, err := LoadManifest(compose, "auto"); err != nil {
		t.Fatal(err)
	}
}

func TestParsedMappingsStillRequireStringKeys(t *testing.T) {
	const secret = "PRIVATE_KEY_VALUE"
	for _, input := range []string{
		"apiVersion: v1\nkind: Service\nmetadata: {name: web}\nspec:\n  selector: {1: " + secret + "}\n",
		"apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: web, 7: " + secret + "}\nspec:\n  template:\n    spec: {containers: [{name: web, image: web:1}]}\n",
		"services:\n  api: {image: app:1, ports: [{target: 80, 9: " + secret + "}]}\n",
		"services:\n  api: {image: app:1, depends_on: {1: {condition: service_started}}}\n",
		"services:\n  api: {image: app:1, 1: " + secret + "}\n",
		"services:\n  api: {image: app:1, 1.5: " + secret + "}\n",
	} {
		path := deploymentInput(t, "manifest.yaml", input)
		_, err := LoadManifest(path, "auto")
		if !errors.Is(err, ErrInput) || !strings.Contains(err.Error(), "non-string YAML key") || strings.Contains(err.Error(), secret) {
			t.Fatalf("non-string key in parsed mapping accepted or disclosed: %v\n%s", err, input)
		}
	}
	duplicate := deploymentInput(t, "cluster.yaml", "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: c}\ndata: {9000: a, 9000: "+secret+"}\n")
	if _, err := LoadManifest(duplicate, "auto"); !errors.Is(err, ErrInput) || !strings.Contains(err.Error(), "duplicate YAML key") || strings.Contains(err.Error(), secret) {
		t.Fatalf("duplicate payload key accepted or disclosed: %v", err)
	}
}

func TestComposeMergeKeyHasDedicatedMessage(t *testing.T) {
	for _, input := range []string{
		"x-common: &common {image: app:1}\nservices:\n  api:\n    <<: *common\n",
		"services:\n  api:\n    <<: {image: app:1}\n",
	} {
		path := deploymentInput(t, "compose.yaml", input)
		_, err := LoadManifest(path, "auto")
		if !errors.Is(err, ErrInput) || !strings.Contains(err.Error(), "YAML merge keys are unsupported") {
			t.Fatalf("merge key not reported as unsupported merge: %v", err)
		}
	}
}

func TestNullOptionalFieldsAreAbsent(t *testing.T) {
	compose := deploymentInput(t, "compose.yaml", "services:\n  api:\n    image: app:1\n    ports:\n    volumes:\nvolumes:\nnetworks:\n")
	graph, err := LoadManifest(compose, "auto")
	if err != nil {
		t.Fatal(err)
	}
	for _, node := range graph.Nodes {
		if len(node.Ports) != 0 {
			t.Fatalf("null ports produced bindings: %+v", node)
		}
	}
	cluster := deploymentInput(t, "cluster.yaml", "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: web}\nspec:\n  replicas:\n  template:\n    metadata: {labels: {app: web}}\n    spec:\n      initContainers:\n      ephemeralContainers:\n      containers: [{name: web, image: web:1}]\n---\napiVersion: v1\nkind: Service\nmetadata: {name: web}\nspec:\n  selector: {app: web}\n  ports:\n")
	graph, err = LoadManifest(cluster, "auto")
	if err != nil {
		t.Fatal(err)
	}
	for _, node := range graph.Nodes {
		if node.Replicas != nil || len(node.Ports) != 0 {
			t.Fatalf("null optional field was interpreted: %+v", node)
		}
	}
	required := deploymentInput(t, "pod.yaml", "apiVersion: v1\nkind: Pod\nmetadata: {name: p}\nspec:\n  containers:\n")
	if _, err := LoadManifest(required, "auto"); !errors.Is(err, ErrInput) {
		t.Fatalf("null required containers accepted: %v", err)
	}
}

func TestBoundaryDefinitionErrorsKeepDetail(t *testing.T) {
	manifest := deploymentInput(t, "compose.yaml", "services:\n  api: {image: app:1}\n")
	source, err := LoadManifest(manifest, "auto")
	if err != nil {
		t.Fatal(err)
	}
	boundary := deploymentInput(t, "architecture.yaml", "version: 1\ncomponents:\n  - name: api\n    match: [{language: python, package_prefix: app}]\n")
	_, err = BindComponents(source, boundary, "")
	if !errors.Is(err, ErrInput) || !errors.Is(err, component.ErrBoundary) || !strings.Contains(err.Error(), `unsupported selector language "python"`) {
		t.Fatalf("boundary error lost detail or classification: %v", err)
	}
}
