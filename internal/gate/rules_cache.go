package gate

import (
	"fmt"
	"regexp"

	"github.com/Yalton/arc/internal/server"
)

// checkCachedRules runs approved regex rules from the local offline rule bundle
// cache (.arch/cache/rules-bundle.json) against added lines in the change set.
// Missing cache is a no-op so local <1s gates work offline without a server.
func checkCachedRules(ctx *Context) ([]Finding, error) {
	if ctx.Changes == nil {
		return nil, nil
	}
	bundle, err := server.LoadCachedRuleBundle(ctx.Root)
	if err != nil {
		return []Finding{{Severity: Warning, Message: "cached rule bundle unreadable: " + err.Error()}}, nil
	}
	if bundle == nil || len(bundle.Rules) == 0 {
		return nil, nil
	}

	type compiledRule struct {
		rule server.RuleRecord
		re   *regexp.Regexp
	}
	var compiled []compiledRule
	for _, r := range bundle.Rules {
		if r.Status != "approved" || r.Kind != "regex" {
			continue
		}
		re, err := regexp.Compile(r.Pattern)
		if err != nil {
			continue
		}
		compiled = append(compiled, compiledRule{rule: r, re: re})
	}
	if len(compiled) == 0 {
		return nil, nil
	}

	var out []Finding
	for _, fc := range ctx.Changes.Files {
		if ctx.Reg != nil && ctx.Reg.IsIgnored(fc.Path) {
			continue
		}
		for _, ln := range fc.Added {
			for _, cr := range compiled {
				if cr.re.MatchString(ln.Text) {
					sev := Error
					if cr.rule.Severity == "warning" {
						sev = Warning
					}
					msg := cr.rule.Message
					if msg == "" {
						msg = fmt.Sprintf("matches approved rule %q (%s)", cr.rule.Title, cr.rule.ID)
					}
					out = append(out, Finding{
						Severity: sev,
						Path:     fc.Path,
						Line:     ln.Num,
						Entry:    "rule:" + cr.rule.ID,
						Message:  msg,
					})
				}
			}
		}
	}
	return out, nil
}
