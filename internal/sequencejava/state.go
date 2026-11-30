package sequencejava

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"

	"github.com/Mino829/umlgen/internal/activity"
	"github.com/Mino829/umlgen/internal/sequence"
	"github.com/Mino829/umlgen/internal/state"
)

type stateRequest struct {
	selector string
	field    string
	maxNodes int
	analysis state.Analysis
}

// AnalyzeState extracts compiler-bound direct field assignment candidates, never
// inferred transitions or initial states. Selection and CFG construction share
// one attributed snapshot AST; no target code or annotation processor executes.
func AnalyzeState(ctx context.Context, sources []sequence.Source, typeSelector string, field string, maxNodes int, opts Options) (state.Analysis, error) {
	request := &stateRequest{selector: typeSelector, field: field, maxNodes: maxNodes}
	request.analysis = state.Analysis{Language: "java", Backend: "jdk-javac"}
	if maxNodes < 1 {
		return request.analysis, errors.New("state max-nodes must be positive")
	}
	program, err := analyze(ctx, sources, opts, nil, request)
	request.analysis.Language, request.analysis.Backend = program.Language, program.Backend
	request.analysis.Files = program.Files
	if request.analysis.Diagnostics == nil {
		request.analysis.Diagnostics = program.Diagnostics
	}
	if err != nil {
		return request.analysis, err
	}
	for _, graph := range request.analysis.Functions {
		if err := graph.Validate(maxNodes); err != nil {
			return request.analysis, err
		}
	}
	return request.analysis, nil
}

func runState(cmd *exec.Cmd, input *bytes.Buffer, program sequence.Program, request *stateRequest, ctx context.Context) (sequence.Program, error) {
	var metadata struct {
		sequence.Program
		Targets []state.Target `json:"targets"`
	}
	var selectionErr error
	var response struct {
		state.Analysis
		Limit          bool   `json:"limit"`
		SelectionError string `json:"selection_error"`
		Ambiguous      bool   `json:"ambiguous"`
	}
	err := runProtocol(ctx, cmd, input, "state", &metadata, func() []string {
		program = metadata.Program
		selected, err := state.SelectTarget(metadata.Targets, request.selector)
		if err != nil {
			selectionErr = err
			return []string{"", request.field}
		}
		request.analysis.Target = selected
		return []string{selected.ID, request.field}
	}, &response)
	if err != nil {
		return program, err
	}
	if selectionErr != nil {
		return program, selectionErr
	}
	if response.Target.ID != "" {
		request.analysis.Target = response.Target
	}
	request.analysis.Diagnostics = response.Diagnostics
	if response.SelectionError != "" {
		if response.Ambiguous {
			return program, fmt.Errorf("%w: %w: %s", state.ErrSelection, state.ErrAmbiguous, response.SelectionError)
		}
		return program, fmt.Errorf("%w: %s", state.ErrSelection, response.SelectionError)
	}
	request.analysis.Values, request.analysis.Updates = response.Values, response.Updates
	request.analysis.Functions = response.Functions
	if response.Limit {
		return program, fmt.Errorf("%w: cap %d; increase --max-nodes", activity.ErrLimit, request.maxNodes)
	}
	return program, nil
}
