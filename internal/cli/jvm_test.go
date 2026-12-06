package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func jvmFixture(t *testing.T, parts ...string) string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join(append([]string{"..", "..", "testdata", "jvm", "mixed"}, parts...)...))
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func requireContains(t *testing.T, text string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Errorf("output lacks %q:\n%s", want, text)
		}
	}
}

func TestJVMClassDiagramRelatesJavaAndKotlin(t *testing.T) {
	project := jvmFixture(t, "project")
	output := filepath.Join(t.TempDir(), "class.puml")
	t.Setenv("UMLGEN_CACHE_DIR", filepath.Join(t.TempDir(), "cache"))
	result := packageCLISuccess(t, "class", project, "--language", "jvm", "--show-relation-labels", "--no-cache", "--verbose", "-o", output)
	requireContains(t, result.stdout, "Language: Java and Kotlin", "Found 13 Java and Kotlin files")
	diagram := packageCLIRead(t, output)
	const domain, service, web, persistence = "T_com_acme_domain_", "T_com_acme_service_", "T_com_acme_web_", "T_com_acme_persistence_"
	requireContains(t, diagram,
		// Kotlin implements a Java interface; Java extends a Kotlin class.
		domain+"Entity <|.. "+domain+"Customer",
		domain+"Customer <|-- "+domain+"VipCustomer",
		// Kotlin extends Java classes, including an inherited nested type.
		service+"BaseService <|-- "+service+"OrderService",
		service+"Handlers <|-- "+web+"Routes",
		web+"Routes ..> \"1\" "+service+"Handlers_Result : returns ok",
		// Java implements a Kotlin interface.
		service+"OrderRepository <|.. "+persistence+"JpaOrderRepository",
		// Fields, parameters and returns across languages.
		domain+"Order --> \"1\" "+domain+"Customer : field customer",
		domain+"Order --> \"*\" "+domain+"LineItem : field items",
		domain+"LineItem --> \"1\" T_com_acme_catalog_Product : field product",
		web+"OrderController --> \"1\" "+service+"OrderService : field service",
		service+"OrderService --> \"1\" "+service+"OrderRepository : field repository",
		service+"OrderService ..> \"0..1\" "+domain+"Order : returns load",
		persistence+"JpaOrderRepository ..> \"1\" "+domain+"Order : parameter save<U+0028>order<U+0029>",
	)
}

func TestJVMSingleLanguageRunsStayWithinOneLanguage(t *testing.T) {
	output := filepath.Join(t.TempDir(), "class.puml")
	packageCLISuccess(t, "class", jvmFixture(t, "project"), "--language", "java", "--no-cache", "--quiet", "-o", output)
	diagram := packageCLIRead(t, output)
	if strings.Contains(diagram, `"Customer" as`) || !strings.Contains(diagram, `"Order" as`) {
		t.Fatalf("a Java run drew Kotlin types or lost Java types:\n%s", diagram)
	}
}

func TestJVMListHintAndAutoUnchanged(t *testing.T) {
	result := packageCLIRun("class", jvmFixture(t, "project"), "--language", "java,kotlin", "--no-cache")
	if result.code == exitOK || result.err == nil || !strings.Contains(result.err.Error(), "use --language jvm") {
		t.Fatalf("comma list: code=%d err=%v", result.code, result.err)
	}
	// auto keeps choosing one language for mixed sources, as before jvm:
	// Java here, without the Kotlin types.
	output := filepath.Join(t.TempDir(), "auto.puml")
	packageCLISuccess(t, "class", jvmFixture(t, "project", "src"), "--language", "auto", "--no-cache", "--quiet", "-o", output)
	if diagram := packageCLIRead(t, output); strings.Contains(diagram, `"Customer" as`) || !strings.Contains(diagram, `"Order" as`) {
		t.Fatalf("auto changed its choice for mixed sources:\n%s", diagram)
	}
}

func TestJVMPackageDiagramHasCrossLanguageDependencies(t *testing.T) {
	output := filepath.Join(t.TempDir(), "package.puml")
	packageCLISuccess(t, "package", jvmFixture(t, "project"), "--language", "jvm", "--dependency-source", "both", "--external", "show", "--no-cache", "--quiet", "-o", output)
	diagram := packageCLIRead(t, output)
	alias := map[string]string{}
	for _, match := range regexp.MustCompile(`package "com<U\+002E>acme<U\+002E>(\w+)" as (PKG_\d+)`).FindAllStringSubmatch(diagram, -1) {
		alias[match[1]] = match[2]
	}
	for _, edge := range [][2]string{{"web", "service"}, {"service", "domain"}, {"domain", "catalog"}, {"persistence", "service"}} {
		from, to := alias[edge[0]], alias[edge[1]]
		if from == "" || to == "" || !strings.Contains(diagram, from+" --> "+to+" : ") {
			t.Errorf("package dependency %s -> %s missing:\n%s", edge[0], edge[1], diagram)
		}
	}
}

func TestJVMExplainNamesEachLanguage(t *testing.T) {
	output := filepath.Join(t.TempDir(), "class.puml")
	result := packageCLISuccess(t, "class", jvmFixture(t, "project"), "--language", "jvm", "--no-cache", "--quiet", "--explain", "-o", output)
	requireContains(t, result.stdout, "Language: Java and Kotlin", "Kotlin class inheritance:", "Java class inheritance:")
}

func TestJVMCacheIsSharedPerMemberLanguage(t *testing.T) {
	cache := filepath.Join(t.TempDir(), "cache")
	t.Setenv("UMLGEN_CACHE_DIR", cache)
	output := filepath.Join(t.TempDir(), "class.puml")
	args := []string{"class", jvmFixture(t, "project"), "--language", "jvm", "--verbose", "-o", output}
	packageCLISuccess(t, args...)
	second := packageCLISuccess(t, args...)
	requireContains(t, second.stdout, "Cache hits: 13, misses: 0")
	for _, name := range []string{"java", "kotlin"} {
		if info, err := os.Stat(filepath.Join(cache, name)); err != nil || !info.IsDir() {
			t.Errorf("cache directory %s: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(cache, "jvm")); !os.IsNotExist(err) {
		t.Errorf("a jvm cache directory exists: %v", err)
	}
}

func TestJVMDiffCommands(t *testing.T) {
	root := t.TempDir()
	runGit(t, root, "init")
	runGit(t, root, "config", "user.email", "umlgen@example.test")
	runGit(t, root, "config", "user.name", "umlgen test")
	packageCLIWrite(t, filepath.Join(root, "src", "app", "Service.kt"), "package app\n\nimport domain.Item\n\nclass Service(val item: Item)\n")
	packageCLIWrite(t, filepath.Join(root, "src", "domain", "Item.java"), "package domain;\n\npublic class Item {}\n")
	runGit(t, root, "add", ".")
	runGit(t, root, "commit", "-m", "base")
	packageCLIWrite(t, filepath.Join(root, "src", "app", "Service.kt"), "package app\n\nimport domain.Item\nimport domain.Order\n\nclass Service(val item: Item, val orders: List<Order>)\n")
	packageCLIWrite(t, filepath.Join(root, "src", "domain", "Order.java"), "package domain;\n\npublic class Order {}\n")
	t.Chdir(root)
	t.Setenv("UMLGEN_CACHE_DIR", filepath.Join(root, ".cache"))

	classOutput := filepath.Join(root, "changes.puml")
	packageCLISuccess(t, "diff", "HEAD", "src", "--language", "jvm", "-o", classOutput, "--show-relation-labels")
	requireContains(t, packageCLIRead(t, classOutput),
		`class "Service" as T_app_Service #lightyellow`,
		`class "Order" as T_domain_Order #palegreen`,
		`T_app_Service --> "*" T_domain_Order : field orders`,
	)

	runGit(t, root, "add", ".")
	runGit(t, root, "commit", "-m", "orders")
	packageOutput := filepath.Join(root, "package-changes.puml")
	packageCLISuccess(t, "diff", "HEAD~1...HEAD", "src", "--language", "jvm", "--diagram", "package", "--dependency-source", "both", "--no-cache", "-o", packageOutput)
	requireContains(t, packageCLIRead(t, packageOutput), "before: types=2; imports=1; after: types=4; imports=2")

	report := packageCLISuccess(t, "diff", "HEAD~1...HEAD", "src", "--language", "jvm", "--report", "relationships")
	requireContains(t, report.stdout, "Class relationship changes (Java and Kotlin)", "domain.Order")
}

func TestJVMWatchPlanObservesJavaAndKotlin(t *testing.T) {
	root := watchTestRoot(t)
	t.Chdir(root)
	packageCLIWrite(t, "src/A.kt", "class A")
	packageCLIWrite(t, "src/B.java", "class B {}")
	packageCLIWrite(t, "src/build.gradle.kts", "plugins {}")
	packageCLIWrite(t, "src/main.go", "package main")
	plan := watchTestPlan(t, watchTestRequest(t, "src", "--language", "jvm"))
	for _, name := range []string{"A.kt", "B.java"} {
		if _, ok := plan.snapshot[filepath.Join(root, "src", name)]; !ok {
			t.Errorf("%s was not observed: %v", name, plan.snapshot)
		}
	}
	for _, name := range []string{"build.gradle.kts", "main.go"} {
		if _, ok := plan.snapshot[filepath.Join(root, "src", name)]; ok {
			t.Errorf("%s was observed", name)
		}
	}
}

func TestJVMComponentDiagram(t *testing.T) {
	definition, err := filepath.Abs(filepath.Join("..", "..", "testdata", "component", "jvm", "architecture.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(t.TempDir(), "components.puml")
	result := packageCLISuccess(t, "component", jvmFixture(t, "project"), "--language", "jvm", "--boundary-config", definition, "--no-cache", "-o", output)
	if result.stderr != "" {
		t.Fatalf("stderr = %s", result.stderr)
	}
	diagram := packageCLIRead(t, output)
	requireContains(t, diagram, "Web", "Services", "Domain", "Catalog", "Persistence", "source package dependencies")
	if strings.Contains(diagram, "<<unassigned>>") {
		t.Errorf("a package matched no component:\n%s", diagram)
	}
}

func TestJVMSemanticDiagramsAreUnsupported(t *testing.T) {
	root := t.TempDir()
	packageCLIWrite(t, filepath.Join(root, "Flow.kt"), "class Flow { fun run() {} }\n")
	definition := filepath.Join(root, "machine.yaml")
	packageCLIWrite(t, definition, "version: 1\ntype: Flow\nfield: phase\ninitial: closed\nstates:\n  - name: closed\n    value: CLOSED\n  - name: open\n    value: OPEN\ntransitions:\n  - from: closed\n    to: open\n    event: Connect\n")
	for _, args := range [][]string{
		{"sequence", root, "--entry=Flow.run"},
		{"activity", root, "--function=Flow.run"},
		{"state", root, "--state-config", definition},
	} {
		t.Run(args[0], func(t *testing.T) {
			output := filepath.Join(t.TempDir(), "out.puml")
			result := packageCLIRun(append(args, "--language=jvm", "-o", output)...)
			want := args[0] + " diagrams do not support Java and Kotlin sources; supported languages: " + supportedSemanticLanguages(args[0])
			if result.code != exitArgs || result.err == nil || result.err.Error() != want {
				t.Fatalf("code=%d err=%v, want exit %d and %q", result.code, result.err, exitArgs, want)
			}
			if _, err := os.Stat(output); !os.IsNotExist(err) {
				t.Fatalf("expected no output file, stat error: %v", err)
			}
		})
	}
}
