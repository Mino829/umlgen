package typescript

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"unicode"

	"github.com/Mino829/umlgen/internal/model"
)

func parse(t *testing.T, path, source string) *model.SourceUnit {
	t.Helper()
	unit, err := ParseSource(path, []byte(source))
	if err != nil {
		t.Fatalf("ParseSource(%s): %v", path, err)
	}
	return unit
}

func typeNamed(t *testing.T, unit *model.SourceUnit, name string) model.Type {
	t.Helper()
	for _, typ := range unit.Types {
		if strings.Join(append(append([]string(nil), typ.Enclosing...), typ.Name), ".") == name {
			return typ
		}
	}
	t.Fatalf("type %s not found in %+v", name, unit.Types)
	return model.Type{}
}

func TestParseClassDeclarations(t *testing.T) {
	unit := parse(t, "/p/src/user.ts", `
import { Base } from './base';
export abstract class Entity<ID = string> {
  protected constructor(public readonly id: ID) {}
  abstract validate(): boolean;
  protected abstract audit(at: Date): void;
}
export class User<T extends Base> extends Entity<string> implements Named, ns.Auditable {
  private readonly name: string;
  address?: Address;
  roles: Role[] = [];
  static count = 0;
  #secret = '';
  handler = (e: Event) => {};
  constructor(private repo: Repo, public readonly alias?: string, plain: number, override readonly kind: Kind) { super(''); }
  get label(): string { return ''; }
  load<K>(id: K, ...rest: Item[]): Promise<User<T> | undefined> { return null as any; }
  find(id: string): User;
  find(id: number): User;
  find(id: any): User { return this; }
  static create(): User<Base> { return new User(); }
}
class Hidden {}
`)
	entity := typeNamed(t, unit, "Entity")
	if entity.Kind != model.Class || !entity.Abstract || entity.Visibility != model.Public || entity.TypeParameters != "<ID = string>" ||
		!reflect.DeepEqual(entity.TypeParameterNames, []string{"ID"}) {
		t.Fatalf("Entity = %+v", entity)
	}
	if len(entity.Methods) != 3 || !entity.Methods[0].Constructor || entity.Methods[0].Name != "Entity" ||
		entity.Methods[0].Visibility != model.Protected || !entity.Methods[1].Abstract || entity.Methods[2].Visibility != model.Protected {
		t.Fatalf("Entity methods = %+v", entity.Methods)
	}
	if len(entity.Fields) != 1 || entity.Fields[0] != (model.Field{Name: "id", Type: "ID", Visibility: model.Public, Readonly: true, Source: "/p/src/user.ts", Line: 4}) {
		t.Fatalf("Entity parameter property = %+v", entity.Fields)
	}

	user := typeNamed(t, unit, "User")
	if len(user.Extends) != 1 || user.Extends[0].Name != "Entity<string>" || len(user.Implements) != 2 ||
		user.Implements[0].Name != "Named" || user.Implements[1].Name != "ns.Auditable" {
		t.Fatalf("User parents = %+v / %+v", user.Extends, user.Implements)
	}
	fields := map[string]model.Field{}
	var order []string
	for _, field := range user.Fields {
		fields[field.Name] = field
		order = append(order, field.Name)
	}
	wantOrder := []string{"name", "address", "roles", "count", "#secret", "repo", "alias", "kind"}
	if !reflect.DeepEqual(order, wantOrder) {
		t.Fatalf("User fields = %v, want %v", order, wantOrder)
	}
	for name, want := range map[string]struct {
		typ        string
		visibility model.Visibility
		static     bool
	}{
		"name":    {"string", model.Private, false},
		"address": {"Address | undefined", model.Public, false},
		"roles":   {"Role[]", model.Public, false},
		"count":   {"", model.Public, true},
		"#secret": {"", model.Private, false},
		"repo":    {"Repo", model.Private, false},
		"alias":   {"string | undefined", model.Public, false},
		"kind":    {"Kind", model.Public, false},
	} {
		if got := fields[name]; got.Type != want.typ || got.Visibility != want.visibility || got.Static != want.static {
			t.Errorf("field %s = %+v, want %+v", name, got, want)
		}
	}
	var methods []string
	for _, method := range user.Methods {
		var parameters []string
		for _, parameter := range method.Parameters {
			parameters = append(parameters, parameter.Name+":"+parameter.Type)
		}
		methods = append(methods, method.Name+"("+strings.Join(parameters, ",")+")"+method.ReturnType)
	}
	wantMethods := []string{
		"handler(e:Event)",
		"User(repo:Repo,alias:string | undefined,plain:number,kind:Kind)",
		"label()string",
		"load(id:K,rest:Item[])Promise<User<T> | undefined>",
		"find(id:string)User",
		"find(id:number)User",
		"create()User<Base>",
	}
	if !reflect.DeepEqual(methods, wantMethods) {
		t.Fatalf("User methods = %q\nwant %q", methods, wantMethods)
	}
	load := user.Methods[3]
	if !reflect.DeepEqual(load.TypeParameterNames, []string{"T", "K"}) || !user.Methods[6].Static {
		t.Fatalf("method scopes/static = %+v", user.Methods)
	}
	if hidden := typeNamed(t, unit, "Hidden"); hidden.Visibility != model.Package {
		t.Fatalf("non-exported class visibility = %s, want package", hidden.Visibility)
	}
}

func TestParseInterfacesEnumsAliasesAndNamespaces(t *testing.T) {
	unit := parse(t, "/p/types.ts", `
export interface Repository<T> extends Reader<T>, Writer<T> {
  readonly size: number;
  owner?: User | undefined;
  find(id: string): T;
  [key: string]: unknown;
}
export enum Color { Red, Green = 2, "Blue" }
export const enum Flag { On }
type UserAlias = User;
type Generic = Box<User>;
type Shape = { id: string };
type Either = A | B;
namespace Outer.Inner { export class Deep {} interface Local {} }
declare class Ambient { x: number }
declare module 'augmented' { class Ignored {} }
declare global { interface Window {} }
export default class {}
`)
	repository := typeNamed(t, unit, "Repository")
	if repository.Kind != model.Interface || len(repository.Extends) != 2 || repository.Extends[1].Name != "Writer<T>" {
		t.Fatalf("Repository = %+v", repository)
	}
	if len(repository.Fields) != 3 || repository.Fields[1].Type != "User | undefined" || repository.Fields[0].Visibility != model.Public {
		t.Fatalf("Repository fields = %+v", repository.Fields)
	}
	if len(repository.Methods) != 1 || !repository.Methods[0].Abstract || repository.Methods[0].Visibility != model.Public {
		t.Fatalf("Repository methods = %+v", repository.Methods)
	}
	if color := typeNamed(t, unit, "Color"); color.Kind != model.Enum || !reflect.DeepEqual(color.EnumValues, []string{"Red", "Green", "Blue"}) {
		t.Fatalf("Color = %+v", color)
	}
	typeNamed(t, unit, "Flag")
	for name, target := range map[string]string{"UserAlias": "User", "Generic": "Box<User>", "Shape": "", "Either": ""} {
		alias := typeNamed(t, unit, name)
		got := ""
		if len(alias.Extends) == 1 {
			got = alias.Extends[0].Name
		}
		if alias.Kind != model.Alias || got != target {
			t.Errorf("alias %s = %+v, want target %q", name, alias, target)
		}
	}
	deep := typeNamed(t, unit, "Outer.Inner.Deep")
	if deep.Visibility != model.Public || typeNamed(t, unit, "Outer.Inner.Local").Visibility != model.Package {
		t.Fatalf("namespace members = %+v", unit.Types)
	}
	typeNamed(t, unit, "Ambient")
	for _, typ := range unit.Types {
		if typ.Name == "Ignored" || typ.Name == "Window" {
			t.Fatalf("augmentation declaration %s was modelled", typ.Name)
		}
	}
	var codes []string
	for _, diagnostic := range unit.Diagnostics {
		codes = append(codes, diagnostic.Code)
	}
	want := []string{"unsupported-module-augmentation", "unsupported-global-augmentation", "unsupported-anonymous-declaration"}
	if !reflect.DeepEqual(codes, want) {
		t.Fatalf("diagnostics = %v, want %v", codes, want)
	}
}

func TestParseImportsAndExports(t *testing.T) {
	unit := parse(t, "/p/index.ts", `
import Def, { A, B as C, default as D } from './x';
import * as ns from '../y';
import type { T } from '@scope/pkg/sub';
import './side';
import fs = require('fs');
export * from './z';
export * as zz from './zz';
export { E, F as G } from './e';
export { Local as Other, H };
export default Local;
export class Local {}
export default class Named {}
`)
	type entry struct {
		Name, Alias, Symbol string
		Wildcard, Export    bool
	}
	var got []entry
	for _, imported := range unit.Imports {
		got = append(got, entry{imported.Name, imported.Alias, imported.Symbol, imported.Wildcard, imported.Export})
	}
	want := []entry{
		{"./x", "Def", "default", false, false},
		{"./x", "A", "A", false, false},
		{"./x", "C", "B", false, false},
		{"./x", "D", "default", false, false},
		{"../y", "ns", "", true, false},
		{"@scope/pkg/sub", "T", "T", false, false},
		{"./side", "", "", false, false},
		{"fs", "fs", "", true, false},
		{"./z", "", "", true, true},
		{"./zz", "zz", "", true, true},
		{"./e", "E", "E", false, true},
		{"./e", "G", "F", false, true},
		{"", "Other", "Local", false, true},
		{"", "H", "H", false, true},
		{"", "default", "Local", false, true},
		{"", "default", "Named", false, true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("imports =\n%+v\nwant\n%+v", got, want)
	}
	if unit.Imports[1].Span != unit.Imports[0].Span || unit.Imports[1].Span.Start.Line != 2 {
		t.Fatalf("bindings of one declaration must share its span: %+v", unit.Imports[:2])
	}
	for _, typ := range unit.Types {
		if len(typ.Imports) != len(unit.Imports) {
			t.Fatalf("type %s does not share file imports", typ.Name)
		}
	}
}

func TestParseTSXAndSyntaxErrors(t *testing.T) {
	unit := parse(t, "/p/App.tsx", `
interface Props { title: string }
export class App extends React.Component<Props> {
  render() { return <div title={this.props.title}>{1}</div>; }
}
`)
	app := typeNamed(t, unit, "App")
	if len(app.Extends) != 1 || app.Extends[0].Name != "React.Component<Props>" {
		t.Fatalf("App = %+v", app)
	}
	unit, err := ParseSource("/p/bad.ts", []byte("export class {\n"))
	if err == nil || !strings.Contains(err.Error(), "TypeScript syntax error at line 1") ||
		len(unit.Diagnostics) != 1 || unit.Diagnostics[0].Code != "syntax-error" {
		t.Fatalf("syntax error = %v, diagnostics %+v", err, unit.Diagnostics)
	}
	if _, err := ParseSource("/p/generic.ts", []byte("const x = <T,>(v: T) => v;\n")); err != nil {
		t.Fatalf(".ts arrow generic: %v", err)
	}
}

// TypeScript 5.0's type-only star exports read as export *; the same text in
// strings and comments, and every position, stays as written.
func TestParseTypeOnlyStarExports(t *testing.T) {
	unit := parse(t, "/p/index.ts", `// export type * from './comment';
export type * from './model';
export /* c */ type
  * as M from './model';
export class Holder { text: "export type * from './x'" }
`)
	var got []string
	for _, imported := range unit.Imports {
		got = append(got, fmt.Sprintf("%s %q %t %t line %d", imported.Name, imported.Alias, imported.Wildcard, imported.Export, imported.Span.Start.Line))
	}
	want := []string{`./model "" true true line 2`, `./model "M" true true line 3`}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("imports = %q, want %q", got, want)
	}
	if holder := typeNamed(t, unit, "Holder"); holder.Line != 5 || holder.Fields[0].Type != `"export type * from './x'"` {
		t.Fatalf("Holder = %+v", holder)
	}
}

// TypeScript 4.7's variance modifiers and 4.9's accessor after another
// modifier, which the grammar does not know, keep the file parsing; type
// parameters and properties named in, out or accessor, strings, and line
// numbers stay as written. Displayed type parameters omit comments.
func TestParseVarianceAndAccessorModifiers(t *testing.T) {
	unit := parse(t, "/p/a.ts", `export class Box<in out T, /* c */ out U extends Map<in, out> = Item> { item: Item; }
export interface Sink<in T> { put<in out V>(value: V): T; }
export type Source<out T> = () => T;
export class Named<in, out extends Item, in out> { text: "class X<in out T> { static accessor y: Y }" }
export abstract class Shape {
  abstract accessor size: number;
  static accessor count = 1;
  protected static override accessor item?: Item;
  static accessor #secret: string;
  static accessor = 2;
  abstract accessor?: Item;
  accessor plain: Item;
}
`)
	for _, want := range []struct{ name, parameters string }{
		{"Box", "<in out T, out U extends Map<in, out> = Item>"},
		{"Sink", "<in T>"},
		{"Source", "<out T>"},
		{"Named", "<in, out extends Item, in out>"},
	} {
		if got := typeNamed(t, unit, want.name).TypeParameters; got != want.parameters {
			t.Errorf("%s type parameters = %q, want %q", want.name, got, want.parameters)
		}
	}
	if got := typeNamed(t, unit, "Box").TypeParameterNames; !reflect.DeepEqual(got, []string{"T", "U"}) {
		t.Errorf("Box type parameter names = %q", got)
	}
	if got := typeNamed(t, unit, "Named").TypeParameterNames; !reflect.DeepEqual(got, []string{"in", "out", "out"}) {
		t.Errorf("Named type parameter names = %q", got)
	}
	if got := typeNamed(t, unit, "Sink").Methods[0].TypeParameterNames; !reflect.DeepEqual(got, []string{"T", "V"}) {
		t.Errorf("Sink.put type parameter names = %q", got)
	}
	if named := typeNamed(t, unit, "Named"); named.Fields[0].Type != `"class X<in out T> { static accessor y: Y }"` {
		t.Errorf("Named fields = %+v", named.Fields)
	}
	shape := typeNamed(t, unit, "Shape")
	var got []string
	for _, field := range shape.Fields {
		got = append(got, fmt.Sprintf("%s %s %s static=%t line %d", field.Visibility, field.Name, field.Type, field.Static, field.Line))
	}
	want := []string{
		"public size number static=false line 6",
		"public count  static=true line 7",
		"protected item Item | undefined static=true line 8",
		"private #secret string static=true line 9",
		"public accessor  static=true line 10",
		"public accessor Item | undefined static=false line 11",
		"public plain Item static=false line 12",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Shape fields = %q, want %q", got, want)
	}
}

// A member named accessor without a modifier is a property or method, not the
// TypeScript 4.9 keyword, whatever follows its name.
func TestParseMembersNamedAccessor(t *testing.T) {
	unit := parse(t, "/p/a.ts", `export class Item {}
export class Plain {
  accessor: Item;
  other: Item
  accessor?: Item;
  accessor!: Item;
  accessor = new Item();
  accessor() { const accessor = "accessor"; return accessor; }
  accessor<T>(value: T): Item { return new Item(); }
  accessor size: number;
  label = "accessor: x";
}
`)
	plain := typeNamed(t, unit, "Plain")
	var got []string
	for _, field := range plain.Fields {
		got = append(got, fmt.Sprintf("%s:%s@%d", field.Name, field.Type, field.Line))
	}
	for _, method := range plain.Methods {
		got = append(got, fmt.Sprintf("%s()%s@%d", method.Name, method.ReturnType, method.Line))
	}
	want := []string{
		"accessor:Item@3", "other:Item@4", "accessor:Item | undefined@5", "accessor:Item@6", "accessor:@7",
		"size:number@10", "label:@11", "accessor()@8", "accessor()Item@9",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Plain members = %q, want %q", got, want)
	}
	// The grammar's recovery can split a class body over error nodes.
	unit = parse(t, "/p/b.ts", "export class Pair {\n  accessor: Item;\n  accessor<T>(v: T): Item { return new Item(); }\n}\n")
	if pair := typeNamed(t, unit, "Pair"); len(pair.Fields) != 1 || pair.Fields[0].Name != "accessor" || len(pair.Methods) != 1 || pair.Methods[0].Name != "accessor" {
		t.Fatalf("Pair = %+v", pair)
	}
}

// Parameter names of function types, tuple labels, type predicate subjects
// and mapped type keys are not type references.
func TestAnnotationReferenceTextMasksBoundNames(t *testing.T) {
	unit := parse(t, "/p/a.ts", `export interface I {
  call: (http: Http, ...rest: Rest[]) => Out;
  make: new (opt?: Opt) => Made;
  keys: { [P in keyof Src as `+"`get${P}`"+`]: Src[P] };
  pair: [first: First, second?: Second];
  is(value: unknown): value is Pred;
  asserts(value: unknown): asserts value;
}`)
	i := typeNamed(t, unit, "I")
	words := func(text string) string {
		return strings.Join(strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) }), " ")
	}
	for _, test := range []struct{ text, want string }{
		{i.Fields[0].TypeReferenceText, "Http Rest Out"},
		{i.Fields[1].TypeReferenceText, "new Opt Made"},
		{i.Fields[2].TypeReferenceText, "in keyof Src as"},
		{i.Fields[3].TypeReferenceText, "First Second"},
		{i.Methods[0].ReturnReferenceText, "is Pred"},
		{i.Methods[1].ReturnReferenceText, "asserts"},
	} {
		if got := words(test.text); got != test.want {
			t.Errorf("reference text %q has words %q, want %q", test.text, got, test.want)
		}
	}
	if i.Methods[0].ReturnType != "value is Pred" {
		t.Fatalf("displayed predicate = %q", i.Methods[0].ReturnType)
	}
}

func TestMultilineTypeAnnotations(t *testing.T) {
	unit := parse(t, "/p/types.ts", `
interface Example {
    load(): Promise<{
        database: string // no explicit separator
        nested: {
            a: First,
            b: Second
            c: Third;
        }
        version: string
    }>;
    choice?:
        | First
        | Second;
    callback: (
        input: First,
        other: Second, // trailing comma
    ) => Third;
    literal: "| First, )";
}
`)
	example := typeNamed(t, unit, "Example")
	if got, want := example.Methods[0].ReturnType, "Promise<{ database: string; nested: { a: First, b: Second; c: Third; }; version: string }>"; got != want {
		t.Errorf("load return type = %q, want %q", got, want)
	}
	want := map[string]string{
		"choice":   "First | Second | undefined",
		"callback": "( input: First, other: Second ) => Third",
		"literal":  `"| First, )"`,
	}
	for _, field := range example.Fields {
		if field.Type != want[field.Name] {
			t.Errorf("%s type = %q, want %q", field.Name, field.Type, want[field.Name])
		}
		delete(want, field.Name)
	}
	if len(want) != 0 {
		t.Errorf("missing fields: %v", want)
	}
}

func TestFinalizeDropsAliasesAndSorts(t *testing.T) {
	types := []model.Type{
		{Module: "p/b", Name: "B", Kind: model.Class},
		{Module: "p/a", Name: "Alias", Kind: model.Alias},
		{Module: "p/a", Name: "A", Kind: model.Interface},
	}
	got := Finalize(types)
	if len(got) != 2 || got[0].Name != "A" || got[1].Name != "B" || types[1].Name != "Alias" {
		t.Fatalf("Finalize = %+v (input %+v)", got, types)
	}
}

func TestEnumValuesAreMembersOnly(t *testing.T) {
	unit := parse(t, "color.ts", `export enum Color {
  // leading comment
  Red, /* inline */ Green = 2,
  'quoted' = "q", // trailing
  /** documented */
  Blue,
}`)
	if got, want := typeNamed(t, unit, "Color").EnumValues, []string{"Red", "Green", "quoted", "Blue"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("enum values = %q, want %q", got, want)
	}
}

func TestDeclarationMergingYieldsOneType(t *testing.T) {
	unit := parse(t, "/p/src/a.ts", `
export interface Emitter extends Listener { on(name: string): void }
export class Emitter extends Base { emit(): void {} }
export class Repo<T> { find(): T { return null as any } }
export interface Repo<T> extends Store { size: number }
export interface Opts { a: number; shared: string }
export interface Opts { b: Base; shared: string }
export namespace NS { export interface Inner { x: number } }
export namespace NS { export interface Inner { y: Base } }
export enum Color { Red }
export enum Color { Blue = 2 }
`)
	var names []string
	for _, typ := range unit.Types {
		names = append(names, strings.Join(append(append([]string(nil), typ.Enclosing...), typ.Name), "."))
	}
	if want := []string{"Color", "Emitter", "NS.Inner", "Opts", "Repo"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("types = %q, want %q", names, want)
	}
	refs := func(references []model.TypeReference) (names []string) {
		for _, reference := range references {
			names = append(names, reference.Name)
		}
		return names
	}
	// An interface merged into a class, before or after it: the class extends
	// its own base and implements the interface's supertypes and members.
	for _, name := range []string{"Emitter", "Repo"} {
		merged := typeNamed(t, unit, name)
		if merged.Kind != model.Class || merged.Abstract {
			t.Errorf("%s = %+v; want a concrete class", name, merged)
		}
		for _, method := range merged.Methods {
			if method.Abstract {
				t.Errorf("%s.%s is abstract in a class", name, method.Name)
			}
		}
	}
	emitter := typeNamed(t, unit, "Emitter")
	if got := refs(emitter.Extends); !reflect.DeepEqual(got, []string{"Base"}) {
		t.Errorf("Emitter extends %q", got)
	}
	if got := refs(emitter.Implements); !reflect.DeepEqual(got, []string{"Listener"}) {
		t.Errorf("Emitter implements %q", got)
	}
	if len(emitter.Methods) != 2 || emitter.Line != 2 {
		t.Errorf("Emitter = %+v; want both methods at its first declaration", emitter)
	}
	repo := typeNamed(t, unit, "Repo")
	if got := refs(repo.Implements); repo.TypeParameters != "<T>" || len(repo.Fields) != 1 || !reflect.DeepEqual(got, []string{"Store"}) {
		t.Errorf("Repo = %+v", repo)
	}
	var fields []string
	for _, field := range typeNamed(t, unit, "Opts").Fields {
		fields = append(fields, field.Name)
	}
	if want := []string{"a", "shared", "b"}; !reflect.DeepEqual(fields, want) {
		t.Errorf("Opts fields = %q, want %q", fields, want)
	}
	if inner := typeNamed(t, unit, "NS.Inner"); len(inner.Fields) != 2 {
		t.Errorf("NS.Inner = %+v", inner)
	}
	if got := typeNamed(t, unit, "Color").EnumValues; !reflect.DeepEqual(got, []string{"Red", "Blue"}) {
		t.Errorf("Color values = %q", got)
	}
}

// Every readonly member records Readonly: index signatures, including one
// whose static modifier the grammar cannot parse, ordinary properties and
// parameter properties.
func TestParseReadonlyMembers(t *testing.T) {
	unit := parse(t, "/p/a.ts", `export class Foo {}
export class Bar {}
export class C {
  static readonly [k: string]: Foo;
  [i: number]: Bar;
  readonly name: Foo;
  label: Bar;
  constructor(readonly id: Foo, private count: Bar) {}
}
export interface I { readonly item: Foo; other: Bar }
`)
	var got []string
	for _, name := range []string{"C", "I"} {
		for _, field := range typeNamed(t, unit, name).Fields {
			got = append(got, fmt.Sprintf("%s.%s static=%t readonly=%t index=%t", name, field.Name, field.Static, field.Readonly, field.IndexSignature))
		}
	}
	want := []string{
		"C.[k: string] static=true readonly=true index=true",
		"C.[i: number] static=false readonly=false index=true",
		"C.name static=false readonly=true index=false",
		"C.label static=false readonly=false index=false",
		"C.id static=false readonly=true index=false",
		"C.count static=false readonly=false index=false",
		"I.item static=false readonly=true index=false",
		"I.other static=false readonly=false index=false",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("fields = %q, want %q", got, want)
	}
	unit = parse(t, "/p/b.ts", "class C { static readonly [k: string]: Foo; [i: number]: Bar }")
	got = nil
	for _, field := range typeNamed(t, unit, "C").Fields {
		got = append(got, fmt.Sprintf("%s: %s static=%t readonly=%t", field.Name, field.Type, field.Static, field.Readonly))
	}
	if want := []string{"[k: string]: Foo static=true readonly=true", "[i: number]: Bar static=false readonly=false"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("one-line fields = %q, want %q", got, want)
	}
}
