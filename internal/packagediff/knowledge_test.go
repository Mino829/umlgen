package packagediff

import (
	"testing"

	"github.com/Mino829/umlgen/internal/packagegraph"
)

func TestUncertaintyIsScopedToThePossibleDestination(t *testing.T) {
	other := packagegraph.PackageID{Language: "java", Context: "/repo", Name: "other"}
	for _, tc := range []struct {
		name       string
		diagnostic packagegraph.Diagnostic
		want       Kind
	}{
		{"unbounded remains uncertain", packagegraph.Diagnostic{Status: packagegraph.Unresolved}, Uncertain},
		{"unrelated import", packagegraph.Diagnostic{Status: packagegraph.Unresolved, ImportPaths: []string{"java.time.Instant"}}, Removed},
		{"same package import", packagegraph.Diagnostic{Status: packagegraph.Unresolved, ImportPaths: []string{"dep.Missing"}}, Uncertain},
		{"not a package prefix", packagegraph.Diagnostic{Status: packagegraph.Unresolved, ImportPaths: []string{"dependent.Missing"}}, Removed},
		{"ambiguous in another package", packagegraph.Diagnostic{Status: packagegraph.Ambiguous, Candidates: []packagegraph.Target{{Package: other}}}, Removed},
		{"ambiguous includes destination", packagegraph.Diagnostic{Status: packagegraph.Ambiguous, Candidates: []packagegraph.Target{{Package: other}, {Package: depID}}}, Uncertain},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := testSnapshot(testDependency(testImport("/repo/App.java", "dep.Target", 2)))
			after := testSnapshot(nil)
			tc.diagnostic.From = appID
			after.View.Graph.Diagnostics = []packagegraph.Diagnostic{tc.diagnostic}
			onlyDependency(t, Compare(before, after), tc.want)
		})
	}
}
