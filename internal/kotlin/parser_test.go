package kotlin

import (
	"reflect"
	"strings"
	"testing"

	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/relations"
)

func parse(t *testing.T, source string) *model.SourceUnit {
	t.Helper()
	unit, err := ParseSource("Sample.kt", []byte(source))
	if err != nil {
		t.Fatalf("ParseSource: %v", err)
	}
	return unit
}

func typeNamed(t *testing.T, types []model.Type, qualified string) model.Type {
	t.Helper()
	for _, typ := range types {
		if typ.QualifiedName() == qualified {
			return typ
		}
	}
	t.Fatalf("type %s not found", qualified)
	return model.Type{}
}

func referenceNames(references []model.TypeReference) []string {
	var names []string
	for _, reference := range references {
		names = append(names, reference.Name)
	}
	return names
}

func TestParseDeclarationKinds(t *testing.T) {
	unit := parse(t, `@file:JvmName("Shapes")
package com.example.shapes

/** Shapes. */
sealed interface Shape { fun area(): Double }
abstract class Base
open class Open
data class Point(val x: Int, val y: Int)
value class Id(val raw: String)
enum class Color(val rgb: Int) { RED(1) { override fun toString() = "r" }, GREEN(2); fun hex() = "" }
annotation class Marker(val value: String)
object Registry
fun interface Callback { fun call() }
final class Closed
internal class Hidden
private class Secret
class Outer { companion object { const val MAX = 1 }; object Holder }
class Named { companion object Factory }
`)
	if unit.Package.Name != "com.example.shapes" {
		t.Fatalf("package = %q", unit.Package.Name)
	}
	cases := []struct {
		name        string
		kind        model.TypeKind
		stereotypes []string
		visibility  model.Visibility
		abstract    bool
		final       bool
		sealed      bool
	}{
		{"Shape", model.Interface, nil, model.Public, false, false, true},
		{"Base", model.Class, nil, model.Public, true, false, false},
		{"Open", model.Class, nil, model.Public, false, false, false},
		{"Point", model.Class, []string{"data"}, model.Public, false, false, false},
		{"Id", model.Class, []string{"value"}, model.Public, false, false, false},
		{"Color", model.Enum, nil, model.Public, false, false, false},
		{"Marker", model.Annotation, nil, model.Public, false, false, false},
		{"Registry", model.Class, []string{"object"}, model.Public, false, false, false},
		{"Callback", model.Interface, nil, model.Public, false, false, false},
		{"Closed", model.Class, nil, model.Public, false, true, false},
		{"Hidden", model.Class, nil, model.Package, false, false, false},
		{"Secret", model.Class, nil, model.Private, false, false, false},
		{"Outer.Companion", model.Class, []string{"companion"}, model.Public, false, false, false},
		{"Outer.Holder", model.Class, []string{"object"}, model.Public, false, false, false},
		{"Named.Factory", model.Class, []string{"companion"}, model.Public, false, false, false},
	}
	if len(unit.Types) != len(cases)+2 { // Outer and Named themselves.
		t.Fatalf("got %d types", len(unit.Types))
	}
	for _, tc := range cases {
		got := typeNamed(t, unit.Types, "com.example.shapes."+tc.name)
		if got.Kind != tc.kind || !reflect.DeepEqual(got.Stereotypes, tc.stereotypes) || got.Visibility != tc.visibility ||
			got.Abstract != tc.abstract || got.Final != tc.final || got.Sealed != tc.sealed {
			t.Errorf("%s = kind %s stereotypes %q visibility %s abstract %v final %v sealed %v", tc.name,
				got.Kind, got.Stereotypes, got.Visibility, got.Abstract, got.Final, got.Sealed)
		}
	}
	color := typeNamed(t, unit.Types, "com.example.shapes.Color")
	if !reflect.DeepEqual(color.EnumValues, []string{"RED", "GREEN"}) || len(color.Methods) != 2 || color.Methods[1].Name != "hex" {
		t.Fatalf("enum = values %q methods %+v", color.EnumValues, color.Methods)
	}
	if marker := typeNamed(t, unit.Types, "com.example.shapes.Marker"); len(marker.Methods) != 0 || len(marker.Fields) != 1 {
		t.Fatalf("annotation class members = %+v %+v", marker.Fields, marker.Methods)
	}
	if outer := typeNamed(t, unit.Types, "com.example.shapes.Outer.Companion"); len(outer.Fields) != 1 || outer.Fields[0].Static {
		t.Fatalf("companion members are object members, not static: %+v", outer.Fields)
	}
}

func TestParseMembersAndPrimaryConstructor(t *testing.T) {
	unit := parse(t, `package p

class Order<T : Comparable<T>>(
    @Inject val id: Long,
    private var items: MutableList<Item>,
    internal val owner: Customer?,
    protected vararg val tags: Tag,
    note: String,
) {
    val total: Int get() = 1
    lateinit var customer: Customer
    private val cache = mutableMapOf<String, Item>()
    val (a, b) = 1 to 2
    var name: String = ""
        private set

    protected open fun <R> map(transform: (T) -> R, vararg extra: Item): List<out R> = TODO()
    suspend fun load(callback: suspend (Item) -> Unit): Array<Item>? = null
    fun Item.describe(): String = ""
    private fun reset() {}
    constructor(id: Long) : this(id, mutableListOf(), null, note = "")

    // Local and anonymous classes are not members.
    fun build() { class Local; val x = object : Runnable { override fun run() {} } }
}

interface Repository<E> {
    val size: Int
    fun find(id: Long): E?
    fun count(): Int = 0
}

fun topLevel(): Order<Int> = TODO()
val topLevelProperty = 1
typealias Orders = List<Order<Int>>
`)
	if drawn := Finalize(unit.Types); len(drawn) != 2 {
		t.Fatalf("top-level functions, properties, aliases, local and anonymous classes must not be drawn types: %+v", drawn)
	}
	order := typeNamed(t, unit.Types, "p.Order")
	if order.TypeParameters != "<T : Comparable<T>>" || !reflect.DeepEqual(order.TypeParameterNames, []string{"T"}) {
		t.Fatalf("type parameters = %q %q", order.TypeParameters, order.TypeParameterNames)
	}
	type field struct {
		name, typ  string
		visibility model.Visibility
	}
	var fields []field
	for _, f := range order.Fields {
		fields = append(fields, field{f.Name, f.Type, f.Visibility})
	}
	wantFields := []field{
		{"id", "Long", model.Public},
		{"items", "MutableList<Item>", model.Private},
		{"owner", "Customer?", model.Package},
		{"tags", "Tag...", model.Protected},
		{"total", "Int", model.Public},
		{"customer", "Customer", model.Public},
		{"cache", "", model.Private},
		{"name", "String", model.Public},
	}
	if !reflect.DeepEqual(fields, wantFields) {
		t.Fatalf("fields =\n%+v\nwant\n%+v", fields, wantFields)
	}
	var signatures []string
	for _, m := range order.Methods {
		var parameters []string
		for _, p := range m.Parameters {
			parameters = append(parameters, p.Name+": "+p.Type)
		}
		signature := string(m.Visibility) + " " + m.Name + "(" + strings.Join(parameters, ", ") + ")"
		if m.Constructor {
			signature = "constructor " + signature
		} else if m.ReturnType != "" {
			signature += ": " + m.ReturnType
		}
		signatures = append(signatures, signature)
	}
	wantSignatures := []string{
		"constructor public Order(id: Long, items: MutableList<Item>, owner: Customer?, tags: Tag..., note: String)",
		"protected map(transform: (T) -> R, extra: Item...): List<out R>",
		"public load(callback: suspend (Item) -> Unit): Array<Item>?",
		"public describe(): String",
		"private reset()",
		"constructor public Order(id: Long)",
		"public build()",
	}
	if !reflect.DeepEqual(signatures, wantSignatures) {
		t.Fatalf("methods =\n%s\nwant\n%s", strings.Join(signatures, "\n"), strings.Join(wantSignatures, "\n"))
	}
	if names := order.Methods[1].TypeParameterNames; !reflect.DeepEqual(names, []string{"T", "R"}) {
		t.Fatalf("method type parameters = %q", names)
	}
	repository := typeNamed(t, unit.Types, "p.Repository")
	if !repository.Methods[0].Abstract || repository.Methods[1].Abstract {
		t.Fatalf("interface abstractness = %+v", repository.Methods)
	}
}

func TestParseSupertypes(t *testing.T) {
	unit := parse(t, `package p

interface Named : Comparable<Named>, java.io.Serializable
class A : Base(), Named, Iface<A>
class B(val x: Int) : Named, Other
object C : Named by Delegate, Base(1)
enum class D : Named { X }
class E : Base, Named {
    constructor() : super()
}
class F : Named { constructor(x: Int) }
`)
	cases := map[string][2][]string{
		"p.Named": {{"Comparable<Named>", "java.io.Serializable"}, nil},
		"p.A":     {{"Base"}, {"Named", "Iface<A>"}},
		"p.B":     {nil, {"Named", "Other"}},
		"p.C":     {{"Base"}, {"Named"}},
		"p.D":     {nil, {"Named"}},
		// Without a primary constructor a bare name may be the superclass.
		"p.E": {{"Base", "Named"}, nil},
		"p.F": {{"Named"}, nil},
	}
	for name, want := range cases {
		got := typeNamed(t, unit.Types, name)
		if !reflect.DeepEqual(referenceNames(got.Extends), want[0]) || !reflect.DeepEqual(referenceNames(got.Implements), want[1]) {
			t.Errorf("%s extends %q implements %q, want %q %q", name, referenceNames(got.Extends), referenceNames(got.Implements), want[0], want[1])
		}
	}

	// Finalize decides ambiguous names from analysed declarations only:
	// Named is an analysed interface, Base stays where the syntax put it.
	finalized := Finalize(unit.Types)
	e := typeNamed(t, finalized, "p.E")
	if !reflect.DeepEqual(referenceNames(e.Extends), []string{"Base"}) || !reflect.DeepEqual(referenceNames(e.Implements), []string{"Named"}) {
		t.Fatalf("finalized E extends %q implements %q", referenceNames(e.Extends), referenceNames(e.Implements))
	}
	if f := typeNamed(t, finalized, "p.F"); len(f.Extends) != 0 || !reflect.DeepEqual(referenceNames(f.Implements), []string{"Named"}) {
		t.Fatalf("finalized F extends %q implements %q", referenceNames(f.Extends), referenceNames(f.Implements))
	}
	for i := 1; i < len(finalized); i++ {
		if finalized[i-1].QualifiedName() > finalized[i].QualifiedName() {
			t.Fatal("Finalize must order types by qualified name")
		}
	}
}

func TestNestedAndInnerTypeParameterScope(t *testing.T) {
	unit := parse(t, `package p
class Outer<T> {
    inner class Inner { fun get(): T? = null }
    class Nested<U>
    companion object
}
`)
	if inner := typeNamed(t, unit.Types, "p.Outer.Inner"); !reflect.DeepEqual(inner.Enclosing, []string{"Outer"}) || !reflect.DeepEqual(inner.TypeParameterNames, []string{"T"}) {
		t.Fatalf("inner = %+v", inner)
	}
	if nested := typeNamed(t, unit.Types, "p.Outer.Nested"); !reflect.DeepEqual(nested.TypeParameterNames, []string{"U"}) {
		t.Fatalf("nested classes do not capture outer type parameters: %q", nested.TypeParameterNames)
	}
	if companion := typeNamed(t, unit.Types, "p.Outer.Companion"); len(companion.TypeParameterNames) != 0 {
		t.Fatalf("companion type parameters = %q", companion.TypeParameterNames)
	}
}

func TestImports(t *testing.T) {
	unit := parse(t, `package p
import a.b.C
import a.b.*
import a.b.D as E
import a.b.f
class X
`)
	var got []model.Import
	for _, imported := range unit.Imports {
		imported.Span = model.SourceSpan{}
		got = append(got, imported)
	}
	want := []model.Import{
		{Name: "a.b.C"}, {Name: "a.b", Wildcard: true}, {Name: "a.b.D", Alias: "E"}, {Name: "a.b.f"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("imports = %+v", got)
	}
	if unit.Imports[2].Span.Start.Line != 4 {
		t.Fatalf("import span = %+v", unit.Imports[2].Span)
	}
}

// Relations reuse the Java-style resolver; Kotlin adds aliased imports and
// nullable, collection and array multiplicities.
func TestRelationsResolveAliasesAndMultiplicities(t *testing.T) {
	var types []model.Type
	for path, source := range map[string]string{
		"model/User.kt":  "package model\nclass User\nclass Account\n",
		"other/User.kt":  "package other\nclass User\n",
		"app/Service.kt": "package app\nimport model.User as ModelUser\nimport other.*\nclass Service(val primary: ModelUser, val backup: User?, val all: List<ModelUser>, val many: Array<User>?, val raw: MutableMap<String, model.Account>, val callback: (User) -> Unit)\n",
	} {
		unit, err := ParseSource(path, []byte(source))
		if err != nil {
			t.Fatal(err)
		}
		types = append(types, unit.Types...)
	}
	analysis := relations.Analyze(relations.Input{Types: Finalize(types)}, false)
	got := map[string]string{}
	for _, r := range analysis.Relations {
		if r.Kind == relations.Field {
			got[r.Label] = r.To + " " + r.Multiplicity
		}
	}
	want := map[string]string{
		"primary":  "model.User 1",
		"backup":   "other.User 0..1",
		"all":      "model.User *",
		"many":     "other.User *",
		"raw":      "model.Account *",
		"callback": "other.User 1",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("field relations = %v, want %v", got, want)
	}
}

func TestCollectionImplementationsAndSequenceMultiplicity(t *testing.T) {
	unit := parse(t, `package p

class Item
class Sequence<T>
class Catalog(
    val concurrent: ConcurrentHashMap<String, Item>,
    val tree: java.util.TreeMap<String, Item>,
    val deque: kotlin.collections.ArrayDeque<Item>,
    val hashed: HashMap<String, Item>,
    val linked: LinkedHashMap<String, Item>,
    val identity: IdentityHashMap<Item, Int>,
    val weak: java.util.WeakHashMap<String, Item>,
    val set: HashSet<Item>,
    val ordered: LinkedHashSet<Item>,
    val list: ArrayList<Item>,
    val sequence: kotlin.sequences.Sequence<Item>,
    val namesake: Sequence<Item>,
)
`)
	got := map[string]string{}
	for _, r := range relations.Analyze(relations.Input{Types: Finalize(unit.Types)}, false).Relations {
		if r.Kind == relations.Field {
			got[r.Label+" "+r.To] = r.Multiplicity
		}
	}
	want := map[string]string{"namesake p.Sequence": "*"}
	for _, field := range []string{"concurrent", "tree", "deque", "hashed", "linked", "identity", "weak", "set", "ordered", "list", "sequence", "namesake"} {
		want[field+" p.Item"] = "*"
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("field multiplicities = %v, want %v", got, want)
	}
}

// A body sees the member types its supertypes declare or inherit, before
// imports and enclosing types' inherited ones; a type's header does not see
// its own inherited members. Annotations inside a type name no type.
func TestRelationsResolveInheritedMemberTypes(t *testing.T) {
	var types []model.Type
	for path, source := range map[string]string{
		"core/Table.kt": `package core
open class Table { inner class PrimaryKey; enum class Version { V4 } }
abstract class Provider { data class DataType(val name: String); interface Marker }
annotation class Unsafe
class Loop1 : Loop2()
open class Loop2 : Loop1()
`,
		"vendor/H2.kt": `package vendor
import core.Provider
import core.Table
import core.Unsafe
import other.Version
class Alias : Table() {
    val key: PrimaryKey? = null
    val version: Version = Version.V4
    class Nested { val key: PrimaryKey? = null }
}
object H2 : Provider(), Marker {
    val types: Set<DataType> = emptySet()
    val boxed: List<@Unsafe DataType> = emptyList()
}
class Cycle : core.Loop1() { val missing: Missing? = null }
`,
	} {
		unit, err := ParseSource(path, []byte(source))
		if err != nil {
			t.Fatal(err)
		}
		types = append(types, unit.Types...)
	}
	analysis := relations.Analyze(relations.Input{Types: Finalize(types)}, true)
	got := map[string]bool{}
	for _, r := range analysis.Relations {
		got[r.From+"|"+r.Label+"|"+r.To] = true
	}
	for _, want := range []string{
		"vendor.Alias|key|core.Table.PrimaryKey",
		"vendor.Alias|version|core.Table.Version",
		"vendor.Alias.Nested|key|core.Table.PrimaryKey",
		"vendor.H2|types|core.Provider.DataType",
		"vendor.H2|boxed|core.Provider.DataType",
	} {
		if !got[want] {
			t.Errorf("missing relation %s in %v", want, got)
		}
	}
	if got["vendor.H2|boxed|core.Unsafe"] {
		t.Error("an annotation inside a type became a relation")
	}
	var unresolved []string
	for _, diagnostic := range analysis.Diagnostics {
		if diagnostic.Status == relations.StatusUnresolved && diagnostic.Reference != "Set" && diagnostic.Reference != "List" {
			unresolved = append(unresolved, diagnostic.From+"|"+diagnostic.Reference)
		}
	}
	if want := []string{"vendor.Cycle|Missing", "vendor.H2|Marker"}; !reflect.DeepEqual(unresolved, want) {
		t.Errorf("unresolved = %q, want %q", unresolved, want)
	}
}

// Type aliases are recorded, so references to them can be told from
// unresolved ones, but never drawn; an actual typealias implements its
// expect class, which stays the declared type.
func TestTypeAliasesAreRecordedButNotDrawn(t *testing.T) {
	unit := parse(t, "package p\ninternal typealias Condition<T> = Pair<T, Int>\nactual typealias Platform = String\nclass Join(val condition: Condition<Int>)\n")
	var kinds []string
	for _, typ := range unit.Types {
		kinds = append(kinds, typ.QualifiedName()+" "+string(typ.Kind)+" "+string(typ.Visibility))
	}
	if want := []string{"p.Condition alias package", "p.Join class public"}; !reflect.DeepEqual(kinds, want) {
		t.Fatalf("types = %q, want %q", kinds, want)
	}
	if finalized := Finalize(unit.Types); len(finalized) != 1 || finalized[0].Name != "Join" {
		t.Fatalf("finalized = %+v", finalized)
	}
}

func TestExpectAndActualDeclarationsAreOneType(t *testing.T) {
	var units []*model.SourceUnit
	for _, file := range [][2]string{
		{"common/Platform.kt", "package p\nopen class Base\ninterface Named\nexpect class Platform : Base, Named { fun name(): String }\n"},
		{"jvm/Platform.kt", "package p\nactual class Platform : Base(), Named { actual fun name(): String = \"jvm\"\n  val jvmOnly: Int = 1\n}\n"},
		{"js/Platform.kt", "package p\nactual class Platform : Base(), Named { actual fun name(): String = \"js\" }\nclass User(val platform: Platform)\n"},
	} {
		unit, err := ParseSource(file[0], []byte(file[1]))
		if err != nil {
			t.Fatal(err)
		}
		units = append(units, unit)
	}
	var types []model.Type
	for _, unit := range units {
		types = append(types, unit.Types...)
	}
	finalized := Finalize(types)
	var names []string
	for _, typ := range finalized {
		names = append(names, typ.QualifiedName())
	}
	if want := []string{"p.Base", "p.Named", "p.Platform", "p.User"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("types = %q, want %q", names, want)
	}
	platform := typeNamed(t, finalized, "p.Platform")
	if platform.Source != "common/Platform.kt" || len(platform.Methods) != 1 || len(platform.Fields) != 1 ||
		!reflect.DeepEqual(referenceNames(platform.Extends), []string{"Base"}) ||
		!reflect.DeepEqual(referenceNames(platform.Implements), []string{"Named"}) {
		t.Fatalf("merged Platform = %+v", platform)
	}
	if len(units[1].Types[0].Fields) != 1 || len(units[0].Types[2].Fields) != 0 {
		t.Fatal("Finalize modified a canonical source unit")
	}
	analysis := relations.Analyze(relations.Input{Types: finalized}, false)
	var edges []string
	for _, relation := range analysis.Relations {
		if relation.From == "p.Platform" || relation.To == "p.Platform" && relation.Kind == relations.Field {
			edges = append(edges, relation.From+" -"+string(relation.Kind)+"-> "+relation.To)
		}
	}
	want := []string{"p.Platform -inheritance-> p.Base", "p.Platform -implementation-> p.Named", "p.User -field-> p.Platform"}
	if !reflect.DeepEqual(edges, want) {
		t.Fatalf("edges = %q, want %q", edges, want)
	}
}

func TestSyntaxErrorAndPackageRecovery(t *testing.T) {
	source := []byte("// header\n@file:JvmName(\"X\")\npackage com.example.broken\n\nclass Broken {\n    fun missing( {\n}\n")
	unit, err := ParseSource("Broken.kt", source)
	if err == nil || !strings.Contains(err.Error(), "Kotlin syntax error at line") {
		t.Fatalf("err = %v", err)
	}
	if len(unit.Diagnostics) != 1 || unit.Diagnostics[0].Code != "syntax-error" || len(unit.Types) != 0 {
		t.Fatalf("unit = %+v", unit)
	}
	if got := RecoverDeclaredPackage(source); got != "com.example.broken" {
		t.Fatalf("recovered package = %q", got)
	}
	for _, broken := range []string{"class A\npackage late\n", "package a.\nclass A\n", "package a\npackage b\n"} {
		if got := RecoverDeclaredPackage([]byte(broken)); got != "" {
			t.Errorf("RecoverDeclaredPackage(%q) = %q", broken, got)
		}
	}
}

func TestParseIsDeterministicAndContentOnly(t *testing.T) {
	source := []byte("package p\nclass A(val b: B) : C()\nclass B\nopen class C\n")
	first, err := ParseSource("one/A.kt", source)
	if err != nil {
		t.Fatal(err)
	}
	second, err := ParseSource("two/A.kt", source)
	if err != nil {
		t.Fatal(err)
	}
	second.RebindPath(first.Path)
	if !reflect.DeepEqual(first, second) {
		t.Fatal("parsing depends on more than source content")
	}
}
