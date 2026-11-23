package mpsmart

// metricDef maps one semantic metric key to its source(s) in smartctl JSON and
// to its Mackerel graph grouping. This table is the single source of truth for
// §5 (mapping) and §6 (graphs) of DESIGN.md.
//
//   - ataIDs:     ATA S.M.A.R.T. attribute IDs; the first one present wins.
//   - ataName:    optional lowercase substring the matched ATA attribute's name
//     must contain. ATA attribute IDs are vendor-reused (e.g. id 183 is
//     Runtime_Bad_Block on some drives but SATA_Interfac_Downshift on others),
//     so this guards against mislabeling across vendors.
//   - nvmeField:  key under nvme_smart_health_information_log.
//   - special:    value is derived in parse.go rather than by generic lookup
//     (top-level fields, computed values, etc.).
//   - scsi:       value is set by parseSCSI from scsi_* fields.
//   - normalized: also emit <key>_margin (normalized value - threshold) as an
//     early-warning headroom ahead of health_passed. Reserve this for pre-fail
//     attributes with a meaningful threshold; the bare normalized value is
//     vendor-opaque and not emitted.
type metricDef struct {
	key        string
	graph      string
	label      string
	defaultOn  bool
	normalized bool
	special    bool
	scsi       bool
	ataIDs     []int
	ataName    string
	nvmeField  string
}

// metricDefs is ordered so GraphDefinition output is deterministic.
var metricDefs = []metricDef{
	// --- failure-indicator metrics (collected by default) ---
	{key: "reallocated_sectors", graph: "error_sectors", label: "Reallocated Sectors", defaultOn: true, normalized: true, ataIDs: []int{5}},
	{key: "reallocated_events", graph: "error_sectors", label: "Reallocated Events", defaultOn: true, ataIDs: []int{196}},
	{key: "pending_sectors", graph: "error_sectors", label: "Pending Sectors", defaultOn: true, ataIDs: []int{197}},
	{key: "uncorrectable_sectors", graph: "error_sectors", label: "Uncorrectable Sectors", defaultOn: true, ataIDs: []int{198}},

	{key: "crc_errors", graph: "io_errors", label: "CRC Errors", defaultOn: true, ataIDs: []int{199}},
	{key: "reported_uncorrect", graph: "io_errors", label: "Reported Uncorrect", defaultOn: true, ataIDs: []int{187}, nvmeField: "num_err_log_entries"},
	{key: "command_timeout", graph: "io_errors", label: "Command Timeout", defaultOn: true, ataIDs: []int{188}},
	{key: "media_errors", graph: "io_errors", label: "Media Errors", defaultOn: true, nvmeField: "media_errors"},

	// SCSI/SAS uncorrected error counters (set by parseSCSI; see scsi_error_counter_log)
	{key: "read_uncorrected", graph: "io_errors", label: "Read Uncorrected", defaultOn: true, scsi: true},
	{key: "write_uncorrected", graph: "io_errors", label: "Write Uncorrected", defaultOn: true, scsi: true},
	{key: "verify_uncorrected", graph: "io_errors", label: "Verify Uncorrected", defaultOn: true, scsi: true},

	{key: "program_fail", graph: "flash_errors", label: "Program Fail", defaultOn: true, ataIDs: []int{181, 171}},
	{key: "erase_fail", graph: "flash_errors", label: "Erase Fail", defaultOn: true, ataIDs: []int{182, 172}},
	{key: "runtime_bad_block", graph: "flash_errors", label: "Runtime Bad Block", defaultOn: true, ataIDs: []int{183}, ataName: "bad_block"},
	{key: "end_to_end_errors", graph: "flash_errors", label: "End-to-End Errors", defaultOn: true, ataIDs: []int{184}, ataName: "end-to-end"},

	{key: "grown_defects", graph: "error_sectors", label: "Grown Defects", defaultOn: true, scsi: true}, // SCSI/SAS reassigned bad sectors

	// temperature/power_on_hours/power_cycles are read from top-level JSON fields in
	// parse.go (not from ataIDs/nvmeField). The ATA raw of attr 194 is often a packed
	// value (e.g. "27 (Min/Max 14/57)"), so top-level temperature.current is used.
	{key: "temperature", graph: "temperature", label: "Temperature", defaultOn: true, special: true},

	{key: "remaining_life_percent", graph: "wear", label: "Remaining Life", defaultOn: true, special: true},
	{key: "available_spare_percent", graph: "wear", label: "Available Spare", defaultOn: true, nvmeField: "available_spare"},

	{key: "health_passed", graph: "status", label: "Health Passed", defaultOn: true, special: true},
	{key: "critical_warning", graph: "status", label: "Critical Warning", defaultOn: true, nvmeField: "critical_warning"},

	// --- informational metrics (off by default; -all or -include to enable) ---
	{key: "power_on_hours", graph: "lifetime", label: "Power On Hours", special: true},
	{key: "power_cycles", graph: "lifetime", label: "Power Cycles", special: true},
	{key: "unsafe_shutdowns", graph: "lifetime", label: "Unsafe Shutdowns", ataIDs: []int{192, 235}, nvmeField: "unsafe_shutdowns"},
	{key: "load_cycles", graph: "lifetime", label: "Load Cycles", scsi: true, ataIDs: []int{193}},
	{key: "warning_temp_time", graph: "lifetime", label: "Warning Temp Time", nvmeField: "warning_temp_time"},

	// bytes_written: normalized to bytes (ATA LBAs * block size, NVMe units * 512000);
	// isolated in its own graph so its huge magnitude does not crush smaller lifetime metrics.
	{key: "bytes_written", graph: "written", label: "Bytes Written", special: true},

	// SCSI/SAS corrected error counters (soft errors; off by default)
	{key: "read_corrected", graph: "corrected_errors", label: "Read Corrected", scsi: true},
	{key: "write_corrected", graph: "corrected_errors", label: "Write Corrected", scsi: true},
	{key: "verify_corrected", graph: "corrected_errors", label: "Verify Corrected", scsi: true},
}

// graphMeta holds label/unit per graph group (the "<group>" in smart.<group>.#).
var graphMeta = map[string]struct {
	label string
	unit  string
}{
	"error_sectors":    {"SMART Error Sectors", "integer"},
	"io_errors":        {"SMART I/O Errors", "integer"},
	"corrected_errors": {"SMART Corrected Errors", "integer"},
	"flash_errors":     {"SMART Flash Errors", "integer"},
	"temperature":      {"SMART Temperature", "integer"},
	"wear":             {"SMART Wear/Life", "percentage"},
	"status":           {"SMART Status", "integer"},
	"health_margin":    {"SMART Health Margin", "integer"},
	"lifetime":         {"SMART Lifetime", "integer"},
	"written":          {"SMART Bytes Written", "bytes"},
}
