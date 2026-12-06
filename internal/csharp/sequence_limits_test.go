package csharp

import (
	"strings"
	"testing"

	"github.com/Mino829/umlgen/internal/sequence"
)

func TestAnalyzeSequenceBoundsNamespaceNesting(t *testing.T) {
	for name, source := range map[string]string{
		"dotted":        "namespace " + strings.Repeat("N.", 20_000) + "N { class C { void M() {} } }",
		"file scoped":   "namespace " + strings.Repeat("N.", 20_000) + "N;\nclass C { void M() {} }",
		"long segment":  "namespace " + strings.Repeat("N", 5000) + " { class C { void M() {} } }",
		"nested":        strings.Repeat("namespace N { ", maxNamespaceDepth+1) + "class C { void M() {} }" + strings.Repeat(" }", maxNamespaceDepth+1),
		"nested dotted": strings.Repeat("namespace A.B { ", maxNamespaceDepth/2) + "namespace X { class C { void M() {} } }" + strings.Repeat(" }", maxNamespaceDepth/2),
	} {
		t.Run(name, func(t *testing.T) {
			p := analyzeSequenceTest(t, source, "class Kept { void Run() {} }")
			found := false
			for _, d := range p.Diagnostics {
				found = found || d.Code == "namespace-limit" && d.Error
			}
			if !found {
				t.Fatalf("no namespace-limit diagnostic: %+v", p.Diagnostics)
			}
			if _, err := sequence.Select(p, "M"); err == nil {
				t.Fatal("a declaration beyond the limit was analyzed")
			}
			selectSequenceTest(t, p, "Kept.Run")
		})
	}
	// A namespace within the limits keeps every implicit level.
	p := analyzeSequenceTest(t, "namespace A.B.C { class D { void M() {} } }")
	if c := selectSequenceTest(t, p, "A.B.C.D.M"); c.Qualified == "" {
		t.Fatalf("callable = %+v", c)
	}
}
