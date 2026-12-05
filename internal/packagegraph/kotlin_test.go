package packagegraph

import (
	"reflect"
	"testing"

	"github.com/Mino829/umlgen/internal/kotlin"
	"github.com/Mino829/umlgen/internal/relations"
)

func kotlinSource(t *testing.T, path, text string) Source {
	t.Helper()
	unit, err := kotlin.ParseSource(path, []byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return Source{Context: "root", Unit: unit}
}

// Kotlin imports name functions, properties, typealiases and members as well
// as types; each belongs to the package or type that qualifies it.
func TestKotlinMemberImportsBindToTheirOwners(t *testing.T) {
	app := kotlinSource(t, "App.kt", `package app

import util.formatDate
import util.toSlug
import util.MAX_SIZE
import util.Name
import util.Clock.now
import domain.User.Companion.create
import domain.Role.ADMIN
import util.Missing.value
import missing.helper

class App`)
	util := kotlinSource(t, "Util.kt", `package util

typealias Name = String
const val MAX_SIZE = 10
fun formatDate(): String = ""
fun String.toSlug(): String = this
object Clock { fun now(): Long = 0 }`)
	domain := kotlinSource(t, "User.kt", `package domain

class User { companion object { fun create() = User() } }
enum class Role { ADMIN }`)
	graph := javaBuild(t, []Source{app, util, domain}, Imports)
	if got := len(javaDependency(t, graph, packageID(app), packageID(util)).Imports); got != 5 {
		t.Errorf("app -> util imports = %d, want 5", got)
	}
	if got := len(javaDependency(t, graph, packageID(app), packageID(domain)).Imports); got != 2 {
		t.Errorf("app -> domain imports = %d, want 2", got)
	}
	if len(graph.Dependencies) != 2 {
		t.Errorf("dependencies = %+v", graph.Dependencies)
	}
	// A member of an unknown type stays unresolved even under an analyzed
	// package, which may still declare that type; an unknown package does not
	// bind at all.
	var unresolved []string
	for _, diagnostic := range graph.Diagnostics {
		if diagnostic.Status == Unresolved {
			unresolved = append(unresolved, diagnostic.Reference)
		}
	}
	if len(unresolved) != 2 || unresolved[0] != "util.Missing.value" || unresolved[1] != "missing.helper" {
		t.Fatalf("unresolved imports = %q, diagnostics = %+v", unresolved, graph.Diagnostics)
	}
}

// A receiver function type depends on its receiver, and a supertype the
// parser could not classify implements an analysed interface, as in class
// diagrams.
func TestKotlinReceiverTypesAndUnclassifiedSupertypes(t *testing.T) {
	api := kotlinSource(t, "Api.kt", `package api

interface Listener { fun on() }
open class Base
class Config`)
	view := kotlinSource(t, "View.kt", `package view

import api.Base
import api.Config
import api.Listener

class View : Listener, Base { constructor(x: Int) : super(); override fun on() {} }
expect class Port : Listener
class Server { fun configure(block: Config.() -> Unit) {} }`)
	graph := javaBuild(t, []Source{api, view}, DeclaredTypes)
	got := map[string]relations.Kind{}
	for _, relation := range javaDependency(t, graph, packageID(view), packageID(api)).TypeRelations {
		got[relation.From+" "+relation.Label] = relation.Kind
	}
	want := map[string]relations.Kind{
		"view.View ":                   relations.Implementation,
		"view.Port ":                   relations.Implementation,
		"view.Server configure(block)": relations.Parameter,
	}
	for key, kind := range want {
		if got[key] != kind {
			t.Errorf("relation %q = %q, want %q (all: %v)", key, got[key], kind, got)
		}
	}
	if len(graph.Diagnostics) != 0 {
		t.Errorf("diagnostics = %+v", graph.Diagnostics)
	}
}

// A body sees the member types its supertypes declare or inherit, also those
// of another package, and a companion's header those of its containing
// class. A public type an analysed on-demand import supplies binds despite an
// unknown on-demand import, which cannot supply the same name in compiling
// code; a less visible one may be inaccessible and stays ambiguous.
func TestKotlinInheritedMemberTypesAndOnDemandImports(t *testing.T) {
	core := kotlinSource(t, "Core.kt", `package core

abstract class Root { interface Key }
abstract class Dialect : Root() { abstract class NameProvider(val name: String) }
open class Table
internal class Secret`)
	vendor := kotlinSource(t, "Vendor.kt", `package vendor

import core.*
import java.util.*

class H2 : Dialect() {
    val key: Key? = null
    val secret: Secret? = null
    companion object : NameProvider("H2")
}
class Users : Table()`)
	graph := javaBuild(t, []Source{core, vendor}, DeclaredTypes)
	got := map[string]bool{}
	for _, relation := range javaDependency(t, graph, packageID(vendor), packageID(core)).TypeRelations {
		got[relation.From+"|"+relation.Label+"|"+relation.To] = true
	}
	want := map[string]bool{
		"vendor.H2||core.Dialect":                        true,
		"vendor.H2|key|core.Root.Key":                    true,
		"vendor.H2.Companion||core.Dialect.NameProvider": true,
		"vendor.Users||core.Table":                       true,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("relations = %v, want %v", got, want)
	}
	if len(graph.Diagnostics) != 1 || graph.Diagnostics[0].Reference != "Secret" || graph.Diagnostics[0].Status != Ambiguous {
		t.Errorf("diagnostics = %+v", graph.Diagnostics)
	}
}
