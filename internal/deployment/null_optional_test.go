package deployment

import (
	"errors"
	"testing"
)

func TestEveryNullOptionalFieldIsAbsent(t *testing.T) {
	compose := map[string]string{
		"name":           "name: null\nservices:\n  api: {image: app:v1}\n",
		"version":        "version: null\nservices:\n  api: {image: app:v1}\n",
		"include":        "include: null\nservices:\n  api: {image: app:v1}\n",
		"extends":        "services:\n  api: {image: app:v1, extends: null}\n",
		"network_mode":   "services:\n  api: {image: app:v1, network_mode: null}\n",
		"image":          "services:\n  api: {image: null}\n",
		"build":          "services:\n  api: {build: null}\n",
		"image-build":    "services:\n  api: {image: null, build: .}\n",
		"depends_on":     "services:\n  api: {image: app:v1, depends_on: null}\n",
		"condition":      "services:\n  api: {image: app:v1, depends_on: {db: {condition: null}}}\n  db: {image: db:v1}\n",
		"required":       "services:\n  api: {image: app:v1, depends_on: {db: {required: null}}}\n  db: {image: db:v1}\n",
		"restart":        "services:\n  api: {image: app:v1, depends_on: {db: {restart: null}}}\n  db: {image: db:v1}\n",
		"external":       "services:\n  api: {image: app:v1}\nvolumes:\n  data: {external: null}\n",
		"resource-name":  "services:\n  api: {image: app:v1}\nnetworks:\n  back: {name: null}\n",
		"mount-source":   "services:\n  api: {image: app:v1, volumes: [{type: tmpfs, target: /tmp, source: null}]}\n",
		"port-published": "services:\n  api: {image: app:v1, ports: [{target: 80, published: null}]}\n",
		"port-protocol":  "services:\n  api: {image: app:v1, ports: [{target: 80, protocol: null}]}\n",
	}
	for name, input := range compose {
		t.Run("compose/"+name, func(t *testing.T) {
			if _, err := composeTestParse(t, input); err != nil {
				t.Fatalf("null optional field must be treated as absent: %v", err)
			}
		})
	}
	service := func(port string) string {
		return "apiVersion: v1\nkind: Service\nmetadata: {name: svc}\nspec: {ports: [{port: 80" + port + "}]}\n"
	}
	kubernetes := map[string]string{
		"namespace":             "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: app, namespace: null}\nspec:\n  template:\n    spec: {containers: [{name: c, image: app:v1}]}\n",
		"unsupported-namespace": "apiVersion: v1\nkind: Widget\nmetadata: {name: w, namespace: null}\n",
		"template-metadata":     "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: app}\nspec:\n  template:\n    metadata: null\n    spec: {containers: [{name: c, image: app:v1}]}\n",
		"labels":                "apiVersion: v1\nkind: Pod\nmetadata: {name: app, labels: null}\nspec: {containers: [{name: c, image: app:v1}]}\n",
		"image":                 "apiVersion: v1\nkind: Pod\nmetadata: {name: app}\nspec: {containers: [{name: c, image: null}]}\n",
		"targetPort":            service(", targetPort: null"),
		"protocol":              service(", protocol: null"),
		"nodePort":              service(", nodePort: null"),
		"type":                  "apiVersion: v1\nkind: Service\nmetadata: {name: svc}\nspec: {type: null}\n",
	}
	for name, input := range kubernetes {
		t.Run("kubernetes/"+name, func(t *testing.T) {
			if _, err := kubernetesFixture(input); err != nil {
				t.Fatalf("null optional field must be treated as absent: %v", err)
			}
		})
	}

	t.Run("kubernetes/defaults", func(t *testing.T) {
		graph := requireKubernetes(t, "apiVersion: v1\nkind: Service\nmetadata: {name: svc, namespace: null}\nspec: {type: null, ports: [{port: 80, targetPort: null, protocol: null, nodePort: null}]}\n")
		node := kubernetesNode(t, graph, ID{Kind: "Service", Name: "svc"})
		if len(node.Ports) != 1 || node.Ports[0].Target != "80" || node.Ports[0].Protocol != "TCP" {
			t.Fatalf("null port fields must fall back to defaults: %+v", node.Ports)
		}
	})

	t.Run("mapping/namespace", func(t *testing.T) {
		source, err := LoadManifest(deploymentInput(t, "compose.yaml", "services:\n  api: {image: app:v1}\n"), "auto")
		if err != nil {
			t.Fatal(err)
		}
		boundary := deploymentInput(t, "architecture.yaml", "version: 1\ncomponents:\n  - name: api\n    match: [{language: java, package_prefix: api}]\n")
		mapping := deploymentInput(t, "mapping.yaml", "version: 1\nbindings:\n  - component: api\n    target: {kind: compose-service, namespace: null, name: api}\n")
		if _, err := BindComponents(source, boundary, mapping); err != nil {
			t.Fatalf("null mapping namespace must be treated as absent: %v", err)
		}
	})
}

func TestNullRequiredFieldsAreStillRejected(t *testing.T) {
	for name, input := range map[string]string{
		"compose/services":     "services: null\n",
		"compose/mount-target": "services:\n  api: {image: app:v1, volumes: [{type: tmpfs, target: null}]}\n",
		"compose/port-target":  "services:\n  api: {image: app:v1, ports: [{target: null}]}\n",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := composeTestParse(t, input); !errors.Is(err, ErrInput) {
				t.Fatalf("null required field must be rejected: %v", err)
			}
		})
	}
	for name, input := range map[string]string{
		"kubernetes/metadata":   "apiVersion: v1\nkind: Pod\nmetadata: null\n",
		"kubernetes/name":       "apiVersion: v1\nkind: Pod\nmetadata: {name: null}\nspec: {containers: [{name: c}]}\n",
		"kubernetes/spec":       "apiVersion: v1\nkind: Pod\nmetadata: {name: app}\nspec: null\n",
		"kubernetes/containers": "apiVersion: v1\nkind: Pod\nmetadata: {name: app}\nspec: {containers: null}\n",
		"kubernetes/port":       "apiVersion: v1\nkind: Service\nmetadata: {name: svc}\nspec: {ports: [{port: null}]}\n",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := kubernetesFixture(input); !errors.Is(err, ErrInput) {
				t.Fatalf("null required field must be rejected: %v", err)
			}
		})
	}
}
