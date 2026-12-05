package gate

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// withChecks replaces the built-in checks for one test.
func withChecks(t *testing.T, checks ...Check) {
	t.Helper()
	old := Checks
	Checks = checks
	t.Cleanup(func() { Checks = old })
}

func sleepCheck(id string, d time.Duration) Check {
	return Check{id, func(*Context) ([]Finding, error) {
		time.Sleep(d)
		return []Finding{{Severity: Warning, Message: id + " done"}}, nil
	}}
}

func TestRunReportsSlowCheck(t *testing.T) {
	old := SlowCheck
	SlowCheck = 20 * time.Millisecond
	t.Cleanup(func() { SlowCheck = old })
	withChecks(t, sleepCheck("fast", 0), sleepCheck("slow", 80*time.Millisecond))
	var buf strings.Builder
	rep, err := Run(&Context{Progress: &buf}, nil)
	if err != nil || rep.Warnings != 2 {
		t.Fatalf("rep %+v err %v", rep, err)
	}
	out := buf.String()
	if !strings.Contains(out, "arc gate: slow: still running after 20ms") ||
		!strings.Contains(out, "arc gate: slow: ") || strings.Contains(out, "fast") {
		t.Fatalf("progress:\n%s", out)
	}
}

func TestRunVerboseReportsEveryCheck(t *testing.T) {
	withChecks(t, sleepCheck("one", 0), sleepCheck("two", 0))
	var buf strings.Builder
	if _, err := Run(&Context{Progress: &buf, Verbose: true}, nil); err != nil {
		t.Fatal(err)
	}
	if out := buf.String(); !strings.Contains(out, "arc gate: one: ") || !strings.Contains(out, "arc gate: two: ") {
		t.Fatalf("progress:\n%s", out)
	}
}

func TestRunTimeout(t *testing.T) {
	withChecks(t, sleepCheck("quick", 0), sleepCheck("stuck", 5*time.Second))
	start := time.Now()
	_, err := Run(&Context{Timeout: 50 * time.Millisecond}, nil)
	if !errors.Is(err, ErrTimeout) || !strings.Contains(err.Error(), "in check stuck") {
		t.Fatalf("err %v", err)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("Run waited %s for an abandoned check", took)
	}
}

func TestRunWithinTimeout(t *testing.T) {
	withChecks(t, sleepCheck("quick", 0))
	rep, err := Run(&Context{Timeout: time.Minute}, nil)
	if err != nil || rep.Warnings != 1 {
		t.Fatalf("rep %+v err %v", rep, err)
	}
}
