package gate

import (
	"fmt"
	"math"
	"os"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Yalton/arc/internal/gitx"
)

// checkLeaks scans the lines the change adds for secrets, email addresses,
// phone numbers, .lan host names and the owner's personal names (SPEC.md,
// "leaks"; the fleet rule no-leaks). What blocks depends on the
// repository's visibility (registry leaks.visibility) and the class's
// action in the configuration (leaks.yaml, or ARC_LEAKS_CONFIG). Findings
// name the file, line and rule, never the matched text. Unlike the standards
// check it reads every added line: comments, docs and data files leak too.
// With --all nothing blocks: the rule judges what a change adds, so
// existing lines only warn.
func checkLeaks(ctx *Context) ([]Finding, error) {
	if ctx.Changes == nil {
		return nil, nil
	}
	getenv := ctx.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	cfg, err := loadLeaksConfig(getenv)
	if err != nil {
		return nil, err
	}
	s := leakScan{ctx: ctx, cfg: cfg, public: ctx.Reg != nil && ctx.Reg.PublicLeaks()}
	var out []Finding
	names, info := s.names(getenv)
	if info != nil {
		out = append(out, *info)
	}
	for _, fc := range ctx.Changes.Files {
		if fc.Status == gitx.Deleted || len(fc.Added) == 0 || matchesAny(cfg.SkipFiles, fc.Path) {
			continue
		}
		fs := s.file(fc, names)
		sort.SliceStable(fs, func(i, j int) bool { return fs[i].Line < fs[j].Line })
		out = append(out, fs...)
	}
	return out, nil
}

type leakScan struct {
	ctx    *Context
	cfg    *leaksConfig
	public bool
}

// severity turns a class policy into a finding severity for path; "" means
// the class is allowed and not reported.
func (s leakScan) severity(public, private string, warnFiles []string, path string) Severity {
	policy := private
	if s.public {
		policy = public
	}
	switch s.cfg.action(policy, s.ctx.Now) {
	case leakAllow:
		return ""
	case leakWarn:
		return Warning
	}
	if s.ctx.All || path != "" && matchesAny(warnFiles, path) {
		return Warning
	}
	return Error
}

func (s leakScan) file(fc gitx.FileChange, names *regexp.Regexp) []Finding {
	var out []Finding
	for i := range s.cfg.Classes {
		c := &s.cfg.Classes[i]
		sev := s.severity(c.Public, c.Private, c.WarnFiles, fc.Path)
		if sev == "" || matchesAny(c.AllowFiles, fc.Path) || anyMatch(c.allowPaths, fc.Path) {
			continue
		}
		for _, ln := range fc.Added {
			lower := strings.ToLower(ln.Text)
			for j := range c.Patterns {
				p := &c.Patterns[j]
				if !c.hit(p, fc.Path, ln.Text, lower) {
					continue
				}
				entry := "leaks:" + c.ID
				if p.ID != c.ID {
					entry += ":" + p.ID
				}
				out = append(out, Finding{Severity: sev, Path: fc.Path, Line: ln.Num, Entry: entry,
					Message: fmt.Sprintf("%s (%s) on an added line; %s", c.Says, entry, c.Fix)})
			}
		}
	}
	if names == nil {
		return out
	}
	n := s.cfg.Names
	sev := s.severity(n.Public, n.Private, nil, "")
	for _, ln := range fc.Added {
		if wholeWordMatch(names, ln.Text) {
			out = append(out, Finding{Severity: sev, Path: fc.Path, Line: ln.Num, Entry: "leaks:name",
				Message: fmt.Sprintf("%s (%s) on an added line; remove it", n.Says, n.Env)})
		}
	}
	return out
}

// hit reports whether p matches text, a line of path (lower is text in
// lower case), at a place the pattern and its class let through: keywords
// present, path accepted, the text before and after the match not
// rejected (Go's regexp has no lookaround; reject_before/after, matched
// against the rest of the line on each side, stand in for it), the
// value's entropy high enough, and no allow list or stopword accepting it.
func (c *leakClass) hit(p *leakPattern, path, text, lower string) bool {
	if len(p.Keywords) > 0 && !containsAny(lower, p.Keywords) {
		return false
	}
	if p.path != nil && !p.path.MatchString(path) || anyMatch(p.allowPaths, path) {
		return false
	}
	for _, m := range p.re.FindAllStringSubmatchIndex(text, -1) {
		if c.before != nil && c.before.MatchString(text[:m[0]]) || c.after != nil && c.after.MatchString(text[m[1]:]) {
			continue
		}
		v := leakValue(text, m, p.Group)
		if p.Entropy > 0 && shannonEntropy(v) < p.Entropy {
			continue
		}
		if anyMatch(c.allowValues, v) || anyMatch(p.allowValues, v) || containsAny(strings.ToLower(v), c.Stopwords) {
			continue
		}
		return true
	}
	return false
}

// leakValue is the part of a match the pattern judges: group g, or with g
// 0 the first non-empty group, or the whole match (gitleaks' secretGroup).
func leakValue(text string, m []int, g int) string {
	if g > 0 {
		if m[2*g] < 0 {
			return ""
		}
		return text[m[2*g]:m[2*g+1]]
	}
	for i := 2; i+1 < len(m); i += 2 {
		if m[i] >= 0 && m[i+1] > m[i] {
			return text[m[i]:m[i+1]]
		}
	}
	return text[m[0]:m[1]]
}

// shannonEntropy is the Shannon entropy of s in bits per byte, as gitleaks
// computes it.
func shannonEntropy(s string) float64 {
	if s == "" {
		return 0
	}
	var counts [256]int
	for i := 0; i < len(s); i++ {
		counts[s[i]]++
	}
	n := float64(len(s))
	e := 0.0
	for _, c := range counts {
		if c > 0 {
			p := float64(c) / n
			e -= p * math.Log2(p)
		}
	}
	return e
}

// containsAny reports whether lower contains any of words, which the
// config loader has put in lower case.
func containsAny(lower string, words []string) bool {
	for _, w := range words {
		if strings.Contains(lower, w) {
			return true
		}
	}
	return false
}

// wholeWordMatch reports a match of re in text with no letter, digit or
// underscore just before or after it.
func wholeWordMatch(re *regexp.Regexp, text string) bool {
	for _, loc := range re.FindAllStringIndex(text, -1) {
		if loc[0] > 0 {
			if r, _ := utf8.DecodeLastRuneInString(text[:loc[0]]); wordRune(r) {
				continue
			}
		}
		if loc[1] < len(text) {
			if r, _ := utf8.DecodeRuneInString(text[loc[1]:]); wordRune(r) {
				continue
			}
		}
		return true
	}
	return false
}

func anyMatch(res []*regexp.Regexp, s string) bool {
	for _, re := range res {
		if re.MatchString(s) {
			return true
		}
	}
	return false
}

func wordRune(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r) }

// names builds the whole-word pattern of the owner's names from the
// environment variable the configuration names. With no list it returns an
// info finding saying names were not checked, never a silent pass.
func (s leakScan) names(getenv func(string) string) (*regexp.Regexp, *Finding) {
	n := s.cfg.Names
	if n == nil || s.severity(n.Public, n.Private, nil, "") == "" {
		return nil, nil
	}
	list := parseNameList(getenv(n.Env))
	if len(list) == 0 {
		return nil, &Finding{Severity: Info, Entry: "leaks:name",
			Message: fmt.Sprintf("personal names not checked: %s is unset or empty (set it from the CI secret or Actions variable of the same name)", n.Env)}
	}
	// Longest first, so a name is not hidden by a shorter one it starts with.
	sort.Slice(list, func(i, j int) bool { return len(list[i]) > len(list[j]) })
	alts := make([]string, len(list))
	for i, name := range list {
		words := strings.Fields(name)
		for j, w := range words {
			words[j] = regexp.QuoteMeta(w)
		}
		alts[i] = strings.Join(words, `\s+`)
	}
	return regexp.MustCompile(`(?i)(?:` + strings.Join(alts, "|") + `)`), nil
}

// parseNameList reads one name per line, skipping blank and # lines.
func parseNameList(text string) []string {
	var out []string
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
			out = append(out, l)
		}
	}
	return out
}
