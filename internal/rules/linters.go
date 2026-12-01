package rules

import (
	"context"
	"os/exec"
	"strings"
	"time"

	"github.com/Yalton/arc/internal/gitx"
)

// evalLinterCmd runs a standard ecosystem linter ONLY on {changed_files}
// matching r.FileGlob (e.g. ruff check, gdlint, biome check, rustfmt --check).
// Missing linter binaries are skipped cleanly without breaking local commits.
func evalLinterCmd(r Rule, sev string, opts EvalOptions) []Violation {
	if len(r.Command) == 0 {
		return nil
	}
	bin, err := exec.LookPath(r.Command[0])
	if err != nil {
		return nil
	}
	var changed []string
	for _, fc := range opts.Changes.Files {
		if fc.Status == gitx.Deleted || isTestFile(fc.Path) {
			continue
		}
		if matchGlobOrAll(r.FileGlob, fc.Path) && !matchAnyGlob(r.AllowedIn, fc.Path) {
			changed = append(changed, fc.Path)
		}
	}
	if len(changed) == 0 {
		return nil
	}

	var args []string
	hasPlaceholder := false
	for _, a := range r.Command[1:] {
		if a == "{changed_files}" {
			args = append(args, changed...)
			hasPlaceholder = true
		} else {
			args = append(args, a)
		}
	}
	if !hasPlaceholder {
		args = append(args, changed...)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = opts.Root
	raw, err := cmd.CombinedOutput()
	if err == nil {
		return nil
	}
	msg := strings.TrimSpace(string(raw))
	if len(msg) > 400 {
		msg = msg[:400] + "..."
	}
	if msg == "" {
		msg = r.Message
	}
	return []Violation{{
		RuleID:   r.ID,
		Severity: sev,
		Path:     changed[0],
		Message:  msg,
	}}
}
