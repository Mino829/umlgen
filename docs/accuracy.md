# 実プロジェクトでの解析精度

umlgen の class／package 図の解析精度を、コミットを固定した公開 OSS で測った記録です（[#293](https://github.com/Mino829/umlgen/issues/293)）。数値は対象プロジェクトのソースだけを解析した結果で、依存ライブラリのソースは読みません。

## 計測方法

```sh
go build -o /tmp/umlgen ./cmd/umlgen
python3 scripts/measure-accuracy.py --binary /tmp/umlgen --work-dir /tmp/umlgen-accuracy --sample 50
```

- 対象は [`scripts/accuracy-corpus.json`](../scripts/accuracy-corpus.json)（言語ごとに2件、コミット固定）。各プロジェクトのソースファイルだけを部分クローンで取得し、リポジトリには含めません。
- 各プロジェクトで `umlgen class --explain` と `umlgen package --dependency-source both --explain` をキャッシュなしで実行します。結果は `--work-dir` の `results/` に保存されます。
- `--sample 50` は、言語ごとに関係線を50本（シード固定）選び、宣言の根拠と並べた `relation-sample.md` を作ります。ソースと照合して誤りを数えます。
- GitHub Actions の **Accuracy measurement**（`.github/workflows/accuracy.yml`）は毎週月曜に自動で実行され、手動でも実行できます。どちらも `--check-baseline` で基準値と比べ、後退があれば失敗します。結果は artifact `accuracy-results` に保存されます。

### 表の列

| 列 | 意味 |
| --- | --- |
| Types／Relations | クラス図に出た型と関係線の数 |
| Files dropped | 構文エラーで丸ごと除外したファイル数 |
| Unresolved (class) | `class --explain` の未解決参照。標準ライブラリ・外部ライブラリへの参照（解析対象外で正当なもの）を含む |
| Naming project declarations | 未解決参照のうち、名前が対象プロジェクトで宣言された型と一致するもの。umlgen の解決漏れの目安（ソースの宣言を正規表現で拾う近似値） |
| Type aliases | 構造体・クラスでない型エイリアスへの参照（未解決とは分けて数える） |
| Package unresolved／ambiguous | package 図の凡例の診断件数 |

## 基準値との比較・更新

[`scripts/accuracy-baseline.json`](../scripts/accuracy-baseline.json) は、固定したコーパスのプロジェクトごとに、異常終了の有無と Files dropped、Naming project declarations、Package ambiguous、Relations の基準値を記録します。初期値は `4ac18c7` のビルドで全 12 プロジェクトを計測した `results.json` に基づきます。

```sh
python3 scripts/measure-accuracy.py --binary /tmp/umlgen --work-dir /tmp/umlgen-accuracy --check-baseline
```

class または package が異常終了した場合（終了コード 0 と、解析が不完全なことを示す 3 は除く）、Files dropped・Naming project declarations・Package ambiguous のいずれかが増えた場合、または Relations が 5% を超えて減った場合は終了コード 1 になります。Package ambiguous を計測できなかった場合も失敗します。それ以外は終了コード 0 です。比較結果は標準出力と `results/summary.md` に出ます。基準値とコーパスのプロジェクトが一致しない場合は、計測前にエラーになります。

解析の改善で計測値が変わったら、変更後の umlgen をビルドし直し、計測結果を確認してから `--update-baseline` で基準値を更新します。異常終了した場合や Package ambiguous を計測できなかった場合は、基準値を書き換えません。更新後は `git diff -- scripts/accuracy-baseline.json` で意図した変更だけが含まれることを確認し、`--check-baseline` を再実行します。

```sh
python3 scripts/measure-accuracy.py --binary /tmp/umlgen --work-dir /tmp/umlgen-accuracy --update-baseline
```

`--project 名前`（繰り返し指定可）を付けると、指定したプロジェクトだけを計測し、比較または更新します。別のコーパスを使う場合は、対応する基準値ファイルを `--baseline` で指定できます。

## 修正後の計測（2026-12-06、`98b42e0`。C# は `3c15fc0`）

| Project | Language | Types | Relations | Files dropped | Unresolved (class) | Naming project declarations | Type aliases | Package unresolved | Package ambiguous |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| spring-petclinic | java | 25 | 48 | 0 | 74 | 0 | 0 | 256 | 0 |
| gson | java | 118 | 357 | 0 | 590 | 2 | 0 | 978 | 0 |
| cobra | go | 15 | 14 | 0 | 58 | 0 | 5 | 38 | 0 |
| gin | go | 95 | 142 | 0 | 141 | 0 | 0 | 142 | 0 |
| eShop | csharp | 512 | 758 | 0 | 1692 | 10 | 0 | 1724 | 0 |
| CleanArchitecture | csharp | 85 | 95 | 0 | 278 | 0 | 0 | 282 | 0 |
| typeorm | typescript | 694 | 2268 | 0 | 116 | 0 | 948 | 54 | 0 |
| excalidraw | typescript | 230 | 328 | 0 | 225 | 39 | 862 | 491 | 0 |
| Exposed | kotlin | 2936 | 5766 | 2 | 2089 | 60 | 6 | 5674 | 0 |
| nowinandroid | kotlin | 341 | 492 | 0 | 606 | 5 | 0 | 3203 | 0 |
| requests | python | 52 | 80 | 0 | 37 | 0 | 98 | 9 | 0 |
| fastapi | python | 125 | 228 | 0 | 409 | 50 | 41 | 8 | 0 |

異常終了は 0 件、構文エラーによる除外は Exposed のテンプレート 2 ファイルだけです（後述）。最初の計測と比べた主な変化は次のとおりです。

| Project | Naming project declarations | Unresolved (class) | Relations |
| --- | --- | --- | --- |
| eShop | 370 → 10 | 1968 → 1692 | 463 → 758 |
| CleanArchitecture | 12 → 0 | 290 → 278 | 83 → 95 |
| excalidraw | 465 → 39 | 651 → 225 | 294 → 328 |
| Exposed | 119 → 60（package ambiguous 92 → 0） | 2161 → 2089 | 5731 → 5766 |
| cobra | 5 → 0 | 99 → 58 | 15 → 14 |
| requests | 17 → 0 | 125 → 37 | 70 → 80 |
| fastapi | 115 → 50 | 475 → 409 | 217 → 228 |

cobra の関係線が 1 本減ったのは、関数型の引数名を型参照と誤っていた線が消えたためです。

### 関係線の正しさ

言語ごとに 50 本を抜き取り、ソースの宣言と照合しました。宣言の取り違え（同名の別の型を指す）、関係の種類、多重度のどれか 1 つでも違えば誤りと数えます。

| 言語 | 最初の計測（シード 293） | 修正後（シード 2931） |
| --- | ---: | ---: |
| Java | 50/50 | 50/50 |
| Go | 43/50 | 50/50 |
| C# | 44/50 | 50/50 |
| TypeScript | 50/50 | 50/50 |
| Kotlin | 49/50 | 50/50 |
| Python | 50/50 | 50/50 |

誤りはすべて多重度で、宣言の取り違えはありませんでした。最初の計測の誤り（`Task<List<T>>` などのラッパー、Go の可変長引数、`DbSet`・Kotlin の反復子）は [#300](https://github.com/Mino829/umlgen/issues/300) で直しました。修正後の抜き取りでは C# 4 件・Java 2 件・Python 1 件の多重度の誤り（コレクションを継承した独自型、`ConcurrentMap`・`Iterator`、protobuf の `RepeatedField`、`**kwargs: Unpack[T]`）が見つかり、[#307](https://github.com/Mino829/umlgen/issues/307) で直したうえで該当の 7 本が正しくなったことを確認しています。

### 残っている未解決参照

目標は「Naming project declarations に umlgen の解決漏れが残らないこと」とし、残りはすべて次のとおり、対象プロジェクトの外の同名の型への参照か、ソースに無い宣言への参照です。

| Project | 件数 | 内容 |
| --- | ---: | --- |
| gson | 2 | JDK の `java.io.ObjectInputStream`（テスト内の同名クラスとは別） |
| eShop | 10 | ビルド時に `.proto` から生成される gRPC の型（9 件、ClientApp に同名の生成済みコードがある）、MAUI の `Location`（1 件）。csproj の `ImplicitUsings`・`<Compile Include>` で見える名前（`IEventBusBuilder`・`IDbSeeder` の 5 件）は [#310](https://github.com/Mino829/umlgen/issues/310) で解決 |
| excalidraw | 39 | React・DOM の型（`React.ReactNode`・`JSX.Element`・`CanvasRenderingContext2D` など） |
| Exposed | 60 | JDBC・Reactive Streams・Kotlin 標準ライブラリなど外部の同名の型（`java.sql.Statement`・`Publisher`・`Sequence` など） |
| nowinandroid | 5 | OkHttp の `Call.Factory`、Kotlin の `Result` |
| fastapi | 50 | starlette・pydantic の同名の型（`Response`・`Discriminator`・`HTTPException`・`EmailStr`） |

Unresolved (class) の残りは標準ライブラリ・外部ライブラリへの参照で、解析対象外のため未解決のままにしています。

### 除外されるファイル

Exposed で除外された 2 ファイルは、テンプレート用の資源（`src/test/resources/template/`）で Kotlin として正しくないため、除外は正当です。そのほかのプロジェクトで構文エラーにより除外されたファイルはありません。C# の `#if` が式の途中に置かれたファイル（eShop の 2 件）は、最初の分岐だけを読んで解析し、`--explain` に診断 `first-branch-preprocessor-conditional` を出します。

## 最初の計測（2026-12-06、`17345c3`）

| Project | Language | Types | Relations | Files dropped | Unresolved (class) | Naming project declarations | Type aliases | Package unresolved | Package ambiguous |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| spring-petclinic | java | 25 | 48 | 0 | 74 | 0 | 0 | 256 | 0 |
| gson | java | 118 | 355 | 0 | 590 | 2 | 0 | 978 | 0 |
| cobra | go | 15 | 15 | 0 | 99 | 5 | 0 | 79 | 0 |
| gin | go | 95 | 141 | 0 | 146 | 0 | 0 | 147 | 0 |
| eShop | csharp | 504 | 463 | 2 | 1968 | 370 | 0 | 2155 | 0 |
| CleanArchitecture | csharp | 85 | 83 | 0 | 290 | 12 | 0 | 311 | 0 |
| typeorm | typescript | 694 | 2233 | 0 | 116 | 0 | 948 | 54 | 0 |
| excalidraw | typescript | 230 | 294 | 0 | 651 | 465 | 472 | 487 | 0 |
| Exposed | kotlin | 2936 | 5731 | 2 | 2161 | 119 | 0 | 5740 | 92 |
| nowinandroid | kotlin | 341 | 492 | 0 | 606 | 5 | 0 | 3203 | 0 |
| requests | python | 46 | 70 | 0 | 125 | 17 | 0 | 102 | 0 |
| fastapi | python | 122 | 217 | 0 | 475 | 115 | 0 | 127 | 0 |

異常終了はありませんでした。解析時間は最大の Exposed（約 2,900 型）でも 1 秒未満です。

### 見つかった問題

| Issue | 言語 | 内容 |
| --- | --- | --- |
| [#294](https://github.com/Mino829/umlgen/issues/294) | Go | 関数型の引数名が型参照になる。エイリアスや関数型の名前付き型への参照が未解決になる |
| [#295](https://github.com/Mino829/umlgen/issues/295) | C# | eShop でプロジェクト内の型が大量に未解決。2 ファイルが構文エラーで除外される |
| [#296](https://github.com/Mino829/umlgen/issues/296) | TypeScript | モノレポの workspace パッケージの import が解決されない |
| [#297](https://github.com/Mino829/umlgen/issues/297) | Kotlin | Exposed でプロジェクト内の型の未解決と package 図の曖昧な参照が多い |
| [#298](https://github.com/Mino829/umlgen/issues/298) | Python | モジュール別名で修飾した型や再 export・`TypeVar` への参照が未解決になる |
| [#300](https://github.com/Mino829/umlgen/issues/300) | 全言語 | ラッパー型・可変長引数・一部のコレクションの多重度が `1` になる |

いずれも修正済みです（修正後の計測を参照）。

