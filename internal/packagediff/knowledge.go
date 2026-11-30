package packagediff

import "github.com/Mino829/umlgen/internal/packagegraph"

// A successfully parsed file can still contain references that did not resolve.
// Such a reference cannot prove absence of a dependency it may denote. Keep this
// uncertainty to the targets its binding can reach instead of invalidating
// unrelated packages or edges to packages outside the analyzed sources.
type snapshotKnowledge struct {
	complete   bool
	unresolved map[packagegraph.PackageID]*reach
}

// reach records the packages that unresolved references of one source package
// may denote; any means the binding could not be bounded.
type reach struct {
	any     bool
	targets map[packagegraph.PackageID]bool
}

func knowledgeOf(snapshot Snapshot) snapshotKnowledge {
	knowledge := snapshotKnowledge{complete: snapshot.Complete}
	for _, diagnostic := range snapshot.View.Graph.Diagnostics {
		if diagnostic.Code == "unsupported-module-declaration" {
			// A module declares no package, type or package dependency, and its
			// directives only restrict which declarations a reference may denote.
			continue
		}
		if diagnostic.Status != packagegraph.Unresolved && diagnostic.Status != packagegraph.Ambiguous {
			continue
		}
		if diagnostic.Exhaustive && len(diagnostic.Candidates) == 0 {
			// Bound only outside the analyzed sources, such as a JDK import.
			continue
		}
		if knowledge.unresolved == nil {
			knowledge.unresolved = make(map[packagegraph.PackageID]*reach)
		}
		from := knowledge.unresolved[diagnostic.From]
		if from == nil {
			from = &reach{}
			knowledge.unresolved[diagnostic.From] = from
		}
		if !diagnostic.Exhaustive {
			from.any = true
			continue
		}
		if from.targets == nil {
			from.targets = make(map[packagegraph.PackageID]bool, len(diagnostic.Candidates))
		}
		for _, candidate := range diagnostic.Candidates {
			from.targets[candidate.Package] = true
		}
	}
	return knowledge
}

func (k snapshotKnowledge) absenceKnown(from, to packagegraph.PackageID) bool {
	if !k.complete {
		return false
	}
	r := k.unresolved[from]
	return r == nil || !r.any && !r.targets[to]
}

// A cycle's membership depends on every edge leaving its packages, so any
// reference that may denote an analyzed package leaves the cycle uncertain.
func (k snapshotKnowledge) cycleKnown(cycle *packagegraph.Cycle) bool {
	if !k.complete {
		return false
	}
	for _, id := range cycle.Packages {
		if k.unresolved[id] != nil {
			return false
		}
	}
	return true
}
