package relations

import (
	"slices"
	"strings"
	"unicode"

	"github.com/Mino829/umlgen/internal/language/langspec"
)

// referenceMultiplicities decides the multiplicity of every reference in the
// declared type text from the reference's own position in it: the result holds
// at index i the multiplicity of a reference whose first rune is text[i].
//
// A known collection, optional or wrapper type sets the multiplicity of
// everything inside it, as Multiplicity does for the whole type. Every other
// generic type, union, tuple and nullable type judges its parts separately, so
// in Pair<List<Item>, int> only Item is many, and in Foo | Bar[] only Bar.
// derived reports whether an analysed type, spelled as given, derives from a
// collection type; its type arguments are then many.
func referenceMultiplicities(language *langspec.Spec, text []rune, derived func(string) bool) []string {
	p := painter{language: language, text: text, out: make([]string, len(text)), derived: derived}
	for i := range p.out {
		p.out[i] = "1"
	}
	p.paint(0, len(text))
	return p.out
}

// combineMultiplicity merges the multiplicity of a reference's container with
// the one it has inside the container: many beats optional beats one.
func combineMultiplicity(outer, inner string) string {
	switch {
	case outer == "*" || inner == "*":
		return "*"
	case outer == "0..1" || inner == "0..1":
		return "0..1"
	default:
		return "1"
	}
}

// typeArgumentsStart returns the position where the type arguments of a
// supertype's spelling begin, or -1 when it has none.
func typeArgumentsStart(text []rune) int {
	if open := slices.Index(text, '<'); open >= 0 {
		return open
	}
	if open := slices.Index(text, '['); open > 0 {
		return open
	}
	return -1
}

type painter struct {
	language *langspec.Spec
	text     []rune
	out      []string
	derived  func(string) bool
}

func (p painter) fill(lo, hi int, multiplicity string) {
	for i := lo; i < hi; i++ {
		p.out[i] = multiplicity
	}
}

// lift makes what is one inside an optional type optional.
func (p painter) lift(lo, hi int) {
	for i := lo; i < hi; i++ {
		if p.out[i] == "1" {
			p.out[i] = "0..1"
		}
	}
}

// paint sets the multiplicity of every position of text[lo:hi]; it mirrors
// Multiplicity wherever that gives one answer for a whole type.
func (p painter) paint(lo, hi int) {
	lo, hi = p.trim(lo, hi)
	if lo >= hi {
		return
	}
	text := string(p.text[lo:hi])
	if members, implicitNull := p.unionMembers(lo, hi); members != nil {
		dropped := implicitNull
		var kept [][2]int
		for _, member := range members {
			switch name := string(p.text[member[0]:member[1]]); {
			case p.language.IsNullType(name):
				dropped = true
			case name != "":
				kept = append(kept, member)
			}
		}
		for _, member := range kept {
			p.paint(member[0], member[1])
			if dropped {
				p.lift(member[0], member[1])
			}
		}
		return
	}
	if p.language == langspec.Go {
		if p.text[lo] == '*' {
			p.paint(lo+1, hi)
			return
		}
		if strings.HasPrefix(text, "func(") {
			open := lo + len("func")
			if close := p.matchingClose(open, hi); close >= 0 {
				p.paint(open, close+1)
				p.paint(close+1, hi)
				return
			}
		}
	}
	switch {
	case p.bracketed(lo, hi):
		for _, element := range p.split(lo+1, hi-1, ',') {
			p.paint(element[0], element[1])
		}
		return
	case strings.HasSuffix(text, "[]"), strings.HasSuffix(text, "..."), strings.HasPrefix(text, "..."),
		strings.HasPrefix(text, "[]"), strings.HasPrefix(text, "map["), strings.HasPrefix(text, "["),
		p.language != langspec.Python && strings.HasSuffix(text, ",]"):
		p.fill(lo, hi, "*")
		return
	}
	if p.language != nil && p.language.NullableSuffix != "" && strings.HasSuffix(text, p.language.NullableSuffix) {
		p.paint(lo, hi-len([]rune(p.language.NullableSuffix)))
		p.lift(lo, hi)
		return
	}
	open, closing, ok := p.genericBrackets(lo, hi)
	if !ok {
		p.fill(lo, hi, Multiplicity(p.language, text))
		return
	}
	base := strings.TrimSpace(string(p.text[lo:open]))
	if colons := strings.LastIndex(base, "::"); colons >= 0 {
		base = base[colons+2:]
	}
	if dot := strings.LastIndex(base, "."); dot >= 0 {
		base = base[dot+1:]
	}
	arguments := p.split(open+1, closing, ',')
	switch {
	case p.language.IsWrapperType(base):
		// Task<IEnumerable<T>> returns many values, as IEnumerable<T> does.
		own := "1"
		if len(arguments) == 1 {
			own = Multiplicity(p.language, string(p.text[arguments[0][0]:arguments[0][1]]))
		}
		p.fill(lo, hi, own)
	case p.language == langspec.Python && isPythonTuple(base):
		if p.variadicTuple(arguments) {
			p.fill(lo, hi, "*")
			return
		}
	case p.language.IsCollectionType(base):
		p.fill(lo, hi, "*")
		return
	case p.language.IsOptionalType(base):
		p.fill(lo, hi, "0..1")
		return
	default:
		p.fill(lo, hi, "1")
		if p.derived != nil && p.derived(text) {
			for _, argument := range arguments {
				p.fill(argument[0], argument[1], "*")
			}
			return
		}
	}
	for _, argument := range arguments {
		p.paint(argument[0], argument[1])
	}
}

func (p painter) trim(lo, hi int) (int, int) {
	for lo < hi && unicode.IsSpace(p.text[lo]) {
		lo++
	}
	for hi > lo && unicode.IsSpace(p.text[hi-1]) {
		hi--
	}
	return lo, hi
}

// unionMembers returns the members of a union written at text[lo:hi], with
// whether the spelling adds a null member itself (Python's Optional[X]), or
// nil when it is no union.
func (p painter) unionMembers(lo, hi int) ([][2]int, bool) {
	if p.language == langspec.Python {
		if open := slices.Index(p.text[lo:hi], '['); open > 0 && p.text[hi-1] == ']' {
			open += lo
			name := strings.TrimSpace(string(p.text[lo:open]))
			if dot := strings.LastIndexByte(name, '.'); dot >= 0 {
				name = name[dot+1:]
			}
			arguments := p.split(open+1, hi-1, ',')
			switch {
			case name == "Optional" && len(arguments) == 1:
				return arguments, true
			case name == "Union" && len(arguments) >= 2:
				return arguments, false
			}
		}
	}
	if slices.Contains(p.text[lo:hi], '|') {
		if members := p.split(lo, hi, '|'); len(members) >= 2 {
			return members, false
		}
	}
	return nil, false
}

func isPythonTuple(name string) bool {
	return name == "tuple" || name == "Tuple"
}

func (p painter) variadicTuple(arguments [][2]int) bool {
	if len(arguments) > 0 && arguments[len(arguments)-1][0] == arguments[len(arguments)-1][1] {
		arguments = arguments[:len(arguments)-1]
	}
	return len(arguments) == 2 && string(p.text[arguments[1][0]:arguments[1][1]]) == "..."
}

// bracketed reports whether text[lo:hi] is a single tuple or parameter list.
func (p painter) bracketed(lo, hi int) bool {
	switch p.language {
	case langspec.TypeScript, langspec.Python:
		return p.text[lo] == '[' && p.matchingClose(lo, hi) == hi-1
	case langspec.CSharp, langspec.Go:
		return p.text[lo] == '(' && p.matchingClose(lo, hi) == hi-1
	default:
		return false
	}
}

// genericBrackets finds the argument list of text[lo:hi] when it is a name
// followed by type arguments and nothing else, Name<...> or Name[...].
func (p painter) genericBrackets(lo, hi int) (open, closing int, ok bool) {
	for open = lo; open < hi && p.text[open] != '<' && p.text[open] != '['; open++ {
		if r := p.text[open]; !isNameRune(r) && r != ':' {
			return 0, 0, false
		}
	}
	if open == lo || open >= hi {
		return 0, 0, false
	}
	closing = p.matchingClose(open, hi)
	return open, closing, closing == hi-1
}

// matchingClose returns the position of the bracket closing the one at open,
// or -1.
func (p painter) matchingClose(open, hi int) int {
	depth := 0
	for i := open; i < hi; i++ {
		switch r := p.text[i]; r {
		case '<', '(', '[', '{':
			if !p.channelArrow(i) {
				depth++
			}
		case '>', ')', ']', '}':
			if p.arrow(i) {
				continue
			}
			if depth--; depth == 0 {
				return i
			}
		}
	}
	return -1
}

// arrow reports whether the '>' at i ends "=>" or "->", which closes nothing.
func (p painter) arrow(i int) bool {
	return p.text[i] == '>' && i > 0 && (p.text[i-1] == '=' || p.text[i-1] == '-')
}

func (p painter) channelArrow(i int) bool {
	return p.language == langspec.Go && p.text[i] == '<' && i+1 < len(p.text) && p.text[i+1] == '-'
}

// split divides text[lo:hi] at separator outside brackets, giving the trimmed
// span of each part.
func (p painter) split(lo, hi int, separator rune) [][2]int {
	var parts [][2]int
	depth, start := 0, lo
	for i := lo; i < hi; i++ {
		switch r := p.text[i]; {
		case r == '<' || r == '(' || r == '[' || r == '{':
			if !p.channelArrow(i) {
				depth++
			}
		case r == '>' || r == ')' || r == ']' || r == '}':
			if !p.arrow(i) {
				depth--
			}
		case r == separator && depth == 0:
			first, last := p.trim(start, i)
			parts = append(parts, [2]int{first, last})
			start = i + 1
		}
	}
	first, last := p.trim(start, hi)
	return append(parts, [2]int{first, last})
}
