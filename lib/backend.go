package mpsmart

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Device identifies a storage device for smartctl.
type Device struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Protocol string `json:"protocol"`
}

// Backend abstracts how SMART data is obtained so tests can inject fixtures.
type Backend interface {
	Scan() ([]Device, error)
	Collect(Device) ([]byte, error)
}

type smartctlBackend struct {
	path    string
	devices []string
	timeout time.Duration
}

func newSmartctlBackend(path string, devices []string, timeout time.Duration) *smartctlBackend {
	if path == "" {
		path = "smartctl"
	}
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	return &smartctlBackend{path: path, devices: devices, timeout: timeout}
}

// Scan lists devices via `smartctl --scan -j`, or uses the -device override.
func (b *smartctlBackend) Scan() ([]Device, error) {
	if len(b.devices) > 0 {
		out := make([]Device, 0, len(b.devices))
		for _, d := range b.devices {
			out = append(out, Device{Name: d})
		}
		return out, nil
	}
	raw, err := runSmartctl(b.path, b.timeout, "--scan", "-j")
	if err != nil {
		return nil, err
	}
	var scan struct {
		Devices []Device `json:"devices"`
	}
	if err := json.Unmarshal(raw, &scan); err != nil {
		return nil, err
	}
	return scan.Devices, nil
}

// Collect runs `smartctl -j -a [-d type] <device>`.
func (b *smartctlBackend) Collect(d Device) ([]byte, error) {
	args := []string{"-j", "-a"}
	if d.Type != "" {
		args = append(args, "-d", d.Type)
	}
	args = append(args, d.Name)
	return runSmartctl(b.path, b.timeout, args...)
}

// runSmartctl runs smartctl under a timeout and returns stdout. smartctl encodes
// its exit status as a bitmask and returns non-zero even on success-with-warnings,
// so an ExitError is tolerated as long as output was produced. On a hard failure
// the captured stderr is folded into the error for easier diagnosis.
func runSmartctl(path string, timeout time.Duration, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = append(os.Environ(), "LANG=C")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	out := stdout.Bytes()

	if ctx.Err() == context.DeadlineExceeded {
		return nil, fmt.Errorf("smartctl timed out after %s: %s", timeout, strings.Join(args, " "))
	}
	if err != nil {
		if _, ok := err.(*exec.ExitError); ok && len(out) > 0 {
			return out, nil // bitmask exit with usable output
		}
		if s := strings.TrimSpace(stderr.String()); s != "" {
			return nil, fmt.Errorf("%w: %s", err, s)
		}
		return nil, err
	}
	return out, nil
}
