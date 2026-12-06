package sequence

import "testing"

func countSteps(steps []Step, region int) (count, deepest int) {
	deepest = region
	for _, step := range steps {
		count++
		for _, nested := range [][]Step{step.Children, step.Else} {
			n, d := countSteps(nested, region+1)
			count, deepest = count+n, max(deepest, d)
		}
		for _, branch := range step.Branches {
			n, d := countSteps(branch.Steps, region+1)
			count, deepest = count+n, max(deepest, d)
		}
	}
	return count, deepest
}

func projectBody(t *testing.T, body []Event) View {
	t.Helper()
	entry := Callable{ID: "entry", Selector: "Entry", Body: body}
	view, err := Project(Program{Callables: []Callable{entry}}, entry, DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	return view
}

func TestProjectBoundsNestedRegionsWithoutCalls(t *testing.T) {
	event := Event{Kind: Note, Label: "leaf"}
	for i := range 500 {
		kinds := []Kind{Opt, Loop, Alt, Unsupported}
		event = Event{Kind: kinds[i%len(kinds)], Label: "region", Children: []Event{event}}
	}
	view := projectBody(t, []Event{event})
	if _, deepest := countSteps(view.Steps, 0); deepest > maxRegionDepth+1 {
		t.Fatalf("projected nesting %d exceeds %d", deepest, maxRegionDepth+1)
	}
	if view.Omissions == 0 {
		t.Fatal("omitted regions are not shown")
	}
}

func TestProjectBoundsRegionCountWithoutCalls(t *testing.T) {
	body := make([]Event, maxProjectedSteps)
	for i := range body {
		body[i] = Event{Kind: Opt, Label: "region", Children: []Event{{Kind: Note, Label: "leaf"}}}
	}
	view := projectBody(t, body)
	if count, _ := countSteps(view.Steps, 0); count > maxProjectedSteps+1 {
		t.Fatalf("%d projected steps exceed %d", count, maxProjectedSteps+1)
	}
	if view.Omissions == 0 || view.Messages != 0 {
		t.Fatalf("omissions=%d messages=%d", view.Omissions, view.Messages)
	}
}

func TestShownCandidatesBoundsDisplay(t *testing.T) {
	candidates := make([]string, MaxShownCandidates+5)
	shown, omitted := ShownCandidates(candidates)
	if len(shown) != MaxShownCandidates || omitted != 5 {
		t.Fatalf("shown=%d omitted=%d", len(shown), omitted)
	}
	if shown, omitted := ShownCandidates(candidates[:3]); len(shown) != 3 || omitted != 0 {
		t.Fatalf("shown=%d omitted=%d", len(shown), omitted)
	}
}

func countBranches(steps []Step) int {
	count := 0
	for _, step := range steps {
		count += len(step.Branches) + countBranches(step.Children) + countBranches(step.Else)
		for _, branch := range step.Branches {
			count += countBranches(branch.Steps)
		}
	}
	return count
}

func TestProjectBoundsBranches(t *testing.T) {
	for name, branch := range map[string]Branch{
		"empty":         {Label: "case"},
		"spends budget": {Label: "case", Events: []Event{{Kind: Note, Label: "leaf"}}},
	} {
		t.Run(name, func(t *testing.T) {
			for _, kind := range []Kind{Alt, Unsupported} {
				event := Event{Kind: kind, Label: "switch"}
				for range 3 * maxProjectedSteps {
					event.Branches = append(event.Branches, branch)
				}
				view := projectBody(t, []Event{event})
				if branches := countBranches(view.Steps); branches > maxProjectedSteps+1 {
					t.Fatalf("%s: %d projected branches exceed %d", kind, branches, maxProjectedSteps+1)
				}
				if view.Omissions == 0 {
					t.Fatalf("%s: omitted branches are not shown", kind)
				}
			}
		})
	}
}
