package plantuml

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Mino829/umlgen/internal/sequence"
)

func TestGenerateSequenceBoundsCandidateList(t *testing.T) {
	view := sequenceDiagramFixture()
	dynamic := diagramStep(sequence.Call, "invoke virtual")
	dynamic.Event.Dispatch = "virtual"
	for i := range 1000 {
		dynamic.Event.Candidates = append(dynamic.Event.Candidates, fmt.Sprintf("p.Impl%04d.run()", i))
	}
	view.Steps = []sequence.Step{dynamic}
	text, err := GenerateSequence(view, SequenceOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// Names are escaped in the diagram, so only the plain part is counted.
	if shown := strings.Count(text, "Impl0"); shown != sequence.MaxShownCandidates {
		t.Fatalf("%d candidates shown, want %d", shown, sequence.MaxShownCandidates)
	}
	if want := fmt.Sprintf("%d more possible targets omitted", 1000-sequence.MaxShownCandidates); !strings.Contains(text, want) {
		t.Fatalf("omission not shown:\n%s", text)
	}
}
