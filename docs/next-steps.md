# 次にやること

更新日: 2026-12-08

公開した各版の記録と開発当時の検証記録は[リリースと開発の履歴](history.md)に移しました。

## 運用方針（v1.0.0以降）

v0.11.0で、ロードマップ（#16・#194）の対象とした全6言語のclass／package／component／sequence図、Java・Goのactivity／state図、配置図、差分、watch、PR差分workflow、配布（Homebrew／Scoop）がそろいました。v1.0.0で互換性ポリシー（[docs/compatibility.md](compatibility.md)）を定め、最初の安定版としました。機能の追加は一区切りとし、今後は利用者のフィードバックをもとに改善します。ロードマップは #389 です。

- **受付窓口**：Issueフォーム（不具合・図の誤り・機能要望・感想）と[Discussions](https://github.com/Mino829/umlgen/discussions)。脆弱性は非公開のsecurity advisoryで受け付ける。
- **優先順位**：
  1. 脆弱性
  2. 異常終了・誤った出力（`bug`）
  3. 図の誤り（`accuracy`）
  4. 導入・ドキュメントの問題
  5. 機能要望（`enhancement`）。要望の数と、製品方針（[開発の方向性](development-direction.md)）への合い方で判断する。
- **図の誤りの報告**：受けた例は、該当言語のfixtureか回帰テストに加える。実在のOSSで起きた場合は、`scripts/measure-accuracy.py`の計測で後退していないことも確かめる。
- **リリース**：修正がたまったらパッチ版（v1.1.x）を出す。互換性を保った機能追加はマイナー版で出す。脆弱性の修正は単独でも出す。互換性ポリシーで安定させた範囲の互換性を壊す場合はメジャー版にする。手順は[v1.0.0公開安定版](history.md#v100公開安定版)の記録と同じ（タグ、Release workflow、SHA-256とprovenanceの照合、Homebrew／Scoopと版表記の更新）。
- **利用状況の確認（月1回目安）**：Trafficを閲覧できる権限を持つアカウントで `gh auth login` を済ませ、`python3 scripts/repo-stats.py --repo Mino829/umlgen --history ~/.local/share/umlgen-stats` を実行して、Stars・Forks・Watchers・未解決Issue数、リリースのダウンロード数、閲覧・クローン数を前回と比較する。Traffic APIは直近14日分しか返さないため、日別履歴に欠落を作らないよう、確認とは別に週1回を目安に同じコマンドで記録する。履歴ディレクトリの `mino829/umlgen/` に最新の取得結果（`latest.json`）と日別履歴（`traffic.jsonl`）が残る。標準出力をJSONにする場合は `--format json` を付ける。
- **既知の注意点**：Windowsのネイティブ配布検証（Scoop）で、ローカルPlantUMLの描画がまれに時間切れになる（再実行で成功）。継続して起きる場合は描画期限を見直す。

## 進め方

- 1つの修正は1つのIssueとPRで扱い、PRの本文に`Closes #N`を書く
- 各PRでは、該当言語のfixtureと回帰テスト、CLIヘルプ、README（日英）と[詳細リファレンス](usage.md)、PlantUML出力のgoldenを更新し、macOS・Linux・Windows のCIを通す
- ドキュメントの相対リンクとアンカーは`go test ./internal/cli`（`TestDocumentLinksResolve`）、READMEのフラグと終了コードは`python3 scripts/check-readme-sync.py --binary <ビルドしたumlgen>`で確かめる
- 解析結果が変わる修正では、`scripts/measure-accuracy.py --check-baseline`で精度の後退がないことを確かめる

## 未着手の候補（要望があれば着手）

- C#・TypeScript・Kotlin・Pythonのactivity／state図
- `--language jvm`でのsequence／activity／state（JavaとKotlinをまたぐ呼び出し）
- Python・Kotlinのsequenceでの閉世界の仮定（選択範囲外にサブクラスがないとみなす）。現在は他の言語と同じく、上書きできる呼び出しを候補として表示する。
