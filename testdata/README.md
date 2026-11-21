# testdata — SMART サンプル JSON の出所

このディレクトリの `*.json` は、実機の `smartctl -j` 出力フィクスチャです。
パーサのユニットテスト（実機なし）に使用します。出所は 2 系統あります。

1. **prometheus-community/smartctl_exporter 由来**（下表の大半）。配布元時点でシリアルは `REDACTED` 済み。
2. **本リポジトリで自採取・匿名化**（`nvme-macos-apple-dummy.json`, `nvme-windows-kioxia-dummy.json`）。
   実機の内蔵 NVMe を `smartctl 7.5` で採取したもので、シリアル・ファームウェア・PCI/OUI/EUI などの
   識別子・時刻・計測値を**すべてダミー値に置換**済み（実データは含まない）。各 OS 固有の挙動を
   回帰テストで押さえるために残している。
   - macOS/Apple Silicon: デバイス名が IOKit の IOService パスであること、`smartctl.exit_status=4`
     （Error Log 読取り失敗の警告）。
   - Windows: デバイス名が `/dev/sda` にマップされること、`temperature_sensors` のような非数値
     （配列）フィールドを含むこと、非ゼロの `media_errors` を持つこと。
   - Linux (Crucial/Micron SSD): ベンダー別の ATA 属性 ID（program/erase fail=171/172、
     残寿命=202、Total_LBAs_Written=246）と、id 183/184 が別属性に再利用される衝突ケース。
     `sata-ssd-crucial-mx200-linux-dummy.json` は属性テーブルを実データのまま残し、識別子のみダミー化。

- ライセンス: Apache License, Version 2.0
  （<https://github.com/prometheus-community/smartctl_exporter/blob/master/LICENSE>）
- 配布元 testdata: <https://github.com/prometheus-community/smartctl_exporter/tree/master/testdata>

## ファイル対応表

| 本リポジトリのファイル | デバイス種別 | 配布元の元ファイル名 |
| --- | --- | --- |
| `sata-hdd-wdc-wd20efrx.json` | SATA HDD (ATA) | `WDC_WD20EFRX-68EUZN0_17.json` |
| `sata-ssd-samsung-mz7wd240.json` | SATA SSD (ATA) | `SAMSUNG_MZ7WD240HAFV-00003_21.json` |
| `nvme-intel-ssdpe2kx020t8.json` | NVMe | `nvme-null-INTEL_SSDPE2KX020T8-nvme2.json` |
| `scsi-sas-seagate-st373453lc.json` | SAS/SCSI | `SEAGATE_ST373453LC_26.json` |
| `scsi-sas-hitachi-h109060.json` | SAS/SCSI | `HITACHI_H109060SESUN600G_9.json` |
| `nvme-macos-apple-dummy.json` | NVMe (macOS) | 自採取・匿名化（出所 2。値はダミー） |
| `nvme-windows-kioxia-dummy.json` | NVMe (Windows) | 自採取・匿名化（出所 2。値はダミー） |
| `sata-ssd-crucial-mx200-linux-dummy.json` | SATA SSD (Linux, Micron ID 体系) | 自採取・匿名化（出所 2。属性は実データ、識別子のみダミー） |

出所 1 の元ファイルは内容を変更せずリネームのみ行っています（リネーム規則は
`<種別>-<ベンダー>-<モデル>.json`）。出所 2 は構造のみ実機由来で、値はダミーです。
