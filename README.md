[English](README.en.md) | 日本語

# umlgen

**Java／Go／C#／TypeScript／Kotlin／Pythonのソースコードから各種UML図、Compose／Kubernetesの宣言から配置図を生成するCLIツール**

umlgenは、Java・Go・C#・TypeScript・Kotlin・Pythonのソースコードや対応する配置manifestを解析して、編集可能なPlantUMLを生成します。クラス図・パッケージ依存図・コンポーネント図は全6言語と`--language jvm`（JavaとKotlinの混在）に対応します。シーケンス図は全6言語（Java・Go・C#・TypeScript・Kotlin・Python）、アクティビティ図・状態遷移図はJava・Goに対応します。解析はローカルで行い、対象コードをimport・ビルド・実行しません。明示的にserverレンダラーを選んだ場合のみ、生成済みPlantUMLを外部送信します。配置図は環境変数・Secret／ConfigMapの値を取り込みません。

最新安定版は[v1.0.0](https://github.com/Mino829/umlgen/releases/tag/v1.0.0)です。最初の安定版で、コマンド・フラグ・設定キー・終了コードなどの互換性を1.xの間保ちます（[互換性ポリシー](docs/compatibility.md)）。全6言語のクラス図・シーケンス図などに対応し、Goのsequence／activity／stateは標準ライブラリを使う実際のコードでも完了するようになりました。出力先を明示していない場合（`--output`も、`--config`で指定した設定ファイルの`output.file`も使わない場合）は、umlgenが生成した図だけを置換します。v0.10.0以前で生成した図は、一度`--output`を付けて再生成してください。

このREADMEは概要と索引です。各機能の詳しい使い方と言語ごとの解析範囲は[詳細リファレンス](docs/usage.md)にあります。

## できること

- **既存コードの理解**: クラス図・パッケージ依存図で構造をつかみ、`--focus`で特定の型の周辺だけを表示し、`--explain`で関係線の根拠（宣言の位置とソース抜粋）を読む
- **処理の流れを読む**: 入口からの静的な呼び出し（シーケンス図）、1つの関数の分岐（アクティビティ図）、明示した状態機械（状態遷移図）
- **設計レビュー**: 宣言した境界へのpackage依存の集約（コンポーネント図）と、Compose／Kubernetesの宣言構成（配置図）
- **変更のレビュー**: Gitの2点間の差分図、関係の変化のレポート、Pull Requestごとに図を作るGitHub Actions workflow
- **図を最新に保つ**: 保存に追従して再生成する`watch`と、2回目以降を速くする解析キャッシュ

## 🎬 紹介動画

[![umlgenでコードの構造を可視化するデモ](docs/media/umlgen-preview.gif)](docs/media/umlgen-demo.mp4)

[音声付きデモを見る（MP4・約42秒）](docs/media/umlgen-demo.mp4) · [静止画で見る](docs/media/umlgen-poster.png)

クラス図の生成、`--focus`による絞り込み、`--explain`による依存の根拠の確認を紹介します。対象は **v0.6.0**。実行確認したGoサンプルの結果を使い、ターミナルと図を読みやすく再構成しています。ナレーションはAI生成音声です。[素材・検証範囲](docs/media/README.md)

## 🚀 30秒で試す

```bash
# 1. インストール（macOS。WindowsはScoop、その他は下の「インストール」）
brew tap mino829/umlgen https://github.com/Mino829/umlgen.git
brew install mino829/umlgen/umlgen

# 2. プロジェクトのディレクトリでクラス図を生成（言語はgo.mod・pom.xml・*.csproj・tsconfig.json・pyproject.tomlなどから自動判定）
umlgen class . -o class-diagram.puml

# 3. 気になる型の周辺だけを、関係線の根拠付きで（UserServiceは自分のプロジェクトの型名に置き換える）
umlgen class . --focus UserService --depth 2 --explain
```

生成した`.puml`は、PlantUML対応のエディターやビューアーで表示・編集できます。SVG／PNGを直接作るには、ローカルにPlantUMLを入れて`--format svg`を付けます（[SVG／PNG出力](docs/usage.md#svgpng出力)）。

## 対応表

| 図 | コマンド | Java | Go | C# | TypeScript | Kotlin | Python | `jvm` | 追加の入力 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| クラス図 | `class` | Tree-sitterの構文解析、JDK不要 | 標準`go/ast` | Tree-sitter、.NET SDK不要 | Tree-sitter（TypeScript／TSX）、Node.js不要 | Tree-sitter、コンパイラー不要 | Tree-sitter。メンバーの関係線は型注釈から、ほかに継承・実装と推定した属性 | JavaとKotlinをまとめて | — |
| パッケージ依存図 | `package` | Tree-sitter、JDK不要 | 標準`go/ast` | Tree-sitter（namespace） | Tree-sitter（ディレクトリがpackage） | Tree-sitter | Tree-sitter（moduleごとに1ノード） | JavaとKotlinをまとめて | — |
| 静的シーケンス図 | `sequence` | javacの意味解析、**JDK 17以上** | 選択したローカルソースの`go/types` | Tree-sitter、.NET SDK不要 | Tree-sitter、`tsc`・Node.js不要 | Tree-sitter、`kotlinc`・Gradle不要 | Tree-sitter、インタープリター・mypy・pyright不要 | — | `--entry` |
| 単一関数アクティビティ図 | `activity` | javac、**JDK 17以上** | `go/types` | — | — | — | — | — | `--function` |
| 明示状態遷移図 | `state` | javac、**JDK 17以上** | `go/types` | — | — | — | — | — | `version: 1`の状態定義YAML |
| 明示コンポーネント図 | `component` | Tree-sitter、JDK不要 | 標準`go/ast` | Tree-sitter | Tree-sitter | Tree-sitter | Tree-sitter | JavaとKotlinをまとめて | `version: 1`の境界定義YAML |
| 宣言された配置図 | `deployment` | — | — | — | — | — | — | — | ComposeまたはKubernetesのmanifest（ソースは走査しない） |

「—」の組み合わせは未対応で、指定すると引数エラー（終了コード2）です。言語ごと・図ごとの未対応と制約は[既知の制約](docs/limitations.md)にまとめています。

### 動作環境

- **`.puml`の生成**にレンダラーは不要です。ただし、下のコマンドごとの要件（Javaの`sequence`／`activity`／`state`のJDK、Git差分のGit）は`.puml`だけを生成する場合も必要です。
- **Javaの`sequence`／`activity`／`state`**には、フルJDK 17以上がPATHに必要です（`java -version`と`javac -version`で確認）。JDKは組み込みの解析helperを動かすだけで、annotation processor・プロジェクトのclasspath・ビルドは使いません。
- **SVG／PNG**をローカルで描画するには、ローカルのPlantUML（`plantuml`コマンドまたは`PLANTUML_JAR`）が必要で、多くの図のレイアウトにGraphvizを使います。PlantUMLのJava要件は意味解析用のJDKとは別です。明示的に選んだserver方式ではローカルのPlantUMLは不要です。
- **Git差分**には`git`がPATHに必要です。
- 配布バイナリー: Linux amd64（glibc 2.35以上）、macOS arm64／amd64、Windows amd64。

詳細は[サポートする版と動作環境](docs/compatibility.md#サポートする版と動作環境)と[動作環境の表](docs/usage.md#v100の動作環境)を参照してください。

## インストール

**macOS（Homebrew推奨、Apple Silicon／Intel）:**

```bash
brew tap mino829/umlgen https://github.com/Mino829/umlgen.git
brew install mino829/umlgen/umlgen
umlgen version
```

**Windows（Scoop推奨、amd64）:** [Scoop](https://scoop.sh/)とGitを導入済みの通常のPowerShellで実行します。

```powershell
scoop bucket add umlgen https://github.com/Mino829/umlgen.git
scoop install umlgen/umlgen
umlgen version
```

Homebrew／Scoopは公開安定版のバイナリーを固定SHA-256で導入し、Go・JDK・PlantUMLは一緒にインストールしません。更新・アンインストール、パッケージマネージャーを使わないインストーラー、`go install`、[Releases](https://github.com/Mino829/umlgen/releases)からの手動導入は[インストール](docs/usage.md#インストール)を参照してください。OSごとの手順は[Macセットアップガイド](docs/macos-setup.md)・[Windowsセットアップガイド](docs/windows-setup.md)にあります。

**本体の更新**（`update`対応版から）: `umlgen update --check` で最新安定版を確認し、`umlgen update` で更新します。Homebrew／Scoop版は各マネージャー経由、単体配布版は検証後に実行ファイルだけを置き換えます。`go install` 版は[同じコマンドで再インストール](docs/usage.md#goからインストール)してください。

## 主なコマンド

```bash
# クラス図: 絞り込み・表示の調整・関係線の根拠
umlgen class ./src --focus UserService --depth 2 --direction out
umlgen class ./src --include com.example.user --exclude generated --hide-private --hide-methods
umlgen class ./src --relations inheritance,implementation,field --show-relation-labels --explain
umlgen class ./src --package-grouping hierarchical --layout-direction left-to-right --format svg

# パッケージ依存図と循環
umlgen package . --language go --dependency-source both --external show --explain
umlgen package ./src --cycles only --format svg --renderer local

# 静的シーケンス図・単一関数アクティビティ図・明示状態遷移図
umlgen sequence testdata/sequence/go --language go --entry PlaceOrder --explain
umlgen activity testdata/activity/go --language go --function ProcessOrder -o go-activity.puml
umlgen state testdata/state/go --language go \
  --state-config testdata/state/go/machine.yaml --explain -o go-state.puml

# 明示コンポーネント図と宣言された配置図
umlgen component testdata/package/go --language go \
  --boundary-config testdata/component/go/architecture.yaml -o go-component.puml
umlgen deployment --manifest testdata/deployment/compose.yaml \
  --boundary-config testdata/deployment/architecture.yaml \
  --mapping-config testdata/deployment/compose-mapping.yaml --explain

# Git差分（class図・package図・関係の変化のレポート）
umlgen diff main...HEAD --depth 2 --show-relation-labels
umlgen diff main...HEAD --diagram package --dependency-source both
umlgen diff main...HEAD --report relationships --explain

# 保存に追従して再生成、設定のひな型、キャッシュの削除、同梱ライセンス
umlgen watch ./src --language go -o diagrams/classes.puml
umlgen init
umlgen cache clean
umlgen licenses
```

`testdata/`のパスはこのリポジトリーのサンプルです。全フラグは`umlgen <コマンド> --help`で確認できます。

## ドキュメント

| 知りたいこと | 文書 |
| --- | --- |
| 各コマンドの詳しい使い方・出力と設定の規則・言語ごとの解析範囲 | [詳細リファレンス](docs/usage.md) |
| 導入から最初の図まで | [Macセットアップガイド](docs/macos-setup.md)・[Windowsセットアップガイド](docs/windows-setup.md) |
| 大きなプロジェクトの絞り込み・レイアウト | [大きなプロジェクトを読みやすくする](docs/usage.md#大きなプロジェクトを読みやすくする)・[パッケージ表示とレイアウト](docs/usage.md#パッケージ表示とレイアウト) |
| パッケージ依存図・循環 | [パッケージ依存図](docs/usage.md#パッケージ依存図)・[利用例](examples/package-diagrams/README.md) |
| シーケンス図・アクティビティ図・状態遷移図 | [静的シーケンス図](docs/usage.md#静的シーケンス図)・[単一関数アクティビティ図](docs/usage.md#単一関数アクティビティ図)・[明示状態遷移図](docs/usage.md#明示状態遷移図)・[シーケンス図の利用例](examples/sequence/README.md) |
| コンポーネント図・配置図 | [明示コンポーネント図](docs/usage.md#明示コンポーネント図)・[宣言された配置図](docs/usage.md#宣言された配置図) |
| 関係線の根拠（`--explain`）・関係の種類と多重度 | [関係線の根拠を確認する](docs/usage.md#関係線の根拠を確認する)・[関係の種類と多重度](docs/usage.md#関係の種類と多重度) |
| Git差分・Pull Requestでの利用 | [Git差分からクラス図を生成](docs/usage.md#git差分からクラス図を生成)・[PR差分図の使い方](docs/pr-diff.md)・[GitHub Actions連携](docs/github-actions.md)・[PR差分のデモ](examples/order-service/README.md) |
| watch・キャッシュ | [保存に追従するwatch](docs/usage.md#保存に追従するwatch)・[解析キャッシュ](docs/usage.md#解析キャッシュ) |
| 設定ファイル・SVG／PNG出力 | [設定ファイル](docs/usage.md#設定ファイル)・[SVG／PNG出力](docs/usage.md#svgpng出力) |
| 言語ごとの解析範囲 | [現在の解析範囲](docs/usage.md#現在の解析範囲)（[Java](docs/usage.md#java)・[Go](docs/usage.md#go)・[C#](docs/usage.md#c)・[TypeScript](docs/usage.md#typescript)・[Kotlin](docs/usage.md#kotlin)・[JavaとKotlinの混在](docs/usage.md#javaとkotlinの混在--language-jvm)・[Python](docs/usage.md#python)） |
| 安定させる範囲と既知の制約 | [互換性ポリシーとCLI仕様](docs/compatibility.md)・[既知の制約](docs/limitations.md) |
| うまく動かないとき | [トラブルシューティング](docs/usage.md#-トラブルシューティング) |
| 性能・解析精度 | [パフォーマンス](docs/performance.md)・[実プロジェクトでの解析精度](docs/accuracy.md) |
| 設計と開発の方針 | [アーキテクチャ](docs/architecture.md)・[開発方針](docs/development-direction.md)・[今後の運用方針と候補](docs/next-steps.md)・[リリースと開発の履歴](docs/history.md)・[umlgen自身のパッケージ依存図](docs/diagrams/README.md)・[開発への参加](CONTRIBUTING.md) |

## 終了コード

| コード | 意味 |
| ---: | --- |
| 0 | 正常終了 |
| 1 | 一般エラー、対象エラー、または入力・定義ファイルの読み込みエラー |
| 2 | CLI引数または設定内容のエラー |
| 3 | 解析の失敗または不完全な解析（ソースファイルの解析失敗、関係レポートでの曖昧な型、構成を解決しきれないdeployment manifestなど）。部分的な図・レポートを出力する場合と、新しい出力を何も書かない場合がある。SVG／PNGレンダリングも失敗した場合は警告を表示して3を優先 |
| 4 | 出力エラー |
| 5 | SVG／PNGレンダリングエラー（`.puml`は保持） |

## 互換性と既知の制約

[互換性ポリシーとCLI仕様](docs/compatibility.md)に、v1.0.0で安定させる範囲をまとめています。

- **安定させる範囲**: コマンドとサブコマンド、フラグ、`.umlgen.yaml`のキー、終了コード0〜5、既定の出力ファイル名と`.puml`／画像の名前の規則、生成物の目印の行、再利用workflowの入力
- **マイナー版で変わり得るもの**: 解析の改善による図の内容（関係線・多重度・解決できる呼び出し先）、`--explain`の文言、診断メッセージ、目印の行以外のPlantUMLの表記
- **互換性を壊す変更**は安定させる範囲に対してメジャー版でだけ行い、機能の削除は警告を出すマイナー版を少なくとも1つ挟みます
- **サポートする版**は[SECURITY.md](SECURITY.md)のとおり、最新のマイナー版（現在は1.0.x）だけがセキュリティ修正の対象です

言語ごと・図ごとの未対応と制約は[既知の制約](docs/limitations.md)にまとめています。

## 現在の解析範囲

`--language`ごとに生成できる図です（✓は対応、—は未対応）。リリース前のE2Eスモーク（`scripts/e2e-smoke.py`）はこの表を読み、ビルドしたバイナリで全組み合わせを実行します。表と実装がずれるとスモークが失敗します。言語ごとの解析方法と詳細は[使い方ガイドの「現在の解析範囲」](docs/usage.md#現在の解析範囲)を参照してください。

| 図 | `java` | `go` | `csharp` | `typescript` | `kotlin` | `python` | `jvm` |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `class` | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| `package` | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| `component` | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| `sequence` | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ | — |
| `activity` | ✓ | ✓ | — | — | — | — | — |
| `state` | ✓ | ✓ | — | — | — | — | — |
| `diff`（class） | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| `diff --diagram package` | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |

`deployment`はソースを解析せず、言語に依存しません（Compose／Kubernetesのmanifest）。未対応（—）の組み合わせは図を書き出さずに終了コード2で止まり、`<図> diagrams do not support <言語> sources; supported languages: <対応言語>`を表示します。`<言語>`は`C#`・`TypeScript`・`Kotlin`・`Python`・`Java and Kotlin`などの表示名、`<対応言語>`はその図に対応する言語を表の列順に並べたもの（`java and go`など）です。

C#では、ディレクトリを対象にすると`bin`・`obj`内の`.cs`ファイルを`src`配下でも除外します。解析したい`.cs`ファイルは直接指定できます。詳しくは[C#の解析範囲](docs/usage.md#c)を参照してください。

## フィードバック・不具合の報告

umlgenは全6言語のクラス図・シーケンス図などに対応した状態で、利用者のフィードバックをもとに改善を続けています。感想やレビューは短いものでも歓迎します。

- **不具合**：[Bug report](https://github.com/Mino829/umlgen/issues/new?template=bug_report.yml)（異常終了・エラー・ドキュメントと異なる動作）
- **図の誤り**：[Diagram accuracy](https://github.com/Mino829/umlgen/issues/new?template=diagram_accuracy.yml)（型・関係・呼び出し・多重度の誤りや不足）。小さなソースと`--explain`の出力があると、修正しやすくなります。
- **機能要望**：[Feature request](https://github.com/Mino829/umlgen/issues/new?template=feature_request.yml)
- **使ってみた感想・レビュー**：[Feedback](https://github.com/Mino829/umlgen/issues/new?template=feedback.yml)
- **質問・アイデア・図の共有**：[Discussions](https://github.com/Mino829/umlgen/discussions)
- **脆弱性**：公開のIssueではなく、[security advisory](https://github.com/Mino829/umlgen/security/advisories/new)で非公開に報告してください（[SECURITY.md](SECURITY.md)）。

秘密情報や公開できないソースコードは貼らないでください。

## ライセンス

umlgenは[MIT License](LICENSE)で公開しています。個人・法人を問わず、利用、改変、再配布、商用利用が可能です。再配布する場合は、MIT Licenseの著作権表示と許諾表示を含めてください。

配布バイナリーには、Goのランタイム／標準ライブラリー（BSD-3-Clause）、Tree-sitterのランタイムと各言語の文法（MIT。ランタイムにはICU由来でUnicodeのライセンスに従う`src/unicode`を含む）、go-pointer（MIT）、yaml.v3（MIT／Apache-2.0、NOTICE付き）が静的リンクされています。配布アーカイブは実行ファイル1つだけなので、これらのライセンス文と著作権表示はバイナリーに埋め込んであり、`umlgen licenses`で表示できます。

umlgen自身のMIT Licenseを先頭に、Go、続いてリンクされた各モジュール（モジュールパス順）のライセンス／NOTICEファイルを毎回同じ順序で標準出力へ書き出します。引数は受け付けません。umlgenを再配布・再パッケージする場合は、この出力（リポジトリーでは[`internal/licenses/LICENSES.txt`](internal/licenses/LICENSES.txt)）を配布物に添付できます。PlantUML・Graphviz・JDKはumlgenに含まれず、それぞれのライセンスに従います。
