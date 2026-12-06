package javacache

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Mino829/umlgen/internal/golang"
	"github.com/Mino829/umlgen/internal/java"
	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/relations"
	"github.com/Mino829/umlgen/internal/typescript"
)

func TestParseFileCachesAndInvalidatesContent(t *testing.T) {
	t.Setenv(cacheDirectoryEnv, filepath.Join(t.TempDir(), "cache"))
	source := filepath.Join(t.TempDir(), "Type.java")
	writeSource(t, source, "package sample; class First {}")

	cache, err := Open("1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	first, err := cache.ParseFile(source)
	if err != nil || first.Hit || len(first.Unit.Types) != 1 || first.Unit.Types[0].Name != "First" {
		t.Fatalf("first = %#v, err = %v", first, err)
	}
	entries, err := filepath.Glob(filepath.Join(os.Getenv(cacheDirectoryEnv), "java", "*.json"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries = %#v, err = %v", entries, err)
	}
	payload, err := os.ReadFile(entries[0])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(payload), source) || strings.Contains(string(payload), "package sample") {
		t.Fatalf("cache contains source path or source text: %s", payload)
	}
	second, err := cache.ParseFile(source)
	if err != nil || !second.Hit || second.Unit.Types[0].Source != source {
		t.Fatalf("second = %#v, err = %v", second, err)
	}

	writeSource(t, source, "package sample; class Second {}")
	changed, err := cache.ParseFile(source)
	if err != nil || changed.Hit || changed.Unit.Types[0].Name != "Second" {
		t.Fatalf("changed = %#v, err = %v", changed, err)
	}
}

func TestOpenForCachesGoSource(t *testing.T) {
	t.Setenv(cacheDirectoryEnv, filepath.Join(t.TempDir(), "cache"))
	source := filepath.Join(t.TempDir(), "user.go")
	writeSource(t, source, "package sample\ntype User struct{}\n")

	cache, err := OpenFor("1.0.0", "go", golang.SchemaVersion, golang.ParseSource)
	if err != nil {
		t.Fatal(err)
	}
	first, err := cache.ParseFile(source)
	if err != nil || first.Hit || len(first.Unit.Types) != 1 || first.Unit.Types[0].Name != "User" {
		t.Fatalf("first = %#v, err = %v", first, err)
	}
	second, err := cache.ParseFile(source)
	if err != nil || !second.Hit || second.Unit.Types[0].Source != source {
		t.Fatalf("second = %#v, err = %v", second, err)
	}
}

func TestOpenForRejectsLanguageGroups(t *testing.T) {
	t.Setenv(cacheDirectoryEnv, filepath.Join(t.TempDir(), "cache"))
	if _, err := OpenFor("1.0.0", "jvm", "schema", java.ParseSource); err == nil {
		t.Fatal("a language group opened a cache")
	}
}

func TestCacheInvalidatesVersionAndSchema(t *testing.T) {
	t.Setenv(cacheDirectoryEnv, filepath.Join(t.TempDir(), "cache"))
	source := filepath.Join(t.TempDir(), "Type.java")
	writeSource(t, source, "package sample; class Type {}")

	initial, err := Open("1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if result, parseErr := initial.ParseFile(source); parseErr != nil || result.Hit {
		t.Fatalf("initial = %#v, err = %v", result, parseErr)
	}
	if result, parseErr := initial.ParseFile(source); parseErr != nil || !result.Hit {
		t.Fatalf("warm = %#v, err = %v", result, parseErr)
	}

	reopened, err := Open("1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if result, parseErr := reopened.ParseFile(source); parseErr != nil || !result.Hit {
		t.Fatalf("reopened result = %#v, err = %v", result, parseErr)
	}

	newVersion, err := Open("1.1.0")
	if err != nil {
		t.Fatal(err)
	}
	if result, parseErr := newVersion.ParseFile(source); parseErr != nil || result.Hit {
		t.Fatalf("version result = %#v, err = %v", result, parseErr)
	}

	newSchema, err := OpenFor("1.0.0", "java", "new-parser-schema", initial.parse)
	if err != nil {
		t.Fatal(err)
	}
	if result, parseErr := newSchema.ParseFile(source); parseErr != nil || result.Hit {
		t.Fatalf("schema result = %#v, err = %v", result, parseErr)
	}
}

func setNow(t *testing.T, current time.Time) {
	t.Helper()
	previous := now
	now = func() time.Time { return current }
	t.Cleanup(func() { now = previous })
}

func writeAged(t *testing.T, path string, modified time.Time) {
	t.Helper()
	if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, modified, modified); err != nil {
		t.Fatal(err)
	}
}

// entryName returns a file name shaped like a cache entry.
func entryName(seed string) string {
	sum := sha256.Sum256([]byte(seed))
	return hex.EncodeToString(sum[:]) + entrySuffix
}

func TestOpenPrunesEntriesUnusedForMaxAge(t *testing.T) {
	root := filepath.Join(t.TempDir(), "cache")
	t.Setenv(cacheDirectoryEnv, root)
	dir := filepath.Join(root, "java")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 1, 31, 12, 0, 0, 0, time.UTC)
	stale := filepath.Join(dir, entryName("stale"))
	abandoned := filepath.Join(dir, entryPrefix+"123")
	fresh := filepath.Join(dir, entryName("fresh"))
	foreign := filepath.Join(dir, "notes.txt")
	foreignJSON := filepath.Join(dir, "settings.json")
	writeAged(t, stale, start.Add(-entryMaxAge-time.Minute))
	writeAged(t, abandoned, start.Add(-entryMaxAge-time.Minute))
	writeAged(t, fresh, start.Add(-entryMaxAge+time.Minute))
	writeAged(t, foreign, start.Add(-2*entryMaxAge))
	writeAged(t, foreignJSON, start.Add(-2*entryMaxAge))

	setNow(t, start)
	if _, err := Open("prune"); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]bool{stale: false, abandoned: false, fresh: true, foreign: true, foreignJSON: true} {
		if _, err := os.Stat(path); (err == nil) != want {
			t.Fatalf("%s exists=%v, want %v (err=%v)", filepath.Base(path), err == nil, want, err)
		}
	}

	// The stamp skips rescans within pruneInterval, even across processes.
	writeAged(t, stale, start.Add(-entryMaxAge-time.Minute))
	setNow(t, start.Add(pruneInterval-time.Minute))
	if _, err := Open("prune"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); err != nil {
		t.Fatalf("pruned again within the interval: %v", err)
	}
	setNow(t, start.Add(pruneInterval))
	if _, err := Open("prune"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("stale entry survived the next scan: %v", err)
	}
	if _, err := os.Stat(fresh); !os.IsNotExist(err) {
		t.Fatalf("entry unused for longer than the max age survived: %v", err)
	}
}

func TestCacheHitKeepsEntryFromPruning(t *testing.T) {
	root := filepath.Join(t.TempDir(), "cache")
	t.Setenv(cacheDirectoryEnv, root)
	source := filepath.Join(t.TempDir(), "Type.java")
	writeSource(t, source, "package sample; class Type {}")
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	setNow(t, start)
	cache, err := Open("touch")
	if err != nil {
		t.Fatal(err)
	}
	if result, parseErr := cache.ParseFile(source); parseErr != nil || result.Hit {
		t.Fatalf("cold = %#v, err = %v", result, parseErr)
	}
	entries, err := filepath.Glob(filepath.Join(root, "java", "*"+entrySuffix))
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries = %v, err = %v", entries, err)
	}
	entry := entries[0]
	modified := func() time.Time {
		t.Helper()
		info, statErr := os.Stat(entry)
		if statErr != nil {
			t.Fatal(statErr)
		}
		return info.ModTime()
	}
	stored := start.Add(-time.Hour)
	if err := os.Chtimes(entry, stored, stored); err != nil {
		t.Fatal(err)
	}

	// A recent use is not rewritten on every hit.
	if result, parseErr := cache.ParseFile(source); parseErr != nil || !result.Hit {
		t.Fatalf("warm = %#v, err = %v", result, parseErr)
	}
	if !modified().Equal(stored) {
		t.Fatalf("recent entry was touched: %v", modified())
	}

	used := start.Add(entryMaxAge - time.Hour)
	setNow(t, used)
	if result, parseErr := cache.ParseFile(source); parseErr != nil || !result.Hit {
		t.Fatalf("late hit = %#v, err = %v", result, parseErr)
	}
	if !modified().Equal(used) {
		t.Fatalf("hit did not record its use: %v", modified())
	}
	setNow(t, start.Add(entryMaxAge+time.Hour))
	reopened, err := Open("touch")
	if err != nil {
		t.Fatal(err)
	}
	if result, parseErr := reopened.ParseFile(source); parseErr != nil || !result.Hit {
		t.Fatalf("recently used entry was pruned: %#v, err = %v", result, parseErr)
	}
}

func TestCorruptEntryIsReparsed(t *testing.T) {
	root := filepath.Join(t.TempDir(), "cache")
	t.Setenv(cacheDirectoryEnv, root)
	source := filepath.Join(t.TempDir(), "Type.java")
	writeSource(t, source, "package sample; class Type {}")
	cache, err := Open("1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cache.ParseFile(source); err != nil {
		t.Fatal(err)
	}
	entries, err := filepath.Glob(filepath.Join(root, "java", "*.json"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries = %#v, err = %v", entries, err)
	}
	if err := os.WriteFile(entries[0], []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}

	result, err := cache.ParseFile(source)
	if err != nil || result.Hit || result.CacheError == nil || len(result.Unit.Types) != 1 {
		t.Fatalf("result = %#v, err = %v", result, err)
	}
	result, err = cache.ParseFile(source)
	if err != nil || !result.Hit {
		t.Fatalf("recovered = %#v, err = %v", result, err)
	}
}

// populateCache stores one Java and one Go entry the way a run does.
func populateCache(t *testing.T) {
	t.Helper()
	src := t.TempDir()
	javaSource := filepath.Join(src, "Type.java")
	goSource := filepath.Join(src, "user.go")
	writeSource(t, javaSource, "package sample; class Type {}")
	writeSource(t, goSource, "package sample\ntype User struct{}\n")
	javaCache, err := Open("clean")
	if err != nil {
		t.Fatal(err)
	}
	goCache, err := OpenFor("clean", "go", golang.SchemaVersion, golang.ParseSource)
	if err != nil {
		t.Fatal(err)
	}
	if result, err := javaCache.ParseFile(javaSource); err != nil || result.CacheError != nil {
		t.Fatalf("java result = %#v, err = %v", result, err)
	}
	if result, err := goCache.ParseFile(goSource); err != nil || result.CacheError != nil {
		t.Fatalf("go result = %#v, err = %v", result, err)
	}
}

func TestCleanRemovesCacheRootItCreated(t *testing.T) {
	root := filepath.Join(t.TempDir(), "cache")
	t.Setenv(cacheDirectoryEnv, root)
	populateCache(t)
	writeSource(t, filepath.Join(root, "java", entryPrefix+"123"), "{")

	got, err := Clean()
	if err != nil || got != root {
		t.Fatalf("Clean() = %q, %v", got, err)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("cache still exists: %v", err)
	}
}

func TestCleanRemovesDefaultCacheDirectory(t *testing.T) {
	home := t.TempDir()
	t.Setenv(cacheDirectoryEnv, "")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("LocalAppData", filepath.Join(home, "AppData", "Local"))
	root, err := RootDir()
	if err != nil {
		t.Fatal(err)
	}
	if rel, err := filepath.Rel(home, root); err != nil || strings.HasPrefix(rel, "..") {
		t.Skipf("user cache directory %s is not isolated by the environment", root)
	}
	populateCache(t)

	got, err := Clean()
	if err != nil || got != root {
		t.Fatalf("Clean() = %q, %v", got, err)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("default cache still exists: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(root)); err != nil {
		t.Fatalf("user cache directory was removed: %v", err)
	}
}

func TestCleanRemovesLegacyCacheLayout(t *testing.T) {
	// Earlier versions wrote no prune stamp and could leave a language
	// directory empty.
	root := filepath.Join(t.TempDir(), "cache")
	t.Setenv(cacheDirectoryEnv, root)
	for _, language := range []string{"java", "go"} {
		if err := os.MkdirAll(filepath.Join(root, language), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeSource(t, filepath.Join(root, markerFile), markerContent)
	writeSource(t, filepath.Join(root, "java", entryName("legacy")), "{}")
	writeSource(t, filepath.Join(root, "java", entryPrefix+"42"), "")

	got, err := Clean()
	if err != nil || got != root {
		t.Fatalf("Clean() = %q, %v", got, err)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("legacy cache still exists: %v", err)
	}
}

func TestCleanKeepsUnrelatedFilesInSharedDirectory(t *testing.T) {
	for name, markedByEarlierVersion := range map[string]bool{"unmarked": false, "marked by earlier version": true} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			t.Setenv(cacheDirectoryEnv, root)
			thesis := filepath.Join(root, "Documents", "thesis.txt")
			// A directory that shares a language name, such as GOPATH.
			goSource := filepath.Join(root, "go", "src", "main.go")
			goNotes := filepath.Join(root, "go", "notes.json")
			for _, path := range []string{thesis, goSource, goNotes} {
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				writeSource(t, path, "keep")
			}
			populateCache(t)
			marker := filepath.Join(root, markerFile)
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatalf("marker written into an existing directory: %v", err)
			}
			if markedByEarlierVersion {
				writeSource(t, marker, markerContent)
			}

			got, err := Clean()
			if err != nil || got != root {
				t.Fatalf("Clean() = %q, %v", got, err)
			}
			for _, path := range []string{thesis, goSource, goNotes} {
				if _, err := os.Stat(path); err != nil {
					t.Fatalf("unrelated file was removed: %v", err)
				}
			}
			for _, path := range []string{filepath.Join(root, "java"), filepath.Join(root, "go", pruneStampFile), marker} {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatalf("%s survived: %v", path, err)
				}
			}
			if entries, err := filepath.Glob(filepath.Join(root, "go", "*"+entrySuffix)); err != nil || len(entries) != 1 || entries[0] != goNotes {
				t.Fatalf("go directory entries = %v, err = %v", entries, err)
			}
		})
	}
}

func TestCleanRejectsUnrecognizedDirectory(t *testing.T) {
	root := filepath.Join(t.TempDir(), "documents")
	t.Setenv(cacheDirectoryEnv, root)
	emptyJava := filepath.Join(root, "java")
	if err := os.MkdirAll(emptyJava, 0o700); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(root, "keep.txt")
	writeSource(t, keep, "keep")

	if _, err := Clean(); err == nil || !strings.Contains(err.Error(), "refusing") {
		t.Fatalf("err = %v", err)
	}
	for _, path := range []string{keep, emptyJava} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("unrecognized directory was modified: %v", err)
		}
	}
}

func TestCleanRejectsFilesystemRoot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the filesystem root is a volume path on Windows")
	}
	t.Setenv(cacheDirectoryEnv, string(filepath.Separator))
	if _, err := Clean(); err == nil || !strings.Contains(err.Error(), "unsafe") {
		t.Fatalf("err = %v", err)
	}
}

func TestOpenForRejectsUnknownLanguage(t *testing.T) {
	root := filepath.Join(t.TempDir(), "cache")
	t.Setenv(cacheDirectoryEnv, root)
	if _, err := OpenFor("1.0.0", "rust", "schema", java.ParseSource); err == nil {
		t.Fatal("OpenFor accepted a language Clean does not know")
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("cache created for an unknown language: %v", err)
	}
}

func writeSource(t *testing.T, path, source string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCacheRebindsExplanationLocationsForIdenticalFiles(t *testing.T) {
	t.Setenv(cacheDirectoryEnv, filepath.Join(t.TempDir(), "cache"))
	dir := t.TempDir()
	const content = `package sample;
class Target {}
interface Contract {}
class Service extends Target implements Contract {
    Target target;
    Target load(
        Target input) { return null; }
}`
	cache, err := Open("explain")
	if err != nil {
		t.Fatal(err)
	}
	wantLines := map[relations.Kind]int{
		relations.Inheritance: 4, relations.Implementation: 4,
		relations.Field: 5, relations.Parameter: 7, relations.Return: 6,
	}
	for i, name := range []string{"First.java", "Second.java"} {
		path := filepath.Join(dir, name)
		writeSource(t, path, content)
		result, err := cache.ParseFile(path)
		if err != nil || result.Hit != (i == 1) {
			t.Fatalf("%s: hit=%v err=%v", name, result.Hit, err)
		}
		got := relations.Analyze(relations.Input{Types: result.Unit.Types}, true).Relations
		if len(got) != len(wantLines) {
			t.Fatalf("%s relations = %#v", name, got)
		}
		for _, relation := range got {
			if len(relation.Evidence) != 1 {
				t.Fatalf("%s evidence = %#v", name, relation.Evidence)
			}
			evidence := relation.Evidence[0]
			if evidence.Source != path || evidence.Line != wantLines[relation.Kind] {
				t.Errorf("%s %s location = %s:%d, want %s:%d", name, relation.Kind,
					evidence.Source, evidence.Line, path, wantLines[relation.Kind])
			}
		}
	}
}

func TestCapturedSourceAndCurrentFileDoNotShareStaleCacheContent(t *testing.T) {
	t.Setenv(cacheDirectoryEnv, filepath.Join(t.TempDir(), "cache"))
	path := filepath.Join(t.TempDir(), "Type.java")
	captured := []byte("package sample; class Captured {}")
	writeSource(t, path, "package sample; class Current {}")
	cache, err := Open("snapshots")
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := cache.ParseSource(path, captured)
	if err != nil || snapshot.Hit || len(snapshot.Unit.Types) != 1 || snapshot.Unit.Types[0].Name != "Captured" {
		t.Fatalf("snapshot = %#v err=%v", snapshot, err)
	}
	current, err := cache.ParseFile(path)
	if err != nil || current.Hit || len(current.Unit.Types) != 1 || current.Unit.Types[0].Name != "Current" {
		t.Fatalf("current = %#v err=%v", current, err)
	}
	warm, err := cache.ParseSource(path, captured)
	if err != nil || !warm.Hit || len(warm.Unit.Types) != 1 || warm.Unit.Types[0].Name != "Captured" {
		t.Fatalf("warm snapshot = %#v err=%v", warm, err)
	}
}

func TestSourceUnitCachePreservesFileScopeAtAnotherPath(t *testing.T) {
	for _, scenario := range []struct {
		name, language, schema, source string
		parse                          func(string, []byte) (*model.SourceUnit, error)
	}{
		{
			name: "Go functions only", language: "go", schema: golang.SchemaVersion,
			source: "package demo\r\nimport alias \"example.com/dependency\"\r\nfunc Run() { /* source body must not persist */ }",
			parse:  golang.ParseSource,
		},
		{
			name: "Go aliases only", language: "go", schema: golang.SchemaVersion,
			source: "package demo\nimport dep \"example.com/dependency\"\ntype Handler = func(dep.Input)\ntype ID = string",
			parse:  golang.ParseSource,
		},
		{
			name: "Go generic scopes and receiver projections", language: "go", schema: golang.SchemaVersion,
			source: "package demo\ntype ID = string\ntype Named string\ntype Box[T any] struct { Value T }\nfunc (b Box[U]) Get(value U) U { return value }\nfunc (o Other[V]) Take(value V) {}",
			parse:  golang.ParseSource,
		},
		{
			name: "Java package only", language: "java", schema: java.SchemaVersion,
			source: "package demo;\r\nimport example.dependency.Outer.Inner;",
			parse:  java.ParseSource,
		},
		{
			name: "Java multiple types", language: "java", schema: java.SchemaVersion,
			source: "package demo;\nimport example.dependency.Target;\nclass A { Target value; }\nclass B {}",
			parse:  java.ParseSource,
		},
		{
			name: "Java generic declaration and member scopes", language: "java", schema: java.SchemaVersion,
			source: "package demo; class Box<T extends Bound<T>> { T value; <U> Box(U value) {} <V> V get(V value) { return value; } class Inner<U> { T outer; U own; } static class Static { T concrete; } }",
			parse:  java.ParseSource,
		},
		{
			name: "Java module diagnostic", language: "java", schema: java.SchemaVersion,
			source: "open module demo { requires java.base; }",
			parse:  java.ParseSource,
		},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			t.Setenv(cacheDirectoryEnv, filepath.Join(t.TempDir(), "cache"))
			cache, err := OpenFor("source-units", scenario.language, scenario.schema, scenario.parse)
			if err != nil {
				t.Fatal(err)
			}
			source := []byte(scenario.source)
			firstPath := filepath.Join(t.TempDir(), "first")
			first, err := cache.ParseSource(firstPath, source)
			if err != nil || first.Hit {
				t.Fatalf("initial=%#v err=%v", first, err)
			}
			uncachedFirst, err := scenario.parse(firstPath, source)
			if err != nil || !reflect.DeepEqual(first.Unit, uncachedFirst) {
				t.Fatalf("cold cache differs from uncached syntax: got %#v, want %#v, err=%v", first.Unit, uncachedFirst, err)
			}
			secondPath := filepath.Join(t.TempDir(), "second")
			want, err := scenario.parse(secondPath, source)
			if err != nil {
				t.Fatal(err)
			}
			second, err := cache.ParseSource(secondPath, source)
			if err != nil || !second.Hit || second.CacheError != nil {
				t.Fatalf("cached=%#v err=%v", second, err)
			}
			if !reflect.DeepEqual(second.Unit, want) {
				t.Fatalf("cached unit differs from current-path syntax:\n got %#v\nwant %#v", second.Unit, want)
			}
			for _, typ := range second.Unit.Types {
				if typ.Source != secondPath || !reflect.DeepEqual(typ.Imports, second.Unit.Imports) {
					t.Fatalf("lost declaration file scope: %#v", typ)
				}
			}
		})
	}
}

func TestOpenPreservesExistingLanguageDirectoryPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not implement POSIX directory permission bits")
	}
	for _, mode := range []os.FileMode{0o750, 0o500} {
		t.Run(mode.String(), func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "cache")
			dir := filepath.Join(root, "java")
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(dir, mode); err != nil {
				t.Fatal(err)
			}
			t.Setenv(cacheDirectoryEnv, root)
			if _, err := Open("permissions"); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(dir)
			if err != nil {
				t.Fatal(err)
			}
			if got := info.Mode().Perm(); got != mode {
				t.Fatalf("existing cache directory permissions = %04o, want %04o", got, mode)
			}
		})
	}
}

func TestOpenCreatesPrivateLanguageDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not implement POSIX directory permission bits")
	}
	root := filepath.Join(t.TempDir(), "cache")
	t.Setenv(cacheDirectoryEnv, root)
	if _, err := Open("permissions"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(root, "java"))
	if err != nil {
		t.Fatal(err)
	}
	if !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("new cache directory is not private: %s", info.Mode())
	}
}

func TestCacheKeyIncludesGrammarVariantOfExtension(t *testing.T) {
	t.Setenv(cacheDirectoryEnv, filepath.Join(t.TempDir(), "cache"))
	cache, err := OpenFor("1.0.0", "typescript", typescript.SchemaVersion, typescript.ParseSource)
	if err != nil {
		t.Fatal(err)
	}
	// A type assertion in TypeScript is an unclosed element in TSX.
	const source = "export class A { value = <Shape>input; }\n"
	directory := t.TempDir()
	plain, variant, same := filepath.Join(directory, "a.ts"), filepath.Join(directory, "a.tsx"), filepath.Join(directory, "b.TS")
	for _, path := range []string{plain, variant, same} {
		writeSource(t, path, source)
	}
	if first, err := cache.ParseFile(plain); err != nil || first.Hit || len(first.Unit.Types) != 1 {
		t.Fatalf(".ts: %#v, err = %v", first, err)
	}
	if other, err := cache.ParseFile(variant); err == nil || other.Hit {
		t.Fatalf(".tsx reused the .ts entry: hit = %v, err = %v", other.Hit, err)
	}
	if again, err := cache.ParseFile(same); err != nil || !again.Hit {
		t.Fatalf("identical content with the same grammar must share an entry: %#v, err = %v", again, err)
	}
}

// An entry is returned only for the source bytes it was parsed from, even if
// it sits at another source's key.
func TestEntryOfOtherContentIsNotAHit(t *testing.T) {
	root := filepath.Join(t.TempDir(), "cache")
	t.Setenv(cacheDirectoryEnv, root)
	dir := t.TempDir()
	first, second := filepath.Join(dir, "First.java"), filepath.Join(dir, "Second.java")
	writeSource(t, first, "package sample; class First {}")
	cache, err := Open("1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cache.ParseFile(first); err != nil {
		t.Fatal(err)
	}
	entries, err := filepath.Glob(filepath.Join(root, "java", "*.json"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries = %#v, err = %v", entries, err)
	}
	payload, err := os.ReadFile(entries[0])
	if err != nil {
		t.Fatal(err)
	}
	source := "package sample; class Second {}"
	writeSource(t, second, source)
	if err := os.WriteFile(filepath.Join(root, "java", cache.key(second, []byte(source))+entrySuffix), payload, 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := cache.ParseFile(second)
	if err != nil || result.Hit || len(result.Unit.Types) != 1 || result.Unit.Types[0].Name != "Second" {
		t.Fatalf("result = %#v, err = %v", result, err)
	}
}

func TestRelativeCacheDirectoryIsRefused(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv(cacheDirectoryEnv, "cache")
	if _, err := Open("1.0.0"); err == nil || !strings.Contains(err.Error(), "absolute") {
		t.Fatalf("Open with a relative cache directory: %v", err)
	}
	if _, err := Clean(); err == nil {
		t.Fatal("Clean accepted a relative cache directory")
	}
	if _, err := os.Stat("cache"); !os.IsNotExist(err) {
		t.Fatalf("relative cache directory was created: %v", err)
	}
}
