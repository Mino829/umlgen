package sequence

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

// ErrAmbiguousEntry marks a selector matching more than one declaration.
var ErrAmbiguousEntry = errors.New("ambiguous sequence entry")

// Select resolves a canonical ID, qualified signature/name, simple name, or a
// separator-aligned tail of the qualified name (see qualifiedTail).
// Less-specific forms never silently choose among multiple declarations.
func Select(program Program, selector string) (Callable, error) {
	goReceivers := program.Language == "go"
	tail, receiver := tailSelector(selector, goReceivers)
	for tier := range 5 {
		count, index, named := 0, 0, false
		for i := range program.Callables {
			if entryMatches(&program.Callables[i], selector, tail, receiver, goReceivers, tier) {
				count++
				index = i
				named = named || program.Callables[i].Name == selector
			}
		}
		if tier == 2 && !named {
			// Without an exact simple name, local aliases are counted with
			// canonical tails in tier 3.
			continue
		}
		if count == 1 {
			return program.Callables[index], nil
		}
		if count > 1 {
			ids := make([]string, 0, count)
			for i := range program.Callables {
				if entryMatches(&program.Callables[i], selector, tail, receiver, goReceivers, tier) {
					ids = append(ids, program.Callables[i].ID)
				}
			}
			sort.Strings(ids)
			return Callable{}, fmt.Errorf("%w %q; canonical candidates: %s", ErrAmbiguousEntry, selector, strings.Join(ids, ", "))
		}
	}
	ids := make([]string, len(program.Callables))
	for i := range program.Callables {
		ids[i] = program.Callables[i].ID
	}
	sort.Strings(ids)
	return Callable{}, fmt.Errorf("sequence entry %q not found; canonical candidates: %s", selector, strings.Join(ids, ", "))
}

// entryMatches tests one selection tier. Tier 2 keeps the simple/local name
// result whenever an exact simple name exists (Select skips it otherwise).
// A multi-segment tail is counted with local names (tier 3) so a
// language-specific local name cannot hide another declaration sharing that
// canonical tail; a single-segment tail is only a fallback (tier 4) after
// simple names. goReceivers enables Go receiver normalization; other languages
// compare names verbatim, so a parenthesized path segment (a TypeScript file
// "(T).ts") is never a receiver.
func entryMatches(c *Callable, selector, tail string, receiver, goReceivers bool, tier int) bool {
	if selector == "" {
		return false
	}
	switch tier {
	case 0:
		return c.ID == selector
	case 1:
		return c.Selector == selector || c.Qualified == selector
	case 2:
		return c.Name == selector || c.Local != "" && c.Local == selector
	case 3:
		return c.Local != "" && c.Local == selector ||
			tail != "" && (receiver || strings.ContainsAny(tail, "./")) && qualifiedTail(c.Qualified, tail, receiver, goReceivers)
	default:
		return tail != "" && qualifiedTail(c.Qualified, tail, receiver, goReceivers)
	}
}

// tailSelector returns the selector usable as a qualified name tail, or "" for
// context-qualified and signature selectors, which keep their exact meaning.
// receiver reports an explicit Go receiver segment; the tail then keeps it as
// "(T)" so it only matches methods, regardless of pointer syntax. A trailing
// ')' marks a signature; other parentheses are name text outside Go (a
// TypeScript module "(T).ts").
func tailSelector(selector string, goReceivers bool) (tail string, receiver bool) {
	if strings.Contains(selector, "::") || strings.HasSuffix(selector, ")") {
		return "", false
	}
	if !goReceivers {
		return selector, false
	}
	plain := normalizeReceivers(selector, false)
	if strings.ContainsAny(plain, "()") {
		return "", false
	}
	if plain != selector {
		return normalizeReceivers(selector, true), true
	}
	return plain, false
}

// qualifiedTail reports whether tail equals the receiver-normalized qualified
// name or ends it at a separator ('.', or '/' of a package path or nested
// local declaration). Receivers are normalized only with goReceivers.
func qualifiedTail(qualified, tail string, receiver, goReceivers bool) bool {
	q := qualified
	if goReceivers {
		q = normalizeReceivers(qualified, receiver)
	}
	if !strings.HasSuffix(q, tail) {
		return false
	}
	if len(q) == len(tail) {
		return true
	}
	sep := q[len(q)-len(tail)-1]
	return sep == '.' || sep == '/'
}

// normalizeReceivers rewrites Go receiver segments "(*T)", "(T)" and
// "(*T[P])" to "T", or to "(T)" when keep is set, so pointer and value
// receivers (and type parameters) are spelled alike.
func normalizeReceivers(s string, keep bool) string {
	if !strings.Contains(s, "(") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] == '(' && (i == 0 || s[i-1] == '.' || s[i-1] == '/') {
			if end := strings.IndexByte(s[i:], ')'); end > 1 && i+end+1 < len(s) && s[i+end+1] == '.' {
				recv := strings.TrimPrefix(s[i+1:i+end], "*")
				if j := strings.IndexByte(recv, '['); j >= 0 {
					recv = recv[:j]
				}
				if keep {
					b.WriteByte('(')
					b.WriteString(recv)
					b.WriteByte(')')
				} else {
					b.WriteString(recv)
				}
				i += end + 1
				continue
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}
