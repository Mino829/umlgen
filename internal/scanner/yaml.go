package scanner

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

const (
	// MaxManifestNodes bounds the YAML nodes, document nodes included, that
	// one manifest, mapping or boundary definition may decode to.
	MaxManifestNodes = 1_000_000
	// MaxManifestDepth bounds the nesting depth of those nodes; a document's
	// root node is at depth 1.
	MaxManifestDepth = 128
)

// ErrYAMLStructure reports a manifest whose YAML may exceed MaxManifestNodes
// or MaxManifestDepth once decoded, or that the decoder reads erratically.
var ErrYAMLStructure = errors.New("unsupported YAML structure")

var byteOrderMark = []byte("\uFEFF")

// checkYAMLStructure rejects content before a YAML decoder builds its nodes
// when they could exceed the node or depth budget. Otherwise it returns the
// number of documents the content holds.
func checkYAMLStructure(content []byte) (documents int, err error) {
	text := yamlText(content)
	// yaml.v3 skips a second leading byte order mark, then misreads the
	// characters after it, so no measure of the text bounds its nodes.
	if bytes.HasPrefix(text, byteOrderMark) {
		return 0, fmt.Errorf("%w: repeated byte order mark", ErrYAMLStructure)
	}
	nodes, depth, documents := measureText(text)
	if depth > MaxManifestDepth {
		return 0, fmt.Errorf("%w: nesting exceeds %d levels", ErrYAMLStructure, MaxManifestDepth)
	}
	if nodes > MaxManifestNodes {
		return 0, fmt.Errorf("%w: more than %d nodes", ErrYAMLStructure, MaxManifestNodes)
	}
	return documents, nil
}

// measureText follows the tokens of the gopkg.in/yaml.v3 scanner over the
// decoded text without building nodes. It returns an upper bound of the nodes
// the text decodes to, the depth of the deepest one and the documents, never
// undercounting any of them for any prefix the decoder accepts. Nodes are
// counted by the entries that hold them: one per sequence entry, two per
// mapping entry, two per document, so scalars, comments and collections count
// once whatever their punctuation. Measuring stops as soon as the node or
// depth budget is exceeded.
func measureText(text []byte) (nodes, depth, documents int) {
	s := yamlShape{text: text, indent: -1, keyAllowed: true, keys: make([]simpleKey, 1, 8)}
	s.run()
	return s.nodes, s.depth, s.documents
}

// yamlText decodes content as the YAML decoder does: UTF-16 when it starts
// with a UTF-16 byte order mark, UTF-8 otherwise, without the mark.
func yamlText(content []byte) []byte {
	switch {
	case bytes.HasPrefix(content, []byte{0xFF, 0xFE}):
		return utf16Text(content[2:], false)
	case bytes.HasPrefix(content, []byte{0xFE, 0xFF}):
		return utf16Text(content[2:], true)
	case bytes.HasPrefix(content, []byte{0xEF, 0xBB, 0xBF}):
		return content[3:]
	}
	return content
}

// utf16Text transcodes to UTF-8. Invalid sequences, which the decoder
// rejects, become replacement characters.
func utf16Text(raw []byte, bigEndian bool) []byte {
	unit := func(i int) rune {
		if bigEndian {
			return rune(raw[i])<<8 | rune(raw[i+1])
		}
		return rune(raw[i+1])<<8 | rune(raw[i])
	}
	text := make([]byte, 0, len(raw)/2*3)
	for i := 0; i+1 < len(raw); i += 2 {
		r := unit(i)
		if utf16.IsSurrogate(r) && i+3 < len(raw) {
			if pair := utf16.DecodeRune(r, unit(i+2)); pair != utf8.RuneError {
				r = pair
				i += 2
			}
		}
		text = utf8.AppendRune(text, r)
	}
	return text
}

// Open collections, as the YAML parser nests them.
const (
	blockMapping       = 'm'
	explicitKeyMapping = 'k' // a block mapping whose last "?" key awaits its ":" value
	blockSequence      = 's'
	indentlessSeq      = 'i' // a block sequence as a mapping value at the key's indentation
	flowSequence       = '['
	flowMapping        = '{'
	flowPairMapping    = 'p' // the single-pair mapping of "[key: value]"
	simpleKeyMaxChars  = 1024
)

// simpleKey is a scalar or collection that a later ":" may turn into a mapping
// key, one per flow level as in the YAML scanner.
type simpleKey struct {
	possible            bool
	line, column, index int
	// keyDepth is the deepest node since the key started; levelDepth since its
	// flow level opened.
	keyDepth, levelDepth int
	// entry reports that the current entry of the flow level has started.
	entry bool
}

type yamlShape struct {
	text                []byte
	pos                 int
	line, column, index int // in characters, as the scanner marks positions

	flowLevel  int
	indent     int
	indents    []int
	keyAllowed bool
	keys       []simpleKey
	open       []byte

	nodes, depth, documents int
	// inDocument reports a document started and not yet ended by "...".
	inDocument bool
}

func (s *yamlShape) run() {
	for s.nodes <= MaxManifestNodes && s.depth <= MaxManifestDepth {
		s.skipToToken()
		s.unrollIndent(s.column)
		if s.pos >= len(s.text) {
			return
		}
		s.token()
	}
}

func (s *yamlShape) token() {
	c := s.text[s.pos]
	blankzNext := s.blankz(s.pos + 1)
	directive := s.column == 0 && c == '%'
	indicator := s.documentIndicator()
	// "---" starts a document, as does any content outside one.
	if indicator && c == '-' || !indicator && !directive && !s.inDocument {
		// The document node and its possibly empty root.
		s.documents++
		s.nodes += 2
		s.observe(1)
	}
	s.inDocument = !indicator || c == '-'
	if !directive && !indicator && c != ']' && c != '}' && c != ',' {
		s.flowEntry()
	}
	switch {
	case directive:
		s.inDocument = false
		s.unrollIndent(-1)
		s.removeKey()
		s.keyAllowed = false
		for !s.breakz(s.pos) {
			s.skip()
		}
	case indicator:
		s.unrollIndent(-1)
		s.removeKey()
		s.keyAllowed = false
		s.skip()
		s.skip()
		s.skip()
	case c == '[' || c == '{':
		s.saveKey()
		s.push(c)
		s.flowLevel++
		s.keys = append(s.keys, simpleKey{})
		s.keyAllowed = true
		s.skip()
	case c == ']' || c == '}':
		s.removeKey()
		if s.flowLevel > 0 {
			inner := s.keys[s.flowLevel].levelDepth
			s.flowLevel--
			s.keys = s.keys[:s.flowLevel+1]
			key := &s.keys[s.flowLevel]
			key.keyDepth = max(key.keyDepth, inner)
			key.levelDepth = max(key.levelDepth, inner)
		}
		s.popIf(flowPairMapping)
		if top := s.top(); top == flowSequence || top == flowMapping {
			s.open = s.open[:len(s.open)-1]
		}
		s.keyAllowed = false
		s.skip()
	case c == ',':
		s.removeKey()
		s.keys[s.flowLevel].entry = false
		s.keyAllowed = true
		s.popIf(flowPairMapping)
		s.skip()
	case c == '-' && blankzNext:
		if s.flowLevel == 0 {
			if s.rollIndent(s.column) {
				s.push(blockSequence)
			} else if top := s.top(); top == blockMapping || top == explicitKeyMapping {
				s.push(indentlessSeq)
			}
		}
		s.removeKey()
		s.keyAllowed = true
		s.skip()
		// The entry, which may be empty.
		s.content(1)
	case c == '?' && (s.flowLevel > 0 || blankzNext):
		s.mappingKey(s.column)
		// A ":" value of this key adds no entry of its own.
		if s.flowLevel == 0 && s.top() == blockMapping {
			s.open[len(s.open)-1] = explicitKeyMapping
		}
		s.removeKey()
		s.keyAllowed = s.flowLevel == 0
		s.skip()
		s.content(s.blockMappingEntry())
	case c == ':' && (s.flowLevel > 0 || blankzNext):
		key := &s.keys[s.flowLevel]
		entry := s.blockMappingEntry()
		if key.possible && key.line == s.line && key.index+simpleKeyMaxChars >= s.index {
			// The mapping starts before the key, which moves one level deeper.
			if s.mappingKey(key.column) {
				s.observe(key.keyDepth + 1)
			}
			key.possible = false
			s.keyAllowed = false
		} else {
			s.mappingKey(s.column)
			// The value of a "?" key completes the entry the "?" counted.
			if s.top() == explicitKeyMapping {
				entry = 0
			}
			s.keyAllowed = s.flowLevel == 0
		}
		// Either way the "?" key, if any, has its value or is left empty.
		if s.top() == explicitKeyMapping {
			s.open[len(s.open)-1] = blockMapping
		}
		s.skip()
		s.content(entry)
	case c == '*' || c == '&':
		s.saveKey()
		s.keyAllowed = false
		s.skip()
		for isAnchorChar(s.at(0)) {
			s.skip()
		}
		s.content(0)
	case c == '!':
		s.saveKey()
		s.keyAllowed = false
		s.skip()
		verbatim := s.at(0) == '<'
		if verbatim {
			s.skip()
		}
		for isTagChar(s.at(0)) {
			s.skip()
		}
		if verbatim && s.at(0) == '>' {
			s.skip()
		}
		s.content(0)
	case (c == '|' || c == '>') && s.flowLevel == 0:
		s.removeKey()
		s.keyAllowed = true
		s.blockScalar()
		s.content(0)
	case c == '\'' || c == '"':
		s.saveKey()
		s.keyAllowed = false
		s.quotedScalar(c)
		s.content(0)
	case !s.blankz(s.pos) && strings.IndexByte("%@`|>", c) < 0:
		s.saveKey()
		s.keyAllowed = false
		s.plainScalar()
		s.content(0)
	default:
		// The decoder rejects a character that cannot start any token.
		s.skip()
	}
}

func (s *yamlShape) skipToToken() {
	for {
		for s.at(0) == ' ' || s.at(0) == '\t' && (s.flowLevel > 0 || !s.keyAllowed) {
			s.skip()
		}
		if s.at(0) == '#' {
			for !s.breakz(s.pos) {
				s.skip()
			}
		}
		if !s.isBreak(s.pos) {
			return
		}
		s.skipLine()
		if s.flowLevel == 0 {
			s.keyAllowed = true
		}
	}
}

func (s *yamlShape) plainScalar() {
	indent := s.indent + 1
	leadingBreak := false
	for !s.documentIndicator() && s.at(0) != '#' {
		for !s.blankz(s.pos) {
			c := s.at(0)
			if c == ':' && s.blankz(s.pos+1) || s.flowLevel > 0 && strings.IndexByte(",?[]{}", c) >= 0 {
				break
			}
			s.skip()
		}
		if !s.blank(s.pos) && !s.isBreak(s.pos) {
			break
		}
		for s.blank(s.pos) || s.isBreak(s.pos) {
			if s.blank(s.pos) {
				s.skip()
			} else {
				s.skipLine()
				leadingBreak = true
			}
		}
		if s.flowLevel == 0 && s.column < indent {
			break
		}
	}
	if leadingBreak {
		s.keyAllowed = true
	}
}

func (s *yamlShape) quotedScalar(quote byte) {
	s.skip()
	for s.pos < len(s.text) && !s.documentIndicator() {
		c := s.at(0)
		switch {
		case quote == '\'' && c == '\'' && s.at(1) == '\'':
			s.skip()
			s.skip()
		case c == quote:
			s.skip()
			return
		case quote == '"' && c == '\\':
			s.skip()
			if s.isBreak(s.pos) {
				s.skipLine()
			} else if s.pos < len(s.text) {
				s.skip()
			}
		case s.isBreak(s.pos):
			s.skipLine()
		default:
			s.skip()
		}
	}
}

func (s *yamlShape) blockScalar() {
	s.skip()
	increment := 0
	if c := s.at(0); c == '+' || c == '-' {
		s.skip()
		if c := s.at(0); c >= '0' && c <= '9' {
			increment = int(c - '0')
			s.skip()
		}
	} else if c >= '0' && c <= '9' {
		increment = int(c - '0')
		s.skip()
		if c := s.at(0); c == '+' || c == '-' {
			s.skip()
		}
	}
	for s.blank(s.pos) {
		s.skip()
	}
	if s.at(0) == '#' {
		for !s.breakz(s.pos) {
			s.skip()
		}
	}
	if !s.isBreak(s.pos) {
		return
	}
	s.skipLine()
	indent := 0
	if increment > 0 {
		indent = increment
		if s.indent >= 0 {
			indent += s.indent
		}
	}
	s.blockScalarBreaks(&indent)
	for s.column == indent && s.pos < len(s.text) {
		for !s.breakz(s.pos) {
			s.skip()
		}
		if s.pos >= len(s.text) {
			return
		}
		s.skipLine()
		s.blockScalarBreaks(&indent)
	}
}

// blockScalarBreaks skips indentation and empty lines, detecting the
// indentation of the scalar's content when it has no indicator.
func (s *yamlShape) blockScalarBreaks(indent *int) {
	deepest := 0
	for {
		for (*indent == 0 || s.column < *indent) && s.at(0) == ' ' {
			s.skip()
		}
		deepest = max(deepest, s.column)
		if !s.isBreak(s.pos) {
			break
		}
		s.skipLine()
	}
	if *indent == 0 {
		*indent = max(deepest, s.indent+1, 1)
	}
}

// mappingKey records a mapping key at column, which may start a block mapping
// or a single-pair mapping in a flow sequence; it reports a started mapping.
func (s *yamlShape) mappingKey(column int) bool {
	if s.flowLevel > 0 {
		if s.top() == flowSequence {
			s.push(flowPairMapping)
			// The pair's key and value.
			s.nodes += 2
			return true
		}
		return false
	}
	if s.rollIndent(column) {
		s.push(blockMapping)
		return true
	}
	// A key of the enclosing mapping ends a sequence that was its value.
	s.popIf(indentlessSeq)
	return false
}

func (s *yamlShape) rollIndent(column int) bool {
	if s.flowLevel > 0 || s.indent >= column {
		return false
	}
	s.indents = append(s.indents, s.indent)
	s.indent = column
	return true
}

func (s *yamlShape) unrollIndent(column int) {
	if s.flowLevel > 0 {
		return
	}
	for s.indent > column {
		s.indent = s.indents[len(s.indents)-1]
		s.indents = s.indents[:len(s.indents)-1]
		s.popIf(indentlessSeq)
		s.open = s.open[:len(s.open)-1]
	}
}

func (s *yamlShape) saveKey() {
	if s.keyAllowed {
		key := &s.keys[s.flowLevel]
		key.possible, key.line, key.column, key.index, key.keyDepth = true, s.line, s.column, s.index, 0
	}
}

func (s *yamlShape) removeKey() { s.keys[s.flowLevel].possible = false }

func (s *yamlShape) push(kind byte) {
	s.open = append(s.open, kind)
	s.observe(len(s.open))
}

func (s *yamlShape) top() byte {
	if len(s.open) == 0 {
		return 0
	}
	return s.open[len(s.open)-1]
}

func (s *yamlShape) popIf(kind byte) {
	if s.top() == kind {
		s.open = s.open[:len(s.open)-1]
	}
}

// content counts nodes that start inside the innermost open collection.
func (s *yamlShape) content(nodes int) {
	s.nodes += nodes
	s.observe(len(s.open) + 1)
}

// flowEntry counts the nodes of a flow collection entry at its first token:
// the item of a sequence, or the key and value of a mapping, either possibly
// empty.
func (s *yamlShape) flowEntry() {
	key := &s.keys[s.flowLevel]
	if s.flowLevel == 0 || key.entry {
		return
	}
	key.entry = true
	if s.top() == flowMapping {
		s.nodes += 2
	} else {
		s.nodes++
	}
}

// blockMappingEntry is the key and value, either possibly empty, that a "?"
// or ":" adds to a block mapping. A flow collection counts its entries by
// flowEntry instead.
func (s *yamlShape) blockMappingEntry() int {
	if s.flowLevel > 0 {
		return 0
	}
	return 2
}

func (s *yamlShape) observe(depth int) {
	s.depth = max(s.depth, depth)
	key := &s.keys[s.flowLevel]
	key.keyDepth = max(key.keyDepth, depth)
	key.levelDepth = max(key.levelDepth, depth)
}

func (s *yamlShape) documentIndicator() bool {
	c := s.at(0)
	return s.column == 0 && (c == '-' || c == '.') && s.at(1) == c && s.at(2) == c && s.blankz(s.pos+3)
}

func (s *yamlShape) at(offset int) byte {
	if s.pos+offset < len(s.text) {
		return s.text[s.pos+offset]
	}
	return 0
}

func (s *yamlShape) skip() {
	s.pos = min(s.pos+charWidth(s.text[s.pos]), len(s.text))
	s.column++
	s.index++
}

func (s *yamlShape) skipLine() {
	if s.text[s.pos] == '\r' && s.at(1) == '\n' {
		s.pos += 2
		s.index += 2
	} else {
		s.pos = min(s.pos+charWidth(s.text[s.pos]), len(s.text))
		s.index++
	}
	s.column = 0
	s.line++
}

func (s *yamlShape) blank(i int) bool {
	return i < len(s.text) && (s.text[i] == ' ' || s.text[i] == '\t')
}

// isBreak reports a CR, LF, NEL, LS or PS line break at i.
func (s *yamlShape) isBreak(i int) bool {
	if i >= len(s.text) {
		return false
	}
	switch rest := s.text[i:]; rest[0] {
	case '\r', '\n':
		return true
	case 0xC2:
		return len(rest) > 1 && rest[1] == 0x85
	case 0xE2:
		return len(rest) > 2 && rest[1] == 0x80 && (rest[2] == 0xA8 || rest[2] == 0xA9)
	}
	return false
}

func (s *yamlShape) breakz(i int) bool { return i >= len(s.text) || s.isBreak(i) }

func (s *yamlShape) blankz(i int) bool { return s.blank(i) || s.breakz(i) }

func charWidth(lead byte) int {
	switch {
	case lead&0xE0 == 0xC0:
		return 2
	case lead&0xF0 == 0xE0:
		return 3
	case lead&0xF8 == 0xF0:
		return 4
	}
	return 1
}

func isAnchorChar(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c == '_' || c == '-'
}

func isTagChar(c byte) bool {
	return isAnchorChar(c) || c != 0 && strings.IndexByte(";/?:@&=+$,.!~*'()[]%", c) >= 0
}
