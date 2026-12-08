package sequence

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestSelectCanonicalEntriesAndAmbiguity(t *testing.T) {
	program := Program{Callables: []Callable{
		{ID: "root::p.Service.run(string)", Selector: "p.Service.run(string)", Qualified: "p.Service.run", Name: "run"},
		{ID: "root::p.Service.run(int)", Selector: "p.Service.run(int)", Qualified: "p.Service.run", Name: "run"},
		{ID: "root::p.main()", Selector: "p.main()", Qualified: "p.main", Name: "main"},
	}}
	before := append([]Callable(nil), program.Callables...)
	for _, selector := range []string{"root::p.Service.run(int)", "p.Service.run(int)", "main", "p.main"} {
		entry, err := Select(program, selector)
		if err != nil || entry.ID == "" {
			t.Fatalf("selector %q: entry=%v err=%v", selector, entry.ID, err)
		}
	}
	for _, selector := range []string{"run", "p.Service.run"} {
		_, err := Select(program, selector)
		if !errors.Is(err, ErrAmbiguousEntry) {
			t.Fatalf("selector %q must report ambiguity: %v", selector, err)
		}
		message := err.Error()
		first := strings.Index(message, program.Callables[1].ID)
		second := strings.Index(message, program.Callables[0].ID)
		if first < 0 || second <= first {
			t.Fatalf("canonical candidates must be present in sorted order: %s", message)
		}
	}
	if !reflect.DeepEqual(before, program.Callables) {
		t.Fatal("selection reordered or mutated the analyzed program")
	}
}

func TestSelectModuleLocalPath(t *testing.T) {
	program := Program{Callables: []Callable{
		{ID: "r::m/a.Checkout.run()", Selector: "m/a.Checkout.run()", Qualified: "m/a.Checkout.run", Local: "Checkout.run", Name: "run"},
		{ID: "r::m/b.Checkout.run()", Selector: "m/b.Checkout.run()", Qualified: "m/b.Checkout.run", Local: "Checkout.run", Name: "run"},
		{ID: "r::m/a.Checkout.stop()", Selector: "m/a.Checkout.stop()", Qualified: "m/a.Checkout.stop", Local: "Checkout.stop", Name: "stop"},
	}}
	entry, err := Select(program, "Checkout.stop")
	if err != nil || entry.ID != "r::m/a.Checkout.stop()" {
		t.Fatalf("a unique module-local path selects its callable: entry=%q err=%v", entry.ID, err)
	}
	if _, err := Select(program, "Checkout.run"); !errors.Is(err, ErrAmbiguousEntry) || !strings.Contains(err.Error(), "m/a.Checkout.run()") || !strings.Contains(err.Error(), "m/b.Checkout.run()") {
		t.Fatalf("the same path in two modules is ambiguous and lists both: %v", err)
	}
	if entry, err := Select(program, "m/b.Checkout.run"); err != nil || entry.ID != "r::m/b.Checkout.run()" {
		t.Fatalf("the qualified name wins over the local path: entry=%q err=%v", entry.ID, err)
	}
}

func TestSelectQualifiedTail(t *testing.T) {
	program := Program{Language: "go", Callables: []Callable{
		{ID: "r::github.com/gin-gonic/gin.(*Engine).Run()", Selector: "github.com/gin-gonic/gin.(*Engine).Run()", Qualified: "github.com/gin-gonic/gin.(*Engine).Run", Name: "Run"},
		{ID: "r::github.com/gin-gonic/gin.(Engine).Stop()", Selector: "github.com/gin-gonic/gin.(Engine).Stop()", Qualified: "github.com/gin-gonic/gin.(Engine).Stop", Name: "Stop"},
		{ID: "r::github.com/gin-gonic/gin.(*Box[T]).Get()", Selector: "github.com/gin-gonic/gin.(*Box[T]).Get()", Qualified: "github.com/gin-gonic/gin.(*Box[T]).Get", Name: "Get"},
		{ID: "r::github.com/x/render.(*Engine).Run()", Selector: "github.com/x/render.(*Engine).Run()", Qualified: "github.com/x/render.(*Engine).Run", Name: "Run"},
		{ID: "r::seqshop.app.main()", Selector: "seqshop.app.main()", Qualified: "seqshop.app.main", Name: "main"},
		{ID: "r::seqshop.xapp.boot()", Selector: "seqshop.xapp.boot()", Qualified: "seqshop.xapp.boot", Name: "boot"},
	}}
	for _, tc := range []struct {
		selector string
		want     int
	}{
		{"gin.Engine.Run", 0}, {"gin.(*Engine).Run", 0}, {"gin.(Engine).Run", 0}, {"gin-gonic/gin.(Engine).Run", 0},
		{"github.com/gin-gonic/gin.Engine.Run", 0}, {"render.Engine.Run", 3},
		{"Engine.Stop", 1}, {"(*Engine).Stop", 1}, {"(Engine).Stop", 1},
		{"Box.Get", 2}, {"(*Box[T]).Get", 2}, {"app.main", 4},
	} {
		selector, want := tc.selector, program.Callables[tc.want].ID
		if entry, err := Select(program, selector); err != nil || entry.ID != want {
			t.Errorf("selector %q: entry=%q err=%v, want %q", selector, entry.ID, err, want)
		}
	}
	for _, selector := range []string{"Engine.Run", "(*Engine).Run"} {
		_, err := Select(program, selector)
		if !errors.Is(err, ErrAmbiguousEntry) || !strings.Contains(err.Error(), program.Callables[0].ID) || !strings.Contains(err.Error(), program.Callables[3].ID) {
			t.Errorf("tail %q matching two callables must be ambiguous with both candidates: %v", selector, err)
		}
	}
	// Tails align with separators; signatures and context selectors keep
	// their exact meaning.
	for _, selector := range []string{"pp.main", "ngine.Run", "Engine.Run()", "r::Engine.Run", "r::app.main()", "app.boot"} {
		if entry, err := Select(program, selector); err == nil || errors.Is(err, ErrAmbiguousEntry) {
			t.Errorf("selector %q must not be found: entry=%q err=%v", selector, entry.ID, err)
		}
	}
}

func TestSelectLocalNameDoesNotHideTail(t *testing.T) {
	program := Program{Callables: []Callable{
		{ID: "r::a.Outer.run()", Selector: "a.Outer.run()", Qualified: "a.Outer.run", Local: "Outer.run", Name: "run"},
		{ID: "r::b.Nest.Outer.run()", Selector: "b.Nest.Outer.run()", Qualified: "b.Nest.Outer.run", Local: "Nest.Outer.run", Name: "run"},
		{ID: "r::a.Holder.value()", Selector: "a.Holder.value()", Qualified: "a.Holder.value", Local: "Holder.value.lazy", Name: "value"},
	}}
	_, err := Select(program, "Outer.run")
	if !errors.Is(err, ErrAmbiguousEntry) || !strings.Contains(err.Error(), program.Callables[0].ID) || !strings.Contains(err.Error(), program.Callables[1].ID) {
		t.Errorf("a local name shared as another canonical tail must be ambiguous: %v", err)
	}
	if entry, err := Select(program, "Holder.value.lazy"); err != nil || entry.ID != program.Callables[2].ID {
		t.Errorf("local-only alias: entry=%q err=%v", entry.ID, err)
	}
}

func TestSelectExactSimpleNameKeepsPrecedenceOverTail(t *testing.T) {
	quoted := Callable{ID: `r::amb/m.Shop."Checkout.check"()`, Selector: `amb/m.Shop."Checkout.check"()`, Qualified: `amb/m.Shop."Checkout.check"`, Local: `Shop."Checkout.check"`, Name: "Checkout.check"}
	nested := Callable{ID: "r::amb/m.Nested.Checkout.check()", Selector: "amb/m.Nested.Checkout.check()", Qualified: "amb/m.Nested.Checkout.check", Local: "Nested.Checkout.check", Name: "check"}
	program := Program{Language: "typescript", Callables: []Callable{quoted, nested}}
	if entry, err := Select(program, "Checkout.check"); err != nil || entry.ID != quoted.ID {
		t.Errorf("an exact simple name must not gain tail candidates: entry=%q err=%v, want %q", entry.ID, err, quoted.ID)
	}
}

func TestSelectExplicitReceiverRequiresMethod(t *testing.T) {
	function := Callable{ID: "r::example.com/app/worker.Run()", Selector: "example.com/app/worker.Run()", Qualified: "example.com/app/worker.Run", Name: "Run"}
	method := Callable{ID: "r::example.com/app.(*worker).Run()", Selector: "example.com/app.(*worker).Run()", Qualified: "example.com/app.(*worker).Run", Name: "Run"}
	for _, selector := range []string{"(*worker).Run", "(worker).Run"} {
		if entry, err := Select(Program{Language: "go", Callables: []Callable{function, method}}, selector); err != nil || entry.ID != method.ID {
			t.Errorf("selector %q with a method: entry=%q err=%v, want %q", selector, entry.ID, err, method.ID)
		}
		if entry, err := Select(Program{Language: "go", Callables: []Callable{function}}, selector); err == nil || errors.Is(err, ErrAmbiguousEntry) {
			t.Errorf("selector %q must not match a package function: entry=%q err=%v", selector, entry.ID, err)
		}
	}
	if _, err := Select(Program{Language: "go", Callables: []Callable{function, method}}, "worker.Run"); !errors.Is(err, ErrAmbiguousEntry) {
		t.Errorf("a receiver-less tail matches both: %v", err)
	}
}

func TestSelectReceiverSyntaxIsGoOnly(t *testing.T) {
	method := Callable{ID: "r::amb/Checkout.Checkout.check()", Selector: "amb/Checkout.Checkout.check()", Qualified: "amb/Checkout.Checkout.check", Local: "Checkout.check", Name: "check"}
	file := Callable{ID: "r::amb/(Checkout).check()", Selector: "amb/(Checkout).check()", Qualified: "amb/(Checkout).check", Local: "check", Name: "check"}
	program := Program{Language: "typescript", Callables: []Callable{method, file}}
	if entry, err := Select(program, "Checkout.check"); err != nil || entry.ID != method.ID {
		t.Errorf("a parenthesized TypeScript path segment is not a receiver: entry=%q err=%v, want %q", entry.ID, err, method.ID)
	}
	if entry, err := Select(program, "(*Checkout).check"); err == nil || errors.Is(err, ErrAmbiguousEntry) {
		t.Errorf("Go receiver syntax must not select outside Go: entry=%q err=%v", entry.ID, err)
	}
}

func TestSelectMissingAndDuplicateEntries(t *testing.T) {
	for _, selector := range []string{"", "missing", "p.Main.run()"} {
		program := Program{Callables: []Callable{{ID: "z::p.run()", Name: "run"}, {ID: "a::p.run()", Name: "run"}}}
		_, err := Select(program, selector)
		if err == nil || errors.Is(err, ErrAmbiguousEntry) {
			t.Fatalf("missing selector %q must not become an ambiguous success: %v", selector, err)
		}
		if strings.Index(err.Error(), "a::p.run()") > strings.Index(err.Error(), "z::p.run()") {
			t.Fatalf("missing-entry candidates are not sorted: %v", err)
		}
	}
	_, err := Select(Program{Callables: []Callable{{ID: "same"}, {ID: "same"}}}, "same")
	if !errors.Is(err, ErrAmbiguousEntry) {
		t.Fatalf("duplicate canonical IDs must not silently overwrite: %v", err)
	}
}
