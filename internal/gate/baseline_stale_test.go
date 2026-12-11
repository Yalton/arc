package gate

import (
	"reflect"
	"testing"
)

// TestLowerOnly: only lowerings and drops of old survive; additions and
// raises in next do not (arc-u6e).
func TestLowerOnly(t *testing.T) {
	old := Baseline{
		Files: map[string]FileBaseline{
			"gone.go":  {Lines: 900},
			"lower.go": {Lines: 900, MaxFuncLines: 100},
			"raise.go": {Lines: 500},
		},
		Analyzers: []AnalyzerBaseline{{Key: "a", Metric: 5}, {Key: "a", Metric: 9}, {Key: "b", Metric: 3}, {Key: "c", Metric: 4}},
	}
	next := Baseline{
		Files: map[string]FileBaseline{
			"lower.go": {Lines: 700, MaxFuncLines: 120},
			"raise.go": {Lines: 600},
			"new.go":   {Lines: 800},
		},
		Analyzers: []AnalyzerBaseline{{Key: "a", Metric: 8}, {Key: "b", Metric: 7}, {Key: "d", Metric: 1}},
	}
	got := lowerOnly(old, next)
	wantFiles := map[string]FileBaseline{
		"lower.go": {Lines: 700, MaxFuncLines: 100},
		"raise.go": {Lines: 500},
	}
	if !reflect.DeepEqual(got.Files, wantFiles) {
		t.Errorf("files = %v, want %v", got.Files, wantFiles)
	}
	wantAn := []AnalyzerBaseline{{Key: "a", Metric: 8}, {Key: "b", Metric: 3}}
	if !reflect.DeepEqual(got.Analyzers, wantAn) {
		t.Errorf("analyzers = %v, want %v", got.Analyzers, wantAn)
	}
	if raised, _ := compareBaselines(old, got); len(raised) != 0 {
		t.Errorf("lowerOnly raised entries: %v", raised)
	}
}
