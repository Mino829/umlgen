package python

import "testing"

func TestMethodTypeParametersAreKeptForDisplay(t *testing.T) {
	unit := parse(t, "class Box:\n    def wrap[T](self, value: T) -> list[T]: ...\n    def first[T: int, U](self, value: T) -> T: ...\n    def plain(self) -> None: ...\n")
	got := map[string]string{}
	for _, method := range typeNamed(t, unit, "Box").Methods {
		got[method.Name] = method.TypeParameters
	}
	if got["wrap"] != "[T]" || got["first"] != "[T: int, U]" || got["plain"] != "" {
		t.Fatalf("type parameters = %q", got)
	}
}
