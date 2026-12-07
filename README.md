[English](README.en.md) | 日本語

# umlgen

**Java／Go／C#／TypeScript／Kotlin／Pythonのソースコードから各種UML図、Compose／Kubernetesの宣言から配置図を生成するCLIツール**

umlgenは、Java・Go・C#・TypeScript・Kotlin・Pythonのソースコードや対応する配置manifestを解析して、編集可能なPlantUMLを生成します。クラス図・パッケージ依存図・コンポーネント図は全6言語と`--language jvm`（JavaとKotlinの混在）に対応します。シーケンス図は全6言語（Java・Go・C#・TypeScript・Kotlin・Python）、アクティビティ図・状態遷移図はJava・Goに対応します。解析はローカルで行い、対象コードをimport・ビルド・実行しません。明示的にserverレンダラーを選んだ場合のみ、生成済みPlantUMLを外部送信します。配置図は環境変数・Secret／ConfigMapの値を取り込みません。

最新安定版は[v0.11.0](https://github.com/Mino829/umlgen/releases/tag/v0.11.0)です。KotlinとPythonの静的シーケンス図を追加して全6言語でsequenceに対応し、C#のシーケンス図は`ProjectReference`をたどって別プロジェクトの型を解決します。信頼できないリポジトリを解析するときの保護も強化しました。`--output`を付けない出力は、umlgenが生成した図だけを置換します。v0.10.0以前で生成した図は、一度`--output`を付けて再生成してください。v0.7.2以前を使っている場合は更新し、未レビューのソースから作った`.puml`は更新後に再生成してください。

```bash
# Javaプロジェクトのクラス図を生成
umlgen class ./src/main/java

# Goプロジェクトのクラス図を生成
umlgen class . --language go

# C#プロジェクトのクラス図を生成（.NET SDK不要）
umlgen class ./src --language csharp

# TypeScriptプロジェクト（.ts／.tsx）のクラス図を生成
umlgen class . --language typescript

# Kotlinプロジェクトのクラス図を生成
umlgen class ./src/main/kotlin --language kotlin

# Pythonプロジェクトのクラス図を生成
umlgen class . --language python
```

## 🎬 紹介動画

[![umlgenでコードの構造を可視化するデモ](docs/media/umlgen-preview.gif)](docs/media/umlgen-demo.mp4)

[音声付きデモを見る（MP4・約42秒）](docs/media/umlgen-demo.mp4) · [静止画で見る](docs/media/umlgen-poster.png)

コードを理解するための、ひとつの道具。クラス図の生成、`--focus`による絞り込み、`--explain`による依存の根拠の確認を紹介します。

対象は **v0.6.0**。実行確認したGoサンプルの結果を使い、ターミナルと図を読みやすく再構成しています。ナレーションはAI生成音声です。[素材・検証範囲](docs/media/README.md)

## 🎯 こんな方におすすめ

- **既存コードの理解**: 大規模プロジェクトの構造を視覚的に把握したい
- **設計レビュー**: チームでアーキテクチャを共有・議論したい
- **ドキュメント自動生成**: コードの変更に合わせて図も最新に保ちたい
- **PRレビュー**: 変更が全体に与える影響を素早く確認したい

## 🚀 クイックスタート

### 1. インストール

**macOS（Homebrew推奨、Apple Silicon／Intel）:**
```bash
brew tap mino829/umlgen https://github.com/Mino829/umlgen.git
brew install mino829/umlgen/umlgen
umlgen version
```

**Windows（Scoop推奨、amd64）:**
```powershell
scoop bucket add umlgen https://github.com/Mino829/umlgen.git
scoop install umlgen/umlgen
umlgen version
```

Homebrew／Scoopは事前に導入してください（Scoopのbucket追加にはGitも必要）。どちらも公開安定版のバイナリーと固定SHA-256を利用し、Go・JDK・PlantUMLは一緒にインストールしません。`.puml`生成はそのまま利用できます。SVG／PNGとJava意味解析の追加要件は[動作環境](#v060の動作環境)を参照してください。

**パッケージマネージャーを使わない場合:** [macOS／Windowsインストーラー](#インストール)、または[Releases](https://github.com/Mino829/umlgen/releases)からダウンロード。

### 2. クラス図の生成

```bash
# Javaプロジェクト
umlgen class ./src/main/java -o diagram.puml

# SVG画像も生成（PlantUML必要）
umlgen class ./src/main/java --format svg -o diagram.svg
```

### 3. 大きなプロジェクトの場合

```bash
# 特定のクラスとその関連だけを表示
umlgen class ./src --focus UserService --depth 2

# パッケージ単位で絞り込み
umlgen class ./src --include com.example.service
```

## 📚 ドキュメント

- **[Mac セットアップガイド](docs/macos-setup.md)** - インストールから使い方まで
- **[Windows セットアップガイド](docs/windows-setup.md)** - インストールから使い方まで
- **[PR差分図の使い方](docs/pr-diff.md)** - Pull Requestでの活用法
- **[GitHub Actions 連携](docs/github-actions.md)** - CI/CDでの自動生成
- **[パフォーマンス](docs/performance.md)** - ベンチマーク結果
- **[実プロジェクトでの解析精度](docs/accuracy.md)** - 公開OSSで測った解析失敗・未解決参照・関係線の正しさ
- **[開発方針と説明機能の完了条件](docs/development-direction.md)** - 学習者の理解を最優先にした拡張順序
- **[互換性ポリシーとCLI仕様](docs/compatibility.md)** - v1.0.0で安定させる範囲（コマンド・フラグ・設定キー・終了コード・出力名）と、マイナー版で変わり得るもの
- **[既知の制約](docs/limitations.md)** - 言語ごと・図ごとの未対応と制約の一覧

## 💡 主な機能

### 📊 多言語対応
- **Java**: class／package／componentはTree-sitter、sequence／activity／stateはJDKコンパイラーによる意味解析
- **Go**: class／package／componentは標準AST、sequence／activity／stateは選択済みローカルソースの`go/types`による意味解析
- **C#**: class／package／component／sequenceはTree-sitterを使用（.NET SDK不要）。activity／stateは未対応
- **TypeScript**: class／package／component／sequenceはTree-sitterのTypeScript／TSX文法（`tsc`・Node不要）。import・barrel・`tsconfig.json`の`paths`をたどってファイル単位で型を解決。activity／stateは未対応
- **Kotlin**: class／package／component／sequenceはTree-sitter（`.kt`のみ。`*.kts`のビルドスクリプトは対象外。kotlinc・Gradle不要）。activity／stateは未対応
- **Python**: class／package／component／sequenceはTree-sitter。型注釈から関係を作り、対象コードをimport・実行しない（インタープリター・mypy・pyright不要）。activity／stateは未対応
- **`jvm`（JavaとKotlinの混在）**: class／package／componentで両言語をまとめて解析。sequence／activity／stateは未対応

### 🎨 柔軟な出力
- PlantUML（編集可能）
- SVG（ベクター画像）
- PNG（ラスター画像）

### 🔍 強力なフィルタリング
- `--focus`: 特定のクラスとその関連だけを表示
- `--include`/`--exclude`: パッケージやパスで絞り込み
- `--hide-private`: プライベートメンバーを非表示

### 🔗 関係性の可視化
- 継承（extends）
- 実装（implements）
- フィールド依存
- メソッド引数・戻り値
- 多重度（1対多、0..1など）

### 📈 Git連携
- 変更差分のハイライト（追加:緑、変更:黄、削除:赤）
- PR専用の差分図生成
- GitHub Actionsでの自動生成

### ⚡ 高速キャッシュ
- class／package／componentの構文解析結果をキャッシュして2回目以降を高速化。sequence／activity／stateの意味解析は毎回実行
- ファイル内容・umlgenバージョン・解析スキーマに基づいた安全なキャッシュ



## 主な機能

- Tree-sitter JavaによるAST解析
- Go標準ASTによるGoソース解析
- Tree-sitter PythonによるPythonソース解析（Protocol、ABC、Enum、dataclass、型注釈、相対import）
- class、interface、annotation、enum、recordの抽出
- Goのstruct、interface、field、methodの抽出
- Goのembeddingと暗黙的なinterface実装の関係生成
- TypeScriptのclass、interface、enum、constructorの引数プロパティ、generic、明示した`extends`／`implements`の抽出
- TypeScriptの相対import・`tsconfig.json`の`baseUrl`／`paths`・再export（barrel）・default exportをたどる型解決
- importと入れ子型を考慮した型解決
- フィールド、メソッド、コンストラクタの抽出
- 継承、実装、フィールド型、引数型、戻り値型による関係の生成
- コレクションとOptionalの多重度表示
- 特定の型と周辺だけを表示するフォーカス機能
- Git差分に含まれる型と周辺型の色分け
- パッケージやパスによる絞り込み
- PlantUML、SVG、PNG出力
- `.umlgen.yaml`によるプロジェクト設定
- macOS、Linux、WindowsでのCIとリリースビルド

## インストール

### macOS（Homebrew推奨、Apple Silicon／Intel）

[Homebrew](https://brew.sh/)を導入済みの場合：

```bash
brew tap mino829/umlgen https://github.com/Mino829/umlgen.git
brew install mino829/umlgen/umlgen
umlgen version

# 更新（配布定義の更新PRがマージされた後）
brew update
brew upgrade mino829/umlgen/umlgen

# アンインストール
brew uninstall mino829/umlgen/umlgen
brew untap mino829/umlgen
```

このリポジトリー自身をtapとして利用するため、`brew tap`のURLを省略しないでください。既存のスクリプト導入から切り替える場合は、旧版をその導入方法で削除してから追加し、`command -v umlgen`で実体を確認します。

Homebrewを利用しない場合は管理者権限なしのインストーラーも利用できます：

```bash
installer="$TMPDIR/install-umlgen.sh"
curl -fL https://raw.githubusercontent.com/Mino829/umlgen/main/scripts/install-macos.sh -o "$installer"
bash "$installer"
```

詳しい手順は[Macセットアップガイド](docs/macos-setup.md)を参照してください。

### Windows（Scoop推奨、amd64）

[Scoop](https://scoop.sh/)とGitを導入済みの通常のPowerShellで実行します：

```powershell
scoop bucket add umlgen https://github.com/Mino829/umlgen.git
scoop install umlgen/umlgen
umlgen version

# 更新（配布定義の更新PRがマージされた後）
scoop update
scoop update umlgen

# アンインストール
scoop uninstall umlgen
scoop bucket rm umlgen
```

PlantUML・Javaは自動追加しません。Javaのclass／package／componentはJDK不要ですが、`sequence`／`activity`／`state`には別途フルJDK 17以上が必要です。SVG／PNGには別途PlantUMLとその実行環境が必要です。旧インストーラーから切り替える場合は旧版をその導入方法で削除し、`Get-Command umlgen`で実体を確認します。

Scoop版PlantUMLで画像を生成する場合は、`PLANTUML_JAR`をインストール先のJARへ設定します。バッチshimだけに頼らない[Windowsの画像出力設定](docs/windows-setup.md#4-クラス図を生成する)を参照してください。

Scoopを利用しない場合は、クラス図のSVG生成環境も導入できる従来のインストーラーを利用できます（同梱の実行環境は意味解析用JDKの代わりにはなりません）：

```powershell
$installer = "$env:TEMP\install-umlgen.ps1"
Invoke-WebRequest https://raw.githubusercontent.com/Mino829/umlgen/main/scripts/install-windows.ps1 -OutFile $installer
powershell -NoProfile -ExecutionPolicy Bypass -File $installer -InstallPlantUML
```

詳しい手順は[Windowsセットアップガイド](docs/windows-setup.md)を参照してください。メンテナー向けの[配布定義の更新手順](docs/macos-setup.md#配布定義の更新メンテナー向け)も参照できます。

### Goからインストール

開発版をソースからビルドするにはGo 1.25以降とCコンパイラが必要です。

Go 1.25は[2025年8月公開のリリース版](https://go.dev/doc/go1.25)です。最低互換性はGo 1.25.0で全体テスト・buildを確認しており、要件をGo 1.23／1.24へ下げる変更は行っていません。通常の開発・配布にはセキュリティ修正済みのGoを使用してください。

```bash
go install github.com/Mino829/umlgen/cmd/umlgen@latest
```

`umlgen version` は `go install` に指定したタグまたはGoの疑似バージョンを表示します。例えば`@v0.11.0`は`0.11.0`と表示します。ただし、v0.7.0だけは `go install` した場合に `0.7.0-dev` と表示されます（配布アーカイブは `0.7.0`）。

### GitHub Releases

[Releases](https://github.com/Mino829/umlgen/releases)からOSに合ったファイルをダウンロードし、展開した`umlgen`をPATHが通った場所へ配置します。

macOS／Linuxの例：

```bash
chmod +x umlgen
mv umlgen ~/.local/bin/
```

### v0.11.0の動作環境

| 用途 | 要件 |
| --- | --- |
| 配布バイナリー | Linux amd64（glibc 2.35以上）、macOS arm64／amd64、Windows amd64。macOS 15／Windows runnerでネイティブ配布検証。Alpine／Linux arm64は配布対象外 |
| ソースビルド | Go 1.25以上、CGO有効、Cコンパイラー。通常の配布バイナリー利用にはGo不要 |
| Java class／package／component、class／packageのwatch | JDK不要（構文解析） |
| Java sequence／activity／state | フルJDK 17以上をPATHに設定（`java -version`と`javac -version`を確認）。必要なら`--java-release 17`で対象言語レベルを固定 |
| Goの各図 | 配布バイナリーだけでローカル解析。対象のbuild／実行／依存downloadは行わない |
| SVG／PNG | ローカルPlantUML。server方式は明示選択時だけ送信。PlantUMLのJava要件は意味解析用JDKとは別 |
| Git差分 | GitをPATHに設定 |

公開版は[v0.11.0 Release](https://github.com/Mino829/umlgen/releases/tag/v0.11.0)から取得し、チェックサムを検証してください。公開前の候補を試す場合だけ、PRのCI artifact `release-assets`を利用します。[macOS](docs/macos-setup.md#公開前の候補版を試す)／[Windows](docs/windows-setup.md#公開前の候補版を試す)を参照してください。

## 基本的な使い方

```bash
# クラス図を生成
umlgen class ./src/main/java

# go.modからGoプロジェクトを自動判定
umlgen class .

# .csproj／.sln／.slnxからC#プロジェクトを自動判定
umlgen class ./src

# tsconfig.json／package.jsonからTypeScriptプロジェクトを自動判定
umlgen class ./web

# 言語を明示
umlgen class . --language go
umlgen class ./web --language typescript

# Kotlin（.ktがあれば自動判定。Javaと混在する場合は明示）
umlgen class ./src/main/kotlin --language kotlin

# pyproject.toml・setup.py・setup.cfgやソースからPythonを自動判定。言語の明示も可能
umlgen class . --language python

# 出力先を指定
umlgen class ./src/main/java -o docs/domain.puml

# SVGも生成（ローカルにPlantUMLが必要）
umlgen class ./src --format svg

# PNGも生成（ローカルにPlantUMLが必要）
umlgen class ./src --format png

# privateメンバーとメソッドを非表示
umlgen class ./src --hide-private --hide-methods

# 対象パッケージを限定
umlgen class ./src --include com.example.user

# テストや生成コードを除外
umlgen class ./src --exclude test --exclude generated
```

オプションは対象パスの前後どちらにも指定できます。コマンドより前のグローバルフラグは先に解析し、`--config class class ./src`のように設定ファイル名がコマンド名と同じ場合も、値を消費してから実行コマンドを選びます。

`-o`／`output.file`には生成するファイルを指定します。空文字列、末尾が区切り文字のパス、既存ディレクトリは全コマンドで終了コード2として解析前に拒否します。`.puml`は書き込み先と同じディレクトリ内の一時ファイルへ書いてから置き換えるため、書き込みに失敗しても以前の図を保持し、失敗理由（権限不足など）を表示します。`.puml`の出力パスがシンボリックリンクならリンクを残してリンク先へ書き込み（リンク先が無ければ作成）、`link/../out.puml`のようなパスもOSと同じく物理的な場所へ書きます。書き込み権限の無い既存の図（読み取り専用など）は置き換えず、終了コード4にします。

コマンドラインの`-o`／`--output`、または`--config`で指定した設定ファイルの`output.file`で出力先を明示した場合は、上記のとおりリンク先がどこであっても書き込みます（`watch`は除きます。最終出力ファイルそのものがシンボリックリンクの場合は、明示しても[watch](#保存に追従するwatch)が拒否します）。出力先を明示していない場合（`class-diagram.puml`などコマンド既定の出力名、および自動で読み込まれた`.umlgen.yaml`の`output.file`）は、`.puml`と、その隣に生成するSVG／PNGの書き込み先が、シンボリックリンクをたどった結果としてGitリポジトリ（Git管理外では設定ファイルまたは作業ディレクトリ）の外へ出る場合、解析前に終了コード2で拒否し、何も書き込みません。リポジトリ内を指すリンクは従来どおりたどりますが、書き込み先（リンク先）が`.puml`・`.svg`・`.png`以外のファイル、または`.git`ディレクトリ内になる場合も同様に拒否するため、ソースや設定ファイルを図で上書きすることはありません。リポジトリ外や他の種類のファイルへ書き込むには`--output`で出力先を明示してください。

出力先を明示していない場合は、umlgenが生成したと確認できる既存ファイルだけを置き換えます。umlgenが書く`.puml`は、`@startuml`の次の行に`' generated by umlgen; remove this line to keep umlgen from replacing this file`というコメントを持ちます。既存の`.puml`がこの2行で始まる場合は、その図と、隣のSVG／PNG（その図から描画した画像とみなします）を置き換えます。それ以外の既存ファイル（手書きの図、空のファイル、umlgenの図が隣に無いロゴなどの画像）は置き換えず、解析後に何も書き込まずに終了コード4で終了します。置き換えるには`--output`で出力先を明示してください。生成した図を手で編集して残したい場合は、このコメント行を削除してください。ただし、これで守られるのは出力先を明示していない場合だけで、`--output`や`--config`で指定した設定ファイルの`output.file`で明示した出力先は、このコメント行を確認せずに置き換えます（出力先そのものの検査は省きません）。この行が無い、以前のバージョンのumlgenが書いた図は、一度`--output`を付けて再生成してください。`watch`も、毎回の書き込み前に同じ確認をします。置き換えられない場合、`watch`は終了せず、その回の生成を失敗として報告し、既存のファイルを残したまま監視を続けます。

登録済みの短縮フラグは`-voout.puml`（`-v -o out.puml`）や`-fsvg`のように結合できます。値を取る短縮フラグは残り全体を値として消費し、`-output`など登録済みの単一dash長名は優先します。`-vq`はverbose／quietの競合としてエラーです。`--`以降と、`--title --interval`など値として渡された文字列はフラグへ分解しません。

`--exclude User.java`や`--exclude .generated`はドットを含む名前もリテラルなパス成分として照合し、`SuperUser.java`や`.generated-copy`まで除外しません。globではありません。package名の除外は従来の別フィルターとして適用し、ドットだけでパス照合を省略しません。明示したソースファイルの対象指定は従来どおり優先します。

`--exclude`のパスは対象パスからの相対で照合し、どの深さのパス成分の並びにも一致します。`./gen`・`gen/`・Windowsの`\`区切りは`gen`と同じに正規化します。現在のディレクトリから見た対象の表記で始めることもでき（`umlgen class src --exclude src/generated`）、この場合も対象より下の成分まで一致したときだけ除外します。対象自身・その親ディレクトリ名・現在のディレクトリより上には照合しません。絶対パスはその場所と配下だけを除外します。対象ディレクトリ自体がsymlinkならリンク先を走査し、出力パスと除外は指定した対象の表記（例: `srclink`）を基準にします。対象より下のsymlinkはたどりません。

ソースとして読むのは**通常ファイルだけ**です。ソースファイル自体がsymlink・デバイス・FIFOなどの場合（単一ファイルを対象に指定した場合を含む）と、1ファイルが16 MiBを超える場合は読まずに`Warning: failed to parse <path>: skipped: ...`を表示して除外し、残りのファイルで図を生成します（`watch`ではその回の生成を失敗として前回の図を保持し、component図では未完了として扱います）。symlinkのソースを解析したい場合は、リンク先のディレクトリまたは実体のファイルを対象に指定してください。`package.json`・`tsconfig.json`（`extends`先を含む）・`go.mod`も通常ファイルで1 MiB以下のものだけを読み、Pythonの`__init__.py`・`pyproject.toml`などのマーカーも通常ファイルだけをマーカーとして扱います。

`watch`の変更検出と、Gitコミットを固定した差分の読み取りも、ファイル単位で16 MiBを上限とします。固定コミットからの読み取りが上限を超えた場合は、欠けた入力から誤った差分を生成せず、エラーで停止します。

既定で`.git`・`.idea`・`.vscode`・`node_modules`・`vendor`をどの深さでも除外します。ビルド出力の`build`・`out`・`target`もどの深さでも除外しますが、上位に`src`ディレクトリがあれば（`src/main/java/com/acme/adapter/out`など）残します。`src`の有無はGitリポジトリ内ならリポジトリのroot、外なら現在のディレクトリ（その外では絶対パス）から下で判定します。`src`の外にあるGoの`internal/out`などは既定で除外されるため、必要ならそのディレクトリを対象に指定します。Goのソースは、Goのツールチェーンと同じく`testdata`ディレクトリの配下と、対象より下で`_`または`.`で始まるディレクトリ・ファイルも除外します（このリポジトリの`testdata/state/go`など）。Pythonのソースは、どの深さでも`__pycache__`・`.venv`・`venv`・`site-packages`の配下を除外します。この除外はPythonのファイルだけに適用し、同じ名前のディレクトリにあるJava／Goのソースは残します。

`--title`は表示用のリテラルです。改行・制御文字は空白にし、PlantUMLの指令・Creole／HTML・プリプロセッサー関数として解釈される文字はエスケープします。生成PlantUMLの表記が変わっても、画像には入力した記号を表示します。

クラス図のソース由来の文字列（package名、型名、型パラメーター、enum値、フィールド・メソッド・引数の名前と型表記、関係ラベル）は、すべて表示用のリテラルとして描画します。英数字と空白以外の文字は`.puml`内でPlantUMLの文字エスケープ（`<`は`<U+003C>`、`.`は`<U+002E>`など）へ変換し、改行・タブ・制御文字は空白にします。そのため、識別子・文字列リテラル型・注釈の引数などに含まれる`%getenv(...)`のようなプリプロセッサー関数、`!include`や`@enduml`などの指令、`[[...]]`・`<img:...>`・`<size:...>`・`<b>`などのCreole／HTMLをPlantUMLは解釈せず、書かれたとおりの文字として表示します。package図など他の図と同じ扱いです。

- 画像（SVG／PNG）に表示される文字は変わりません。`Map<String, List<U>>`のように`<U>`・`<b>`などと同じ綴りを含む型表記も、下線や太字にならず文字どおり表示します。
- `.puml`のテキストは変わります。`.puml`を文字列検索・加工している場合は、エスケープ後の表記（例: `List<U+003C>User<U+003E>`、`package "com<U+002E>acme"`）に合わせてください。`T_`／`P_`で始まるalias、関係線、多重度（`"1"`・`"0..1"`・`"*"`）の表記は変わりません。
- `<...>`形式の型パラメーターは、従来どおりPlantUMLのジェネリクス枠に表示します。Pythonの`[...]`形式は従来どおり型名の一部として表示します。
- Goの関数型フィールドなど`(`を含むフィールドに付けていた`{field}`は出力しません。エスケープ後は`(`を含まないため、PlantUMLは従来どおりフィールド欄へ表示します。Goの匿名struct／interfaceを含む型表記も1行のリテラルとして描画し、後続のフィールドを隠しません。
- 解析モデルとキャッシュには元の表記を保持します。

標準出力・標準エラー出力・`--explain`や`--report relationships`のレポートに表示するファイルパス、型名・メンバー名、ソース行、解析エラーの文言も、制御文字（ESC、改行、復帰など）と双方向制御文字を`\n`・`\x1b`・`\u202e`のような可視の表記へ置き換えて出力します。ファイル名や識別子に改行や端末のエスケープシーケンスが含まれていても、ログの行を増やしたり端末やCIのログ処理に解釈されたりしません。タブと、日本語を含む通常のUnicode文字はそのまま表示します。

```bash
umlgen class --help
```

## 大きなプロジェクトを読みやすくする

`--focus`は、指定した型と直接関係する型だけを出力します。

```bash
umlgen class ./src --focus UserService
```

`--depth`で何段先の関係まで含めるか指定できます。デフォルトは`1`です。

```bash
# UserServiceだけ
umlgen class ./src --focus UserService --depth 0

# 2段先まで
umlgen class ./src --focus UserService --depth 2

# 同名クラスがある場合は完全修飾名を使用
umlgen class ./src --focus com.example.user.UserService --depth 2

# Goの完全修飾名（module path + package + type）
umlgen class . --focus github.com/example/project/internal/user.Service --depth 2

# 依存先だけを表示
umlgen class ./src --focus UserService --direction out

# この型へ依存している型だけを表示
umlgen class ./src --focus UserService --direction in
```

関係は双方向に探索されるため、依存先だけでなく、その型に依存している型も含まれます。
`--direction`を指定すると、`in`、`out`、`both`から探索方向を選べます。

## パッケージ表示とレイアウト

既定の`flat`は、完全なパッケージ名ごとの囲みと従来の出力を維持します。`hierarchical`はJavaの`.`、Goの`/`ごとに囲みを階層化し、Goのドメイン名（`example.com`など）は1つの階層として扱います。`none`はパッケージの囲みを省略します。

Javaのデフォルトパッケージは空のpackageブロックを作らず、トップレベルに型を描画します。名前付きパッケージとの混在にも対応します。デフォルトパッケージの型はJavaの規則どおりデフォルトパッケージ内からだけ参照先にします。解析対象外の型を単一型import（`import org.hibernate.cfg.Configuration;`など）した単純名は、同じパッケージの同名型に結び付けず未解決として扱います。

```bash
# パッケージ階層と横方向の配置
umlgen class ./src --package-grouping hierarchical --layout-direction left-to-right

# 囲みなしの図
umlgen class ./src --package-grouping none

# 依存先の探索方向と、図の配置方向は別の設定
umlgen class ./src --focus UserService --direction out \
  --layout-direction left-to-right --skinparam linetype=ortho
```

`--layout-direction`は`top-to-bottom`（既定）または`left-to-right`です。`.umlgen.yaml`にも設定できます。

```yaml
layout:
  package_grouping: hierarchical
  direction: left-to-right
  skinparams:
    linetype: ortho
    shadowing: false
    classAttributeIconSize: 0
```

`--skinparam key=value`は繰り返し指定でき、設定ファイルの同じキーだけを上書きします。同じキーを複数回指定した場合は最後の値を使います。安全に読み込める設定は次の3つに限定しています。

- `linetype`: `ortho`または`polyline`
- `shadowing`: `true`または`false`
- `classAttributeIconSize`: 非負の32bit整数（`0`でメンバーのアイコンを非表示）

未対応のキー・値や改行を含む設定は、図を書き出す前に引数エラーとして拒否します。任意のPlantUML本文や`!include`は読み込みません。タイトル、差分の追加・変更・削除色、型のaliasと関係線は維持します。

これらの設定は`--focus`と`diff`でも共通です。差分プレースホルダにも配置方向とskinparamが適用されます。レイアウト設定だけの変更では、解析キャッシュを無効化しません。

## パッケージ依存図

`class --package-grouping`は型を囲む枠の設定です。`package`は**package自体を端点**にして、利用側→依存先の関係を集約します。

```bash
# Javaの宣言型からpackage間依存を生成
umlgen package ./src/main/java

# Goの型関係とimportを別々に数え、外部import pathも表示
umlgen package . --language go --dependency-source both --external show --explain

# C#のnamespace単位で型関係とusingを数える
umlgen package ./src --language csharp --dependency-source both

# TypeScriptのディレクトリ単位で依存を集約し、npm packageも表示
umlgen package ./web --language typescript --dependency-source both --external show

# Kotlinのpackage間依存（importの別名・ワイルドカードも解決）
umlgen package ./src/main/kotlin --language kotlin --dependency-source both

# package近傍を2hopまで表示。配置方向とは別の指定
umlgen package ./src --focus com.example.service --depth 2 --direction out \
  --layout-direction left-to-right

# 循環グループに属するpackageのみ表示
umlgen package ./src --cycles only --format svg --renderer local
```

| `--dependency-source` | 表す根拠 |
| --- | --- |
| `declared-types`（既定） | 継承、実装、フィールド、引数、戻り値として解決できた型関係 |
| `imports` | 元ファイルに書かれたimport宣言。Goのblank／dot importや型0件ファイルも対象 |
| `both` | 上記を別々に集約。辺の`types`は一意な型関係レコード数、`imports`は元の宣言数 |

既定出力は`package-diagram.puml`です。`output.file`を省略または`null`にした設定では、`class-diagram.puml`を上書きしません。明示した`output.file`はコマンド共通です。`--output`／`--format plantuml|svg|png`、キャッシュ、レンダラー設定も利用できます。

```yaml
diagrams:
  package:
    dependency_source: declared-types
    external: hide
    cycles: mark
```

- 優先順位はCLI明示値→YAML→既定値。YAMLのsource／outputは設定ファイル基準、CLIのパスはcwd基準です。`--exclude`は設定リストを置き換えます。
- `--include`とpackage名の除外は解決済みgraphへ適用します。非表示にした既知のpackageを外部・未解決へ再分類しません。
- `--external hide|show`の既定は`hide`。Goの外部import pathは識別できますが、存在・型・build互換性は未検証です。Javaで所有packageが分からないimportは未解決として残します。
- `--cycles off|mark|only`の既定は`mark`。通常宣言／importで成立する循環と、推定実装を必要とする候補循環を区別します。循環は関係選択後・focus／外部非表示前の解析範囲で判定し、`off`では判定しません。凡例や同名packageの見出しに出すソースルート（context）は、実行時のカレントディレクトリからの相対パス（`.`など）で表示し、共有する図にローカルの絶対パスを含めません。
- `--focus`は一意なcanonical package名を指定します。同名別文脈があれば、エラーに示す`絶対rootパス::package名`を使います。Javaは解析root、Goは最寄りのmodule root（moduleなしでは所在ディレクトリ）で区別します。`--depth 0`は指定packageだけです。`--external hide`では外部packageを経由して探索しないため、外部依存を共有するだけのpackageは表示されません。
- `--relations inheritance,implementation,field,parameter,return,supertype-argument`は型関係だけを絞ります。`imports`との併用は引数エラー、`both`ではimport宣言を消しません。
- `--explain`は型／importの位置・hash・解析時のソース抜粋、失敗・未解決・既知の非表示対象、推定実装メソッド、表示前の循環範囲を説明します。通常図は変わらず、未指定時には詳細抜粋用のソース本文を保持しません。
- YAMLのclass専用visibility／members／relations／package_grouping／classAttributeIconSizeはpackage図へ適用しません。class専用CLI flagは拒否します。package用skinparamは`linetype`／`shadowing`のみです。新しい`diagrams`内の未知キー・namespace・型も設定エラーです。

部分解析失敗は警告と診断を残し、成功した入力から生成します。全件失敗は終了コード3で既存出力を保持します。関数本体・外部依存のソース・Java classpath・Go build tagsは解析せず、循環はコンパイル可否や実行時の呼び出し順を表しません。表示上の「依存0件」をリポジトリ全体の依存なしと解釈しないでください。

Java／Goの実ソース、依存種別ごとの件数、曖昧な型・外部import・循環の読み方は[パッケージ図の利用例](examples/package-diagrams/README.md)を参照してください。[性能比較](docs/performance.md)には測定条件とclassとの差を記載しています。全フラグは`umlgen package --help`で確認できます。 umlgen自身のGoソースから生成した[パッケージ依存図](docs/diagrams/umlgen-packages.puml)もあります。対象範囲、再生成手順、CIでの照合方法は[図の説明](docs/diagrams/README.md)を参照してください。

### package差分

```bash
umlgen diff main...HEAD --diagram package --dependency-source both --explain
umlgen diff HEAD~1..HEAD ./src --diagram package --language go \
  --format svg --renderer local --output package-changes.svg
```

比較元／先の**全選択ソースと`go.mod`を固定したGit commit**から解析し、未変更ファイルに残る根拠も集約します。既定出力は`package-change-diagram.puml`。`diff`の既定は従来のclass図のままです。

- package差分の単一revisionは`revision..HEAD`。`A..B`は両commit、`A...B`はmerge-baseとBを比較し、完全なSHAを図・説明に残します。working tree・staged・untrackedは含めません。
- 辺の追加／削除、同じ辺の根拠変更、変更なしの文脈を区別し、`types`／`imports`を比較前後別に表示します。行移動・ソースhashだけの変化は依存変更にしません。ファイルrenameは根拠変更、package／module identityの変更は削除＋追加で、renameの推測統合はしません。
- `--external`／`--cycles only`は比較後の両側unionを絞る表示条件です。片側で循環から外れただけの辺を削除扱いにしません。型関係の`--relations`とimportの独立性も維持します。
- 部分解析失敗は不確かな差分と診断を生成して終了コード3、片側全件失敗は既存出力を保持して終了コード3。未解決／曖昧な参照が届き得るpackageへの辺や関係する循環では、不確かな追加・削除・解消を断定しません。JDK等の解析対象外を明示importした型や、Goで解析対象のpackage名に該当しない`time.Time`等の外部selectorは、他の辺の判定を妨げません。
- invocation時の設定・include／excludeを両commitへ同じ条件で適用します。対象はGit repo内のパス。片側で削除済みの対象も指定でき、選択したsource symlink／submoduleは明示エラーにします。build条件や外部本文は解析しません。
- package差分では`--focus`／`--depth`／`--direction`とclass専用flagを拒否します。全体package図のfocusと既存class diffの近傍指定は従来どおりです。

再現可能なGit操作例は[利用例](examples/package-diagrams/README.md)、snapshotと終了コードの詳細は[差分機能](docs/pr-diff.md#パッケージ依存の差分)を参照してください。既存GitHub Actions workflowの既定コマンドは引き続きclass diffです。

## 静的シーケンス図

`sequence`は、指定したentryからの**静的な呼び出し・構造化された分岐やループ**を描きます。実行traceではなく、引数の実行値・分岐結果・ループ回数・スケジュールを推定しません。

```bash
# リポジトリの代表fixtureで、呼び出しと根拠のソースを確認
umlgen sequence testdata/sequence/go --language go --entry PlaceOrder --explain
umlgen sequence testdata/sequence/java --language java --entry PlaceOrder \
  --format svg --renderer local -o sequence.svg
umlgen sequence testdata/sequence/csharp --language csharp --entry Shop.Checkout.PlaceOrder --explain
umlgen sequence testdata/sequence/typescript --language typescript --entry Checkout.placeOrder --explain
umlgen sequence testdata/sequence/kotlin --language kotlin --entry Checkout.placeOrder --explain
umlgen sequence testdata/sequence/python --language python --entry Checkout.place_order --explain

# entry直下だけ表示し、参加者数・メッセージ数にも上限を設ける
umlgen sequence ./src --entry 'sample.Checkout.PlaceOrder(boolean,sample.Repository,java.lang.Runnable)' \
  --max-call-depth 0 --max-participants 15 --max-messages 50
```

- entryは一意な単純名・完全名・引数型を含むsignature・`context::signature`。曖昧なら候補を表示して終了コード2にします。Goの`package main`（ライブラリのディレクトリと一緒に対象として直接指定した`//go:build ignore`の生成スクリプト等）はcontextに`#main`が付き、同名の関数・型もsequence／activity／stateで区別されます。
- 既定上限は展開深さ3・参加者30・メッセージ200。再帰・上限・非対応の位置と省略を残します。設定によらず、1回の解析で読むソースは50,000ファイル・合計128 MiBまで、図に投影するイベント・分岐は合計20,000個・制御構造の入れ子は64段まで、1メッセージに表示するdispatch候補は20個までです。動的dispatchは代替候補で、全候補の本体を直列に展開しません。Goの`go`／`defer`も同期呼び出しとして展開しません。
- Goは選択済みローカルpackageと`unsafe`だけを解決し、goコマンド・driver・download・cgo・外部ソース読み込みを行いません。標準ライブラリも`unsafe`以外はロードしません。選択範囲の外にあるimport先（標準ライブラリ・外部module）への呼び出しは`external`として描き（package名はgoimportsと同じくimport pathから推定し、異なる場合は明示した名前を使います。他から参照されない外部moduleのimportとpathの異なる修飾子、dot importした公開名、埋め込んだimport先の型から昇格した公開メソッドも`external`です）、解析の失敗（終了コード3）にはしません。読み込んでいないimportは1件の診断にまとめ、`--explain`に表示します。選択したソースの構文エラーや未定義の名前、読み込んでいないimportだけでは説明しきれない型エラー（1つのimport pathに2つの修飾子がある場合など）は、今までどおり終了コード3です。
- Goのsequence／activity／stateは、goコマンドを実行せずに、umlgenを実行するマシンの`GOOS`／`GOARCH`・cgo無効・追加build tagなしでgoコマンドと同じようにファイルを選びます。`//go:build`（旧形式の`// +build`）行や`_GOOS`／`_GOARCH`のファイル名suffixが合わないファイル、`"C"`をimportするファイル、名前が`_`か`.`で始まるファイルは除外し、`--explain`の`build-constraints`診断1件に一覧を表示します。対象として直接指定したファイルは`go run file.go`と同じく常に選びます。追加のbuild tagを指定するフラグはありません。class図・package図は従来どおり全ファイルを読みます。
- Java sequence／activity／stateのみ**JDK 17以上**が必要です（既定`--java-release 17`）。組込みの信頼済みhelperでparse／analyzeのみを行い、対象コード・annotation processor・build・pluginを実行しません。project classpath／sourcepathは使わず、外部依存不足は診断します。既存Java class／packageにJDKは不要です。
- C# sequenceは選択した`.cs`をTree-sitterで読み、`dotnet`・MSBuild・restore・NuGet・analyzer・source generatorは使いません（.NET SDK不要）。entryの書式とプロジェクト境界は[C#の解析範囲](#c)を参照してください。本体を展開しない呼び出しは[既知の制約](docs/limitations.md#sequence)を参照してください。`await`は中断し得る点の印で、完了順序を表しません。
- TypeScript sequenceは選択した`.ts`／`.tsx`をTree-sitterで読むだけで、`tsc`・Node・npmは使わず、依存もdownloadしません。import・barrel・`tsconfig.json`の`paths`・workspace packageはクラス図と同じ規則で解決し、`node_modules`は読みません。entryは単純名（`placeOrder`）、モジュール内パス（`Checkout.placeOrder`・`NS.f`・`Derived.constructor`・`Base.total.get`／`.set`・入れ子関数は`Checkout.placeOrder/local`）、完全名（`seqshop/checkout.Checkout.placeOrder`）、引数型付きsignature、`context::signature`、default exportは`seqshop/defaults.default`（名前付きなら宣言名）。呼び出し先が1つに決まるときだけ展開します（module／namespaceの関数、`const`の関数値、入れ子関数、クラス名経由の`static`、`this`上の`private`／`#private`、`super`、`new`で作った値への呼び出し）。それ以外は候補または未展開で示します（展開しない呼び出しは[既知の制約](docs/limitations.md#sequence)）。`await`は中断し得る点の印で、完了順序を表しません。
- Kotlin sequenceは選択した`.kt`をTree-sitterで読むだけで、kotlinc・Gradle・kapt／KSPは使わず、依存もdownloadしません。型名はクラス図と同じ規則（明示import・`as`別名・同一package・`*` import・入れ子型と継承した入れ子型・typealias）で解決します。entryは単純名（`placeOrder`）、package抜きのパス（`Checkout.placeOrder`・`Outer.Inner.m`・`Checkout.Companion.create`・`Registry.register`・`Checkout.constructor`・`Order.total.get`／`.set`・`Checkout.rates.lazy`・`object`の初期化`Registry.init`・ローカル関数`Checkout.placeOrder/stamp`・ラムダ`Checkout.sync/lambda@64:22`・拡張関数`Order.summarize`）、完全名（`seqshop.Checkout.placeOrder`、トップレベル関数は`seqshop.total`）、引数型付きsignature（`seqshop.Checkout.placeOrder(Order,Boolean)`、拡張関数は`seqshop.summarize(this Order)`、`vararg`は`Int...`）、`context::signature`。ラムダのIDはソース上の位置を含むため、編集で変わります。
  - 呼び出し先が1つに決まるときだけ展開します。open／abstract／overrideでないメンバー（Kotlinの既定はfinal）、`private`、`final override`、`super.m()`、`object`・`companion object`のメンバー、コンストラクタ（`init`と`this(...)`／`super(...)`を含む）、トップレベル関数、ローカル関数、ラムダで初期化した`val`、受け取り側の型が拡張関数の宣言どおりの拡張関数・中置関数・演算子オーバーロードです。open・abstract・interfaceのメンバーはoverride候補付きで示します。展開しない呼び出しと、候補として示す呼び出しは[既知の制約](docs/limitations.md#sequence)を参照してください。
  - 1つに決まって見えても、kotlincのオーバーロード解決を完全には再現しない呼び出しは展開しません（精度ゲート）。`--explain`の根拠に`precision gate:`と理由を示し、候補を列挙します。対象になる呼び出しは[既知の制約](docs/limitations.md#sequence)を参照してください。外部の型を宣言どおりの受け取り側とする拡張関数は、その型に同名のメンバーがない（kotlincが警告するshadowingがない）ものとして展開します。
  - `suspend`関数の呼び出しは`suspend call; may suspend:`と表示して展開します（中断し得る点の印で、実際に中断するとは限りません）。`kotlinx.coroutines`をimportしたファイルの`launch`／`async`は`async launch; no join:`としてラムダへの非同期メッセージになり、本体はその場で展開せずjoinも推定しません（ラムダをentryに選べます）。`withContext`・`coroutineScope`・`runBlocking`などはその場でラムダを1回実行するものとして本体を続けて描き、`delay`・`await`・`join`などは中断し得る外部呼び出しです。
  - スコープ関数（`let`・`run`・`apply`・`also`・`with`・`takeIf`／`takeUnless`）はラムダの本体をその場に描き、`?.let`は`?.`の区間（opt）になります。`repeat`・`forEach`・`forEachIndexed`はloopです。それ以外のラムダ（`map`・`filter`・Exposedの`transaction {}`、利用者の高階関数など）はその場で実行されないため、別のcallableとして根拠に列挙します。同名の宣言が選択ソースにあるときはスコープ関数として扱いません。メンバーは拡張関数より優先されるため、`x.apply { }`・`x.forEach { }`・`scope.launch { }`のような修飾呼び出しは、`x`の型のメンバーが分かる場合（選択ソースのclass、`kotlin`標準ライブラリの型、関数型、`CoroutineScope`）だけスコープ関数・loop・coroutineとして扱います。Javaの型（`java.util.function.Function`の`apply`など）や型が分からないレシーバーでは通常の呼び出しとして描き、ラムダは別のcallableです。選択外のpackageを`*` importするファイル（Java・`kotlin`・`kotlinx.coroutines`のpackageを除く）でも、そのpackageの同名関数が優先され得るため扱いません。
  - `if`／`when`はalt（`else`があるときだけ網羅的。sealedの網羅は仮定しません）、`try`／`catch`／`finally`は区間を描いて以降を省略、`for`／`while`／`do-while`はloop、`&&`・`||`・`?:`・`?.`はoptです。`return@label`がその場で実行するラムダを抜けるときはnoteで示し、条件付きで抜ける場合はラムダ内の以降の文を`only when return@label did not leave the lambda`のoptに入れます。描かない式は[既知の制約](docs/limitations.md#sequence)を参照してください。
  - JavaとKotlinの間の呼び出しはどちらの方向にも展開しません。Kotlin sequenceはJavaの型を外部の型として扱い、`--language java`のsequenceはKotlinの宣言を参照しません。両方をまとめる解析にはjavacからKotlinの宣言が見える必要があるため対象外で、`--language jvm`のsequenceは終了コード2です。Kotlinのファイルファサード（`FooKt`）は扱わず、トップレベル関数は`<package> (top level)`の参加者として描きます。
  - 構文エラーのあるファイルは、そのファイルのcallableを解析せずエラー診断を出します（終了コード3）。
- Python sequenceは選択した`.py`をTree-sitterで読むだけで、対象コードをimport・実行せず、インタープリター・mypy・pyright・依存ツールも使わず、依存もdownloadしません。module名はクラス図と同じ規則（通常package・プロジェクトマーカー・`src`レイアウト）で決め、`pkg/__init__.py`はmodule `pkg`です。entryは単純名（`place_order`）、module内のパス（`Checkout.place_order`・入れ子関数`Checkout.place_order/stamp`・`Checkout.__init__`・プロパティのアクセサー`Order.total.get`／`.set`・ラムダ`Checkout.regions/lambda@78:19`）、完全名（`seqshop.pricing.discount`・`seqshop.checkout.Checkout.place_order`・`seqshop.checkout.Checkout.place_order/stamp`）、引数名付きsignature（`seqshop.checkout.Checkout.place_order(self,order,express)`）、`<import-root>::signature`。同名のmoduleが別のimport rootにあっても結合しません。
  - Pythonは動的型付けなので、呼び出し先が1つに決まると構文と型注釈から示せるときだけ展開します（精度ゲート）。展開するのは、条件なしで1回だけ定義したmodule関数・入れ子関数、同じimport rootからの明示import・再export（別名・相対importを含む）、`Foo()`で作った値（通常のメタクラスで`__new__`がなく、C3のMROで見つけた`__init__`を呼ぶ構築）、クラス名で修飾した呼び出し（`Base.method(self)`、クラス経由の`@staticmethod`／`@classmethod`）、`typing.final`のclass・メソッド、名前修飾されたprivateメソッド（`self.__step()`）、それらのレシーバー上の`@property`のアクセサー、`typing.final`のclass内の`super()`です。型注釈は部分クラスも許す契約なので、`self`・`cls`・注釈付きのレシーバー（Protocol・ABCを含む）はoverride候補付きで示します。
  - 呼び出し先が1つに決まると示せない呼び出しは未解決として示し、`--explain`の根拠に`precision gate: <種類>: <詳細>`を表示します。対象になる呼び出しは[既知の制約](docs/limitations.md#sequence)を参照してください。
  - 静的な前提: pyreverseと同じく実行しないコードを読むため、選択したコードが目に見えて反しない限り、次を仮定します。(1) 選択外のコードがmoduleやclassの属性を再代入しない。(2) オブジェクトの`__class__`を再代入しない。(3) 選択したclassが宣言しない限り、`__getattribute__`・`__getattr__`・`__setattr__`が属性アクセスに割り込まない。(4) 選択したclassが宣言しない限り、メタクラスが呼び出しや生成を変えない。(5) 標準ライブラリの名前（`typing.final`・`asyncio.create_task`・組み込み関数）は、選択したコードが覆い隠さない限り本物。(6) 選択外のデコレーターは不透明で、対象を置き換え得る。(7) 名前を計算する`setattr`／`delattr`や`__dict__`への書き込みは、対象が目に見えてmoduleやclass（module名・class名、`cls`、`type[...]`の引数、`type(x)`、`x.__class__`、`sys.modules[...]`）でない限り、インスタンスのデータ属性を設定するだけ。選択したコードが前提に目に見えて反する（`mod.f = g`・`Cls.m = ...`・`del Cls.m`・`setattr`／`delattr`・`__dict__`への書き込みといったモンキーパッチ、`__class__`への代入、宣言または代入したフック、宣言したメタクラス、認識できないデコレーター）と、1つのゲートがそれに依存する束縛をすべて未解決にし、`--explain`に理由と位置を表示します（例: `precision gate: monkey patch: write of C.run at a.py:12 may rebind run`。ほかに`__class__ assignment`・`attribute lookup hook`・`metaclass`・`decorator`）。メソッドの`self`、通常のclassがその場で生成したオブジェクト、型注釈付きの引数を通じた書き込みはインスタンスへの書き込みで、moduleやclassの属性のパッチとは見なしません。`setattr`／`delattr`は組み込み関数としてと、そのmodule自身の`builtins`からのimportを通じてだけ認識し、それ以外の別名は追いません。
  - `await`は中断し得る点の印です。`async def`をawaitせずに呼ぶとコルーチンを作るだけで本体は実行せず、ジェネレーター関数・ジェネレーター式・ラムダの本体もその場では描きません（ラムダは呼び出した位置で展開し、entryにも選べます）。`asyncio.create_task`／`gather`は正規のimport経由のときだけスケジュールとして示し、awaitした位置以外ではjoinを推定しません。`if`／`elif`はalt、`match`はcase別のalt、`while`・`for`・内包表記はloop、ループの`else`は別のopt、`and`／`or`・条件式はopt／altです。`try`と`with`／`async with`（ゲートを通した`__enter__`と逆順の`__exit__`）は区間を描いて以降を省略します。反射やフォールバックのある演算子は未解決です。
- `--analysis-timeout`は既定30秒で、対象ファイルの探索と読み込みも含みます。Java helperを期限付きで終了し、Go・C#・TypeScript・Kotlin・Pythonは協調的に期限を確認します。Goの型検査中やC#・TypeScript・Kotlin・Pythonの1ファイルのTree-sitter解析中は強制中断しません。
- 構文／型エラーがあってもentryが利用可能なら診断付きの図を出し終了コード3。entryが利用不能なら既存図を保持します。非対応構文は位置付きの警告・barrier・省略で示します。
- 既定出力は`sequence-diagram.puml`。共有output／renderer／相対パス規約は従来どおり。`diagrams.sequence`にentry・上限・Java release・解析期限を設定できます。class／package専用flag・layout・`--no-cache`・sequence差分は対応していません。

Java・Go・C#・TypeScript・Kotlin・Pythonの実行例、YAML、動的呼び出し・例外・channelの読み方は[シーケンス図の利用例](examples/sequence/README.md)を参照してください。全フラグは`umlgen sequence --help`で確認できます。

## 単一関数アクティビティ図

`activity`は、指定関数内の**分岐先・ループの接続先・終了先**をCFGとして描きます。低レベルの制御辺を失わないよう、PlantUMLの明示的なactivityノードとラベル付き接続を使います。入れ子のif／whileへ無理に変換せず、実行trace・値・到達可能性の証明とは区別します。

```bash
umlgen activity testdata/activity/go --language go \
  --function ProcessOrder --explain -o go-activity.puml
umlgen activity testdata/activity/java --language java \
  --function processOrder --format svg --renderer local -o java-activity.svg
```

- `--function`は一意な単純名・完全名・signature・`context::signature`。曖昧な指定では候補を表示して終了コード2にし、以前の図を保持します。
- if／else、式内の`&&`／`||`、ループのゼロ回・back edge・update、switch、fallthrough、break／continue、早期returnを扱います。Goのgoto／ラベルと組込みpanic、Javaのdo／while・ラベル・明示throw・三項演算にも対応します。呼び出しは単一関数内のactionで、呼び出し先へ展開しません。
- **未対応ノードは実行の終了ではなく、解析の境界です。** Goのdefer／recover・go・select・channel／iterator、Javaのtry／catch／finally／resource・synchronized・assert・switch式等は位置付きのterminal barrierと警告にし、そこから架空の正常継続辺を出しません。後続の構文ノードが非接続で残る場合もあります。
- 暗黙の例外／panic、初期化処理、スケジューリング、callee内部の実行は推定しません。関数リテラル／lambda／匿名classの本体を宣言位置で実行扱いにしません。
- 既定の`--max-nodes 500`にはentry／exitと合流ノードを含みます。超過は終了コード2で、途中までの図を成功出力せず既存図を保持します。必要なら明示的に上限を増やしてください。
- `--explain`は取得済みソースの位置・抜粋、ノードIDと種類、辺の接続先と種類、診断を表示します。描画時にソースを再読込しません。
- 構文／型エラーがあっても指定関数が利用可能なら部分図と診断を出して終了コード3。利用不能なら既存図を保持します。非対応警告だけなら終了コード0ですが、全経路の解析成功を意味しません。
- 解析境界はsequenceと共通です。Goは選択済みローカルソースのみ、Javaは**JDK 17以上**と信頼済みhelperを使い、対象コード・build・processor・依存downloadを実行しません。`--java-release`はJavaのみ、`--analysis-timeout`は既定30秒（Goは協調的な確認）です。
- 既定出力は`activity-diagram.puml`。共有output／renderer／exclude／設定相対パスに対応します。`--no-cache`・focus・layout・class／package／sequence専用flagとactivity差分は対応しません。

```yaml
diagrams:
  activity:
    function: processOrder
    max_nodes: 500
    java_release: 17
    analysis_timeout: 30s
```

CLI指定は設定より優先します。未知のnamespace／キーや型違いは設定エラーです。全フラグは`umlgen activity --help`で確認できます。

## 明示状態遷移図

`state`は、YAMLで明示した状態機械と、指定した型・フィールドのソース代入候補を照合します。**enumの列挙や変数名から、実行時の状態機械を自動復元する機能ではありません。**

```bash
umlgen state testdata/state/go --language go \
  --state-config testdata/state/go/machine.yaml --explain -o go-state.puml
umlgen state testdata/state/java --language java \
  --state-config testdata/state/java/machine.yaml \
  --format svg --renderer local -o java-state.svg
```

状態定義は通常の`.umlgen.yaml`とは別の、厳密な`version: 1` YAMLです。以下はGoのサンプルに対応します。Javaでは定数名を`NEW`／`OPEN`／`CLOSED`等の実ソースに合わせます。

```yaml
version: 1
type: Connection
field: state
initial: closed
states:
  - name: closed
    value: Closed
  - name: open
    value: Open
transitions:
  - from: closed
    to: open
    event: Open
    guard: connection accepted
    action: open transport
```

- 実線と初期マーカーは`configured`な宣言です。guard／actionは表示用文字列で、任意コード・シェル・条件式を評価しません。初期状態は必須で、Goのゼロ値やJavaの初期化から推定しません。
- 型は一意な単純名・完全名・`context::qualified-name`で選び、直接宣言されたフィールドを指定します。名前だけのフィールド照合はせず、別の型・隠されたフィールド・ローカル変数を混同しません。`--type`／`--state-field`で明示的に上書きできます。
- `states[].value`は任意です。指定すると、取得済みソースに束縛された定数／enum member／対応する観測literal・定数式へ、canonical ID→完全名→単純名→literal表記の順で対応付けます。Goは`go/types`の定数値を使用し、Javaは定数参照・literal・対応する括弧／単項式に限定します（一般の算術式は未知値として保持）。未知・曖昧な指定、同じ値への複数状態の束縛はエラーです。省略した状態は設定由来のままで、ソースの値を補いません。利用可能なselectorとkeyは`--explain`で確認できます。
- **破線は、直前状態が不明なソース代入候補です。** lexical guardが一致しても遷移元・event・同一実行インスタンスを証明しません。代入候補から全状態への辺を作ったり、設定の実線を自動追加したりしません。同じ代入先の候補は1本の破線に位置とCFG coverageを併記します。
- 実行時の値が不明なRHSは未対応付け候補として表示します。別関数・constructor・lambda・alias・並行更新や初期化の範囲も診断します。CFG上で非接続の代入や未対応barrier内の書込みを「実行された」としません。Goのcomposite initializerは候補を残しますが、専用の書込みノードがないため親のreturn／assignmentへ便宜的に対応付けません。
- `--max-nodes`は候補を含む**関数ごとのCFG**のhard capで既定500。class／package／sequence専用flag・layout・`--no-cache`・state差分は非対応です。複合／履歴／並行状態、時間制約、完全なライフサイクル検証も行いません。
- 定義の未知キー・型違い・未宣言状態・重複／矛盾した同一from／event／guardの遷移、型／フィールド／値の選択失敗、上限超過は終了コード2で既存図を保持します。定義ファイルの欠落・読み込み失敗は終了コード1です。解析可能な対象に構文／型エラーが残る場合は診断付きの図と終了コード3。画像失敗は従来どおり5で元のPlantUMLを残します（解析が不完全なら3を優先）。
- 既定出力は`state-diagram.puml`。JavaはJDK 17以上、Goは選択済みソースのみで、対象build・実行・processor・downloadなし。既存AST／宣言とCFGを共有し、別parse／二重compileはしません。Javaの同一完全名classが複数rootで競合する場合はjavac診断を維持し、不確かなフィールド束縛を作りません。

`.umlgen.yaml`の`diagrams.state`には`state_config`・`type`・`field`・`max_nodes`・`java_release`・`analysis_timeout`を設定できます。`state_config`は共有設定ファイルのディレクトリ基準、CLIで渡す`--state-config`は現在の作業ディレクトリ基準です。型／フィールドはCLI→`diagrams.state`→状態定義の順。既存output／renderer／exclude／期限の規約を維持します。設定と入力のSHA256、元ソースの位置・抜粋、CFG node IDとcoverageは`--explain`で辿れます。

## 明示コンポーネント図

`component`は、既存のpackage依存を**利用者が明示した境界**へ集約します。package名から責務・サービス・実行時通信・配置を推定する機能ではありません。Javaも構文解析のみでJDK不要です。

```bash
umlgen component testdata/package/go --language go \
  --boundary-config testdata/component/go/architecture.yaml --explain -o go-component.puml
umlgen component testdata/package/java --language java \
  --boundary-config testdata/component/java/architecture.yaml \
  --format svg --renderer local -o java-component.svg
umlgen component testdata/kotlin/compatibility/project --language kotlin \
  --boundary-config testdata/component/kotlin/architecture.yaml -o kotlin-component.puml
```

境界定義は共有設定とは別の、厳密な`version: 1` YAMLです。以下は独自プロジェクト用の例です。

```yaml
version: 1
components:
  - name: API
    match:
      - language: go
        package_prefix: example.test/app/api
        go_module: example.test/app
        source_root: ../src
    provides: [Orders]
    requires: [Storage]
  - name: Storage
    match:
      - language: go
        package_prefix: example.test/app/storage
        go_module: example.test/app
    provides: [Storage]
```

- 各selectorは必須`language: go|java|csharp|typescript|kotlin|python|jvm`と、1つ以上の制約を持ちます。行内はAND、同じcomponent内の複数行はOR。`package_prefix`はGo・TypeScriptの`/`・Java／C#／Kotlin／Pythonの`.`の区切り単位で一致し、`api`は`api2`を含みません。glob・正規表現ではありません。C#の`package_prefix`はnamespaceの接頭辞です。TypeScriptのpackage名は`shop/src/domain`のようなディレクトリpackageです（[TypeScript](#typescript)）。
- `go_module`は取得した`go.mod`のmoduleパスとの完全一致で、Go専用です。Java module・Maven／Gradle・`go.work`・依存ライブラリ一覧は解析しません。
- `source_root`は境界YAMLからの相対パスまたは絶対パスで、**解析文脈の物理rootとの完全一致**です。Goはmodule root（moduleなしはpackage directory）、Java／C#／Kotlinは選択targetのroot（単一ファイルなら親directory）。任意のサブdirectory配下を選ぶ条件ではありません。symlink・同一filesystem上の大小文字aliasを同じ物理rootとして扱い、空白・角括弧等は文字どおりのパスです。存在しない通常の将来rootは未使用診断になります。
- 複数componentに所属するpackageは終了コード2で旧図を保持します。境界YAMLの欠落・読み込み失敗は終了コード1、内容の不正は2です。先勝ち・最長prefix優先はありません。同じcomponentの複数selectorに一致することは許容します。未割当packageは文脈別の独立ノード、未使用境界は空ノードと診断で残します。外部packageをcomponentへ所属させません。
- component内依存は根拠を保持して自己矢印を描かず、境界間の辺には元package／型関係／importを保持します。`--dependency-source declared-types|imports|both`の既定は`both`。型関係レコード数とimport宣言数は別単位で、実行回数ではありません。`--external hide|show`の既定は`hide`で、非表示にしても元根拠は説明に残します。未解決／曖昧参照から架空の端点を作りません。
- `provides`／`requires`は表示用の明示契約です。**同名でもproviderへ自動接続しません。** ソースから公開API・呼び出し・配線を推定せず、設定値・コード・build tool・processor・scriptを実行しません。
- `--explain`は境界YAMLの位置／SHA256、Go moduleの取得根拠、元package ID・型関係・推定根拠・importの位置／hash／取得済みソース抜粋、内部／非表示依存、未割当・未使用・元の解析診断を表示します。部分的な解析失敗はファイルごと除外し、診断付きの図と終了コード3。全件失敗は旧図を保持します。未解決・外部非表示・解析失敗を「依存なし」の証拠にしません。
- 既定出力は`component-diagram.puml`。SVG／PNG・renderer・期限・exclude・`--no-cache`に対応します。focus／include／cycles／relations／layout・component差分は非対応。manifestの配置宣言は別の`deployment`コマンドで扱います。

共有`.umlgen.yaml`では次のように設定します。CLIが設定を上書きし、`boundary_config`は共有設定ファイルのdirectory基準、CLIの`--boundary-config`は現在directory基準です。

```yaml
diagrams:
  component:
    boundary_config: architecture.yaml
    dependency_source: both
    external: hide
```

## 宣言された配置図

`deployment`は、**manifestに宣言された希望構成**を描きます。実際の配置node・稼働replica・health・疎通・通信を観測する機能ではありません。ソース解析、Docker／kubectl／Helm／build tool／生成scriptの実行、クラスタ問い合わせは行いません。

```bash
umlgen deployment --manifest testdata/deployment/compose.yaml \
  --boundary-config testdata/deployment/architecture.yaml \
  --mapping-config testdata/deployment/compose-mapping.yaml \
  --explain --format svg --renderer local -o compose-deployment.svg

# このサンプルはselectorなしServiceを含むため、図を生成して終了コード3を返します。
umlgen deployment --manifest testdata/deployment/kubernetes.yaml \
  --boundary-config testdata/deployment/architecture.yaml \
  --mapping-config testdata/deployment/kubernetes-mapping.yaml \
  --explain --format png --renderer local -o kubernetes-deployment.png
```

### 対応する固定subset

- **Compose Specification:** 単一documentの`services`、宣言image、短縮／長形式のport、network所属と暗黙default、named volume mount、外部network／volume宣言、短縮／長形式`depends_on`の起動条件。`service_healthy`等は設定値で、health確認済みではありません。図へ取り込まない設定は[既知の制約](docs/limitations.md#deployment)を参照してください。
- **Kubernetes:** core `v1`のPod／Service／List、`apps/v1`のDeployment／StatefulSet／DaemonSet、`batch/v1`のJob。multi-documentとList内のresourceを読み、kind・宣言namespace・nameで分離します。同一identityの重複はエラー。省略namespaceの扱いは[既知の制約](docs/limitations.md#deployment)を参照してください。container／init／ephemeral containerのimage、明示されたdesired replicas、Service／node portを表示します。
- **Service selectorは候補だけ。** 非空selectorと、同じ宣言namespaceのPod／template labelsの一致だけを破線候補にします。名前の類似、namespace越し、未展開labelから接続を作りません。selectorなし／空／一致なしは端点不明、ExternalNameは宣言DNS aliasで、実endpoint・DNS解決・network通信の証明ではありません。
- `${...}`・template・未指定build出力・未対応image参照は未解決のままです。`.env`／`env_file`／include／別manifest／Dockerfileを勝手に読みません。`extends`・profiles・network_mode等の未対応構成を診断し、未評価の継承からdefault networkを推定しません。Compose／Kubernetesの完全schema検証ではなく、build・image存在・APIへの適用可否も保証しません。
- 環境変数・Secret／ConfigMapの値、labelsの値、raw YAML抜粋を保持・表示しません。manifest／mappingのYAML alias／merge key（`<<:`）／custom tag／重複keyは受理せず、構文・型エラーにも入力値を出しません。文字列以外のkeyは図に読み取るmappingだけで拒否し、ConfigMapの`data`等の解釈しない部分では受理します。`ports:`・`volumes:`・`replicas:`・`depends_on:`・`image:`・`namespace:`・`targetPort:`・`protocol:`等、すべての任意fieldの空値（null）は未指定として扱い、必須fieldのnullは拒否します。imageはliteral名／tagまたは64桁hexの`sha256` digestに対応し、他のdigest・credential風URL・未対応参照は安全なunknownにします。共有設定`.umlgen.yaml`の既存YAML merge・aliasは`diagrams.deployment`でも維持します。

### componentとの明示対応

対応は任意です。省略するとcomponent／sourceとartifactの対応は不明のままです。`--boundary-config`は[component境界定義](#明示コンポーネント図)から名前・位置・hashを読みますが、ソースを走査せず、`match`をmanifestへ適用しません。

`--mapping-config`には別の厳密な`version: 1` YAMLを指定します。mappingを指定する場合はboundaryも必要です。

```yaml
version: 1
bindings:
  - component: API
    target: {kind: compose-service, name: api}
  - component: Storage
    target: {kind: compose-service, name: storage}
```

Kubernetesではtargetを`{kind: Deployment, namespace: demo, name: api}`等とします。対応するkindは`compose-service`／Pod／Deployment／StatefulSet／DaemonSet／Job／Service。宣言済みcomponentと、取得済みmanifestの**完全一致するidentity**だけを結び、明示的な多対多対応は許容します。不明なcomponent／target・重複binding・未知keyはエラー。同名image／service／componentから自動対応せず、明示対応もsource→imageのbuild来歴を証明しません。未対応componentは空ノードと診断を残します。

### 設定・終了コード・説明

既定出力は`deployment-diagram.puml`。`--manifest-format auto|compose|kubernetes`、SVG／PNG、既存renderer・期限・title・quiet／verboseに対応します。位置引数によるproject走査、language／focus／include／exclude／cache／layout／差分flagは非対応です。入力は毎回、明示ファイルだけを取得します。

```yaml
diagrams:
  deployment:
    manifest: compose.yaml
    manifest_format: auto
    boundary_config: architecture.yaml
    mapping_config: deployment-mapping.yaml
```

設定内の各パスは共有設定ファイル基準、明示CLIパスは現在directory基準です。CLIが設定を上書きします。

- 正常0。未対応構成・未解決image／endpoint等は診断付き図と**終了コード3**。Secret／ConfigMapの意図的な値省略だけでは3にしません。
- 入力IO失敗1、構文・schema・重複identity・不明binding等は2で旧図を保持します。対応するtopologyが1件もない入力も2。出力失敗4、画像失敗5では生成済みPlantUMLと説明を残します。topologyが不完全で画像も失敗した場合は、画像失敗の警告を表示したうえで3を優先します。
- `--explain`はmanifest・boundary・mappingのSHA256、元document番号と行、各宣言・辺の種類と不確かさを表示します。機密値を含み得るraw snippetsは再読込・表示せず、端点不明や非対応箇所を「通信なし」の証拠にしません。

## 保存に追従するwatch

`watch`はJava／Go／C#／TypeScript／Kotlin／Pythonの**class／package図**を継続再生成します。既定はclass。既存の解析キャッシュ・設定・図別flagを再利用し、ソースや任意のhook／buildを実行しません。TypeScriptでは祖先の`package.json`・`tsconfig.json`の変更にも追従します（`extends`先の別名の設定ファイルは監視しません）。

```bash
# classは省略可能。設定変更・追加・削除・renameにも追従
umlgen watch ./src --language go -o diagrams/classes.puml

# package図と画像も監視。ローカル画像生成にはPlantUMLが必要
umlgen watch package ./src --language java --dependency-source both \
  --format svg --renderer local -o diagrams/packages.svg

# 大きなscopeではポーリング間隔を調整
umlgen watch class ./src --interval 1s --debounce 300ms --verbose
```

- **Ctrl+CまたはSIGTERMで終了**します（WindowsではconsoleのClose／logoff／shutdownもSIGTERM扱い）。進行中のrendererをキャンセルし、未公開stageを破棄して終了コード0で戻ります。通常のCLIと同じrenderer設定・期限・明示server送信規約を維持します。
- `--interval`は内容snapshotのポーリング間隔で既定`500ms`、正数。`--debounce`は最後の変更後の静穏期間で既定`250ms`、0以上。連続保存をまとめ、世代を並行実行しません。生成中の変更も次の観測で処理し、入力が変わっていない失敗を無限retryしません。
- 対象sourceの内容とファイル集合、共有設定ファイル（省略時`.umlgen.yaml`の新規作成も）、関係する`go.mod`とauto言語選択markerを監視します。同じmtimeを保った保存も内容hashで検知します。include／focusで非表示になる型も通常解析に必要なsourceなら対象です。exclude・Goのtest file除外は通常の規約を維持します。
- 設定は毎回再読込し、source範囲・output・renderer等の変更を適用します。新しい出力先へ成功図を公開しても、以前の出力先は勝手に削除しません。起動時は有効な設定と存在するtargetが必要ですが、空directoryは明示的な空図を生成できます。開始後の最後のsource削除やroot削除でも古い型を空図へ置き換えます。
- **完全成功した世代だけ公開**します。部分的なparse／読取失敗、設定エラー、画像失敗では、前回成功した`.puml`と画像を両方保持します。入力の修正で再開し、生成中に設定が壊れて同じ内容へ戻った場合も未公開世代を取りこぼしません。単発class／packageの部分図仕様は変更しません。未解決参照等の通常診断を解析成功と混同せず、図の限界は従来の説明に残します。
- 出力parent内の専用`.umlgen-watch-*` directoryで生成し、入力の再確認後に公開します。生成物・stage・非source拡張子のeditor一時ファイルは観測対象から外します。source／設定／moduleへの出力衝突は、未作成fileやparentのsymlink aliasも検査して拒否します。最終出力fileそのものがsymlink・directory等の場合も受理しません。
- 各fileの置換はatomicで、複数fileの途中失敗・キャンセルでは既に置換したfileを戻します。**同時readerに対する複数file一括のOS transactionではありません。** 新規fileはstageのumaskを、既存fileは現在のpermissionを維持します。
- Windowsの内容監視用読み取りは、読み取り中の入力の削除を妨げません。閲覧中の出力の置換がアクセス拒否になった場合は短時間だけ再試行し、置換できなければ失敗をstderrに記録します。
- `--quiet`は通常の更新通知を抑え、失敗はstderrへ残します。`--explain`・`--verbose`・`--no-cache`も通常どおり利用できます。watchの時間設定はCLI専用で、新しいYAML namespaceは追加しません。

変更がない回も、選択sourceの内容と関連metadataを読みます。大きなrepositoryでは対象／exclude／間隔を調整してください。Javaの構文解析はJDK不要ですが、画像はrenderer要件に従います。sequence／activity／state／component／deployment、Git diff、ブラウザ自動更新、任意commandの監視は対象外です（[既知の制約](docs/limitations.md#watch)）。`watch sequence`などの図種名は引数エラー（終了コード2）で、同名directoryを監視するには`./state`のように指定します。

## 解析キャッシュ

class／package／componentのJava／Go／C#／TypeScript／Kotlin／Python構文解析結果はOSのユーザーキャッシュ領域へ保存され、変更のない2回目以降の実行で再利用されます。キャッシュキーはファイル内容、umlgenバージョン、言語別解析スキーマだけで決まります。解析対象・exclude・出力先・表示設定は構文解析の結果に影響しないためキーに含めず、それらを変えた場合や`watch`でも同じエントリーを再利用します。componentの境界・module情報は実行ごとに現在の入力へ適用します。sequence／activity／stateはこのキャッシュを使用せず、取得した現在の入力から毎回意味解析します。

Goではpackage節などの構文情報だけを再利用し、packageパスは各実行で現在の`go.mod`とソースの配置から決定します。同じソースを別moduleへ置いた場合や、`go.mod`のmodule名・配置ディレクトリを変更した場合も、以前のpackageパスを引き継ぎません。`go.mod`はGitリポジトリのroot（Git管理外では解析対象のディレクトリ）より上は探さず、見つからなければpackage節の名前を使います。TypeScriptも同様に、packageとimport先のファイルは各実行で現在の`package.json`・`tsconfig.json`とファイル配置から決定します。解析スキーマが変わった場合、旧エントリーは自動的にmissになります。キャッシュのキーには拡張子も含めるため、同じ内容の`.ts`と`.tsx`は別々に解析します。

詳細ログではヒット数を確認できます。

```bash
umlgen class ./src --verbose
```

一時的にキャッシュを使わない場合：

```bash
umlgen class ./src --no-cache
```

すべてのumlgenキャッシュを削除する場合：

```bash
umlgen cache clean
```

`UMLGEN_CACHE_DIR`は絶対パスで指定します。相対パスの場合は作業ディレクトリ（解析対象のリポジトリ）内のキャッシュを使い得るため、キャッシュを使わずに解析します（`cache clean`はエラー）。

`cache clean`が削除するのは、キャッシュディレクトリ内の`java`／`go`にumlgenが作成したエントリーだけです。環境変数`UMLGEN_CACHE_DIR`で既存のディレクトリを指定した場合も、他のファイルやディレクトリは削除しません。キャッシュディレクトリ自体は、umlgenが作成し空になった場合だけ削除します。umlgenのキャッシュとして認識できないディレクトリでは、何も削除せずエラーを返します。

キャッシュはファイル単位で、package節・import宣言と位置・型／メンバー宣言・内容ハッシュを保持します。型を持たないJavaのpackage宣言ファイルやGoの関数ファイルも再利用し、複数型のimportを重複保存しません。ソース本文・AST・ソースファイルのパスは保存せず、ネットワーク通信も行いません。破損したエントリーは破棄して自動的に再解析します。

キャッシュは自動的に整理されます。ヒットしたエントリーは最終利用日時（ファイルの更新日時、1日単位）を記録し、約30日間使われていないエントリーはキャッシュを開く際に削除されます。この走査は言語ごとに1日1回までです。

言語別キャッシュディレクトリは新規作成時に`0700`を指定し、umaskによる制限を維持します。既存ディレクトリのアクセス権限は変更しません。ソースの絶対パス解決が失敗した場合は、空のパスを解析対象に混ぜず、探索エラーとして返します。

## 関係の種類と多重度

関係線を継承、実装、フィールド、引数、戻り値、上位型の型引数から選択できます。

```bash
umlgen class ./src \
  --relations inheritance,implementation,field \
  --show-relation-labels
```

利用できる値：

- `inheritance`
- `implementation`
- `field`
- `parameter`
- `return`
- `supertype-argument`
- `all`

`List<User>`、`User[]`、Goの`[]User`や`map[string]User`、Pythonの`list[User]`は`*`、`Optional<User>`、Pythonの`Optional[User]`や`User | None`は`0..1`として関係線へ出力されます。解析対象で宣言したコレクションの派生型（`class Coll<T> extends ArrayList<T>`）を使う`Coll<User>`も、`User`への関係は`*`、`Coll`への関係は`1`です。

多重度は型全体ではなく、参照ごとにその位置から決めます。既知のコレクション・Optional・ラッパーの内側は外側の`*`／`0..1`を引き継ぎますが、未知のジェネリック型は型引数ごとに中を調べます。Kotlinの`Pair<List<Item>, Int>`は`Item`が`*`、C#の`Task<Ok<IEnumerable<Item>>>`も`Item`が`*`です。TypeScriptの`Foo | Bar[]`は`Foo`が`1`・`Bar`が`*`、タプル`[Foo, Bar[]]`も同じです。C#のusingエイリアス（`Orders` = `List<Order>`）の展開と、コレクションを継承した独自型の型引数も、参照ごとに同じ規則で扱います。

`supertype-argument`は、上位型の型引数が解析対象の型を指すとき（C#の`class Handler : IHandler<Cmd>`、Java／TypeScriptの`class Repo extends Base<User>`、Kotlinの`class A : Base<Item>()`、Pythonの`class A(Base[Item])`や`Generic[Item]`）に`Cmd`・`User`・`Item`への依存（`..>`）を引く関係の種類です。ラベルは上位型の名前（`IHandler`）で、多重度はありません。継承・実装そのものの関係は変わりません。上位型の型引数が自分自身（`IEquatable<Self>`）を指す場合は描きません。`--explain`と関係差分レポートにも出ます。

自分自身の型を指すメンバー（`Command.commands []*Command`、`parent *Command`、`JsonObject.getAsJsonObject(): JsonObject`）は、UMLの自己関連として自分自身への関係線を引きます。多重度とラベルの規則は他の関係と同じです。継承・実装は対象外です。

メソッド自身の型パラメーターは、境界を各言語の表記のまま残してメソッド名の直後に表示します（`+create<T>(gson: Gson, type: TypeToken<T>): TypeAdapter<T>`、TypeScriptの`<T extends ObjectLiteral>`、Kotlinの`fun <T>`、Pythonのpep 695 `def f[T]`）。Goのメソッドは型パラメーターを持ちません。

### 関係線の根拠を確認する

`--explain`は、生成した関係線の種類・意味、解決先、根拠となった型・メンバー、ソースファイルと1始まりの宣言行番号に加え、宣言のソース抜粋と解析状況を標準出力へ表示します。Java／Go／C#／TypeScript／Kotlin／Pythonに対応し、通常の`.puml`や画像の内容は変更しません。Pythonの`self.x = Foo()`などからの推定属性は、注釈による宣言と区別して表示します。

```bash
# 図を生成しながら、関係線の理由も読む
umlgen class ./src --explain

# UserServiceが保持している型を、フィールド名と宣言位置から調べる
umlgen class ./src --focus UserService --direction out \
  --relations field --explain --quiet

# Goの埋め込みや、メソッド集合から推定したインターフェース実装を確認
umlgen class . --language go --explain

# 差分図に表示された関係線の理由を読む
umlgen diff main...HEAD --explain
```

たとえば`UserService`に`UserRepository`型の`repository`フィールドがある場合、`field`関係の説明にフィールド名・宣言された型・そのファイルと行番号が表示されます。オーバーロードなどで1本の関係線に複数の根拠がある場合は、すべての宣言位置を列挙します。

説明対象は`--focus`、`--direction`、`--relations`などで絞った後の図に合わせます。`--no-relations`や差分プレースホルダでは関係線と参照の診断を表示せず、解析範囲と解析失敗だけを表示します。`--hide-fields`や`--hide-methods`はメンバー表示のみの設定なので、図に残る関係線の根拠は説明されます。`--quiet`でも、明示的に要求した説明は出力します。

行番号は宣言の開始位置です。引数は各引数宣言、戻り値はメソッド宣言を指します。抜粋はその位置から最大3行で、宣言全体とは限りません。解析に渡した同じソースを使い、作業ツリーは`working tree`、コミット範囲の比較先は`Git head <commit>`、削除ファイルのGit比較元は`Git base`と表示します。表示時にファイルを読み直さず、本文を解析キャッシュへ保存しません。

Goの埋め込みはJavaのクラス継承と区別します。暗黙のインターフェース実装では、候補の型宣言に加え、一致した各メソッドのシグネチャと宣言位置・抜粋を示します。別ファイルや埋め込み由来のメソッドも対象です。ただし判定は構文ベースで、Goコンパイラーによる検証済みとは表示しません。

```bash
# 学習用fixtureで宣言と図の根拠を読み比べる
go run ./cmd/umlgen class testdata/java/compatibility/project --explain --quiet

# Goの暗黙実装を支えるメソッドを読む
go run ./cmd/umlgen class testdata/go/compatibility \
  --relations implementation --explain --quiet

# 型だけに絞ったとき、図の外の既知の型と未解決参照を区別する
go run ./cmd/umlgen class ./src --focus UserService --depth 0 --explain --quiet
```

解析状況は関係線とは別に読みます。

- `Analysis scope`: 対象パス、選択ファイル数、言語、include／exclude条件。対象外・外部依存のソースを網羅的に読んだとは主張しません。
- `Analysis failures`: 実際に読み込み・解析に失敗したファイルとエラー。一部失敗時も表示し、全件解析失敗時は従来どおり終了コード3のまま状況を読めます。
- `Unresolved references`: 解析した宣言から解決できなかった参照。型が存在しない、依存がない、外部ライブラリだから、といった原因を推測して断定しません。
- `Known references outside diagram`: 解析済みですが、パッケージ条件やfocusで図の外になった既知の型。未解決参照とは別です。

出力形式は人が読むためのテキストです。公開JSON APIや機械向けの安定した出力スキーマはまだ提供していません。

## Git差分からクラス図を生成

変更されたJava／Go／C#／TypeScript／Kotlin／Python型と、その周辺の型だけを生成します。

```bash
# 直前の状態との差分
umlgen diff HEAD~1

# mainブランチとのPR差分
umlgen diff main...HEAD --depth 2

# 関係ラベル付きのSVG
umlgen diff main...HEAD \
  --show-relation-labels \
  --format svg \
  --output docs/change-diagram.puml

# クラス関係の追加・削除・変更をテキストで報告
umlgen diff main...HEAD --report relationships --language go --explain
```

`--report relationships`は、2つのGitコミット間のクラス関係の追加・削除・根拠の変更・不確定を標準出力へテキストで出力します。作業ツリーは使わず、`--diagram`や画像・出力先・focus・探索系のflagとは併用できません。

差分図では追加を緑、変更を黄色、削除を赤で表示します。削除されたJava／Go／C#／TypeScript／Kotlin／PythonファイルもGit履歴から読み込んで図に含めます。TypeScriptの型はファイル単位で識別するため、別ファイルへ移動した型は削除と追加として表示します。デフォルト出力先は`change-diagram.puml`です。

単独リビジョン（`HEAD~1`など）は作業ツリーと比較し、未コミット・未追跡の変更も含めます。`A..B`／`A...B`は両端を固定したGitコミットから変更・型・周辺の型・Goモジュールを読み、チェックアウト中のブランチ・index・作業ツリー・未追跡ファイルは使いません。

大文字小文字を区別しないcheckout（Gitの`core.ignorecase`が有効。Windowsや既定のmacOS）では、対象パスや作業ディレクトリの表記がGitのパスと大文字小文字だけ異なっても、Gitの表記に合わせて照合します（class差分・package差分・関係レポート共通）。完全一致がなく、大文字小文字だけ異なるGitパスが複数ある対象はエラーです。

`package-info.java`のみの変更など、解析できた変更ファイルに表示可能な型がない場合は、プレースホルダ図を生成して終了コード0で成功します。変更ファイルを解析できず、表示可能な変更型がない場合は終了コード3です。

Gitの呼び出しでは、解析対象リポジトリの設定が指定するプログラムを実行しません。filesystem monitor（`core.fsmonitor`）とhookを無効にし、差分の取得では外部diff・textconvを使わず、不足オブジェクトの遅延取得（partial cloneのlazy fetch）と認証プロンプトも行いません。作業ツリーとの比較ではclean filter（`filter.<name>.clean`／`process`）を実行せず、ファイルの内容をそのまま比較します。そのため、Git LFSやgit-cryptなどのfilterを適用しているソースファイルは、内容が同じでも変更として扱われる場合があります。partial clone（`--filter=blob:none`など）では、比較に必要なオブジェクトを事前に取得してください（例: `git fetch --refetch --no-filter`、または通常のcloneを使用）。

差分図の詳しい使い方、精度、検出ルールについては[`docs/pr-diff.md`](docs/pr-diff.md)を参照してください。

### Pull Requestで自動生成

公開している再利用可能GitHub Actionsワークフローを利用すると、Pull Requestごとに差分図の`change-diagram.puml`とSVG、およびPRのhead commitから生成した全体図の`full-diagram.puml`とSVGを同じartifactへ保存できます。

```yaml
jobs:
  umlgen-diff:
    permissions:
      contents: read
    uses: Mino829/umlgen/.github/workflows/umlgen-pr-diff.yml@main
    with:
      source: src/main/java
```

`language`には`java`（既定）、`go`、`csharp`、`typescript`、`kotlin`、`python`、およびJavaとKotlinを一緒に解析する`jvm`（umlgen v0.10.0以降が必要）を指定できます。`main`のworkflowの既定CLI v0.11.0は全6言語に対応します。`@v0.11.0`でworkflowを固定する場合は、そのタグ内の既定CLIが旧版なので`umlgen-version: v0.11.0`も指定してください。既定以外のCLIを使うときは`umlgen-sha256`でLinuxアーカイブのSHA-256も固定できます。本運用ではワークフローの`@main`を完全なcommit SHAなどに固定してください。

導入方法、入力、Fork Pull Requestのセキュリティ上の注意は[`docs/github-actions.md`](docs/github-actions.md)を参照してください。

対応workflowでは、PR本文の`umlgen` blockから差分図の`--include`／`--relations`／`--depth`／`--direction`を指定できます。HTMLコメント内のblockは無視され、`body-filters: false`で本文フィルタを無効にできます。本文編集で再生成するには、callerの`pull_request.types`に`edited`も含めます。全体図には本文フィルタを適用しません。どちらの図も比較merge-baseの`.umlgen.yaml`を使い、設定ファイルの変更有無・適用引数・比較commit・本文hashをSummaryと`review-scope.json`に記録します。[構文・上限・失敗時の扱い](docs/github-actions.md#pr本文でレビュー範囲を指定する)を確認してください。

## 設定ファイル

設定のひな型を生成します。

```bash
umlgen init
```

生成される`.umlgen.yaml`：

```yaml
language: auto

source:
  - .

exclude:
  - src/test
  - target
  - build
  - generated

output:
  # Omit file for command-specific class/package/package-change/sequence/activity/state/component/deployment defaults.
  # file: diagrams/model.puml
  format: plantuml

visibility:
  public: true
  protected: true
  private: true
  package_private: true

members:
  fields: true
  methods: true

relations:
  inheritance: true
  implementation: true
  field_dependency: true
  parameter_dependency: true
  return_dependency: true
  supertype_argument_dependency: true

layout:
  package_grouping: flat
  direction: top-to-bottom
  skinparams: {}

renderer:
  type: auto
  server_url: ""
  timeout: 30s

diagrams:
  package:
    dependency_source: declared-types
    external: hide
    cycles: mark
  sequence:
    entry: ""
    max_call_depth: 3
    max_participants: 30
    max_messages: 200
    java_release: 17
    analysis_timeout: 30s
  activity:
    function: ""
    max_nodes: 500
    java_release: 17
    analysis_timeout: 30s
  state:
    state_config: ""
    type: ""
    field: ""
    max_nodes: 500
    java_release: 17
    analysis_timeout: 30s
  component:
    boundary_config: ""
    dependency_source: both
    external: hide
  deployment:
    manifest: ""
    manifest_format: auto
    boundary_config: ""
    mapping_config: ""
```

`language`は`auto`、`java`、`go`、`csharp`、`typescript`、`kotlin`、`python`、`jvm`（JavaとKotlinを一緒に解析）から選択できます。`auto`は対象ファイルと`go.mod`、`pom.xml`、Gradle設定、`*.csproj`／`*.sln`／`*.slnx`、`tsconfig.json`、`package.json`、`pyproject.toml`／`setup.py`／`setup.cfg`から判定します。プロジェクトマーカーは、通常ファイルだけをGitリポジトリのroot（Git管理外では解析対象のディレクトリ）まで探します。複数の言語が混在して判定できない場合は、`--language`または設定ファイルで明示してください。

優先順位は、コマンドライン、設定ファイル、デフォルト値の順です。設定ファイルはカレントディレクトリの`.umlgen.yaml`で、`--config`を指定した場合はそのファイルだけを読みます（`.umlgen.yaml`とは併用しません）。`--config`で指定したファイルが存在しない場合はエラーです。コマンドラインで明示した値は空文字でも設定より優先します（例: `--language ""`は`auto`）。`--format`、`--language`、`--renderer`は前後の空白と大文字・小文字を区別しません。全コマンドとwatchで同じ規則と同じエラー文を使います。

`sequence`・`activity`・`state`・`component`・`deployment`の必須入力は、フラグの代わりに設定ファイルでも指定できます。対応するYAMLキーは各コマンドの`--help`で確認できます。

### 自動で読み込まれた設定ファイルの扱い

カレントディレクトリの`.umlgen.yaml`は、`--config`を指定しなくても自動で読み込まれます。cloneしただけのリポジトリなど、内容を確認していない設定ファイルがそのまま使われる可能性があるため、自動で読み込まれた設定には次の制限があります。`--config`で指定した設定ファイル（`--config .umlgen.yaml`を含む）はユーザーが選んだものとして扱い、制限しません。

自動で読み込む設定ファイルは16 MiB以下の通常ファイルに限ります。シンボリックリンクの場合は、同じGitリポジトリ内（Git管理外ではカレントディレクトリ内）のファイルを指している必要があります。

- **パスはリポジトリ内に限定します。** `source`、`output.file`、`diagrams.state.state_config`、`diagrams.component.boundary_config`、`diagrams.deployment.manifest`／`boundary_config`／`mapping_config`は、既存のシンボリックリンクを解決した結果が、設定ファイルを含むGitリポジトリのroot（`.git`のある最も近い親ディレクトリ。Git管理外では設定ファイルのディレクトリ）の配下でなければなりません。外を指す場合は、キー名を示して終了コード2で終了し、何も読み書きしません。リポジトリ内のサブディレクトリに置いた`.umlgen.yaml`から`../docs/x.puml`のようにリポジトリ内の別の場所を指すことはできます。
- この検査は実行するコマンドが使わないキーにも適用します。コマンドラインで指定した値（対象パス、`-o`、`--state-config`、`--boundary-config`、`--manifest`、`--mapping-config`）は制限せず、その指定が置き換える設定値は検査しません。リポジトリ外のパスを使うには、コマンドラインで指定するか、`--config .umlgen.yaml`で設定ファイルを明示します。
- **`renderer.type: server`は自動では使いません。** 自動で読み込まれた設定で`server`を選ぶには、`--renderer server`（設定の`server_url`を使用可能）を指定するか、`--config`で設定ファイルを明示します。`--server-url`だけではserverレンダラーを使う許可にはなりません。明示しない場合は終了コード2で終了し、図を送信しません。

## SVG／PNG出力

SVG・PNG出力にはPlantUMLレンダラーが必要です。デフォルトでは`plantuml`コマンドを探し、見つからなければ`PLANTUML_JAR`を使います。`renderer`を`server`に設定した場合のみ、生成済みPlantUMLをPlantUML Serverへ送信します。機密な型名・package名等を含み得ます。送信時は送信先のscheme・ホストを表示します（`--quiet`を除く）。

ローカルの`plantuml`コマンドと`PLANTUML_JAR`は、PlantUMLのセキュリティプロファイルを`SANDBOX`にして実行します（環境変数`PLANTUML_SECURITY_PROFILE=SANDBOX`）。umlgenが生成する図はファイルのincludeやURLの取得を使わないため、class／package／sequence／activity／state／component／deploymentの各図は従来どおりSVG／PNGへ描画できます。`PLANTUML_SECURITY_PROFILE`を自分で設定している場合は、その値をそのまま使います。`.puml`は絶対パスでPlantUMLへ渡すため、`-`で始まる出力ファイル名がPlantUMLのオプションとして解釈されることはありません。PlantUMLは作業ディレクトリではなく空の一時ディレクトリで起動するため、`JAVA_TOOL_OPTIONS`などに相対パスがあっても解析対象のリポジトリ内から読み込むことはありません。

macOS：

```bash
brew install plantuml
umlgen class ./src --format svg
umlgen class ./src --format png
```

または`PLANTUML_JAR`へ`plantuml.jar`の絶対パスを設定できます（相対パスは作業ディレクトリのJARを実行し得るため拒否します）。画像生成に失敗した場合も、元の`.puml`と前回の画像は残ります。画像を置き換えるときは、既存ファイルのアクセス権限を維持します。画像はリンク先へ書かず、画像のパスにあるファイルそのものを置き換えるため、そのパスがシンボリックリンクならリンクが画像のファイルに置き換わり、リンク先は更新されません。

### レンダラー設定

`.umlgen.yaml`でレンダラーとタイムアウトを指定できます。

```yaml
renderer:
  type: auto       # auto, local, jar, server
  server_url: ""   # server使用時のみ（生成済みPlantUMLを外部送信）
  timeout: 30s
```

`--renderer`、`--server-url`、`--render-timeout`フラグでも上書きできます。不明なrenderer、`server_url`の無い`server`、`http`／`https`以外のschemeやホスト名の無い`server_url`は、`.puml`を書く前に全コマンドで終了コード2として拒否します。カレントディレクトリから自動で読み込まれた`.umlgen.yaml`の`type: server`は、[コマンドラインで明示しない限り使いません](#自動で読み込まれた設定ファイルの扱い)。

既定は30秒です。`--render-timeout=0`またはYAMLの`timeout: 0s`を明示すると描画の期限を無効にしますが、watchのCtrl+Cなど呼び出し元からのキャンセルは有効です。負の値は引数・設定エラーとして拒否します。`0s`は無期限なので、応答しないレンダラーに対しては外部キャンセルが必要です。

Server方式の画像本文は最大32MiBです。宣言されたContent-Lengthと、長さ不明／chunkedな応答の実読取の両方を検査し、上限超過は終了コード5にします。エラー応答の本文は最大8KiBを診断へ含め、切り詰めたことを表示します。画像は同じ出力directory内でstage後に置換するため、超過・中断・空応答では前回成功した画像と元の`.puml`を保持し、失敗したstageを残しません。新規画像は一時ファイルの制限された権限を使い、既存画像の置換では現在の権限を維持します。

Serverへのリクエストはリダイレクトをたどりません。3xx応答は終了コード5のレンダリング失敗になるため、`server_url`には`http`から`https`への転送後など最終的なURLを設定してください。応答は内容を検査し、PNGはPNGシグネチャ、SVGは（XML宣言・コメントに続く）`svg`ルート要素で始まる場合だけ保存します。HTMLのエラーページなど画像でない応答は保存せず、終了コード5にします。接続エラーやサーバーの診断には、図をエンコードしたリクエストURLを表示しません。

タイムアウト時や空（0バイト）の画像が返された場合は、レンダリング失敗（終了コード5）として扱い、元の`.puml`を保持します。ローカル／JARレンダラーでは、コマンド終了後も子プロセスが標準出力・標準エラーを開いたままの場合、パイプの待機を最大100msで打ち切ります。子孫プロセス全体の終了は保証しません。

## 開発

```bash
make test
make bench
make vet
make build
```

Tree-sitterを使用するため、ビルドにはCGoとCコンパイラが必要です。リリース用バイナリは各OSのGitHub Actionsランナー上でネイティブビルドされます。

CI・CodeQL・リリースビルドではGo 1.26.11を使用します。`crypto/x509`の脆弱性[GO-2026-6809](https://pkg.go.dev/vuln/GO-2026-6809)の修正版で、CIの`govulncheck`による検査を継続します。

ベンチマークの構成と参考結果は[`docs/performance.md`](docs/performance.md)に記録しています。

タグをpushすると、macOS（Apple Silicon／Intel）、Linux amd64、Windows amd64向けのアーカイブとSHA-256チェックサムがGitHub Releasesへ自動公開されます。

```bash
git tag v0.2.0
git push origin v0.2.0
```

## 終了コード

| コード | 意味 |
| ---: | --- |
| 0 | 正常終了 |
| 1 | 一般エラー、対象エラー、または入力・定義ファイルの読み込みエラー |
| 2 | CLI引数または設定内容のエラー |
| 3 | 解析の失敗または不完全な解析（ソースファイルの解析失敗、関係レポートでの曖昧な型、構成を解決しきれないdeployment manifestなど）。部分的な図・レポートを出力する場合と、新しい出力を何も書かない場合がある。SVG／PNGレンダリングも失敗した場合は警告を表示して3を優先 |
| 4 | 出力エラー |
| 5 | SVG／PNGレンダリングエラー（`.puml`は保持） |

終了コード・フラグ・設定キーなど、互換性を約束する範囲は[互換性ポリシーとCLI仕様](docs/compatibility.md)にまとめています。

## 現在の解析範囲

言語ごと・図ごとの未対応と制約は[既知の制約](docs/limitations.md)にまとめています。

### 言語と図の対応表

`--language`ごとに生成できる図です（✓は対応、—は未対応）。リリース前のE2Eスモーク（`scripts/e2e-smoke.py`）はこの表を読み、ビルドしたバイナリで全組み合わせを実行します。表と実装がずれるとスモークが失敗します。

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

### Java

Javaの宣言構文はTree-sitterの構文木から取得します。特定のフレームワークやビルドツールに依存せず、一般的なJavaソースからクラス図を生成することを基本方針としています。明示的import、ワイルドカードimport、同一パッケージ、入れ子型（解析した親型から継承した入れ子型を含む）を使ってプロジェクト内の型を解決します。package図では、解析したpackageのワイルドカードimportが提供するpublicな型は、解析対象外のワイルドカードimport（`java.util.*`など）が並んでいても曖昧にしません。同じ単純名を2つのワイルドカードimportが提供すると、その名前の使用はコンパイルエラーになるためです。

annotation宣言とその要素、enum定数、record、generic型パラメーター、abstract／final／sealed／non-sealed型、static／abstractメンバーを図へ反映します。generic型やwildcard型に含まれるプロジェクト内の型も、解決できる範囲で関係へ反映します。

型・メソッド・コンストラクターで宣言された型パラメーターは、そのスコープ内で同名の実型へ解決せず、未解決参照にも数えません。非staticな入れ子型は外側のパラメーターを引き継ぎ、static／暗黙staticな入れ子型とは区別します。実際の型引数や完全修飾名の参照は従来どおり解決対象です。境界の完全な型検査・型引数の代入を行うものではありません。

構文エラーのあるファイルは警告してスキップし、解析できるファイルから図を生成します。すべてのJavaファイルを解析できなかった場合は終了コード3で終了します。

意味解析の対象外の要素は[既知の制約](docs/limitations.md#java)を参照してください。

互換性は、Maven／Gradleで一般的な`src/main/java`構成を模した複数モジュールfixtureと、生成PlantUMLのgolden testで継続的に確認します。

### Go

Goの宣言構文は標準ライブラリの`go/parser`から取得します。`go.mod`のmodule path、package、import aliasを使ってプロジェクト内の型を解決します。

- structは`<<struct>>`付きのclassとして表示する
- 解析対象の型の埋め込みは継承関係として表示する。structに埋め込んだ外部型やinterfaceに埋め込んだ外部interfaceは、`{embedded} http.FileSystem`や`{embedded} io.Reader`のようなメンバー行になり、`--explain`では未解決の参照として表示する
- interfaceの型集合を指定する要素（`~int | ~float64`などのunion、`~int`などの近似型、interfaceではない型、`comparable`）は、継承関係ではなく`{constraint} ~int | ~float64`のようなメンバー行として表示する。型名がinterfaceかどうかの判定は解析対象内の型と組み込み型に限る
- 名前のない引数は型だけを表示する。`_`は引数名としてそのまま表示する
- プロジェクト内interfaceのmethod setを満たすstructを実装関係として表示する。シグネチャの型名は各ファイルのimportを使って完全修飾名で比較し、`any`と`interface{}`は同じ型として扱う。型名の解決が曖昧な場合は推定しない
- slice、array、mapと可変長引数（`...T`）を多重度`*`として表示する
- `_test.go`と`vendor`、Goのツールチェーンが無視する`testdata`と`_`・`.`で始まるディレクトリ・ファイルはデフォルトの解析対象から除外する
- パッケージ名がimport pathの末尾と違っても（`example.com/m/v2`の`package m`、`…/go-client`の`package client`）、解析したpackageの宣言名でimportを解決する
- 関数型のフィールド（`onClose func(code int) error`）はメソッドではなくフィールドとして表示する。関数型の引数名・結果名、無名structのフィールド名・タグ、interface literalのメソッド名、配列の長さは型への参照として扱わない
- `go.mod`の引用符付きmodule path（`module "example.com/m"`）も解釈する
- receiver methodが型宣言とは別ファイルにあっても統合する
- `type X = ...`はaliasの構文情報として保持するが、独立したclassや偽の`value`フィールドとして図へ出さない。`type X string`などの名前付き定義型は従来の表現を維持する
- 型パラメーターはJavaと同じく山括弧で型名に付けて表示する（`type Pair[K comparable, V int | string]`は`Pair<K comparable, V int | string>`）
- 型宣言とreceiverで宣言した型パラメーターを区別し、`Box[T]`のメソッドが`Box[U]`をreceiverに使っても、`U`を同名の実型へ結び付けない
- aliasの展開・alias経由のメソッド転送は行わないため、aliasを使った参照は関係線にならない。解析したソースで宣言したaliasへの参照は、`--explain`では未解決ではなく「Type alias references」に分けて表示し、package図ではaliasを宣言したpackageへの依存として数える。宣言未取得のreceiverだけの部分解析と、既知のaliasへのreceiverは混同しない

Goの意味解析の対象外の要素は[既知の制約](docs/limitations.md#go)を参照してください。

互換性は、複数package、import、embedding、暗黙interface実装を含むGo fixtureで継続的に確認します。

### C#

C#の宣言構文は公式Tree-sitter C#文法の構文木から取得します（`--language csharp`、拡張子`.cs`）。名前解決には後述のMSBuildのリテラル設定も使いますが、インストール済みの.NET SDK、NuGetパッケージ、参照アセンブリは読まず、ビルドも実行しません。`auto`では`.cs`ファイル、または`*.csproj`／`*.sln`／`*.slnx`からC#を判定します。

- class／struct／interface／enumに加え、recordを`<<record>>`、record structを`<<record,struct>>`、static classを`<<static>>`、delegateを`Invoke`メソッドを持つ`<<delegate>>`のclassとして表示する。`sealed`は`<<sealed>>`、`abstract`は抽象classとして表示する
- フィールドに加え、プロパティ・イベントをフィールドとして表示する。positional record・class・structのプライマリコンストラクターを表示し、positional recordの引数はpublicプロパティとしても表示する。メソッド・コンストラクター・演算子・変換演算子・インデクサー（`this`）を表示し、明示的インターフェース実装は`IDisposable.Dispose`のように表示する
- C# 14の`extension`ブロックのメンバーは、囲むstatic classのメンバーとして表示し、受け手（`extension(Widget w)`の`w: Widget`）を各メンバーの先頭の引数として記録する。拡張プロパティはインデクサーと同じく引数を持つメソッドとして表示する。演算子は被演算子に受け手の型を含むため、受け手を追加しない
- アクセス修飾子のない型はnamespace直下で`internal`（`~`）、入れ子で`private`、interface内で`public`。`protected internal`／`private protected`は`protected`として表示する
- 型・メソッドの型パラメーターは同名の実型へ解決しない。入れ子型は外側の型パラメーターを引き継ぐ。`in`／`out`の変性は型名に表示する。型パラメーターの制約（C# 13の`allows ref struct`を含む）は表示しない
- `partial`型は複数ファイルにまたがっても1つの型に統合する。各メンバーと基底型は宣言したファイル・行を根拠として保持する。`partial`でない同名の宣言は統合しない。`#if`の各分岐の同名の型や、別ファイルの同名の`file`型は、関係レポート（`--report relationships`）でも重複宣言のエラーにせず、同じ名前の型の関係として比較する。`file`型は宣言したファイルの中からだけ参照先にし、そこでは`file`でない同名の型より優先する。class図・package図で別ファイルの型と結ばない
- `partial`メソッド・プロパティ・インデクサーの宣言と実装を対応付けられる場合は、宣言を根拠に1回だけ表示する。片方だけ解析したメンバーと別シグネチャのオーバーロードは残す
- 型パラメーターの数だけが違う同名の型（`Result`と`Result<T>`）は別の型として扱い、参照は型引数の数で解決する。`--explain`や関係レポートでは.NETのメタデータ名と同じく``Demo.Result`1``のように型パラメーター数を付けて表示する。ジェネリック型の入れ子型への参照`Tree<int>.Node`は入れ子型`Tree.Node`へ解決し、同名の別の型へは結ばない
- file-scoped namespace（`namespace Shop.Domain;`）とブロックnamespace（入れ子を含む）をpackageとして扱う。1ファイルに複数のnamespaceがあれば、package図ではnamespaceごとに分けて数える
- 型名は、自身と外側の型の入れ子型、内側から外側へのnamespace、そのnamespace宣言内の`using X;`（namespace）・`using static X.Y;`（入れ子型）・`using A = X.Y;`（alias）の順に解決する。usingは宣言したnamespace宣言の範囲だけに適用する。同じ段階の複数のusingで候補が複数あれば曖昧として関係線を引かない。aliasが型引数を持つ型（`using Orders = List<Order>;`）を指す場合、型引数への関係・package依存と多重度は対象の型を直接書いた場合と同じに扱い、package図ではalias宣言も型引数のnamespaceへのimportの根拠にする
- `global using`は、同じプロジェクトの解析対象ファイルすべてに適用する。ファイルは、最も近い祖先ディレクトリにある`*.csproj`のプロジェクトに属し、見つからないファイル同士は1つのコンパイル単位として扱う。リテラルパスの`<Compile Include>`（ワイルドカードは対象外）で取り込まれたファイルには、取り込み先すべてのソース内およびプロジェクト設定由来のglobal usingも適用する。解析対象のファイル自体は増やさない。package図ではこれらのusingをimportの根拠にせず、それで解決した型参照だけを依存にする
- プロジェクトの探索は対象を含むGitリポジトリのルート、リポジトリ外では指定した対象ディレクトリまで。その範囲で祖先の`Directory.Build.props`（外側から内側）、`.csproj`、祖先の`Directory.Build.targets`（外側から内側）の順で設定を読む。Git差分では各コミットの設定を使い、watchやソースキャッシュを使った再実行でも設定の変更を反映する
- `ImplicitUsings`が`enable`または`true`なら、`Microsoft.NET.Sdk`、`.Web`、`.Worker`、`.Razor`、`.BlazorWebAssembly`の既定名前空間を適用する。未知のSDKには基本の既定名前空間だけを適用する。`<Using Include="X">`（`Alias`／`Static`指定可）でglobal usingを追加し、`<Using Remove="X">`でプロジェクト設定由来のusingを除く。MSBuildの評価は行わず、インポートは解決しない。解析対象ファイルが属するプロジェクト（props／targetsを含む）で、対応する設定を`Condition`や`$(...)`のために無視した場合は警告する
- `alias::Name`（エイリアス修飾名）の`alias`はusing aliasとしてだけ解決し、同名の型やnamespaceには結ばない
- base listの先頭は基底classかinterfaceのどちらかです。解析したinterface宣言に解決した場合だけ実装関係、それ以外は継承関係として扱い、`I`接頭辞では判定しない。2番目以降はinterfaceとして実装関係、structの基底はすべて実装関係、interfaceの基底は継承関係として表示する。enumの基底型（`: byte`）は関係にしない
- `T?`と`Nullable<T>`を多重度`0..1`、配列（`T[]`・`T[,]`）、`List<T>`・`IEnumerable<T>`・`IReadOnlyList<T>`・`Dictionary<K, V>`・`HashSet<T>`などのコレクションを多重度`*`として表示する。`List<T>?`は`*`のまま。`Task<T>`・`ValueTask<T>`は中の`T`の多重度（`Task<IEnumerable<T>>`は`*`）、EF Coreの`DbSet<T>`は`*`
- 名前付きタプル要素は`(Count: int, Last: Item)`のように表示し、関係や多重度には影響しない。引数の修飾子`out`・`ref`・`in`・`params`・`this`・`scoped`は`out item: Item`のように引数名の前に表示し、関係や多重度には影響しない。`global::`修飾は型表記から除く
- 生成コードの`*.g.cs`・`*.g.i.cs`・`*.Designer.cs`・`*.AssemblyInfo.cs`・`*.AssemblyAttributes.cs`は既定で解析対象から除外する。`bin`・`obj`は既定の除外ディレクトリではないため、対象に含まれる場合は`--exclude bin --exclude obj`を指定する

ビルド設定に依存する`extern alias`と`#if`／`#elif`／`#else`は適用せず、診断として残します。扱いの詳細は[既知の制約](docs/limitations.md#c)を参照してください。

C#の`sequence`では、`--entry Shop.Checkout.PlaceOrder`のように完全名を指定できます。オーバーロードは`--entry 'Shop.Checkout.Overloaded(int)'`のように引数型を指定し、ジェネリック型名は型パラメーター数を付けます（例: ``--entry 'Shop.Box`1.Get'``）。コンストラクターは`Shop.Derived.ctor`、プロパティのアクセサーは`Shop.Order.Total.get`／`Shop.Order.Total.set`のように指定します。

`sequence`はソースルートまでの最も近い`.csproj`のプロジェクトと、そこからリテラルパスの`<ProjectReference>`で（推移的に）参照するプロジェクトの宣言で呼び出しを解決します。参照していないプロジェクトの型は、ソースを選択していても外部として扱うため、同じ名前の型を誤って結合しません。参照先の2つのプロジェクトが同じ名前の型を宣言する場合は未解決のままにします。`global using`・`ImplicitUsings`・`<Using>`は、宣言側・呼び出し側それぞれのプロジェクトの設定で解決します。`--explain`では、別プロジェクトの宣言に結合した呼び出しに参照先プロジェクトを示します。`Condition`付きや`$(...)`を含むパスの`<ProjectReference>`は評価せず、警告として報告します。`activity`／`state`はC#に未対応です（終了コード2）。

class／package／componentの宣言解析の限界は[既知の制約](docs/limitations.md#c)を参照してください。

互換性は、partial型、複数namespaceファイル、using alias／static、record struct、global usingを含むC# fixture（`testdata/csharp/compatibility`）のclass図・package図goldenで継続的に確認します。

### TypeScript

TypeScriptの宣言構文はTree-sitterのTypeScript／TSX文法（`.ts`／`.tsx`）から取得します。TypeScriptのコンパイラー・Node.js・`node_modules`は使わず、プロジェクトのbuildやscriptも実行しません。

- `.d.ts`（宣言ファイル）と`.test.ts`／`.spec.ts`／`.test.tsx`／`.spec.tsx`はGoの`_test.go`と同じくデフォルトの解析対象から除外する。明示したファイルも解析しない
- packageは**ディレクトリ**。最も近い祖先の`package.json`または`tsconfig.json`があるディレクトリをrootとし、`package.json`の`name`（なければrootのディレクトリ名）に相対ディレクトリを続けた名前にする（例: `shop/src/domain`）。どちらもなければファイルのディレクトリをrootとする。祖先の探索は対象を含むGitリポジトリのroot（リポジトリ外では指定した対象ディレクトリ）で止まり、それより上の`package.json`・`tsconfig.json`やディレクトリ名は使わない（Git差分と同じ規則。モノレポでサブディレクトリを対象にしても、リポジトリrootまでのマーカーは使う）。Gitリポジトリ外でプロジェクトの一部だけを対象にするとpackage名が変わるため、その場合はマーカーのあるディレクトリを対象にして`--include`で絞り込む。`--include`／`--exclude`、package図の`--focus`、componentの`package_prefix`はこのpackage名を使う
- TypeScriptではファイルがmoduleなので、型の完全修飾名はファイルを含む（`shop/src/domain/order.Order`）。同じディレクトリの別ファイルにある同名の型（各コンポーネントの`Props`など）も区別する
- class、abstract class、interface、enum（`const enum`を含む）、namespace内の宣言（`Outer.Inner.Type`と表示）、`declare class`を図にする
- フィールド（constructorの`private`／`public`／`protected`／`readonly`付き引数プロパティと、`accessor`／`static accessor`／`abstract accessor`のプロパティと、`accessor`という名前のフィールド・メソッドを含む）、メソッド、getter／setter、constructor、static、abstract、可視性（`#private`は`-`）、generic型パラメーター（`<in out T>`のような分散アノテーションを含む）を反映する。overloadは宣言したシグネチャを表示し、実装シグネチャは省略する
- `extends`は継承、`implements`は実装、interfaceの`extends`は継承として表示する。**構造的に互換なだけのclassから実装関係は推定しない**（明示した`implements`のみ）
- 文字列リテラルやobject型のプロパティ名、関数型の引数名（`(http: T) => void`の`http`）、タプルのラベル、mapped型のキー（`[P in keyof T]`の`P`）、型述語の引数名（`x is T`の`x`）は型への関係に含めない。テンプレートリテラル型では `${...}` 内の型参照だけを使う
- `T[]`・`Array<T>`・`ReadonlyArray<T>`・`Set`・`Map`・`Record`などは多重度`*`、`Promise<T>`は中の`T`の多重度、`T | undefined`・`T | null`と省略可能なプロパティ・引数（`name?: T`は`T | undefined`と表示）は`0..1`
- importは相対パス（`./x`、`../y`、`.ts`／`.tsx`／`index.ts`の補完、`./x.js`のような`.js`表記）と、`tsconfig.json`の`baseUrl`／`paths`（`extends`はリポジトリ内のパス指定だけをたどる。リポジトリ外では指定した対象ディレクトリ内だけ。symlinkの設定ファイルや、symlinkのディレクトリを経由して対象・リポジトリの外に出る設定ファイルは読まない）で解決する。`paths`の置換先にファイルが無いimportは、`baseUrl`、次にpackageとして扱う。相互に`export *`し合う循環したmoduleは、循環内の名前を互いにexportするものとして解決する
- package名のimport（`@scope/pkg`、`@scope/pkg/sub`）は、リポジトリ（リポジトリ外では指定した対象ディレクトリ）内の`package.json`の`name`と一致すれば、そのworkspace packageのファイルへ解決する。`node_modules`・`.git`などのツール用ディレクトリと、既定で除外するビルド出力（`build`・`out`・`target`）の`package.json`は使わず、同じ名前の`package.json`が複数あれば解決しない。入口はtscと同じく`exports`（条件はキーの順に`types`・`import`・`require`・`node`・`default`と、import元の`tsconfig.json`の`customConditions`）、なければ`types`／`typings`・`main`・`index`。入口がリポジトリに無いビルド出力（`dist/index.d.ts`など）なら、そのpackageの`tsconfig.json`の`outDir`／`declarationDir`から`rootDir`（なければ`include`の共通ディレクトリ）の対応するソースへ戻す。それ以外のpackage名（`react`など）は外部とし、`node_modules`は読まない
- default／named／namespace import、`import x = require()`、`export { X } from`・`export * from`・`export * as ns from`（`export type * from`・`export type * as ns from`を含む）による再export（barrel）、`export default`、`export { A as B }`をたどって参照先の宣言を特定する。複数の`export *`が同名を公開する曖昧な場合は解決しない。exportした`namespace`（`export namespace NS`、`export { NS }`）はimport先で`NS.Inner`・`NS.Deep.D`のようなドット付き参照も解決する。enumの値の型（`ActionType.Add`）はそのenumへの関係にする
- 型名は内側のnamespaceから外側へ、各段の宣言・aliasをimportより先に探して解決する
- `type X = Y`（`Y`が型名だけの単純なalias）は`Y`へ解決する。aliasそのものとobject型・union型などのaliasは図に出さない。object型・union型などのaliasへの参照は、`--explain`では未解決ではなく「Type alias references」に分けて表示し、package図ではaliasを宣言したpackageへの依存として数える
- プロパティ自体に型注釈がなく、初期値がアロー関数または関数式なら、可視性・`static`・`readonly`を引き継いでメソッドとして表示する。引数と戻り値には明示された型注釈だけを使い、注釈のない引数は名前だけを表示し、注釈のない戻り値は省略する。その他の型注釈のないプロパティは型なしで表示し、初期値から型を推論しない
- `readonly`のメンバー（プロパティ、パラメータプロパティ、indexシグネチャ、メソッドとして表示する関数値のプロパティ）は`readonly`を前に付けて表示する
- classとinterfaceのindexシグネチャ（`[k: string]: Foo`）は多重度`*`の`field`関係にする。interfaceのcall・constructシグネチャ（`(x: number): Bar`、`new(s: string): Baz`）はメソッドと同様に`parameter`・`return`関係にする
- 型の表示からコメントを除く。省略可能な関数型は`((x: T) => U) | undefined`と表示し、戻り値ではなくメンバー自体が省略可能であることを示す。`Props["kind"]`などのインデックスアクセス型は表示するが、評価せず、型の関係や宣言型に基づくpackage依存も作らない

TypeScriptの`sequence`では、`--entry Checkout.placeOrder`のようにモジュール内のパスを指定できます。完全名は`seqshop/checkout.Checkout.placeOrder`のようにpackageのディレクトリとファイル名を前に付け、引数型付きのsignature（`'seqshop/checkout.Checkout.placeOrder(Order,boolean)'`）も指定できます。書式と解析境界は[静的シーケンス図](#静的シーケンス図)を参照してください。`activity`／`state`はTypeScriptに未対応です（終了コード2）。

class／package／componentの宣言解析の対象外の要素は[既知の制約](docs/limitations.md#typescript)を参照してください。

互換性は、tsconfigの`paths`／`extends`、barrel、default export、namespace import、alias、TSXを含むTypeScript fixtureとgolden testで継続的に確認します。

### Kotlin

Kotlinの宣言構文は[fwcd/tree-sitter-kotlin](https://github.com/fwcd/tree-sitter-kotlin)の構文木から取得します。Kotlinコンパイラー・Gradle・依存ライブラリーは実行もダウンロードもしません。`--language kotlin`はclass図（focus・`--explain`・差分・関係レポート・watch・キャッシュを含む）、package図（package差分を含む）、component図、PR workflow、[静的シーケンス図](#静的シーケンス図)に対応します。activity／stateは未対応で、`--language kotlin`を指定すると終了コード2の引数エラーになります。

- 解析対象は`.kt`ファイルです。`build.gradle.kts`などの`*.kts`はビルドスクリプトとして解析しません。ソースが無い場合だけ`settings.gradle.kts`をKotlinの目印にします（`build.gradle.kts`はJavaと共通の目印で、従来どおりJavaを選びます）
- `class`／`interface`／`enum class`／`annotation class`をそれぞれclass／interface／enum／annotationとして表示し、`object`は`<<object>>`、`companion object`は入れ子の`<<companion>>`（名前が無ければ`Companion`）、`data class`は`<<data>>`、`value class`は`<<value>>`を付けます。`sealed`は`<<sealed>>`、明示的な`final`だけを`<<final>>`として表示します（Kotlinのclassは既定でfinalですが、全classへは付けません）
- プライマリコンストラクターの`val`／`var`引数とクラス本体のプロパティをフィールドとして、関数・コンストラクターをメソッドとして表示します。型を省略したプロパティは、`val cache = EntityCache(this)`のようなコンストラクター呼び出しや、解析対象の関数・メソッド（修飾付きの呼び出しや継承メンバーを含む）の明示的な戻り値の型から推定します。`by`の右辺が通常の関数呼び出しまたは中置呼び出しなら、解析対象の委譲先が持つ`getValue`の明示的な戻り値の型を使います。戻り値の型が曖昧な場合や型パラメーターに依存する場合は推定しません。`--explain`では推定と明記します
- 抽象プロパティ（実装のないinterfaceプロパティを含む）は`{abstract}`で表示します。メンバー拡張関数・プロパティは`Item.ext`のようにレシーバーを表示し、関数型の`suspend`修飾子も保持します
- 可視性は既定のpublicを`+`、`internal`はモジュール内公開なのでpackage可視性の`~`で表示します
- `T?`は多重度`0..1`、Kotlin標準のコレクション（`ArrayDeque`／`Sequence`など）やJavaのコレクション（`TreeMap`／`ConcurrentHashMap`など）、`vararg`は`*`です。`Int`・`String`・`Any`・`Unit`などの組み込み型は関係にしません
- `: Base(), Iface`の判定は構文に従います。コンストラクター呼び出し（括弧付き）は継承、`by`委譲は実装、interfaceの親はinterfaceの継承です。括弧の無い親は、プライマリコンストラクターを持つ（または暗黙に持つ）classなら実装です。プライマリコンストラクターが無くセカンダリーコンストラクターで`super(...)`を呼ぶclassと`expect` classの括弧無しの親は、解析したinterfaceなら実装、それ以外は継承として扱い、未解決なら`--explain`の未解決参照として残します
- Kotlin Multiplatformの`expect`宣言と各プラットフォームの`actual`宣言は1つの型に統合します。位置は最初に解析した宣言で、各部分のメンバーと親型は重複を除いて表示します
- `package`／`import`（`*`、`import a.B as C`の別名を含む）はJavaと同じ規則で解決します。クラス本体では、解析した親型が宣言・継承した入れ子型も解決します（`class Alias : Table()`の本体の`PrimaryKey`が`Table.PrimaryKey`になるなど）。その型自身の親型リストでは、自身が継承する入れ子型を参照しません。Kotlinの既定import（`kotlin.*`、`kotlin.collections.*`など）は解析したソースに含まれる場合だけ解決します。トップレベル関数・プロパティ・typealias・`object`／`companion object`のメンバー・enumの要素のimportは、それを修飾するpackageまたは型のpackageへの依存になります
- 型の中のannotation（`EntityClass<ID, @UnsafeVariance T>`の`@UnsafeVariance`）は型の表示と関係に含めません
- 入れ子のclassは外側の型パラメーターを引き継がず、`inner class`だけが引き継ぎます
- トップレベルの関数・プロパティ・`typealias`は図へ出さず、診断にもしません。`typealias`を使った参照は未解決になる場合があります

JavaとKotlinが混在するリポジトリは、`--language java`／`--language kotlin`では片方だけを解析し、もう一方の型は未解決参照として扱って推測で関係線を作りません。両方を1回の実行で解析するには`--language jvm`を使います（[JavaとKotlinの混在](#javaとkotlinの混在--language-jvm)）。

Kotlinの意味解析の対象外の要素は[既知の制約](docs/limitations.md#kotlin)を参照してください。

互換性は、Gradleで一般的な`src/main/kotlin`構成を模した複数モジュールfixtureと、生成PlantUML（class図・package図）のgolden testで継続的に確認します。

### JavaとKotlinの混在（`--language jvm`）

`--language jvm`（表示名`Java and Kotlin`）は`.java`と`.kt`を1回の実行で解析し、両言語の間の関係線（KotlinのclassがJavaのinterfaceを実装、Javaのclassが`open class`のKotlin型を継承、言語をまたぐフィールド・引数・戻り値）とpackage依存を出力します。

```bash
umlgen class . --language jvm
umlgen package . --language jvm --dependency-source both
```

- **対応コマンド**: `class`・`package`・`component`と、その`diff`（class、`--diagram package`、`--report relationships`）・`watch`（class／package）。`.umlgen.yaml`の`language: jvm`、componentのselector（`java`／`kotlin`のselectorは`jvm`のpackageにも一致し、`jvm`のselectorは両方に一致）、PR workflowの`language`入力でも使えます（umlgen v0.10.0以降が必要）
- **指定方法**: `jvm`は1つのトークンです。`--language java,kotlin`のような列挙は`jvm`を案内するエラーになります。`auto`は従来どおり1つの言語だけを選びます（両方あればJava）
- **名前解決**: 両言語はドット区切りのpackageとimportの規則が共通なので、型の索引とpackageグラフを1つで共有します。各ファイルは自身の言語の規則で解決します（Kotlinの既定importとJavaの`java.lang`、`import a.B as C`、Kotlinのメンバー・トップレベルimport（Javaの型・packageにも結び付きます））。継承した入れ子型も言語をまたいで解決します
- **多重度・組み込み型**: 参照を書いたファイルの言語で決めます。Javaの`Optional<X>`とKotlinの`X?`は`0..1`、Kotlinの`MutableList<X>`は`*`、Javaの`MutableList<X>`はコレクションではありません
- **同名の型**: 両言語が同じ修飾名を宣言した場合は、同一言語内の重複と同じに扱います（文脈が異なれば`ambiguous`のpackage診断、関係レポートでは`ambiguous type`エラー）
- **出力**: class図に言語の印は付けません。`--explain`は根拠ごとの言語（`Kotlin class inheritance: ...`、`Java class inheritance: ...`）と`Language: Java and Kotlin`を表示します。packageとcomponentのノードは`jvm / <文脈>`と表示するため、同じリポジトリの`java`実行と`jvm`実行のpackage出力は比較できません
- **キャッシュ**: 各ファイルは`java`／`kotlin`のキャッシュエントリーを使い、単一言語の実行と共有します
- **対象外**: sequence／activity／stateは未対応で、`--language jvm`を指定すると終了コード2になります。sequenceのエラーは `sequence diagrams do not support Java and Kotlin sources; supported languages: java, go, csharp, typescript, kotlin, and python` です（JavaとKotlinの間の呼び出しの扱いは[静的シーケンス図](#静的シーケンス図)を参照）。activity／stateのエラーに表示される対応言語は `java and go` です。扱わない言語間の要素は[既知の制約](docs/limitations.md#javaとkotlinの混在--language-jvm)を参照してください

### Python

Pythonの宣言構文はTree-sitter Pythonの構文木から取得します。対象コードをimport・実行せず、依存パッケージもダウンロードしません。関係線は型注釈から作るため、注釈の無いコードでは関係線が出ません（関係が無い証拠ではありません）。対象は`.py`ファイルで、`.pyi`スタブは解析しません。`--language auto`では`.py`ファイル、または`pyproject.toml`・`setup.py`・`setup.cfg`からPythonを選びます。

```bash
# クラス図とmodule依存図
umlgen class . --language python --show-relation-labels
umlgen package . --language python --dependency-source both --external show

# 型注釈と代入からの推定を根拠付きで確認
umlgen class . --language python --focus shop.service.orders.OrderService --explain
```

- module名はファイルの場所から決めます。`__init__.py`のあるディレクトリ（通常のpackage）にあるファイルは、最も外側のpackageの親を基準にします（pylint・mypyと同じ）。`__init__.py`の無いディレクトリ（namespace package）にあるファイルは、最も近い`pyproject.toml`・`setup.py`・`setup.cfg`のディレクトリ（ファイルがその`src`配下にあれば`src`）を基準にします。どちらにも当たらないファイルはファイル名だけのtop-level moduleです。`__init__.py`とマーカーの探索は対象を含むGitリポジトリのroot（リポジトリ外では指定した対象ディレクトリ）で止まり、それより上のディレクトリ名はmodule名に含めません。Gitリポジトリ外でpackageの一部だけを対象にするとmodule名が短くなるため、その場合は最も外側のpackageの親ディレクトリを対象にしてください。Git差分ではcommit内の`__init__.py`とマーカーだけで判定します。
- クラス図のpackageとpackage図のノードはmoduleです（`shop/domain/order.py`は`shop.domain.order`、`shop/domain/__init__.py`は`shop.domain`）。`--include shop.domain`はmodule名の接頭辞で絞り込みます。外部のimportは`os`・`requests`のようなtop-level名で表示します。
- 相対import（`from . import x`、`from ..a import B`）はmodule名から絶対名に直します。top-level packageより上を指す相対importは未解決のまま残します。`import a.b as c`と`from m import A as B`の別名、`from m import *`、moduleの先頭にある`if TYPE_CHECKING:`・`try`ブロック内のimportも解決に使います。関数内のimportは使いません。
- `__init__.py`などでの再export（`from .order import Order`、`from .order import *`）は、import元のmoduleが結び付けている名前をたどって宣言へ解決します（`*`はリテラルの`__all__`があれば列挙された名前だけを公開し、`_`で始まる名前も含みます。なければ`_`で始まる名前を除きます）。解析対象外のpackageからの再exportは外部として扱います。moduleの先頭にある`if TYPE_CHECKING:`・`try`などのブロック内のclassも宣言として読みます（同名のclassが複数ある場合は最初の定義）。
- moduleの型エイリアス（`X: TypeAlias = ...`、`type X = ...`、`X = list[Y]`・`X = A | B`のような型を表す代入）、`TypeVar`・`ParamSpec`、`NewType`は図に出しません。`X = Y`のようにclass名だけのaliasは`Y`へ解決します。union型などのaliasや他のmoduleの`TypeVar`への参照（`from . import _types as _t`の`_t.X`のようなmodule別名経由を含む）は、`--explain`では未解決ではなく「Type alias references」に分けて表示し、package図ではaliasを宣言したmoduleへの依存として数えます。`ParamSpec`の`P.args`・`P.kwargs`は型パラメーターとして扱います。
- `class X(Protocol)`はinterface、`ABC`を直接継承するか`metaclass=ABCMeta`を指定したclass、および解析対象の基底classからその性質を継承し、自身にabstractメンバーを宣言したclassはabstract class、`Enum`・`IntEnum`・`StrEnum`・`Flag`などを継承するclassはenumとして表示します。`@final`はfinalです。型パラメーターは`Box[T]`のように表示します。`Generic[T]`・`Protocol[T]`・`class Box[T]`での宣言に加え、`class SubBox(Box[T])`のような添字付き基底classの引数も、同じmoduleの`TypeVar`なら型パラメーターにします。moduleの`TypeVar`・`ParamSpec`の名前を実型へ結び付けません。解析したProtocolを基底に持つclassはそのProtocolの実装（Protocol同士は継承）、その他の基底classは継承関係です。
- 基底class名はclass本体の外側から解決します。基底classと同名の入れ子classが本体にあっても、継承先にはなりません。
- class本体の注釈付き属性（dataclassのfieldを含む）はインスタンス属性、`ClassVar[...]`と注釈の無いclass属性はstaticとして表示します。型注釈のあるdunder属性（`__attrs__`など）は表示し、注釈のないdunder属性（`__slots__`など）は表示しません。class本体の`if`・`try`・`with`内のメンバーも読みます。`Final[...]`は中の型を表示し、`InitVar`・`KW_ONLY`は属性にしません。
- メソッド内の`self.x: Foo = ...`は注釈どおりの属性です。`self.x = Foo()`（大文字で始まるclassの呼び出し）と、注釈付きの引数をそのまま代入する`self.x = repo`は推定（Inferred）の属性として表示し、`--explain`・関係レポート・package図では推定として区別します。`self.a, self.b = A(), B()`のようなタプル代入は左右を位置で対応付けます。同じ属性へ異なる型を代入する場合と、`make_repo()`のような関数呼び出しは型を付けません。`cache = None`のようにclass属性に型がなければ、`self.cache = Foo()`から推定した型を使い、staticの表示は維持します。
- `@staticmethod`・`@classmethod`はstaticメソッド（`self`／`cls`は引数に含めない）、`@property`・`@cached_property`は属性、`@abstractmethod`の付いたメソッドとプロパティにはabstractを表示します。`@overload`は実装を1つだけ表示し、実装のないProtocolでは最初のシグネチャを表示します。関係線にはすべてのoverloadの引数と戻り値を使います。setter／deleterは重ねて表示しません。`__init__`はコンストラクター、`_name`はprotected、`__name`（dunderを除く）はprivateです。
- `Optional[X]`・`Union[X, None]`・`X | None`は多重度`0..1`、`list[X]`・`List[X]`・`Sequence[X]`・`set[X]`・`tuple[X, ...]`・`dict[K, X]`などは`*`です（`list[X] | None`・`Optional[list[X]]`は`*`）。`*args: X`・`**kwargs: X`の引数も`*`です（`**kwargs: Unpack[T]`は`T`1つ）。`list["Foo"] | None`の中など、文字列の前方参照は引用符を外して解決し、`Annotated[X, ...]`は`X`として表示します。
- `Literal["Foo"]` の引数は値なので関係線を作りません。型の前方参照 `"Foo"` は従来どおり解決します。
- 入れ子のclassは`Outer.Inner`として表示します。

Pythonの解析対象外の要素は[既知の制約](docs/limitations.md#python)を参照してください。sequenceは[静的シーケンス図](#静的シーケンス図)を参照してください。

互換性は、通常package、相対import、Protocol、ABC、Enum、dataclass、推定属性を含むPython fixtureと、生成PlantUMLのgolden testで継続的に確認します。

## 🔧 トラブルシューティング

### `umlgen`コマンドが見つからない

インストール後にターミナルを再起動してください。それでも解決しない場合は、PATHが通っているか確認します。

```bash
# macOS/Linux
echo $PATH | grep -o "umlgen"
which umlgen

# Windows
echo $env:PATH
Get-Command umlgen
```

### SVG/PNGが生成されない

`auto`レンダラーは、コマンド未検出と実行失敗を区別して表示します。`renderer was not found`の場合はPlantUMLのインストールとPATHを確認してください。`renderer failed`の場合は、併記された構文エラー・終了ステータス・タイムアウトなどの原因を確認してください。`PLANTUML_JAR`が設定されている場合、コマンド未検出や起動失敗ではJARへフォールバックしますが、PlantUMLの構文エラー（終了ステータス200）やタイムアウトはJARで再描画せずそのまま報告します。画像生成に失敗した場合はPlantUMLのエラー画像を出力先に残さず、元の`.puml`ファイルは残します。

```bash
# macOS
brew install plantuml

# Windows（Chocolatey）
choco install plantuml

# 手動インストール
# PlantUMLのJARファイルをダウンロードして、PLANTUML_JAR環境変数を設定
export PLANTUML_JAR=/path/to/plantuml.jar
```

### 図が空になる

- `--include`や`--exclude`ですべてのファイルが除外されていないか確認
- 対象ディレクトリに、指定した言語に該当するソースファイルがあるか確認
- `--verbose`オプションで詳細ログを確認

```bash
umlgen class ./src --verbose
```

### Goのinterface実装が検出されない

- ポインタレシーバーのメソッドは、ポインタ型のみが実装と判定されます
- 値型とポインタ型の両方で実装と判定したい場合は、値レシーバーを使用してください

### Pythonの関係線が少ない

- 関係線は型注釈から作ります。引数・戻り値・属性に注釈を付けると関係が表示されます
- `--explain`で未解決の参照を確認できます。再exportは解析対象のmodule間でだけたどるため、再exportするmoduleが解析対象外の場合は、定義したmodule（`from shop.domain.order import Order`）からimportすると解決できます
- `import`の名前がmodule名と一致しない場合は、[module名の決め方](#python)を確認してください

### キャッシュをクリアしたい

```bash
umlgen cache clean
```

### その他の問題

1. `--verbose`オプションで実行して詳細ログを確認
2. 下の「フィードバック・不具合の報告」の窓口で報告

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

配布バイナリーには、Goのランタイム／標準ライブラリー（BSD-3-Clause）、Tree-sitterのランタイムと各言語の文法（MIT。ランタイムにはICU由来でUnicodeのライセンスに従う`src/unicode`を含む）、go-pointer（MIT）、yaml.v3（MIT／Apache-2.0、NOTICE付き）が静的リンクされています。配布アーカイブは実行ファイル1つだけなので、これらのライセンス文と著作権表示はバイナリーに埋め込んであり、次のコマンドで表示できます。

```bash
umlgen licenses
```

umlgen自身のMIT Licenseを先頭に、Go、続いてリンクされた各モジュール（モジュールパス順）のライセンス／NOTICEファイルを毎回同じ順序で標準出力へ書き出します。引数は受け付けません。umlgenを再配布・再パッケージする場合は、この出力（リポジトリーでは[`internal/licenses/LICENSES.txt`](internal/licenses/LICENSES.txt)）を配布物に添付できます。PlantUML・Graphviz・JDKはumlgenに含まれず、それぞれのライセンスに従います。
