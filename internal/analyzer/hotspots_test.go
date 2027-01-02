package analyzer

import (
	"strings"
	"testing"
	"time"
)

// arc-nj3: history that takes too long must be named, not read as "no churn".
func TestHotspotsNameATimeout(t *testing.T) {
	old := churnTimeout
	defer func() { churnTimeout = old }()
	for _, c := range []struct {
		limit  time.Duration
		notice string
	}{{time.Nanosecond, "churn hotspots were not checked"}, {time.Minute, ""}} {
		churnTimeout = c.limit
		var got []string
		in := Input{Root: t.TempDir(), Notice: func(s string) { got = append(got, s) }}
		if _, err := (hotspotsAnalyzer{}).Run(in); err != nil {
			t.Fatal(err)
		}
		if all := strings.Join(got, "\n"); !strings.Contains(all, c.notice) || (c.notice == "") != (all == "") {
			t.Errorf("limit %s: notices %q, want %q", c.limit, all, c.notice)
		}
	}
}
