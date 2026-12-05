package focus

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/relations"
)

type Direction string

const (
	Incoming Direction = "in"
	Outgoing Direction = "out"
	Both     Direction = "both"
)

func ParseDirection(value string) (Direction, error) {
	direction := Direction(value)
	switch direction {
	case Incoming, Outgoing, Both:
		return direction, nil
	default:
		return "", fmt.Errorf("unsupported direction: %s\nSupported directions: in, out, both", value)
	}
}

// Apply returns the focused type and connected types within maxDepth.
func Apply(analysis relations.Analysis, name string, maxDepth int, direction Direction) (relations.Analysis, error) {
	return ApplyMany(analysis, []string{name}, maxDepth, direction)
}

// ApplyMany focuses the supplied graph around multiple seeds. Seed names may be
// simple, nested display, or fully qualified names. All relation kinds participate,
// independently of the renderer's relation and member visibility settings.
func ApplyMany(analysis relations.Analysis, names []string, maxDepth int, direction Direction) (relations.Analysis, error) {
	if len(names) == 0 {
		return analysis, nil
	}
	types := analysis.Project.Types
	if maxDepth < 0 {
		return relations.Analysis{}, fmt.Errorf("--depth must be zero or greater")
	}
	if _, err := ParseDirection(string(direction)); err != nil {
		return relations.Analysis{}, err
	}

	qualified := make(map[string][]int, len(types))
	simple := make(map[string][]int, len(types))
	display := make(map[string][]int, len(types))
	for i, t := range types {
		qualified[t.QualifiedName()] = append(qualified[t.QualifiedName()], i)
		simple[t.Name] = append(simple[t.Name], i)
		display[t.DisplayName()] = append(display[t.DisplayName()], i)
	}
	var starts []int
	for _, name := range names {
		matches, err := resolveFocus(name, qualified, simple, display, types)
		if err != nil {
			return relations.Analysis{}, err
		}
		starts = append(starts, matches...)
	}

	adjacent := make([]map[int]bool, len(types))
	for i := range adjacent {
		adjacent[i] = map[int]bool{}
	}
	for _, relation := range analysis.Relations {
		// Relations name types by qualified name, so every declaration sharing
		// that name (e.g. a deleted and an added copy in a diff) that the
		// referring file sees is an endpoint.
		for _, from := range qualified[relation.From] {
			denoted := relations.Denoted(types[from].Source, qualified[relation.To], func(to int) (string, bool) {
				return types[to].Source, types[to].FileLocal
			})
			for _, to := range denoted {
				if direction == Outgoing || direction == Both {
					adjacent[from][to] = true
				}
				if direction == Incoming || direction == Both {
					adjacent[to][from] = true
				}
			}
		}
	}

	distance := map[int]int{}
	queue := make([]int, 0, len(starts))
	for _, start := range starts {
		if _, exists := distance[start]; exists {
			continue
		}
		distance[start] = 0
		queue = append(queue, start)
	}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		if distance[current] == maxDepth {
			continue
		}
		var neighbors []int
		for next := range adjacent[current] {
			neighbors = append(neighbors, next)
		}
		sort.Ints(neighbors)
		for _, next := range neighbors {
			if _, seen := distance[next]; seen {
				continue
			}
			distance[next] = distance[current] + 1
			queue = append(queue, next)
		}
	}

	result := make([]model.Type, 0, len(distance))
	for i, t := range types {
		if _, keep := distance[i]; keep {
			result = append(result, t)
		}
	}
	return analysis.Select(result), nil
}

func resolveFocus(
	name string,
	qualified, simple, display map[string][]int,
	types []model.Type,
) ([]int, error) {
	if matches, ok := qualified[name]; ok {
		return matches, nil
	}
	matches := display[name]
	if len(matches) == 0 {
		matches = simple[name]
	}
	if len(matches) == 0 {
		return nil, fmt.Errorf("focus type not found: %s", name)
	}
	var names []string
	for _, i := range matches {
		names = append(names, types[i].QualifiedName())
	}
	sort.Strings(names)
	names = slices.Compact(names)
	if len(names) == 1 {
		// Declarations sharing one qualified name are the same logical type.
		return matches, nil
	}
	return nil, fmt.Errorf("focus type %q is ambiguous; use one of: %s", name, strings.Join(names, ", "))
}
