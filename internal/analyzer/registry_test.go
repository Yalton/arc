package analyzer

import "testing"

type fakeAnalyzer struct {
	meta Meta
	fn   func(Input) ([]Finding, error)
}

func (f fakeAnalyzer) Meta() Meta                         { return f.meta }
func (f fakeAnalyzer) Run(in Input) ([]Finding, error)    { return f.fn(in) }

func TestRegistry_ModesAndThresholds(t *testing.T) {
	reg := NewRegistry()
	err := reg.Register(fakeAnalyzer{
		meta: Meta{
			ID:                "demo",
			Title:             "Demo",
			Scope:             "file",
			DefaultMode:       ModeWarn,
			DefaultThresholds: map[string]float64{"limit": 10},
		},
		fn: func(in Input) ([]Finding, error) {
			lim := in.Threshold("limit", 5)
			if lim > 15 {
				return nil, nil
			}
			return []Finding{{Path: "a.go", Message: "hit"}}, nil
		},
	})
	if err != nil {
		t.Fatalf("Register: %v", err)
	}

	// Default mode = warn -> severity warning.
	fs, err := reg.RunAll(Input{}, nil, nil)
	if err != nil || len(fs) != 1 || fs[0].Severity != "warning" {
		t.Fatalf("default run: err=%v fs=%+v", err, fs)
	}

	// Override mode = block -> severity error.
	fs, err = reg.RunAll(Input{}, map[string]RuleConfig{"demo": {Mode: ModeBlock}}, nil)
	if err != nil || len(fs) != 1 || fs[0].Severity != "error" {
		t.Fatalf("block run: err=%v fs=%+v", err, fs)
	}

	// Override mode = off -> skipped.
	fs, err = reg.RunAll(Input{}, map[string]RuleConfig{"demo": {Mode: ModeOff}}, nil)
	if err != nil || len(fs) != 0 {
		t.Fatalf("off run: err=%v fs=%+v", err, fs)
	}

	// Override threshold -> suppresses finding.
	fs, err = reg.RunAll(Input{}, map[string]RuleConfig{"demo": {Thresholds: map[string]float64{"limit": 20}}}, nil)
	if err != nil || len(fs) != 0 {
		t.Fatalf("threshold run: err=%v fs=%+v", err, fs)
	}
}
