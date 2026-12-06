package kotlin

import "testing"

func TestMethodTypeParametersAreKeptForDisplay(t *testing.T) {
	unit := parse(t, "package p\nclass Box {\n    fun <T> wrap(value: T): List<T> = listOf(value)\n    fun plain() {}\n}\n")
	got := map[string]string{}
	for _, method := range typeNamed(t, unit.Types, "p.Box").Methods {
		got[method.Name] = method.TypeParameters
	}
	if got["wrap"] != "<T>" || got["plain"] != "" {
		t.Fatalf("type parameters = %q", got)
	}
}
