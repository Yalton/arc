package gate

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// BaselineRelPath is the repo-relative path for the one-way ratchet baseline.
const BaselineRelPath = ".arch/baseline.json"

// FileBaseline records the frozen ceiling for a legacy file that exceeded
// clean limits before Arc was adopted. Edits may keep or shrink metrics,
// never increase them.
type FileBaseline struct {
	Lines        int `json:"lines,omitempty"`
	MaxFuncLines int `json:"max_func_lines,omitempty"`
	FanOut       int `json:"fan_out,omitempty"`
	Violations   int `json:"violations,omitempty"` // standards errors
	Boundaries   int `json:"boundaries,omitempty"` // boundaries errors
	Structure    int `json:"structure,omitempty"`  // structure errors
}

// ComponentBaseline records the frozen ceiling for a legacy component.
type ComponentBaseline struct {
	Cycles     int `json:"cycles,omitempty"`
	FanOut     int `json:"fan_out,omitempty"`
	Violations int `json:"violations,omitempty"`
}

// Baseline is the serialized .arch/baseline.json one-way ratchet file.
type Baseline struct {
	Version    int                          `json:"version"`
	Files      map[string]FileBaseline      `json:"files,omitempty"`
	Components map[string]ComponentBaseline `json:"components,omitempty"`
	Analyzers  []AnalyzerBaseline           `json:"analyzers,omitempty"`
}

// AnalyzerBaseline accepts one legacy analyzer finding, identified by its
// key (findingKey), while its metric stays at or below Metric.
type AnalyzerBaseline struct {
	Key    string  `json:"key"`
	Metric float64 `json:"metric"`
}

// LoadBaseline reads .arch/baseline.json under root, returning (nil, nil) if absent.
func LoadBaseline(root string) (*Baseline, error) {
	if root == "" {
		return nil, nil
	}
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(BaselineRelPath)))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var b Baseline
	if err := json.Unmarshal(data, &b); err != nil {
		return nil, err
	}
	return &b, nil
}

// SaveBaseline writes b atomically to .arch/baseline.json under root.
func SaveBaseline(root string, b Baseline) error {
	if b.Version == 0 {
		b.Version = 1
	}
	p := filepath.Join(root, filepath.FromSlash(BaselineRelPath))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// EvalFileRatchet checks whether a baselined file's current metrics increased
// above its frozen ceiling. Returns error Findings for any regression, or a
// single Info ratchet notice when the file stayed at/below its ceiling while
// still over the clean limit.
func EvalFileRatchet(path string, base FileBaseline, cur FileBaseline, cleanFileLimit, cleanFuncLimit int) []Finding {
	var out []Finding
	// A metric the baseline did not record is held to the clean limit.
	if base.Lines == 0 {
		base.Lines = cleanFileLimit
	}
	if base.MaxFuncLines == 0 {
		base.MaxFuncLines = cleanFuncLimit
	}
	if base.Lines > 0 && cur.Lines > base.Lines {
		out = append(out, Finding{
			Severity: Error,
			Path:     path,
			Entry:    "ratchet.file_lines",
			Message:  fmt.Sprintf("ratchet violation: %d lines grew past baselined ceiling of %d (clean limit %d); shrink or split instead of growing this legacy file", cur.Lines, base.Lines, cleanFileLimit),
		})
	}
	if base.MaxFuncLines > 0 && cur.MaxFuncLines > base.MaxFuncLines {
		out = append(out, Finding{
			Severity: Error,
			Path:     path,
			Entry:    "ratchet.function_lines",
			Message:  fmt.Sprintf("ratchet violation: max function length %d lines grew past baselined ceiling of %d (clean limit %d)", cur.MaxFuncLines, base.MaxFuncLines, cleanFuncLimit),
		})
	}
	if base.FanOut > 0 && cur.FanOut > base.FanOut {
		out = append(out, Finding{
			Severity: Error,
			Path:     path,
			Entry:    "ratchet.fan_out",
			Message:  fmt.Sprintf("ratchet violation: fan-out %d grew past baselined ceiling of %d", cur.FanOut, base.FanOut),
		})
	}
	if base.Violations > 0 && cur.Violations > base.Violations {
		out = append(out, Finding{
			Severity: Error,
			Path:     path,
			Entry:    "ratchet.violations",
			Message:  fmt.Sprintf("ratchet violation: %d violations grew past baselined ceiling of %d", cur.Violations, base.Violations),
		})
	}
	if len(out) == 0 && ((cleanFileLimit > 0 && cur.Lines > cleanFileLimit) || (cleanFuncLimit > 0 && cur.MaxFuncLines > cleanFuncLimit)) {
		out = append(out, Finding{
			Severity: Info,
			Path:     path,
			Entry:    "ratchet.notice",
			Message:  fmt.Sprintf("baselined legacy file (%d/%d lines); keep edits at or below ceiling", cur.Lines, base.Lines),
		})
	}
	return out
}

// EvalComponentRatchet checks whether a baselined component's metrics grew.
func EvalComponentRatchet(comp string, base, cur ComponentBaseline) []Finding {
	var out []Finding
	if base.Cycles >= 0 && cur.Cycles > base.Cycles {
		out = append(out, Finding{
			Severity: Error,
			Path:     comp,
			Entry:    "ratchet.cycles",
			Message:  fmt.Sprintf("ratchet violation: component %q cycles %d grew past baselined ceiling %d", comp, cur.Cycles, base.Cycles),
		})
	}
	if base.FanOut > 0 && cur.FanOut > base.FanOut {
		out = append(out, Finding{
			Severity: Error,
			Path:     comp,
			Entry:    "ratchet.fan_out",
			Message:  fmt.Sprintf("ratchet violation: component %q fan-out %d grew past baselined ceiling %d", comp, cur.FanOut, base.FanOut),
		})
	}
	if base.Violations > 0 && cur.Violations > base.Violations {
		out = append(out, Finding{
			Severity: Error,
			Path:     comp,
			Entry:    "ratchet.violations",
			Message:  fmt.Sprintf("ratchet violation: component %q violations %d grew past baselined ceiling %d", comp, cur.Violations, base.Violations),
		})
	}
	return out
}
