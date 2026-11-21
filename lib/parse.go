package mpsmart

import (
	"encoding/json"
	"path"
	"regexp"
	"strings"
)

type ataAttr struct {
	ID     int    `json:"id"`
	Name   string `json:"name"`
	Value  *int64 `json:"value"`
	Worst  *int64 `json:"worst"`
	Thresh *int64 `json:"thresh"`
	Raw    struct {
		Value *int64 `json:"value"`
	} `json:"raw"`
}

// smartJSON is a partial view of `smartctl -j -a <device>` output.
type smartJSON struct {
	Device struct {
		Name     string `json:"name"`
		Type     string `json:"type"`
		Protocol string `json:"protocol"`
	} `json:"device"`
	ModelName        string `json:"model_name"`
	SerialNumber     string `json:"serial_number"`
	LogicalBlockSize *int64 `json:"logical_block_size"`
	Temperature      struct {
		Current *int64 `json:"current"`
	} `json:"temperature"`
	PowerOnTime struct {
		Hours *int64 `json:"hours"`
	} `json:"power_on_time"`
	PowerCycleCount *int64 `json:"power_cycle_count"`
	SmartStatus     struct {
		Passed *bool `json:"passed"`
	} `json:"smart_status"`
	ATA struct {
		Table []ataAttr `json:"table"`
	} `json:"ata_smart_attributes"`
	// Values are read lazily as numbers; RawMessage tolerates non-numeric fields
	// such as temperature_sensors ([]int) that appear in some real outputs.
	NVMe map[string]json.RawMessage `json:"nvme_smart_health_information_log"`

	// SCSI/SAS
	SCSIGrownDefectList *int64 `json:"scsi_grown_defect_list"`
	SCSIErrorCounter    struct {
		Read   scsiCounter `json:"read"`
		Write  scsiCounter `json:"write"`
		Verify scsiCounter `json:"verify"`
	} `json:"scsi_error_counter_log"`
	SCSIStartStop struct {
		AccumulatedStartStopCycles  *int64 `json:"accumulated_start_stop_cycles"`
		AccumulatedLoadUnloadCycles *int64 `json:"accumulated_load_unload_cycles"`
	} `json:"scsi_start_stop_cycle_counter"`
}

type scsiCounter struct {
	TotalUncorrectedErrors *int64 `json:"total_uncorrected_errors"`
	TotalErrorsCorrected   *int64 `json:"total_errors_corrected"`
}

// DeviceMetrics holds one device's identity and its semantic metric values.
type DeviceMetrics struct {
	Name    string
	Serial  string
	Model   string
	Metrics map[string]float64
}

var sanitizeRe = regexp.MustCompile(`[^A-Za-z0-9_-]`)

// DeviceKey returns the Mackerel-safe metric key segment: "<name>_<serial>".
func (d *DeviceMetrics) DeviceKey() string {
	name := d.Name
	if d.Serial != "" {
		name = name + "_" + d.Serial
	}
	return sanitizeRe.ReplaceAllString(name, "_")
}

func parseMetrics(raw []byte) (*DeviceMetrics, error) {
	var s smartJSON
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, err
	}
	dm := &DeviceMetrics{
		Name:    path.Base(s.Device.Name),
		Serial:  s.SerialNumber,
		Model:   s.ModelName,
		Metrics: map[string]float64{},
	}
	m := dm.Metrics

	// device-level fields, common to ATA and NVMe
	if s.Temperature.Current != nil {
		m["temperature"] = float64(*s.Temperature.Current)
	}
	if s.PowerOnTime.Hours != nil {
		m["power_on_hours"] = float64(*s.PowerOnTime.Hours)
	}
	if s.PowerCycleCount != nil {
		m["power_cycles"] = float64(*s.PowerCycleCount)
	}
	if s.SmartStatus.Passed != nil {
		if *s.SmartStatus.Passed {
			m["health_passed"] = 1
		} else {
			m["health_passed"] = 0
		}
	}

	blockSize := int64(512)
	if s.LogicalBlockSize != nil && *s.LogicalBlockSize > 0 {
		blockSize = *s.LogicalBlockSize
	}

	proto := strings.ToUpper(s.Device.Protocol)
	switch {
	case strings.Contains(proto, "NVME") || len(s.NVMe) > 0:
		parseNVMe(s.NVMe, m)
	case strings.Contains(proto, "SCSI") || s.SCSIGrownDefectList != nil:
		parseSCSI(&s, m)
	default:
		parseATA(s.ATA.Table, m, blockSize)
	}
	return dm, nil
}

func parseATA(table []ataAttr, m map[string]float64, blockSize int64) {
	byID := map[int]ataAttr{}
	for _, a := range table {
		byID[a.ID] = a
	}
	for _, def := range metricDefs {
		if def.special || len(def.ataIDs) == 0 {
			continue
		}
		for _, id := range def.ataIDs {
			a, ok := byID[id]
			if !ok {
				continue
			}
			// Guard against vendor ID reuse: if a name hint is set, the matched
			// attribute's name must contain it, otherwise skip (wrong meaning).
			if def.ataName != "" && !strings.Contains(strings.ToLower(a.Name), def.ataName) {
				continue
			}
			if a.Raw.Value != nil {
				m[def.key] = float64(*a.Raw.Value)
			}
			// _margin = normalized value - threshold: headroom before the vendor
			// trips this pre-fail attribute (an early warning ahead of health_passed).
			if def.normalized && a.Value != nil && a.Thresh != nil {
				m[def.key+"_margin"] = float64(*a.Value - *a.Thresh)
			}
			break
		}
	}
	// remaining_life_percent: normalized value of a wear/life attribute (higher =
	// better). 177 = Wear_Leveling_Count (Samsung), 202 = Percent_Lifetime_Remain
	// (Micron/Crucial/Intel).
	for _, id := range []int{177, 202} {
		if a, ok := byID[id]; ok && a.Value != nil {
			m["remaining_life_percent"] = float64(*a.Value)
			break
		}
	}
	// bytes_written: Total_LBAs_Written raw * logical block size. 241 on most
	// drives, 246 on Micron/Crucial.
	for _, id := range []int{241, 246} {
		if a, ok := byID[id]; ok && a.Raw.Value != nil {
			m["bytes_written"] = float64(*a.Raw.Value * blockSize)
			break
		}
	}
}

func parseNVMe(log map[string]json.RawMessage, m map[string]float64) {
	num := func(k string) (float64, bool) {
		if v, ok := log[k]; ok {
			var n json.Number
			if err := json.Unmarshal(v, &n); err == nil {
				if f, err := n.Float64(); err == nil {
					return f, true
				}
			}
		}
		return 0, false
	}
	for _, def := range metricDefs {
		if def.special || def.nvmeField == "" {
			continue
		}
		if v, ok := num(def.nvmeField); ok {
			m[def.key] = v
		}
	}
	// remaining_life_percent: invert percentage_used so higher = better, matching ATA
	if v, ok := num("percentage_used"); ok {
		m["remaining_life_percent"] = 100 - v
	}
	// bytes_written: NVMe data units are counted in 1000 * 512-byte blocks
	if v, ok := num("data_units_written"); ok {
		m["bytes_written"] = v * 512000
	}
}

func parseSCSI(s *smartJSON, m map[string]float64) {
	if s.SCSIGrownDefectList != nil {
		m["grown_defects"] = float64(*s.SCSIGrownDefectList)
	}
	set := func(prefix string, c scsiCounter) {
		if c.TotalUncorrectedErrors != nil {
			m[prefix+"_uncorrected"] = float64(*c.TotalUncorrectedErrors)
		}
		if c.TotalErrorsCorrected != nil {
			m[prefix+"_corrected"] = float64(*c.TotalErrorsCorrected)
		}
	}
	set("read", s.SCSIErrorCounter.Read)
	set("write", s.SCSIErrorCounter.Write)
	set("verify", s.SCSIErrorCounter.Verify)

	// SCSI has no top-level power_cycle_count; derive from the start/stop counter.
	if s.SCSIStartStop.AccumulatedStartStopCycles != nil {
		m["power_cycles"] = float64(*s.SCSIStartStop.AccumulatedStartStopCycles)
	}
	if s.SCSIStartStop.AccumulatedLoadUnloadCycles != nil {
		m["load_cycles"] = float64(*s.SCSIStartStop.AccumulatedLoadUnloadCycles)
	}
}
