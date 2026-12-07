package deployment

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Mino829/umlgen/internal/scanner"
)

// decode never returns a YAML parser message: those can quote secret values.
func decode(path, format string) ([]*yaml.Node, Origin, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, Origin{}, fmt.Errorf("%w: invalid input path", ErrInput)
	}
	content, documents, err := scanner.ReadManifest(absolute)
	if errors.Is(err, scanner.ErrYAMLStructure) {
		return nil, Origin{}, fmt.Errorf("%w: %q: %w", ErrInput, absolute, err)
	}
	if err != nil {
		return nil, Origin{}, fmt.Errorf("read deployment input %q: %w", absolute, err)
	}
	hash := sha256.Sum256(content)
	source := Origin{File: absolute, Hash: hex.EncodeToString(hash[:]), Format: format}
	// Excess documents, empty ones included, are rejected before any is decoded.
	if documents > maxYAMLDocuments {
		return nil, source, fmt.Errorf("%w: more than %d YAML documents", ErrInput, maxYAMLDocuments)
	}
	decoder := yaml.NewDecoder(bytes.NewReader(content))
	var docs []*yaml.Node
	budget := yamlBudget{nodes: maxYAMLNodes}
	for {
		var doc yaml.Node
		err := decoder.Decode(&doc)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, source, fmt.Errorf("%w: malformed YAML; input values suppressed", ErrInput)
		}
		if len(doc.Content) == 0 || doc.Content[0].Tag == "!!null" {
			docs = append(docs, nil)
			continue
		}
		if err = budget.validate(&doc, 0); err != nil {
			return nil, source, err
		}
		docs = append(docs, doc.Content[0])
	}
	if len(docs) == 0 {
		return nil, source, fmt.Errorf("%w: empty manifest", ErrInput)
	}
	return docs, source, nil
}

// One input file's YAML is bounded in documents, nodes (across all its
// documents) and nesting depth, beyond the byte limit of its read.
// scanner.ReadManifest already rejects input that could exceed the node or
// depth budget before it is decoded, and counts the documents to decode.
const (
	maxYAMLDocuments = 10_000
	maxYAMLNodes     = scanner.MaxManifestNodes
	maxYAMLDepth     = scanner.MaxManifestDepth
)

type yamlBudget struct{ nodes int }

// validateYAML rejects constructs whose meaning the parsers would silently
// change (aliases, merges, custom tags, duplicate keys) anywhere in a document.
// String keys are enforced by mapping only for mappings the parsers read, so
// payloads that are never interpreted may use other scalar key types.
func validateYAML(n *yaml.Node) error {
	budget := yamlBudget{nodes: maxYAMLNodes}
	return budget.validate(n, 0)
}

func (b *yamlBudget) validate(n *yaml.Node, depth int) error {
	if b.nodes--; b.nodes < 0 {
		return invalid(n, fmt.Sprintf("YAML has more than %d nodes", maxYAMLNodes))
	}
	if depth > maxYAMLDepth {
		return invalid(n, fmt.Sprintf("YAML nesting exceeds %d levels", maxYAMLDepth))
	}
	if n.Kind == yaml.AliasNode {
		return invalid(n, "YAML aliases are unsupported")
	}
	switch n.Tag {
	case "", "!!map", "!!seq", "!!str", "!!int", "!!bool", "!!null", "!!float", "!!timestamp":
	case "!!merge":
		return invalid(n, "YAML merge keys are unsupported")
	default:
		return invalid(n, "custom YAML tags are unsupported")
	}
	// The children's budget is checked before the duplicate-key set is sized.
	if len(n.Content) > b.nodes {
		return invalid(n, fmt.Sprintf("YAML has more than %d nodes", maxYAMLNodes))
	}
	if n.Kind == yaml.MappingNode {
		type scalarKey struct{ tag, value string }
		seen := make(map[scalarKey]bool, len(n.Content)/2)
		for i := 0; i < len(n.Content); i += 2 {
			key := n.Content[i]
			if key.Kind != yaml.ScalarNode {
				continue
			}
			if key.Tag == "!!merge" {
				return invalid(key, "YAML merge keys are unsupported")
			}
			id := scalarKey{key.Tag, key.Value}
			if seen[id] {
				return invalid(key, "duplicate YAML key")
			}
			seen[id] = true
		}
	}
	for _, child := range n.Content {
		if err := b.validate(child, depth+1); err != nil {
			return err
		}
	}
	return nil
}

func invalid(n *yaml.Node, reason string) error {
	line := 0
	if n != nil {
		line = n.Line
	}
	return fmt.Errorf("%w: %s at line %d (input values suppressed)", ErrInput, reason, line)
}

// mapping reads a mapping the parsers interpret; only those need string keys.
func mapping(n *yaml.Node) (map[string]*yaml.Node, error) {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil, invalid(n, "expected mapping")
	}
	m := make(map[string]*yaml.Node, len(n.Content)/2)
	for i := 0; i < len(n.Content); i += 2 {
		key := n.Content[i]
		if key.Kind != yaml.ScalarNode || key.Tag != "!!str" {
			return nil, invalid(key, "non-string YAML key")
		}
		m[key.Value] = n.Content[i+1]
	}
	return m, nil
}

// absent reports an optional field that is omitted or explicitly null.
func absent(n *yaml.Node) bool {
	return n == nil || n.Tag == "!!null"
}
func text(n *yaml.Node) (string, error) {
	if n == nil || n.Kind != yaml.ScalarNode || n.Tag != "!!str" {
		return "", invalid(n, "expected string")
	}
	return n.Value, nil
}
func integer(n *yaml.Node) (int, error) {
	if n == nil || n.Kind != yaml.ScalarNode || n.Tag != "!!int" {
		return 0, invalid(n, "expected nonnegative integer")
	}
	v, err := strconv.Atoi(n.Value)
	if err != nil || v < 0 {
		return 0, invalid(n, "expected nonnegative integer")
	}
	return v, nil
}
func at(source Origin, n *yaml.Node) Origin {
	if n != nil {
		source.Line = n.Line
	}
	return source
}
func stringMap(n *yaml.Node) (map[string]string, error) {
	m, err := mapping(n)
	if err != nil {
		return nil, err
	}
	result := make(map[string]string, len(m))
	for key, value := range m {
		s, err := text(value)
		if err != nil {
			return nil, err
		}
		result[key] = s
	}
	return result, nil
}
func keys(m map[string]*yaml.Node) []string {
	result := make([]string, 0, len(m))
	for key := range m {
		result = append(result, key)
	}
	sort.Strings(result)
	return result
}
func diagnostic(g *Graph, code, message string, source Origin, incomplete bool) {
	g.Diagnostics = append(g.Diagnostics, Diagnostic{Code: code, Message: message, Origin: source})
	g.Incomplete = g.Incomplete || incomplete
}

// addImage persists only supported literal image references, never a raw invalid
// URL, substitution expression or credential-like value. Unknown images remain
// scoped to their owner and container instead of binding equal variable names.
func addImage(g *Graph, seen map[ID]bool, image string, owner ID, source Origin, container string) {
	unknown := image == "" || strings.ContainsAny(image, "${} \t\r\n") || strings.Contains(image, "://")
	if i := strings.IndexByte(image, '@'); i >= 0 {
		digest := image[i+1:]
		if len(digest) != len("sha256:")+64 || !strings.HasPrefix(digest, "sha256:") {
			unknown = true
		} else {
			for _, c := range digest[len("sha256:"):] {
				if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
					unknown = true
					break
				}
			}
		}
	}
	id := ID{Kind: "image", Name: image}
	name := image
	if unknown {
		identity := container
		if identity == "" {
			identity = "service-image"
		}
		id = ID{Kind: "unknown-artifact", Namespace: owner.Kind + "/" + owner.Namespace + "/" + owner.Name, Name: identity}
		name = "unknown image (not expanded/built)"
		diagnostic(g, "unknown-image", "Image is absent or not a supported literal reference; no expansion/build was performed", source, true)
	}
	if !seen[id] {
		seen[id] = true
		g.Nodes = append(g.Nodes, Node{ID: id, Name: name, Origin: source})
	}
	g.Edges = append(g.Edges, Edge{From: owner, To: id, Kind: "uses-image", Detail: container, Origin: source})
}
