package rules

import (
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Yalton/arc/internal/gitx"
)

var (
	astGrepOnce sync.Once
	astGrepBin  string
)

// AstGrepBin returns the path to the ast-grep binary if installed (verifying
// --version contains "ast-grep" so Linux shadow's /usr/bin/sg is never matched).
func AstGrepBin() string {
	astGrepOnce.Do(func() {
		for _, cand := range []string{"ast-grep", "sg"} {
			bin, err := exec.LookPath(cand)
			if err != nil {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			out, err := exec.CommandContext(ctx, bin, "--version").CombinedOutput()
			cancel()
			if err == nil && strings.Contains(strings.ToLower(string(out)), "ast-grep") {
				astGrepBin = bin
				return
			}
		}
	})
	return astGrepBin
}

type astGrepMatch struct {
	File  string `json:"file"`
	Range struct {
		Start struct {
			Line int `json:"line"`
		} `json:"start"`
	} `json:"range"`
}

func evalAstGrep(r Rule, sev string, opts EvalOptions) []Violation {
	bin := AstGrepBin()
	if bin == "" || r.Pattern == "" {
		return nil
	}
	var targets []string
	for _, fc := range opts.Changes.Files {
		if fc.Status == gitx.Deleted || isTestFile(fc.Path) {
			continue
		}
		if matchGlobOrAll(r.FileGlob, fc.Path) && !matchAnyGlob(r.AllowedIn, fc.Path) {
			targets = append(targets, filepath.Join(opts.Root, filepath.FromSlash(fc.Path)))
		}
	}
	if len(targets) == 0 {
		return nil
	}
	args := []string{"run", "--pattern", r.Pattern, "--json"}
	if r.Language != "" {
		args = append(args, "--lang", r.Language)
	}
	args = append(args, targets...)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = opts.Root
	raw, err := cmd.Output()
	if err != nil && len(raw) == 0 {
		return nil
	}
	var matches []astGrepMatch
	if json.Unmarshal(raw, &matches) != nil {
		return nil
	}
	var out []Violation
	for _, m := range matches {
		rel := m.File
		if rpath, err := filepath.Rel(opts.Root, m.File); err == nil {
			rel = filepath.ToSlash(rpath)
		}
		out = append(out, Violation{
			RuleID:   r.ID,
			Severity: sev,
			Path:     rel,
			Line:     m.Range.Start.Line + 1,
			Message:  r.Message,
		})
	}
	return out
}
