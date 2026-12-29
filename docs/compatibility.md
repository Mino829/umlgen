# 互換性ポリシーとCLI仕様

v1.0.0で安定させる範囲（互換性を約束する範囲）と、マイナー版で変わり得るものをまとめます。ここに書く内容は、現在の実装と[README](../README.md)・[詳細リファレンス](usage.md)に書かれている動作だけです。言語・図ごとの未対応と制約は[既知の制約](limitations.md)を参照してください。

コマンドとフラグ、終了コード、`.umlgen.yaml`のキー、生成物の目印の行、再利用workflowの入力の一覧は、`go test ./internal/cli`（`TestCompatibilityDoc*`）が実装と照合します。

## 安定させる範囲

次のものは、メジャー版を上げない限り、名前・意味を変えたり削除したりしません。

### コマンドとフラグ

コマンド、サブコマンド（`cache clean`、`watch class|package`、`diff --diagram class|package`、`diff --report relationships`、`help <command>`）と、次の表のフラグです。

`umlgen`の行は、コマンドより前に置くオプションです（`umlgen [global options] <command> ...`）。どのコマンドの前にも置けます。ほかの行は、コマンドの後に置けるフラグです。`version`・`licenses`・`help`は、コマンドの後の`--config`・`-q`・`-v`を終了コード2で拒否します。

図を生成するコマンドでは、フラグは対象パスの前後どちらにも指定できます。`diff`だけは、比較するrevisionまたは範囲を最初の引数に置きます（`umlgen diff <revision-or-range> [target] [flags]`）。`diff`は表の行ごとに使えるフラグが異なり、class図の差分は`--focus`を、package図の差分は`--focus`・`--depth`・`--direction`を受け付けません。各コマンドの詳しい説明は`umlgen <command> --help`または`umlgen help <command>`で確認できます。

| コマンド | フラグ |
| --- | --- |
| `umlgen`（コマンドの前） | `--config`、`-h`／`--help`、`-q`／`--quiet`、`-v`／`--verbose` |
| `class` | `--language`、`--include`、`--exclude`、`--focus`、`--depth`、`--direction`、`--relations`、`--show-relation-labels`、`--no-relations`、`--hide-fields`、`--hide-methods`、`--hide-private`、`--package-grouping`、`--layout-direction`、`--skinparam`、`--no-cache`、`--explain`、`-o`／`--output`、`-f`／`--format`、`--title`、`--renderer`、`--server-url`、`--render-timeout`、`--config`、`-h`／`--help`、`-q`／`--quiet`、`-v`／`--verbose` |
| `package` | `--language`、`--include`、`--exclude`、`--focus`、`--depth`、`--direction`、`--relations`、`--dependency-source`、`--external`、`--cycles`、`--layout-direction`、`--skinparam`、`--no-cache`、`--explain`、`-o`／`--output`、`-f`／`--format`、`--title`、`--renderer`、`--server-url`、`--render-timeout`、`--config`、`-h`／`--help`、`-q`／`--quiet`、`-v`／`--verbose` |
| `sequence` | `--entry`、`--language`、`--max-call-depth`、`--max-participants`、`--max-messages`、`--java-release`、`--analysis-timeout`、`--exclude`、`--explain`、`-o`／`--output`、`-f`／`--format`、`--title`、`--renderer`、`--server-url`、`--render-timeout`、`--config`、`-h`／`--help`、`-q`／`--quiet`、`-v`／`--verbose` |
| `activity` | `--function`、`--language`、`--max-nodes`、`--java-release`、`--analysis-timeout`、`--exclude`、`--explain`、`-o`／`--output`、`-f`／`--format`、`--title`、`--renderer`、`--server-url`、`--render-timeout`、`--config`、`-h`／`--help`、`-q`／`--quiet`、`-v`／`--verbose` |
| `state` | `--state-config`、`--type`、`--state-field`、`--language`、`--max-nodes`、`--java-release`、`--analysis-timeout`、`--exclude`、`--explain`、`-o`／`--output`、`-f`／`--format`、`--title`、`--renderer`、`--server-url`、`--render-timeout`、`--config`、`-h`／`--help`、`-q`／`--quiet`、`-v`／`--verbose` |
| `component` | `--boundary-config`、`--dependency-source`、`--external`、`--language`、`--exclude`、`--no-cache`、`--explain`、`-o`／`--output`、`-f`／`--format`、`--title`、`--renderer`、`--server-url`、`--render-timeout`、`--config`、`-h`／`--help`、`-q`／`--quiet`、`-v`／`--verbose` |
| `deployment` | `--manifest`、`--manifest-format`、`--boundary-config`、`--mapping-config`、`--explain`、`-o`／`--output`、`-f`／`--format`、`--title`、`--renderer`、`--server-url`、`--render-timeout`、`--config`、`-h`／`--help`、`-q`／`--quiet`、`-v`／`--verbose` |
| `watch` | `--interval`、`--debounce`、`--config`、`-h`／`--help`、`-q`／`--quiet`、`-v`／`--verbose`。ほかに、選んだ図（`class`（既定）または`package`）のフラグ |
| `diff <revision-or-range>`（class図、既定） | `--diagram`、`--language`、`--include`、`--exclude`、`--depth`、`--direction`、`--relations`、`--show-relation-labels`、`--no-relations`、`--hide-fields`、`--hide-methods`、`--hide-private`、`--package-grouping`、`--layout-direction`、`--skinparam`、`--no-cache`、`--explain`、`-o`／`--output`、`-f`／`--format`、`--title`、`--renderer`、`--server-url`、`--render-timeout`、`--config`、`-h`／`--help`、`-q`／`--quiet`、`-v`／`--verbose` |
| `diff <revision-or-range> --diagram package` | `--diagram`、`--language`、`--include`、`--exclude`、`--relations`、`--dependency-source`、`--external`、`--cycles`、`--layout-direction`、`--skinparam`、`--no-cache`、`--explain`、`-o`／`--output`、`-f`／`--format`、`--title`、`--renderer`、`--server-url`、`--render-timeout`、`--config`、`-h`／`--help`、`-q`／`--quiet`、`-v`／`--verbose` |
| `diff <revision-or-range> --report relationships` | `--report`、`--language`、`--include`、`--exclude`、`--relations`、`--no-cache`、`--explain`、`--config`、`-h`／`--help`、`-q`／`--quiet`、`-v`／`--verbose`。レポートは標準出力に書き、出力ファイル・画像のフラグは使えません |
| `cache` | `--config`、`-h`／`--help`、`-q`／`--quiet`、`-v`／`--verbose`。サブコマンドは`clean`だけです |
| `init` | `--config`、`-h`／`--help`、`-q`／`--quiet`、`-v`／`--verbose`。`--config`は作成するファイルのパスです |
| `version` | `-h`／`--help`。付けても使い方ではなくバージョンを表示します（使い方は`umlgen help version`）。ほかの引数は終了コード2です |
| `update` | `--check`、`--config`、`-h`／`--help`、`-q`／`--quiet`、`-v`／`--verbose`。設定ファイルは読みません。`--check`は更新の有無にかかわらず確認が成功すれば終了コード0です |
| `licenses` | `-h`／`--help`。ほかの引数は終了コード2です |
| `help` | —（`umlgen help [<command>]`）。フラグは受け付けず、`umlgen help --help`は未知のトピックとして終了コード2です |

値の選択肢（`--language`の`auto`／`java`／`go`／`csharp`／`typescript`／`kotlin`／`python`／`jvm`、`--format`の`plantuml`／`svg`／`png`、`--renderer`の`auto`／`local`／`jar`／`server`など）も安定させる範囲に含みます。

### 終了コード

| コード | 意味 |
| ---: | --- |
| 0 | 正常終了 |
| 1 | 一般エラー、対象エラー、または入力・定義ファイルの読み込みエラー |
| 2 | CLI引数または設定内容のエラー |
| 3 | 解析の失敗または不完全な解析（ソースファイルの解析失敗、関係レポートでの曖昧な型、構成を解決しきれないdeployment manifestなど）。部分的な図・レポートを出力する場合と、新しい出力を何も書かない場合がある。SVG／PNGレンダリングも失敗した場合は警告を表示して3を優先 |
| 4 | 出力エラー |
| 5 | SVG／PNGレンダリングエラー（`.puml`は保持） |

`watch`はCtrl+CまたはSIGTERMで終了コード0を返します。

### 出力ファイル名の規則

- `-o`／`--output`も`output.file`も指定しない場合の出力名は次のとおりです。

  | コマンド | 既定の出力 |
  | --- | --- |
  | `class`、`watch class` | `class-diagram.puml` |
  | `package`、`watch package` | `package-diagram.puml` |
  | `diff`（class） | `change-diagram.puml` |
  | `diff --diagram package` | `package-change-diagram.puml` |
  | `sequence` | `sequence-diagram.puml` |
  | `activity` | `activity-diagram.puml` |
  | `state` | `state-diagram.puml` |
  | `component` | `component-diagram.puml` |
  | `deployment` | `deployment-diagram.puml` |

- 出力パスの拡張子が`.svg`／`.png`ならPlantUMLは`.puml`に置き換えた名前、拡張子が無ければ`.puml`を付けた名前に書きます。`--format svg|png`の画像は、その`.puml`と同じ場所・同じ名前で拡張子だけを`.svg`／`.png`にしたファイルです（`-o diagram.svg --format svg`は`diagram.puml`と`diagram.svg`）。
- 空文字列、末尾が区切り文字のパス、既存ディレクトリは終了コード2です。
- 相対パスの基準：読み込んだ設定ファイルの`output.file`と、設定ファイルを読み込んだ場合の既定の出力名は、その設定ファイルのディレクトリを基準にします。`-o`／`--output`の相対パスと、設定ファイルが無い場合の既定の出力名は、作業ディレクトリを基準にします。

### 生成物の目印の行

umlgenが書く`.puml`は、`@startuml`の次の行に次のコメントを持ちます。

```text
' generated by umlgen; remove this line to keep umlgen from replacing this file
```

出力先を明示していない場合（コマンド既定の出力名と、自動で読み込まれた`.umlgen.yaml`の`output.file`。`--config`を指定しても`output.file`を省略した場合の既定の出力名を含みます）は、この2行で始まる`.puml`と、その隣のSVG／PNGだけを置き換えます。それ以外の既存ファイルは置き換えず、何も書き込まずに終了コード4で終了します。`watch`は終了せず、その回の生成を失敗として報告し、既存のファイルを残したまま監視を続けます。

`-o`／`--output`、または`--config`で指定した設定ファイルの`output.file`で明示した出力先は、この行の有無を確認しません。この行を削除して図を守れるのは、出力先を明示していない場合だけです。明示した出力先でも、出力先そのものの検査は省きません。

- 空文字列、末尾が区切り文字のパス、既存ディレクトリは終了コード2です。
- 単発の実行で、`-o`／`--output`、または`--config`で指定した設定ファイルの`output.file`で明示した`.puml`の出力先がシンボリックリンクなら、リンク先がどこであってもリンク先へ書き込みます。
- `--format svg|png`の画像は、画像のパスにあるファイルそのものを置き換えます。そのパスがシンボリックリンクなら、リンクが画像のファイルに置き換わり、リンク先は更新されません。
- 出力先を明示していない場合（上記の既定の出力名と自動で読み込まれた`.umlgen.yaml`の`output.file`）は、リンクをたどった`.puml`とSVG／PNGの書き込み先が、Gitリポジトリ（Git管理外では設定ファイルまたは作業ディレクトリ）の中の`.git`ディレクトリ以外にある`.puml`・`.svg`・`.png`のファイルである場合だけ書き込みます。それ以外は解析前に終了コード2で拒否し、何も書き込みません。
- `watch`は、最終出力ファイルそのものがシンボリックリンク・ディレクトリなどの場合と、ソース・設定ファイル・moduleファイル（`go.mod`など）・C#のプロジェクトメタデータと衝突する出力先を、`--output`で明示しても拒否します。

### 設定ファイルのキー

`.umlgen.yaml`のキーです。優先順位はコマンドライン、設定ファイル、既定値の順です。`diagrams`の下の未知のキーは設定エラー（終了コード2）です。

`sequence`・`activity`・`state`・`component`・`deployment`の必須入力は、フラグの代わりに設定ファイルでも指定できます。フラグとキーの対応は各コマンドの`--help`に表示します。

| キー | 値 |
| --- | --- |
| `language` | `auto`、`java`、`go`、`csharp`、`typescript`、`kotlin`、`python`、`jvm` |
| `source` | ソースパスのリスト（設定ファイル基準） |
| `exclude` | 除外するパス・packageのリスト |
| `output.file` | 図を書くコマンドの出力ファイル（設定ファイル基準。省略するとコマンドごとの既定名）。標準出力に書く`diff --report relationships`では使わない |
| `output.format` | `plantuml`、`svg`、`png` |
| `visibility.public` | 真偽値 |
| `visibility.protected` | 真偽値 |
| `visibility.private` | 真偽値 |
| `visibility.package_private` | 真偽値 |
| `members.fields` | 真偽値 |
| `members.methods` | 真偽値 |
| `relations.inheritance` | 真偽値 |
| `relations.implementation` | 真偽値 |
| `relations.field_dependency` | 真偽値 |
| `relations.parameter_dependency` | 真偽値 |
| `relations.return_dependency` | 真偽値 |
| `relations.supertype_argument_dependency` | 真偽値 |
| `layout.package_grouping` | `flat`、`hierarchical`、`none` |
| `layout.direction` | `top-to-bottom`、`left-to-right` |
| `layout.skinparams` | `linetype`、`shadowing`、`classAttributeIconSize`（package図は`linetype`と`shadowing`だけ） |
| `renderer.type` | `auto`、`local`、`jar`、`server` |
| `renderer.server_url` | PlantUML ServerのURL（`http`／`https`） |
| `renderer.timeout` | 描画の期限（`0s`は無期限） |
| `diagrams.package.dependency_source` | `declared-types`、`imports`、`both` |
| `diagrams.package.external` | `hide`、`show` |
| `diagrams.package.cycles` | `off`、`mark`、`only` |
| `diagrams.sequence.entry` | entryのselector（一意な単純名・完全名・signature・`context::signature`、または`.`／`/`／Goのレシーバー`(*T)`でそろえた完全名の末尾。Goはポインターレシーバーかを区別しない。曖昧なら終了コード2） |
| `diagrams.sequence.max_call_depth` | 展開深さの上限 |
| `diagrams.sequence.max_participants` | 参加者数の上限 |
| `diagrams.sequence.max_messages` | メッセージ数の上限 |
| `diagrams.sequence.java_release` | Javaのrelease（17以上） |
| `diagrams.sequence.analysis_timeout` | 解析の期限 |
| `diagrams.activity.function` | 関数のselector（`diagrams.sequence.entry`と同じ規則） |
| `diagrams.activity.max_nodes` | CFGノード数の上限 |
| `diagrams.activity.java_release` | Javaのrelease（17以上） |
| `diagrams.activity.analysis_timeout` | 解析の期限 |
| `diagrams.state.state_config` | 状態定義YAMLのパス |
| `diagrams.state.type` | 型のselector |
| `diagrams.state.field` | 状態フィールド |
| `diagrams.state.max_nodes` | 関数ごとのCFGノード数の上限 |
| `diagrams.state.java_release` | Javaのrelease（17以上） |
| `diagrams.state.analysis_timeout` | 解析の期限 |
| `diagrams.component.boundary_config` | 境界定義YAMLのパス |
| `diagrams.component.dependency_source` | `declared-types`、`imports`、`both` |
| `diagrams.component.external` | `hide`、`show` |
| `diagrams.deployment.manifest` | manifestのパス |
| `diagrams.deployment.manifest_format` | `auto`、`compose`、`kubernetes` |
| `diagrams.deployment.boundary_config` | 境界定義YAMLのパス |
| `diagrams.deployment.mapping_config` | 対応定義YAMLのパス |

自動で読み込まれた`.umlgen.yaml`の制限（パスはリポジトリ内に限る、`renderer.type: server`は明示しない限り使わない）は[詳細リファレンス](usage.md#自動で読み込まれた設定ファイルの扱い)のとおりです。

### 再利用workflowの入力

[`umlgen-pr-diff.yml`](../.github/workflows/umlgen-pr-diff.yml)の入力名です。既定値と意味は[GitHub Actions 連携](github-actions.md#入力)を参照してください。`umlgen-version`の既定値は参照するworkflowのref（タグなど）ごとに決まり、版によって変わることがあります。安定させる範囲は入力名とその意味で、既定のCLIの版は含みません。

| 入力 |
| --- |
| `source` |
| `language` |
| `depth` |
| `direction` |
| `umlgen-version` |
| `umlgen-sha256` |
| `body-filters` |
| `relationship-report` |
| `artifact-name` |
| `retention-days` |
| `base-sha` |
| `head-sha` |

## マイナー版で変わり得るもの

次のものはマイナー版で変わることがあります。

- **図の内容**：解析精度の改善によって、関係線、多重度、呼び出し先の判定、未解決参照・診断の件数が変わることがあります。
- **`--explain`の文言**：人が読むためのテキストです。公開JSON APIや機械向けの安定した出力スキーマはありません。
- **診断メッセージ**：警告・エラーの文言と、標準出力・標準エラー出力の表示内容。判定には終了コードを使ってください。
- **`.puml`の本文**：目印の行を除くPlantUMLの書き方（エスケープの表記、配置、色など）。
- **解析キャッシュ**：保存形式と場所。版が変わると以前のエントリーは自動的に使われなくなります。

## 破壊的変更の方針

- 安定させる範囲の破壊的変更（コマンド・フラグ・設定キー・入力の削除や意味の変更、終了コードの意味の変更、出力ファイル名の規則や目印の行の変更）は、メジャー版でだけ行います。
- 廃止する機能は、少なくとも1つのマイナー版で警告を表示してから外します。

## サポートする版と動作環境

セキュリティ修正の対象は、[SECURITY.md](../SECURITY.md)のとおり最新のマイナー版だけです。

| 版 | サポート |
| --- | --- |
| 1.0.x | 対象 |
| 1.0.0未満 | 対象外 |

| 用途 | 要件 |
| --- | --- |
| 配布バイナリー | Linux amd64（glibc 2.35以上）、macOS arm64／amd64、Windows amd64 |
| ソースビルド | Go 1.25以上、CGO有効、Cコンパイラー。配布バイナリーの利用にGoは不要 |
| Java sequence／activity／state | フルJDK 17以上をPATHに設定（`java -version`と`javac -version`を確認）。Javaのclass／package／componentはJDK不要 |
| SVG／PNG（ローカル描画） | ローカルの`plantuml`コマンド、または`PLANTUML_JAR`（絶対パス）の`plantuml.jar`。PlantUMLのJava要件は解析用JDKとは別。多くの図のレイアウトにGraphvizを使用 |
| SVG／PNG（server方式） | ローカルのPlantUMLは不要。明示選択した場合だけ、`--server-url`／`renderer.server_url`のPlantUML Serverへ送信 |
| Git差分 | GitをPATHに設定 |
| `.puml`の生成 | レンダラーは不要。上記のコマンドごとの要件（Java sequence／activity／stateのJDK、Git差分のGit）は`.puml`だけを生成する場合も必要 |
