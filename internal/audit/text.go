package audit

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Yalton/arc/internal/analyzer"
)

// MaxNewShown is how many new external-check findings the text lists per
// check; --json has all of them.
const MaxNewShown = 10

// Text renders the report as plain text, for people and for the
// architect prompt.
func (r *Report) Text() string {
	var w strings.Builder
	base := "no commit before the window; history starts inside it"
	if r.Base != "" {
		base = "base " + short(r.Base)
	}
	fmt.Fprintf(&w, "arc audit: %s to %s (since %s; %s)\n", r.From, r.To, r.Since, base)

	w.WriteString("\nNon-test LOC per concept (window start -> now):\n")
	if len(r.Concepts) == 0 {
		w.WriteString("  none\n")
	}
	width := 0
	for _, c := range r.Concepts {
		width = max(width, len(c.ID))
	}
	for _, c := range r.Concepts {
		fmt.Fprintf(&w, "  %-*s %6d -> %6d  (%+d)\n", width, c.ID, c.Before, c.Now, c.Delta)
	}

	h := r.History
	ratio := "n/a"
	if h.FixFeatRatio != nil {
		ratio = fmt.Sprintf("%.2f", *h.FixFeatRatio)
	}
	fmt.Fprintf(&w, "\nHistory: %d commit(s), +%d -%d lines; fix: %d, feat: %d (fix/feat %s)\n",
		h.Commits, h.Added, h.Deleted, h.Fix, h.Feat, ratio)

	w.WriteString("\nHotspots (files by fix commits):\n")
	if len(r.Hotspots) == 0 {
		w.WriteString("  none\n")
	}
	for _, s := range r.Hotspots {
		fmt.Fprintf(&w, "  %3d  %s\n", s.FixCommits, s.Path)
	}

	list(&w, "Unowned files", r.Unowned)
	list(&w, "Draft concepts", r.Drafts)
	list(&w, "Concepts without a reason", r.NoReason)
	var multi []string
	for _, c := range r.MultiStorage {
		multi = append(multi, c.ID+": "+strings.Join(c.Storage, ", "))
	}
	list(&w, "Concepts owning several tables", multi)
	var flags []string
	for _, f := range r.ExpiredFlags {
		flags = append(flags, fmt.Sprintf("%s (%s) expired %s", f.Name, orNone(f.Concept), f.Expires)+bead(f.Bead))
	}
	list(&w, "Expired flags", flags)
	list(&w, "Overdue removals", removalLines(r.OverdueRemovals))
	list(&w, "Removals whose bead is closed but paths remain", removalLines(r.ClosedBeadRemovals))

	w.WriteString("\nExternal checks:\n")
	if len(r.Checks) == 0 {
		w.WriteString("  none configured\n")
	}
	for _, c := range r.Checks {
		if c.Error != "" {
			fmt.Fprintf(&w, "  %s: error: %s\n", c.ID, c.Error)
			continue
		}
		fmt.Fprintf(&w, "  %s: %d finding(s), %d baselined, %d new\n", c.ID, c.Findings, c.Baselined, len(c.New))
		for i, l := range c.New {
			if i == MaxNewShown {
				fmt.Fprintf(&w, "    ... and %d more\n", len(c.New)-MaxNewShown)
				break
			}
			w.WriteString("    " + l + "\n")
		}
	}

	if len(r.ArchitectureFindings) > 0 {
		w.WriteString("\nArchitecture findings:\n")
		grouped := map[string][]analyzer.Finding{}
		var codes []string
		for _, f := range r.ArchitectureFindings {
			if _, ok := grouped[f.Code]; !ok {
				codes = append(codes, f.Code)
			}
			grouped[f.Code] = append(grouped[f.Code], f)
		}
		sort.Strings(codes)
		for _, code := range codes {
			fs := grouped[code]
			fmt.Fprintf(&w, "  [%s] %s (%d):\n", code, fs[0].Severity, len(fs))
			for i, f := range fs {
				if i == MaxNewShown {
					fmt.Fprintf(&w, "    ... and %d more\n", len(fs)-MaxNewShown)
					break
				}
				loc := f.Path
				if f.Line > 0 {
					loc = fmt.Sprintf("%s:%d", f.Path, f.Line)
				}
				if loc != "" {
					fmt.Fprintf(&w, "    %s: %s\n", loc, f.Message)
				} else {
					fmt.Fprintf(&w, "    %s\n", f.Message)
				}
			}
		}
	}

	if len(r.OversizedFiles) > 0 || len(r.OversizedFuncs) > 0 {
		w.WriteString("\nOversized files / functions:\n")
		for i, f := range r.OversizedFiles {
			if i == MaxNewShown {
				fmt.Fprintf(&w, "  ... and %d more oversized file(s) in %s\n", len(r.OversizedFiles)-MaxNewShown, dirSummary(r.OversizedFiles[i:]))
				break
			}
			fmt.Fprintf(&w, "  file  %s: %d lines (limit %d)\n", f.Path, f.Lines, f.Limit)
		}
		for i, fn := range r.OversizedFuncs {
			if i == MaxNewShown {
				fmt.Fprintf(&w, "  ... and %d more oversized function(s) in %s\n", len(r.OversizedFuncs)-MaxNewShown, dirSummary(r.OversizedFuncs[i:]))
				break
			}
			fmt.Fprintf(&w, "  func  %s:%d %s: %d lines (limit %d)\n", fn.Path, fn.Line, fn.Name, fn.Lines, fn.Limit)
		}
	}

	for _, n := range r.Notices {
		w.WriteString("\nNotice: " + n + "\n")
	}
	return strings.TrimSuffix(w.String(), "\n")
}

func list(w *strings.Builder, title string, items []string) {
	fmt.Fprintf(w, "\n%s: ", title)
	if len(items) == 0 {
		w.WriteString("none\n")
		return
	}
	fmt.Fprintf(w, "%d\n", len(items))
	for _, it := range items {
		w.WriteString("  " + it + "\n")
	}
}

func removalLines(rs []RemovalItem) []string {
	var out []string
	for _, rm := range rs {
		s := rm.ID
		if rm.What != "" {
			s += " (" + rm.What + ")"
		}
		if rm.RemoveBy != "" {
			s += " due " + rm.RemoveBy
		}
		if rm.ReplacedBy != "" {
			s += ", replaced by " + rm.ReplacedBy
		}
		out = append(out, s+bead(rm.Bead))
	}
	return out
}

func bead(id string) string {
	if id == "" {
		return ""
	}
	return " [bead " + id + "]"
}

func orNone(s string) string {
	if s == "" {
		return "no concept"
	}
	return s
}

func short(hash string) string {
	if len(hash) > 12 {
		return hash[:12]
	}
	return hash
}

// readRegular reads a repository file, and false for anything that is not
// a regular file.
func readRegular(root, rel string) ([]byte, bool, error) {
	p := filepath.Join(root, filepath.FromSlash(rel))
	fi, err := os.Lstat(p)
	if os.IsNotExist(err) {
		return nil, false, nil
	}
	if err != nil || !fi.Mode().IsRegular() {
		return nil, false, err
	}
	data, err := os.ReadFile(p)
	return data, err == nil, err
}

// maxSummaryDirs caps the folders dirSummary names.
const maxSummaryDirs = 8

// dirSummary names the folders of the size items the text report does not
// list, most items first, so oversized files past the first few are still
// located rather than hidden (arc-hnn): "src/a (12), src/b (3)".
func dirSummary(items []SizeItem) string {
	count := map[string]int{}
	for _, it := range items {
		count[path.Dir(it.Path)]++
	}
	dirs := make([]string, 0, len(count))
	for d := range count {
		dirs = append(dirs, d)
	}
	sort.Slice(dirs, func(i, j int) bool {
		if count[dirs[i]] != count[dirs[j]] {
			return count[dirs[i]] > count[dirs[j]]
		}
		return dirs[i] < dirs[j]
	})
	var parts []string
	for i, d := range dirs {
		if i == maxSummaryDirs {
			parts = append(parts, fmt.Sprintf("%d more folder(s)", len(dirs)-maxSummaryDirs))
			break
		}
		parts = append(parts, fmt.Sprintf("%s (%d)", d, count[d]))
	}
	return strings.Join(parts, ", ")
}
