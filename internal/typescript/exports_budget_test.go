package typescript

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func checkTargetBudget(t *testing.T, got []string) {
	t.Helper()
	total := 0
	for _, candidate := range got {
		if len(candidate) > maxTargetBytes+len(string(filepath.Separator)) {
			t.Fatalf("candidate of %d bytes", len(candidate))
		}
		total += len(candidate)
	}
	if len(got) == 0 || len(got) > maxTargetCandidates || total > maxTargetCandidateBytes+len(got) {
		t.Fatalf("%d candidates of %d bytes", len(got), total)
	}
}

func TestExportPatternExpansionIsBounded(t *testing.T) {
	conditions := map[string]bool{"types": true, "default": true}
	// An ordinary wildcard still resolves.
	if got := exportTargets(json.RawMessage(`{"./*": "./src/*.ts"}`), "model/user", conditions); len(got) != 1 || got[0] != "./src/model/user.ts" {
		t.Fatalf("ordinary wildcard = %q", got)
	}
	// Many stars times a long capture would build a string far larger than
	// any path; it is refused before it is built.
	stars := `"./` + strings.Repeat("*", 100_000) + `"`
	captured := strings.Repeat("a", 10_000)
	if got := exportTargets(json.RawMessage(`{"./*": `+stars+`}`), captured, conditions); len(got) != 0 {
		t.Fatalf("oversized target was expanded to %d candidates", len(got))
	}
	// Every candidate fits on its own, but together they exceed the budget.
	target := `"./` + strings.Repeat("*", 30) + `"`
	many := `{"./*": [` + strings.Repeat(target+",", 999) + target + `]}`
	got := exportTargets(json.RawMessage(many), strings.Repeat("b", 100), conditions)
	if len(got) == 1000 {
		t.Fatal("every candidate was expanded")
	}
	checkTargetBudget(t, got)
}

func TestExportNestingIsBounded(t *testing.T) {
	conditions := map[string]bool{"default": true}
	nested := func(depth int) json.RawMessage {
		return json.RawMessage(strings.Repeat(`{"default": [`, depth) + `"./index.ts"` + strings.Repeat(`]}`, depth))
	}
	if got := exportTargets(nested(maxExportDepth/2-1), "", conditions); len(got) != 1 || got[0] != "./index.ts" {
		t.Fatalf("shallow conditions = %q", got)
	}
	if got := exportTargets(nested(1000), "", conditions); len(got) != 0 {
		t.Fatalf("target below the depth limit was followed: %q", got)
	}
}

func TestPathsExpansionIsBounded(t *testing.T) {
	base := t.TempDir()
	c := config{baseURL: base, paths: mappings(map[string][]string{"@app/*": {"src/*"}})}
	if got, ok := c.match("@app/user"); !ok || len(got) != 1 || got[0] != filepath.Join(base, "src", "user") {
		t.Fatalf("ordinary path = %q, %v", got, ok)
	}
	targets := make([]string, 100_000)
	for i := range targets {
		targets[i] = "*"
	}
	c = config{baseURL: "/", paths: mappings(map[string][]string{"@app/*": targets})}
	got, _ := c.match("@app/" + strings.Repeat("c", 1000))
	checkTargetBudget(t, got)
	if got, ok := c.match("@app/" + strings.Repeat("c", maxTargetBytes+1)); ok || len(got) != 0 {
		t.Fatalf("oversized capture was expanded to %d candidates", len(got))
	}
}
