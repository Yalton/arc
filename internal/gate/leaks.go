package gate

import (
	"fmt"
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
		if sev == "" || matchesAny(c.AllowFiles, fc.Path) {
			continue
		}
		for _, ln := range fc.Added {
			for _, p := range c.Patterns {
				if !c.matches(p.re, ln.Text) {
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
		if boundedMatch(names, ln.Text, nil, wordRune, wordRune) {
			out = append(out, Finding{Severity: sev, Path: fc.Path, Line: ln.Num, Entry: "leaks:name",
				Message: fmt.Sprintf("%s (%s) on an added line; remove it", n.Says, n.Env)})
		}
	}
	return out
}

// matches reports whether re matches text at a place the class's
// reject_before/reject_after and allow_values let through.
func (c *leakClass) matches(re *regexp.Regexp, text string) bool {
	reject := func(r *regexp.Regexp) func(rune) bool {
		if r == nil {
			return nil
		}
		return func(ch rune) bool { return r.MatchString(string(ch)) }
	}
	return boundedMatch(re, text, c.allowValues, reject(c.before), reject(c.after))
}

// boundedMatch reports a match of re in text that no allow pattern accepts
// and whose neighbouring characters pass the reject tests (nil: any). Go's
// regexp has no lookaround, so this stands in for (?<!...) and (?!...).
func boundedMatch(re *regexp.Regexp, text string, allow []*regexp.Regexp, before, after func(rune) bool) bool {
	for _, loc := range re.FindAllStringIndex(text, -1) {
		if before != nil && loc[0] > 0 {
			if r, _ := utf8.DecodeLastRuneInString(text[:loc[0]]); before(r) {
				continue
			}
		}
		if after != nil && loc[1] < len(text) {
			if r, _ := utf8.DecodeRuneInString(text[loc[1]:]); after(r) {
				continue
			}
		}
		if anyMatch(allow, text[loc[0]:loc[1]]) {
			continue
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
			Message: fmt.Sprintf("personal names not checked: %s is unset or empty (set it from the CI secret of the same name)", n.Env)}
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
