package sequencejava

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"

	"github.com/Mino829/umlgen/internal/activity"
	"github.com/Mino829/umlgen/internal/sequence"
)

type activityRequest struct {
	selector string
	maxNodes int
	graph    activity.Graph
}

// AnalyzeActivity builds one source-backed, intraprocedural graph. The trusted
// compiler retains its AST while Go selects declaration metadata with Select;
// no sequence events, second compilation, target classes or processors are run.
// Calls are atomic actions; implicit exceptions and callee bodies are not expanded.
func AnalyzeActivity(ctx context.Context, sources []sequence.Source, selector string, maxNodes int, opts Options) (activity.Graph, error) {
	request := &activityRequest{selector: selector, maxNodes: maxNodes}
	if maxNodes < 1 {
		return activity.Graph{Language: "java", Backend: "jdk-javac"}, errors.New("activity max-nodes must be positive")
	}
	program, err := analyze(ctx, sources, opts, request, nil)
	request.graph.Language, request.graph.Backend = program.Language, program.Backend
	request.graph.Files = program.Files
	if request.graph.Diagnostics == nil {
		request.graph.Diagnostics = program.Diagnostics
	}
	if err != nil {
		return request.graph, err
	}
	if err = request.graph.Validate(maxNodes); err != nil {
		return request.graph, err
	}
	return request.graph, nil
}

// The activity protocol adds a metadata/selection handshake to the same framed
// snapshot transport so sequence.Select owns all selector precedence and
// ambiguity semantics against the compiler's retained AST.
func runActivity(cmd *exec.Cmd, input *bytes.Buffer, program sequence.Program, request *activityRequest, ctx context.Context) (sequence.Program, error) {
	var selectionErr error
	var response struct {
		activity.Graph
		Limit bool `json:"limit"`
	}
	err := runProtocol(ctx, cmd, input, "activity", &program, func() []string {
		selected, err := sequence.Select(program, request.selector)
		if err != nil {
			selectionErr = err
			return []string{""}
		}
		selected.Body = nil
		request.graph.Function = selected
		return []string{selected.ID}
	}, &response)
	if err != nil {
		return program, err
	}
	if selectionErr != nil {
		return program, fmt.Errorf("%w: %w", activity.ErrSelection, selectionErr)
	}
	request.graph.Diagnostics = response.Diagnostics
	if response.Limit {
		return program, fmt.Errorf("%w: cap %d; increase --max-nodes", activity.ErrLimit, request.maxNodes)
	}
	request.graph.Nodes, request.graph.Edges = response.Nodes, response.Edges
	request.graph.Entry, request.graph.Exit = response.Entry, response.Exit
	return program, nil
}
