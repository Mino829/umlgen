package deployment

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func selectorManifest(services, pods int, podRole string) string {
	var b strings.Builder
	for i := range services {
		fmt.Fprintf(&b, "---\napiVersion: v1\nkind: Service\nmetadata: {name: s%d}\nspec: {selector: {role: api}}\n", i)
	}
	for i := range pods {
		fmt.Fprintf(&b, "---\napiVersion: v1\nkind: Pod\nmetadata: {name: p%d, labels: {role: %s}}\nspec: {containers: [{name: app, image: app:1}]}\n", i, podRole)
	}
	return b.String()
}

// Many Services selecting many workloads derive their product in edges, and
// compare that many label sets even without a match; both are bounded.
func TestKubernetesSelectorsAreBounded(t *testing.T) {
	candidates := 0
	for _, edge := range requireKubernetes(t, selectorManifest(3, 3, "api")).Edges {
		if edge.Kind == "selector-candidate" {
			candidates++
		}
	}
	if candidates != 9 {
		t.Fatalf("selector candidates = %d, want 9", candidates)
	}
	for name, tt := range map[string]struct {
		services, pods int
		role, want     string
	}{
		"matching":   {400, 400, "api", "edges"},
		"unmatching": {3200, 3200, "other", "comparisons"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := kubernetesFixture(selectorManifest(tt.services, tt.pods, tt.role))
			if !errors.Is(err, ErrInput) || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
		})
	}
}
