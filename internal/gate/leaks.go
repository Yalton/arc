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
// phone numbers, .lan host names, private IP addresses, home and workstation
// paths, and the owner's personal names (SPEC.md, "leaks"; the fleet rule
// no-leaks). What blocks depends on the repository's visibility (registry
// leaks.visibility) and the class's action in the configuration (leaks.yaml,
// or ARC_LEAKS_CONFIG). In a public repository warn_files does not soften:
// test files block like any other, and the full messages of the commits from
// the merge base to HEAD are scanned for the classes that opt in (messages),
// and their author, committer and signature are judged (commits).
// Findings name the file, line and rule, never the matched text. Unlike the
// standards check it reads every added line: comments, docs and data files
// leak too. With --all nothing blocks: the rule judges what a change adds, so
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
	prefixes := make(map[string]*regexp.Regexp, len(cfg.Classes))
	for i := range cfg.Classes {
		if re := compilePrefixes(&cfg.Classes[i], getenv); re != nil {
			prefixes[cfg.Classes[i].ID] = re
		}
	}
	for _, fc := range ctx.Changes.Files {
		if fc.Status == gitx.Deleted || len(fc.Added) == 0 || matchesAny(cfg.SkipFiles, fc.Path) {
			continue
		}
		fs := s.file(fc, names, prefixes)
		sort.SliceStable(fs, func(i, j int) bool { return fs[i].Line < fs[j].Line })
		out = append(out, fs...)
	}
	if s.public && ctx.Base && ctx.BaseRev != "" {
		fs, err := s.commitMessages(prefixes)
		if err != nil {
			return nil, err
		}
		out = append(out, fs...)
		if fs, err = s.commitPeople(); err != nil {
			return nil, err
		}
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
// the class is allowed and not reported. warn_files soften a blocking class
// only in private repositories: in a public one test files block like any
// other file (arc-4ze).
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
	if s.ctx.All || !s.public && path != "" && matchesAny(warnFiles, path) {
		return Warning
	}
	return Error
}

func (s leakScan) file(fc gitx.FileChange, names *regexp.Regexp, prefixes map[string]*regexp.Regexp) []Finding {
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
		if re := prefixes[c.ID]; re != nil {
			entry := "leaks:" + c.ID + ":prefix"
			for _, ln := range fc.Added {
				if prefixHit(re, ln.Text) {
					out = append(out, Finding{Severity: sev, Path: fc.Path, Line: ln.Num, Entry: entry,
						Message: fmt.Sprintf("%s (%s) on an added line; %s", c.Says, entry, c.Fix)})
				}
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
	list := parseLineList(getenv(n.Env))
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

// parseLineList reads one entry per line, skipping blank and # lines. It
// serves the names list and the workstation path prefixes.
func parseLineList(text string) []string {
	var out []string
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
			out = append(out, l)
		}
	}
	return out
}

// compilePrefixes builds the pattern of a class's workstation path prefixes:
// the configuration's prefixes plus one per line from its environment
// variable (unset or empty means the configuration's alone), each matched
// with at least one path segment after it and a missing separator added, so
// "/data" reads as "/data/". It returns nil when there are no prefixes.
func compilePrefixes(c *leakClass, getenv func(string) string) *regexp.Regexp {
	var alts []string
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		if !strings.HasSuffix(p, "/") && !strings.HasSuffix(p, "\\") {
			p += "/"
		}
		alts = append(alts, regexp.QuoteMeta(p))
	}
	for _, p := range c.Prefixes {
		add(p)
	}
	if c.Env != "" {
		for _, p := range parseLineList(getenv(c.Env)) {
			add(p)
		}
	}
	if len(alts) == 0 {
		return nil
	}
	// The prefix must stand at a path boundary, so a relative path such as
	// assets/data/files/ is not read as an absolute one. Group 1 captures the
	// prefix itself so prefixHit can inspect the full matched path.
	return regexp.MustCompile(`(?:^|[^\w./-])(` + strings.Join(alts, "|") + `)[A-Za-z0-9._-]+`)
}

var mountTarget = regexp.MustCompile(`[A-Za-z0-9._~}/-]:(/[A-Za-z0-9._-]+(?:/[A-Za-z0-9._-]+)*)(?:$|[^A-Za-z0-9._/-])`)

// prefixHit reports whether line contains a workstation path matching re that
// is not below a container folder mounted on the same line (':/folder').
func prefixHit(re *regexp.Regexp, line string) bool {
	locs := re.FindAllStringSubmatchIndex(line, -1)
	if len(locs) == 0 {
		return false
	}
	var mounts []string
	for _, m := range mountTarget.FindAllStringSubmatch(line, -1) {
		mounts = append(mounts, m[1])
	}
	for _, loc := range locs {
		end := loc[1]
		for end < len(line) && isPathByte(line[end]) {
			end++
		}
		if len(mounts) > 0 && !strings.HasPrefix(line[end:], ":/") && underMount(line[loc[2]:end], mounts) {
			continue
		}
		return true
	}
	return false
}

func isPathByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' ||
		b == '.' || b == '_' || b == '-' || b == '/'
}

func underMount(path string, mounts []string) bool {
	for _, m := range mounts {
		if strings.HasPrefix(path, m+"/") {
			return true
		}
	}
	return false
}

// commitMessages scans the full message of every commit from the merge base
// to HEAD in public repositories, for the classes that opt in with messages.
// A finding names the commit's short hash and the rule, never the message or
// a matched value. Private repositories do not read commit messages today
// and keep that behaviour.
func (s leakScan) commitMessages(prefixes map[string]*regexp.Regexp) ([]Finding, error) {
	msgs, err := gitx.MessageLog(s.ctx.Root, s.ctx.BaseRev)
	if err != nil {
		return nil, fmt.Errorf("leaks: reading commit messages: %w", err)
	}
	var out []Finding
	for _, m := range msgs {
		short := m.Hash
		if len(short) > 8 {
			short = short[:8]
		}
		for i := range s.cfg.Classes {
			c := &s.cfg.Classes[i]
			if !c.Messages {
				continue
			}
			sev := s.severity(c.Public, c.Private, nil, "")
			if sev == "" {
				continue
			}
			for _, ln := range strings.Split(m.Body, "\n") {
				lower := strings.ToLower(ln)
				for j := range c.Patterns {
					p := &c.Patterns[j]
					if !c.hit(p, "", ln, lower) {
						continue
					}
					entry := "leaks:" + c.ID
					if p.ID != c.ID {
						entry += ":" + p.ID
					}
					out = append(out, Finding{Severity: sev, Path: "commit " + short, Entry: entry,
						Message: fmt.Sprintf("%s (%s) in the message of commit %s; %s", c.Says, entry, short, c.Fix)})
				}
				// The class's prefixes judge message lines too, so a
				// workstation path in a message is caught like in a file.
				if re := prefixes[c.ID]; re != nil && prefixHit(re, ln) {
					entry := "leaks:" + c.ID + ":prefix"
					out = append(out, Finding{Severity: sev, Path: "commit " + short, Entry: entry,
						Message: fmt.Sprintf("%s (%s) in the message of commit %s; %s", c.Says, entry, short, c.Fix)})
				}
			}
		}
	}
	return out, nil
}
