package gate

import (
	"errors"
	"fmt"
	"sync"
	"time"
)

// SlowCheck is how long a check runs before the gate reports it on
// Context.Progress, so a slow gate does not look like a hang (arc-a07).
var SlowCheck = 5 * time.Second

// ErrTimeout is returned (wrapped) by Run when Context.Timeout passes.
var ErrTimeout = errors.New("timed out")

// progress runs checks and writes their timing to ctx.Progress.
type progress struct {
	ctx *Context
	mu  sync.Mutex // the slow-check timer writes from its own goroutine
}

func newProgress(ctx *Context) *progress { return &progress{ctx: ctx} }

func (p *progress) printf(format string, args ...any) {
	if p.ctx.Progress == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	fmt.Fprintf(p.ctx.Progress, "arc gate: "+format+"\n", args...)
}

// notice passes on what an analyzer could not measure.
func (p *progress) notice(msg string) { p.printf("%s", msg) }

// run runs one check, reporting it when it is slow (or always with
// Verbose), and gives up when deadline (if set) passes first.
func (p *progress) run(c Check, deadline time.Time) ([]Finding, error) {
	start := time.Now()
	slow := time.AfterFunc(SlowCheck, func() {
		p.printf("%s: still running after %s", c.ID, SlowCheck)
	})
	fs, err := p.runBounded(c, deadline)
	slow.Stop()
	if err != nil {
		return nil, err
	}
	if took := time.Since(start); p.ctx.Verbose || took >= SlowCheck {
		p.printf("%s: %s", c.ID, took.Round(time.Millisecond))
	}
	return fs, nil
}

func (p *progress) runBounded(c Check, deadline time.Time) ([]Finding, error) {
	if deadline.IsZero() {
		fs, err := c.Run(p.ctx)
		if err != nil {
			return nil, fmt.Errorf("check %s: %w", c.ID, err)
		}
		return fs, nil
	}
	left := time.Until(deadline)
	if left <= 0 {
		return nil, fmt.Errorf("%w after %s, before check %s", ErrTimeout, p.ctx.Timeout, c.ID)
	}
	type result struct {
		fs  []Finding
		err error
	}
	done := make(chan result, 1)
	go func() {
		fs, err := c.Run(p.ctx)
		done <- result{fs, err}
	}()
	timer := time.NewTimer(left)
	defer timer.Stop()
	select {
	case r := <-done:
		if r.err != nil {
			return nil, fmt.Errorf("check %s: %w", c.ID, r.err)
		}
		return r.fs, nil
	case <-timer.C:
		return nil, fmt.Errorf("%w after %s, in check %s", ErrTimeout, p.ctx.Timeout, c.ID)
	}
}
