package csharp

import "testing"

func TestMethodTypeParametersAreKeptForDisplay(t *testing.T) {
	unit := parse(t, "Mapper.cs", `namespace Demo;
public class Mapper
{
    public TOut Map<TIn, TOut>(TIn input) where TOut : new() => default;
    public void Plain() { }
}`)
	got := map[string]string{}
	for _, method := range find(t, unit.Types, "Demo.Mapper").Methods {
		got[method.Name] = method.TypeParameters
	}
	if got["Map"] != "<TIn, TOut>" || got["Plain"] != "" {
		t.Fatalf("type parameters = %q", got)
	}
}
