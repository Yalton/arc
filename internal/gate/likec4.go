package gate

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	c4MarkerBegin = "// arc:likec4:begin"
	c4MarkerEnd   = "// arc:likec4:end"
)

// checkLikeC4 verifies in CI (--base) that the system's LikeC4 map (the file
// 'arc sync' resolves, normally architecture/<system>.c4; when tracked in
// the repository) is up-to-date with the code's import graph. A hand-written
// file without arc's markers is not arc's to judge, and neither is an
// ambiguous choice between several files (arc-p71).
func checkLikeC4(ctx *Context) ([]Finding, error) {
	if !ctx.Base || ctx.Reg == nil || ctx.ExpectedLikeC4 == nil || strings.TrimSpace(ctx.Reg.System.Name) == "" {
		return nil, nil
	}
	rel, want, err := ctx.ExpectedLikeC4()
	if err != nil || rel == "" {
		return nil, err
	}
	abs := filepath.Join(ctx.Root, filepath.FromSlash(rel))
	existing, err := os.ReadFile(abs)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	got := extractC4Block(string(existing))
	if got == "" && strings.TrimSpace(string(existing)) != "" {
		return nil, nil // hand-written map without arc markers: arc never manages it (arc-t6d)
	}
	if withoutCounts(got) != withoutCounts(want) {
		return []Finding{{
			Severity: Error,
			Path:     rel,
			Entry:    "likec4.stale",
			Message:  fmt.Sprintf("%s is stale relative to code imports; run 'arc sync' and commit the updated file", rel),
		}}, nil
	}
	return nil, nil
}

// Before arc-ego, arc wrote each component's file and symbol count into the
// block. Repositories move to a new arc one by one, so a block written by an
// older arc on the owner's machine or a worker still meets a newer gate in
// CI. The counts carry no structure, so the comparison leaves them out.
var (
	c4CountTechnology = regexp.MustCompile(`(?m)^[ \t]*technology '\d+ files, \d+ symbols'\n`)
	c4CountInFocus    = regexp.MustCompile(`(description 'Focused view for [^'(]*?) \(\d+ files, \d+ symbols\)'`)
)

func withoutCounts(block string) string {
	block = c4CountTechnology.ReplaceAllString(block, "")
	return c4CountInFocus.ReplaceAllString(block, "$1'")
}

func extractC4Block(src string) string {
	bi := strings.Index(src, c4MarkerBegin)
	ei := strings.Index(src, c4MarkerEnd)
	if bi < 0 || ei <= bi {
		return ""
	}
	end := ei + len(c4MarkerEnd)
	if end < len(src) && src[end] == '\n' {
		end++
	}
	return src[bi:end]
}
