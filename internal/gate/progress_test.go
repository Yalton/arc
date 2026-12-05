package gate

import (
	"errors"
	"strings"
	"sync"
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

// signalBuffer is a goroutine-safe progress sink that closes seen once
// the written text contains marker.
type signalBuffer struct {
	mu     sync.Mutex
	b      strings.Builder
	marker string
	seen   chan struct{}
	done   bool
}

func newSignalBuffer(marker string) *signalBuffer {
	return &signalBuffer{marker: marker, seen: make(chan struct{})}
}

func (s *signalBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, err := s.b.Write(p)
	if !s.done && strings.Contains(s.b.String(), s.marker) {
		s.done = true
		close(s.seen)
	}
	return n, err
}

func (s *signalBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// The slow check blocks until the progress line has been written, so the
// test does not depend on scheduler timing (arc-14k).
func TestRunReportsSlowCheck(t *testing.T) {
	old := SlowCheck
	SlowCheck = 20 * time.Millisecond
	t.Cleanup(func() { SlowCheck = old })
	buf := newSignalBuffer("slow: still running after 20ms")
	slow := Check{"slow", func(*Context) ([]Finding, error) {
		select {
		case <-buf.seen:
		case <-time.After(30 * time.Second):
			return nil, errors.New("progress line never written")
		}
		return []Finding{{Severity: Warning, Message: "slow done"}}, nil
	}}
	withChecks(t, sleepCheck("fast", 0), slow)
	rep, err := Run(&Context{Progress: buf}, nil)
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
