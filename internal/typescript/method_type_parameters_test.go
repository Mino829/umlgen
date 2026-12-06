package typescript

import "testing"

func TestMethodTypeParametersAreKeptForDisplay(t *testing.T) {
	unit := parse(t, "/p/src/repo.ts", `export class Repo {
  find<T extends ObjectLiteral>(id: string): Promise<T> { return null as any; }
  plain(): void {}
}`)
	got := map[string]string{}
	for _, method := range typeNamed(t, unit, "Repo").Methods {
		got[method.Name] = method.TypeParameters
	}
	if got["find"] != "<T extends ObjectLiteral>" || got["plain"] != "" {
		t.Fatalf("type parameters = %q", got)
	}
}
