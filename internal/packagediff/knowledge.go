package packagediff

import (
	"strings"

	"github.com/Mino829/umlgen/internal/packagegraph"
)

// A successfully parsed file can still contain references that did not resolve.
// Their source package cannot prove absence of a formerly known dependency.
// Keep this uncertainty local instead of invalidating unrelated packages.
type snapshotKnowledge struct {
	complete   bool
	unresolved map[packagegraph.PackageID][]packagegraph.Diagnostic
}

func knowledgeOf(snapshot Snapshot) snapshotKnowledge {
	knowledge := snapshotKnowledge{complete: snapshot.Complete}
	for _, diagnostic := range snapshot.View.Graph.Diagnostics {
		if diagnostic.Code == "unsupported-module-declaration" {
			knowledge.complete = false
		}
		if diagnostic.Status != packagegraph.Unresolved && diagnostic.Status != packagegraph.Ambiguous {
			continue
		}
		if knowledge.unresolved == nil {
			knowledge.unresolved = make(map[packagegraph.PackageID][]packagegraph.Diagnostic)
		}
		knowledge.unresolved[diagnostic.From] = append(knowledge.unresolved[diagnostic.From], diagnostic)
	}
	return knowledge
}

func (k snapshotKnowledge) absenceKnown(from, to packagegraph.PackageID) bool {
	if !k.complete {
		return false
	}
	for _, d := range k.unresolved[from] {
		if d.Status == packagegraph.Ambiguous && len(d.Candidates) > 0 {
			for _, candidate := range d.Candidates {
				if candidate.Package == to {
					return false
				}
			}
			continue
		}
		if d.ImportPaths == nil {
			return false
		}
		for _, path := range d.ImportPaths {
			if to.Language == from.Language && (path == to.Name ||
				(to.Language == "java" && strings.HasPrefix(path, to.Name+"."))) {
				return false
			}
		}
	}
	return true
}

func (k snapshotKnowledge) cycleKnown(cycle *packagegraph.Cycle) bool {
	if !k.complete {
		return false
	}
	for _, id := range cycle.Packages {
		if len(k.unresolved[id]) != 0 {
			return false
		}
	}
	return true
}
