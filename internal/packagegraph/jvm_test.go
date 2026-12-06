package packagegraph

import (
	"strings"
	"testing"

	"github.com/Mino829/umlgen/internal/golang"
	"github.com/Mino829/umlgen/internal/java"
	"github.com/Mino829/umlgen/internal/kotlin"
	"github.com/Mino829/umlgen/internal/relations"
)

func jvmSource(t *testing.T, context, path, text string) Source {
	t.Helper()
	parse := java.ParseSource
	if strings.HasSuffix(path, ".kt") {
		parse = kotlin.ParseSource
	}
	unit, err := parse(path, []byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return Source{Context: context, Unit: unit, Language: "jvm"}
}

func jvmID(context, name string) PackageID {
	return PackageID{Language: "jvm", Context: context, Name: name}
}

func TestJVMSourcesShareOnePackage(t *testing.T) {
	a := jvmSource(t, "root", "A.java", "package com.acme; class A {}")
	b := jvmSource(t, "root", "B.kt", "package com.acme\nclass B")
	graph := javaBuild(t, []Source{a, b}, Both)
	if len(graph.Packages) != 1 || graph.Packages[0].ID != jvmID("root", "com.acme") || len(graph.Packages[0].Files) != 2 {
		t.Fatalf("packages = %+v", graph.Packages)
	}
}

func TestJVMDependenciesResolveBothWays(t *testing.T) {
	app := jvmSource(t, "root", "App.kt", "package app\nimport lib.Base\nimport lib.Api\nclass App(val base: Base) : Api\n")
	lib := jvmSource(t, "root", "Base.java", "package lib; public class Base { Impl impl; }")
	api := jvmSource(t, "root", "Api.java", "package lib; public interface Api {}")
	impl := jvmSource(t, "root", "Impl.kt", "package impl\nclass Impl")
	back := jvmSource(t, "root", "Back.java", "package lib; import impl.Impl; public class Back { Impl value; }")
	graph := javaBuild(t, []Source{app, lib, api, impl, back}, Both)
	appToLib := javaDependency(t, graph, jvmID("root", "app"), jvmID("root", "lib"))
	if len(appToLib.Imports) != 2 {
		t.Errorf("app -> lib imports = %d, want 2", len(appToLib.Imports))
	}
	// The unparenthesised Kotlin supertype of a Java interface is an implementation.
	implemented := false
	for _, relation := range appToLib.TypeRelations {
		implemented = implemented || relation.Kind == relations.Implementation && relation.To == "lib.Api"
	}
	if !implemented {
		t.Errorf("no implementation relation to the Java interface: %+v", appToLib.TypeRelations)
	}
	javaDependency(t, graph, jvmID("root", "lib"), jvmID("root", "impl"))
}

func TestJVMKotlinMemberImportBindsToJavaOwner(t *testing.T) {
	app := jvmSource(t, "root", "App.kt", "package app\nimport util.Constants.MAX\nclass App")
	util := jvmSource(t, "root", "Constants.java", "package util; public class Constants { public static final int MAX = 1; }")
	graph := javaBuild(t, []Source{app, util}, Imports)
	if got := len(javaDependency(t, graph, jvmID("root", "app"), jvmID("root", "util")).Imports); got != 1 {
		t.Errorf("imports = %d, want 1", got)
	}
}

func TestJVMImplicitImportsFollowEachFile(t *testing.T) {
	kt := jvmSource(t, "root", "Use.kt", "package app\nclass Use(val x: Pair)")
	pair := jvmSource(t, "root", "Pair.java", "package kotlin; public class Pair {}")
	lang := jvmSource(t, "root", "Thread.java", "package java.lang; public class Thread {}")
	javaUse := jvmSource(t, "root", "JavaUse.java", "package app; public class JavaUse { Pair p; Thread t; }")
	graph := javaBuild(t, []Source{kt, pair, lang, javaUse}, DeclaredTypes)
	javaDependency(t, graph, jvmID("root", "app"), jvmID("root", "kotlin"))
	javaDependency(t, graph, jvmID("root", "app"), jvmID("root", "java.lang"))
	pairEdge := javaDependency(t, graph, jvmID("root", "app"), jvmID("root", "kotlin"))
	for _, relation := range pairEdge.TypeRelations {
		if relation.From == "app.JavaUse" {
			t.Errorf("Java file resolved a Kotlin default import: %+v", relation)
		}
	}
}

func TestJVMSameTypeInTwoContextsIsAmbiguous(t *testing.T) {
	first := jvmSource(t, "one", "Dep.java", "package dep; public class Dep {}")
	second := jvmSource(t, "two", "Dep.kt", "package dep\nclass Dep")
	user := jvmSource(t, "one", "Other.kt", "package other\nimport dep.Dep\nclass Other(val dep: Dep)")
	graph := javaBuild(t, []Source{user, first, second}, Imports)
	found := false
	for _, diagnostic := range graph.Diagnostics {
		found = found || diagnostic.Status == Ambiguous
	}
	if !found {
		t.Errorf("no ambiguous diagnostic: %+v", graph.Diagnostics)
	}
}

func TestJVMRejectsForeignLanguages(t *testing.T) {
	unit, err := golang.ParseSource("a.go", []byte("package a\n"))
	if err != nil {
		t.Fatal(err)
	}
	unit.PackagePath = "a"
	if _, err := Build([]Source{{Context: "root", Unit: unit, Language: "jvm"}}, DeclaredTypes); err == nil || !strings.Contains(err.Error(), "does not belong to language") {
		t.Errorf("error = %v", err)
	}
	mixed := []Source{javaSource(t, "root", "A.java", "package a; class A {}"), jvmSource(t, "root", "B.kt", "package a\nclass B")}
	if _, err := Build(mixed, DeclaredTypes); err == nil || !strings.Contains(err.Error(), "single source language") {
		t.Errorf("error = %v", err)
	}
}
