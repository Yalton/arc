// Package analyzer defines Arc v0.2's uniform pluggable Analyzer interface
// and registry shared by both 'arc gate' (<1s commit gate) and 'arc audit'
// (full repo cold-start scan).
package analyzer

import (
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/Yalton/arc/internal/registry"
)

// Mode controls how an analyzer's findings are treated.
type Mode string

const (
	ModeBlock Mode = "block"
	ModeWarn  Mode = "warn"
	ModeOff   Mode = "off"
)

// Meta describes one registered analyzer and its defaults.
type Meta struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Scope string `json:"scope"` // "repo", "component", "file"
	// Summary says in one plain sentence what the analyzer looks for; the
	// Web UI shows it next to the title.
	Summary string `json:"summary,omitempty"`
	// Codes lists the finding codes the analyzer emits when they are not
	// "AUDIT-" plus the upper-cased ID. A code matches when it equals an
	// entry or starts with the entry and ':'.
	Codes             []string           `json:"codes,omitempty"`
	DefaultMode       Mode               `json:"default_mode"`
	DefaultThresholds map[string]float64 `json:"default_thresholds,omitempty"`
	// BaseCompared marks an analyzer that reads every file through
	// Input.ReadFile, so it can be run on the base revision. A diff-scoped
	// gate drops its findings that the base revision already had at the
	// same or a higher metric (SPEC principle 6, arc-8oq).
	BaseCompared bool `json:"base_compared,omitempty"`
}

// RuleConfig holds per-repo overrides from policy or .arch/registry.yaml.
type RuleConfig struct {
	Mode       Mode               `json:"mode,omitempty"`
	Thresholds map[string]float64 `json:"thresholds,omitempty"`
	AllowedIn  []string           `json:"allowed_in,omitempty"`
}

// Finding is one violation emitted by an Analyzer.
type Finding struct {
	AnalyzerID string  `json:"analyzer_id"`
	Code       string  `json:"code"`
	Severity   string  `json:"severity"` // "error", "warning", "info"
	Path       string  `json:"path,omitempty"`
	Line       int     `json:"line,omitempty"`
	Component  string  `json:"component,omitempty"`
	Metric     float64 `json:"metric,omitempty"`
	Message    string  `json:"message"`
	// Members lists the components a cycle finding spans, so the gate can
	// match a cycle across revisions by membership (arc-im0). Not serialized.
	Members []string `json:"-"`
}

// ReadFunc reads a repo-relative file (index when staged, else working tree).
type ReadFunc func(path string) (data []byte, ok bool, err error)

// Input is the shared context passed to every Analyzer.Run.
type Input struct {
	Root         string
	Reg          *registry.Registry
	Files        []string           // all repo files
	ChangedFiles []string           // empty during full repo audit; populated during gate
	Thresholds   map[string]float64 // effective thresholds (defaults merged with overrides)
	AllowedIn    []string           // optional adapter exemption globs
	ReadFile     ReadFunc
	Notice       func(string) // receives what an analyzer could not measure; nil drops it

	// graph memoizes the component graph across the analyzers of one RunAll;
	// nil outside RunAll, where each call builds its own.
	graph *graphMemo
}

// Threshold returns the effective numeric threshold for key, falling back to def.
func (in Input) Threshold(key string, def float64) float64 {
	if in.Thresholds != nil {
		if v, ok := in.Thresholds[key]; ok {
			return v
		}
	}
	return def
}

// Analyzer is implemented by every built-in architectural flaw analyzer.
type Analyzer interface {
	Meta() Meta
	Run(in Input) ([]Finding, error)
}

// Registry holds all registered Analyzers.
type Registry struct {
	mu    sync.RWMutex
	items map[string]Analyzer
}

// NewRegistry returns an empty Analyzer Registry.
func NewRegistry() *Registry {
	return &Registry{items: map[string]Analyzer{}}
}

// Default is the global registry populated by built-in analyzers.
var Default = NewRegistry()

// Register adds a to r (panics on duplicate ID during init, or returns error via RegisterErr).
func (r *Registry) Register(a Analyzer) error {
	if a == nil {
		return fmt.Errorf("nil analyzer")
	}
	id := a.Meta().ID
	if id == "" {
		return fmt.Errorf("analyzer has empty ID")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.items[id]; exists {
		return fmt.Errorf("duplicate analyzer %q", id)
	}
	r.items[id] = a
	return nil
}

// MustRegister registers a on Default.
func MustRegister(a Analyzer) {
	if err := Default.Register(a); err != nil {
		panic(err)
	}
}

// Get returns the analyzer with id, or nil.
func (r *Registry) Get(id string) Analyzer {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.items[id]
}

// All returns all registered analyzers sorted by ID.
func (r *Registry) All() []Analyzer {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Analyzer, 0, len(r.items))
	for _, a := range r.items {
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Meta().ID < out[j].Meta().ID })
	return out
}

// RunAll executes all registered analyzers (respecting per-analyzer mode and
// threshold overrides) and tags each finding's severity from its effective mode.
// EmitsCode reports whether a finding with code comes from the analyzer
// described by m.
func (m Meta) EmitsCode(code string) bool {
	if len(m.Codes) == 0 {
		return strings.EqualFold(code, "AUDIT-"+m.ID)
	}
	for _, c := range m.Codes {
		if code == c || strings.HasPrefix(code, c+":") {
			return true
		}
	}
	return false
}

// BaseComparedIDs returns the ids of registered analyzers with BaseCompared.
func (r *Registry) BaseComparedIDs() []string {
	var ids []string
	for _, a := range r.All() {
		if m := a.Meta(); m.BaseCompared {
			ids = append(ids, m.ID)
		}
	}
	return ids
}

func (r *Registry) RunAll(base Input, overrides map[string]RuleConfig, only []string) ([]Finding, error) {
	want := map[string]bool{}
	for _, id := range only {
		want[id] = true
	}
	if base.graph == nil {
		base.graph = &graphMemo{}
	}
	var all []Finding
	for _, a := range r.All() {
		m := a.Meta()
		if len(want) > 0 && !want[m.ID] {
			continue
		}
		cfg := overrides[m.ID]
		mode := m.DefaultMode
		if cfg.Mode != "" {
			mode = cfg.Mode
		}
		if mode == ModeOff {
			continue
		}

		in := base
		in.Thresholds = mergeThresholds(m.DefaultThresholds, cfg.Thresholds)
		in.AllowedIn = cfg.AllowedIn

		fs, err := a.Run(in)
		if err != nil {
			return nil, fmt.Errorf("analyzer %s: %w", m.ID, err)
		}
		sev := "warning"
		if mode == ModeBlock {
			sev = "error"
		}
		for _, f := range fs {
			f.AnalyzerID = m.ID
			if f.Code == "" {
				f.Code = m.ID
			}
			f.Severity = sev
			all = append(all, f)
		}
	}
	return all, nil
}

func mergeThresholds(def, over map[string]float64) map[string]float64 {
	out := map[string]float64{}
	for k, v := range def {
		out[k] = v
	}
	for k, v := range over {
		out[k] = v
	}
	return out
}
