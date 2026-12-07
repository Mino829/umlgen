package scanner

import (
	"bytes"
	"errors"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"

	"gopkg.in/yaml.v3"
)

// decodedShape counts the nodes yaml.v3 builds for input, document nodes
// included, the depth of the deepest one, the root being at depth 1, and the
// documents. A document the decoder rejects is left out.
func decodedShape(input string) (nodes, depth, documents int) {
	var walk func(n *yaml.Node, level int)
	walk = func(n *yaml.Node, level int) {
		nodes++
		depth = max(depth, level)
		for _, child := range n.Content {
			walk(child, level+1)
		}
	}
	decoder := yaml.NewDecoder(strings.NewReader(input))
	for {
		var doc yaml.Node
		if decoder.Decode(&doc) != nil {
			return nodes, depth, documents
		}
		documents++
		walk(&doc, 0)
	}
}

var yamlShapeCorpus = []string{
	"", "a", "- - - a", "a:\n  b:\n  c: [d, {e}]\n", "{a, b, c}", "[a: b, ? , : c]", "{? , : }",
	"? a\n? b\n: c\n", "-\n-\n-\n", "[[[]]]", "{\"a\":1,'b':[]}", "--- a\n--- b\n...\nc: d\n",
	"- ? a\n  : b\n", "a: |\n  x: y\n  - z\n", "[-1, -, ?x, a:b]", "a:\u0085b:\u2028c: d",
	"&a: b", "[&a: b]", "[a:b]", "[a:#b, c]", "[a:,b]", "{a:b}", "[http://x]", "[a:]", "\ufeffa: 1",
	"a: 1\n\ufeffb: 2", "[?a]", "[? a]", "a: b #c, d", "a: b#c", "[!a, b]", "[-]", "[a,\tb]", "- a\n -b",
	"a: 'x''y'\n", "[a #c\n, b]", "[a#c, b]", "a: >\n  x\n\n  y\nb: c", "- |2\n   x\n- y", "--- |\n x\n--- y",
	"a: !!str\nb: c", "[a\u0085, b]", "a:\r\n- b\r- c", "? - a\n: b", "[[a]: b]", "- [a]: b\n  c: d",
	"a: \"x\\\"y\n  z\"", "[ a ]: b", "a : b", "a ? b", "? a : b", "a: |-\n x\n#c\n", "{? a, ? b: c}",
	"[? a, b: c, d]", "a:#c\n", "a: [b]#c", "- &x\n- *x", "&x [a]", "!x [a]", "a: !<tag:x,[y]> b",
	"[a\n- b]", "a:\n- b\n- c: d\n  e: [f, {g: [h]}]\nk: v\n", "a:\n  b:\n  - c\n  - - d\n    - e\nf: g\n",
	"- [[a, b], {c: [d]}]: e\n", "{[a]: [b], {c: d}: e}", "[{a: b}: c]", "a: |+\n\n  x\n\n\nb: c\n",
	"a: >2-\n    x\n  y\nb: c\n", "\"a\": 'b'\n'c': \"d\"\n", "!!map {a: !!seq [b]}", "a: &x [b, c]\nd: *x\n",
	"%TAG ! tag:x,2000:\n--- !y a\n", "a:\n  # c, d, [e]\n  f: g\n", "key: \"a, b: [c]\"\nother: 'd, e: {f}'\n",
	"- - - - [a, [b, [c]]]\n", "? [a, [b]]\n: [c, [d, [e]]]\n", "[[[a]]]: b", "a: !t,x [b]",
}

func measureYAML(content []byte) (nodes, depth, documents int) {
	return measureText(yamlText(content))
}

// The measure decides before decoding, so it must never undercount the
// decoder, on crafted documents or on arbitrary token sequences.
func TestMeasureYAMLCoversDecodedShape(t *testing.T) {
	check := func(input string) {
		t.Helper()
		if bytes.HasPrefix(yamlText([]byte(input)), byteOrderMark) {
			// Unmeasurable for the decoder's quirk, so always rejected.
			if _, err := checkYAMLStructure([]byte(input)); !errors.Is(err, ErrYAMLStructure) {
				t.Errorf("%q: repeated byte order mark accepted: %v", input, err)
			}
			return
		}
		nodes, depth, documents := decodedShape(input)
		if gotNodes, gotDepth, gotDocuments := measureYAML([]byte(input)); gotNodes < nodes || gotDepth < depth || gotDocuments < documents {
			t.Errorf("%q: measured %d nodes, depth %d, %d documents; decoded %d nodes, depth %d, %d documents", input, gotNodes, gotDepth, gotDocuments, nodes, depth, documents)
		}
	}
	for _, input := range yamlShapeCorpus {
		check(input)
	}
	pieces := []string{
		" ", "  ", "\n", "\n  ", "\n    ", "-", "- ", "?", "? ", ":", ": ", ",", "[", "]", "{", "}", "#", " #c",
		"a", "b1", "'", "\"", "\\", "|", ">", "|2", "|-", "!", "!!str ", "!t", "&x ", "*x", "\t", "---", "...",
		"--- ", "%", "\r\n", "\u0085", "\u2028", "\ufeff", "x: ", "- a: ", "[a, ", "{a: ", "<", "@",
		"\n- ", "\n  - ", "\n? ", "\n: ", "\n  ? ", "\n  : ", "a:", "\n  a: ", "\n    b: ", "'a, b'",
		"\"x\\\n y\"", "|+\n", ">-\n", "\n...", "\n---\n", "\n   ",
	}
	random := rand.New(rand.NewPCG(371, 1))
	var input strings.Builder
	for range 50_000 {
		input.Reset()
		for range 1 + random.IntN(40) {
			input.WriteString(pieces[random.IntN(len(pieces))])
		}
		check(input.String())
	}
}

// Depth and documents decide rejection, so on real YAML they are exactly the
// decoded ones, and dense flow collections count only the nodes they decode to.
func TestMeasureYAMLDepthIsExactOnRepositoryYAML(t *testing.T) {
	var paths []string
	for _, pattern := range []string{"../../testdata/*/*.yaml", "../../testdata/*/*/*.yaml", "../../.github/*.yml", "../../.github/*/*.yml"} {
		matches, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		paths = append(paths, matches...)
	}
	if len(paths) == 0 {
		t.Fatal("no repository YAML found")
	}
	for _, path := range paths {
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		nodes, depth, documents := decodedShape(string(content))
		if gotNodes, gotDepth, gotDocuments := measureYAML(content); gotNodes < nodes || gotDepth != depth || gotDocuments != documents {
			t.Errorf("%s: measured %d nodes, depth %d, %d documents; decoded %d nodes, depth %d, %d documents", path, gotNodes, gotDepth, gotDocuments, nodes, depth, documents)
		}
	}
	for _, dense := range []string{
		"x: [" + strings.Repeat("{a: b}, ", 1000) + "{a: b}]\n",
		"x: [" + strings.Repeat("{a: [b, c], d}, ", 1000) + "{}]\n",
		"x: [" + strings.Repeat("a: b, ", 1000) + "c]\n",
		strings.Repeat("--- {}\n", 1000) + "...\n",
		// Explicit pairs count once, whether the key or value is omitted.
		"x:\n" + strings.Repeat("  - ? a\n    : b\n  - ? c\n  - ? [d]: e\n    : f\n  - ?\n    : g\n", 250),
		"x:\n" + strings.Repeat("  - ? a\n    : b\n    ? c\n    ? d\n    : [e]\n", 250),
	} {
		nodes, depth, documents := decodedShape(dense)
		if gotNodes, gotDepth, gotDocuments := measureYAML([]byte(dense)); gotNodes != nodes || gotDepth != depth || gotDocuments != documents {
			t.Errorf("%.40q: measured %d nodes, depth %d, %d documents; decoded %d nodes, depth %d, %d documents", dense, gotNodes, gotDepth, gotDocuments, nodes, depth, documents)
		}
	}
}

// The decoder reads UTF-16 by its byte order mark; indicators split by zero
// bytes still count.
func TestMeasureYAMLDecodesUTF16(t *testing.T) {
	encode := func(text string, bigEndian bool) []byte {
		out := []byte{0xFF, 0xFE}
		if bigEndian {
			out = []byte{0xFE, 0xFF}
		}
		for _, unit := range utf16.Encode([]rune(text)) {
			if bigEndian {
				out = append(out, byte(unit>>8), byte(unit))
			} else {
				out = append(out, byte(unit), byte(unit>>8))
			}
		}
		return out
	}
	for _, input := range append(yamlShapeCorpus, "- a\n- b: \U0001F600\n  c: [d]\n") {
		wantNodes, wantDepth, wantDocuments := measureYAML([]byte(input))
		for _, bigEndian := range []bool{false, true} {
			if nodes, depth, documents := measureYAML(encode(input, bigEndian)); nodes != wantNodes || depth != wantDepth || documents != wantDocuments {
				t.Errorf("%q (big endian %v): UTF-16 measured %d nodes, depth %d, %d documents; UTF-8 %d, %d, %d", input, bigEndian, nodes, depth, documents, wantNodes, wantDepth, wantDocuments)
			}
		}
	}
}

func TestReadManifestBoundsYAMLStructure(t *testing.T) {
	directory := t.TempDir()
	utf16Lines := []byte{0xFF, 0xFE}
	for range MaxManifestNodes {
		utf16Lines = append(utf16Lines, '-', 0, ' ', 0, '0', 0, '\n', 0)
	}
	for name, test := range map[string]struct {
		content []byte
		want    string
	}{
		"nodes":       {[]byte("[" + strings.Repeat("0,", MaxManifestNodes) + "0]"), "nodes"},
		"UTF-16":      {utf16Lines, "nodes"},
		"flow depth":  {[]byte(strings.Repeat("[", MaxManifestDepth+1) + strings.Repeat("]", MaxManifestDepth+1)), "nesting"},
		"block depth": {[]byte(strings.Repeat("- ", MaxManifestDepth+1) + "a\n"), "nesting"},
		"at depth":    {[]byte(strings.Repeat("[", MaxManifestDepth) + strings.Repeat("]", MaxManifestDepth)), ""},
		// The decoder misreads what follows a second mark.
		"repeated byte order mark": {[]byte("\ufeff\ufeff\n[a, b]"), "byte order mark"},
		// Punctuation inside scalars and comments is not structure.
		"scalar punctuation": {[]byte("data: |\n  " + strings.Repeat("a,", MaxManifestNodes) + "\n# " + strings.Repeat("[-, ", MaxManifestNodes/4) + "\nkey: 'b, [c]: {d}'\n"), ""},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(directory, strings.ReplaceAll(name, " ", "-")+".yaml")
			if err := os.WriteFile(path, test.content, 0o644); err != nil {
				t.Fatal(err)
			}
			content, documents, err := ReadManifest(path)
			if test.want == "" {
				if err != nil || len(content) != len(test.content) || documents != 1 {
					t.Fatalf("read %d bytes, %d documents, err = %v", len(content), documents, err)
				}
				return
			}
			if !errors.Is(err, ErrYAMLStructure) || !strings.Contains(err.Error(), test.want) || content != nil {
				t.Fatalf("read %d bytes, err = %v; want %s over budget", len(content), err, test.want)
			}
		})
	}
}
