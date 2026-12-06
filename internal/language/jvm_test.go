package language

import (
	"slices"
	"strings"
	"testing"

	"github.com/Mino829/umlgen/internal/language/langspec"
	"github.com/Mino829/umlgen/internal/model"
)

func TestJVMGroupParser(t *testing.T) {
	for _, name := range []string{"jvm", " JVM "} {
		parser, err := ForName(name)
		if err != nil || parser.Spec() != langspec.JVM {
			t.Fatalf("ForName(%q) = %v, %v", name, parser, err)
		}
	}
	parser, _ := ForName("jvm")
	for path, want := range map[string]bool{"A.java": true, "B.kt": true, "build.gradle.kts": false, "a.go": false} {
		if got := parser.MatchesPath(path); got != want {
			t.Errorf("MatchesPath(%q) = %v, want %v", path, got, want)
		}
	}
	if ForRun(parser) != parser {
		t.Error("ForRun changed the stateless jvm parser")
	}
	selected, err := Select("jvm", []string{t.TempDir()}, nil, nil)
	if err != nil || selected.Name() != "jvm" {
		t.Fatalf("Select(jvm) = %v, %v", selected, err)
	}
	if _, err := parser.ParseSource("a.go", []byte("package a\n")); err == nil || !strings.Contains(err.Error(), "not a Java and Kotlin source") {
		t.Errorf("ParseSource(a.go) error = %v", err)
	}
	java, err := parser.ParseSource("A.java", []byte("package p; class A {}"))
	if err != nil || java.Language != "java" {
		t.Fatalf("Java unit = %+v, %v", java, err)
	}
	kt, err := parser.ParseSource("B.kt", []byte("package p\nclass B"))
	if err != nil || kt.Language != "kotlin" {
		t.Fatalf("Kotlin unit = %+v, %v", kt, err)
	}
	members := Members(parser)
	if len(members) != 2 || ForPath(parser, "B.kt").Name() != "kotlin" || ForPath(parser, "A.java").Name() != "java" {
		t.Errorf("Members/ForPath = %v", members)
	}
	if single, _ := ForName("go"); len(Members(single)) != 1 || ForPath(single, "x.kt") != single {
		t.Error("a single language is its own member")
	}
}

func TestForNameHintsAtJVMForLists(t *testing.T) {
	for _, name := range []string{"java,kotlin", "kotlin, java"} {
		_, err := ForName(name)
		if err == nil || !strings.Contains(err.Error(), "use --language jvm") {
			t.Errorf("ForName(%q) error = %v", name, err)
		}
	}
	if _, err := ForName("java,go"); err == nil || !strings.Contains(err.Error(), "unsupported language") {
		t.Errorf("ForName(java,go) error = %v", err)
	}
}

func TestLanguageGroupInvariants(t *testing.T) {
	if slices.Contains(langspec.All(), langspec.JVM) || langspec.ForExtension("X.java") != langspec.Java || langspec.ForExtension("X.kt") != langspec.Kotlin {
		t.Error("a group leaked into the registry")
	}
	for _, group := range langspec.Groups() {
		var extensions []string
		for _, member := range group.Members {
			extensions = append(extensions, member.Extensions...)
			if member.PackageSeparator != group.PackageSeparator || member.InheritsMemberTypes != group.InheritsMemberTypes ||
				member.ModuleFile != "" || member.Namespaces || member.FileScopedNames || member.Linked() || member.StructuralImplementations {
				t.Errorf("%s member %s has an incompatible package model", group.Name, member.Name)
			}
		}
		if !slices.Equal(extensions, group.Extensions) {
			t.Errorf("%s extensions = %v, want %v", group.Name, group.Extensions, extensions)
		}
		if group.BuiltinTypes != nil || group.CollectionTypes != nil || group.OptionalTypes != nil {
			t.Errorf("%s has reference tables", group.Name)
		}
	}
	if !langspec.JVM.Covers("java") || !langspec.JVM.Covers("jvm") || langspec.JVM.Covers("go") {
		t.Error("Covers")
	}
	if !langspec.SharePackages("jvm", "kotlin") || !langspec.SharePackages("java", "jvm") ||
		!langspec.SharePackages("go", "go") || langspec.SharePackages("java", "kotlin") {
		t.Error("SharePackages")
	}
}

func TestJVMFinalizeClassifiesJavaInterfaces(t *testing.T) {
	parser, _ := ForName("jvm")
	parse := func(path, source string) []model.Type {
		unit, err := parser.ParseSource(path, []byte(source))
		if err != nil {
			t.Fatal(err)
		}
		return unit.Types
	}
	var types []model.Type
	types = append(types, parse("p/JavaIface.java", "package p; public interface JavaIface {}")...)
	types = append(types, parse("p/JavaBase.java", "package p; public class JavaBase { public JavaBase(long id) {} }")...)
	types = append(types, parse("p/A.java", "package p; public class A extends JavaBase {}")...)
	types = append(types, parse("p/L.kt", "package p\nclass L : JavaIface, JavaBase {\n    constructor(id: Long) : super(id)\n}\n")...)
	for _, typ := range parser.Finalize(types, false) {
		switch typ.Name {
		case "L":
			if len(typ.Implements) != 1 || typ.Implements[0].Name != "JavaIface" || len(typ.Extends) != 1 || typ.Extends[0].Name != "JavaBase" {
				t.Errorf("L extends %v implements %v", typ.Extends, typ.Implements)
			}
		case "A":
			if len(typ.Extends) != 1 || typ.Extends[0].Name != "JavaBase" || len(typ.Implements) != 0 {
				t.Errorf("A extends %v implements %v", typ.Extends, typ.Implements)
			}
		}
	}
}
