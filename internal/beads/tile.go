package beads

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/bmatcuk/doublestar/v4"
)

// TileContract is the machine-checked write scope declared by an active bead.
// Edits outside AllowedPaths or to any path matching ReadOnlyInterfaces are
// blocked by 'arc hook' and 'arc gate'.
type TileContract struct {
	BeadID             string   `json:"bead_id"`
	Title              string   `json:"title,omitempty"`
	AllowedPaths       []string `json:"allowed_paths,omitempty"`
	ReadOnlyInterfaces []string `json:"read_only_interfaces,omitempty"`
}

// TileViolation describes why a file path violates a TileContract.
type TileViolation struct {
	BeadID  string `json:"bead_id"`
	Kind    string `json:"kind"` // "read_only_interface" or "outside_allowed_paths"
	Pattern string `json:"pattern,omitempty"`
	Message string `json:"message"`
}

// Empty reports whether the contract declares neither allowed_paths nor
// read_only_interfaces.
func (tc TileContract) Empty() bool {
	return len(tc.AllowedPaths) == 0 && len(tc.ReadOnlyInterfaces) == 0
}

// ParseTileContract extracts allowed_paths and read_only_interfaces from b's
// text (title, description, design, acceptance criteria, notes). Returns nil
// when the bead declares neither field.
func ParseTileContract(b Bead) *TileContract {
	text := Text(b)
	allowed := parseContractPaths(text, "allowed_paths", "allowed paths")
	readonly := parseContractPaths(text, "read_only_interfaces", "read-only interfaces", "read only interfaces")
	if len(allowed) == 0 && len(readonly) == 0 {
		return nil
	}
	return &TileContract{
		BeadID:             b.ID,
		Title:              b.Title,
		AllowedPaths:       allowed,
		ReadOnlyInterfaces: readonly,
	}
}

// CheckPath checks a repo-relative slash-separated path against tc.
// read_only_interfaces takes precedence over allowed_paths so a locked core
// interface inside an allowed directory is still protected.
func (tc TileContract) CheckPath(rel string) *TileViolation {
	rel = normalizeRel(rel)
	if rel == "" {
		return nil
	}
	for _, pat := range tc.ReadOnlyInterfaces {
		if matchTilePattern(pat, rel) {
			return &TileViolation{
				BeadID:  tc.BeadID,
				Kind:    "read_only_interface",
				Pattern: pat,
				Message: fmt.Sprintf(
					"bead %s locks %s as read_only_interfaces (%s); do not edit locked core interfaces directly — flag interface_change_needed (bd label add %s interface_change_needed) for the Lead/Reviewer instead",
					tc.BeadID, rel, pat, tc.BeadID,
				),
			}
		}
	}
	if len(tc.AllowedPaths) > 0 {
		for _, pat := range tc.AllowedPaths {
			if matchTilePattern(pat, rel) {
				return nil
			}
		}
		return &TileViolation{
			BeadID:  tc.BeadID,
			Kind:    "outside_allowed_paths",
			Pattern: strings.Join(tc.AllowedPaths, ", "),
			Message: fmt.Sprintf(
				"bead %s restricts edits to allowed_paths [%s]; %s is outside the active tile — stay inside your tile or flag interface_change_needed (bd label add %s interface_change_needed) for the Lead/Reviewer",
				tc.BeadID, strings.Join(tc.AllowedPaths, ", "), rel, tc.BeadID,
			),
		}
	}
	return nil
}

// CheckContracts checks rel against a set of active tile contracts.
// Any read_only_interfaces lock blocks the edit. For allowed_paths, rel must
// match at least one active contract that declares allowed_paths (so parallel
// active beads in one workspace do not block each other's tiles, while still
// blocking paths outside all active tiles).
func CheckContracts(contracts []TileContract, rel string) *TileViolation {
	rel = normalizeRel(rel)
	if rel == "" || len(contracts) == 0 {
		return nil
	}
	for _, tc := range contracts {
		for _, pat := range tc.ReadOnlyInterfaces {
			if matchTilePattern(pat, rel) {
				return tc.CheckPath(rel)
			}
		}
	}
	var constrained []TileContract
	for _, tc := range contracts {
		if len(tc.AllowedPaths) == 0 {
			continue
		}
		constrained = append(constrained, tc)
		for _, pat := range tc.AllowedPaths {
			if matchTilePattern(pat, rel) {
				return nil
			}
		}
	}
	if len(constrained) == 0 {
		return nil
	}
	if len(constrained) == 1 {
		return constrained[0].CheckPath(rel)
	}
	var ids, pats []string
	for _, tc := range constrained {
		ids = append(ids, tc.BeadID)
		pats = append(pats, tc.AllowedPaths...)
	}
	return &TileViolation{
		BeadID:  strings.Join(ids, ","),
		Kind:    "outside_allowed_paths",
		Pattern: strings.Join(pats, ", "),
		Message: fmt.Sprintf(
			"active beads [%s] restrict edits to allowed_paths [%s]; %s is outside all active tiles — stay inside your tile or flag interface_change_needed for the Lead/Reviewer",
			strings.Join(ids, ", "), strings.Join(pats, ", "), rel,
		),
	}
}

// ActiveTileContracts returns tile contracts for active/claimed beads.
// If ARC_BEAD_ID is set in the environment, only that bead is inspected;
// otherwise all in_progress beads are inspected.
func ActiveTileContracts(c *Client) ([]TileContract, error) {
	if c == nil {
		return nil, nil
	}
	if id := strings.TrimSpace(os.Getenv("ARC_BEAD_ID")); id != "" {
		b, err := c.Show(id)
		if err != nil {
			return nil, err
		}
		if tc := ParseTileContract(b); tc != nil {
			return []TileContract{*tc}, nil
		}
		return nil, nil
	}
	bs, err := c.List("in_progress", time.Time{})
	if err != nil {
		return nil, err
	}
	var out []TileContract
	for _, b := range bs {
		if tc := ParseTileContract(b); tc != nil {
			out = append(out, *tc)
		}
	}
	return out, nil
}

// HasWorkspace reports whether root has a .beads directory, allowing hooks and
// gates to skip invoking bd in repositories that do not use beads.
func HasWorkspace(root string) bool {
	if root == "" {
		return false
	}
	fi, err := os.Stat(filepath.Join(root, ".beads"))
	return err == nil && fi.IsDir()
}

func normalizeRel(p string) string {
	p = strings.TrimSpace(p)
	p = filepath.ToSlash(p)
	p = strings.TrimPrefix(p, "./")
	p = path.Clean(p)
	if p == "." {
		return ""
	}
	return p
}

func matchTilePattern(pattern, rel string) bool {
	pat := strings.TrimSpace(filepath.ToSlash(pattern))
	pat = strings.TrimPrefix(pat, "./")
	if pat == "" {
		return false
	}
	// Trailing slash means everything under that directory.
	if strings.HasSuffix(pat, "/") {
		pat += "**"
	}
	if ok, err := doublestar.PathMatch(pat, rel); err == nil && ok {
		return true
	}
	// A bare directory path without glob metacharacters matches files under it.
	if !strings.ContainsAny(pat, "*?[") {
		clean := path.Clean(pat)
		if rel == clean || strings.HasPrefix(rel, clean+"/") {
			return true
		}
	}
	return false
}

// parseContractPaths extracts path patterns declared under any of the named
// fields. Supports inline comma/bracket lists and multi-line bullet lists.
func parseContractPaths(text string, names ...string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(raw string) {
		for _, tok := range splitContractValues(raw) {
			if tok != "" && !seen[tok] {
				seen[tok] = true
				out = append(out, tok)
			}
		}
	}

	lines := strings.Split(text, "\n")
	for i := 0; i < len(lines); i++ {
		rest, ok := matchContractField(lines[i], names)
		if !ok {
			continue
		}
		if rest != "" {
			add(rest)
			continue
		}
		// Collect subsequent bullet/indented items until blank line or next field/heading.
		for j := i + 1; j < len(lines); j++ {
			t := strings.TrimSpace(lines[j])
			if t == "" {
				break
			}
			if strings.HasPrefix(t, "#") {
				break
			}
			if strings.HasPrefix(t, "- ") || strings.HasPrefix(t, "* ") {
				add(strings.TrimSpace(t[2:]))
				i = j
				continue
			}
			// Stop if another "key:" line starts at top level.
			if isKeyLine(lines[j]) {
				break
			}
			// Allow indented bare path lines.
			if strings.HasPrefix(lines[j], " ") || strings.HasPrefix(lines[j], "\t") {
				add(t)
				i = j
				continue
			}
			break
		}
	}
	return out
}

var contractKeyRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9 _-]{0,40}:`)

func isKeyLine(line string) bool {
	trimmed := strings.TrimLeft(line, " \t")
	if strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* ") {
		return false
	}
	return contractKeyRe.MatchString(trimmed)
}

func matchContractField(line string, names []string) (string, bool) {
	t := strings.TrimSpace(line)
	// Strip leading markdown heading markers or list bullets and bold wrappers.
	t = strings.TrimLeft(t, "#")
	t = strings.TrimSpace(t)
	if strings.HasPrefix(t, "- ") || strings.HasPrefix(t, "* ") {
		t = strings.TrimSpace(t[2:])
	}
	t = strings.TrimPrefix(t, "**")
	lower := strings.ToLower(t)
	for _, name := range names {
		if !strings.HasPrefix(lower, name) {
			continue
		}
		after := t[len(name):]
		after = strings.TrimPrefix(after, "**")
		after = strings.TrimSpace(after)
		if after == "" {
			// Heading style: "## allowed_paths"
			return "", true
		}
		if strings.HasPrefix(after, ":") {
			rest := strings.TrimSpace(after[1:])
			rest = strings.TrimPrefix(rest, "**")
			return strings.TrimSpace(rest), true
		}
	}
	return "", false
}

func splitContractValues(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	if strings.HasPrefix(raw, "[") && strings.HasSuffix(raw, "]") {
		raw = raw[1 : len(raw)-1]
	}
	parts := strings.Split(raw, ",")
	var out []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		p = strings.Trim(p, "`\"'")
		p = strings.TrimSpace(p)
		if p == "" || strings.EqualFold(p, "none") || p == "[]" {
			continue
		}
		out = append(out, p)
	}
	return out
}
