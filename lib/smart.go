package mpsmart

import (
	"flag"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	mp "github.com/mackerelio/go-mackerel-plugin-helper"
	"github.com/mackerelio/golib/logging"
)

var logger = logging.GetLogger("metrics.plugin.smart")

// SmartPlugin implements the mackerel-plugin interface for S.M.A.R.T. metrics.
type SmartPlugin struct {
	Backend Backend
	Include []string
	Exclude []string
	All     bool
	Prefix  string
}

func (p *SmartPlugin) prefix() string {
	if p.Prefix == "" {
		return "smart"
	}
	return p.Prefix
}

// matchKey reports whether a metric key matches an include/exclude pattern.
// Patterns use shell-glob syntax (e.g. "*_errors", "read_*"); a pattern with no
// wildcard is an exact match. Malformed patterns fall back to literal comparison.
func matchKey(pattern, key string) bool {
	ok, err := filepath.Match(pattern, key)
	if err != nil {
		return pattern == key
	}
	return ok
}

// selectedKeys resolves which semantic keys to collect:
//
//	universe = (-all ? all keys : default keys); if -include is set it REPLACES
//	the universe (whitelist); finally -exclude removes keys (exclude wins).
//
// Both -include and -exclude accept glob patterns matched against all keys.
func (p *SmartPlugin) selectedKeys() map[string]bool {
	uni := map[string]bool{}
	if len(p.Include) > 0 {
		for _, pat := range p.Include {
			matched := false
			for _, d := range metricDefs {
				if matchKey(pat, d.key) {
					uni[d.key] = true
					matched = true
				}
			}
			if !matched {
				logger.Warningf("no metric key matched -include pattern: %s", pat)
			}
		}
	} else {
		for _, d := range metricDefs {
			if p.All || d.defaultOn {
				uni[d.key] = true
			}
		}
	}
	for _, pat := range p.Exclude {
		for _, d := range metricDefs {
			if matchKey(pat, d.key) {
				delete(uni, d.key)
			}
		}
	}
	return uni
}

func metricKey(prefix, graph, device, metric string) string {
	return fmt.Sprintf("%s.%s.%s.%s", prefix, graph, device, metric)
}

// FetchMetrics implements the mackerelplugin interface.
func (p *SmartPlugin) FetchMetrics() (map[string]any, error) {
	devices, err := p.Backend.Scan()
	if err != nil {
		return nil, err
	}
	if len(devices) == 0 {
		logger.Warningf("no SMART-capable devices found")
		return map[string]any{}, nil
	}
	sel := p.selectedKeys()
	result := map[string]any{}
	collected := 0
	for _, dev := range devices {
		raw, err := p.Backend.Collect(dev)
		if err != nil {
			logger.Warningf("failed to collect SMART for %s: %s", dev.Name, err)
			continue
		}
		dm, err := parseMetrics(raw)
		if err != nil {
			logger.Warningf("failed to parse SMART for %s: %s", dev.Name, err)
			continue
		}
		collected++
		dkey := dm.DeviceKey()
		for _, def := range metricDefs {
			if !sel[def.key] {
				continue
			}
			if v, ok := dm.Metrics[def.key]; ok {
				result[metricKey(p.prefix(), def.graph, dkey, def.key)] = v
			}
			if def.normalized {
				if v, ok := dm.Metrics[def.key+"_margin"]; ok {
					result[metricKey(p.prefix(), "health_margin", dkey, def.key+"_margin")] = v
				}
			}
		}
	}
	if collected == 0 {
		return nil, fmt.Errorf("failed to collect SMART from all %d device(s)", len(devices))
	}
	return result, nil
}

// GraphDefinition implements the mackerelplugin interface. Only graphs for the
// selected keys are emitted so the definition matches the posted metrics.
func (p *SmartPlugin) GraphDefinition() map[string]mp.Graphs {
	sel := p.selectedKeys()
	metricsByGraph := map[string][]mp.Metrics{}
	add := func(graph, name, label string) {
		metricsByGraph[graph] = append(metricsByGraph[graph], mp.Metrics{Name: name, Label: label})
	}
	for _, def := range metricDefs {
		if !sel[def.key] {
			continue
		}
		add(def.graph, def.key, def.label)
		if def.normalized {
			add("health_margin", def.key+"_margin", def.label+" (margin)")
		}
	}
	graphs := map[string]mp.Graphs{}
	for graph, metrics := range metricsByGraph {
		meta := graphMeta[graph]
		graphs[fmt.Sprintf("%s.%s.#", p.prefix(), graph)] = mp.Graphs{
			Label:   meta.label,
			Unit:    meta.unit,
			Metrics: metrics,
		}
	}
	return graphs
}

func splitCSV(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	var out []string
	for _, part := range strings.Split(s, ",") {
		if t := strings.TrimSpace(part); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// Do parses flags and runs the plugin.
func Do() {
	optInclude := flag.String("include", "", "comma-separated semantic metric keys to collect")
	optExclude := flag.String("exclude", "", "comma-separated semantic metric keys to exclude (wins over include)")
	optAll := flag.Bool("all", false, "collect all keys including informational ones")
	optDevice := flag.String("device", "", "comma-separated device list (default: smartctl --scan)")
	optPath := flag.String("smartctl-path", "smartctl", "path to smartctl")
	optPrefix := flag.String("metric-key-prefix", "smart", "metric key prefix")
	optTimeout := flag.Int("timeout", 30, "timeout in seconds per smartctl invocation")
	optTempfile := flag.String("tempfile", "", "temp file name")
	flag.Parse()

	p := &SmartPlugin{
		Backend: newSmartctlBackend(*optPath, splitCSV(*optDevice), time.Duration(*optTimeout)*time.Second),
		Include: splitCSV(*optInclude),
		Exclude: splitCSV(*optExclude),
		All:     *optAll,
		Prefix:  *optPrefix,
	}
	helper := mp.NewMackerelPlugin(p)
	helper.Tempfile = *optTempfile
	helper.Run()
}
