# 既知の制約

[README](../README.md)の各節に書かれている「未対応」「対象外」「制約」を、言語ごと・図ごとに1か所へまとめた一覧です。詳しい条件と根拠はREADMEの該当箇所を参照してください。互換性を約束する範囲は[互換性ポリシーとCLI仕様](compatibility.md)にあります。

## 言語と図の対応

| 図 | Java | Go | C# | TypeScript | Kotlin | Python | `jvm`（JavaとKotlinの混在） |
| --- | --- | --- | --- | --- | --- | --- | --- |
| class／package／component | 対応 | 対応 | 対応 | 対応 | 対応 | 対応 | 対応 |
| sequence | 対応（JDK 17以上） | 対応 | 対応 | 対応 | 対応 | 対応 | 未対応（終了コード2） |
| activity／state | 対応（JDK 17以上） | 対応 | 未対応（終了コード2） | 未対応（終了コード2） | 未対応（終了コード2） | 未対応（終了コード2） | 未対応（終了コード2） |

`deployment`はソースを解析せず、Compose／Kubernetesのmanifestだけを読みます。

## 全体に共通する制約

- 対象コードをimport・ビルド・実行しません。そのため、実行時の情報（リフレクション、DIコンテナの配線、動的に生成されるメンバー、実行時の値）は図に反映されません。
- class／package／componentは宣言だけを解析し、関数・メソッド本体からの依存関係は推論しません。
- 未解決参照や表示上の「依存0件」は、関係が無いことの証拠ではありません。
- `--exclude`の値はglobではなくリテラルなパス成分です。対象より下のsymlinkはたどりません。
- `.git`・`.idea`・`.vscode`・`node_modules`・`vendor`はどの深さでも既定で解析対象から除外します。ビルド出力の`build`・`out`・`target`も、`src`より下にある場合を除いて除外します。Pythonでは`__pycache__`・`.venv`・`venv`・`site-packages`の下のファイルを除外します。除外されたディレクトリ（Goの`internal/out`など）を解析するには、そのディレクトリを対象に指定します。
- ソースとして読むのは通常ファイルだけで、1ファイル16 MiBを超えるものは警告して除外します。`package.json`・`tsconfig.json`・`go.mod`は1 MiB以下のものだけを読みます。
- 作業ツリー・Gitコミットのどちらでも、ソースファイルはUTF-8で保存してください。CP932／Shift_JISなどからの自動変換は行いません。UTF-8ではないと診断された場合は、元の文字コードを指定して開き、UTF-8に変換してから再実行してください。コミットを比較する場合は、変換済みのソースを含むコミットを指定してください。
- `--explain`の出力は人が読むためのテキストで、機械向けの安定した出力スキーマはありません。
- 解析キャッシュを使うのはclass／package／componentだけです。sequence／activity／stateは毎回意味解析します。
- Gitの呼び出しでは、filesystem monitor・hook・外部diff・textconv・clean filterを実行せず、partial cloneの不足オブジェクトも取得しません。Git LFSなどのfilterを適用したファイルは、内容が同じでも変更として扱われる場合があります。

## 図ごとの制約

### class

- `--skinparam`で指定できるのは`linetype`・`shadowing`・`classAttributeIconSize`だけで、任意のPlantUML本文や`!include`は読み込みません。

### package

- 関数本体、外部依存のソース、Java classpath、Go build tagsは解析しません。循環はコンパイル可否や実行時の呼び出し順を表しません。
- Goの外部import pathは識別できますが、存在・型・build互換性は検証しません。
- package差分（`diff --diagram package`）は作業ツリー・staged・untrackedの変更を含めず、`--focus`／`--depth`／`--direction`とclass専用のフラグを受け付けません。ファイルrenameを推測して統合しません。

### sequence

- 静的な呼び出しと制御構造を描くもので、実行traceではありません。引数の値・分岐結果・ループ回数・スケジュールは推定しません。
- 動的dispatchは代替候補として示し、全候補の本体を展開しません。Goの`go`／`defer`は同期呼び出しとして展開しません。
- 1回の解析で読むソースは50,000ファイル・合計128 MiB・1ファイル16 MiBまで、図に投影するイベント・分岐は合計20,000個、制御構造の入れ子は64段、1メッセージに表示するdispatch候補は20個までです。
- Goは選択したローカルpackageと`unsafe`だけを解決し、標準ライブラリ（`unsafe`以外）・外部ソースは読みません。
- `--analysis-timeout`はJava helperを期限で終了しますが、Go・C#・TypeScript・Kotlin・Pythonは協調的に確認するだけで、1ファイルの解析中は中断しません。
- C#：型・オーバーロードを証明できない呼び出し、interface／virtual／delegate／event／LINQ／reflectionは展開しません。参照していないプロジェクトの型は外部として扱います。`Condition`付きや`$(...)`を含む`<ProjectReference>`は評価しません。
- TypeScript：overrideされ得るメソッド・interface・abstract・関数値・`obj[key]()`・`import()`・Promiseの`then`／`catch`・JSXコンポーネントは展開せず、候補または未展開で示します。`node_modules`は読みません。
- Kotlin：
  - open・abstract・interfaceのメンバーはoverride候補付きで示し、関数値・`by lazy`・委譲プロパティ・証明できないオーバーロード・`expect`／`actual`の重複は展開しません。型が分からない暗黙のレシーバー（外部の型への`apply`・`with`や外部関数に渡したラムダ）の中の呼び出しは、レシーバーのメンバーが優先され得るため候補として示します。選択外の上位型を持つclassの中の非修飾呼び出しも同様です。
  - 精度ゲート：ラムダ・callable reference・trailing lambda（SAM変換を含む）、spread・`vararg`、名前付き引数の後の位置引数、型パラメーターを含むシグネチャやレシーバーの型引数、nullableなレシーバー・引数（smart castは追跡しません）を含む呼び出しは、同名の別の宣言（overload・メンバー・拡張関数・コンストラクタ）が選択ソースにあるときに展開しません。同名のメンバーと拡張関数が競合する呼び出し（`private`・`protected`・`internal`で見えない可能性のあるメンバーを含む）、重複した型宣言、interface委譲、smart castできないnullableなレシーバー（関数呼び出しの結果など）は、ほかに宣言がなくても展開しません。`super`は`super<T>`で名前を挙げた上位型か、その上位型自身が宣言する本体だけを展開し、選択外のsuperclassを経由する場合やinterfaceのデフォルト実装に別のclass経由で届く場合は展開しません。
  - 非修飾呼び出しを外側の暗黙のレシーバーのメンバーへ束縛する前に、内側のレシーバーに選択外の拡張関数があり得ないかを確かめます。その名前を選択外から明示importしている場合、`kotlinx.coroutines`を`*` importしたファイルで内側の`CoroutineScope`（`launch`・`withContext`などのラムダ）がその名前の拡張関数（`cancel`・`ensureActive`・`isActive`など）を持つ場合、内側の外部レシーバーに選択外のpackageの`*` importが届く場合は、外側のメンバーを候補にして展開しません。
  - デフォルト引数の式は描きません。
  - JavaとKotlinの間の呼び出しはどちらの方向にも展開せず、ファイルファサード（`FooKt`）は扱いません。
- Python：
  - 精度ゲート：条件付き・重複した定義、`global`／`nonlocal`による再束縛、`*` import、`globals()`、`Any`・注釈なし・`Optional`／union・型変数、任意のデコレーター、実装のない`@overload`、属性への代入・`setattr`・`__dict__`の変更・`__getattribute__`、メタクラス・`__new__`・証明できないMRO、引数の形が合わない呼び出しと`*`／`**`で展開する引数は未解決として示し、`--explain`の根拠に`precision gate: <種類>: <詳細>`を表示します。
  - `getattr`・動的import・モンキーパッチは展開しません。
  - 選択外のコードについては静的な前提を置きます（[詳細リファレンス](usage.md#静的シーケンス図)を参照）。
- class／package専用のフラグ、layout、`--no-cache`、sequenceの差分には対応しません。

### activity

- 対象はJavaとGoだけです。
- Goの`defer`／`recover`・`go`・`select`・channel／iterator、Javaの`try`／`catch`／`finally`／resource・`synchronized`・`assert`・switch式などは解析の境界（terminal barrier）として示し、その先の正常な継続を描きません。
- 暗黙の例外／panic、初期化処理、スケジューリング、呼び出し先の内部は推定しません。関数リテラル／lambda／匿名classの本体を宣言位置で実行したものとして扱いません。
- ノード数が`--max-nodes`（既定500）を超えると終了コード2で、途中までの図は出力しません。
- `--no-cache`・focus・layout・class／package／sequence専用のフラグと、activityの差分には対応しません。

### state

- enumの列挙や変数名から状態機械を推定しません。実線はYAMLの宣言で、ソースの代入は直前状態が不明な破線の候補としてだけ示します。
- 複合状態・履歴状態・並行状態、時間制約、完全なライフサイクル検証は行いません。
- `--max-nodes`は関数ごとのCFGの上限（既定500）です。class／package／sequence専用のフラグ、layout、`--no-cache`、stateの差分には対応しません。

### component

- package名から責務・サービス・実行時の通信・配置を推定しません。`provides`／`requires`は表示用で、同名でも自動接続しません。
- `go_module`はGo専用です。Java module・Maven／Gradle・`go.work`・依存ライブラリ一覧は解析しません。
- focus／include／cycles／relations／layoutと、componentの差分には対応しません。

### deployment

- manifestに宣言された希望構成を描くもので、実際の配置・稼働replica・health・疎通・通信は観測しません。Docker／kubectl／Helm／build toolは実行せず、クラスタにも問い合わせません。
- 対応するのはCompose Specificationと、Kubernetesのcore `v1`（Pod／Service／List）・`apps/v1`（Deployment／StatefulSet／DaemonSet）・`batch/v1`（Job）の固定subsetです。完全なschema検証ではありません。
- Composeのbind mountのhost pathや任意のdriver設定は図へ取り込みません。
- Kubernetesで省略したnamespaceを`default`へ補完しません。
- `${...}`・template・未指定のbuild出力・未対応のimage参照は未解決のままです。`.env`／`env_file`／include／別manifest／Dockerfileは読みません。`extends`・profiles・`network_mode`などは診断として示します。
- Service selectorは同じnamespaceのlabelとの一致を候補として示すだけで、実endpointやDNS解決を証明しません。
- 環境変数・Secret／ConfigMapの値、labelsの値、YAMLの抜粋は保持・表示しません。YAML alias／merge key／custom tag／重複keyはmanifest・mappingで受け付けません。
- 位置引数によるproject走査、language／focus／include／exclude／cache／layout／差分のフラグには対応しません。

### watch

- 対象はclass図とpackage図だけです。sequence／activity／state／component／deployment、Git差分、ブラウザの自動更新、任意のコマンドの監視は対象外です。
- TypeScriptの`extends`先の別名の設定ファイルと、Pythonの`pyproject.toml`などのマーカーの追加・削除は監視しません。
- 最終出力ファイルそのものがシンボリックリンク・ディレクトリなどの場合は、`--output`で明示しても受け付けません（単発の実行では、明示した`.puml`の出力先ならリンク先へ書き込み、明示していない出力先はリンク先がリポジトリ内の`.puml`・`.svg`・`.png`の場合だけ書き込みます。SVG／PNGの画像はリンク先へ書かず、リンクそのものを置き換えます。[互換性ポリシー](compatibility.md#生成物の目印の行)を参照）。
- ソース・設定ファイル・moduleファイル（`go.mod`など）・C#のプロジェクトメタデータと衝突する出力先は、未作成のファイルやparentのsymlink aliasも検査して拒否します。
- 各ファイルの置換はatomicで、複数ファイルの途中失敗・キャンセルでは置換済みのファイルを戻しますが、同時に読むプロセスに対する複数ファイル一括のtransactionではありません。

### diff

- 差分を作れるのはclass図、package図（`--diagram package`）、クラス関係のレポート（`--report relationships`）だけです。
- TypeScriptの型はファイル単位で識別するため、別ファイルへ移動した型は削除と追加として表示します。

## 言語ごとの制約

### Java

- sealed型の`permits`一覧からの関係推論（型自身の`extends`／`implements`は反映）
- annotationの用途や意味
- generic型パラメーターと境界の完全な型解析
- プロジェクト外の未解決型
- ローカルクラス、匿名クラス、enum定数固有のclass body
- リフレクション、Lombokが生成するメンバー
- メソッド内部の呼び出し（class／package／component）
- Spring固有の高度な依存注入推論
- sequence／activity／stateにはフルJDK 17以上が必要。project classpath／sourcepathは使わず、外部依存の不足は診断

### Go

- `_test.go`と、Goのツールチェーンが無視する`testdata`の下のファイルと`_`・`.`で始まるディレクトリ・ファイルは、既定で解析対象から除外する
- 実行時解析とcall graph（class／package／component）
- CGo内部の解析
- build tagによるファイル選択
- プロジェクト外interfaceへの暗黙実装の推論
- 関数本体からの依存関係推論
- 型aliasの展開とalias経由のメソッド転送（aliasを使った参照は関係線にならない）
- 暗黙のinterface実装の判定は構文ベースで、Goコンパイラーによる検証ではない。ポインタレシーバーのメソッドはポインタ型だけが実装と判定される

### C#

- activity／stateは未対応（終了コード2）
- ビルド設定に依存する次の構文は適用せず、診断として残す。これらに依存する名前は未解決のままで、存在しない関係線を推測しない
  - `extern alias`（`unsupported-extern-alias`診断）
  - `#if`／`#elif`／`#else`（シンボルを評価せず、全分岐の宣言を残して`unevaluated-preprocessor-conditional`診断を付ける）。ただしbase listや式の途中など文法が受け付けない位置の`#if`は、条件が成り立つ場合の最初の分岐だけを読み、`first-branch-preprocessor-conditional`診断を付ける
- MSBuildの評価（インポートの解決、`Condition`や`$(...)`を含む設定）。インストール済みの.NET SDK、NuGetパッケージ、参照アセンブリは読まない
- `<Compile Include>`はリテラルパスだけを読み、ワイルドカードは扱わない。取り込みは所属プロジェクトの判定だけに使い、解析対象のファイル自体は増やさない
- 基底classから継承した入れ子型の名前解決
- 型名と同名のnamespaceの区別。同じファイルで入れ子ではない`namespace A { using X; }`と`namespace A.B { }`が並ぶと、`A.B`にも`X`を適用する
- partial型の各部分のusingは統合後の型全体に適用する
- 属性の意味、source generatorの出力、リフレクション、メソッド本体からの依存関係推論
- 型パラメーターの制約は表示しない
- ディレクトリを対象にすると、生成コードの`*.g.cs`・`*.g.i.cs`・`*.Designer.cs`・`*.AssemblyInfo.cs`・`*.AssemblyAttributes.cs`に加え、対象より下の`bin`・`obj`にある`.cs`ファイルを既定で除外する。`src/MyApp/obj/Generated.cs`のように`src`の下にあり、生成コード固有の接尾辞がないファイルも除外する。`bin`・`obj`内の`.cs`ファイルを解析するには、そのファイルを直接指定する

### TypeScript

- activity／stateは未対応（終了コード2）
- 構造的に互換なだけのclassから実装関係を推定しない（明示した`implements`のみ）
- 型推論、条件型・mapped型などの型演算の評価、関数・変数・class式・mixinの関係
- `declare module 'x'`／`declare global`による拡張（診断として記録）、名前のない`export default class`
- import先が解析対象外・存在しないファイル、CSSなどのasset import（package図では未解決importとして説明に残す）
- ファイルをまたぐnamespaceの合成とmodule宣言のmerge
- `node_modules`内の型、`package.json`の`imports`（`#name`）・`typesVersions`
- `.d.ts`と`.test.ts`／`.spec.ts`／`.test.tsx`／`.spec.tsx`は解析しない
- `Props["kind"]`などのインデックスアクセス型は評価しない

### Kotlin

- activity／stateは未対応（終了コード2）
- `*.kts`のビルドスクリプトは解析しない
- Kotlin Multiplatformのsource setの解決（プラットフォームごとにどの`actual`を使うかの判定）。class／package／componentの宣言解析では、`expect`宣言と各プラットフォームの`actual`宣言を1つの型に統合して表示する。sequenceでは`expect`／`actual`の重複した宣言への呼び出しを展開しない
- class／package／componentの宣言解析では、次を扱わない（sequenceの制約は[sequence](#sequence)を参照）
  - 型を省略したプロパティの型は、コンストラクター呼び出し、解析対象の関数・メソッドの明示的な戻り値の型、`by`の委譲先の`getValue`の明示的な戻り値の型からだけ推定する（[詳細リファレンス](usage.md#kotlin)）。戻り値の型が曖昧な場合や型パラメーターに依存する場合と、それ以外の型推論（ジェネリック型引数など）は行わない
  - 拡張関数・拡張プロパティのレシーバーへの関係
  - ローカルclass、`object`式、enum定数固有のclass body
  - annotationの用途、コンパイラープラグイン（kapt／KSP、Lombok相当）が生成するメンバー
  - 関数本体からの依存関係推論
  - トップレベルの関数・プロパティ・`typealias`は図に出さない。`typealias`を使った参照は未解決になる場合がある（sequenceではトップレベル関数を`seqshop.total`のようにentryに選べ、その呼び出しも展開する）

### JavaとKotlinの混在（`--language jvm`）

- sequence／activity／stateは未対応（終了コード2）
- Kotlinのファイルファサード（`FooKt`）、`@JvmName`、`@JvmStatic`、Javaから使うKotlinの`typealias`、`java.util.List`と`kotlin.collections.List`の同一視は扱わない。ファサードをJavaからimportした参照は未解決のまま
- `--language java`／`--language kotlin`では片方だけを解析し、もう一方の型は未解決参照になる

### Python

- activity／stateは未対応（終了コード2）
- `.pyi`スタブは解析しない
- 属性・引数・戻り値の関係線は型注釈から作るため、注釈の無い属性・引数・戻り値からは関係線が出ない。例外は、基底classからの継承・実装（注釈は不要）と、`self.x = Foo()`や注釈付きの引数を代入する`self.x = repo`から推定した属性
- 型エイリアスの展開（`X = list[Y]`への参照から`Y`への関係線は作らない）、関数内のローカルclass、デコレーター・メタクラス・フレームワークが生成するメンバー
- 型注釈の無い引数・戻り値・属性の型推論（`self.x = Foo()`などからの推定を除く）
- 実行時の`sys.path`・`PYTHONPATH`・インストール済みパッケージ
- watchでの`pyproject.toml`などのマーカー追加・削除の監視（ソースの変更時に新しいmodule名で再生成する）
