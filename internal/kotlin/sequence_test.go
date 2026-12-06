package kotlin

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/Mino829/umlgen/internal/sequence"
)

func analyzeKotlin(t *testing.T, files map[string]string) sequence.Program {
	t.Helper()
	paths := make([]string, 0, len(files))
	for path := range files {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	var sources []sequence.Source
	for _, path := range paths {
		sources = append(sources, sequence.Source{Path: path, Root: "r", Content: []byte(files[path])})
	}
	program, err := AnalyzeSequence(context.Background(), sources)
	if err != nil {
		t.Fatal(err)
	}
	return program
}

func byLocal(t *testing.T, p sequence.Program, local string) sequence.Callable {
	t.Helper()
	var found []sequence.Callable
	for _, c := range p.Callables {
		if c.Local == local {
			found = append(found, c)
		}
	}
	if len(found) != 1 {
		var all []string
		for _, c := range p.Callables {
			all = append(all, c.Local)
		}
		t.Fatalf("want one callable %q, found %d among %v", local, len(found), all)
	}
	return found[0]
}

func flatten(events []sequence.Event) []sequence.Event {
	var out []sequence.Event
	for _, e := range events {
		out = append(out, e)
		out = append(out, flatten(e.Children)...)
		out = append(out, flatten(e.Else)...)
		for _, b := range e.Branches {
			out = append(out, flatten(b.Events)...)
		}
	}
	return out
}

// callNamed returns the only message event whose label is label.
func callNamed(t *testing.T, events []sequence.Event, label string) sequence.Event {
	t.Helper()
	var found []sequence.Event
	for _, e := range flatten(events) {
		if (e.Kind == sequence.Call || e.Kind == sequence.Async) && e.Label == label {
			found = append(found, e)
		}
	}
	if len(found) != 1 {
		t.Fatalf("want one call %q, found %d in %+v", label, len(found), flatten(events))
	}
	return found[0]
}

func kindsOf(events []sequence.Event) []string {
	var kinds []string
	for _, e := range events {
		kinds = append(kinds, string(e.Kind)+":"+e.Label)
	}
	return kinds
}

func requireBinding(t *testing.T, e sequence.Event, dispatch, target string, candidates ...string) {
	t.Helper()
	if e.Dispatch != dispatch || !strings.HasSuffix(e.Target, target) || target == "" && e.Target != "" {
		t.Errorf("%q: dispatch=%s target=%s evidence=%q, want %s %s", e.Label, e.Dispatch, e.Target, e.Evidence, dispatch, target)
	}
	if len(e.Candidates) != len(candidates) {
		t.Errorf("%q: candidates=%v, want %v", e.Label, e.Candidates, candidates)
		return
	}
	for i, c := range candidates {
		if !strings.HasSuffix(e.Candidates[i], c) {
			t.Errorf("%q: candidates=%v, want %v", e.Label, e.Candidates, candidates)
		}
	}
}

func TestKotlinSequenceMemberDispatch(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

interface Store {
    fun save()
}

open class Base {
    open fun hook() {}
    fun fixed() {}
    private fun secret() {}
    abstract class Never
}

open class Mid : Base() {
    final override fun hook() {}
}

class Leaf : Base() {
    override fun hook() {
        super.hook()
    }
}

class Disk : Store {
    override fun save() {}
}

object Cache {
    fun clear() {}
}

class Use(val store: Store, val base: Base) {
    fun run(mid: Mid) {
        base.hook()
        base.fixed()
        mid.hook()
        store.save()
        Base().hook()
        Cache.clear()
        val anonymous = object : Store {
            override fun save() {}
        }
    }
}
`})
	body := byLocal(t, p, "Use.run").Body
	if got := strings.Join(kindsOf(body), " | "); got != "call:Base.hook | call:Base.fixed | call:Mid.hook | call:Store.save | call:Base.constructor | call:Base.hook | call:Cache.clear | call:Use.run/object@40:25.init" {
		t.Fatalf("events: %s", got)
	}
	requireBinding(t, body[0], "virtual", "", "p.Base.hook()", "p.Leaf.hook()", "p.Mid.hook()")
	requireBinding(t, body[1], "direct", "p.Base.fixed()")
	requireBinding(t, body[2], "direct", "p.Mid.hook()")
	requireBinding(t, body[3], "interface", "", "p.Disk.save()", "p.Use.run/object@40:25.save()")
	// The runtime class of a constructor call is exact.
	requireBinding(t, body[5], "direct", "p.Base.hook()")
	requireBinding(t, body[6], "direct", "p.Cache.clear()")
	requireBinding(t, callNamed(t, byLocal(t, p, "Leaf.hook").Body, "Base.hook"), "direct", "p.Base.hook()")
}

func TestKotlinSequenceExtensionsAndInfix(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

import java.io.File

open class Shape
class Circle : Shape()
class Named {
    fun label() {}
}

fun Shape.area() {}
fun Named.label() {}
fun File.slurp() {}
infix fun Circle.join(other: Circle) {}
fun Circle.plain(other: Circle) {}

fun use(shape: Shape, circle: Circle, file: File, named: Named, unknown: Any) {
    shape.area()
    circle.area()
    file.slurp()
    named.label()
    circle join circle
    circle plain circle
}
`})
	body := byLocal(t, p, "use").Body
	if len(body) != 6 {
		t.Fatalf("events: %v", kindsOf(body))
	}
	requireBinding(t, body[0], "direct", "p.area(this Shape)")
	// Circle is final and declares no area, so the extension is the only body.
	requireBinding(t, body[1], "direct", "p.area(this Shape)")
	requireBinding(t, body[2], "direct", "p.slurp(this File)")
	// A member always beats an extension.
	requireBinding(t, body[3], "direct", "p.Named.label()")
	requireBinding(t, body[4], "direct", "p.join(this Circle,Circle)")
	// Infix call syntax needs the infix modifier.
	requireBinding(t, body[5], "unresolved", "")
}

func TestKotlinSequenceOverloadsAndFunctionValues(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

class Box

fun put(value: Int) {}
fun put(value: String, flag: Boolean = false) {}
fun many(vararg values: Int) {}
fun many(first: String) {}
fun block(action: () -> Unit) {}
fun named(a: Int, b: Int = 0) {}
fun named(c: String) {}

fun use(callback: (Int) -> Unit) {
    put(1)
    put("x", flag = true)
    many(1, 2, 3)
    block { put(2) }
    named(b = 1, a = 2)
    callback(1)
    val fixed = { put(3) }
    fixed()
    var changing = { put(4) }
    changing()
}
`})
	body := byLocal(t, p, "use").Body
	var puts []sequence.Event
	for _, e := range body {
		if e.Label == "put" {
			puts = append(puts, e)
		}
	}
	if len(puts) != 2 || !strings.HasSuffix(puts[0].Target, "p.put(Int)") || !strings.HasSuffix(puts[1].Target, "p.put(String,Boolean)") {
		t.Fatalf("overloads by literal and named argument: %+v", puts)
	}
	requireBinding(t, callNamed(t, body, "many"), "direct", "p.many(Int...)")
	block := callNamed(t, body, "block")
	if !strings.Contains(block.Evidence, "p.use/lambda@") {
		t.Errorf("lambda arguments must be listed in evidence: %q", block.Evidence)
	}
	requireBinding(t, callNamed(t, body, "named"), "direct", "p.named(Int,Int)")
	requireBinding(t, callNamed(t, body, "callback"), "function-value", "")
	requireBinding(t, callNamed(t, body, "use/lambda@20:17"), "direct", "p.use/lambda@20:17()")
	requireBinding(t, callNamed(t, body, "changing"), "function-value", "")
}

func TestKotlinSequenceOperatorsPropertiesAndConstructors(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

import kotlin.properties.Delegates

class Money(val cents: Int) {
    operator fun plus(other: Money): Money = this
    operator fun get(index: Int): Int = cents
    operator fun iterator(): Iterator<Int> = listOf(cents).iterator()
}

open class Base(val id: Int) {
    init {
        setup()
    }
    open val title: String
        get() = describe()
    private fun setup() {}
    private fun describe(): String = ""
}

class Account : Base {
    val first = load()
    val cached by lazy { load() }
    var observed: Int by Delegates.observable(0) { _, _, _ -> }

    init {
        ready()
    }

    constructor(id: Int) : super(id) {
        done()
    }

    constructor() : this(0)

    private fun load(): Int = 1
    private fun ready() {}
    private fun done() {}
}

fun use(a: Money, b: Money, account: Account, base: Base) {
    a + b
    1 + 2
    a[0]
    for (cent in a) {}
    account.cached
    account.observed
    base.title
    Account()
}
`})
	body := byLocal(t, p, "use").Body
	requireBinding(t, callNamed(t, body, "Money.plus"), "direct", "p.Money.plus(Money)")
	requireBinding(t, callNamed(t, body, "Money.get"), "direct", "p.Money.get(Int)")
	requireBinding(t, callNamed(t, body, "Money.iterator"), "direct", "p.Money.iterator()")
	if got := len(flatten(body)); got != 7 {
		t.Errorf("built-in + must produce no event: %v", kindsOf(flatten(body)))
	}
	requireBinding(t, callNamed(t, body, "Account.cached"), "lazy", "", "p.Account.cached.lazy()")
	requireBinding(t, callNamed(t, body, "Account.observed"), "delegate", "")
	requireBinding(t, callNamed(t, body, "Base.title.get"), "virtual", "", "p.Base.title.get()")
	requireBinding(t, callNamed(t, body, "Account.constructor"), "direct", "p.Account.constructor()")

	// Without a primary constructor every super(...) constructor runs the
	// initializers in declaration order, then its own block.
	var ctor sequence.Callable
	for _, c := range p.Callables {
		if c.Selector == "p.Account.constructor(Int)" {
			ctor = c
		}
	}
	if got := strings.Join(kindsOf(ctor.Body), " | "); got != "call:Base.constructor | call:Account.load | call:Delegates.observable | call:Account.ready | call:Account.done" {
		t.Errorf("secondary constructor order: %s", got)
	}
	if got := strings.Join(kindsOf(byLocal(t, p, "Base.constructor").Body), " | "); got != "call:Base.setup" {
		t.Errorf("primary constructor body: %s", got)
	}
}

func TestKotlinSequenceCoroutines(t *testing.T) {
	source := `package p

%s

class Work {
    suspend fun load() {}
    fun plain() {}

    suspend fun run(scope: CoroutineScope) {
        load()
        scope.launch { plain() }
        withContext(ctx) { plain() }
        delay(1)
    }
}
`
	with := analyzeKotlin(t, map[string]string{"a.kt": strings.Replace(source, "%s", "import kotlinx.coroutines.*", 1)})
	body := byLocal(t, with, "Work.run").Body
	load := callNamed(t, body, "Work.load")
	if load.Dispatch != "direct" || !load.Await {
		t.Errorf("a direct suspend call is awaited and expands: %+v", load)
	}
	launch := callNamed(t, body, "launch")
	if launch.Kind != sequence.Async || launch.Dispatch != "direct" || !strings.Contains(launch.Target, "Work.run/lambda@") {
		t.Errorf("launch must be an async message to its lambda: %+v", launch)
	}
	if got := strings.Join(kindsOf(body), " | "); got != "call:Work.load | async:launch | call:withContext | call:Work.plain | call:delay" {
		t.Errorf("withContext runs its lambda inline once: %s", got)
	}
	without := analyzeKotlin(t, map[string]string{"a.kt": strings.Replace(source, "%s", "import other.CoroutineScope", 1)})
	body = byLocal(t, without, "Work.run").Body
	if slices.ContainsFunc(flatten(body), func(e sequence.Event) bool { return e.Kind == sequence.Async || e.Await && e.Label != "Work.load" }) {
		t.Errorf("without a kotlinx import nothing is a coroutine builder: %v", kindsOf(flatten(body)))
	}
}

func TestKotlinSequenceScopeFunctionsAndImplicitReceivers(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

import java.lang.StringBuilder

class Item {
    fun touch() {}
}

class Host {
    fun helper() {}

    fun use(item: Item?, builder: StringBuilder, xs: List<Int>) {
        item?.let { it.touch() }
        Item().apply { touch() }
        builder.apply { helper() }
        xs.forEach { helper() }
        repeat(3) { helper() }
    }
}

class Shadow {
    fun let(block: () -> Unit) {}

    fun use() {
        let { }
    }
}
`})
	body := byLocal(t, p, "Host.use").Body
	if got := strings.Join(kindsOf(body), " | "); !strings.HasPrefix(got, "opt:?. only when the receiver is not null | call:Item.constructor | call:Item.touch | call:builder.apply") {
		t.Errorf("scope functions: %s", got)
	}
	if e := callNamed(t, body[0].Children, "Item.touch"); e.Dispatch != "direct" {
		t.Errorf("it is typed by the receiver: %+v", e)
	}
	// The external StringBuilder may declare a member apply, which wins
	// over the stdlib function, so its lambda is a separate callable.
	if e := callNamed(t, body, "builder.apply"); e.Dispatch != "external" || !strings.Contains(e.Evidence, "lambda@") {
		t.Errorf("apply on an external receiver: %+v", e)
	}
	loops := 0
	for _, e := range body {
		if e.Kind == sequence.Loop {
			loops++
			if e.Children[0].Label != "Host.helper" {
				t.Errorf("loop body: %+v", e.Children)
			}
		}
	}
	if loops != 2 {
		t.Errorf("forEach and repeat are loops: %s", kindsOf(body))
	}
	requireBinding(t, callNamed(t, byLocal(t, p, "Shadow.use").Body, "Shadow.let"), "direct", "p.Shadow.let(() -> Unit)")
}

func TestKotlinSequenceControlFlow(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

fun a(): Boolean = true
fun b() {}
fun c() {}

fun use(x: Int, y: Int?) {
    when (x) {
        1 -> b()
        else -> c()
    }
    when {
        a() -> b()
    }
    do {
        b()
    } while (a())
    y ?: c()
    if (a() || a()) throw IllegalStateException()
    run {
        b()
        return@run
    }
    c()
}
`})
	body := byLocal(t, p, "use").Body
	got := kindsOf(body)
	want := []string{"alt:when (x)", "alt:when", "loop:do-while a()", "opt:?: right operand only when the left is null", "call:a", "opt:short-circuit || right operand", "opt:if a() || a()", "call:b", "note:return@run leaves only the inlined lambda", "call:c"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
	if !body[0].Exhaustive || body[1].Exhaustive {
		t.Errorf("when is exhaustive only with else: %v %v", body[0].Exhaustive, body[1].Exhaustive)
	}
	if body[6].Children[len(body[6].Children)-1].Kind != sequence.Return {
		t.Errorf("throw ends its region: %+v", body[6].Children)
	}
}

func TestKotlinSequenceExternalSupertypeAndExpectActual(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{
		"a.kt": `package p

fun helper() {}

class View : android.view.View() {
    fun draw() {
        helper()
    }
}

expect fun platform(): String

fun use() {
    platform()
}
`,
		"b.kt": "package p\n\nactual fun platform(): String = \"jvm\"\n",
	})
	requireBinding(t, callNamed(t, byLocal(t, p, "View.draw").Body, "helper"), "unresolved", "", "p.helper()")
	requireBinding(t, callNamed(t, byLocal(t, p, "use").Body, "platform"), "unresolved", "", "p.platform()")
}

func TestKotlinSequenceIdentityAndRobustness(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{
		"a.kt":      "package p\r\n\r\nclass `Odd Name` {\r\n    fun ünï(x: Int, vararg y: String) {}\r\n}\r\n\r\nfun Int.twice() = this\r\n\r\nfun run() {}\r\n",
		"b.kt":      "package p\n\nfun run() {}\n",
		"broken.kt": "package p\n\nclass Broken {\n    fun f( {\n}\n",
	})
	member := byLocal(t, p, "`Odd Name`.ünï")
	if member.Selector != "p.`Odd Name`.ünï(Int,String...)" || member.Span.Start.Line != 4 || member.Participant != "p.`Odd Name`" {
		t.Errorf("identity: %+v", member)
	}
	extension := byLocal(t, p, "Int.twice")
	if extension.Selector != "p.twice(this Int)" || extension.Qualified != "p.twice" || extension.Participant != "p (top level)" {
		t.Errorf("extension identity: %+v", extension)
	}
	var ids []string
	for _, c := range p.Callables {
		if c.Name == "run" {
			ids = append(ids, c.ID)
		}
	}
	sort.Strings(ids)
	if len(ids) != 2 || ids[0] != "r::p.run()" || ids[1] != "r::p.run()@b.kt:11" {
		t.Errorf("duplicate selectors get a located ID: %v", ids)
	}
	if len(p.Diagnostics) != 1 || p.Diagnostics[0].Code != "syntax-error" || !p.Diagnostics[0].Error || p.Diagnostics[0].File != "broken.kt" {
		t.Errorf("diagnostics: %+v", p.Diagnostics)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := AnalyzeSequence(ctx, []sequence.Source{{Path: "a.kt", Content: []byte("fun f() {}")}}); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled analysis: %v", err)
	}
}

// TestKotlinSequenceSurvivesUnusualSyntax lowers constructs the fixtures do
// not use; analysis must finish without panicking.
func TestKotlinSequenceSurvivesUnusualSyntax(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

typealias Fn = suspend Int.() -> Unit

class Generic<T : Comparable<T>>(val items: MutableList<T>) {
    operator fun invoke(block: Generic<T>.() -> Unit) = block()
    operator fun contains(item: T): Boolean = items.contains(item)
    operator fun plusAssign(item: T) { items += item }
    fun <R> fold(initial: R, op: (R, T) -> R): R = items.fold(initial, op)
}

fun <T : Comparable<T>> use(g: Generic<T>, item: T, f: Fn) {
    g { fold(0) { acc, _ -> acc + 1 } }
    if (item in g) g += item
    val x = when (val y = g.items.size) {
        0 -> "none"
        in 1..2 -> "few"
        else -> "many"
    }
    val z = try { g.items.first() } catch (e: Exception) { null } finally { }
    label@ while (true) {
        break@label
    }
    val anonymous = fun(n: Int): Int { return n }
    anonymous(1)
    g.items.map(::println)
    this?.let { }
    (g)()
    -item.hashCode()
    g.items[0] = item
    "${'$'}{x}" + "${z ?: ""}"
}
`})
	if len(p.Diagnostics) != 0 {
		t.Fatalf("unexpected diagnostics: %+v", p.Diagnostics)
	}
	body := byLocal(t, p, "use").Body
	requireBinding(t, callNamed(t, body, "Generic.invoke"), "direct", "p.Generic.invoke(Generic<T>.() -> Unit)")
	requireBinding(t, callNamed(t, body, "Generic.contains"), "direct", "p.Generic.contains(T)")
	requireBinding(t, callNamed(t, body, "Generic.plusAssign"), "direct", "p.Generic.plusAssign(T)")
}

// lambdaOf returns the only callable whose Local starts with prefix.
func lambdaOf(t *testing.T, p sequence.Program, prefix string) sequence.Callable {
	t.Helper()
	var found []sequence.Callable
	for _, c := range p.Callables {
		if strings.HasPrefix(c.Local, prefix) {
			found = append(found, c)
		}
	}
	if len(found) != 1 {
		t.Fatalf("want one callable with prefix %q, found %d", prefix, len(found))
	}
	return found[0]
}

func TestKotlinSequenceFactoriesShareTheConstructorOverloadSet(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

class Box(val n: Int)

fun Box(s: String): Box = Box(1)

open class Base(val n: Int)

fun Base(n: Int): Base = TODO()

class Child : Base(2)

class Widget {
    fun go() {}
}

class Gadget {
    fun go() {}
}

fun Widget(s: String): Gadget = Gadget()

val made = Widget("x")

fun use() {
    Box(2)
    Box("y")
    made.go()
}
`})
	requireBinding(t, callNamed(t, byLocal(t, p, "Box").Body, "Box.constructor"), "direct", "p.Box.constructor(Int)")
	body := byLocal(t, p, "use").Body
	requireBinding(t, callNamed(t, body, "Box.constructor"), "direct", "p.Box.constructor(Int)")
	requireBinding(t, callNamed(t, body, "Box"), "direct", "p.Box(String)")
	// The initializer calls the factory, which returns a Gadget.
	requireBinding(t, callNamed(t, body, "Gadget.go"), "direct", "p.Gadget.go()")
	// Superclass delegation runs a constructor, never a factory.
	requireBinding(t, callNamed(t, byLocal(t, p, "Child.constructor").Body, "Base.constructor"), "direct", "p.Base.constructor(Int)")
}

func TestKotlinSequenceReassignedVarKeepsDeclaredType(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

open class Animal {
    open fun speak() {}
}

class Dog : Animal() {
    final override fun speak() {}
}

fun pets() {
    var a: Animal = Dog()
    a = Animal()
    a.speak()
}
`})
	requireBinding(t, callNamed(t, byLocal(t, p, "pets").Body, "Animal.speak"), "virtual", "", "p.Animal.speak()", "p.Dog.speak()")
}

func TestKotlinSequenceOverloadsSurviveLookupAndGenericOverrides(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

class Sink {
    fun put(vararg x: Int) {}
    fun put(x: Int) {}
    fun put(x: String) {}
}

interface Source<T> {
    fun send(item: T)
}

class StringSource : Source<String> {
    override fun send(item: String) {}
}

fun f(s: Sink, src: StringSource) {
    s.put(1)
    s.put("a")
    src.send("x")
}
`})
	body := byLocal(t, p, "f").Body
	if len(body) != 3 {
		t.Fatalf("events: %v", kindsOf(body))
	}
	requireBinding(t, body[0], "unresolved", "", "p.Sink.put(Int)", "p.Sink.put(Int...)")
	requireBinding(t, body[1], "direct", "p.Sink.put(String)")
	requireBinding(t, body[2], "direct", "p.StringSource.send(String)")
}

func TestKotlinSequenceInapplicableMemberYieldsToExtension(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

class Item {
    fun show(text: String) {}
}

fun Item.show(n: Int) {}

fun pick(value: Int) {}
fun pick(value: String, flag: Boolean = false) {}

fun g(item: Item) {
    item.show(1)
    item.show("a")
    pick(value = 3)
}
`})
	body := byLocal(t, p, "g").Body
	if len(body) != 3 {
		t.Fatalf("events: %v", kindsOf(body))
	}
	// The extension applies, but the inapplicable member of the name makes
	// the gate keep both as candidates.
	requireBinding(t, body[0], "unresolved", "", "p.Item.show(String)", "p.show(this Item,Int)")
	requireBinding(t, body[1], "direct", "p.Item.show(String)")
	requireBinding(t, body[2], "direct", "p.pick(Int)")
}

func TestKotlinSequenceExtensionImportsAndTiers(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{
		"lib.kt": "package lib\n\nclass Item\n\nfun Item.render() {}\n\nfun String.paint() {}\n",
		"a.kt": `package p

import lib.Item
import lib.render as draw
import lib.paint

class Canvas

fun Canvas.paint() {}

fun h(item: Item, canvas: Canvas) {
    item.draw()
    canvas.paint()
}
`,
	})
	body := byLocal(t, p, "h").Body
	requireBinding(t, callNamed(t, body, "Item.render"), "direct", "lib.render(this Item)")
	// The imported String.paint does not apply, so the same-package tier does.
	requireBinding(t, callNamed(t, body, "Canvas.paint"), "direct", "p.paint(this Canvas)")
}

func TestKotlinSequenceTypedLambdaGetsDeclaredReceiver(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

class Scope {
    fun work() {}
}

fun work() {}

class Holder {
    val action: Scope.() -> Unit = { work() }
}

fun k() {
    val block: Scope.() -> Unit = { work() }
    Scope().block()
}
`})
	requireBinding(t, callNamed(t, lambdaOf(t, p, "k/lambda@").Body, "Scope.work"), "direct", "p.Scope.work()")
	requireBinding(t, callNamed(t, byLocal(t, p, "Holder.action.lambda").Body, "Scope.work"), "direct", "p.Scope.work()")
}

func TestKotlinSequenceCompanionShadowsScopeFunction(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

class Runner {
    fun effect() {}

    fun go() {
        run { effect() }
    }

    companion object {
        fun run(block: () -> Unit) {}
    }
}
`})
	body := byLocal(t, p, "Runner.go").Body
	if got := strings.Join(kindsOf(flatten(body)), " | "); got != "call:Runner.Companion.run" {
		t.Fatalf("the companion run is called and its lambda is not run in place: %s", got)
	}
	e := callNamed(t, body, "Runner.Companion.run")
	requireBinding(t, e, "direct", "p.Runner.Companion.run(() -> Unit)")
	if !strings.Contains(e.Evidence, "Runner.go/lambda@") {
		t.Errorf("the lambda is a separate callable: %q", e.Evidence)
	}
}

func TestKotlinSequenceDuplicateClassesStayUnresolved(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{
		"a.kt": `package p

class Platform {
    companion object {
        fun create() {}
    }
}

fun use() {
    Platform()
    Platform.create()
}
`,
		"b.kt": "package p\n\nclass Platform {\n    companion object {\n        fun create() {}\n    }\n}\n",
	})
	body := byLocal(t, p, "use").Body
	if len(body) != 2 {
		t.Fatalf("events: %v", kindsOf(body))
	}
	for _, e := range body {
		if e.Dispatch != "unresolved" || e.Target != "" || len(e.Candidates) != 2 {
			t.Errorf("%q: dispatch=%s target=%s candidates=%v, want unresolved with both declarations", e.Label, e.Dispatch, e.Target, e.Candidates)
		}
	}
}

func TestKotlinSequenceInterfaceDelegationIsNotTheDefault(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

interface Service {
    fun run() {
        helper()
    }
}

fun helper() {}

class Real : Service {
    override fun run() {}
}

class Wrapper(d: Service) : Service by d

fun z() {
    Wrapper(Real()).run()
}
`})
	requireBinding(t, callNamed(t, byLocal(t, p, "z").Body, "Service.run"), "interface", "")
}

func TestKotlinSequenceStaticPropertyAccessors(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

object Registry {
    var total: Int = 0
        get() = field
        set(v) {
            field = v
        }
}

class Conf {
    companion object {
        val limit: Int
            get() = 1
    }
}

fun r() {
    Registry.total
    Registry.total = 2
    Conf.limit
}
`})
	body := byLocal(t, p, "r").Body
	if got := strings.Join(kindsOf(body), " | "); got != "call:Registry.total.get | call:Registry.total.set | call:Conf.Companion.limit.get" {
		t.Fatalf("events: %s", got)
	}
}

func TestKotlinSequenceMultiIndexOperators(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

class Grid {
    operator fun get(i: Int): Int = i
    operator fun get(i: Int, j: Int): Int = j
}

operator fun Grid.set(i: Int, j: Int, v: Int) {}

fun q(g: Grid) {
    g[0, 1]
    g[0, 1] = 2
}
`})
	body := byLocal(t, p, "q").Body
	requireBinding(t, callNamed(t, body, "Grid.get"), "direct", "p.Grid.get(Int,Int)")
	requireBinding(t, callNamed(t, body, "Grid.set"), "direct", "p.set(this Grid,Int,Int,Int)")
}

func TestKotlinSequenceLaunchWithNamedBlock(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

import kotlinx.coroutines.*

class W {
    fun work() {}

    fun start(scope: CoroutineScope) {
        scope.launch(block = { work() })
    }
}
`})
	e := callNamed(t, byLocal(t, p, "W.start").Body, "launch")
	if e.Kind != sequence.Async || e.Dispatch != "direct" || !strings.Contains(e.Target, "W.start/lambda@") {
		t.Fatalf("launch(block = ...) must be an async message to its lambda: %+v", e)
	}
	requireBinding(t, callNamed(t, lambdaOf(t, p, "W.start/lambda@").Body, "W.work"), "direct", "p.W.work()")
}

func TestKotlinSequencePrivateMemberDoesNotShadowExtensionOutside(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

class Box {
    private fun render() {}

    fun inside() {
        render()
        this.render()
    }
}

fun Box.render() {}

fun outside(b: Box) {
    b.render()
}
`})
	inside := byLocal(t, p, "Box.inside").Body
	if len(inside) != 2 {
		t.Fatalf("events: %v", kindsOf(inside))
	}
	for _, e := range inside {
		requireBinding(t, e, "direct", "p.Box.render()")
	}
	// Outside, the private member competes with the extension: unresolved.
	requireBinding(t, callNamed(t, byLocal(t, p, "outside").Body, "b.render"), "unresolved", "", "p.Box.render()", "p.render(this Box)")
}

func TestKotlinSequenceInheritedExternalMemberShadowsExtension(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

class Names : java.util.ArrayList<String>()

fun Names.isEmpty(): Boolean = false

fun n(names: Names) {
    names.isEmpty()
}
`})
	requireBinding(t, callNamed(t, byLocal(t, p, "n").Body, "names.isEmpty"), "unresolved", "", "p.isEmpty(this Names)")
}

func TestKotlinSequenceGenericOverrideKeepsUnrelatedInheritedOverload(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

open class Sink<A : Number, B : CharSequence> {
    open fun send(a: A) {}
    open fun send(b: B) {}
}

class StringSink : Sink<Int, String>() {
    override fun send(a: Int) {}
}

fun s() {
    StringSink().send("x")
}
`})
	// The substitution of Sink's type parameters decides the overload.
	requireBinding(t, callNamed(t, byLocal(t, p, "s").Body, "StringSink().send"), "unresolved", "", "p.Sink.send(B)", "p.StringSink.send(Int)")
}

func TestKotlinSequenceSafeCallAssignmentIsOptional(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

class Box {
    var value: Int = 0
        set(v) {
            field = v
        }
}

fun compute(): Int = 1

fun s(box: Box?) {
    box?.value = compute()
}
`})
	body := byLocal(t, p, "s").Body
	if len(body) != 1 || body[0].Kind != sequence.Opt {
		t.Fatalf("the assignment must be one optional region: %v", kindsOf(body))
	}
	if got := strings.Join(kindsOf(body[0].Children), " | "); got != "call:compute | call:Box.value.set" {
		t.Fatalf("right operand and setter run only when the receiver is not null: %s", got)
	}
}

func TestKotlinSequenceDelegatedInterfaceAccessorIsNotExpanded(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

fun compute(): String = ""

interface Service {
    val status: String
        get() = compute()
}

class Real : Service {
    override val status: String
        get() = "real"
}

class Wrapper(s: Service) : Service by s

fun v(s: Service) {
    Wrapper(s).status
}
`})
	requireBinding(t, callNamed(t, byLocal(t, p, "v").Body, "Service.status.get"), "interface", "", "p.Real.status.get()", "p.Service.status.get()")
}

func TestKotlinSequenceAliasedCoroutineImports(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.withContext as launch
import kotlinx.coroutines.launch as start

class W {
    fun work() {}

    suspend fun a(scope: CoroutineScope, ctx: Any) {
        launch(ctx) { work() }
        scope.start { work() }
    }
}
`})
	body := byLocal(t, p, "W.a").Body
	if got := strings.Join(kindsOf(body), " | "); got != "call:launch | call:W.work | async:start" {
		t.Fatalf("aliases must follow the imported declaration: %s", got)
	}
	if !body[0].Await || body[0].Dispatch != "external" {
		t.Errorf("withContext under an alias is a suspending external call: %+v", body[0])
	}
}

func TestKotlinSequenceDuplicateSupertypeIsNotBound(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{
		"a.kt": `package p

fun one() {}

open class Base {
    open fun work() {
        one()
    }
}

class Sub : Base() {
    override fun work() {
        super.work()
    }
}
`,
		"b.kt": "package p\n\nfun two() {}\n\nopen class Base {\n    open fun work() {\n        two()\n    }\n}\n",
	})
	for _, e := range []sequence.Event{
		callNamed(t, byLocal(t, p, "Sub.work").Body, "super.work"),
		callNamed(t, byLocal(t, p, "Sub.constructor").Body, "Base(...)"),
	} {
		if e.Dispatch != "unresolved" || e.Target != "" || len(e.Candidates) != 2 {
			t.Errorf("%q: dispatch=%s target=%s candidates=%v, want unresolved with both declarations", e.Label, e.Dispatch, e.Target, e.Candidates)
		}
	}
}

func TestKotlinSequenceNamedThenPositionalArguments(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

class Scope {
    fun work() {}
}

fun work() {}

fun f(x: Int, y: String) {}
fun f(x: Int) {}
fun g(n: Int, block: Scope.() -> Unit) {}

fun h() {
    f(x = 1, "a")
    g(n = 1, { work() })
}
`})
	requireBinding(t, callNamed(t, byLocal(t, p, "h").Body, "f"), "direct", "p.f(Int,String)")
	requireBinding(t, callNamed(t, lambdaOf(t, p, "h/lambda@").Body, "Scope.work"), "direct", "p.Scope.work()")
}

func TestKotlinSequenceScopeFunctionOnObject(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

object Registry {
    fun touch() {}
}

object Custom {
    fun apply(block: () -> Unit) {}
}

fun u() {
    Registry.apply { touch() }
    Custom.apply { }
}
`})
	if got := strings.Join(kindsOf(byLocal(t, p, "u").Body), " | "); got != "call:Registry.touch | call:Custom.apply" {
		t.Fatalf("stdlib apply on an object runs in place; a declared apply is called: %s", got)
	}
}

func TestKotlinSequenceMemberExtensionsAndExtensionProperties(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

class Item

class Host {
    fun Item.render() {}

    fun use(item: Item) {
        item.render()
    }
}

fun helper(): Int = 1

val Item.total: Int
    get() = helper()

fun x(item: Item) {
    item.total
}
`})
	requireBinding(t, callNamed(t, byLocal(t, p, "Host.use").Body, "Host.render"), "direct", "p.Host.render(this Item)")
	requireBinding(t, callNamed(t, byLocal(t, p, "x").Body, "Item.total.get"), "direct", "p.total.get()")
}

func TestKotlinSequenceCompoundAssignmentSetter(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

class Bucket {
    operator fun plusAssign(item: Int) {}
}

class Num {
    operator fun plus(item: Int): Num = this
}

class Holder {
    var bucket: Bucket = Bucket()
        set(v) {
            field = v
        }
    var num: Num = Num()
        set(v) {
            field = v
        }
}

fun c(holder: Holder) {
    holder.bucket += 1
    holder.num += 1
}
`})
	if got := strings.Join(kindsOf(byLocal(t, p, "c").Body), " | "); got != "call:Bucket.plusAssign | call:Num.plus | call:Holder.num.set" {
		t.Fatalf("plusAssign mutates in place; plus reassigns through the setter: %s", got)
	}
}

func TestKotlinSequenceExactDispatchMatchesExtensionReceiver(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

open class Host {
    open fun String.work() {}
    open fun Int.work() {}
}

fun use(n: Int) {
    with(Host()) { n.work() }
}
`})
	requireBinding(t, callNamed(t, byLocal(t, p, "use").Body, "Host.work"), "direct", "p.Host.work(this Int)")
}

func TestKotlinSequenceExternalSuperclassMayOverrideInheritedBodies(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

fun effect() {}
fun compute(): String = ""

interface Action {
    fun run() {
        effect()
    }

    val label: String
        get() = compute()
}

class Wrapper : ExternalBase(), Action

fun use() {
    Wrapper().run()
    Wrapper().label
}
`})
	body := byLocal(t, p, "use").Body
	requireBinding(t, callNamed(t, body, "Action.run"), "interface", "", "p.Action.run()")
	requireBinding(t, callNamed(t, body, "Action.label.get"), "interface", "", "p.Action.label.get()")
}

func TestKotlinSequenceHeaderSupertypesIgnoreInheritedNestedTypes(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

fun pkgEffect() {}
fun nestedEffect() {}

interface Marker {
    fun hello() {
        pkgEffect()
    }
}

open class Parent {
    interface Marker {
        fun hello() {
            nestedEffect()
        }
    }
}

class Child : Parent(), Marker

fun use() {
    Child().hello()
}
`})
	requireBinding(t, callNamed(t, byLocal(t, p, "use").Body, "Marker.hello"), "direct", "p.Marker.hello()")
}

func TestKotlinSequenceLocalClassesSeeCapturedLocals(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

fun work() {}
fun local() {}

fun outer() {
    fun work() {
        local()
    }
    class Runner {
        fun run() {
            work()
        }
    }
    class Shadow {
        fun work() {}
        fun run() {
            work()
        }
    }
    Runner().run()
}
`})
	requireBinding(t, callNamed(t, byLocal(t, p, "outer/Runner.run").Body, "outer/work"), "direct", "p.outer/work()")
	// A member of the local class is closer than the captured local.
	requireBinding(t, callNamed(t, byLocal(t, p, "outer/Shadow.run").Body, "outer/Shadow.work"), "direct", "p.outer/Shadow.work()")
}

func TestKotlinSequenceExtensionPropertyAccessorHasReceiver(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

class Item {
    fun compute(): Int = 1
}

fun compute(): Int = 2

val Item.total: Int
    get() = compute()
`})
	requireBinding(t, callNamed(t, byLocal(t, p, "Item.total.get").Body, "Item.compute"), "direct", "p.Item.compute()")
}

func TestKotlinSequenceNullableReceiverAndNullableExtension(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

class Box {
    fun show() {}
}

fun Box?.show() {}

fun n(box: Box?) {
    box.show()
    box?.show()
    box!!.show()
}
`})
	body := byLocal(t, p, "n").Body
	if got := strings.Join(kindsOf(body), " | "); got != "call:box.show | opt:?. only when the receiver is not null | call:Box.show" {
		t.Fatalf("events: %s", got)
	}
	// Without a smart cast the nullable extension runs; with one, the member.
	requireBinding(t, body[0], "unresolved", "", "p.Box.show()", "p.show(this Box?)")
	requireBinding(t, callNamed(t, body[1].Children, "Box.show"), "direct", "p.Box.show()")
	requireBinding(t, body[2], "direct", "p.Box.show()")
}

func TestKotlinSequenceInheritedOverloadsKeepTypeArguments(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

open class Base {
    open fun send(items: Array<String>) {}
}

class Sub : Base() {
    fun send(items: Array<Int>) {}
}

fun f(sub: Sub, strings: Array<String>) {
    sub.send(strings)
}
`})
	// The inherited overload stays visible, and the Array<Int> one provably
	// does not take an Array<String>.
	requireBinding(t, callNamed(t, byLocal(t, p, "f").Body, "Base.send"), "direct", "p.Base.send(Array<String>)")
}

func TestKotlinSequenceRealLiteralSuffixes(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

class Item {
    fun show(x: Float) {}
}

fun Item.show(x: Double) {}

fun r(item: Item) {
    item.show(1.5)
    item.show(1.5f)
}
`})
	body := byLocal(t, p, "r").Body
	if len(body) != 2 {
		t.Fatalf("events: %v", kindsOf(body))
	}
	// 1.5 is a Double, so only the extension applies, but the member of the
	// name competes; 1.5f selects the member, which wins.
	requireBinding(t, body[0], "unresolved", "", "p.Item.show(Float)", "p.show(this Item,Double)")
	requireBinding(t, body[1], "direct", "p.Item.show(Float)")
}

func TestKotlinSequenceCompanionPropertyShadowsTopLevel(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

fun companionEffect() {}
fun topEffect() {}

fun work() {
    topEffect()
}

class Host {
    fun go() {
        work()
    }

    companion object {
        val work = { companionEffect() }
    }
}
`})
	requireBinding(t, callNamed(t, byLocal(t, p, "Host.go").Body, "Host.Companion.work.lambda"), "direct", "p.Host.Companion.work.lambda()")
}

func TestKotlinSequenceIndexedCompoundAssignment(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

class Bucket {
    operator fun plusAssign(x: Int) {}
}

class Num {
    operator fun plus(x: Int): Num = this
}

class Grid {
    operator fun get(i: Int): Bucket = Bucket()
    operator fun set(i: Int, v: Bucket) {}
}

class Nums {
    operator fun get(i: Int): Num = Num()
    operator fun set(i: Int, v: Num) {}
}

fun idx(): Int = 0

fun c(g: Grid, n: Nums) {
    g[idx()] += 1
    n[idx()] += 1
}
`})
	want := "call:idx | call:Grid.get | call:Bucket.plusAssign | call:idx | call:Nums.get | call:Num.plus | call:Nums.set"
	if got := strings.Join(kindsOf(byLocal(t, p, "c").Body), " | "); got != want {
		t.Fatalf("got %s\nwant %s", got, want)
	}
}

func TestKotlinSequenceObjectExpressionInitializesInPlace(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

open class Base(val n: Int)

fun input(): Int = 1
fun prepare() {}

object Registry {
    init {
        prepare()
    }

    fun touch() {}
}

fun o() {
    val x = object : Base(input()) {
        init {
            prepare()
        }
    }
    Registry.touch()
}
`})
	init := lambdaOf(t, p, "o/object@")
	if got := strings.Join(kindsOf(byLocal(t, p, "o").Body), " | "); got != "call:"+init.Local+" | call:Registry.touch" {
		t.Fatalf("an object expression is initialized where it is evaluated; a named object is not: %s", got)
	}
	if got := strings.Join(kindsOf(init.Body), " | "); got != "call:input | call:Base.constructor | call:prepare" {
		t.Fatalf("superclass construction, then the initializers: %s", got)
	}
}

func TestKotlinSequenceTopLevelOverloadsFallThroughTiers(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{
		"lib.kt": "package lib\n\nfun pick(s: String) {}\n\nfun wild(s: String) {}\n",
		"a.kt": `package p

import lib.pick
import lib.*

fun pick(n: Int) {}
fun wild(n: Int) {}

fun t() {
    pick(1)
    wild("x")
}
`,
	})
	body := byLocal(t, p, "t").Body
	requireBinding(t, callNamed(t, body, "pick"), "direct", "p.pick(Int)")
	requireBinding(t, callNamed(t, body, "wild"), "direct", "lib.wild(String)")
}

func TestKotlinSequenceSuperPropertyAccessors(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

fun compute(): Int = 1

open class Base {
    open val total: Int
        get() = compute()

    open var note: String = ""
        set(value) {
            field = value
        }
}

class Sub : Base() {
    override val total: Int
        get() = super.total + 1

    override var note: String = ""
        set(value) {
            super.note = value
        }
}
`})
	requireBinding(t, callNamed(t, byLocal(t, p, "Sub.total.get").Body, "Base.total.get"), "direct", "p.Base.total.get()")
	requireBinding(t, callNamed(t, byLocal(t, p, "Sub.note.set").Body, "Base.note.set"), "direct", "p.Base.note.set(String)")
}

func TestKotlinSequenceInheritedReceiverMayOwnScopeFunction(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

class Screen : android.app.Activity() {
    fun effect() {}

    fun go() {
        run { effect() }
    }
}
`})
	body := byLocal(t, p, "Screen.go").Body
	if got := strings.Join(kindsOf(flatten(body)), " | "); got != "call:run" {
		t.Fatalf("an inherited run may never call the block: %s", got)
	}
	if e := body[0]; e.Dispatch != "unresolved" || !strings.Contains(e.Evidence, "Screen.go/lambda@") {
		t.Errorf("the lambda stays a separate callable: %+v", e)
	}
}

func TestKotlinSequenceUnknownReceiverMayShadowConstructor(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

import java.lang.StringBuilder

class Job

class Host {
    fun use(b: StringBuilder) {
        b.apply { Job() }
    }
}
`})
	// apply on the external StringBuilder may be its member, so the lambda
	// is a separate callable, inside which the receiver is not known.
	requireBinding(t, callNamed(t, lambdaOf(t, p, "Host.use/lambda").Body, "Job"), "unresolved", "", "p.Job.constructor()")
}

func TestKotlinSequenceNullableAndGenericArgumentsDecideMemberOrExtension(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

class Box {
    fun show(text: String) {}
}

fun Box.show(text: String?) {}

fun nullableResult(): String? = null

class Arr {
    fun put(items: Array<Int>) {}
}

fun Arr.put(items: Array<String>) {}

fun u(box: Box, maybe: String?, arr: Arr, strings: Array<String>) {
    box.show(nullableResult())
    box.show(maybe)
    arr.put(strings)
}
`})
	body := byLocal(t, p, "u").Body
	if got := strings.Join(kindsOf(body), " | "); got != "call:nullableResult | call:box.show | call:box.show | call:arr.put" {
		t.Fatalf("events: %s", got)
	}
	// A call result cannot be smart cast, so only the extension takes it,
	// but the member of the name competes, as it does when a smart cast
	// may make the member apply, or when type arguments decide.
	requireBinding(t, body[1], "unresolved", "", "p.Box.show(String)", "p.show(this Box,String?)")
	requireBinding(t, body[2], "unresolved", "", "p.Box.show(String)", "p.show(this Box,String?)")
	requireBinding(t, body[3], "unresolved", "", "p.Arr.put(Array<Int>)", "p.put(this Arr,Array<String>)")
}

func TestKotlinSequenceDiamondPrefersTheMostSpecificOverride(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

fun rootEffect() {}
fun refinedEffect() {}

interface Root {
    fun work() {
        rootEffect()
    }

    val label: String
        get() = "root"
}

interface Near : Root

interface Refined : Root {
    override fun work() {
        refinedEffect()
    }

    override val label: String
        get() = "refined"
}

interface Deep : Refined

class C : Near, Deep

fun use() {
    C().work()
    C().label
}
`})
	body := byLocal(t, p, "use").Body
	requireBinding(t, callNamed(t, body, "Refined.work"), "direct", "p.Refined.work()")
	requireBinding(t, callNamed(t, body, "Refined.label.get"), "direct", "p.Refined.label.get()")
}

func TestKotlinSequenceDuplicateTypesKeepAccessorsAndOperatorsUnresolved(t *testing.T) {
	platform := `package p

class Platform {
    val size: Int
        get() = 1

    operator fun plus(x: Int): Platform = this

    operator fun invoke() {}
}
`
	p := analyzeKotlin(t, map[string]string{
		"a.kt": platform + `
fun u(platform: Platform) {
    platform.size
    platform + 1
    platform()
}
`,
		"b.kt": platform,
	})
	body := byLocal(t, p, "u").Body
	if len(body) != 3 {
		t.Fatalf("events: %v", kindsOf(body))
	}
	for _, e := range body {
		if e.Dispatch != "unresolved" || e.Target != "" || len(e.Candidates) != 2 {
			t.Errorf("%q: dispatch=%s target=%s candidates=%v, want unresolved with both declarations", e.Label, e.Dispatch, e.Target, e.Candidates)
		}
	}
}

func TestKotlinSequenceInaccessiblePropertyYieldsToExtension(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

class Box {
    private val total: Int
        get() = inner()

    var note: Int = 0
        private set(v) {
            field = v
        }

    private fun inner(): Int = 1

    fun read(): Int = total
}

fun outer(): Int = 2

val Box.total: Int
    get() = outer()

var Box.note: Int
    get() = outer()
    set(v) {}

fun out(box: Box) {
    box.total
    box.note
}
`})
	requireBinding(t, callNamed(t, byLocal(t, p, "Box.read").Body, "Box.total.get"), "direct", "p.Box.total.get()")
	body := byLocal(t, p, "out").Body
	// A private setter does not hide the property: the member's plain getter
	// wins over the extension. The private member property competes with
	// the extension getter outside, so that read stays unresolved.
	if got := strings.Join(kindsOf(body), " | "); got != "call:Box.total.get" {
		t.Fatalf("events: %s", got)
	}
	requireBinding(t, body[0], "unresolved", "", "::p.total.get()")
}

func TestKotlinSequenceBuiltinOperatorShadowsExtension(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

class Money {
    operator fun plus(other: Money): Money = this
}

operator fun Int.plus(other: Int): Int = 42

fun o(a: Int, b: Int, m: Money, n: Money) {
    a + b
    1 + 2
    m + n
}
`})
	body := byLocal(t, p, "o").Body
	if got := strings.Join(kindsOf(flatten(body)), " | "); got != "call:Money.plus" {
		t.Fatalf("Int.plus is a member, so only Money.plus is a call: %s", got)
	}
}

func TestKotlinSequenceExplicitImportBeatsCoroutineWildcard(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

import kotlinx.coroutines.*
import other.launch

class W {
    fun work() {}

    fun start(scope: CoroutineScope) {
        scope.launch { work() }
    }
}
`})
	body := byLocal(t, p, "W.start").Body
	if len(body) != 1 || body[0].Kind != sequence.Call || !strings.Contains(body[0].Evidence, "W.start/lambda@") {
		t.Fatalf("the imported launch is an ordinary call and its lambda a separate callable: %+v", body)
	}
}

func TestKotlinSequenceSelectedLazyIsNotTheStdlibDelegate(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

fun work(): Int = 1

fun lazy(block: () -> Int): Lazy<Int> = lazyOf(0)

class Holder {
    val value by lazy { work() }

    fun read(): Int = value
}
`})
	for _, c := range p.Callables {
		if c.Local == "Holder.value.lazy" {
			t.Fatalf("a selected lazy is not a first-access initializer: %+v", c)
		}
	}
	requireBinding(t, callNamed(t, byLocal(t, p, "Holder.constructor").Body, "lazy"), "direct", "p.lazy(() -> Int)")
	requireBinding(t, callNamed(t, byLocal(t, p, "Holder.read").Body, "Holder.value"), "delegate", "")
}

func TestKotlinSequenceLocalSuspendCallIsMarked(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

suspend fun outer() {
    suspend fun inner() {}
    inner()
}
`})
	e := callNamed(t, byLocal(t, p, "outer").Body, "outer/inner")
	if e.Dispatch != "direct" || !e.Await {
		t.Errorf("a local suspend call expands and may suspend: %+v", e)
	}
}

func TestKotlinSequencePackageQualifiedCalls(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{
		"lib.kt": "package lib\n\nfun total(): Int = 1\n\nclass Order(val n: Int)\n",
		"a.kt":   "package app\n\nfun use() {\n    lib.total()\n    lib.Order(1)\n}\n",
	})
	body := byLocal(t, p, "use").Body
	requireBinding(t, callNamed(t, body, "total"), "direct", "lib.total()")
	requireBinding(t, callNamed(t, body, "Order.constructor"), "direct", "lib.Order.constructor(Int)")
}

func TestKotlinSequencePostfixIncrementWritesBack(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

class Counter {
    operator fun inc(): Counter = this
}

class Holder {
    var counter: Counter = Counter()
        get() = field
        set(v) {
            field = v
        }
}

fun bump(holder: Holder) {
    holder.counter++
}
`})
	if got := strings.Join(kindsOf(byLocal(t, p, "bump").Body), " | "); got != "call:Holder.counter.get | call:Counter.inc | call:Holder.counter.set" {
		t.Fatalf("read, inc and write back: %s", got)
	}
}

func TestKotlinSequenceTopLevelObjectLiteralIsCandidate(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

interface Listener {
    fun event()
}

fun work() {}

val listener: Listener = object : Listener {
    override fun event() {
        work()
    }
}

fun fire(l: Listener) {
    l.event()
}
`})
	e := callNamed(t, byLocal(t, p, "fire").Body, "Listener.event")
	if e.Dispatch != "interface" || len(e.Candidates) != 1 || !strings.Contains(e.Candidates[0], "p.listener/object@") {
		t.Fatalf("the object literal's override is a candidate: %+v", e)
	}
	if !slices.ContainsFunc(p.Callables, func(c sequence.Callable) bool { return c.ID == e.Candidates[0] }) {
		t.Errorf("the candidate %s is not a selectable callable", e.Candidates[0])
	}
}

func TestKotlinSequenceFunctionPropertyCallReadsGetterFirst(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

fun input(): Int = 1
fun work(n: Int) {}

class Holder {
    val action: (Int) -> Unit
        get() = { n -> work(n) }
}

fun h(holder: Holder) {
    holder.action(input())
}
`})
	body := byLocal(t, p, "h").Body
	if got := strings.Join(kindsOf(body), " | "); got != "call:Holder.action.get | call:input | call:holder.action" {
		t.Fatalf("getter, argument, invocation: %s", got)
	}
	if body[2].Dispatch != "function-value" {
		t.Errorf("the invocation is a function value: %+v", body[2])
	}
}

func TestKotlinSequencePackageQualifiedScopeNameIsNotInlined(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{
		"lib.kt": "package lib\n\nfun effect() {}\n\nfun run(block: () -> Unit) {}\n",
		"a.kt":   "package app\n\nfun use() {\n    lib.run { lib.effect() }\n}\n",
	})
	body := byLocal(t, p, "use").Body
	if got := strings.Join(kindsOf(flatten(body)), " | "); got != "call:run" {
		t.Fatalf("lib.run is the selected function and its lambda is not run in place: %s", got)
	}
	requireBinding(t, body[0], "direct", "lib.run(() -> Unit)")
	if !strings.Contains(body[0].Evidence, "use/lambda@") {
		t.Errorf("the lambda is a separate callable: %q", body[0].Evidence)
	}
}

func TestKotlinSequenceGenericExtensionReceiverArguments(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{
		"lib.kt": "package lib\n\nclass Box<T>\n\nfun intEffect() {}\n\nfun Box<Int>.show() {\n    intEffect()\n}\n",
		"a.kt": `package p

import lib.Box
import lib.show

fun Box<String>.show() {}

fun use(box: Box<String>) {
    box.show()
}
`,
	})
	// The imported Box<Int> extension does not apply to a Box<String>.
	requireBinding(t, callNamed(t, byLocal(t, p, "use").Body, "Box.show"), "direct", "p.show(this Box<String>)")
}

func TestKotlinSequenceCustomGetterHidesLambdaInitializer(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

fun first() {}
fun second() {}

class Holder {
    val action: () -> Unit = { first() }
        get() = { second() }
}

fun h(holder: Holder) {
    holder.action()
}
`})
	body := byLocal(t, p, "h").Body
	if got := strings.Join(kindsOf(body), " | "); got != "call:Holder.action.get | call:holder.action" {
		t.Fatalf("the getter runs, then the function it returns: %s", got)
	}
	if body[1].Dispatch != "function-value" || body[1].Target != "" {
		t.Errorf("the returned function is not proven: %+v", body[1])
	}
}

func TestKotlinSequenceNullableReceiverPropertyAccess(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

fun memberSize(): Int = 1
fun extSize(): Int = 2

class Box {
    val size: Int
        get() = memberSize()
}

val Box?.size: Int
    get() = extSize()

fun n(box: Box?) {
    box.size
    box?.size
    box!!.size
}
`})
	body := byLocal(t, p, "n").Body
	if got := strings.Join(kindsOf(body), " | "); got != "call:box.size | opt:?. only when the receiver is not null | call:Box.size.get" {
		t.Fatalf("events: %s", got)
	}
	// Without a smart cast the nullable extension applies; with one, the member.
	requireBinding(t, body[0], "unresolved", "", "p.Box.size.get()", "p.size.get()")
	requireBinding(t, callNamed(t, body[1].Children, "Box.size.get"), "direct", "p.Box.size.get()")
	requireBinding(t, body[2], "direct", "p.Box.size.get()")
}

func TestKotlinSequenceWithClassNameUsesCompanion(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

fun instanceEffect() {}
fun companionEffect() {}

class Host {
    fun work() {
        instanceEffect()
    }

    companion object {
        fun work() {
            companionEffect()
        }
    }
}

fun use() {
    with(Host) { work() }
}
`})
	body := byLocal(t, p, "use").Body
	if len(body) != 1 {
		t.Fatalf("events: %v", kindsOf(body))
	}
	requireBinding(t, body[0], "direct", "p.Host.Companion.work()")
}

func TestKotlinSequenceNestedLabeledReturnLeavesOuterLambda(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

fun inner() {}
fun skipped() {}
fun after() {}

fun use() {
    run outer@{
        run {
            inner()
            return@outer
        }
        skipped()
    }
    after()
}
`})
	got := kindsOf(byLocal(t, p, "use").Body)
	want := []string{"call:inner", "note:return@outer leaves only the inlined lambda", "call:after"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
}

func TestKotlinSequencePropertyHoldingCallableObject(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

fun work() {}

class Action {
    operator fun invoke() {
        work()
    }
}

class Holder {
    val action: Action
        get() = Action()
}

fun h(holder: Holder) {
    holder.action()
}
`})
	body := byLocal(t, p, "h").Body
	if got := strings.Join(kindsOf(body), " | "); got != "call:Holder.action.get | call:Action.invoke" {
		t.Fatalf("getter, then the selected invoke: %s", got)
	}
	requireBinding(t, body[1], "direct", "p.Action.invoke()")
}

func TestKotlinSequenceAliasLambdaAndInheritedDefault(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

typealias Block = () -> Unit

fun work() {}
fun dispatch(block: Block) {}

open class Base {
    open fun run(n: Int = 1) {}
}

class Derived : Base() {
    override fun run(n: Int) {}
}

fun use() {
    dispatch { work() }
    Derived().run()
}
`})
	body := byLocal(t, p, "use").Body
	requireBinding(t, callNamed(t, body, "dispatch"), "direct", "p.dispatch(Block)")
	requireBinding(t, callNamed(t, body, "Derived.run"), "direct", "p.Derived.run(Int)")
}

func TestKotlinSequencePrefixIncrementWritesBack(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

class Counter {
    operator fun inc(): Counter = this
}

class Holder {
    var counter: Counter = Counter()
        get() = field
        set(v) {
            field = v
        }
}

fun bump(holder: Holder) {
    ++holder.counter
}
`})
	if got := strings.Join(kindsOf(byLocal(t, p, "bump").Body), " | "); got != "call:Holder.counter.get | call:Counter.inc | call:Holder.counter.set" {
		t.Fatalf("read, inc and write back: %s", got)
	}
}

func TestKotlinSequenceMembershipEvaluatesReceiverFirst(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

class Bag {
    operator fun contains(x: Int): Boolean = true
}

fun bag(): Bag = Bag()
fun item(): Int = 1

fun use(n: Int) {
    item() in bag()
    when (n) {
        in bag() -> item()
    }
}
`})
	got := kindsOf(flatten(byLocal(t, p, "use").Body))
	want := []string{"call:bag", "call:item", "call:Bag.contains", "alt:when (n)", "call:bag", "call:Bag.contains", "call:item"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
}

func TestKotlinSequenceUnqualifiedSuperFindsSupplyingInterface(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

fun aEffect() {}

interface A {
    fun work() {
        aEffect()
    }
}

interface B {
    fun other() {}
}

class C : A, B {
    override fun work() {
        super.work()
    }
}
`})
	requireBinding(t, callNamed(t, byLocal(t, p, "C.work").Body, "A.work"), "direct", "p.A.work()")
}

func TestKotlinSequenceOpenLazyPropertyListsOverrides(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

fun load(): Int = 1
fun compute(): Int = 2

open class Base {
    open val cached: Int by lazy { load() }
}

class Derived : Base() {
    override val cached: Int
        get() = compute()
}

fun use(base: Base, derived: Derived) {
    base.cached
    derived.cached
}
`})
	body := byLocal(t, p, "use").Body
	if len(body) != 2 {
		t.Fatalf("events: %v", kindsOf(body))
	}
	requireBinding(t, body[0], "virtual", "", "p.Base.cached.lazy()", "p.Derived.cached.get()")
	requireBinding(t, body[1], "direct", "p.Derived.cached.get()")
}

func TestKotlinSequenceChainedCallUsesTheBoundPropertyType(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

class Internal {
    fun work() {}
}

class Public {
    fun work() {}
}

class Box {
    private val result: Internal = Internal()
}

val Box.result: Public
    get() = Public()

fun use(box: Box) {
    box.result.work()
}
`})
	body := byLocal(t, p, "use").Body
	// The private member competes with the extension property, so neither
	// its getter nor the type of its result is proven.
	if got := strings.Join(kindsOf(body), " | "); got != "call:Box.result.get | call:box.result.work" {
		t.Fatalf("events: %s", got)
	}
	requireBinding(t, body[0], "unresolved", "", "p.result.get()")
	requireBinding(t, body[1], "unresolved", "")
}

func TestKotlinSequenceUnselectedExplicitImportOutranksSamePackageExtension(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

import lib.show
import lib.size

class Item

fun Item.show() {}

val Item.size: Int
    get() = 1

fun use(item: Item) {
    item.show()
    item.size
}
`})
	body := byLocal(t, p, "use").Body
	if len(body) != 2 {
		t.Fatalf("events: %v", kindsOf(body))
	}
	requireBinding(t, body[0], "unresolved", "", "p.show(this Item)")
	requireBinding(t, body[1], "unresolved", "", "p.size.get()")
}

func TestKotlinSequenceSuperCallThroughDelegatingSuperclass(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

fun defaultEffect() {}
fun realEffect() {}

interface Service {
    fun run() {
        defaultEffect()
    }
}

class Real : Service {
    override fun run() {
        realEffect()
    }
}

open class Base(d: Service) : Service by d

class Sub : Base(Real()) {
    override fun run() {
        super.run()
    }
}
`})
	e := callNamed(t, byLocal(t, p, "Sub.run").Body, "super.run")
	if e.Dispatch != "unresolved" || e.Target != "" || slices.Contains(e.Candidates, "r::p.Service.run()") {
		t.Fatalf("super runs Base's forwarder, not the interface default: %+v", e)
	}
}

func TestKotlinSequenceSafeAccessGuardsOnlyItsOwnStep(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

fun load(): String? = null

class Box {
    val text: String?
        get() = load()
}

fun String?.consume() {}

fun use(box: Box?) {
    box?.text.consume()
}
`})
	body := byLocal(t, p, "use").Body
	if got := strings.Join(kindsOf(body), " | "); got != "opt:?. only when the receiver is not null | call:String.consume" {
		t.Fatalf("the nullable extension runs whether box is null or not: %s", got)
	}
	if got := strings.Join(kindsOf(body[0].Children), " | "); got != "call:Box.text.get" {
		t.Fatalf("only the getter is optional: %s", got)
	}
	requireBinding(t, body[1], "direct", "p.consume(this String?)")
}

func TestKotlinSequenceMemberExtensionPropertyWinsInsideItsClass(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

class Item

val Item.total: Int
    get() = 1

class Host {
    val Item.total: Int
        get() = 2

    fun inside(item: Item) {
        item.total
    }
}

fun outside(item: Item) {
    item.total
}
`})
	requireBinding(t, callNamed(t, byLocal(t, p, "Host.inside").Body, "Host.total.get"), "direct", "p.Host.total.get()")
	requireBinding(t, callNamed(t, byLocal(t, p, "outside").Body, "Item.total.get"), "direct", "p.total.get()")
}

func TestKotlinSequenceTrailingLambdaKeepsSamMembers(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

fun work() {}

class Host {
    fun submit(task: java.lang.Runnable) {}
    fun post(task: other.Task) {}
}

fun Host.submit(block: () -> Unit) {}
fun Host.post(block: () -> Unit) {}

fun use(host: Host) {
    host.submit { work() }
    host.post { work() }
}
`})
	body := byLocal(t, p, "use").Body
	if len(body) != 2 {
		t.Fatalf("events: %v", kindsOf(body))
	}
	// Runnable is a SAM interface, so the member applies and wins, but the
	// gate does not prove lambda applicability when an extension competes.
	requireBinding(t, body[0], "unresolved", "", "p.Host.submit(java.lang.Runnable)", "p.submit(this Host,() -> Unit)")
	// other.Task may be a SAM interface, so the member stays a candidate.
	requireBinding(t, body[1], "unresolved", "", "p.Host.post(other.Task)", "p.post(this Host,() -> Unit)")
}

func TestKotlinSequenceSpreadFillsOnlyVararg(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

class Host {
    fun send(values: IntArray) {}
}

fun Host.send(vararg values: Int) {}

fun use(host: Host, values: IntArray) {
    host.send(values)
    host.send(*values)
}
`})
	body := byLocal(t, p, "use").Body
	if len(body) != 2 {
		t.Fatalf("events: %v", kindsOf(body))
	}
	requireBinding(t, body[0], "direct", "p.Host.send(IntArray)")
	requireBinding(t, body[1], "direct", "p.send(this Host,Int...)")
}

func TestKotlinSequenceParameterlessLambdaKeepsOuterIt(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

class Item {
    fun touch() {}
}

fun use(item: Item) {
    item.let { run { it.touch() } }
}
`})
	requireBinding(t, callNamed(t, byLocal(t, p, "use").Body, "Item.touch"), "direct", "p.Item.touch()")
}
