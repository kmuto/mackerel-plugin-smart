# mackerel-plugin-smart 設計

ストレージの S.M.A.R.T. 情報を Mackerel のメトリックとして投稿するプラグイン。
特に **ストレージ故障の兆候**になる値をメトリック化することを目的とする。

---

## 1. 確定した設計方針

| 論点 | 決定 |
| --- | --- |
| メトリックの正規化 | **意味で抽象化**。ATA/NVMe/(SAS) の差異を `reallocated_sectors` などの「意味キー」に寄せる変換層を持つ |
| 投稿値 | **基本は raw カウント**（増加監視向け）。正規化値 − 閾値の `_margin` は補助的に併用。※当初は raw と正規化の二本立てだったが、正規化値そのもの（`_health`）はベンダー比較不能で冗長なため廃止し、実質ほぼ raw に収斂（§9） |
| デバイスのメトリックキー | **デバイス名 + シリアル併記**（例 `sda_WD_WCC4N0123456`）。安定識別と可読性を両立 |
| バックエンド | **`smartctl -j`（JSON）一本・全OS共通**。初版は Linux のみ実機検証 |
| 実装言語 | Go。参考: `mackerel-plugin-mysql`, `mackerel-agent-plugins/mackerel-plugin-inode` |

### スコープ

- **初版対応**: SATA/ATA（HDD/SSD）、NVMe、SAS/SCSI（`scsi_error_counter_log`, `scsi_grown_defect_list`）。
- **検証**: 開発環境が macOS で実機テスト不可のため、録画した `smartctl -j` JSON を stub として注入してテストする（§7）。

---

## 2. 前提・依存

- **smartmontools 7.0 以降**（`-j` JSON 出力が必要）。
- 実行には **root/管理者権限**が必要。mackerel-agent の実行権限（通常 root）で動く前提。
  - 権限不足や `smartctl` 不在時は、当該デバイスをスキップしログに警告を出す（プラグイン全体は落とさない）。
- Windows: smartctl 7.5 で**取得可能**（検証済み。§9）。`--scan` が返すデバイス名は NVMe でも `/dev/sda` 形式にマップされ（物理ディスクは `/dev/pd0` 等も）、`path.Base` で `sda` となりシリアル併記でキー化できる。`smartctl.exe` の絶対パスは `-smartctl-path` で指定する。
- macOS: Apple Silicon の内蔵 NVMe も smartctl 7.5 で**取得可能**（検証済み。§9）。ただし `--scan` が返すデバイス名は `/dev/...` ではなく IOKit の IOService パス（例 `IOService:/.../NS_01@1`）。`path.Base` で末尾（`NS_01@1`）を取り出しサニタイズするため、キーの可読性は低いが**シリアル併記で一意・安定**は保たれる。

---

## 3. 処理フロー

```text
1. smartctl --scan -j          → デバイス一覧 {name, type} を取得
2. 各デバイスについて
     smartctl -j -a -d <type> <name>   → フルの SMART 情報(JSON)
3. JSON を protocol (ATA / NVMe / SCSI) で分岐してパース（device-level の温度・稼働時間・総合判定は共通処理）
4. 意味キーへマッピング(§5)し、include/exclude(§6) で絞り込み
5. デバイスキー(§4)を付与して Mackerel メトリック map を構築
6. GraphDefinition(§6) と合わせて helper 経由で出力
```

---

## 4. デバイスのメトリックキー

- 形式: `<os_device>_<serial>` を基本とし、Mackerel メトリック名の許容文字 `[A-Za-z0-9_-]` 以外を `_` に置換（inode プラグインと同じサニタイズ規則。注: `.` も不可）。
  - 例: `/dev/sda`, serial `WD-WCC4N0123456` → `sda_WD_WCC4N0123456`
- シリアルを第一識別子にすることで **再起動によるデバイス名入れ替わり**でも系列が追跡できる。名前はメタ情報として併記し可読性を確保。
- シリアルが取得できない場合はデバイス名のみにフォールバックし、警告ログを出す。

---

## 5. 意味キー・マッピング表（ドラフト）

「エラーの兆候」を中心に、ATA 属性 / NVMe health log / SAS・SCSI log を共通の意味キーへ寄せる。
`default` 列が `✓` のものは **デフォルト収集セット**（include 未指定時に収集）。それ以外は `--all` または include 指定時のみ。
SCSI/SAS 固有の値は `scsi_*` フィールド由来（説明欄に出所を記載）。

### 故障兆候系（default 収集）

| 意味キー | 単位 | ATA attr (id) | NVMe field | raw | normalized | 説明 |
| --- | --- | --- | --- | :-: | :-: | --- |
| `reallocated_sectors` | integer | Reallocated_Sector_Ct (5) | — | ✓ | ✓ | 代替処理済みセクタ数。増加＝劣化 |
| `reallocated_events` | integer | Reallocated_Event_Count (196) | — | ✓ | | 代替処理イベント回数 |
| `pending_sectors` | integer | Current_Pending_Sector (197) | — | ✓ | | 代替待ちセクタ。増加＝要注意 |
| `uncorrectable_sectors` | integer | Offline_Uncorrectable (198) | — | ✓ | | 訂正不能セクタ |
| `reported_uncorrect` | integer | Reported_Uncorrect/Uncorrectable_Error_Cnt (187) | `num_err_log_entries` | ✓ | | 報告済み訂正不能エラー |
| `command_timeout` | integer | Command_Timeout (188) | — | ✓ | | コマンドタイムアウト |
| `crc_errors` | integer | UDMA_CRC_Error_Count/CRC_Error_Count (199) | — | ✓ | | 転送 CRC エラー（ケーブル起因切り分け） |
| `media_errors` | integer | — | `media_errors` | ✓ | | NVMe メディア/データ完全性エラー |
| `grown_defects` | integer | — | — | ✓ | | SCSI: `scsi_grown_defect_list`。再割当済み不良ブロック |
| `read_uncorrected` | integer | — | — | ✓ | | SCSI: `scsi_error_counter_log.read.total_uncorrected_errors` |
| `write_uncorrected` | integer | — | — | ✓ | | SCSI: `...write.total_uncorrected_errors` |
| `verify_uncorrected` | integer | — | — | ✓ | | SCSI: `...verify.total_uncorrected_errors` |
| `program_fail` | integer | Program_Fail_Cnt_Total (181) / Program_Fail_Count (171) | — | ✓ | | SSD プログラム失敗 |
| `erase_fail` | integer | Erase_Fail_Count_Total (182) / Erase_Fail_Count (172) | — | ✓ | | SSD 消去失敗 |
| `runtime_bad_block` | integer | Runtime_Bad_Block (183、名前一致必須) | — | ✓ | | 実行時不良ブロック（id 183 は SATA_Interfac_Downshift 等と衝突するため名前で裏取り） |
| `end_to_end_errors` | integer | End-to-End_Error (184、名前一致必須) | — | ✓ | | 内部データ経路エラー（id 184 は Error_Correction_Count 等と衝突） |
| `temperature` | integer(℃) | top-level `temperature.current` | top-level `temperature.current` | ✓ | | 全プロトコル共通で top-level を読む。属性 194 の raw はパック値のことがあるため使わない |
| `remaining_life_percent` | percentage | Wear_Leveling_Count (177) / Percent_Lifetime_Remain (202) の normalized | `100 - percentage_used` | | ✓ | 残寿命%（高いほど良い。方向を統一） |
| `available_spare_percent` | percentage | — | `available_spare` (+`available_spare_threshold`) | ✓ | | NVMe 予備領域残% |
| `health_passed` | integer(0/1) | `smart_status.passed` | `smart_status.passed` | ✓ | | 総合判定（0=NG） |
| `critical_warning` | integer | — | `critical_warning` (bitfield) | ✓ | | NVMe クリティカル警告 |

### 情報系（default off、`--all`/include で有効化）

| 意味キー | 単位 | ATA attr (id) | NVMe field | SCSI |
| --- | --- | --- | --- | --- |
| `power_on_hours` | integer | top-level `power_on_time.hours` | top-level `power_on_time.hours` | top-level `power_on_time.hours` |
| `power_cycles` | integer | top-level `power_cycle_count` | top-level `power_cycle_count` | `scsi_start_stop_cycle_counter.accumulated_start_stop_cycles` |
| `unsafe_shutdowns` | integer | Power-Off_Retract_Count (192)/POR_Recovery_Count (235) | `unsafe_shutdowns` | — |
| `load_cycles` | integer | Load_Cycle_Count (193) | — | `...accumulated_load_unload_cycles` |
| `bytes_written` | bytes | Total_LBAs_Written (241 / 246) × `logical_block_size` | `data_units_written` × 512000 | — |
| `warning_temp_time` | integer | — | `warning_temp_time` | — |
| `read_corrected` / `write_corrected` / `verify_corrected` | integer | — | — | `scsi_error_counter_log.<rw>.total_errors_corrected` |

> ATA 属性は id でマッチする。ただし id はベンダーで再利用される（例: id 183 は Runtime_Bad_Block の
> こともあれば SATA_Interfac_Downshift のこともある）。誤ラベルを防ぐため、衝突しやすいキー
> （runtime_bad_block, end_to_end_errors）は **id 一致に加えて属性名の部分一致を必須**にしている。
> また同じ意味で異なる id を使うベンダー向けに、複数 id を候補として登録している（先頭一致が優先）。
> `normalized` 指定のキーは `<key>_margin`（normalized value − threshold、0 に近いほど危険）のみを投稿する。
> 正規化値そのもの（旧 `<key>_health`）はベンダー独自変換で比較不能・冗長なため投稿しない。`_margin` は
> pre-fail 属性の「閾値割れ手前」を捉える早期警告で、`health_passed`（集約判定）を補完する位置づけ。
> raw カウントが明快な属性（reallocated 等）は raw 増加監視が第一線、`_margin` は補助。

---

## 6. include/exclude とグラフ定義

### include/exclude の意味論

意味キー（§5）に対して作用させる。属性 ID やデバイス名ではない。

1. **include を先に適用（ホワイトリスト）→ その結果から exclude で削る。競合時は exclude が勝つ。**
2. **include 未指定 = デフォルト収集セット**（故障兆候系）を対象。
3. `--all` でデフォルト off の情報系も含む全キーを対象にしてから include/exclude を適用。
4. 指定はカンマ区切り。各要素は**グロブ**（shell 形式）として全キーに照合する（`*_errors`, `read_*`, `*_uncorrected` 等）。ワイルドカードなしは完全一致。include がどのキーにもマッチしなければ警告ログを出す。

```sh
-include reallocated_sectors,crc_errors    # この2つだけ
-exclude temperature                       # デフォルトから温度を除外
-all -exclude power_on_hours               # 全部から power_on_hours を除外
-include '*_uncorrected'                   # SCSI の read/write/verify 系をまとめて
-all -exclude '*_corrected'                # 巨大な corrected カウンタを一括除外
```

### グラフ定義（グラフボードのまとめ方）

メトリックキー形式: `smart.<group>.<device>.<metric>`、グラフキー: `smart.<group>.#`（`#` = device）。
inode プラグインと同じワイルドカード流儀。

| グラフキー | ラベル | 重ねるメトリック |
| --- | --- | --- |
| `smart.error_sectors.#` | SMART Error Sectors | reallocated_sectors, reallocated_events, pending_sectors, uncorrectable_sectors, grown_defects |
| `smart.io_errors.#` | SMART I/O Errors | crc_errors, reported_uncorrect, command_timeout, media_errors, read/write/verify_uncorrected |
| `smart.corrected_errors.#` | SMART Corrected Errors | read/write/verify_corrected（情報系・default off） |
| `smart.flash_errors.#` | SMART Flash Errors | program_fail, erase_fail, runtime_bad_block, end_to_end_errors |
| `smart.temperature.#` | SMART Temperature | temperature |
| `smart.wear.#` | SMART Wear/Life | remaining_life_percent, available_spare_percent |
| `smart.health_margin.#` | SMART Health Margin | `<key>_margin` 各種（normalized value − thresh） |
| `smart.status.#` | SMART Status | health_passed, critical_warning |
| `smart.lifetime.#` | SMART Lifetime | power_on_hours, power_cycles, unsafe_shutdowns, load_cycles |
| `smart.written.#` | SMART Bytes Written | bytes_written（unit: bytes。桁が大きいため専用グラフに分離） |

> グラフ定義は選択中のキーに対応するグラフのみ出力する。デフォルト（故障兆候セット）では
> error_sectors / io_errors / flash_errors / temperature / wear / status / health_margin の 7 グラフ
> （corrected_errors・lifetime・written は情報系のため含まれない）。
>
> 数値はいずれも累積値（gauge）として投稿。「新規エラーの発生」は Mackerel の監視ルール（増加監視）側で検知する方針とし、プラグインでの diff 化はしない。

---

## 7. 実装構成とテスト戦略

```text
mackerel-plugin-smart/
├── main.go            # mpsmart.Do() を呼ぶだけ
├── go.mod
├── Makefile
├── lib/
│   ├── smart.go       # SmartPlugin: GraphDefinition / FetchMetrics / Do
│   ├── backend.go     # Backend interface（scan / collect）と smartctl 実装
│   ├── parse.go       # JSON → 意味キー変換（ATA/NVMe/SCSI 分岐）
│   ├── mapping.go     # §5 のマッピング表（単一の真実）
│   └── smart_test.go  # testdata の JSON を stub 注入してテスト
└── testdata/
    ├── sata-hdd-wdc-wd20efrx.json       # 実機 smartctl -j 出力(SATA HDD)
    ├── sata-ssd-samsung-mz7wd240.json   # 実機 smartctl -j 出力(SATA SSD)
    ├── nvme-intel-ssdpe2kx020t8.json    # 実機 smartctl -j 出力(NVMe)
    ├── scsi-sas-seagate-st373453lc.json # 実機 smartctl -j 出力(SAS/SCSI, 非ゼロエラー)
    └── scsi-sas-hitachi-h109060.json    # 実機 smartctl -j 出力(SAS/SCSI, start/stop カウンタ)
```

- **Backend を interface 化**し、本番は `smartctl` を exec、テストは testdata の JSON を返す stub を注入する（mysql プラグインの stub テキスト方式と同発想）。
- テスト項目:
  - `GraphDefinition()` のグラフ数・メトリック数の固定値テスト。
  - 各 testdata JSON をパースし、意味キーの値が期待通りか（例: WDC HDD の `reallocated_sectors`=0, `temperature`=34, `power_on_hours`=47657）。
  - デバイスキー生成とサニタイズ。
  - include/exclude の優先順位（exclude 勝ち）と `--all` 挙動。
  - SCSI/SAS: grown_defects・read/write/verify_uncorrected・start/stop 由来の power_cycles/load_cycles（例: Seagate で `grown_defects`=260, `write_uncorrected`=535）。
- testdata は smartmontools 系 OSS（prometheus-community/smartctl_exporter）の実機フィクスチャから採取（serial は REDACTED 済み）。SATA/NVMe/SCSI を収録済み。

---

## 8. CLI オプション（案）

| オプション | 説明 |
| --- | --- |
| `-include` | 収集する意味キー（カンマ区切り） |
| `-exclude` | 除外する意味キー（exclude 優先） |
| `-all` | 情報系も含む全キーを対象 |
| `-device` | 対象デバイスを限定（省略時は `--scan` 全件） |
| `-smartctl-path` | smartctl のパス（既定 `smartctl`） |
| `-metric-key-prefix` | メトリックキーのプレフィックス（既定 `smart`） |
| `-timeout` | smartctl 1 回あたりのタイムアウト秒数（既定 30） |

### 実行の堅牢性

- `smartctl` 実行は `-timeout`（既定 30 秒）で打ち切る（不良デバイスでのハング回避）。
- `smartctl` の stderr を捕捉し、ハード失敗時はエラーに畳み込んでログに残す（bitmask 非ゼロ＋出力ありは正常扱い）。
- デバイスがあるのに**全件 collect/parse 失敗**した場合は `FetchMetrics` がエラーを返す（「動いたが 0 件」を検知可能に）。デバイス 0 件は警告のみで非エラー。

---

## 9. 未決・次アクション

- 現時点で実機未確認の主要プラットフォームは特になし（Linux/macOS/Windows を確認済み）。SAS/SCSI の実機は smartctl_exporter フィクスチャでのみ検証。

### 対応済み

- ~~Linux 実機確認・ベンダー別 ATA 属性 ID~~ → smartctl 7.4 / Debian で SATA HDD (WD)・SATA SSD (Crucial/Micron)・NVMe (Intel) の 3 台を検証。Crucial SSD が Samsung 系と異なる ID 体系を使うことが判明し、以下を修正:
  - ベンダー別 ID を候補追加: program_fail=181/**171**, erase_fail=182/**172**, remaining_life=177/**202**, bytes_written=241/**246**。
  - **id 衝突による誤ラベルを属性名の裏取りで防止**: id 183 (SATA_Interfac_Downshift)・id 184 (Error_Correction_Count) を runtime_bad_block / end_to_end_errors として誤報しない。
  - 温度は属性 194 の raw がパック値（例 `244814053403 = "27 (Min/Max 14/57)"`）だが、top-level `temperature.current` を使う設計により正しく 27 を取得できることを実データで確認。

- ~~Windows 実機確認~~ → smartctl 7.5 / Windows 11 の NVMe (KIOXIA) で検証済み。確認できた挙動:
  - `--scan -j` が NVMe を `/dev/sda` にマップして返し、collect で health log を取得。デバイスキーは `sda_<serial>` で一意・安定。
  - `nvme_smart_health_information_log.temperature_sensors` のような**非数値（配列）フィールド**を含むため、NVMe ログを `map[string]json.RawMessage` で受けて数値フィールドのみ遅延パースするよう修正（このフィクスチャが回帰を固定）。
  - 非ゼロの `media_errors` を含むサンプルで故障兆候系の収集も確認。

- ~~normalized の `_health`/`_margin` 二本立てが過剰~~ → ベンダー比較不能で冗長な `_health`（正規化値そのもの）を**廃止**。`_margin`（value − thresh）のみを残し、pre-fail 属性の早期警告（`health_passed` の補完）と位置づけ直した。`normalized` 機構は残し、将来 Seek_Error_Rate 等「raw が無意味な属性」で有効化できる。

- ~~macOS 実機確認~~ → smartctl 7.5 / Apple Silicon 内蔵 NVMe (APPLE SSD) で **scan→collect→出力の全経路を検証済み**。確認できた挙動:
  - `--scan -j` が IOService パスを返し、`-d nvme` 付き collect で health log を取得。デバイスキーは `NS_01_1_<serial>` となり一意・安定。
  - 取得時に `smartctl.exit_status=4`（Error Log 読取り失敗の警告で bitmask 非ゼロ）になるが、`runSmartctl` の ExitError 許容により全データを取得できる。
  - デフォルト収集・`-all`・グロブ（`-include '*_percent'`）・`bytes_written`（`data_units_written × 512000`）の正当性をすべて実機で確認。

- ~~グロブ指定の include/exclude~~ → 実装済み（shell グロブを全キーに照合）。
- ~~SCSI の `total_errors_corrected` は巨大値になりやすい~~ → corrected 系は専用グラフ `corrected_errors`（default off）に分離。さらに単位不整合のあった `total_lbas_written`（ATA=LBA / NVMe=512000 バイト単位）を **`bytes_written`（bytes 正規化）** に統一し、専用グラフ `written` へ分離して lifetime グラフのスケール破綻を回避。
