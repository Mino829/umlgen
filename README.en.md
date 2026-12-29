English | [日本語](README.md)

# umlgen

**Generate editable PlantUML diagrams from Java, Go, C#, TypeScript, Kotlin, and Python source code, and deployment diagrams from Compose/Kubernetes manifests.**

umlgen is a command-line tool that analyzes source code and deployment manifests locally and writes PlantUML diagrams, optionally rendered to SVG or PNG. Class, package, and component diagrams support all six languages and `--language jvm` (mixed Java and Kotlin). Sequence diagrams support all six languages (Java, Go, C#, TypeScript, Kotlin, and Python); activity and state diagrams support Java and Go. Analysis never executes, imports, builds, or downloads your code. Generated PlantUML leaves your machine only if you explicitly select the `server` renderer, and deployment diagrams never read environment, Secret, or ConfigMap values. It can also diff diagrams between Git commits and publish them from a reusable GitHub Actions workflow.

The latest stable release is [v1.0.0](https://github.com/Mino829/umlgen/releases/tag/v1.0.0), the first stable release: commands, flags, configuration keys and exit codes stay compatible throughout 1.x ([compatibility policy](docs/compatibility.md), Japanese). It covers class, sequence and the other diagrams in all six languages, and Go sequence, activity and state diagrams now complete on real code that imports the standard library. When the output path is not explicitly selected (neither `--output` nor `output.file` in a configuration file passed with `--config`), umlgen replaces only diagrams it generated: regenerate diagrams created by v0.10.0 or earlier once with `--output`. This English README is a concise overview. Each section links to the matching part of the Japanese [detailed reference](docs/usage.md), which is the complete reference; the [Japanese README](README.md) is the same overview and index in Japanese.

```bash
# Class diagram of a Java project
umlgen class ./src/main/java

# Class diagram of a Go project
umlgen class . --language go

# Class diagram of a C# project (no .NET SDK needed)
umlgen class ./src --language csharp

# Class diagram of a TypeScript project (.ts / .tsx)
umlgen class . --language typescript

# Class diagram of a Kotlin project
umlgen class ./src/main/kotlin --language kotlin

# Class diagram of a Python project
umlgen class . --language python
```

## Demo

[![umlgen visualizing the structure of a codebase](docs/media/umlgen-preview.gif)](docs/media/umlgen-demo.mp4)

[Watch the demo with audio (MP4, about 42 seconds, Japanese narration)](docs/media/umlgen-demo.mp4) · [Still image](docs/media/umlgen-poster.png)

The demo (recorded with v0.6.0 on a Go sample) shows class diagram generation, narrowing with `--focus`, and reading relationship evidence with `--explain`. The narration is AI-generated. See the [asset notes](docs/media/README.md) (Japanese).

## Try it in 30 seconds

```bash
# 1. Install (macOS; on Windows use Scoop, otherwise see Installation below)
brew tap mino829/umlgen https://github.com/Mino829/umlgen.git
brew install mino829/umlgen/umlgen

# 2. Class diagram of the project in the current directory (the language is detected from go.mod, pom.xml, *.csproj, tsconfig.json, pyproject.toml, and similar files)
umlgen class . -o class-diagram.puml

# 3. Only the neighborhood of one type, with the evidence for each relationship (replace UserService with a type of your project)
umlgen class . --focus UserService --depth 2 --explain
```

Open the generated `.puml` in any PlantUML-aware editor or viewer. To write SVG or PNG directly, install PlantUML locally and add `--format svg` (see [Configuration](#configuration)). Options may appear before or after the target, and `umlgen <command> --help` lists every flag. Japanese details: [quick start](README.md#-30秒で試す) and [basic usage](docs/usage.md#基本的な使い方).

## Supported languages and diagrams

| Diagram | Command | Java | Go | C# | TypeScript | Kotlin | Python | `jvm` | Extra input |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Class | `class` | Tree-sitter syntax analysis, no JDK | Standard `go/ast` | Tree-sitter, no .NET SDK | Tree-sitter TypeScript/TSX, no Node.js | Tree-sitter, no compiler | Tree-sitter; member relations from type annotations, plus inheritance, implementation, and inferred attributes | Java and Kotlin together | — |
| Package dependencies | `package` | Tree-sitter, no JDK | Standard `go/ast` | Tree-sitter (namespaces) | Tree-sitter; directories are packages | Tree-sitter | Tree-sitter, one node per module | Java and Kotlin together | — |
| Static sequence | `sequence` | javac semantic analysis, **JDK 17+** | `go/types` over selected local sources | Tree-sitter, no .NET SDK | Tree-sitter over selected sources, no `tsc`/Node.js | Tree-sitter over selected sources, no `kotlinc`/Gradle | Tree-sitter over selected sources, no interpreter/mypy/pyright | — | `--entry` |
| Single-function activity | `activity` | javac, **JDK 17+** | `go/types` | — | — | — | — | — | `--function` |
| Explicit state machine | `state` | javac, **JDK 17+** | `go/types` | — | — | — | — | — | `version: 1` machine YAML |
| Explicit components | `component` | Tree-sitter, no JDK | Standard `go/ast` | Tree-sitter | Tree-sitter | Tree-sitter | Tree-sitter | Java and Kotlin together | `version: 1` boundary YAML |
| Declared deployment | `deployment` | — | — | — | — | — | — | — | Compose or Kubernetes manifest (no source scan) |

Requirements beyond the umlgen binary:

- **`.puml` output** needs no renderer; the command-specific requirements below (a JDK for Java `sequence` / `activity` / `state`, Git for diffs) still apply.
- **Java `sequence` / `activity` / `state`** need a full JDK 17 or newer on `PATH` (check `java -version` and `javac -version`). Pin the language level with `--java-release 17` if needed. The JDK runs only an embedded analysis helper; annotation processors, the project classpath, and builds are never used.
- **SVG / PNG output** with local rendering needs a local PlantUML renderer (the explicitly selected server renderer does not): the `plantuml` command, or `PLANTUML_JAR` pointing to `plantuml.jar` (PlantUML has its own Java requirement, separate from the analysis JDK). PlantUML uses Graphviz for most diagram layouts, so install Graphviz too (CI installs `plantuml graphviz`).
- **Git diffs** need `git` on `PATH`.
- Prebuilt binaries: Linux amd64 (glibc 2.35+), macOS arm64/amd64, Windows amd64.

Japanese details: [supported versions and requirements](docs/compatibility.md#サポートする版と動作環境), [requirements table](docs/usage.md#v100の動作環境), and [analysis scope per language](docs/usage.md#現在の解析範囲).

### C# notes

C# support (`--language csharp`, files `*.cs`) reads source syntax and selected literal MSBuild settings. It does not build the project or read installed SDKs, NuGet packages, or referenced assemblies.

- Classes, structs, interfaces, records (`<<record>>`, record structs `<<record,struct>>`), enums, and delegates (`<<delegate>>` with an `Invoke` method) are drawn; properties and events appear as fields. `T?` and `Nullable<T>` have multiplicity `0..1`; arrays, `List<T>`, `IEnumerable<T>`, dictionaries, and other collection types `*`. Type parameter constraints, including C# 13's `allows ref struct`, are not drawn.
- Primary constructors are shown for positional records, classes, and structs. Positional record parameters also appear as public properties. Named tuple elements are shown as `(Count: int, Last: Item)`, and the parameter modifiers `out`, `ref`, `in`, `params`, `this`, and `scoped` precede the parameter name (`out item: Item`); neither changes relationships or multiplicity.
- Members of C# 14 `extension` blocks appear on the enclosing static class with the receiver (`w: Widget` for `extension(Widget w)`) as their first parameter; extension properties are drawn as methods, like indexers. Operators, whose operands already include the receiver type, get no extra parameter.
- Partial types are merged across files. Same-named types of `#if` branches and same-named `file` types in different files are not duplicate declarations for the relationship report either; their relationships are compared under the shared name. A reference binds a `file` type only from that type's own file, where it takes precedence over a same-named type that is not `file`; class and package diagrams never relate another file to it. Types differing only in their number of type parameters (`Result`, `Result<T>`) stay distinct and references bind by the number of type arguments; `--explain` and the relationship report name them like .NET metadata (``Demo.Result`1``). `Tree<int>.Node` binds the nested type `Tree.Node`, never another type named `Node`. File-scoped and block namespaces become packages; one file may declare several. Names resolve through enclosing types and namespaces and through `using`, `using static`, and `using Alias = ...` directives within their namespace declaration. An alias of a type with type arguments (`using Orders = List<Order>;`) relates to the type arguments, with the target's multiplicity, as if the target were written; in package diagrams the alias directive is also import evidence for the arguments' namespaces.
- Matching partial method, property, and indexer definitions and implementations are shown once, at the defining declaration. Unpaired members and distinct overloads remain visible.
- A base list's first entry is a base class or an interface. It is drawn as implementation only when it names an analyzed interface, otherwise as inheritance; the `I` prefix is never used as evidence. Later entries are interfaces.
- A `global using` applies to every analyzed file of its project. A file belongs to the projects in the nearest ancestor directory holding `*.csproj`; files without one share a compilation. Literal `<Compile Include>` paths (no globs) add memberships, so a shared file sees the union of its projects' global and project-supplied usings. This does not add files to the scan. Package diagrams count only the references these usings bind, not the directives themselves. In `alias::Name`, `alias` binds only a using alias.
- Project discovery stops at the enclosing Git root, or the target directory outside Git. Within that boundary, umlgen reads ancestor `Directory.Build.props` files from outermost to innermost, then the `.csproj`, then ancestor `Directory.Build.targets` from outermost to innermost. Git diffs use each commit's own metadata. Edits are picked up by watch and on runs with a warm source cache.
- `ImplicitUsings` set to `enable` or `true` supplies the default namespaces for `Microsoft.NET.Sdk`, `.Web`, `.Worker`, `.Razor`, or `.BlazorWebAssembly`; an unknown SDK uses the base defaults. `<Using Include="X">` (with optional `Alias` or `Static`) adds a global using, and `<Using Remove="X">` removes it from the project-supplied set. The literal reader is not MSBuild: it does not resolve imports or evaluate conditions or properties. It warns when a `Condition` or `$(...)` makes it skip a supported setting in a project the analyzed file belongs to, including that project's props and targets.
- `#if` conditions, `extern alias`, and generated files such as `*.g.cs` and `*.Designer.cs` are handled as listed in [known limitations](docs/limitations.md#c) (Japanese). Directory discovery skips `.cs` files under `bin` and `obj` below the target, even under `src`; other languages are unaffected. Pass a `.cs` file directly to analyze it despite the directory exclusion.
- C# supports [static sequence diagrams](#sequence-activity-and-state-diagrams). `activity` and `state` reject C# with an argument error (exit 2).

Japanese details: [C#](docs/usage.md#c).

### TypeScript notes

- `.ts` and `.tsx` files are analyzed; `.d.ts`, `.test.ts`, `.spec.ts`, `.test.tsx`, and `.spec.tsx` are skipped (like Go's `_test.go`). `tsconfig.json` or `package.json` selects TypeScript in `--language auto`.
- A package is a directory below the nearest `package.json` or `tsconfig.json`, named after `package.json`'s `name` (else the directory), for example `shop/src/domain`. The search for these files stops at the root of the enclosing Git repository, or at the target directory outside a repository (the rule of Git diffs); names of directories above it are never used. Type names are qualified by file (`shop/src/domain/order.Order`), so same-named types in sibling files (each component's `Props`) stay distinct.
- Imports resolve relative paths (`.ts`/`.tsx`/`index` inference, `.js` spellings) and `tsconfig.json` `baseUrl`/`paths`, following `extends` only by path within the repository (outside a repository: within the target directory), never through symlinks that leave it. A `paths` match whose substitutions name no file falls back to `baseUrl`, then to a package. Default, named, and namespace imports, re-exports (`export { X } from`, `export * from`), and plain aliases (`type X = Y`) are followed to the declaration; aliases themselves are not drawn. References to aliases of object, union, or primitive types are listed under "Type alias references" by `--explain` rather than as unresolved, and package diagrams count them as dependencies on the package declaring the alias. Exported namespaces (`export namespace NS`, `export { NS }`) resolve dotted references such as `NS.Inner` and `NS.Deep.D` in importing files.
- A package import (`@scope/pkg`, `@scope/pkg/sub`) whose name matches the `name` of a `package.json` in the repository (outside a repository: in the target directory) resolves to the files of that workspace package. Manifests in `node_modules`, `.git` and other tool directories, or in build output excluded by default (`build`, `out`, `target`), are not used, and a name that two manifests claim is not resolved. The entry is chosen like tsc: `exports` (conditions in key order: `types`, `import`, `require`, `node`, `default`, and the importing project's `tsconfig.json` `customConditions`), else `types`/`typings`, `main`, and `index`. An entry that is build output absent from the repository (such as `dist/index.d.ts`) maps back through the package's `tsconfig.json` `outDir`/`declarationDir` to the matching source below `rootDir` (else the common directory of `include`). Other package names (`react`) are external; `node_modules`, `package.json` `imports` (`#name`), and `typesVersions` are never read.
- Only explicit `implements` creates implementation edges; structural compatibility is not inferred. `T[]`, `Array<T>`, `Map`, `Record`, … are `*`; `T | undefined`, `T | null`, and optional members (`x?: T`, shown as `T | undefined`) are `0..1`.
- String literals, object property names, parameter names of function types (`http` in `(http: T) => void`), tuple labels, mapped type keys (`P` in `[P in keyof T]`), and type predicate subjects (`x` in `x is T`) do not create type relationships. Type references inside template substitutions still count.
- Enum member types (`ActionType.Add`) relate to their enum. Type-only star exports (`export type * from`, `export type * as ns from`) re-export like `export *`. Names resolve from the innermost namespace outward, each level's declarations and aliases before imports.
- Variance annotations (`<in out T>`) are shown with the type parameters, and `accessor` properties (including `static accessor` and `abstract accessor`) are shown as fields, as are fields and methods named `accessor`.
- A class property without its own type annotation and initialized with an arrow function or function expression is shown as a method, preserving the property's visibility, `static`, and `readonly`. Only explicit parameter and return annotations are used; unannotated parameters appear by name, and no return type is inferred.
- `readonly` members (properties, parameter properties, index signatures, and function-valued properties shown as methods) are shown with a `readonly` prefix.
- Class and interface index signatures (`[k: string]: Foo`) create `field` relations with multiplicity `*`. Interface call and construct signatures (`(x: number): Bar`, `new(s: string): Baz`) create `parameter` and `return` relations like methods.
- Comments are omitted from displayed types. Optional function types are shown as `((x: T) => U) | undefined` so the optionality applies to the member rather than the return type. Indexed access types such as `Props["kind"]` are displayed but not evaluated and do not create type relations or declared-type package dependencies.
- TypeScript supports [static sequence diagrams](#sequence-activity-and-state-diagrams). `activity` and `state` reject TypeScript with an argument error (exit 2).

Japanese details: [TypeScript](docs/usage.md#typescript).

### Kotlin notes

Kotlin analyses `.kt` files only (`*.kts` build scripts are skipped). `object`, `companion object`, `data class`, and `value class` get stereotypes; `T?` has multiplicity `0..1`. A supertype with a constructor call (`: Base()`) is inheritance, other class supertypes are interfaces unless the class has no primary constructor or is an `expect` class, in which case analysed declarations decide. A Kotlin Multiplatform `expect` declaration and its `actual` declarations merge into one type. In a mixed Java/Kotlin repository, `--language java` or `--language kotlin` analyses one language and types of the other stay unresolved; use `--language jvm` to analyse both together (see [Mixed Java and Kotlin](#mixed-java-and-kotlin---language-jvm)). In package diagrams, imports of top-level functions, properties, and typealiases, of `object` and `companion object` members, and of enum entries depend on the package or type that qualifies them.

Class diagrams mark sealed classes and interfaces with `<<sealed>>` and abstract properties (including interface properties without implementations) with `{abstract}`. Member extensions show the receiver as in `Item.ext` without adding a relation to that receiver; function types keep `suspend`. Kotlin collections such as `ArrayDeque` and `Sequence` and Java collections such as `TreeMap` and `ConcurrentHashMap` have multiplicity `*`. A property without a declared type can take its type from a constructor-like call such as `val cache = EntityCache(this)`, or from the explicit return type of an analysed function or method (including qualified calls and inherited members). For `by` delegates created by a regular or infix call, the type comes from the analysed delegate's explicitly typed `getValue`. Ambiguous returns and returns that depend on type parameters are not inferred. `--explain` marks the resulting relations as inferred.

In Java and Kotlin, a class body also resolves the nested types that its analysed supertypes declare or inherit (`PrimaryKey` in the body of `class Alias : Table()` becomes `Table.PrimaryKey`); a type's own supertype list does not see the nested types it inherits. Kotlin annotations inside a type (`@UnsafeVariance` in `EntityClass<ID, @UnsafeVariance T>`) are left out of the displayed type and its relations. In package diagrams, a public type supplied by a wildcard import of an analysed package is not ambiguous because of a wildcard import outside the analysis (such as `java.util.*`): two wildcard imports supplying one simple name make its use a compile error.

Kotlin supports [static sequence diagrams](#sequence-activity-and-state-diagrams). `activity` and `state` reject Kotlin with an argument error (exit 2).

Japanese details: [Kotlin](docs/usage.md#kotlin).

### Mixed Java and Kotlin (`--language jvm`)

`--language jvm` (display name `Java and Kotlin`) parses `.java` and `.kt` files in one run and draws relations between them: a Kotlin class implementing a Java interface, a Java class extending a Kotlin `open class`, and cross-language fields, parameters, and returns, plus the package dependencies they create.

```bash
umlgen class . --language jvm
umlgen package . --language jvm --dependency-source both
```

- **Commands**: `class`, `package`, and `component`, including `diff` (class, `--diagram package`, `--report relationships`) and `watch` (class and package). `language: jvm` works in `.umlgen.yaml`, in component selectors (a `java` or `kotlin` selector also matches `jvm` packages, and a `jvm` selector matches both), and as the PR workflow `language` input (needs umlgen v0.10.0 or later).
- **Selection**: `jvm` is a single token. A list such as `--language java,kotlin` is rejected with a hint to use `jvm`. `auto` is unchanged and still picks one language (Java when both are present).
- **Name resolution**: both languages share the dotted package and import rules, so one type index and one package graph cover both. Each file keeps its own language's rules: Kotlin default imports versus Java's `java.lang`, `import a.B as C`, and Kotlin member and top-level imports (which also bind to Java types and packages). Inherited member types are found across languages.
- **Multiplicity and builtin types** follow the language of the file that writes the reference: Java `Optional<X>` and Kotlin `X?` are `0..1`, Kotlin `MutableList<X>` is `*`, while `MutableList<X>` in Java is not a collection.
- **Same name in both languages**: if both declare one qualified name, it is handled like a duplicate within one language (an `ambiguous` package diagnostic across contexts, an `ambiguous type` error in the relationship report).
- **Output**: class diagrams carry no language marker. `--explain` shows the language of each evidence (`Kotlin class inheritance: ...`, `Java class inheritance: ...`) and `Language: Java and Kotlin`. Package and component nodes are labelled `jvm / <context>`, so package output of a `java` run and a `jvm` run of one repository is not comparable.
- **Cache**: each file uses the `java` or `kotlin` cache entry, shared with single-language runs.
- **Not supported**: sequence, activity, and state diagrams (`--language jvm` exits 2). The sequence error is `sequence diagrams do not support Java and Kotlin sources; supported languages: java, go, csharp, typescript, kotlin, and python`; Kotlin `sequence` treats Java types as external. The activity and state errors list `java and go` as the supported languages. Cross-language constructs that are not modelled are listed in [known limitations](docs/limitations.md#javaとkotlinの混在--language-jvm) (Japanese).

Japanese details: [Mixed Java and Kotlin](docs/usage.md#javaとkotlinの混在--language-jvm).

## Installation

### Updating umlgen

```bash
umlgen update --check  # compare with the latest stable GitHub release without installing
umlgen update          # update the running installation
```

On versions that include this command, Homebrew and Scoop installations use their package manager, whose package may lag behind GitHub. Standalone release binaries (including the script installers) verify the archive against the GitHub release asset's SHA-256 and check the new binary's version before replacement. Source builds are never replaced: rerun `go install` or rebuild. For older versions, use the installation-specific steps below.

### macOS (Homebrew, recommended)

```bash
brew tap mino829/umlgen https://github.com/Mino829/umlgen.git
brew install mino829/umlgen/umlgen
umlgen version

# Update (after the package definition update has been merged)
brew update
brew upgrade mino829/umlgen/umlgen

# Uninstall
brew uninstall mino829/umlgen/umlgen
brew untap mino829/umlgen
```

The repository itself is the tap, so keep the URL in `brew tap`. Without Homebrew, use the installer script, which needs no administrator rights:

```bash
installer="$TMPDIR/install-umlgen.sh"
curl -fL https://raw.githubusercontent.com/Mino829/umlgen/main/scripts/install-macos.sh -o "$installer"
bash "$installer"
```

See the [macOS setup guide](docs/macos-setup.md) (Japanese).

### Windows (Scoop, recommended)

Run in a regular PowerShell with [Scoop](https://scoop.sh/) and Git installed:

```powershell
scoop bucket add umlgen https://github.com/Mino829/umlgen.git
scoop install umlgen/umlgen
umlgen version

# Update (after the package definition update has been merged)
scoop update
scoop update umlgen

# Uninstall
scoop uninstall umlgen
scoop bucket rm umlgen
```

Homebrew and Scoop install only the umlgen binary (pinned SHA-256); they do not add Go, a JDK, or PlantUML. When rendering with Scoop's PlantUML, set `PLANTUML_JAR` to the installed JAR. Without Scoop, the installer script can also set up PlantUML for class-diagram SVGs (its bundled runtime does not replace the JDK needed for semantic analysis):

```powershell
$installer = "$env:TEMP\install-umlgen.ps1"
Invoke-WebRequest https://raw.githubusercontent.com/Mino829/umlgen/main/scripts/install-windows.ps1 -OutFile $installer
powershell -NoProfile -ExecutionPolicy Bypass -File $installer -InstallPlantUML
```

See the [Windows setup guide](docs/windows-setup.md) (Japanese).

### Go

Building from source needs Go 1.25 or later, cgo, and a C compiler (Tree-sitter):

```bash
go install github.com/Mino829/umlgen/cmd/umlgen@latest
```

### GitHub Releases

Download the archive for your OS from [Releases](https://github.com/Mino829/umlgen/releases), verify its SHA-256 checksum, and put `umlgen` on your `PATH`:

```bash
chmod +x umlgen
mv umlgen ~/.local/bin/
```

Japanese details: [installation](docs/usage.md#インストール).

## Core features

### Class diagrams: focus, depth, include, exclude

```bash
# A type and the types it directly relates to (--depth defaults to 1)
umlgen class ./src --focus UserService

# Two hops, outgoing dependencies only; use a qualified name when names collide
umlgen class ./src --focus com.example.user.UserService --depth 2 --direction out

# Go types are qualified by module path + package + type
umlgen class . --focus github.com/example/project/internal/user.Service --depth 2

# Limit packages, hide members, skip tests and generated code
umlgen class ./src --include com.example.user --hide-private --hide-methods
umlgen class ./src --exclude test --exclude generated

# Relationship kinds, labels, and layout
umlgen class ./src --relations inheritance,implementation,field --show-relation-labels
umlgen class ./src --package-grouping hierarchical --layout-direction left-to-right \
  --skinparam linetype=ortho
```

`--direction` is `in`, `out`, or `both` (default). `--relations` accepts `inheritance`, `implementation`, `field`, `parameter`, `return`, `supertype-argument`, and `all`. Collections (`List<User>`, `User[]`, `[]User`, `map[string]User`) are shown with multiplicity `*`, and `Optional<User>` as `0..1`. A collection type declared in the analysed sources (`class Coll<T> extends ArrayList<T>`) makes `Coll<User>` relate to `User` with `*` and to `Coll` with `1`. Asynchronous wrappers (C# `Task<T>`/`ValueTask<T>`, TypeScript `Promise<T>`) take the multiplicity of `T`, and Go variadic parameters (`...T`) are `*`. Multiplicity is decided per reference from its position in the type: known collections, optionals and wrappers pass `*`/`0..1` to everything inside, while an unknown generic type is examined argument by argument (Kotlin `Pair<List<Item>, Int>` relates to `Item` with `*`, TypeScript `Foo | Bar[]` to `Foo` with `1` and `Bar` with `*`). `supertype-argument` is a dependency (`..>`) on an analysed type named in the type arguments of a supertype (C# `class Handler : IHandler<Cmd>`, Java/TypeScript `class Repo extends Base<User>`, Kotlin `class A : Base<Item>()`, Python `class A(Base[Item])`), labelled with the supertype's name (`IHandler`); it appears in `--explain` and the relationship report. A member whose type is its own type (`parent *Command`, `commands []*Command`) is drawn as a self-association with the usual multiplicity and label; inheritance and implementation are never self-relations. A method's own type parameters, bounds included, are shown after its name (`+create<T>(gson: Gson, type: TypeToken<T>): TypeAdapter<T>`; Java, C#, TypeScript, Kotlin `fun <T>` and Python `def f[T]`). Only `linetype`, `shadowing`, and `classAttributeIconSize` are accepted by `--skinparam`.

Text taken from the analysed sources is always rendered literally. In class diagrams, package names, type names, type parameters, enum values, member names and types, and relation labels are written to the `.puml` with every character other than letters, digits, and spaces as a PlantUML character escape (`<` becomes `<U+003C>`), and line breaks and control characters as spaces. PlantUML therefore never evaluates preprocessor functions (`%getenv(...)`), directives (`!include`, `@enduml`), or Creole/HTML markup (`[[...]]`, `<img:...>`, `<b>`) that appear in identifiers, literal types, or annotation arguments. Rendered images show the same text as before (and `List<U>` is no longer underlined); only the `.puml` spelling changes, so adjust scripts that search it. Aliases, arrows, and multiplicities are unchanged, and function-typed fields no longer carry a `{field}` marker. Progress messages, warnings, errors, and `--explain`/relationship reports show control characters in file names, identifiers, and source lines as visible escapes such as `\n` and `\x1b`; tabs and other Unicode text are kept.

Java types in the default package are resolved only from the default package. A simple name brought in by a single-type import of a type outside the analysis (for example `import org.hibernate.cfg.Configuration;`) stays unresolved instead of binding to a same-named type in the owner's package.

**Exclude rules:**

- `--exclude` values are literal path components, not globs: `--exclude User.java` does not match `SuperUser.java`. They match a sequence of components at any depth below the target; `./gen`, `gen/`, and `gen\` all mean `gen`. A value may start with the target as written from the current directory (`umlgen class src --exclude src/generated`). An absolute path excludes exactly that location and below. Package-name excludes are applied as a separate filter.
- A target directory that is itself a symlink is followed; paths and excludes keep the target as written (for example `srclink`). Symlinks below the target are not followed.
- Only regular files are read as sources: a source file that is itself a symlink, device, or other special file (also when named as the target), or that exceeds 16 MiB, is skipped with `Warning: failed to parse <path>: skipped: ...` (`watch` then keeps the previous diagram; a component diagram is reported incomplete). `package.json`, `tsconfig.json` (and `extends` targets), `go.mod`, and Python markers must be regular files, and configuration files larger than 1 MiB are ignored.
- Watch input checks and pinned Git snapshots also enforce a 16 MiB per-file ceiling. If a selected Git blob exceeds this limit, the comparison stops rather than reporting a partial result as complete.
- A CLI `--exclude` replaces the configured `exclude` list.
- By default `.git`, `.idea`, `.vscode`, `node_modules`, and `vendor` are excluded at any depth. Build outputs `build`, `out`, and `target` are excluded too, unless they sit below a `src` directory (for example `src/main/java/com/acme/adapter/out`). For Go, `_test.go` files are skipped, and, as in the Go toolchain, so are files below `testdata` directories and files or directories below the target whose names start with `_` or `.`. Python files below `__pycache__`, `.venv`, `venv`, and `site-packages` are skipped at any depth (Java and Go files there are kept). To analyze an excluded directory such as Go's `internal/out`, pass it as the target.

Japanese details: [focus and depth](docs/usage.md#大きなプロジェクトを読みやすくする), [package grouping and layout](docs/usage.md#パッケージ表示とレイアウト), [relationship kinds and multiplicity](docs/usage.md#関係の種類と多重度), and [output, exclude, and literal-text rules](docs/usage.md#基本的な使い方).

### Python

```bash
# Classes, then one node per module with imports and external top-level packages
umlgen class . --language python --show-relation-labels
umlgen package . --language python --dependency-source both --external show
```

- Only `.py` files are parsed (no `.pyi` stubs); code is never imported or executed. Relations come from type annotations, so unannotated code shows few relations.
- Module names come from file locations: inside regular packages (`__init__.py`) from the parent of the outermost package; elsewhere (namespace packages) from the nearest `pyproject.toml`/`setup.py`/`setup.cfg` directory, or its `src`. Both searches stop at the root of the enclosing Git repository, or at the target directory outside a repository. Relative imports, `import a.b as c`, `from m import A as B`, wildcard imports, and imports under `if TYPE_CHECKING:` are resolved. Re-exports (`from .order import Order` or `from .order import *` in `__init__.py`) are followed to the declaration (`*` only exports names listed in a literal `__all__`, including `_` names; without such a list it excludes `_` names); re-exports from unanalysed packages are external. Classes inside module-level `if TYPE_CHECKING:`/`try` blocks are declarations too (the first of several same-name definitions).
- Module-level type aliases (`X: TypeAlias = ...`, `type X = ...`, assignments of types such as `X = list[Y]` or `X = A | B`), `TypeVar`/`ParamSpec`, and `NewType` are not drawn; an alias of a class name (`X = Y`) resolves to `Y`. References to other aliases and to imported `TypeVar`s (also through module aliases, as `_t.X` after `from . import _types as _t`) are listed by `--explain` under "Type alias references" instead of as unresolved, and package diagrams count them as dependencies on the declaring module. A `ParamSpec`'s `P.args`/`P.kwargs` are type parameters.
- `Protocol` classes are interfaces (a class listing an analysed Protocol as a base implements it), `ABC`/`ABCMeta` classes abstract, and `Enum` subclasses enums. A class declaring an abstract member is also shown as abstract if an analysed ancestor uses `ABC` or `ABCMeta`. Type parameters are displayed as `Box[T]`, including `SubBox[T]` for `class SubBox(Box[T])` when `T` is a `TypeVar` from the same module.
- Class members in `if`, `try`, and `with` blocks are included. Annotated class-body attributes (including dataclass fields) are instance fields; `ClassVar` and unannotated class attributes are static. Annotated dunder attributes such as `__attrs__` are shown; unannotated ones such as `__slots__` are omitted.
- `@staticmethod`/`@classmethod` are static, `@property` is a field, and `@abstractmethod` marks methods and properties abstract. Overloads contribute parameter and return relationships but are not drawn separately: the implementation is shown, or the first signature for a Protocol without an implementation.
- Base class names are resolved outside the new class body. A nested class with the same name does not become the inheritance target.
- `Optional[X]`, `Union[X, None]`, and `X | None` are `0..1`; `list[X]`, `Sequence[X]`, `dict[K, X]` are `*`, also when optional (`Optional[list[X]]`), as are `*args: X` and `**kwargs: X` parameters (`**kwargs: Unpack[T]` is one `T`). String forward references, including those in unions such as `list["Foo"] | None`, are unquoted and resolved.
- `Literal[...]` values do not create type relationships.
- `self.x = Foo()` and `self.x = param` (from an annotated parameter) become inferred attributes (tuple assignments such as `self.a, self.b = A(), B()` pair targets and values by position), marked as inferred by `--explain`, relationship reports, and package diagrams. An untyped class default such as `cache = None` can take its type from `self.cache = Foo()` without losing its static marker.
- Python supports [static sequence diagrams](#sequence-activity-and-state-diagrams).
- `activity`/`state` reject Python with an argument error (exit 2). Other unsupported constructs are listed in [known limitations](docs/limitations.md#python) (Japanese).

Japanese details: [Python](docs/usage.md#python).

### Package diagrams and cycles

`package` uses packages themselves as nodes and aggregates user → dependency edges.

```bash
# Count Go type relations and imports separately, show external import paths
umlgen package . --language go --dependency-source both --external show --explain

# TypeScript directory packages, with npm packages shown as external
umlgen package ./web --language typescript --dependency-source both --external show

# Two package hops around one package
umlgen package ./src --focus com.example.service --depth 2 --direction out

# Only packages that take part in a dependency cycle
umlgen package ./src --cycles only --format svg --renderer local
```

`--dependency-source` is `declared-types` (default), `imports`, or `both`; `--external` is `hide` (default) or `show`; `--cycles` is `off`, `mark` (default), or `only`. Cycles describe the selected source model, not whether the code compiles. Source roots (contexts) in legends and same-name package labels are shown relative to the working directory (such as `.`), so shared diagrams do not reveal local absolute paths. See the [package diagram examples](examples/package-diagrams/README.md) (Japanese). Japanese details: [package diagrams](docs/usage.md#パッケージ依存図).

### Sequence, activity, and state diagrams

All three run fresh semantic analysis (no cache) and never execute the target code.

```bash
# Static calls and control regions from an entry point (not an execution trace)
umlgen sequence testdata/sequence/go --language go --entry PlaceOrder --explain
umlgen sequence ./src --entry PlaceOrder --max-call-depth 0 --max-participants 15 --max-messages 50
umlgen sequence testdata/sequence/csharp --language csharp --entry Shop.Checkout.PlaceOrder --explain
umlgen sequence testdata/sequence/typescript --language typescript --entry Checkout.placeOrder --explain
umlgen sequence testdata/sequence/kotlin --language kotlin --entry Checkout.placeOrder --explain
umlgen sequence testdata/sequence/python --language python --entry Checkout.place_order --explain

# Control-flow graph of a single function
umlgen activity testdata/activity/java --language java --function processOrder \
  --format svg --renderer local -o java-activity.svg

# An explicitly declared state machine, checked against source assignments
umlgen state testdata/state/go --language go \
  --state-config testdata/state/go/machine.yaml --explain -o go-state.puml
```

- `sequence` defaults to call depth 3, 30 participants, and 200 messages. Dynamic dispatch is drawn as alternatives; Go `go`/`defer` are not synchronous calls.
- Go `sequence`, `activity`, and `state` resolve only the selected local packages and `unsafe`, with no `go` command, driver, download, cgo, or external source loading; the standard library (except `unsafe`) is not loaded either. Calls into imports outside the selection (standard library, external modules) are drawn as `external` (their package name is assumed from the import path as goimports does, unless the import names it; a qualifier differing from the path of an otherwise unreferenced external module import, an exported dot-imported name, and an exported method promoted from an embedded imported type are external as well) and do not make the analysis incomplete; the unloaded imports are summarized in one diagnostic shown by `--explain`. Syntax errors, undefined names, and type errors the unloaded imports cannot fully explain (for example, two qualifiers for one import path) still exit with 3.
- Go `sequence`, `activity`, and `state` select files as the `go` command would for the platform umlgen runs on (its `GOOS`/`GOARCH`), with cgo disabled and no extra build tags, without running it: files whose `//go:build` (or legacy `// +build`) lines or `_GOOS`/`_GOARCH` file-name suffixes do not match, files that import `"C"`, and files whose names start with `_` or `.` are excluded, and `--explain` lists them in one `build-constraints` diagnostic. A file named directly as a target is always selected, as `go run file.go` does. There is no flag for extra build tags; class and package diagrams still read every file.
- C# `sequence` reads the selected `.cs` files with Tree-sitter only (no `dotnet`, MSBuild, restore, NuGet, analyzers, or source generators; no .NET SDK needed). Entry selectors include `Shop.Checkout.PlaceOrder`, `'Shop.Checkout.Overloaded(int)'`, ``'Shop.Box`1.Get'`` (class-diagram arity notation), `Shop.Derived.ctor`, and property accessors such as `Shop.Order.Total.get` and `Shop.Order.Total.set`. Files bind within the project of the nearest `.csproj` within the source root and the projects it reaches through literal `<ProjectReference>` paths, transitively. Types of other selected projects stay external, so a same-named type in an unreferenced project is never bound; when two referenced projects declare the same name, the call stays unresolved. `global using`, `ImplicitUsings`, and `<Using>` apply per project: a declaration resolves names with its own project's settings, a caller with the caller's. `--explain` names the referenced project of a cross-project binding. `<ProjectReference>` items with a `Condition` or `$(...)` paths are not evaluated and are reported as warnings. Calls whose type or overload is not proven, and interface/virtual/delegate/event/LINQ/reflection calls, stay unexpanded or are shown as candidates. `await` marks a possible suspension, not a completion order. C# `activity` and `state` are not supported.
- TypeScript `sequence` reads the selected `.ts`/`.tsx` files with Tree-sitter only: no `tsc`, Node.js, or npm, and nothing is downloaded. Imports, barrels, `tsconfig.json` `paths`, and workspace packages resolve with the class-diagram rules; `node_modules` is never read. Entries look like `placeOrder`, `Checkout.placeOrder` (module-local path; also `NS.f`, `Derived.constructor`, `Base.total.get`/`.set`, and `Checkout.placeOrder/local` for a nested function), `seqshop/checkout.Checkout.placeOrder`, a signature with parameter types, or `context::signature`; a default export is `seqshop/defaults.default` (its declared name when it has one). A call expands only when exactly one body is certain: module or namespace functions, `const` function values, nested functions, `static` methods called through the class name, `private`/`#private` methods on `this`, `super`, and calls on a value created with `new`. Overridable methods, interface and abstract members, function values, `obj[key]()`, `import()`, Promise `then`/`catch`, and JSX components stay unexpanded and list candidates where known. `await` marks a possible suspension, not a completion order. TypeScript `activity` and `state` are not supported.
- Kotlin `sequence` reads the selected `.kt` files with Tree-sitter only: no `kotlinc`, Gradle, kapt, or KSP, and nothing is downloaded. Type names resolve with the class-diagram rules (explicit and `as` imports, same package, wildcard imports, nested and inherited nested types, typealiases). Entries look like `placeOrder`, a path without the package (`Checkout.placeOrder`, `Checkout.Companion.create`, `Registry.register`, `Checkout.constructor`, `Order.total.get`/`.set`, `Checkout.rates.lazy`, `Registry.init` for object initialization, `Checkout.placeOrder/stamp` for a local function, `Checkout.sync/lambda@64:22` for a lambda, `Order.summarize` for an extension), `seqshop.Checkout.placeOrder` (`seqshop.total` for a top-level function), a signature (`seqshop.Checkout.placeOrder(Order,Boolean)`, `seqshop.summarize(this Order)`, `Int...` for `vararg`), or `context::signature`. Lambda IDs contain their source position and change when the code is edited. A call expands only when exactly one body is certain: members that are not open, abstract, or override (Kotlin's final default), `private` and `final override` members, `super` calls, `object` and `companion object` members, constructors (with `init` blocks and `this(...)`/`super(...)`), top-level and local functions, a `val` holding a lambda, and extension, infix, and operator functions whose receiver is their declared receiver type. Open, abstract, and interface members show override candidates; function values, `by lazy` and other delegated properties, unproven overloads, and `expect`/`actual` duplicates stay unexpanded, and so do calls inside receivers of unknown type (`apply`/`with` on external types, lambdas passed to external functions) and unqualified calls in classes with a supertype outside the selected sources. A precision gate also leaves unexpanded every call whose resolution `kotlinc` would decide by rules the analysis does not model completely; `--explain` gives `precision gate:` with the reason and lists the candidates. Calls with a lambda, callable reference, or trailing lambda (SAM conversion included), a spread or `vararg`, a named argument before a positional one, a signature or receiver type argument involving type parameters, or a nullable receiver or argument (smart casts are not tracked) stay unexpanded when another selected declaration of the name (overload, member, extension, or constructor) exists. Competing members and extensions of one name (including `private`, `protected`, and `internal` members that may be invisible), duplicate type declarations, interface delegation, and a nullable receiver that cannot be smart cast (such as a call result) stay unexpanded even without another declaration. An unqualified call does not bind to a member of an outer implicit receiver when an extension outside the selection may take it on an inner receiver: the name is imported explicitly from outside the selection, the inner receiver is a `CoroutineScope` (inside `launch`, `withContext` and the like, with `kotlinx.coroutines.*` imported) and kotlinx.coroutines declares an extension of the name (`cancel`, `ensureActive`, `isActive`, ...), or a wildcard import of an unselected package reaches an inner external receiver; the outer member is then a candidate. A `super` call expands only the body that the named (`super<T>`) or direct supertype itself declares, not one reached through an unselected superclass or an interface default inherited through another class. An extension on an external type that is its declared receiver is assumed not to be shadowed by a member of that type (`kotlinc` warns about such shadowing). A `suspend` call is labelled `suspend call; may suspend:` and still expands. With a `kotlinx.coroutines` import, `launch`/`async` are `async launch; no join:` messages to their lambda (selectable as an entry), `withContext`/`coroutineScope`/`runBlocking` draw their lambda in place once, and `delay`/`await`/`join` are suspending external calls. Scope functions (`let`, `run`, `apply`, `also`, `with`, `takeIf`/`takeUnless`) draw their lambda in place (`?.let` is an opt region); `repeat`/`forEach`/`forEachIndexed` are loops; other lambdas are separate callables listed in the evidence. Because a member wins over an extension, a qualified call such as `x.apply { }`, `x.forEach { }`, or `scope.launch { }` is a scope function, loop, or coroutine only when the members of `x`'s type are known (a selected class, a Kotlin standard library type, a function type, or `CoroutineScope`); on a Java type (such as `apply` of `java.util.function.Function`) or a receiver of unknown type it is an ordinary call and its lambda a separate callable. The same holds in a file with a wildcard import of an unselected package other than Java, `kotlin`, and `kotlinx.coroutines` packages, whose functions of the name would win. A `return@label` leaving an in-place lambda is a note; when it may leave it, the rest of the lambda is an `only when return@label did not leave the lambda` opt region. `when` is exhaustive only with `else`. Calls between Kotlin and Java are not expanded in either direction: Java types are external to Kotlin `sequence`, `--language java` `sequence` does not see Kotlin declarations, and `--language jvm` `sequence` exits 2. File facades (`FooKt`) are not modelled; top-level functions use a `<package> (top level)` participant. A file with a syntax error is reported as an error diagnostic and its callables are skipped (exit 3).
- Python `sequence` reads the selected `.py` files with Tree-sitter only: nothing is imported or run, no interpreter, mypy, pyright, or dependency tool is used, and nothing is downloaded. Module names follow the class-diagram rules (regular packages, project markers, `src` layouts); `pkg/__init__.py` is the module `pkg`. Entries look like `place_order`, `Checkout.place_order`, `seqshop.pricing.discount` or `seqshop.checkout.Checkout.place_order`, `Checkout.place_order/stamp` for a nested function, `Checkout.__init__`, `Order.total.get`/`.set` for property accessors, `Checkout.regions/lambda@78:19` for a lambda, a signature with parameter names (`seqshop.checkout.Checkout.place_order(self,order,express)`), or `<import-root>::signature`. Because Python is dynamically typed, a precision gate lets a call expand only when one body is proved from syntax and annotations: a stable module or nested function (one unconditional definition), an explicit import or re-export in the same import root (aliases and relative imports included), exact construction (`Foo()` with an ordinary metaclass, no `__new__`, and the `__init__` found in the C3 MRO), an exact class qualifier (`Base.method(self)`, `@staticmethod`/`@classmethod` through the class), a `typing.final` class or method, a name-mangled private method (`self.__step()`), a recognized `@property` accessor on such a receiver, and `super()` inside a `typing.final` class. Annotations are contracts that admit subclasses, so `self`, `cls`, and annotated receivers (including Protocols and ABCs) give candidates. Conditional or repeated definitions, `global`/`nonlocal` rebinding, wildcard imports, `globals()`, `Any`, missing annotations, `Optional`/unions, type variables, arbitrary decorators, `@overload` stubs without an implementation, attribute writes, `setattr`, `__dict__` mutation, `__getattribute__`, metaclasses, unproved MROs, and arguments that do not fit (or are unpacked with `*`/`**`) stay unresolved; `--explain` prints each as `precision gate: <kind>: <detail>`. `getattr`, dynamic imports, and monkey patches are never expanded. `await` marks a possible suspension; calling an `async def` without awaiting it creates a coroutine without running its body, generator functions and generator expressions defer their bodies, and lambdas run only where they are called. `asyncio.create_task`/`gather` (only through canonical imports) are shown as scheduling, joined only where awaited. `try`, `with`/`async with` (with gated `__enter__`/`__exit__` in reverse order) show their regions and stop the projection; loop `else` is a separate region; operators with reflected dispatch stay unresolved.
- Python `sequence` static assumptions: like pyreverse, the analysis reads code it never runs, so unless the selected code visibly contradicts them it assumes that (1) no code outside the selection reassigns module or class attributes; (2) no object's `__class__` is reassigned; (3) no `__getattribute__`, `__getattr__`, or `__setattr__` intercepts attribute access unless a selected class declares it; (4) no metaclass changes calls or construction unless a selected class declares it; (5) standard-library names (`typing.final`, `asyncio.create_task`, builtins) are the real ones unless the selection shadows them; (6) decorators from outside the selection are opaque and may replace what they decorate; (7) a `setattr`/`delattr` with a computed name or a `__dict__` write sets data attributes of an instance unless its object is visibly a module or a class (a module or class name, `cls`, a `type[...]` parameter, `type(x)`, `x.__class__`, `sys.modules[...]`). When the selected code visibly breaks one (a monkey patch such as `mod.f = g`, `Cls.m = ...`, `del Cls.m`, `setattr`/`delattr`, or a `__dict__` write; a `__class__` assignment; a declared or assigned hook; a declared metaclass; an unrecognized decorator), one gate downgrades every binding that depends on it to unresolved, and `--explain` names the reason and the site, e.g. `precision gate: monkey patch: write of C.run at a.py:12 may rebind run` (also `__class__ assignment`, `attribute lookup hook`, `metaclass`, `decorator`). Writes through a method's `self`, an object an ordinary class builds in place, or an annotated parameter are instance writes, not patches of a module or class attribute. `setattr`/`delattr` are recognized as builtins and through the module's own imports of `builtins`, not through other aliases.
- `--analysis-timeout` (default 30s) ends the Java helper at the deadline; Go, C#, TypeScript, Kotlin, and Python check it cooperatively and do not interrupt a single parse. The selection limits (50,000 files, 128 MiB in total, 16 MiB per file) apply to every language.
- `activity` caps the graph at `--max-nodes 500`; unsupported constructs become located analysis barriers, not normal exits.
- `state` never infers a machine from enums: solid edges come from the YAML, and source assignments appear only as dashed "unknown previous state" candidates.
- An ambiguous `--entry`/`--function` lists candidates and exits with 2. Both accept a simple name, qualified name, signature, `context::selector`, or a unique tail of the qualified name aligned to separators (`.`, `/` of a Go package path, a Go receiver `(*T)`), the same in every language: `Base.Hook`, `app.main`, and for Go `Engine.Run`, `(*Engine).Run`, or `gin.Engine.Run` (pointer and value receivers match alike). A Go `package main` (e.g. a `//go:build ignore` generator named as a target beside its library directory) uses the context `<context>#main`, so same-named declarations stay distinct.

See the [sequence examples](examples/sequence/README.md) (Japanese). Japanese details: [sequence](docs/usage.md#静的シーケンス図), [activity](docs/usage.md#単一関数アクティビティ図), and [state](docs/usage.md#明示状態遷移図) diagrams.

### Component and deployment diagrams

```bash
# Package dependencies aggregated into boundaries you declare
umlgen component testdata/package/go --language go \
  --boundary-config testdata/component/go/architecture.yaml --explain -o go-component.puml
umlgen component testdata/kotlin/compatibility/project --language kotlin \
  --boundary-config testdata/component/kotlin/architecture.yaml -o kotlin-component.puml

# Declared Compose topology, optionally mapped to those components
umlgen deployment --manifest testdata/deployment/compose.yaml \
  --boundary-config testdata/deployment/architecture.yaml \
  --mapping-config testdata/deployment/compose-mapping.yaml --explain
```

A minimal boundary file (`version: 1`, separate from `.umlgen.yaml`):

```yaml
version: 1
components:
  - name: API
    match:
      - language: go
        package_prefix: example.test/app/api
    provides: [Orders]
    requires: [Storage]
  - name: Storage
    match:
      - language: go
        package_prefix: example.test/app/storage
    provides: [Storage]
```

`component` never guesses responsibilities from package names; a package matching two components is an error (exit 2). `provides`/`requires` are display contracts and are not auto-connected. `deployment` supports a fixed subset of the Compose Specification and Kubernetes core/apps/batch resources; it shows desired configuration, not observed runtime state, and incomplete topology (for example a Service without a selector) still writes a diagram but exits with 3.

Japanese details: [component diagrams](docs/usage.md#明示コンポーネント図) and [deployment diagrams](docs/usage.md#宣言された配置図).

### Watch mode

`watch` regenerates class (default) or package diagrams when sources, `go.mod`, TypeScript's `package.json`/`tsconfig.json`, or the configuration change, and publishes only fully successful generations.

```bash
umlgen watch ./src --language go -o diagrams/classes.puml
umlgen watch package ./src --dependency-source both --format svg --renderer local -o diagrams/packages.svg
umlgen watch class ./src --interval 1s --debounce 300ms --verbose
```

`--interval` (default `500ms`) is the polling interval and `--debounce` (default `250ms`) the quiet period after the last change. On parse, config, or render failures the previous `.puml` and image are both kept. Stop with Ctrl+C or SIGTERM (exit 0). Other diagram types and Git diffs cannot be watched. Japanese details: [watch](docs/usage.md#保存に追従するwatch).

### Parse cache

Syntax-analysis results for `class`, `package`, and `component` are cached in the OS user cache directory, keyed only by file content, umlgen version, and parser schema. Entries unused for about 30 days are pruned automatically. Source text, ASTs, and file paths are not stored.

```bash
umlgen class ./src --verbose    # shows cache hits
umlgen class ./src --no-cache   # bypass the cache once
umlgen cache clean              # delete all umlgen cache entries
```

Japanese details: [parse cache](docs/usage.md#解析キャッシュ).

### Explaining relationships with `--explain`

`--explain` prints, for each drawn relationship, its kind, the resolved target, the field/parameter/method behind it, the 1-based declaration line, and a short source snippet, plus the analysis scope, failures, unresolved references, and known types left outside the diagram. The `.puml` and images are unchanged, and the explanation is printed even with `--quiet`.

```bash
umlgen class ./src --focus UserService --direction out --relations field --explain --quiet
umlgen diff main...HEAD --explain
```

The output is human-readable text; there is no stable machine-readable schema yet. Japanese details: [reading relationship evidence](docs/usage.md#関係線の根拠を確認する).

## Git diffs and pull requests

```bash
# Changed types and their neighbors since the previous commit
umlgen diff HEAD~1

# Pull request diff against main (merge base), with relation labels, as SVG
umlgen diff main...HEAD --depth 2 --show-relation-labels --format svg --output docs/change-diagram.puml

# Package dependency changes between two immutable commits
umlgen diff main...HEAD --diagram package --dependency-source both --explain

# Text report of added, removed, and changed class relationships
umlgen diff main...HEAD --report relationships --language go --explain
```

Class diffs color added types green, modified yellow, and deleted red (deleted files are read from Git history); the default output is `change-diagram.puml`. A single revision such as `HEAD~1` compares with the working tree, including uncommitted and untracked files; a range `A..B` or `A...B` reads both pinned commits and ignores the checkout, index, and working tree. A TypeScript type moved to another file appears as deleted and added, because its identity includes the file. Package diffs compare complete Git trees, exclude uncommitted changes, and default to `package-change-diagram.puml`. On case-insensitive checkouts (Git `core.ignorecase`, as on Windows and default macOS), targets and the working directory may differ in case from Git's paths; a target matching several case variants is an error. Details: [PR diff guide](docs/pr-diff.md) (Japanese).

umlgen runs Git without the programs a repository configures: no filesystem monitor, hooks, external diff or textconv, no content filters when comparing the working tree (files under a `filter` driver such as Git LFS are compared as stored and may show as modified), and no lazy fetch of missing objects. In a partial clone, fetch the compared commits' objects first (`git fetch --no-filter --refetch`).

Japanese details: [class diffs](docs/usage.md#git差分からクラス図を生成), [package diffs](docs/usage.md#package差分), and the [PR diff guide](docs/pr-diff.md).

### Reusable GitHub Actions workflow

Store the class diff and the full head diagram (PlantUML and SVG) as an artifact on every pull request:

```yaml
jobs:
  umlgen-diff:
    permissions:
      contents: read
    uses: Mino829/umlgen/.github/workflows/umlgen-pr-diff.yml@main
    with:
      source: src/main/java
```

The default CLI on `main` is v1.0.0 and supports `java` (default), `go`, `csharp`, `typescript`, `kotlin`, and `python`, and accepts `jvm` for Java and Kotlin together, which needs v0.10.0 or later. If you pin the workflow to `@v1.0.0`, also set `umlgen-version: v1.0.0`, because the workflow at that tag still defaults to the older CLI. Set `umlgen-sha256` to pin the Linux archive when using a non-default CLI version, and prefer a full commit SHA over `@main` for the workflow itself.

A fenced `umlgen` block in the PR description can narrow the diff with `--include`, `--relations`, `--depth`, and `--direction`. Set `body-filters: false` to ignore PR-body filters. Both diagrams use the comparison merge-base's `.umlgen.yaml`, not the PR head's. See the [GitHub Actions guide](docs/github-actions.md) (Japanese) for all inputs, outputs, and fork security notes, and the [Japanese summary](docs/usage.md#pull-requestで自動生成).

## Configuration

`umlgen init` writes a commented `.umlgen.yaml` with every setting. A minimal file:

```yaml
language: auto          # auto, java, go, csharp, typescript, kotlin, python, or jvm
source:
  - src/main/java
exclude:
  - generated
output:
  file: diagrams/model.puml   # shared by all commands; omit for per-command defaults
  format: svg                 # plantuml, svg, or png
renderer:
  type: auto                  # auto, local, jar, or server
  timeout: 30s
diagrams:
  package:
    dependency_source: both
```

Precedence is **CLI flags > configuration file > built-in defaults**. The configuration file is `.umlgen.yaml` in the current directory, or only the file given with `--config` (which replaces `.umlgen.yaml` and must exist). An explicitly passed CLI value wins even when empty (`--language ""` means `auto`). Paths in YAML are relative to the configuration file; CLI paths are relative to the current directory. Unknown keys under `diagrams` are configuration errors (exit 2).

For `sequence`, `activity`, `state`, `component`, and `deployment`, you can supply the required inputs in the configuration file instead of passing flags. Each command's `--help` lists the corresponding YAML keys.

A `.umlgen.yaml` that is picked up automatically may come from a checkout you have not reviewed, so it is restricted; a file named with `--config` (including `--config .umlgen.yaml`) is not.

The automatically loaded file must be a regular file no larger than 16 MiB. If it is a symbolic link, it must point inside the same Git repository (the working directory outside Git).

- Its paths (`source`, `output.file`, `diagrams.state.state_config`, `diagrams.component.boundary_config`, `diagrams.deployment.manifest` / `boundary_config` / `mapping_config`) must resolve, symbolic links included, inside the Git repository containing the file (the file's directory outside Git). Otherwise umlgen names the key and exits with 2. Paths given on the command line are never restricted and replace the configured ones.
- Its `renderer.type: server` requires `--renderer server`, which can use the file's `server_url`. Setting only `--server-url` does not opt in. To trust the file's renderer choice, name the file with `--config`. Otherwise umlgen exits with 2 and sends nothing.
- An output you did not name (a default such as `class-diagram.puml`, also when `--config` names a file without `output.file`, or the automatic file's `output.file`) is written, symbolic links followed, only to a `.puml`, `.svg`, or `.png` file inside the repository and outside `.git`; otherwise umlgen exits with 2 before analysis and writes nothing. One-shot `.puml` outputs named with `--output` or with the `output.file` of a `--config` file keep following links anywhere; an SVG/PNG image instead replaces the file at its path, so an image path that is a symbolic link is replaced by the image and its target is not updated; while `watch` rejects an output file that is itself a symbolic link or directory, and an output colliding with a source, configuration, or module file, even when named with `--output`. Such an output also replaces only existing files umlgen generated. Every diagram umlgen writes has the comment `' generated by umlgen; remove this line to keep umlgen from replacing this file` right after `@startuml`. An existing `.puml` starting with those two lines is replaced together with the SVG/PNG beside it, which is taken to be rendered from it. Any other existing file (a hand-written or empty diagram, or an image such as a logo with no umlgen diagram beside it) is kept: umlgen writes nothing after analysis and exits with 4, and `--output` naming the file replaces it. Remove the comment line to keep your edits to a generated diagram; this protects it only from outputs you did not name, since `--output` and the `output.file` of a `--config` file skip this check (the destination checks above still apply). A diagram written by an earlier umlgen lacks the line; regenerate it once with `--output`. `watch` makes the same check before each publication; when it refuses, it does not exit but reports the failed generation, keeps the existing files, and keeps watching.

Rendering: the local `plantuml` command and `PLANTUML_JAR` run with `PLANTUML_SECURITY_PROFILE=SANDBOX` unless you set that variable yourself (generated diagrams need no includes or URLs). The server renderer requires an `http`/`https` `server_url`, does not follow redirects, and stores a response only if it is PNG or SVG data. If rendering fails, the `.puml` and any previous image are kept. Replacing an image preserves its existing file permissions.

Japanese details: [configuration file](docs/usage.md#設定ファイル), [automatically loaded configuration](docs/usage.md#自動で読み込まれた設定ファイルの扱い), and [SVG/PNG output](docs/usage.md#svgpng出力).

## Exit codes

| Code | Meaning |
| ---: | --- |
| 0 | Success |
| 1 | General or target error, or failure to read an input or definition file |
| 2 | Invalid CLI arguments or configuration |
| 3 | Failed or incomplete analysis (source files that could not be parsed, an ambiguous type in a relationship report, a deployment manifest whose topology cannot be fully resolved, and similar); umlgen may write a partial diagram or report, or no new output. Takes precedence over a rendering failure, which is still reported as a warning |
| 4 | Output error |
| 5 | SVG/PNG rendering error (the `.puml` is kept) |

## Compatibility and known limitations

The [compatibility policy and CLI specification](docs/compatibility.md) (Japanese) lists what v1.0.0 keeps stable:

- **Stable**: commands and subcommands, flags, `.umlgen.yaml` keys, exit codes 0–5, default output file names and the `.puml`/image naming rule, the generated-file marker line, and the inputs of the reusable workflow.
- **May change in minor releases**: diagram content as analysis improves (relationships, multiplicity, resolved call targets), `--explain` wording, diagnostic messages, and the PlantUML text apart from the marker line.
- **Breaking changes** to the stable scope happen only in major releases; a feature is removed only after at least one minor release that warns about it.
- **Supported versions** follow [SECURITY.md](SECURITY.md): only the latest minor release (currently 1.0.x) receives security fixes. Requirements are listed under [Supported languages and diagrams](#supported-languages-and-diagrams) and [Go](#go).

Unsupported constructs and known limitations per language and diagram are collected in [known limitations](docs/limitations.md) (Japanese).

## Further documentation

All detailed documents are in Japanese:

- [Japanese README](README.md) (Japanese): the same overview and index
- [Detailed reference](docs/usage.md) (Japanese): complete reference for every command, the output and configuration rules, and the analysis scope per language
- [macOS setup guide](docs/macos-setup.md) (Japanese) and [Windows setup guide](docs/windows-setup.md) (Japanese)
- [PR diff guide](docs/pr-diff.md) (Japanese) and [GitHub Actions integration](docs/github-actions.md) (Japanese)
- [Architecture: analysis, shared model, and projection](docs/architecture.md) (Japanese)
- [Performance baseline](docs/performance.md) (Japanese)
- [Analysis accuracy on real projects](docs/accuracy.md) (Japanese)
- [Development direction](docs/development-direction.md) (Japanese), [operating policy and candidates](docs/next-steps.md) (Japanese), and [release and development history](docs/history.md) (Japanese)
- [Compatibility policy and CLI specification](docs/compatibility.md) (Japanese) and [known limitations](docs/limitations.md) (Japanese)
- [PR diff demo](examples/order-service/README.md) (Japanese), [package diagram examples](examples/package-diagrams/README.md) (Japanese), [sequence examples](examples/sequence/README.md) (Japanese)
- [umlgen's own package diagram](docs/diagrams/README.md) (Japanese)

## License, security, and contributing

- License: [MIT](LICENSE). `umlgen licenses` prints it followed by the license and notice texts of the Go runtime and every third-party module statically linked into the binary (also in [`internal/licenses/LICENSES.txt`](internal/licenses/LICENSES.txt)); release archives contain only the executable, so redistributors can ship that output alongside it
- Security: see the [security policy](SECURITY.md) to report vulnerabilities
- Contributing: see [CONTRIBUTING.md](CONTRIBUTING.md) (Japanese)

## Feedback and bug reports

umlgen covers class, sequence, and the other diagrams in all six languages, and is now improved based on user feedback. Short notes and reviews are welcome.

- **Bugs**: [Bug report](https://github.com/Mino829/umlgen/issues/new?template=bug_report.yml) (crashes, errors, behavior that differs from the documentation)
- **Wrong or missing diagram content**: [Diagram accuracy](https://github.com/Mino829/umlgen/issues/new?template=diagram_accuracy.yml). A small snippet and the `--explain` output make fixes much easier.
- **Feature requests**: [Feature request](https://github.com/Mino829/umlgen/issues/new?template=feature_request.yml)
- **Impressions and reviews**: [Feedback](https://github.com/Mino829/umlgen/issues/new?template=feedback.yml)
- **Questions, ideas, and sharing diagrams**: [Discussions](https://github.com/Mino829/umlgen/discussions)
- **Vulnerabilities**: report privately through a [security advisory](https://github.com/Mino829/umlgen/security/advisories/new), not a public issue ([SECURITY.md](SECURITY.md))

Please do not paste secrets or confidential source code.
