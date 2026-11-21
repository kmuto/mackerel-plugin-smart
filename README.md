# mackerel-plugin-smart

ストレージの S.M.A.R.T. 情報を [Mackerel](https://ja.mackerel.io) のメトリックとして投稿するプラグインです。
故障の兆候となる値（代替処理済みセクタ、CRC エラー、温度、寿命 など）をデバイスごとに
メトリック化します。設計の詳細は [DESIGN.md](DESIGN.md) を参照してください。

![MackerelでのS.M.A.R.T.情報の表示](./mackerel-plugin-smart.png)

## 前提

- [smartmontools](https://www.smartmontools.org/) **7.0 以降**が必要です（`smartctl -j` の JSON 出力を使用します）。
- 実行には root / 管理者権限が必要です。
- 対応環境は Linux（SATA/ATA・NVMe・SAS/SCSI）です。Linux は smartctl 7.4、macOS（Apple Silicon 内蔵 NVMe）および Windows（NVMe）は smartctl 7.5 で動作を確認しています。

## インストール

リリース物は [GitHub Releases](https://github.com/kmuto/mackerel-plugin-smart/releases) で公開しています。
OS とアーキテクチャ（Intel/AMD は `amd64`、ARM・Apple Silicon は `arm64`）に合ったファイルを
ダウンロードしてください。

### Linux（deb / rpm）

Debian / Ubuntu 系:

```sh
sudo dpkg -i mackerel-plugin-smart_<version>_linux_amd64.deb
```

RHEL / AlmaLinux / Rocky 系:

```sh
sudo rpm -i mackerel-plugin-smart_<version>_linux_amd64.rpm
```

バイナリは `/usr/bin/mackerel-plugin-smart`、ドキュメントは `/usr/share/doc/mackerel-plugin-smart/` に
配置されます。

### Windows / macOS（zip）

`mackerel-plugin-smart_<version>_<os>_<arch>.zip`（例: `..._windows_amd64.zip`,
`..._darwin_arm64.zip`）をダウンロードして展開します。

- **Windows**: `mackerel-plugin-smart.exe` を **`mackerel-agent.exe` と同じディレクトリ**
  （例: `C:\Program Files\Mackerel\mackerel-agent\`）に配置してください。これにより
  `mackerel-agent.conf` の `command` で実行ファイル名だけ（パスなし）で参照できます（後述）。
- **macOS**: 実行ファイルを任意の場所に配置し、`mackerel-agent.conf` の `command` で
  そのパスを指定します（後述）。

## 使い方

本プラグインは他の Mackerel プラグインと同様に、`mackerel-agent.conf` に設定して
mackerel-agent から定期実行（既定で 1 分間隔）されることを前提としています。
最小の設定は次のとおりです。

```toml
[plugin.metrics.smart]
command = ["/usr/bin/mackerel-plugin-smart"]
```

mackerel-agent は通常 root で動作するため、smartctl の実行に必要な権限も満たされます。
SMART 情報の読み取りのみを行い、ディスクへの書き込みやセルフテストは実行しないため、
1 分間隔で実行してもストレージへの消耗はありません。

指定できるオプションは次のとおりです。

| オプション | 既定 | 説明 |
| --- | --- | --- |
| `-include` | | 収集する意味キー（カンマ区切り、グロブ可） |
| `-exclude` | | 除外する意味キー（include より優先、グロブ可） |
| `-all` | false | 情報系も含む全キーを収集します |
| `-device` | | 対象デバイスを限定します（既定は `smartctl --scan`） |
| `-smartctl-path` | `smartctl` | smartctl のパス |
| `-metric-key-prefix` | `smart` | メトリックキーのプレフィックス |
| `-timeout` | 30 | smartctl 1 回あたりのタイムアウト秒数 |

オプションを使う場合は、`command` の配列に続けて指定します。

```toml
# 代替セクタと CRC だけを収集
[plugin.metrics.smart]
command = ["/usr/bin/mackerel-plugin-smart", "-include", "reallocated_sectors,crc_errors"]
```

```toml
# グロブ指定（SCSI の read/write/verify 系をまとめて収集）
[plugin.metrics.smart]
command = ["/usr/bin/mackerel-plugin-smart", "-include", "*_uncorrected"]
```

> **グロブ指定時の注意**: 上記のように `command` を**配列形式**で指定してください。配列形式は
> mackerel-agent がシェルを介さず直接実行するため、`*_uncorrected` のようなグロブはそのまま
> プラグインに渡ります。`command = "... -include *_uncorrected"` のような**文字列形式**は
> シェル（Unix は `sh`、Windows は cmd）経由で実行され、グロブがシェルに展開・解釈される
> おそれがあります。文字列形式を使う場合は `'*_uncorrected'` のように引用符で囲んでください。

```toml
# 情報系も含めて全キーを収集し、power_on_hours だけ除外
[plugin.metrics.smart]
command = ["/usr/bin/mackerel-plugin-smart", "-all", "-exclude", "power_on_hours"]
```

Windows では、`smartctl.exe` が既定で PATH に含まれないため `-smartctl-path` でパスを指定します。
TOML の二重引用符文字列ではバックスラッシュ（円記号）をエスケープ（`\\`）してください。

```toml
[plugin.metrics.smart]
command = ["mackerel-plugin-smart.exe", "-smartctl-path", "C:\\Program Files\\smartmontools\\bin\\smartctl.exe"]
```

動作確認のために、コマンドラインから直接実行することもできます。

```sh
mackerel-plugin-smart -include '*_uncorrected'
```

## 開発

次のコマンドでテストとビルドを実行します。

```sh
make test   # testdata の録画 JSON を使ったユニットテスト
make build
```

`testdata/` には実機の `smartctl -j` 出力（SATA HDD / SATA SSD / NVMe / SAS・SCSI、
シリアルは REDACTED 済み）を収録しており、実機がなくてもパースをテストできます。
出所・ライセンス・元ファイルの対応は [testdata/README.md](testdata/README.md) を参照してください
（[prometheus-community/smartctl_exporter](https://github.com/prometheus-community/smartctl_exporter) / Apache-2.0 より採取しています）。

## ライセンス

本ソフトウェアは Apache License 2.0 で提供します。詳細は [LICENSE](LICENSE) を参照してください。
