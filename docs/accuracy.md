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
- GitHub Actions の **Accuracy measurement**（`.github/workflows/accuracy.yml`）を手動実行しても同じ計測ができ、結果は artifact `accuracy-results` に保存されます。

### 表の列

| 列 | 意味 |
| --- | --- |
| Types／Relations | クラス図に出た型と関係線の数 |
| Files dropped | 構文エラーで丸ごと除外したファイル数 |
| Unresolved (class) | `class --explain` の未解決参照。標準ライブラリ・外部ライブラリへの参照（解析対象外で正当なもの）を含む |
| Naming project declarations | 未解決参照のうち、名前が対象プロジェクトで宣言された型と一致するもの。umlgen の解決漏れの目安（ソースの宣言を正規表現で拾う近似値） |
| Type aliases | 構造体・クラスでない型エイリアスへの参照（未解決とは分けて数える） |
| Package unresolved／ambiguous | package 図の凡例の診断件数 |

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

Exposed で除外された 2 ファイルは、テンプレート用の資源（`src/test/resources/template/`）で Kotlin として正しくないため、除外は正当です。
