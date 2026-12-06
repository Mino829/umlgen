package kotlin

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Mino829/umlgen/internal/sequence"
)

// TestKotlinSequenceGateAmbiguityClasses checks each ambiguity class of the
// precision gate with a call that stays direct and one that it downgrades.
// label is the label of the checked call: the target for a direct call, the
// written callee otherwise.
func TestKotlinSequenceGateAmbiguityClasses(t *testing.T) {
	for _, c := range []struct {
		class, name   string
		files         map[string]string
		entry, label  string
		direct        bool
		reasonPortion string
	}{
		{
			class: "member versus extension", name: "applicable public member wins",
			files: map[string]string{"a.kt": `package p
class Item { fun show(s: String) {} }
fun Item.show(n: Int) {}
fun use(item: Item) { item.show("a") }
`},
			entry: "use", label: "Item.show", direct: true,
		},
		{
			class: "member versus extension", name: "extension with a competing member",
			files: map[string]string{"a.kt": `package p
class Item { fun show(s: String) {} }
fun Item.show(n: Int) {}
fun use(item: Item) { item.show(1) }
`},
			entry: "use", label: "item.show", reasonPortion: "member versus extension",
		},
		{
			class: "member versus extension", name: "internal member may be invisible",
			files: map[string]string{"a.kt": `package p
class Item { internal fun show(s: String) {} }
fun Item.show(s: String) {}
fun use(item: Item) { item.show("a") }
`},
			entry: "use", label: "item.show", reasonPortion: "not proven visible",
		},
		{
			class: "nullable receiver", name: "non-null assertion",
			files: map[string]string{"a.kt": `package p
class Box { fun touch() {} }
fun maybe(): Box? = null
fun use() { maybe()!!.touch() }
`},
			entry: "use", label: "Box.touch", direct: true,
		},
		{
			class: "nullable receiver", name: "call result that cannot be smart cast",
			files: map[string]string{"a.kt": `package p
class Box { fun touch() {} }
fun maybe(): Box? = null
fun use() { maybe().touch() }
`},
			entry: "use", label: "maybe().touch", reasonPortion: "cannot be smart cast",
		},
		{
			class: "nullable argument", name: "no other declaration",
			files: map[string]string{"a.kt": `package p
fun put(s: String?) {}
fun use(x: String?) { put(x) }
`},
			entry: "use", label: "put", direct: true,
		},
		{
			class: "nullable argument", name: "an overload competes",
			files: map[string]string{"a.kt": `package p
fun put(s: String?) {}
fun put(n: Int) {}
fun use(x: String?) { put(x) }
`},
			entry: "use", label: "put", reasonPortion: "nullable argument",
		},
		{
			class: "generic type parameters", name: "no other declaration",
			files: map[string]string{"a.kt": `package p
fun <T> log(x: T) {}
fun use() { log("a") }
`},
			entry: "use", label: "log", direct: true,
		},
		{
			class: "generic type parameters", name: "an overload competes",
			files: map[string]string{"a.kt": `package p
fun <T> log(x: T) {}
fun log(x: Int) {}
fun use() { log("a") }
`},
			entry: "use", label: "log", reasonPortion: "generic",
		},
		{
			class: "lambda and SAM", name: "no other declaration",
			files: map[string]string{"a.kt": `package p
fun exec(block: () -> Unit) {}
fun use() { exec { } }
`},
			entry: "use", label: "exec", direct: true,
		},
		{
			class: "lambda and SAM", name: "a SAM overload competes",
			files: map[string]string{"a.kt": `package p
fun exec(block: () -> Unit) {}
fun exec(task: java.lang.Runnable) {}
fun use() { exec { } }
`},
			entry: "use", label: "exec", reasonPortion: "lambda",
		},
		{
			class: "vararg", name: "no other declaration",
			files: map[string]string{"a.kt": `package p
class Host { fun send(vararg xs: Int) {} }
fun use(host: Host) { host.send(1) }
`},
			entry: "use", label: "Host.send", direct: true,
		},
		{
			class: "vararg", name: "an extension competes",
			files: map[string]string{"a.kt": `package p
class Host { fun send(vararg xs: Int) {} }
fun Host.send(x: String) {}
fun use(host: Host) { host.send(1) }
`},
			entry: "use", label: "host.send", reasonPortion: "vararg",
		},
		{
			class: "named before positional", name: "no other declaration",
			files: map[string]string{"a.kt": `package p
fun f(x: Int, y: String) {}
fun use() { f(x = 1, "a") }
`},
			entry: "use", label: "f", direct: true,
		},
		{
			class: "named before positional", name: "an overload competes",
			files: map[string]string{"a.kt": `package p
fun f(x: Int, y: String) {}
fun f(x: Int, y: Int) {}
fun use() { f(x = 1, "a") }
`},
			entry: "use", label: "f", reasonPortion: "named argument",
		},
		{
			class: "duplicate types", name: "one declaration",
			files: map[string]string{"a.kt": `package p
class Platform { fun setup() {} }
fun use(platform: Platform) { platform.setup() }
`},
			entry: "use", label: "Platform.setup", direct: true,
		},
		{
			class: "duplicate types", name: "two declarations",
			files: map[string]string{"a.kt": `package p
class Platform { fun setup() {} }
fun use(platform: Platform) { platform.setup() }
`, "b.kt": `package p
class Platform { fun setup() {} }
`},
			entry: "use", label: "platform.setup", reasonPortion: "",
		},
		{
			class: "super", name: "the named interface",
			files: map[string]string{"a.kt": `package p
interface Action { fun work() {} }
class Direct : lib.ExternalBase(), Action {
    override fun work() { super<Action>.work() }
}
`},
			entry: "Direct.work", label: "Action.work", direct: true,
		},
		{
			class: "super", name: "an interface default reached through a class",
			files: map[string]string{"a.kt": `package p
interface Action { fun work() {} }
open class Bridge : Action
class Sub : Bridge() {
    override fun work() { super.work() }
}
`},
			entry: "Sub.work", label: "super.work", reasonPortion: "interface default",
		},
		{
			class: "interface delegation", name: "own override",
			files: map[string]string{"a.kt": `package p
interface Service { fun run() {} }
class Wrapper(d: Service) : Service by d { override fun run() {} }
fun use(d: Service) { Wrapper(d).run() }
`},
			entry: "use", label: "Wrapper.run", direct: true,
		},
		{
			class: "interface delegation", name: "forwarded to the delegate",
			files: map[string]string{"a.kt": `package p
interface Service { fun run() {} }
class Wrapper(d: Service) : Service by d
fun use(d: Service) { Wrapper(d).run() }
`},
			entry: "use", label: "Service.run",
		},
		{
			class: "stdlib shadowing", name: "selected receiver without the member",
			files: map[string]string{"a.kt": `package p
class Item
fun work() {}
fun use() { Item().apply { work() } }
`},
			entry: "use", label: "work", direct: true,
		},
		{
			class: "stdlib shadowing", name: "Java receiver may declare apply",
			files: map[string]string{"a.kt": `package p
fun work() {}
fun use(fn: java.util.function.Function<() -> Unit, Unit>) { fn.apply { work() } }
`},
			entry: "use", label: "fn.apply",
		},
		{
			class: "stdlib shadowing", name: "Java wildcard import",
			files: map[string]string{"a.kt": `package p
import java.util.*
fun work() {}
fun use() { run { work() } }
`},
			entry: "use", label: "work", direct: true,
		},
		{
			class: "stdlib shadowing", name: "wildcard import of an unselected package",
			files: map[string]string{"a.kt": `package p
import lib.*
fun work() {}
fun use() { run { work() } }
`},
			entry: "use", label: "run",
		},
	} {
		t.Run(c.class+"/"+c.name, func(t *testing.T) {
			p := analyzeKotlin(t, c.files)
			e := callNamed(t, byLocal(t, p, c.entry).Body, c.label)
			if got := e.Dispatch == "direct"; got != c.direct {
				t.Fatalf("dispatch=%s target=%s evidence=%q, want direct=%v", e.Dispatch, e.Target, e.Evidence, c.direct)
			}
			if !c.direct && c.reasonPortion != "" && !strings.Contains(e.Evidence, c.reasonPortion) {
				t.Errorf("evidence %q lacks %q", e.Evidence, c.reasonPortion)
			}
		})
	}
}

// Round 7, F1: the receiver's type arguments decide between a generic member
// and an extension.
func TestKotlinSequenceGateBoundTypeParameterMember(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

class Box<T> {
    fun put(x: T) {}
}

fun Box<String>.put(x: Int) {}

fun use(box: Box<String>) {
    box.put(1)
}
`})
	requireBinding(t, callNamed(t, byLocal(t, p, "use").Body, "box.put"), "unresolved", "", "p.Box.put(T)", "p.put(this Box<String>,Int)")
}

// Round 7, F2: a lambda in parentheses does not fit an Int member; neither
// spelling expands the member.
func TestKotlinSequenceGateLambdaInParentheses(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

fun work() {}

class Box {
    fun submit(n: Int) {}
}

fun Box.submit(block: () -> Unit) {}

fun use(box: Box) {
    box.submit({ work() })
    box.submit { work() }
}
`})
	body := byLocal(t, p, "use").Body
	if len(body) != 2 {
		t.Fatalf("events: %v", kindsOf(body))
	}
	for _, e := range body {
		requireBinding(t, e, "unresolved", "", "p.Box.submit(Int)", "p.submit(this Box,() -> Unit)")
	}
}

// Round 7, F3: a nullable call result is not smart cast for an operator; a
// non-null assertion is.
func TestKotlinSequenceGateNullableOperand(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

class Box {
    operator fun plus(n: Int): Box = this
}

operator fun Box?.plus(n: Int): Box = Box()

fun getBox(): Box? = null

fun use() {
    getBox() + 1
}

fun asserted() {
    getBox()!! + 1
}
`})
	body := byLocal(t, p, "use").Body
	if got := strings.Join(kindsOf(body), " | "); got != "call:getBox | call:plus" {
		t.Fatalf("events: %s", got)
	}
	requireBinding(t, body[1], "unresolved", "", "p.Box.plus(Int)", "p.plus(this Box?,Int)")
	requireBinding(t, callNamed(t, byLocal(t, p, "asserted").Body, "Box.plus"), "direct", "p.Box.plus(Int)")
}

// Round 7, F4: a protected member is visible in a subclass, through its
// implicit receiver, and does not shadow the extension for an unrelated
// caller.
func TestKotlinSequenceGateProtectedMember(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

open class Box {
    protected fun show() {}
}

fun Box.show() {}

class Sub : Box() {
    fun inside() {
        show()
    }
}

fun unrelated(box: Box) {
    box.show()
}
`})
	requireBinding(t, callNamed(t, byLocal(t, p, "Sub.inside").Body, "Box.show"), "direct", "p.Box.show()")
	requireBinding(t, callNamed(t, byLocal(t, p, "unrelated").Body, "box.show"), "unresolved", "", "p.Box.show()", "p.show(this Box)")
}

// Round 7, F5: a Java member named apply is not the stdlib scope function,
// while apply on a selected class is.
func TestKotlinSequenceGateJavaMemberIsNotScopeFunction(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

object Effects {
    fun work() {}
}

class Item

fun java(fn: java.util.function.Function<() -> Unit, Unit>) {
    fn.apply { Effects.work() }
}

fun stdlib() {
    Item().apply { Effects.work() }
}
`})
	body := byLocal(t, p, "java").Body
	if got := strings.Join(kindsOf(body), " | "); got != "call:fn.apply" {
		t.Fatalf("events: %s", got)
	}
	if !strings.Contains(body[0].Evidence, "java/lambda@") {
		t.Errorf("the lambda is a separate callable: %q", body[0].Evidence)
	}
	requireBinding(t, callNamed(t, lambdaOf(t, p, "java/lambda").Body, "Effects.work"), "direct", "p.Effects.work()")
	if got := strings.Join(kindsOf(byLocal(t, p, "stdlib").Body), " | "); got != "call:Item.constructor | call:Effects.work" {
		t.Errorf("stdlib apply runs in place: %s", got)
	}
}

// Round 7, F6: an implicit receiver of a duplicated type does not expand the
// first declaration's member, as a qualified call does not.
func TestKotlinSequenceGateDuplicateImplicitReceiver(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{
		"a.kt": `package p

fun first() {}

class Platform {
    fun setup() { first() }
}

fun implicit(platform: Platform) {
    with(platform) { setup() }
}

fun qualified(platform: Platform) {
    platform.setup()
}
`,
		"b.kt": `package p

fun second() {}

class Platform {
    fun setup() { second() }
}
`})
	for _, entry := range []struct{ local, label string }{{"implicit", "setup"}, {"qualified", "platform.setup"}} {
		e := callNamed(t, byLocal(t, p, entry.local).Body, entry.label)
		if e.Dispatch == "direct" || len(e.Candidates) != 2 {
			t.Errorf("%s: dispatch=%s candidates=%v", entry.local, e.Dispatch, e.Candidates)
		}
	}
}

// Round 7, F7: super reaching an interface default through a class whose
// superclass is not selected stays unresolved; super<Action> is direct.
func TestKotlinSequenceGateSuperThroughUnselectedSuperclass(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

interface Action {
    fun work() {}
}

open class Bridge : lib.ExternalBase(), Action

class Sub : Bridge() {
    override fun work() {
        super.work()
    }
}

class Named : lib.ExternalBase(), Action {
    override fun work() {
        super<Action>.work()
    }
}
`})
	e := callNamed(t, byLocal(t, p, "Sub.work").Body, "super.work")
	if e.Dispatch == "direct" || !strings.Contains(e.Evidence, "unselected superclass") {
		t.Errorf("super through Bridge: %+v", e)
	}
	requireBinding(t, callNamed(t, byLocal(t, p, "Named.work").Body, "Action.work"), "direct", "p.Action.work()")
}

// Round 7, F8: the code after a conditional return@run runs only on the
// path that did not return; the code after the lambda runs on both.
func TestKotlinSequenceConditionalLabeledReturnKeepsContinuation(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

fun effect() {}
fun after() {}

fun use(stop: Boolean) {
    run {
        if (stop) return@run
        effect()
    }
    after()
}
`})
	body := byLocal(t, p, "use").Body
	if got := strings.Join(kindsOf(body), " | "); got != "opt:if stop | opt:only when return@run did not leave the lambda | call:after" {
		t.Fatalf("events: %s", got)
	}
	if got := kindsOf(body[1].Children); !slices.Equal(got, []string{"call:effect"}) {
		t.Errorf("continuation: %v", got)
	}
}

// Round 7, F9: the superclass is constructed before interface delegates,
// whatever their order in the header.
func TestKotlinSequencePrimaryConstructorOrder(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

interface Service
open class Base(n: Int)

fun makeService(): Service = TODO()
fun input(): Int = 1

class Child : Service by makeService(), Base(input())
`})
	got := kindsOf(byLocal(t, p, "Child.constructor").Body)
	want := []string{"call:input", "call:Base.constructor", "call:makeService"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// Round 7, F10: a named object's initialization entry constructs its
// superclass; an ordinary member entry does not run the initialization.
func TestKotlinSequenceObjectInitConstructsSuperclass(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

open class Base(n: Int)

fun input(): Int = 1
fun prepare() {}
fun mark() {}

object Registry : Base(input()) {
    init {
        prepare()
    }

    fun touch() {
        mark()
    }
}
`})
	if got, want := kindsOf(byLocal(t, p, "Registry.init").Body), []string{"call:input", "call:Base.constructor", "call:prepare"}; !slices.Equal(got, want) {
		t.Errorf("init: got %v, want %v", got, want)
	}
	if got, want := kindsOf(byLocal(t, p, "Registry.touch").Body), []string{"call:mark"}; !slices.Equal(got, want) {
		t.Errorf("member: got %v, want %v", got, want)
	}
}

// Binding a call types its arguments; with overloads at every level, nested
// calls must not be typed again per level, which would take time exponential
// in the depth and exhaust --analysis-timeout.
func TestKotlinSequenceNestedOverloadedCallsStayLinear(t *testing.T) {
	expr := "1"
	for range 40 {
		expr = "f(" + expr + ")"
	}
	source := "package p\nfun f(x: Int): Int = x\nfun f(x: String): Int = 0\nfun use() { " + expr + " }\n"
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	p, err := AnalyzeSequence(ctx, []sequence.Source{{Path: "a.kt", Root: "r", Content: []byte(source)}})
	if err != nil {
		t.Fatal(err)
	}
	if calls := len(flatten(byLocal(t, p, "use").Body)); calls != 40 {
		t.Fatalf("calls = %d, want 40", calls)
	}
}

// kotlinx.coroutines declares cancel and ensureActive on CoroutineScope: on
// that inner implicit receiver they win over the members of the outer
// class, which stay candidates. A name no receiver or import supplies still
// binds to the outer member.
func TestKotlinSequenceGateCoroutineScopeExtensionsShadowOuterMembers(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

import kotlinx.coroutines.*

class Job2 {
    fun cancel() {}
    fun ensureActive() {}
    fun refresh() {}

    fun start(scope: CoroutineScope) {
        scope.launch {
            cancel()
            ensureActive()
            refresh()
        }
    }

    suspend fun ctx() {
        withContext(Dispatchers.IO) {
            cancel()
            refresh()
        }
    }
}
`})
	launched := lambdaOf(t, p, "Job2.start/lambda").Body
	ctx := byLocal(t, p, "Job2.ctx").Body
	for _, c := range []struct {
		body        []sequence.Event
		label, cand string
	}{{launched, "cancel", "p.Job2.cancel()"}, {launched, "ensureActive", "p.Job2.ensureActive()"}, {ctx, "cancel", "p.Job2.cancel()"}} {
		e := callNamed(t, c.body, c.label)
		requireBinding(t, e, "unresolved", "", c.cand)
		if !strings.Contains(e.Evidence, "precision gate: kotlinx.coroutines declares "+c.label) {
			t.Errorf("%s: evidence %q", c.label, e.Evidence)
		}
	}
	requireBinding(t, callNamed(t, launched, "Job2.refresh"), "direct", "p.Job2.refresh()")
	requireBinding(t, callNamed(t, ctx, "Job2.refresh"), "direct", "p.Job2.refresh()")
}

// An explicitly imported name from outside the selection may be an
// extension on the inner implicit receiver, which wins over the outer
// member; a name without such an import binds to the outer member.
func TestKotlinSequenceGateImportedExtensionShadowsOuterMember(t *testing.T) {
	p := analyzeKotlin(t, map[string]string{"a.kt": `package p

import com.lib.toJson

class U

class Api {
    fun toJson() {}
    fun helper() {}

    fun use(u: U) {
        with(u) {
            toJson()
            helper()
        }
    }
}
`})
	body := byLocal(t, p, "Api.use").Body
	e := callNamed(t, body, "toJson")
	requireBinding(t, e, "unresolved", "", "p.Api.toJson()")
	if !strings.Contains(e.Evidence, "precision gate: com.lib.toJson") {
		t.Errorf("evidence %q", e.Evidence)
	}
	requireBinding(t, callNamed(t, body, "Api.helper"), "direct", "p.Api.helper()")
}
