package cli

import (
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

// TestDocumentLinksResolve keeps the relative links of every Markdown document
// of the repository working: each target must exist and each #anchor must name
// a heading (or an explicit HTML anchor) of the target document, with the
// anchors GitHub generates.
func TestDocumentLinksResolve(t *testing.T) {
	root := filepath.Join("..", "..")
	var docs []string
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && path != root && (strings.HasPrefix(entry.Name(), ".") || entry.Name() == "testdata" || entry.Name() == "node_modules") {
			return filepath.SkipDir
		}
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".md") {
			docs = append(docs, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) < 10 {
		t.Fatalf("found only %d Markdown documents: %v", len(docs), docs)
	}
	problems, err := brokenDocumentLinks(root, docs)
	if err != nil {
		t.Fatal(err)
	}
	for _, problem := range problems {
		t.Error(problem)
	}
}

// TestBrokenDocumentLinksDetected checks that the link check reports missing
// files and missing headings, including links whose destination starts on the
// next line and destinations with balanced parentheses.
func TestBrokenDocumentLinksDetected(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"a.md": "# Title\n\nSee [ok](b.md#usage), [self](#title), and [missing](\nnope.md).\n" +
			"[bad anchor](b.md#absent) and [paren](guide(v1).md#nothing) and [paren ok](guide(v1).md#guide).\n" +
			"`[code](absent.md)`\n\n```\n[fenced](absent.md)\n```\n",
		"b.md":         "# Usage\n",
		"guide(v1).md": "# Guide\n",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	problems, err := brokenDocumentLinks(root, []string{filepath.Join(root, "a.md")})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"a.md:3: link target does not exist: nope.md",
		"a.md:5: anchor #absent is not a heading of b.md",
		"a.md:5: anchor #nothing is not a heading of guide(v1).md",
	}
	if strings.Join(problems, "\n") != strings.Join(want, "\n") {
		t.Errorf("problems:\n%s\nwant:\n%s", strings.Join(problems, "\n"), strings.Join(want, "\n"))
	}
}

// brokenDocumentLinks returns a message for each relative link of docs whose
// target file or heading anchor does not exist.
func brokenDocumentLinks(root string, docs []string) ([]string, error) {
	anchors := map[string]map[string]bool{}
	anchorsOf := func(path string) (map[string]bool, error) {
		if set, ok := anchors[path]; ok {
			return set, nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		set := markdownAnchors(string(data))
		anchors[path] = set
		return set, nil
	}
	var problems []string
	for _, doc := range docs {
		data, err := os.ReadFile(doc)
		if err != nil {
			return nil, err
		}
		name, _ := filepath.Rel(root, doc)
		name = filepath.ToSlash(name)
		for _, link := range markdownLinks(string(data)) {
			if docLinkScheme.MatchString(link.target) {
				continue
			}
			path, fragment, _ := strings.Cut(link.target, "#")
			path, _, _ = strings.Cut(path, "?")
			resolved := doc
			if path != "" {
				unescaped, err := url.PathUnescape(path)
				if err != nil {
					problems = append(problems, fmt.Sprintf("%s:%d: malformed link %q", name, link.line, link.target))
					continue
				}
				resolved = filepath.Join(filepath.Dir(doc), filepath.FromSlash(unescaped))
				if _, err := os.Stat(resolved); err != nil {
					problems = append(problems, fmt.Sprintf("%s:%d: link target does not exist: %s", name, link.line, link.target))
					continue
				}
			}
			if fragment == "" || !strings.HasSuffix(resolved, ".md") {
				continue
			}
			if unescaped, err := url.PathUnescape(fragment); err == nil {
				fragment = unescaped
			}
			set, err := anchorsOf(resolved)
			if err != nil {
				return nil, err
			}
			if !set[fragment] {
				target, _ := filepath.Rel(root, resolved)
				problems = append(problems, fmt.Sprintf("%s:%d: anchor #%s is not a heading of %s", name, link.line, fragment, filepath.ToSlash(target)))
			}
		}
	}
	return problems, nil
}

var (
	docLinkScheme    = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)
	docReferenceLink = regexp.MustCompile(`^\s{0,3}\[[^\]]+\]:\s*<?([^\s>]+)>?`)
	docHeading       = regexp.MustCompile(`^ {0,3}(#{1,6})\s+(.*?)(?:\s+#+)?\s*$`)
	docHTMLAnchor    = regexp.MustCompile(`<a\s+(?:id|name)="([^"]+)"`)
	docFence         = regexp.MustCompile("^\\s*(```+|~~~+)")
	docImageOrLink   = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	docHTMLTag       = regexp.MustCompile(`<[^>]+>`)
)

// markdownLines calls visit with the one-based number of each line outside
// fenced code blocks.
func markdownLines(text string, visit func(number int, line string)) {
	fence := ""
	for i, line := range strings.Split(text, "\n") {
		if match := docFence.FindStringSubmatch(line); match != nil {
			if fence == "" {
				fence = match[1]
				continue
			}
			if strings.HasPrefix(match[1], fence) && strings.TrimSpace(line) == match[1] {
				fence = ""
				continue
			}
		}
		if fence == "" {
			visit(i+1, line)
		}
	}
}

type markdownLink struct {
	line   int
	target string
}

// markdownLinks returns the link destinations of text with the line of their
// "](", ignoring code blocks and code spans. A destination may start on the
// line after the link text and may contain balanced parentheses, as in
// CommonMark.
func markdownLinks(text string) []markdownLink {
	lines := strings.Split(text, "\n")
	prose := make([]string, len(lines))
	var links []markdownLink
	markdownLines(text, func(number int, line string) {
		line = docCodeSpan.ReplaceAllString(line, "")
		prose[number-1] = line
		if match := docReferenceLink.FindStringSubmatch(line); match != nil {
			links = append(links, markdownLink{number, match[1]})
		}
	})
	joined := strings.Join(prose, "\n")
	line, counted := 1, 0
	for offset := 0; ; {
		index := strings.Index(joined[offset:], "](")
		if index < 0 {
			break
		}
		at := offset + index
		line += strings.Count(joined[counted:at], "\n")
		counted = at
		offset = at + 2
		if target, ok := linkDestination(joined[offset:]); ok {
			links = append(links, markdownLink{line, target})
		}
	}
	return links
}

// linkDestination reads the destination of an inline link from s, the text
// after "](", and reports whether s holds a well-formed destination.
func linkDestination(s string) (string, bool) {
	s = skipLinkSpace(s)
	var target string
	if strings.HasPrefix(s, "<") {
		end := strings.IndexAny(s, ">\n")
		if end < 0 || s[end] != '>' {
			return "", false
		}
		target, s = s[1:end], s[end+1:]
	} else {
		depth, end := 0, 0
	scan:
		for end < len(s) {
			switch c := s[end]; {
			case c == '\\' && end+1 < len(s):
				end++
			case c == '(':
				depth++
			case c == ')':
				if depth == 0 {
					break scan
				}
				depth--
			case c <= ' ':
				break scan
			}
			end++
		}
		if depth != 0 {
			return "", false
		}
		target, s = s[:end], s[end:]
	}
	s = skipLinkSpace(s)
	if target == "" || s == "" || !strings.ContainsRune(`)"'(`, rune(s[0])) {
		return "", false
	}
	return target, true
}

// skipLinkSpace drops spaces and tabs with at most one line ending.
func skipLinkSpace(s string) string {
	s = strings.TrimLeft(s, " \t")
	if strings.HasPrefix(s, "\n") {
		s = strings.TrimLeft(s[1:], " \t")
	}
	return s
}

// markdownAnchors returns the anchors GitHub generates for the headings of
// text, numbering repeated ones, plus explicit HTML anchors.
func markdownAnchors(text string) map[string]bool {
	anchors := map[string]bool{}
	seen := map[string]int{}
	markdownLines(text, func(_ int, line string) {
		for _, match := range docHTMLAnchor.FindAllStringSubmatch(line, -1) {
			anchors[match[1]] = true
		}
		match := docHeading.FindStringSubmatch(line)
		if match == nil {
			return
		}
		slug := headingSlug(match[2])
		if count := seen[slug]; count > 0 {
			anchors[slug+"-"+strconv.Itoa(count)] = true
		} else {
			anchors[slug] = true
		}
		seen[slug]++
	})
	return anchors
}

// headingSlug mirrors GitHub's heading anchors: the rendered text in lower
// case, without punctuation and symbols, with spaces turned into hyphens.
func headingSlug(heading string) string {
	text := docImageOrLink.ReplaceAllString(heading, "$1")
	text = docHTMLTag.ReplaceAllString(text, "")
	var slug strings.Builder
	for _, r := range strings.ToLower(text) {
		switch {
		case r == ' ':
			slug.WriteRune('-')
		case r == '-' || unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsNumber(r) || unicode.Is(unicode.Pc, r):
			slug.WriteRune(r)
		}
	}
	return slug.String()
}

func TestHeadingSlug(t *testing.T) {
	for _, test := range []struct{ heading, want string }{
		{"JavaとKotlinの混在（`--language jvm`）", "javaとkotlinの混在--language-jvm"},
		{"v0.11.0公開安定版", "v0110公開安定版"},
		{"4. クラス図を生成する", "4-クラス図を生成する"},
		{"🎬 紹介動画", "-紹介動画"},
		{"C#", "c"},
		{"Mixed Java and Kotlin (`--language jvm`)", "mixed-java-and-kotlin---language-jvm"},
		{"[Setup](docs/setup.md) guide", "setup-guide"},
	} {
		if got := headingSlug(test.heading); got != test.want {
			t.Errorf("headingSlug(%q) = %q, want %q", test.heading, got, test.want)
		}
	}
	anchors := markdownAnchors("# Usage\n\n```\n# Usage\n```\n\n## Usage\n<a id=\"custom\"></a>\n")
	for _, want := range []string{"usage", "usage-1", "custom"} {
		if !anchors[want] {
			t.Errorf("anchors %v lack %q", anchors, want)
		}
	}
	if anchors["usage-2"] {
		t.Errorf("a heading inside a code block got an anchor: %v", anchors)
	}
}
