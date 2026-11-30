package benchmarks_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Mino829/umlgen/internal/sequence"
	"github.com/Mino829/umlgen/internal/sequencego"
)

// Go sequence fixtures place every file in one package. Each file declares one
// implementation of a two-method interface and 50 functions; every function
// makes two interface calls and one call through its own function-typed
// parameter. Candidate lookup therefore scales with calls × package size.
const sequenceBenchmarkFuncsPerFile = 50

// BenchmarkGoSequenceAnalyze measures sequencego.Analyze end to end: parse,
// type check, declaration collection and event/candidate construction for every
// callable. Files are written once before the timer; the CLI's scan, view
// projection and PlantUML generation are not timed.
func BenchmarkGoSequenceAnalyze(b *testing.B) {
	for _, files := range []int{5, 10, 20} {
		b.Run(fmt.Sprintf("files_%d", files), func(b *testing.B) {
			sources := goSequenceSources(b, files)
			var program sequence.Program
			b.ResetTimer()
			for range b.N {
				var err error
				program, err = sequencego.Analyze(context.Background(), sources)
				if err != nil {
					b.Fatal(err)
				}
			}
			b.StopTimer()
			checkGoSequenceProgram(b, program, files)
			b.ReportMetric(float64(files), "files/op")
			b.ReportMetric(float64(files*sequenceBenchmarkFuncsPerFile*3), "calls/op")
		})
	}
}

func goSequenceSources(b *testing.B, files int) []sequence.Source {
	b.Helper()
	root := b.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.test/seqbench\n\ngo 1.25\n"), 0o600); err != nil {
		b.Fatal(err)
	}
	sources := make([]sequence.Source, 0, files)
	for i := range files {
		var source strings.Builder
		source.WriteString("package seqbench\n\n")
		if i == 0 {
			source.WriteString("type Store interface {\n\tGet(int) int\n\tPut(int)\n}\n\n")
		}
		fmt.Fprintf(&source, "type impl%03d struct{ v int }\n\n", i)
		fmt.Fprintf(&source, "func (s *impl%03d) Get(k int) int { return s.v + k }\nfunc (s *impl%03d) Put(v int) { s.v = v }\n\n", i, i)
		for j := range sequenceBenchmarkFuncsPerFile {
			fmt.Fprintf(&source, "func f%03d_%02d(s Store, fn func(int) int) {\n\ts.Put(fn(s.Get(%d)))\n}\n\n", i, j, j)
		}
		path := filepath.Join(root, fmt.Sprintf("file%03d.go", i))
		content := []byte(source.String())
		if err := os.WriteFile(path, content, 0o600); err != nil {
			b.Fatal(err)
		}
		sources = append(sources, sequence.Source{Path: path, Root: root, Content: content})
	}
	return sources
}

func checkGoSequenceProgram(b *testing.B, program sequence.Program, files int) {
	b.Helper()
	for _, diagnostic := range program.Diagnostics {
		if diagnostic.Error {
			b.Fatalf("unexpected diagnostic: %s: %s", diagnostic.Code, diagnostic.Message)
		}
	}
	// Each function is a candidate for every function-value call; each
	// implementation method is a candidate for the matching interface call.
	if want := files * (2 + sequenceBenchmarkFuncsPerFile); len(program.Callables) != want {
		b.Fatalf("callables=%d, want %d", len(program.Callables), want)
	}
	interfaceCalls, functionCalls := 0, 0
	for _, callable := range program.Callables {
		for _, event := range callable.Body {
			switch event.Dispatch {
			case "interface":
				interfaceCalls++
				if len(event.Candidates) != files {
					b.Fatalf("%s candidates=%d, want %d", event.Label, len(event.Candidates), files)
				}
			case "function-value":
				functionCalls++
				if len(event.Candidates) != files {
					b.Fatalf("%s candidates=%d, want %d", event.Label, len(event.Candidates), files)
				}
			}
		}
	}
	if want := files * sequenceBenchmarkFuncsPerFile; interfaceCalls != 2*want || functionCalls != want {
		b.Fatalf("interface calls=%d function calls=%d, want %d and %d", interfaceCalls, functionCalls, 2*want, want)
	}
}
