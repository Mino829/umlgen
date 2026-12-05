package packagegraph

import (
	"testing"

	"github.com/Mino829/umlgen/internal/kotlin"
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
