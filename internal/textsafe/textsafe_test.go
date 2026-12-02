package textsafe

import (
	"bytes"
	"errors"
	"testing"
)

type kind string

type named struct{}

func (named) String() string { return "n\x1b[2Jx" }

func TestInlineEscapesControlTextOnly(t *testing.T) {
	for input, want := range map[string]string{
		"":                                   "",
		"src/main/java/注文/Ordér.java":        "src/main/java/注文/Ordér.java",
		`C:\work\a b\"q".go`:                 `C:\work\a b\"q".go`,
		"\tindented := code(x) // 😀":         "\tindented := code(x) // 😀",
		"a\n::marker::example":               `a\n::marker::example`,
		"a\r\nb":                             `a\r\nb`,
		"\x1b[31mred\x1b[0m\a\b\x00\x7f":     `\x1b[31mred\x1b[0m\a\b\x00\x7f`,
		"c1\u0085\u009b":                     `c1\u0085\u009b`,
		"sep\u2028\u2029":                    `sep\u2028\u2029`,
		"bidi\u202e\u2066\u200f":             `bidi\u202e\u2066\u200f`,
		"bad\xff\xc3":                        `bad\xff\xc3`,
		"replacement \ufffd stays":           "replacement \ufffd stays",
		"zero width joiner 👨\u200d👩 is text": "zero width joiner 👨\u200d👩 is text",
	} {
		if got := Inline(input); got != want {
			t.Errorf("Inline(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestBlockKeepsLineFeedsOnly(t *testing.T) {
	if got, want := Block("first\nsecond\r\x1b[1m\n"), "first\nsecond\\r\\x1b[1m\n"; got != want {
		t.Fatalf("Block = %q, want %q", got, want)
	}
}

func TestFprintfSanitizesArgumentsNotFormat(t *testing.T) {
	var out bytes.Buffer
	n, err := Fprintf(&out, "%s|%v|%s|%s|%q|%d|%5.1f|%t|%v|%s|%v\n",
		"a\nb", errors.New("e\x1b"), kind("k\r"), []byte("y\n"), "q\n", 42, 1.5, true, []int{1, 2}, named{}, nil)
	want := `a\nb|e\x1b|k\r|y\n|"q\\n"|42|  1.5|true|[1 2]|n\x1b[2Jx|<nil>` + "\n"
	if err != nil || out.String() != want || n != len(want) {
		t.Fatalf("Fprintf wrote %q (n=%d, err=%v), want %q", out.String(), n, err, want)
	}
	if got := Sprintf("%s\n%s\n", "x\ny", "日本語"); got != "x\\ny\n日本語\n" {
		t.Fatalf("Sprintf = %q", got)
	}
}
