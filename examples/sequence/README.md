# 静的シーケンス図

Java・Go・C#・TypeScript・Kotlin・Pythonの指定entryから、ソース上の呼び出しと構造化制御領域を描く。実行trace・完全なCall Graph・実ビルドの検証ではない。Java／Goはv0.6.0以降、C#・TypeScriptはv0.10.0以降、Kotlin・Pythonは次期リリース予定の開発版で利用できる。

## 代表ソースを実行する

リポジトリrootで実行する。ビルドにはGo 1.25以上とCコンパイラ、Java sequenceには別途JDK 17以上の`java`が必要。画像にはlocal PlantUML等のレンダラーも必要だが、PlantUML用JREだけではJavaの意味解析はできない。

```bash
go build -o /tmp/umlgen-sequence-demo ./cmd/umlgen

/tmp/umlgen-sequence-demo sequence testdata/sequence/go \
  --language go --entry PlaceOrder --explain \
  -o /tmp/umlgen-go-sequence.puml

/tmp/umlgen-sequence-demo sequence testdata/sequence/java \
  --language java --entry PlaceOrder --java-release 17 --explain \
  -o /tmp/umlgen-java-sequence.puml

# 同じソースを実画像へ。生成済み.pumlも保持する
/tmp/umlgen-sequence-demo sequence testdata/sequence/go \
  --language go --entry PlaceOrder --format png --renderer local \
  -o /tmp/umlgen-go-sequence.png
/tmp/umlgen-sequence-demo sequence testdata/sequence/java \
  --language java --entry PlaceOrder --format svg --renderer local \
  -o /tmp/umlgen-java-sequence.svg
```

入力は[`testdata/sequence/go`](../../testdata/sequence/go)と[`testdata/sequence/java`](../../testdata/sequence/java)。どちらも外部project依存なしで解析できる。

| entry | 読み取れること／断定しないこと |
| --- | --- |
| Go `PlaceOrder` | `Input()`の後に`pricing.Total(...)`。`valid && Check()`の右辺は条件付き。if/else・loopを保持。`repo.Save`と`notify()`は動的候補で、本体を順次実行した図にしない |
| Java `PlaceOrder` | 引数中の`Input()`→`Pricing.Total(...)`、constructor、finalな直接呼び出しを展開。interfaceの`repository.Save`は候補、`Runnable.run`は動的対象のまま |
| Go `Exchange` | send／receive／selectを表示するが、channelの通信相手・待機解除・goroutine間の順序は補わない |
| Go `Closures`／Java `Lambdas` | リテラル／lambdaの作成と本体実行を分離。Goの即時呼び出しは展開するが、保存した関数値／lambdaを作成時に実行したことにしない |
| 両言語 `Recur` | 再帰を明示して打ち切る。無限に展開しない |
| Java `Exceptional` | try/catch/finallyを未対応barrierとして表示。finally後の`Store.Stored()`を通常の必須後続として描かず、位置付きの省略を残す |

Go `PlaceOrder`の`defer Cleanup()`は登録、`go Worker()`は非同期起動として表示する。両者の本体を同期展開せず、deferの終了時LIFO実行、goroutineのjoin・完了順序を生成しない。候補に`LocalRepository.Save`があっても、その`store.Stored()`を確定した呼び出しとして挿入しない。Javaはfinalな直接呼び出しの`LocalRepository.Save`だけを展開し、interface候補の同メソッドを重ねて実行した図にしない。

定数を含むソース式も表示上の根拠であり、採用分岐・実行値・実際のループ回数を評価した結果ではない。複数branchは代替経路で、表示メッセージ数は実行回数ではない。

## C#

```bash
/tmp/umlgen-sequence-demo sequence testdata/sequence/csharp \
  --language csharp --entry Shop.Checkout.PlaceOrder --explain \
  -o /tmp/umlgen-csharp-sequence.puml
```

入力は[`testdata/sequence/csharp`](../../testdata/sequence/csharp)。選択した`.cs`をTree-sitterで読むだけで、`dotnet`・MSBuild・restore・NuGet・analyzer・source generatorは実行せず、.NET SDKも不要。

| entry | 読み取れること／断定しないこと |
| --- | --- |
| `Shop.Checkout.PlaceOrder` | 引数中の`Input()`→`Pricing.Total`→`Discount`、`&&`右辺の条件付き呼び出し、if/else・foreach、拡張メソッド`Summarize`、ローカル関数を展開。interfaceの`repository.Save`は候補、delegateの`callback()`は未展開、ラムダ本体は作成時に実行しない |
| 同 `await SaveAsync(...)` | async呼び出しは同期callee展開とは別の「awaited, may suspend」メッセージ。完了順序・スレッドは推定しない |
| `Shop.Checkout.Exceptional` | try/catch/finallyを未対応barrierの領域として表示。後続の`Cleanup()`を無条件呼び出しとして描かない |
| `Shop.Checkout.ChooseOverload`／`UnprovenOverload` | リテラル型で証明できるoverloadだけ展開。未証明なら候補のみ（`--explain`に理由） |
| `Shop.Derived.ctor`／`Run` | `base(...)`の連鎖を展開。virtual呼び出しは候補、`base.Hook()`は直接 |
| `Shop.Checkout.Recur` | 再帰を省略として明示 |

entryは`Namespace.Type.Method`、オーバーロードは`--entry 'Shop.Checkout.Overloaded(int)'`のように引数型まで指定する。ジェネリック型名は型パラメーター数を付ける（例: ``--entry 'Shop.Box`1.Get'``）。コンストラクターは`Shop.Derived.ctor`、プロパティのアクセサーは`Shop.Order.Total.get`／`Shop.Order.Total.set`のように指定する。曖昧なら候補を表示して終了コード2。

ソースルートまでの最も近い`.csproj`を目印にして、別プロジェクトの型は選択ソースに含まれていても呼び出し解決では外部として扱う。`.csproj`の内容やプロジェクト参照は評価しない。`--analysis-timeout`は協調的に確認し、1ファイルのTree-sitter解析中は強制中断しない。

## TypeScript

```bash
/tmp/umlgen-sequence-demo sequence testdata/sequence/typescript \
  --language typescript --entry Checkout.placeOrder --explain \
  -o /tmp/umlgen-typescript-sequence.puml
```

入力は[`testdata/sequence/typescript`](../../testdata/sequence/typescript)。選択した`.ts`／`.tsx`をTree-sitterで読むだけで、`tsc`・Node・npmは実行せず、依存もdownloadしない。import・barrel（`export *`）・`tsconfig.json`の`paths`・workspace packageはクラス図と同じ規則で解決し、`node_modules`は読まない。

| entry | 読み取れること／断定しないこと |
| --- | --- |
| `Checkout.placeOrder` | 引数中の`this.input()`→barrel経由の`total`→`discount`、`&&`右辺の条件付き呼び出し、if/else・for...of、interfaceの`repository.save`は実装クラスの候補（`MemoryRepository`／`SqlRepository`）、`const callback = () => ...`は作成時に実行せず`callback()`は`function-value`で未展開、`await this.saveAsync(...)`は「awaited, may suspend」、入れ子関数`local`と`paths`経由の`now`を展開 |
| `Checkout.exceptional` | try/catch/finallyを未対応barrierの領域として表示。後続の`cleanup()`を無条件呼び出しとして描かない |
| `Checkout.dynamic` | `handlers[key]()`は`dynamic`、public メソッド`this.extension()`は`virtual`（サブクラスのoverrideがあり得る）で本体を展開しない |
| `recur` | 再帰を省略として明示 |
| `Derived.constructor`／`Derived.hook` | `super(...)`・`super.hook()`を直接展開。`this.prepare()`などprivateは直接 |
| `Derived.useAccessors` | getter／setterの呼び出し。overrideされ得るので`virtual` |
| `Tools.helper` | namespace内の関数 |
| `View`（`view.tsx`） | 属性・子の式の後にJSXコンポーネント`<Panel>`を`jsx-component`として表示（候補のみ）。`<div>`などの小文字タグは呼び出しにしない |
| `seqshop/defaults.default` | `export default function () {}`。名前付きなら宣言名 |

entry書式: 単純名（`placeOrder`）、モジュール内パス（`Checkout.placeOrder`・`NS.f`・`Derived.constructor`・`Base.total.get`／`.set`・入れ子関数は`Checkout.placeOrder/local`）、完全名（`seqshop/checkout.Checkout.placeOrder`。モジュールはpackageのディレクトリ＋ファイル名）、signature（`'seqshop/checkout.Checkout.placeOrder(Order,boolean)'`）、`<root>::<signature>`。同名が複数あれば候補を表示して終了コード2。

解析境界: 呼び出し先が1つに決まる場合（module／namespaceの関数、`const`の関数値、入れ子関数、クラス名経由の`static`、`this`上の`private`／`#private`、`super`、`new`で作った値・`private readonly`フィールドへの呼び出し）だけ展開する。`let`／`var`の関数値、引数の関数、overrideされ得るメソッド、interface／abstractメンバー、`obj[key]()`、IIFE、generator、`import()`、外部package、Promiseの`then`／`catch`、JSXコンポーネントは展開せず、候補または未展開で示す。フィールド初期化・decorator・引数の既定値・static blockの暗黙の実行は推定しない。`--analysis-timeout`は協調的に確認し、1ファイルのTree-sitter解析中は強制中断しない。

### 実コードでの確認

メンテナーが固定コミットの各コーパスでcanonical entry候補から均等に400件を抽出し、各entryに対してCLIの`sequence --language typescript --entry <selector> --explain`を実行した。PlantUMLの構造は、`@startuml`と`@enduml`が各1個あり、`alt`／`opt`／`loop`／`group`／`par`／`critical`／`break`と`end`が対応することを確認した。

| コーパス | 成功／実行 | panic | エラー | timeout | 構造不正 | 最長実行時間 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| typeorm `a68efbacdfce`（`packages/typeorm/src`） | 400／400 | 0 | 0 | 0 | 0 | 0.88秒 |
| excalidraw `597a2c8fcbfb`（`packages`） | 400／400 | 0 | 0 | 0 | 0 | 1.19秒 |

手元のチェックアウトは `UMLGEN_SEQUENCE_CORPUS=typescript:<dir>,... go test ./internal/cli -run TestSequenceCorpus -v` でも検証できる。このテストはfragmentの対応に加えて`else`の位置・参加者の宣言・legendも検査する。同梱の`testdata/typescript`と`testdata/sequence/typescript`は通常の`go test`でも検証する。

## Kotlin

```bash
/tmp/umlgen-sequence-demo sequence testdata/sequence/kotlin \
  --language kotlin --entry Checkout.placeOrder --explain \
  -o /tmp/umlgen-kotlin-sequence.puml
```

入力は[`testdata/sequence/kotlin`](../../testdata/sequence/kotlin)。選択した`.kt`をTree-sitterで読むだけで、kotlinc・Gradle・kapt／KSPは実行せず、依存もdownloadしない。型名はクラス図と同じ規則（明示import・`as`別名・同一package・`*` import・入れ子型と継承した入れ子型・typealias）で解決する。

| entry | 読み取れること／断定しないこと |
| --- | --- |
| `Checkout.placeOrder` | 引数中の`input()`→トップレベル関数`total`→`discount`、`&&`右辺の条件付き呼び出し、if/else・for・`when`の各分岐、ローカル関数`stamp`と`now`を展開。interfaceの`repository.save`は実装クラスの候補（`MemoryRepository`／`SqlRepository`） |
| `Checkout.exceptional` | try/catch/finallyを未対応barrierの領域として表示。後続の`cleanup()`を無条件呼び出しとして描かない |
| `Checkout.dynamic` | 関数型の引数`callback(order)`は`function-value`、open関数`base.describe()`は`virtual`でoverride候補付き、ラムダで初期化した`val`の呼び出しは直接、`by lazy`の読み取りは`lazy`（初回アクセスでだけ初期化）、拡張関数`order.summarize()`は直接、`Derived("x").describe()`は実行時classが確定するので直接 |
| `Checkout.sync` | `suspend`関数`fetch`は`suspend call; may suspend:`で展開。`launch`／`async`は`async launch; no join:`でラムダへの非同期メッセージ（本体は展開せず、joinも推定しない）。`deferred.await()`・`delay`は中断し得る外部呼び出し、`withContext`はラムダの本体をその場に描く |
| `Checkout.sync/lambda@64:22` | `launch`に渡したラムダの本体 |
| `Checkout.scoped` | `?.let`はopt、`Receipt().apply { stamp() }`・`with(audit) { record() }`はレシーバーのメンバーを直接、`repeat`はloop、`return@also`はラムダだけを抜けるnote |
| `Checkout.pricing` | 演算子オーバーロード`a + b`・中置関数`a merge b`（拡張関数）、companion objectの`Checkout.create()`、`object`の`Registry.register`、getter／setter |
| `seqshop.Derived.constructor()` | `this(...)`→主コンストラクタ→`Base(...)`→初期化子・`init`ブロックを宣言順に展開 |
| `shapes` | abstract・sealed・enum定数のbodyによるoverrideは候補。`Mode.FAST.speed()`はenum定数が確定するので直接 |
| `Formatter.use` | 引数の数・名前付き引数・デフォルト引数・`vararg`・リテラルの型で決まるoverloadだけ展開。決まらなければ候補 |
| `Checkout.recur` | 再帰を省略として明示 |

entry書式: 単純名（`placeOrder`）、package抜きのパス（`Checkout.placeOrder`・`Outer.Inner.m`・`Checkout.Companion.create`・`Registry.register`・`Checkout.constructor`・`Order.total.get`／`.set`・`Checkout.rates.lazy`・`object`の初期化`Registry.init`・ローカル関数`Checkout.placeOrder/stamp`・ラムダ`Checkout.sync/lambda@64:22`・拡張関数`Order.summarize`）、完全名（`seqshop.Checkout.placeOrder`、トップレベル関数は`seqshop.total`）、signature（`'seqshop.Checkout.placeOrder(Order,Boolean)'`、拡張関数は`'seqshop.summarize(this Order)'`、`vararg`は`Int...`）、`<root>::<signature>`。同名が複数あれば候補を表示して終了コード2。ラムダのIDはソース上の行・列を含むため、編集すると変わる。

解析境界: 呼び出し先が1つに決まる場合（open／abstract／overrideでないメンバー、`private`、`final override`、`super`、`object`・`companion object`のメンバー、コンストラクタ、トップレベル関数・ローカル関数、ラムダで初期化した`val`、受け取り側の型が宣言どおりの拡張関数・中置関数・演算子）だけ展開する。open・abstract・interfaceのメンバーはoverride候補付き、関数値・`by lazy`・委譲プロパティ・証明できないoverload・`expect`／`actual`の重複は展開しない。型が分からない暗黙のレシーバー（外部の型への`apply`・`with`、外部関数に渡したラムダ。Exposedの`transaction {}`など）の中や、選択外の上位型を持つclassの中の非修飾呼び出しは、レシーバー側のメンバーが優先され得るため候補として示す。スコープ関数・`repeat`／`forEach`以外のラムダはその場で実行しない別callableとして根拠に列挙する。`launch`／`async`・`withContext`などは`kotlinx.coroutines`をimportしたファイルでだけ認識する。デフォルト引数の式、`object`・companionの遅延初期化は暗黙に描かない。構文エラーのファイルはcallableを解析せずエラー診断にする（終了コード3）。`--analysis-timeout`は協調的に確認し、1ファイルのTree-sitter解析中は強制中断しない。

精度ゲート: ラムダ・SAM変換・spread／`vararg`・名前付き引数の後の位置引数・型パラメーター・nullableなレシーバーや引数を含む呼び出しは、同名の別の宣言が選択ソースにあれば展開しない。同名のメンバーと拡張関数の競合・重複した型宣言・interface委譲・smart castできないnullableなレシーバー・選択外のsuperclassやinterfaceのデフォルト実装を経由する`super`は常に展開しない。どの場合も`--explain`の根拠は`precision gate:`で始まり、候補を列挙する。`x.apply { }`などは`x`の型のメンバーが分かるときだけスコープ関数として描く（詳細は[README](../../README.md)）。

JavaとKotlinの間: どちらの方向の呼び出しも展開しない。Kotlin sequenceはJavaの型を外部の型（`external`）として扱い、`--language java`のsequenceはKotlinの宣言を参照しない。まとめて解析するにはjavacからKotlinの宣言が見える必要があるため対象外で、`--language jvm`のsequenceは終了コード2。Kotlinのファイルファサード（`FooKt`）は扱わず、トップレベル関数は`<package> (top level)`の参加者として描く。

### 実コードでの確認（Kotlin）

メンテナーが固定コミットの各コーパスでcanonical entry候補から均等に最大600件を抽出し、各entryに対してCLIの`sequence --language kotlin --entry <selector> --explain`を実行した。PlantUMLの構造はTypeScriptと同じ基準で確認した。

| コーパス | 成功／実行 | panic | エラー | timeout | 構造不正 | 最長実行時間 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| nowinandroid `2982e63cb691` | 600／600 | 0 | 0 | 0 | 0 | 0.36秒 |
| Exposed `2155033acd9f`（`exposed-core`） | 600／600 | 0 | 0 | 0 | 0 | 0.40秒 |
| Exposed `2155033acd9f`（`exposed-tests`） | 600／600 | 0 | 0 | 0 | 0 | 0.70秒 |
| Exposed `2155033acd9f`（`exposed-dao`） | 525／525 | 0 | 0 | 0 | 0 | 0.07秒 |

手元のチェックアウトでは次のようにも実行できる。

```bash
UMLGEN_SEQUENCE_CORPUS=kotlin:/work/Exposed,kotlin:/work/nowinandroid UMLGEN_SEQUENCE_CORPUS_MAX=400 \
  go test ./internal/cli -run TestSequenceCorpus -v
```

Exposedの2つの不正なテンプレートファイルは構文エラーの診断になり、そのcorpusの実行は終了コード3を許容する。同梱の`testdata/kotlin`（構文エラーのファイルを含む）と`testdata/sequence/kotlin`の全entryは通常の`go test`でも検証する。

## Python

```bash
/tmp/umlgen-sequence-demo sequence testdata/sequence/python \
  --language python --entry Checkout.place_order --explain \
  -o /tmp/umlgen-python-sequence.puml
```

入力は[`testdata/sequence/python`](../../testdata/sequence/python)（通常package `seqshop`）。選択した`.py`をTree-sitterで読むだけで、対象コードをimport・実行せず、インタープリター・mypy・pyright・依存ツールも使わず、依存もdownloadしない。module名はクラス図と同じ規則（通常package・プロジェクトマーカー・`src`レイアウト）で決め、別のimport rootにある同名moduleとは結合しない。

| entry | 読み取れること／断定しないこと |
| --- | --- |
| `Checkout.place_order` | `from . import pricing`経由の`pricing.subtotal`→`discount`→`rate`、`and`右辺の条件付き呼び出し、if／elif／else・for、名前修飾されたprivateメソッド`self.__check`などを展開。`Receipt(order)`は`Receipt.__init__`、その値の`receipt.stamp()`は実行時classが確定するので直接。入れ子関数`stamp`と`now`も直接。Protocolの`self.repo.save`は実装クラスの候補（`MemoryRepository`／`SqlRepository`）、注釈付き引数`order.compute_total()`は`virtual` |
| `Checkout.exceptional` | try/except/finallyを未対応barrierの領域として表示。後続の`self.cleanup()`を無条件呼び出しとして描かない |
| `Checkout.regions` | `match`のcase別alt（`case _`で網羅）、`while`のloopと`while-else`の別opt、内包表記のloop、ジェネレーター式は要素を遅延評価するnote、条件式のalt。ラムダは作成時に実行せず、呼び出した位置で展開 |
| `seqshop.sync.sync` | `await fetch(...)`は展開、awaitしない`notify(...)`はコルーチンの作成だけ（本体は描かない）。`asyncio.create_task`・`gather`はスケジュールで、awaitした位置以外ではjoinを推定しない。`async with`は`__aenter__`と`__aexit__`をawait付きで示し、以降を省略 |
| `consume` | ジェネレーター関数`numbers(3)`の呼び出しは`generator`で本体を展開しない |
| `use_ledger` | 任意のデコレーター付き`audited`は未解決（候補のみ）。`Ledger.open()`（`@staticmethod`）・`Ledger.create()`（`@classmethod`）はクラス名経由で直接、`cls()`は`virtual`。`Ledger()`の値の`balance`のgetter／setterは直接、注釈付き引数`order.total = 3`のsetterは候補 |
| `shapes` | `typing.final`の`Leaf`は`super().__init__()`・`super().describe()`をC3のMROで直接展開。finalでない`Middle`の`super().describe()`は部分クラスがMROを変え得るため候補。菱形継承`Diamond`はC3順で`Left.describe`、`Base.describe(leaf)`は直接 |
| `dynamic` | `getattr`は`dynamic`、`importlib.import_module`は`dynamic-import`、`Any`・`Optional`の引数、条件付き定義の`maybe()`、`*`で展開する引数の`helper(*[])`は未解決。Protocol・ABCの引数は候補 |
| `main` | `seqshop/__init__.py`の再export経由で`Checkout(...)`→`Checkout.__init__`、その値の`checkout.cleanup()`は直接 |
| `Checkout.recur` | 再帰を省略として明示 |

entry書式: 単純名（`place_order`）、module内のパス（`Checkout.place_order`・入れ子関数`Checkout.place_order/stamp`・`Checkout.__init__`・プロパティのアクセサー`Order.total.get`／`.set`・ラムダ`Checkout.regions/lambda@78:19`）、完全名（`seqshop.checkout.Checkout.place_order`・`seqshop.pricing.discount`）、引数名付きsignature（`'seqshop.checkout.Checkout.place_order(self,order,express)'`）、`<import-root>::<signature>`。`pkg/__init__.py`はmodule `pkg`。同名が複数あれば候補を表示して終了コード2。ラムダのIDはソース上の行・列を含むため、編集すると変わる。

精度ゲート: Pythonは動的型付けなので、呼び出し先が1つに決まると構文と型注釈から示せる場合（条件なしで1回だけ定義したmodule関数・入れ子関数、同じimport rootからの明示import・再export、`Foo()`で作った値、クラス名での修飾、`typing.final`のclass・メソッド、名前修飾されたprivateメソッド、`typing.final`のclass内の`super()`）だけ展開する。型注釈は部分クラスも許す契約なので、`self`・`cls`・注釈付きのレシーバーはoverride候補付きで示す。条件付き・重複した定義、`global`／`nonlocal`の再束縛、`*` import、`globals()`、`Any`・注釈なし・`Optional`／union・型変数、任意のデコレーター、実装のない`@overload`、属性への代入・`setattr`・`__dict__`の変更・`__getattribute__`、メタクラス・`__new__`・証明できないMRO、引数の形が合わない呼び出しや`*`／`**`で展開する引数は、`--explain`の根拠に`precision gate: <種類>: <詳細>`を示して候補を列挙する。構文エラーのファイルはcallableを解析せずエラー診断にする（終了コード3）。`--analysis-timeout`は協調的に確認し、1ファイルのTree-sitter解析中は強制中断しない。

静的な前提: 選択したコードが目に見えて反しない限り、選択外からmodule・classの属性や`__class__`を再代入しない、宣言していない属性フックやメタクラスはない、標準ライブラリの名前は本物、選択外のデコレーターは不透明、名前を計算する`setattr`や`__dict__`への書き込みは対象が目に見えてmodule・classでない限りインスタンスのデータ属性を設定するだけ、と仮定する（一覧は[README](../../README.md)のPython sequenceの項）。モンキーパッチ・`__class__`への代入・フック・メタクラスが選択したコードに見えると、依存する束縛を未解決にし、`--explain`に`precision gate: monkey patch: write of C.run at a.py:12 may rebind run`のように理由と位置を示す。

### 実コードでの確認（Python）

メンテナーが`scripts/accuracy-corpus.json`の固定コミットの`requests`と`fastapi`で、canonical entry候補から均等に最大400件を抽出し、各entryに対してCLIの`sequence --language python --entry <selector> --explain`を実行する。

```bash
UMLGEN_SEQUENCE_CORPUS=python:<requests-src>,python:<fastapi-source> UMLGEN_SEQUENCE_CORPUS_MAX=400 \
  go test ./internal/cli -run '^TestSequenceCorpus$' -v
```

結果（成功／実行・panic・エラー・timeout・構造不正・最長実行時間）は計測後に記載する。同梱の`testdata/python`と`testdata/sequence/python`の全entryは通常の`go test`でも検証する。

## entryと上限
entryは一意な単純名、完全名、引数型を含むsignature、または`context::signature`。同名別root・overloadを最初の一致で選ばず、候補を表示して終了コード2にする。

```bash
# Overloadedは曖昧。int版を明示する
/tmp/umlgen-sequence-demo sequence testdata/sequence/java \
  --language java --entry 'sample.Checkout.Overloaded(int)' \
  -o /tmp/umlgen-overloaded.puml

# entry直下の呼び出しは残し、その本体の展開を止める
/tmp/umlgen-sequence-demo sequence testdata/sequence/go \
  --language go --entry PlaceOrder --max-call-depth 0 \
  --max-participants 8 --max-messages 5 --explain \
  -o /tmp/umlgen-bounded.puml
```

既定は深さ3・参加者30・メッセージ200。参加者上限にはentry自身も含む。上限・再帰・非対応は位置付きの省略として図と説明に残る。上限を超えて黙って切り捨てない。深さを下げても、選択ソース全体の型検査コストが定数になるわけではない。

## YAML

`.umlgen.yaml`の例。`source`と`output.file`は設定ファイル基準。CLIの明示指定はYAMLに優先し、`--exclude`は設定リストを置き換える。

```yaml
language: go
source: [./src]
output:
  file: ./artifacts/sequence.puml
  format: plantuml
diagrams:
  sequence:
    entry: PlaceOrder
    max_call_depth: 3
    max_participants: 30
    max_messages: 200
    java_release: 17
    analysis_timeout: 30s
```

`java_release`はJava解析時に使う。CLIの`--java-release`はJava専用。未知のnamespace・キー・誤った型は引数エラー。`output.file`が未指定またはnullなら`sequence-diagram.puml`を使い、class／packageの既定ファイルを上書きしない。明示した共有output設定は全コマンドで使うため、図ごとに出力先を分ける。

sequenceは毎回、取得済みの現在の入力から意味解析する。class／packageの構文キャッシュを意味情報として流用しない。`--no-cache`、`--include`、型／packageのfocus・relations・visibility・layout・skinparam flagは受け付けない。既存class／package用YAML設定はsequenceへ適用しない。`diff --diagram sequence`も未対応。

## 解析と実行の境界

- **Go:** 標準`go/parser`＋`go/types`。importは選択済みローカルpackageと`unsafe`のみ。標準ライブラリを含む他のimportのexport data・ソースはロードしない。`fmt`等が不足すれば診断付きの部分解析になる。goコマンド・`GOPACKAGESDRIVER`・module download・cgo・project buildは実行しない。build tags／GOOSによるファイル選別・`go.work`／replace等を含む実ビルド環境の再現は行わない。
- **Java:** JDK標準の`JavacTask.parse`／`analyze`。指定releaseをinstalled JDKがサポートしている必要がある。project classpath／sourcepath／processorpathは空、annotation processing・暗黙のソースロード・code generationを無効にした組込みhelperだけを実行する。JDKの標準API以外の外部依存はロードしない。Maven／Gradle・対象のmain／constructor／static initializer・annotation processor・pluginは実行しない。対象を実行するための`.class`は生成しない。ambientなJava option／classpath変数を引き継がず、helperのメモリ・出力と実行時間を制限する。
- **期限:** `--analysis-timeout`は既定30秒。Java helperの終了と継承された出力pipe待機を制限する。Goは解析段階間の協調的な期限確認で、単一の`go/types`呼び出しを強制中断するwall-clock保証ではない。画像生成の期限は別の`--render-timeout`。
- **範囲:** 選択外の本文・reflection・DI・proxy・runtimeのクラス・関数値の全フローを解決しない。動的候補は選択ソースの型情報に基づく代替であり、完全な候補集合や実際のdispatch先とは主張しない。未対応構文・制御移動・例外経路の先を正常な直列呼び出しに置き換えない。

## 根拠と失敗の読み方

`--explain`はentryと候補のcanonical ID、backend、取得したソースのhash・UTF-8 byte位置・行／byte列・抜粋、診断、各省略理由を表示する。説明は解析した入力そのものから作り、後でファイルを読み直さない。図のラベルは一意な相対パスと短縮名で読みやすくし、完全なidentityは説明に保持する。公開JSON出力APIではない。

| 終了コード | sequenceの意味 |
| --- | --- |
| 0 | 対応範囲の投影を生成。動的候補・未解決dispatch・位置付きの非対応警告は残り得る |
| 1 | Java helper不足・実行失敗・解析期限等。生成前なら既存図を保持 |
| 2 | 不正flag／設定、entry未指定・曖昧、解析エラーなしでentryが存在しない |
| 3 | 構文／型／読取エラー。entryが利用可能なら部分図＋診断、利用不能なら既存図を保持 |
| 4 | 出力失敗 |
| 5 | 描画失敗・期限・0バイト画像。生成済み.pumlと要求した説明は保持。部分図で描画も失敗した場合は警告を表示して3 |

Go／Javaとも構文エラーが重なる宣言をentryとして採用せず、パーサーが回復生成したsignature・本体・閉じ括弧で前回図を上書きしない。Goでは壊れた宣言内の関数リテラルも独立候補として漏らさず、EOFで閉じbraceが欠落した本体も拒否する。一方、妥当な別関数や構文は正しいが型情報が不足するentryは、診断付きの部分解析として利用できる。regular source fileのみを読み、symlink／特殊ファイルは診断する。解析の不完全さを「呼び出しが存在しない」と解釈しない。

解析はローカルで行う。明示的な`--renderer server`では、呼び出し式・ソース上の条件・型名等を含む生成PlantUMLを指定serverへ送る。機密ソースにはlocal／jar rendererを使う。

## 確認した範囲

Darwin arm64、Go 1.26.4、JDK 26.0.1（対象release 17）、PlantUML 1.2026.6で両言語の実CLI・SVG／PNGを確認した。動的候補を直列展開しないこと、引数の呼び出し順、短絡・分岐・loop、Goのgo／defer／channel、Javaの非対応例外barrier、各上限・再帰、部分／entry利用不能、helper／renderer異常、YAML優先順位、Unicode／CRLF、PlantUMLへの文字列注入防止を確認した。既存classのJava golden、class／packageのcache／explain、全package依存mode、実Gitのpackage差分・既定class差分の互換性も確認した。

PR公開前の追加確認では、Goの壊れたheader／body／EOFで旧図保持と妥当な別関数の部分解析、Javaの全代替経路が非対応barrierとなるif/elseから後続呼び出しが漏れないこと、空の直接呼び出し本体は深さ0でも不要な省略にしないことを実CLIで確認した。CIにはJDK 17を明示導入し、4 OSすべてでビルド済みCLIから両言語の代表図を生成するsmokeを追加した。追加shell block自体はローカルmacOSで実行済みで、他OSの結果は実際のCIを確認するまで成功扱いにしない。

Java helperのprotocol出力はJVM既定charsetに依存せずUTF-8固定。非UTF-8が既定になり得るJDK 17／Windowsを想定し、実JVMのstdoutをwindows-1252にした際の日本語entry名・直接呼び出しIDの破損を再現・修正した。UTF-8以外のJVMでも、入力のソース位置・identityを別文字列へ置換しない。

開発当時の個別確認では`go test ./...`と`go vet ./...`が成功。他OS CI・マージ・リリース・sequenceの性能保証は、この個別確認の対象には含めていない。
