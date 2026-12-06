package java

import "testing"

func TestMethodTypeParametersAreKeptForDisplay(t *testing.T) {
	unit, err := ParseSource("Factory.java", []byte(`package sample;
public class Factory {
    public <T> TypeAdapter<T> create(Gson gson, TypeToken<T> type) { return null; }
    <T extends Comparable<T>, U> void sort(java.util.List<T> items) {}
    void plain() {}
}`))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, method := range unit.Types[0].Methods {
		got[method.Name] = method.TypeParameters
	}
	want := map[string]string{"create": "<T>", "sort": "<T extends Comparable<T>, U>", "plain": ""}
	for name, parameters := range want {
		if got[name] != parameters {
			t.Errorf("%s type parameters = %q, want %q", name, got[name], parameters)
		}
	}
}
