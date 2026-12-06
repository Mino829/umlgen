package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func kotlinFixture(t *testing.T, parts ...string) string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join(append([]string{"..", "..", "testdata", "kotlin", "compatibility"}, parts...)...))
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func requireGolden(t *testing.T, got, goldenPath string) {
	t.Helper()
	want := strings.ReplaceAll(packageCLIRead(t, goldenPath), "\r\n", "\n")
	if got != want {
		t.Fatalf("diagram does not match %s\n--- got ---\n%s\n--- want ---\n%s", goldenPath, got, want)
	}
}

func TestKotlinCompatibilityFixtureGoldenDiagrams(t *testing.T) {
	project := kotlinFixture(t, "project")
	work := t.TempDir()
	t.Setenv("UMLGEN_CACHE_DIR", filepath.Join(work, "cache"))

	classOutput := filepath.Join(work, "class-diagram.puml")
	// The build.gradle.kts beside the sources is a project marker, not a
	// source: its declaration must not appear and auto detection picks Kotlin.
	for _, cache := range []string{"--no-cache", "--verbose"} {
		result := packageCLISuccess(t, "class", project, "--show-relation-labels", cache, "-o", classOutput)
		if result.stderr != "" || !strings.Contains(result.stdout, "Found 7 Kotlin files") ||
			!strings.Contains(result.stdout, "Detected 12 classes and 4 interfaces") {
			t.Fatalf("stdout=%s\nstderr=%s", result.stdout, result.stderr)
		}
		requireGolden(t, packageCLIRead(t, classOutput), kotlinFixture(t, "expected", "class-diagram.puml"))
	}

	packageOutput := filepath.Join(work, "package-diagram.puml")
	packageCLISuccess(t, "package", project, "--dependency-source=both", "--external=show", "--no-cache", "--quiet", "-o", packageOutput)
	requireGolden(t, packageCLIRead(t, packageOutput), kotlinFixture(t, "expected", "package-diagram.puml"))

	explained := packageCLISuccess(t, "class", project, "--language", "kotlin", "--no-cache", "--quiet", "--explain", "-o", classOutput)
	for _, want := range []string{
		"Language: Kotlin",
		"Kotlin class inheritance: com.acme.sales.LegacyOrder extends superclass Order<Long>.",
		"Explicit implementation: com.acme.sales.LegacyOrder declares that it implements Auditable.",
		`com.acme.sales.RushOrder [implementation, unresolved]: reference="java.io.Serializable"`,
		"Field owner holds a value of declared type User?, referencing com.acme.support.User.",
	} {
		if !strings.Contains(explained.stdout, want) {
			t.Errorf("explanation lacks %q:\n%s", want, explained.stdout)
		}
	}
}

func TestKotlinConstructorPropertyInference(t *testing.T) {
	root := t.TempDir()
	t.Setenv("UMLGEN_CACHE_DIR", filepath.Join(root, "cache"))
	packageCLIWrite(t, filepath.Join(root, "Domain.kt"), `package domain
class Item
class Box<T>(val value: T)
class lowercase
object Factory { fun Create(): Item = Item() }
`)
	packageCLIWrite(t, filepath.Join(root, "Service.kt"), `package app
import domain.Item as Alias
import domain.Box
import domain.Factory
import domain.lowercase

class Service {
    private val direct = Alias()
    val qualified = domain.Item()
    val generic = Box(Alias())
    val explicit = Box<Alias>(Alias())
    val declared: Alias = Alias()
    val missing = Missing()
    val lower = lowercase()
    val factory = Factory.Create()
    val chained = Alias().toString()
}
`)
	output := filepath.Join(root, "class.puml")
	for range 2 { // Cold and cached syntax must resolve against the same inputs.
		result := packageCLISuccess(t, "class", root, "--language", "kotlin", "--explain", "--show-relation-labels", "-o", output)
		diagram := packageCLIRead(t, output)
		for _, want := range []string{
			"-direct: Alias\n", "+qualified: domain<U+002E>Item\n", "+generic: Box\n", "+explicit: Box\n",
			"+declared: Alias\n", "+missing\n", "+lower\n", "+factory: Item\n", "+chained\n",
			`T_app_Service --> "1" T_domain_Item : field direct`,
			`T_app_Service --> "1" T_domain_Item : field qualified`,
			`T_app_Service --> "1" T_domain_Box : field generic`,
			`T_app_Service --> "1" T_domain_Box : field explicit`,
		} {
			if !strings.Contains(diagram, want) {
				t.Errorf("diagram lacks %q:\n%s", want, diagram)
			}
		}
		for _, want := range []string{
			"Inferred property direct: constructor call Alias references domain.Item.",
			"Inferred property qualified: constructor call domain.Item references domain.Item.",
			"Inferred property factory: call Factory.Create returns Item, referencing domain.Item.",
			"Field declared holds a value of declared type Alias, referencing domain.Item.",
		} {
			if !strings.Contains(result.stdout, want) {
				t.Errorf("explanation lacks %q:\n%s", want, result.stdout)
			}
		}
		for _, unwanted := range []string{`reference="Missing"`, `reference="Factory.Create"`} {
			if strings.Contains(result.stdout, unwanted) {
				t.Errorf("unexpected reference diagnostic %q:\n%s", unwanted, result.stdout)
			}
		}
		for _, field := range []string{"generic", "explicit"} {
			if unwanted := `T_app_Service --> "1" T_domain_Item : field ` + field; strings.Contains(diagram, unwanted) {
				t.Errorf("unexpected generic argument relation %q:\n%s", unwanted, diagram)
			}
		}
	}
}

func TestKotlinCallablePropertyInference(t *testing.T) {
	root := t.TempDir()
	t.Setenv("UMLGEN_CACHE_DIR", filepath.Join(root, "cache"))
	packageCLIWrite(t, filepath.Join(root, "Domain.kt"), `package domain
class Column<T>
class EntityID<T>
object Cities
open class Table {
    protected fun varchar(name: String, size: Int): Column<String> = TODO()
    fun reference(name: String, target: Cities): Column<EntityID<Int>> = TODO()
    fun same(value: String): Column<String> = TODO()
    fun same(value: Int): Column<String> = TODO()
    fun ambiguous(value: String): Column<String> = TODO()
    fun ambiguous(value: Int): EntityID<Int> = TODO()
    fun mixed(value: String): Column<String> = TODO()
    fun mixed(value: Int) = EntityID<Int>()
    fun <T> genericColumn(value: T): Column<T> = TODO()
    fun <T> independent(value: T): Column<String> = TODO()
    private fun hidden(): Column<String> = TODO()
}
open class IntEntity(id: EntityID<Int>)
class School { companion object }
object Students { val school: Column<Int> = TODO() }
open class SchoolGetter {
    operator fun getValue(owner: Any?, property: Any): School? = TODO()
    operator fun setValue(owner: Any?, property: Any, value: School?) {}
}
class SchoolDelegate : SchoolGetter()
class GenericDelegate<T> {
    operator fun getValue(owner: Any?, property: Any): T = TODO()
}
class NoGetter
infix fun School.Companion.referencedOn(column: Column<Int>): SchoolDelegate = TODO()
fun schoolDelegate(): SchoolDelegate = TODO()
fun genericDelegate(): GenericDelegate<School> = TODO()
fun noGetter(): NoGetter = TODO()
class Factory {
    companion object { fun create(): List<School> = TODO() }
}
`)
	packageCLIWrite(t, filepath.Join(root, "Root.kt"), `class School
fun rootSchool(): School = TODO()
`)
	packageCLIWrite(t, filepath.Join(root, "App.kt"), `package app
import domain.*
import domain.schoolDelegate as delegate
import rootSchool
class School
object Users : Table() {
    val name = varchar("name", 50)
    val city = reference("city", Cities)
    val agree = same(1)
    val conflict = ambiguous(1)
    val implicit = mixed(1)
    val generic = genericColumn("value")
    val independent = independent("value")
    val inaccessible = hidden()
    val many = Factory.create()
    val fromRoot = rootSchool()
}
class Student(id: EntityID<Int>) : IntEntity(id) {
    var school by domain.School referencedOn Students.school
    val regular by delegate()
    val dependent by genericDelegate()
    val missing by noGetter()
    val explicit: School = TODO()
}
`)
	output := filepath.Join(root, "class.puml")
	for range 2 { // Both fresh and cached signatures must retain declaration scope.
		result := packageCLISuccess(t, "class", root, "--language", "kotlin", "--explain", "--show-relation-labels", "-o", output)
		if result.stderr != "" {
			t.Fatal(result.stderr)
		}
		diagram := packageCLIRead(t, output)
		for _, want := range []string{
			`T_app_Users --> "1" T_domain_Column : field name`,
			`T_app_Users --> "1" T_domain_Column : field city`,
			`T_app_Users --> "1" T_domain_EntityID : field city`,
			`T_app_Users --> "1" T_domain_Column : field agree`,
			`T_app_Users --> "1" T_domain_Column : field independent`,
			`T_app_Users --> "*" T_domain_School : field many`,
			`T_app_Users --> "1" T_School : field fromRoot`,
			`T_app_Student --> "0..1" T_domain_School : field school`,
			`T_app_Student --> "0..1" T_domain_School : field regular`,
			`T_app_Student --> "1" T_app_School : field explicit`,
		} {
			if !strings.Contains(diagram, want) {
				t.Errorf("diagram lacks %q:\n%s", want, diagram)
			}
		}
		for _, name := range []string{"conflict", "implicit", "generic", "inaccessible", "dependent", "missing"} {
			if !strings.Contains(diagram, "+"+name+"\n") {
				t.Errorf("%s should have no inferred type:\n%s", name, diagram)
			}
		}
		for _, want := range []string{
			"Inferred property name: call varchar returns Column<String>, referencing domain.Column.",
			"Inferred property school: getValue on the delegate from domain.School referencedOn returns School?, referencing domain.School.",
			"Inferred property regular: getValue on the delegate from delegate returns School?, referencing domain.School.",
		} {
			if !strings.Contains(result.stdout, want) {
				t.Errorf("explanation lacks %q:\n%s", want, result.stdout)
			}
		}
	}
}

func TestKotlinClassMemberDisplay(t *testing.T) {
	root := t.TempDir()
	packageCLIWrite(t, filepath.Join(root, "Model.kt"), `package sample

class Item
class Holder
@Target(AnnotationTarget.TYPE)
annotation class Ann

sealed interface Contract {
    val pending: Int
    val ready: Int
        get() = 1
}

sealed class Host {
    abstract val status: Int
    fun Item.ext(x: Int): Int = x
    val Item.enabled: Boolean
        get() = true
    fun configure(block: suspend Holder.() -> Unit) {}
    fun configureAnnotated(block: @Ann suspend () -> Unit) {}
    fun configureAnnotatedReceiver(block: @Ann suspend Holder.() -> Unit) {}
}
`)
	output := filepath.Join(root, "class.puml")
	packageCLISuccess(t, "class", root, "--language", "kotlin", "--no-cache", "--show-relation-labels", "-o", output)
	diagram := packageCLIRead(t, output)
	for _, want := range []string{
		`interface "Contract" as T_sample_Contract <<sealed>>`,
		`"Host" as T_sample_Host <<sealed>>`,
		`{abstract} +pending: Int`, `+ready: Int`, `{abstract} +status: Int`,
		`+Item<U+002E>ext(x: Int): Int`, `+Item<U+002E>enabled: Boolean`,
		`+configure(block: suspend Holder<U+002E><U+0028><U+0029> <U+002D><U+003E> Unit)`,
		`+configureAnnotated(block: suspend <U+0028><U+0029> <U+002D><U+003E> Unit)`,
		`+configureAnnotatedReceiver(block: suspend Holder<U+002E><U+0028><U+0029> <U+002D><U+003E> Unit)`,
		`T_sample_Host ..> "1" T_sample_Holder : parameter configure<U+0028>block<U+0029>`,
	} {
		if !strings.Contains(diagram, want) {
			t.Errorf("diagram lacks %q:\n%s", want, diagram)
		}
	}
	for _, unwanted := range []string{`{abstract} +ready`, `T_sample_Item :`} {
		if strings.Contains(diagram, unwanted) {
			t.Errorf("diagram contains %q:\n%s", unwanted, diagram)
		}
	}
}

func TestKotlinEnumConstructorsAndWhereClauses(t *testing.T) {
	root := t.TempDir()
	packageCLIWrite(t, filepath.Join(root, "Model.kt"), `package sample

enum class Level(val weight: Int) {
    LOW(1), HIGH("2");

    constructor(text: String) : this(text.toInt())
}

abstract class Repo<T> where T : Comparable<T>, T : CharSequence {
    fun <N> pick(xs: List<N>): N where N : Number = xs.first()
}
`)
	output := filepath.Join(root, "class.puml")
	packageCLISuccess(t, "class", root, "--language", "kotlin", "--no-cache", "-o", output)
	diagram := packageCLIRead(t, output)
	for _, want := range []string{
		"-Level(weight: Int)\n",
		"-Level(text: String)\n",
		`"Repo<U+003C>T<U+003E> where T <U+003A> Comparable<U+003C>T<U+003E><U+002C> T <U+003A> CharSequence" as T_sample_Repo`,
		"+pick<U+003C>N<U+003E>(xs: List<U+003C>N<U+003E>): N where N <U+003A> Number\n",
	} {
		if !strings.Contains(diagram, want) {
			t.Errorf("diagram lacks %q:\n%s", want, diagram)
		}
	}
}

func TestKotlinComponentDiagram(t *testing.T) {
	definition, err := filepath.Abs(filepath.Join("..", "..", "testdata", "component", "kotlin", "architecture.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(t.TempDir(), "components.puml")
	result := packageCLISuccess(t, "component", kotlinFixture(t, "project"), "--boundary-config", definition, "--no-cache", "-o", output)
	if result.stderr != "" {
		t.Fatalf("stderr = %s", result.stderr)
	}
	diagram := packageCLIRead(t, output)
	for _, want := range []string{
		`component "Application\n1 source packages" as C0 <<configured>>`,
		`C0 --> C1 : source package dependencies\ntype records 6; import declarations 2`,
		`C0 --> C3 : source package dependencies\ntype records 3; import declarations 1`,
		`C1 --> C2 : source package dependencies\ntype records 2; import declarations 3`,
	} {
		if !strings.Contains(diagram, want) {
			t.Errorf("component diagram lacks %q:\n%s", want, diagram)
		}
	}
}

func TestKotlinSyntaxErrorsWarn(t *testing.T) {
	root := t.TempDir()
	packageCLIWrite(t, filepath.Join(root, "Valid.kt"), "package sample\nclass Valid\n")
	packageCLIWrite(t, filepath.Join(root, "Broken.kt"), packageCLIRead(t, kotlinFixture(t, "broken", "Broken.kt")))
	output := filepath.Join(root, "diagram.puml")
	result := packageCLISuccess(t, "class", root, "--no-cache", "-o", output)
	if !strings.Contains(result.stderr, "Warning: failed to parse") || !strings.Contains(result.stderr, "Kotlin syntax error at line 4") {
		t.Fatalf("stderr = %s", result.stderr)
	}
	if !strings.Contains(packageCLIRead(t, output), `class "Valid" as T_sample_Valid`) {
		t.Fatal("valid Kotlin source was not drawn")
	}
}

func TestKotlinDiffCommands(t *testing.T) {
	root := t.TempDir()
	runGit(t, root, "init")
	runGit(t, root, "config", "user.email", "umlgen@example.test")
	runGit(t, root, "config", "user.name", "umlgen test")
	packageCLIWrite(t, filepath.Join(root, "src", "app", "Service.kt"), "package app\n\nimport domain.Item\n\nclass Service(val item: Item)\n")
	packageCLIWrite(t, filepath.Join(root, "src", "domain", "Item.kt"), "package domain\n\nclass Item\n")
	packageCLIWrite(t, filepath.Join(root, "build.gradle.kts"), "plugins {}\n")
	runGit(t, root, "add", ".")
	runGit(t, root, "commit", "-m", "base")
	packageCLIWrite(t, filepath.Join(root, "src", "app", "Service.kt"), "package app\n\nimport domain.Item\nimport domain.Order\n\nclass Service(val item: Item, val orders: List<Order>)\n")
	packageCLIWrite(t, filepath.Join(root, "src", "domain", "Order.kt"), "package domain\n\nclass Order\n")
	// A changed build script is not a source change.
	packageCLIWrite(t, filepath.Join(root, "build.gradle.kts"), "plugins { kotlin(\"jvm\") }\n")
	t.Chdir(root)
	t.Setenv("UMLGEN_CACHE_DIR", filepath.Join(root, ".cache"))

	classOutput := filepath.Join(root, "changes.puml")
	result := packageCLISuccess(t, "diff", "HEAD", "src", "-o", classOutput, "--show-relation-labels")
	diagram := packageCLIRead(t, classOutput)
	for _, want := range []string{
		`class "Service" as T_app_Service #lightyellow`,
		`class "Order" as T_domain_Order #palegreen`,
		`T_app_Service --> "*" T_domain_Order : field orders`,
	} {
		if !strings.Contains(diagram, want) {
			t.Errorf("class diff lacks %q:\nstdout=%s\n%s", want, result.stdout, diagram)
		}
	}

	// Package diffs and relationship reports compare immutable commits only.
	runGit(t, root, "add", ".")
	runGit(t, root, "commit", "-m", "orders")
	packageOutput := filepath.Join(root, "package-changes.puml")
	packageCLISuccess(t, "diff", "HEAD~1...HEAD", "src", "--language", "kotlin", "--diagram", "package", "--dependency-source", "both", "--no-cache", "-o", packageOutput)
	if diagram := packageCLIRead(t, packageOutput); !strings.Contains(diagram, "before: types=2; imports=1; after: types=4; imports=2") {
		t.Fatalf("package diff = %s", diagram)
	}

	report := packageCLISuccess(t, "diff", "HEAD~1...HEAD", "src", "--language", "kotlin", "--report", "relationships")
	if !strings.Contains(report.stdout, "Class relationship changes (Kotlin)") || !strings.Contains(report.stdout, "domain.Order") {
		t.Fatalf("relationship report = %s", report.stdout)
	}
}

func TestKotlinWatchPlanSelectsKotlinSources(t *testing.T) {
	root := watchTestRoot(t)
	t.Chdir(root)
	packageCLIWrite(t, "src/A.kt", "class A")
	packageCLIWrite(t, "src/build.gradle.kts", "plugins {}")
	packageCLIWrite(t, "src/Other.java", "class Other {}")
	for _, args := range [][]string{{"src", "--language", "kotlin"}, {"src", "--language", "auto", "--exclude", "src/Other.java"}} {
		plan := watchTestPlan(t, watchTestRequest(t, args...))
		if _, ok := plan.snapshot[filepath.Join(root, "src", "A.kt")]; !ok || plan.empty {
			t.Fatalf("%q: Kotlin source not observed: %v", args, plan.snapshot)
		}
		if _, ok := plan.snapshot[filepath.Join(root, "src", "Other.java")]; ok {
			t.Fatalf("%q: watch observed a Java source", args)
		}
		// Only automatic selection observes project markers, which can
		// change the selected language; *.kts is never a source.
		_, marker := plan.snapshot[filepath.Join(root, "src", "build.gradle.kts")]
		if marker != (args[2] == "auto") {
			t.Fatalf("%q: build.gradle.kts observed=%v", args, marker)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "src", "A.kt"), []byte("class B"), 0o644); err != nil {
		t.Fatal(err)
	}
	req := watchTestRequest(t, "src", "--language", "kotlin")
	before := watchTestPlan(t, req)
	packageCLIWrite(t, "src/C.kt", "class C")
	if len(watchTestPlan(t, req).snapshot) == len(before.snapshot) {
		t.Fatal("new Kotlin source was not observed")
	}
}

func TestKotlinSemanticDiagramsAreUnsupported(t *testing.T) {
	root := t.TempDir()
	packageCLIWrite(t, filepath.Join(root, "Flow.kt"), "class Flow { fun run() {} }\n")
	definition := filepath.Join(root, "machine.yaml")
	packageCLIWrite(t, definition, "version: 1\ntype: Flow\nfield: phase\ninitial: closed\nstates:\n  - name: closed\n    value: CLOSED\n  - name: open\n    value: OPEN\ntransitions:\n  - from: closed\n    to: open\n    event: Connect\n")
	for _, args := range [][]string{
		{"activity", root, "--function=Flow.run"},
		{"state", root, "--state-config", definition},
	} {
		for _, selection := range []string{"--language=kotlin", "--language=auto"} {
			result := packageCLIRun(append(args, selection, "-o", filepath.Join(root, "out.puml"))...)
			want := args[0] + " diagrams do not support Kotlin sources; supported languages: " + supportedSemanticLanguages(args[0])
			if result.code != exitArgs || result.err == nil || result.err.Error() != want {
				t.Errorf("%s %s: code=%d err=%v, want exit %d and %q", args[0], selection, result.code, result.err, exitArgs, want)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(root, "out.puml")); !os.IsNotExist(err) {
		t.Fatalf("unsupported command wrote output: %v", err)
	}
}
