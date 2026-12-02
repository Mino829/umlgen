// Package textsafe keeps text derived from analysed sources (file names,
// identifiers, source lines) from being interpreted by terminals, CI log
// processors or anything else reading umlgen's reports line by line.
package textsafe

import (
	"fmt"
	"io"
	"reflect"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Inline returns s as a single line: control characters, line and paragraph
// separators and bidirectional overrides become visible Go-style escapes such
// as \n or \x1b. Tabs and all other printable Unicode text are kept.
func Inline(s string) string { return escape(s, false) }

// Block is Inline for text with its own line structure, such as a formatted
// error message: line feeds are kept and every other rule applies.
func Block(s string) string { return escape(s, true) }

func escape(s string, keepLineFeed bool) string {
	clean := true
	for i, r := range s {
		if unsafeRune(r, keepLineFeed) || r == utf8.RuneError && invalidAt(s, i) {
			clean = false
			break
		}
	}
	if clean {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 8)
	for i, r := range s {
		switch {
		case r == utf8.RuneError && invalidAt(s, i):
			fmt.Fprintf(&b, `\x%02x`, s[i])
		case unsafeRune(r, keepLineFeed):
			quoted := strconv.QuoteRune(r)
			b.WriteString(quoted[1 : len(quoted)-1])
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func invalidAt(s string, i int) bool {
	_, size := utf8.DecodeRuneInString(s[i:])
	return size == 1
}

func unsafeRune(r rune, keepLineFeed bool) bool {
	switch {
	case r == '\t':
		return false
	case r == '\n':
		return !keepLineFeed
	case unicode.IsControl(r):
		return true
	case r == '\u2028' || r == '\u2029':
		return true
	default:
		return unicode.Is(unicode.Bidi_Control, r)
	}
}

// Fprintf is fmt.Fprintf with every textual argument passed through Inline,
// so only the format string decides where lines begin and end.
func Fprintf(w io.Writer, format string, args ...any) (int, error) {
	return fmt.Fprintf(w, format, inlineArgs(args)...)
}

// Sprintf is fmt.Sprintf with the argument handling of Fprintf.
func Sprintf(format string, args ...any) string {
	return fmt.Sprintf(format, inlineArgs(args)...)
}

func inlineArgs(args []any) []any {
	safe := make([]any, len(args))
	for i, arg := range args {
		safe[i] = inlineArg(arg)
	}
	return safe
}

func inlineArg(arg any) any {
	switch value := arg.(type) {
	case nil:
		return arg
	case string:
		return Inline(value)
	case []byte:
		return Inline(string(value))
	case error:
		return Inline(value.Error())
	}
	switch reflect.ValueOf(arg).Kind() {
	case reflect.String:
		return Inline(reflect.ValueOf(arg).String())
	case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64:
		return arg
	}
	if value, ok := arg.(fmt.Stringer); ok {
		return Inline(value.String())
	}
	return Inline(fmt.Sprint(arg))
}
