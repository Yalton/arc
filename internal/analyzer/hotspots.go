package analyzer

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"sort"
	"strings"
	"time"
)

func init() { MustRegister(hotspotsAnalyzer{}) }

type hotspotsAnalyzer struct{}

func (hotspotsAnalyzer) Meta() Meta {
	return Meta{
		ID:    "hotspots",
		Title: "High-Churn Complexity Hotspots",

		Summary:     "Finds complex files that change often, where bugs tend to collect.",
		Scope:       "file",
		DefaultMode: ModeWarn,
		DefaultThresholds: map[string]float64{
			"score_threshold": 500,
			"min_commits":     4,
		},
	}
}

func (hotspotsAnalyzer) Run(in Input) ([]Finding, error) {
	if in.Root == "" {
		return nil, nil
	}
	churn, err := gitChurn30d(in.Root)
	if err != nil && in.Notice != nil {
		in.Notice("hotspots: " + err.Error() + "; churn hotspots were not checked")
	}
	if len(churn) == 0 {
		return nil, nil
	}
	scoreThresh := in.Threshold("score_threshold", 500)
	minCommits := int(in.Threshold("min_commits", 4))

	type hit struct {
		path    string
		commits int
		score   float64
	}
	var hits []hit
	for f, commits := range churn {
		if commits < minCommits || isTestFile(f) || !isCodeFile(f) {
			continue
		}
		if in.Reg != nil && in.Reg.IsIgnored(f) {
			continue
		}
		data, ok := readFile(in, f)
		if !ok {
			continue
		}
		lines := bytes.Count(data, []byte{'\n'}) + 1
		cc := estimateComplexity(string(data))
		score := float64(commits) * float64(lines+cc*5)
		if score >= scoreThresh {
			hits = append(hits, hit{path: f, commits: commits, score: score})
		}
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	if len(hits) > 10 {
		hits = hits[:10]
	}

	var out []Finding
	for _, h := range hits {
		comp := ""
		if in.Reg != nil {
			if c := in.Reg.Owner(h.path); c != nil {
				comp = c.ID
			}
		}
		out = append(out, Finding{
			Code:      "AUDIT-HOTSPOTS",
			Component: comp,
			Path:      h.path,
			Metric:    h.score,
			Message:   fmt.Sprintf("churn hotspot: %d commits in 30d with complexity score %.0f; consider stabilizing or splitting", h.commits, h.score),
		})
	}
	return out, nil
}

// churnTimeout bounds the history read; a loaded machine can take longer.
var churnTimeout = 3 * time.Second

// gitChurn30d counts the commits of the last 30 days per file. Only running
// out of time is an error: a folder without git or commits has no churn.
func gitChurn30d(root string) (map[string]int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), churnTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "log", "--since=30 days ago", "--name-only", "--pretty=format:")
	cmd.Dir = root
	raw, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("git log took longer than %s", churnTimeout)
	}
	if err != nil {
		return nil, nil
	}
	counts := map[string]int{}
	for _, line := range strings.Split(string(raw), "\n") {
		f := strings.TrimSpace(line)
		if f != "" {
			counts[f]++
		}
	}
	return counts, nil
}
