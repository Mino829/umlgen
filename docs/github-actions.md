# GitHub ActionsでPull Request差分図と変更後の全体図を生成する

再利用ワークフローは、Pull Requestのbase／headから選択した言語（Java・Go・C#・TypeScript・Kotlin・Python、またはJava／Kotlin混在の`jvm`）の差分クラス図を生成し、headの全体クラス図とともにPlantUMLとSVGをActions artifactへ保存します。

差分図の読み方、精度、ローカルCLIの使い方については[`docs/pr-diff.md`](./pr-diff.md)を参照してください。

## 最小構成

利用するリポジトリに`.github/workflows/umlgen-diff.yml`を作成する。

```yaml
name: UML diff

on:
  pull_request:
    types: [opened, reopened, synchronize, edited]

permissions:
  contents: read

jobs:
  umlgen-diff:
    permissions:
      contents: read
    uses: Mino829/umlgen/.github/workflows/umlgen-pr-diff.yml@main
    with:
      source: src/main/java
```

導入直後の試用では`@main`を利用できます。本運用ではumlgenのリリースタグ、または変更されない完全なcommit SHAへ固定してください。

Goでは`language: go`を指定します。`source`は対象ソースの場所に合わせます（リポジトリ全体なら`.`）。`main`の既定CLI v0.9.0はJava、Go、C#、TypeScript、Kotlin、Pythonに対応します。JavaとKotlinを一緒に解析するには`language: jvm`を指定し、`umlgen-version`にv0.9.0より新しいリリースを指定してください。`@v0.9.0`でworkflowを固定した場合は、そのタグ内の既定CLIは旧版のため、`umlgen-version: v0.9.0`も指定してください。

C#では`*.g.cs`・`*.g.i.cs`・`*.Designer.cs`・`*.AssemblyInfo.cs`・`*.AssemblyAttributes.cs`だけの変更はソース変更として扱いません。`kotlin`と`jvm`ではKotlinの`.kt`を対象とし、`build.gradle.kts`などの`*.kts`は対象外です。

実行後、Actionsのrun summaryに適用条件・比較commit・本文hashを表示し、Artifactsから`umlgen-pr-diff`をダウンロードする。既定の内容は次の5ファイル。

```text
change-diagram.puml
change-diagram.svg
full-diagram.puml
full-diagram.svg
review-scope.json
```

`change-diagram`は変更型とその周辺の差分図、`full-diagram`はPR headの対象パス・選択言語の全体図です。全体図には変更色や削除型は含まれません。どちらの図も、PR headではなく**比較merge-base**の`.umlgen.yaml`を使用します。比較merge-baseに設定ファイルがなければCLI既定値を使います。設定内の相対パスの基準はリポジトリルートのままです。PRで設定ファイルを変更しても、そのPRの図には反映されません。

## 入力

| Input | Default | 説明 |
| --- | --- | --- |
| `source` | `.` | リポジトリ相対のソースパス |
| `language` | `java` | `java`、`go`、`csharp`、`typescript`、`kotlin`、`python`、`jvm`のいずれか。`jvm`はJavaとKotlinを一緒に解析し、v0.9.0より新しいCLIが必要。自動判定しない |
| `depth` | `1` | 変更型から含める関係の深さ |
| `direction` | `both` | 関係の探索方向：`in`、`out`、`both` |
| `umlgen-version` | `v0.9.0` | ダウンロードするumlgenのリリースタグ（mainのworkflowの既定値。タグなど古いworkflow refでは明示指定） |
| `umlgen-sha256` | 空 | `umlgen-linux-amd64.tar.gz`のSHA-256（16進数64文字）。指定時はこの値も照合する。既定CLIの固定値は上書きしない |
| `body-filters` | `true` | PR本文からレビュー範囲を受け取る。`false`にすると本文フィルタを無視する |
| `relationship-report` | `false` | クラス関係の差分テキストをartifactに追加する。対応する公開CLIが必要 |
| `artifact-name` | `umlgen-pr-diff` | artifact名 |
| `retention-days` | `14` | artifact保持日数 |
| `base-sha` | Pull Requestのbase | base commitの上書き |
| `head-sha` | Pull Requestのhead | head commitの上書き |

選択言語の変更がなければ、その旨を記載した差分図を保存し、全体図は通常どおり生成します。headですべて削除された場合は差分図に削除型を表示し、全体図に対象ソースなしと記載します。Goの`_test.go`、TypeScriptの`.d.ts`・`.test.ts`・`.spec.ts`（`.tsx`も同様）はクラス図・変更検知の対象外です。Pythonは`.py`だけを対象にし、`.pyi`は変更検知にも含めません。review filterの`--include`には`shop.domain`のようなPythonのmodule名の接頭辞を1つ指定します。

## PR本文でレビュー範囲を指定する

対応するworkflowのcommit／リリースを使うと、PR本文の専用blockで差分図と、明示的に有効にした関係差分レポートの範囲を指定できる。呼び出し側の`pull_request.types`には上の例のように`edited`を含める。旧workflowの参照先を更新しない場合、この設定は適用されない。

````markdown
### 今回レビューしたい範囲

```umlgen
--include "com.example.order"
--relations inheritance,implementation,field
--depth 2
--direction out
```
````

| 引数 | 受理する値 |
| --- | --- |
| `--include` | Java／Kotlinのpackage prefix（Unicode可。Kotlinは`$`とバッククォートの識別子を除く）、Goのimport path prefix、C#のnamespace prefix（Unicode可）、またはTypeScriptのディレクトリpackage prefix（`shop/src/domain`、`@acme/web/src`など）を1つ。Goの各要素はASCII英数字・`_`・`~`で始まり、以降は`.`・`+`・`-`も可。TypeScriptは先頭の`@`を許し、各要素はUnicode英数字・`_`・`~`・`$`で始まり、以降は`.`・`+`・`-`も可（`.`／`..`の要素は不可）。UTF-8で1024 bytes以下。CSV・glob・相対パスは不可 |
| `--relations` | `inheritance,implementation,field,parameter,return,supertype-argument`の一意な部分集合、または`all`単独 |
| `--depth` | `0`〜`10`の整数。符号・小数・指数・先頭0は禁止。`0`は変更型のみ |
| `--direction` | `in`／`out`／`both` |

- `--flag value`と`--flag=value`を使える。single／double quote、backslash escape、行継続を扱うが、変数・command substitution・シェル構文は実行しない。
- 対象はinfo stringが正確に`umlgen`のfenced blockが1つ。backtick／tildeは3個以上、indentは3 spacesまで。HTMLコメントやraw HTML block内のfence、長い外側fenceに入った記述例、別のinfo string、inline codeは対象外。
- blockなしは従来どおり、`with.depth`／`with.direction`を使い、include／relationsはCLIとrepository設定の既定を維持する。block内で指定した値だけが優先する。信頼済みの`with.depth`には本文用の最大10を適用しない。
- `body-filters: false`では本文のblockを解析・検証せず、`with.depth`／`with.direction`を使います。実行の識別用に本文のSHA-256は引き続き記録します。
- 空block・閉じ忘れ・複数block・同じ引数の重複・未対応の引数／値は、checkoutやdownloadの前に明示エラーにする。無指定の図へfallbackしない。
- 本文フィルタが有効な場合、本文は256 KiB、blockは8 KiB、tokenは32個まで。検証jobは5分、図生成は15分の期限を設ける。
- `--config`／`--output`／`--source`／`--language`／`--renderer`／`--server-url`／`--focus`等は受け付けない。source、比較commit、CLI版、出力先、rendererはworkflow管理のまま。

`--relations`は線の種類を選ぶ。配布版CLIの近傍選択により、選択しなかった関係の周辺型が文脈として残る場合がある。package prefixやdepthによる型の範囲とは区別する。

全体図の`full-diagram`へ本文フィルタは適用しない。全体図は比較merge-baseの設定を適用したPR headの図で、差分図とは範囲が異なります。

`review-scope.json`には、引数、本文／workflow既定の別、base・比較merge-base・headの完全SHA、source path、`language`、CLI版、本文のSHA-256、run ID／attempt、生成status、`no_source_changes`を記録します。互換用の`no_java_changes`はJavaの場合だけ真偽値、ほかの言語では`null`です。`config_changed_in_pr`は比較merge-baseとPR headの`.umlgen.yaml`が異なるときに`true`となり、追加・削除も含みます。Summaryにも表示します。本文そのものは保存せず、明示していないinclude／relationsの既定値までは解決しません。

同じrepository・caller workflow・PR・artifact名の新しいrunが古いrunを取り消す。異なる図を同時生成する場合は`artifact-name`を分ける。caller側で同名のconcurrency groupを重ねて設定しない。artifactとSummaryはrun・commit・本文hashに結び付き、以前のrunのartifactは履歴であって「常に最新」のURLではない。

失敗時にはSummaryとログへ診断を残し、成功した図のartifactとしてuploadしない。本文検証に失敗した場合は生成job自体を開始しない。本文への自動書き戻し・PRコメント投稿は行わない。

## クラス関係の差分レポートを追加する

呼び出し側の`with`に`relationship-report: true`を指定すると、既存の図に加え`relationship-changes.txt`を同じartifactに保存します。workflowとCLIの両方が対応している必要があります。未レビューのソースを描画する場合は、CLIにv0.9.0以降を使ってください。使用するバイナリは図と同じ検証済みダウンロードです。

比較は差分図と同じ比較merge-base／headの完全SHA、比較merge-baseの設定、および同じ`source`と`language`を使います。PR本文からは`--include`と`--relations`だけを渡し、`--depth`／`--direction`は差分図にのみ適用します。include／relationsが未指定ならレポート側でもCLIとrepository設定の既定を維持します。

レポートは両側のGit snapshotを比較するため、`no-source-changes`が`true`でも生成します。たとえばGoの`go.mod`やTypeScriptの`tsconfig.json`・`package.json`だけの変更でも関係が変わることがあります。片側にだけ存在する対象は比較できますが、`source`が両側に存在しない場合はCLIエラーになり、「関係の変更なし」として扱いません。

有効時だけ`review-scope.json`の`relationship_report_status`とSummaryに状態を記録します。CLI終了コード0は`complete`（未解決参照による`uncertain`を含む場合あり）、終了コード3でも比較可能な結果があれば`incomplete`として保存します。比較不能・空または不正な出力・ほかの終了コードは`failed`としてworkflowを失敗させ、artifactをuploadしません。先行stepで失敗してレポートを実行できなかった場合は`not-run`です。無効時は従来の5ファイルと出力のままです。

`--explain`は使わず、レポートにソースの抜粋は含めません。レポート本文はartifactにだけ保存し、SummaryやPRコメントには掲載しません。各結果の読み方は[ローカルCLIの説明](./pr-diff.md#クラス関係の差分レポート)を参照してください。

umlgen自身の`Relationship artifact smoke`は、再利用ワークフローを公開CLI v0.9.0と`relationship-report: true`で呼び、main履歴の固定commit間でJavaとGoを比較します。ダウンロードした成果物で両方の図・期待した関係の追加・receiptを検証し、ソースの抜粋や宣言位置がレポートに含まれないことも確認します。

smokeは自身または差分・フィルタ用の再利用ワークフローが変わるbranch pushで動作するため、既定ブランチへのマージ前にも確認できます。既定ブランチに追加された後は`workflow_dispatch`でも実行できます。どちらもPR本文を受け取らず、通常のPR図・プレビューや`relationship-report: false`の既定値には影響しません。

## 出力

再利用ワークフローは次のoutputを返す。

- `artifact-url`: 差分図と変更後の全体図を収めたartifactのURL
- `no-source-changes`: 選択パスに選択言語のソース変更がなければ`true`。プレースホルダの有無とは別
- `no-java-changes`: Javaの場合は`no-source-changes`と同じ。ほかの言語では空

呼び出し側で後続jobから参照する場合は、呼び出しjobへ`id`を付けるか、job outputとして引き継ぐ。

## セキュリティ

- 利用者向けのPR構成は`pull_request`イベントと`contents: read`だけを使用する
- Fork Pull Requestではread-onlyの`GITHUB_TOKEN`で動作し、secretを要求しない
- `pull_request_target`は使用しない
- checkout時に認証情報を保持しない
- umlgenのLinuxアーカイブは公開リリースの`SHA256SUMS.txt`で検証する。既定CLI版はworkflowに記録したSHA-256でも検証し、`umlgen-sha256`を指定した場合はその値も必ず照合する。既定以外で`umlgen-sha256`を省略した場合は同じリリース内のchecksum照合だけで、provenance attestationの検証は行わない
- PlantUML 1.2026.6のJARをMaven Centralから取得し、固定したSHA-256で検証してからrunner内で`SANDBOX`プロファイルを使ってSVGを生成する。Ubuntuの`plantuml`パッケージ（1.2020.2）はJava annotationの宣言を描画できないため使用しない
- ソースコードを外部の図生成サービスへ送信しない
- 本文の解析はcheckoutしない検証job内の固定・SHA pinされたgithub-scriptで行い、event JSONをデータとして読む。PR内のスクリプトを解析helperとして実行しない
- 許可した値だけをJSONとしてjob間へ渡し、NUL区切りの引数配列からCLIを呼ぶ。本文や引数文字列をshellへ再評価しない
- このワークフローではSVG出力に固定している。PNG出力やPlantUML Serverレンダラーを利用する場合はローカルCLIで`umlgen diff`を実行する

GitHubの設定によっては、初回Fork Pull Requestのworkflow実行にメンテナー承認が必要になる。

## トラブルシューティング

### base／headを取得できない

通常は`pull_request`から呼び出す。別イベントから呼ぶ場合は`base-sha`と`head-sha`を明示する。

### ソース変更があるのに「変更なし」になる

`language`が対象言語と一致し、リポジトリ相対の`source`に変更ファイルが含まれるか確認します。

### 変更ファイルに型が含まれていない場合

`package-info.java`など型を含まないファイルだけが変わった場合、既定のCLIはプレースホルダを生成します。この場合もJavaの変更はあるため、`no-java-changes`は`false`です。v0.4.0の旧エラーに対するワークフロー側のフォールバックも維持します。

### 再利用ワークフローを呼び出せない

呼び出し側リポジトリのActions設定で、公開リポジトリのaction／reusable workflow利用が許可されているか確認する。

## umlgen自身のPR: 画像を会話画面に表示

このリポジトリのCIは、同一リポジトリ内の公開PRで検証が成功すると、**PRのConversationに「UML画像プレビュー」コメントを1つ投稿**します。

- メインには、CIが検証したmerge commitから生成したumlgenのGoパッケージ依存図をPNGで表示します。画像をクリックすると原寸で開けます。
- PNG生成時はSVGの`viewBox`から必要なサイズ上限を設定し、[PlantUML既定の4096px上限](https://plantuml.com/faq)による切り落としを防ぎます。生成後もPNGの幅・高さをSVGと照合し、丸め差の1pxを超えて小さければCIを失敗させ、欠けた画像を投稿しません。
- Windows／Scoopで実際に生成したサンプルのクラス図は、折りたたみ欄へ表示します。公開版CLIの描画確認であり、PRのJava差分図ではありません。
- 同じPRへのpush後は既存のbotコメントを更新します。PR head／CI checkoutのSHAとrunへのリンクを併記し、古いheadのrunや閉じたPRからは更新しません。失敗したrunでは新しいプレビューを投稿しないため、前回のコメントがあれば記載SHAを確認してください。
- SVG・PlantUMLは従来どおり`umlgen-self-package-diagram`／`scoop-renderer-smoke` artifactから取得できます。投稿jobのActions Summaryにもコメントへのリンクを表示します。

画像はPRごとの`umlgen-preview/pr-<番号>`ブランチへPNGだけを保存し、コメントでは不変のcommit SHAを参照します。ソースブランチやPR本文は変更せず、外部の描画サービスにも送信しません。履歴の画像URLを維持するため、画像専用ブランチは自動削除しません。

書き込み権限は、成果物をダウンロードしてPNGを公開する独立jobだけに付与します。このjobはPRソースをcheckout・実行せず、artifact内のコードも実行しません。Fork PR／非公開リポジトリ／PR以外の実行では投稿jobを実行せず、artifact経路を維持します。

これはumlgen自身の`.github/workflows/ci.yml`の機能です。再利用可能な差分workflowはread-onlyで、呼び出し先のPRへコメントを投稿しません。

## メンテナー向け: 公開前の配布リハーサル

これは利用者向けPR差分workflowとは別です。umlgen自身のCIは`.github/workflows/release-build.yml`を呼び、Linux amd64／macOS arm64・amd64／Windows amd64をネイティブビルドします。Go 1.26.11と意味解析の最小JDK 17を使用し、Linux配布はUbuntu 22.04（glibc 2.35）を基準にします。

- チェックアウトの開発用CLIではなく、**アーカイブから取り出し／候補installerで配置したCLI**を`scripts/smoke-release.py`で検証します。版、全図種、cache一致、Git snapshot差分、秘密値非表示、watchの更新・削除・OS固有の中断が対象です。
- macOS／Windowsではローカルarchive modeと`scripts/smoke-installer.py`も使用し、破損・版違い・重複checksum・不正／重複memberの拒否、既存CLI／PATH保持、アンインストールを検証します。従来の公開版ダウンロードとWindows PlantUMLの画像生成も通常CIに残します。
- artifact `release-assets`には4つの公開形式アーカイブと`SHA256SUMS.txt`だけを保存します。候補artifactはrun／commitに紐付き、GitHub Releaseやlatest版の代用ではありません。成功したrunからダウンロードしてchecksumを検証してください。
- アーカイブのmemberは実行ファイル1つのままです。umlgenと静的リンクした第三者コンポーネントのライセンス文はバイナリーに埋め込み、`umlgen licenses`で表示します。別形式で再パッケージする場合は、この出力（`internal/licenses/LICENSES.txt`と同一）を各packagingの慣例の場所へ添付できます。依存moduleを更新したら`python3 scripts/generate-licenses.py`で再生成してコミットします。CI（Linux）は`--check`で再生成結果との差分を検出します。
- buildは`contents: read`のみ。`.github/workflows/release.yml`は`origin/main`上のcommitを指す`v*`タグを検証し、Goの共有cacheを無効にして同じビルドを呼びます。成功後のpublish jobだけが`contents: write`を使い、公開前にアーカイブのGitHub build provenance attestationを作成します。attestationが付いた公開版は`gh attestation verify <archive> --repo Mino829/umlgen`で検証できます。prereleaseタグはlatestにしません。通常PRや候補ビルドからの公開経路はありません。
- 安定版の公開後、[配布定義の更新手順](macos-setup.md#配布定義の更新メンテナー向け)でHomebrew／Scoopの定義と再利用workflowの既定CLI版・SHA-256をまとめて更新します。

ローカルでもネイティブ環境で今後の候補を生成できます（Python 3、Go／CGO／Cコンパイラーが必要）。下の`0.6.0-rc.1`は過去のリハーサル例です。公開済みv0.6.0とは区別し、次の候補では3箇所とも実際の候補版に置き換えてください。macOSの例:

```bash
GOTOOLCHAIN=go1.26.11 python3 scripts/package-release.py \
  --version 0.6.0-rc.1 --output-dir /tmp/umlgen-rc-dist
bash scripts/install-macos.sh --archive-dir /tmp/umlgen-rc-dist \
  --version 0.6.0-rc.1 --install-dir /tmp/umlgen-rc-install --skip-path-update
python3 scripts/smoke-release.py --binary /tmp/umlgen-rc-install/umlgen \
  --version 0.6.0-rc.1 --work-dir /tmp/umlgen-rc-smoke
```

smokeのwork directoryは空の新しい場所を指定します。意味解析にはフルJDK 17以上、Git差分にはGitが必要です。公開の判断・タグ作成は別途承認し、[v0.6.0の公開前受入条件の記録](next-steps.md#公開前の受入条件履歴)を参考に対象版の条件を確認してください。
