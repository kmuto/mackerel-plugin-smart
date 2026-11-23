package mpsmart

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/mackerelio/golib/logging"
)

// quietLogs suppresses the plugin's WARNING logs for tests that intentionally
// exercise failure paths, so they don't clutter `go test` output. Restored after.
func quietLogs(t *testing.T) {
	logging.SetLogLevel(logging.ERROR)
	t.Cleanup(func() { logging.SetLogLevel(logging.INFO) })
}

// fileBackend serves recorded smartctl JSON from testdata.
type fileBackend struct {
	devices []Device
	dir     string
	files   map[string]string // device name -> testdata file
}

func (b *fileBackend) Scan() ([]Device, error) { return b.devices, nil }
func (b *fileBackend) Collect(d Device) ([]byte, error) {
	return os.ReadFile(filepath.Join(b.dir, b.files[d.Name]))
}

func loadMetrics(t *testing.T, file string) *DeviceMetrics {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "testdata", file))
	if err != nil {
		t.Fatalf("read testdata: %s", err)
	}
	dm, err := parseMetrics(raw)
	if err != nil {
		t.Fatalf("parse: %s", err)
	}
	return dm
}

func assertMetrics(t *testing.T, dm *DeviceMetrics, want map[string]float64) {
	t.Helper()
	for k, v := range want {
		got, ok := dm.Metrics[k]
		if !ok {
			t.Errorf("metric %q missing", k)
			continue
		}
		if got != v {
			t.Errorf("metric %q = %v, want %v", k, got, v)
		}
	}
}

func TestParseATA_HDD(t *testing.T) {
	dm := loadMetrics(t, "sata-hdd-wdc-wd20efrx.json")
	if dm.Name != "sdb" {
		t.Errorf("Name = %q, want sdb", dm.Name)
	}
	assertMetrics(t, dm, map[string]float64{
		"temperature":         34,
		"power_on_hours":      47657,
		"power_cycles":        3,
		"health_passed":       1,
		"reallocated_sectors": 0,
		"pending_sectors":     0,
		"crc_errors":          0,
	})
	// reallocated_sectors is normalized: margin = value(200) - thresh(140) = 60.
	// The bare normalized value (_health) must NOT be emitted.
	assertMetrics(t, dm, map[string]float64{
		"reallocated_sectors_margin": 60,
	})
	if _, ok := dm.Metrics["reallocated_sectors_health"]; ok {
		t.Errorf("_health should no longer be emitted")
	}
}

func TestParseATA_SSD(t *testing.T) {
	dm := loadMetrics(t, "sata-ssd-samsung-mz7wd240.json")
	if dm.Name != "sda" {
		t.Errorf("Name = %q, want sda", dm.Name)
	}
	assertMetrics(t, dm, map[string]float64{
		"temperature":            27,
		"power_on_hours":         84619,
		"power_cycles":           6,
		"crc_errors":             0,
		"remaining_life_percent": 91,                 // Wear_Leveling_Count (177) normalized value
		"bytes_written":          216456537880 * 512, // Total_LBAs_Written (241) * logical_block_size
	})
	// Name-guard POSITIVE side: on this Samsung drive id 183/184 ARE legitimately
	// Runtime_Bad_Block / End-to-End_Error, so the guard must accept them (the
	// Micron test covers the rejection side). Guards too strict would drop these.
	assertMetrics(t, dm, map[string]float64{
		"runtime_bad_block": 0,
		"end_to_end_errors": 0,
	})
}

func TestParseNVMe(t *testing.T) {
	dm := loadMetrics(t, "nvme-intel-ssdpe2kx020t8.json")
	if dm.Name != "nvme2" {
		t.Errorf("Name = %q, want nvme2", dm.Name)
	}
	assertMetrics(t, dm, map[string]float64{
		"temperature":             29,
		"power_on_hours":          36959,
		"power_cycles":            31,
		"health_passed":           1,
		"media_errors":            0,
		"reported_uncorrect":      0,
		"available_spare_percent": 100,
		"remaining_life_percent":  78, // 100 - percentage_used(22)
		"critical_warning":        0,
		"unsafe_shutdowns":        21,
		"bytes_written":           2643181154 * 512000, // data_units_written * 512000
	})
}

// TestParseNVMe_macOS covers the macOS/Apple Silicon case: the device name is an
// IOKit IOService path (not /dev/...), and smartctl returns exit_status=4.
// Fixture values are dummied (see testdata/README.md).
func TestParseNVMe_macOS(t *testing.T) {
	dm := loadMetrics(t, "nvme-macos-apple-dummy.json")
	if dm.Name != "NS_01@1" {
		t.Errorf("Name = %q, want NS_01@1 (path.Base of IOService path)", dm.Name)
	}
	if got := dm.DeviceKey(); got != "NS_01_1_DUMMYSERIAL0001" {
		t.Errorf("DeviceKey = %q, want NS_01_1_DUMMYSERIAL0001", got)
	}
	assertMetrics(t, dm, map[string]float64{
		"temperature":             40,
		"power_on_hours":          1000,
		"power_cycles":            100,
		"health_passed":           1,
		"media_errors":            0,
		"available_spare_percent": 100,
		"remaining_life_percent":  90, // 100 - percentage_used(10)
		"unsafe_shutdowns":        5,
		"bytes_written":           1000000 * 512000,
	})
}

// TestParseNVMe_Windows covers the Windows case: smartctl maps the NVMe drive to
// /dev/sda, and this fixture carries non-zero error indicators (media_errors).
// Fixture values are dummied (see testdata/README.md).
func TestParseNVMe_Windows(t *testing.T) {
	dm := loadMetrics(t, "nvme-windows-kioxia-dummy.json")
	if dm.Name != "sda" {
		t.Errorf("Name = %q, want sda (path.Base of /dev/sda)", dm.Name)
	}
	if got := dm.DeviceKey(); got != "sda_DUMMYSERIAL0002" {
		t.Errorf("DeviceKey = %q, want sda_DUMMYSERIAL0002", got)
	}
	assertMetrics(t, dm, map[string]float64{
		"temperature":             37,
		"power_on_hours":          2000,
		"power_cycles":            50,
		"health_passed":           1,
		"media_errors":            150, // non-zero error indicator
		"reported_uncorrect":      160, // num_err_log_entries
		"available_spare_percent": 100,
		"remaining_life_percent":  99, // 100 - percentage_used(1)
		"unsafe_shutdowns":        3,
		"bytes_written":           2000000 * 512000,
	})
}

// TestParseATA_MicronVendorIDs covers a Micron/Crucial SSD whose attribute IDs
// differ from the Samsung-style layout: program/erase fail at 171/172, wear at
// 202, bytes written at 246, and IDs 183/184 reused for unrelated attributes.
// Fixture values are from a real Linux smartctl dump with identifiers dummied.
func TestParseATA_MicronVendorIDs(t *testing.T) {
	dm := loadMetrics(t, "sata-ssd-crucial-mx200-linux-dummy.json")
	if dm.Name != "sdb" {
		t.Errorf("Name = %q, want sdb", dm.Name)
	}
	assertMetrics(t, dm, map[string]float64{
		"temperature":            27,                // top-level, NOT the packed raw 244814053403
		"program_fail":           0,                 // id 171
		"erase_fail":             0,                 // id 172
		"reported_uncorrect":     0,                 // id 187
		"remaining_life_percent": 77,                // id 202 Percent_Lifetime_Remain (normalized)
		"bytes_written":          63011647831 * 512, // id 246 Total_LBAs_Written * block size
	})
	// id 183 is SATA_Interfac_Downshift here (not Runtime_Bad_Block) and id 184 is
	// Error_Correction_Count (not End-to-End_Error): the name guard must reject both.
	if _, ok := dm.Metrics["runtime_bad_block"]; ok {
		t.Errorf("runtime_bad_block must not be set from SATA_Interfac_Downshift (id 183)")
	}
	if _, ok := dm.Metrics["end_to_end_errors"]; ok {
		t.Errorf("end_to_end_errors must not be set from Error_Correction_Count (id 184)")
	}
}

func TestParseSCSI(t *testing.T) {
	dm := loadMetrics(t, "scsi-sas-seagate-st373453lc.json")
	if dm.Name != "sdb" {
		t.Errorf("Name = %q, want sdb", dm.Name)
	}
	assertMetrics(t, dm, map[string]float64{
		"temperature":       33,
		"power_on_hours":    102880,
		"health_passed":     1,
		"grown_defects":     260,
		"read_uncorrected":  1,
		"write_uncorrected": 535,
		"read_corrected":    5330297,
	})
	// verify counters are absent in this sample -> must not be emitted
	if _, ok := dm.Metrics["verify_uncorrected"]; ok {
		t.Errorf("verify_uncorrected should be absent")
	}
}

func TestParseSCSI_StartStop(t *testing.T) {
	dm := loadMetrics(t, "scsi-sas-hitachi-h109060.json")
	assertMetrics(t, dm, map[string]float64{
		"grown_defects": 0,
		"power_cycles":  45,   // accumulated_start_stop_cycles
		"load_cycles":   2227, // accumulated_load_unload_cycles
	})
}

// TestParseHealthFailed covers the irregular that actually matters for a health
// monitor: a drive whose SMART self-assessment has FAILED. No recorded fixture
// is in this state, so the input is synthesized. It also exercises a negative
// margin (normalized value below its threshold = past the vendor trip point).
func TestParseHealthFailed(t *testing.T) {
	raw := []byte(`{
      "device": {"name": "/dev/sdz", "protocol": "ATA"},
      "serial_number": "FAILING01",
      "smart_status": {"passed": false},
      "temperature": {"current": 55},
      "ata_smart_attributes": {"table": [
        {"id": 5, "name": "Reallocated_Sector_Ct", "value": 120, "worst": 120, "thresh": 140, "raw": {"value": 1200}},
        {"id": 197, "name": "Current_Pending_Sector", "value": 100, "worst": 100, "thresh": 0, "raw": {"value": 48}}
      ]}
    }`)
	dm, err := parseMetrics(raw)
	if err != nil {
		t.Fatalf("parse: %s", err)
	}
	assertMetrics(t, dm, map[string]float64{
		"health_passed":              0,    // the whole point: failed assessment -> 0
		"reallocated_sectors":        1200, // raw count, not the normalized value
		"pending_sectors":            48,
		"reallocated_sectors_margin": -20, // value(120) - thresh(140): past the trip point
	})
}

// runSmartctl robustness: smartctl's exit status is a bitmask (non-zero even on
// success-with-warnings), a hard failure should surface stderr, and a hang must
// be bounded by the timeout. These exercise the exec path, which fixtures cannot.
func TestRunSmartctl_ToleratesExitStatusWithOutput(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a POSIX shell")
	}
	out, err := runSmartctl("/bin/sh", 5*time.Second, "-c", `printf '{"ok":1}'; exit 4`)
	if err != nil {
		t.Fatalf("exit 4 with output should be tolerated, got err: %v", err)
	}
	if string(out) != `{"ok":1}` {
		t.Errorf("out = %q, want JSON", out)
	}
}

func TestRunSmartctl_FoldsStderrOnHardFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a POSIX shell")
	}
	_, err := runSmartctl("/bin/sh", 5*time.Second, "-c", "echo permission denied >&2; exit 2")
	if err == nil {
		t.Fatal("hard failure with no output should return an error")
	}
	if !strings.Contains(err.Error(), "permission denied") {
		t.Errorf("stderr should be folded into the error, got: %v", err)
	}
}

func TestRunSmartctl_Timeout(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs the sleep command")
	}
	// Run `sleep` directly (not via a shell): CommandContext only kills the direct
	// child, and a shell like dash forks sleep as a grandchild that would outlive
	// the kill and block Wait until it finishes. Production runs smartctl directly.
	start := time.Now()
	_, err := runSmartctl("sleep", 50*time.Millisecond, "5")
	elapsed := time.Since(start)

	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Errorf("expected a timeout error, got: %v", err)
	}
	// The point of the timeout: the hang must be bounded, not run to sleep's 5s.
	if elapsed > 2*time.Second {
		t.Errorf("timeout did not abort promptly: took %s", elapsed)
	}
}

func TestDeviceKey(t *testing.T) {
	dm := &DeviceMetrics{Name: "sda", Serial: "WD-WCC4N/0123"}
	if got := dm.DeviceKey(); got != "sda_WD-WCC4N_0123" {
		t.Errorf("DeviceKey = %q, want sda_WD-WCC4N_0123", got)
	}
}

func TestSelectedKeys_IncludeExcludeConflict(t *testing.T) {
	p := &SmartPlugin{Include: []string{"crc_errors", "temperature"}, Exclude: []string{"temperature"}}
	sel := p.selectedKeys()
	if !sel["crc_errors"] {
		t.Errorf("crc_errors should be selected")
	}
	if sel["temperature"] {
		t.Errorf("temperature should be excluded (exclude wins)")
	}
	if len(sel) != 1 {
		t.Errorf("selected = %d keys, want 1", len(sel))
	}
}

func TestSelectedKeys_All(t *testing.T) {
	p := &SmartPlugin{All: true}
	sel := p.selectedKeys()
	if !sel["power_on_hours"] {
		t.Errorf("-all should include informational key power_on_hours")
	}
	if len(sel) != len(metricDefs) {
		t.Errorf("selected = %d, want %d", len(sel), len(metricDefs))
	}
}

func TestSelectedKeys_IncludeGlob(t *testing.T) {
	p := &SmartPlugin{Include: []string{"*_uncorrected"}}
	sel := p.selectedKeys()
	for _, k := range []string{"read_uncorrected", "write_uncorrected", "verify_uncorrected"} {
		if !sel[k] {
			t.Errorf("%s should match glob", k)
		}
	}
	if sel["crc_errors"] {
		t.Errorf("crc_errors should not match *_uncorrected")
	}
	if len(sel) != 3 {
		t.Errorf("selected = %d keys, want 3 (%v)", len(sel), keysOf(sel))
	}
}

func TestSelectedKeys_ExcludeGlob(t *testing.T) {
	p := &SmartPlugin{All: true, Exclude: []string{"*_corrected", "*_uncorrected"}}
	sel := p.selectedKeys()
	for _, k := range []string{"read_corrected", "write_corrected", "read_uncorrected"} {
		if sel[k] {
			t.Errorf("%s should be excluded by glob", k)
		}
	}
	if !sel["grown_defects"] {
		t.Errorf("grown_defects should remain selected")
	}
}

func TestGraphDefinition_Default(t *testing.T) {
	p := &SmartPlugin{}
	g := p.GraphDefinition()
	// Intent-based (not a brittle count): the failure-indicator graphs are present,
	// the informational ones are not, and the dropped bare-normalized graph is gone.
	for _, want := range []string{
		"smart.error_sectors.#", "smart.io_errors.#", "smart.flash_errors.#",
		"smart.temperature.#", "smart.wear.#", "smart.status.#", "smart.health_margin.#",
	} {
		if _, ok := g[want]; !ok {
			t.Errorf("default graph %q missing (%v)", want, keysOf(g))
		}
	}
	for _, absent := range []string{
		"smart.lifetime.#", "smart.written.#", "smart.corrected_errors.#", "smart.health.#",
	} {
		if _, ok := g[absent]; ok {
			t.Errorf("graph %q must not appear in the default definition", absent)
		}
	}
}

func TestFetchMetrics_NVMe(t *testing.T) {
	b := &fileBackend{
		dir:     filepath.Join("..", "testdata"),
		devices: []Device{{Name: "/dev/nvme2", Type: "nvme"}},
		files:   map[string]string{"/dev/nvme2": "nvme-intel-ssdpe2kx020t8.json"},
	}
	p := &SmartPlugin{Backend: b}
	m, err := p.FetchMetrics()
	if err != nil {
		t.Fatalf("FetchMetrics: %s", err)
	}
	key := "smart.io_errors.nvme2_REDACTED.media_errors"
	if _, ok := m[key]; !ok {
		t.Errorf("missing %q in %v", key, m)
	}
}

func TestFetchMetrics_MultipleDevices(t *testing.T) {
	b := &fileBackend{
		dir: filepath.Join("..", "testdata"),
		devices: []Device{
			{Name: "/dev/sda", Type: "sat"},
			{Name: "/dev/nvme2", Type: "nvme"},
			{Name: "/dev/sdb", Type: "scsi"},
		},
		files: map[string]string{
			"/dev/sda":   "sata-ssd-samsung-mz7wd240.json",
			"/dev/nvme2": "nvme-intel-ssdpe2kx020t8.json",
			"/dev/sdb":   "scsi-sas-seagate-st373453lc.json",
		},
	}
	p := &SmartPlugin{Backend: b}
	m, err := p.FetchMetrics()
	if err != nil {
		t.Fatalf("FetchMetrics: %s", err)
	}
	// each device must contribute metrics under its own distinct device key
	want := []string{
		"smart.temperature.sda_REDACTED.temperature",     // SATA SSD (samsung)
		"smart.io_errors.nvme2_REDACTED.media_errors",    // NVMe (intel)
		"smart.error_sectors.sdb_REDACTED.grown_defects", // SAS/SCSI (seagate)
	}
	for _, k := range want {
		if _, ok := m[k]; !ok {
			t.Errorf("missing %q; got keys %v", k, keysOf(m))
		}
	}
}

func TestFetchMetrics_AllDevicesFail(t *testing.T) {
	quietLogs(t) // this test intentionally triggers a collect-failure warning
	b := &fileBackend{
		dir:     filepath.Join("..", "testdata"),
		devices: []Device{{Name: "/dev/nope", Type: "nvme"}},
		files:   map[string]string{}, // no file -> Collect returns an error
	}
	p := &SmartPlugin{Backend: b}
	if _, err := p.FetchMetrics(); err == nil {
		t.Errorf("expected error when all devices fail, got nil")
	}
}

func TestFetchMetrics_NoDevices(t *testing.T) {
	quietLogs(t) // this test intentionally triggers a "no devices" warning
	p := &SmartPlugin{Backend: &fileBackend{devices: nil}}
	m, err := p.FetchMetrics()
	if err != nil {
		t.Errorf("no devices should not be an error, got %s", err)
	}
	if len(m) != 0 {
		t.Errorf("expected empty metrics, got %v", m)
	}
}

func keysOf[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
