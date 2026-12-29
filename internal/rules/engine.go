// Package rules implements Arc v0.2's polyglot <0.2s declarative rule runner
// (ast_grep, linter_cmd, forbidden_pattern, forbidden_import, required_pattern,
// threshold_override) and composable starter packs + deterministic stack detection.
package rules

import (
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/bmatcuk/doublestar/v4"

	"github.com/Yalton/arc/internal/gitx"
	"github.com/Yalton/arc/internal/imports"
	"github.com/Yalton/arc/internal/registry"
)

// RuleKind enumerates the declarative rule building blocks supported without
// Go recompilation.
type RuleKind string

const (
	KindAstGrep           RuleKind = "ast_grep"
	KindLinterCmd         RuleKind = "linter_cmd"
	KindForbiddenPattern  RuleKind = "forbidden_pattern"
	KindForbiddenImport   RuleKind = "forbidden_import"
	KindRequiredPattern   RuleKind = "required_pattern"
	KindThresholdOverride RuleKind = "threshold_override"
)

// Rule is a single declarative standard rule scoped to one or more stack tags
// (e.g. "base", "lang:csharp", "fw:godot-4", "type:web-service", "repo:foo").
type Rule struct {
	ID        string   `json:"id" yaml:"id"`
	Title     string   `json:"title" yaml:"title"`
	Tags      []string `json:"tags,omitempty" yaml:"tags,omitempty"` // all listed tags must match active stack (AND)
	Kind      RuleKind `json:"kind" yaml:"kind"`
	Mode      string   `json:"mode,omitempty" yaml:"mode,omitempty"` // "block" | "warn" | "off"
	FileGlob  string   `json:"file_glob,omitempty" yaml:"file_glob,omitempty"`
	CrateDeps []string `json:"crate_deps,omitempty" yaml:"crate_deps,omitempty"` // Rust: only crates whose Cargo.toml depends on one of these
	AllowedIn []string `json:"allowed_in,omitempty" yaml:"allowed_in,omitempty"`
	// AllowValues (forbidden_pattern only) are expressions anchored where a
	// match starts: a match the text from that point matches is not a hit.
	AllowValues []string           `json:"allow_values,omitempty" yaml:"allow_values,omitempty"`
	Pattern     string             `json:"pattern,omitempty" yaml:"pattern,omitempty"`
	Language    string             `json:"language,omitempty" yaml:"language,omitempty"` // for ast_grep
	Command     []string           `json:"command,omitempty" yaml:"command,omitempty"`   // for linter_cmd ({changed_files})
	FromGlob    string             `json:"from_glob,omitempty" yaml:"from_glob,omitempty"`
	DenyGlob    string             `json:"deny_glob,omitempty" yaml:"deny_glob,omitempty"`
	Thresholds  map[string]float64 `json:"thresholds,omitempty" yaml:"thresholds,omitempty"`
	Message     string             `json:"message" yaml:"message"`
	DocURL      string             `json:"doc_url,omitempty" yaml:"doc_url,omitempty"`
}

// Violation is one rule hit.
type Violation struct {
	RuleID   string `json:"rule_id"`
	Severity string `json:"severity"` // "error", "warning", "info"
	Path     string `json:"path,omitempty"`
	Line     int    `json:"line,omitempty"`
	Message  string `json:"message"`
}

// EvalOptions controls a rule evaluation pass.
type EvalOptions struct {
	Root         string
	Changes      *gitx.ChangeSet
	AllFiles     []string
	ActiveTags   []string
	Approved     bool // ARC_APPROVED=1 allows inline 'arc:allow' suppression
	RunExternals bool // true to invoke ast-grep / linter_cmd when installed
	ReadFile     func(path string) ([]byte, bool, error)

	crates *crateDeps // per-Evaluate Cargo.toml cache for Rule.CrateDeps
}

// ActiveForTags reports whether r applies to the active stack tags.
// Every tag in r.Tags must be present in active (empty r.Tags matches all).
func (r Rule) ActiveForTags(active map[string]bool) bool {
	for _, t := range r.Tags {
		if t == "*" || t == "base" {
			continue
		}
		if !active[strings.ToLower(t)] {
			return false
		}
	}
	return true
}

// Evaluate runs all active rules in list against opts and returns violations.
func Evaluate(list []Rule, opts EvalOptions) []Violation {
	if opts.Changes == nil {
		return nil
	}
	tagSet := map[string]bool{"base": true}
	for _, t := range opts.ActiveTags {
		tagSet[strings.ToLower(t)] = true
	}

	opts.crates = newCrateDeps(opts.ReadFile)

	var out []Violation
	for _, r := range list {
		if r.Mode == "off" || !r.ActiveForTags(tagSet) {
			continue
		}
		sev := "error"
		if r.Mode == "warn" || r.Mode == "warning" {
			sev = "warning"
		}
		switch r.Kind {
		case KindForbiddenPattern, "regex":
			out = append(out, evalForbiddenPattern(r, sev, opts)...)
		case KindForbiddenImport:
			out = append(out, evalForbiddenImport(r, sev, opts)...)
		case KindRequiredPattern:
			out = append(out, evalRequiredPattern(r, sev, opts)...)
		case KindAstGrep:
			if opts.RunExternals {
				out = append(out, evalAstGrep(r, sev, opts)...)
			}
		case KindLinterCmd:
			if opts.RunExternals {
				out = append(out, evalLinterCmd(r, sev, opts)...)
			}
		case KindThresholdOverride:
			// Applied by callers when merging threshold maps.
		}
	}
	return out
}

func evalForbiddenPattern(r Rule, sev string, opts EvalOptions) []Violation {
	re, err := regexp.Compile(r.Pattern)
	if err != nil {
		return nil
	}
	var allow []*regexp.Regexp
	for _, v := range r.AllowValues {
		a, err := regexp.Compile(`^(?:` + v + `)`)
		if err != nil {
			return nil
		}
		allow = append(allow, a)
	}
	var out []Violation
	for _, fc := range opts.Changes.Files {
		if fc.Status == gitx.Deleted || isTestFile(fc.Path) {
			continue
		}
		if !matchGlobOrAll(r.FileGlob, fc.Path) || matchAnyGlob(r.AllowedIn, fc.Path) || !opts.crates.allows(r, fc.Path) {
			continue
		}
		testLines := rustTestCode(fc.Path, opts)
		for _, ln := range fc.Added {
			if isCommentLine(ln.Text) || testLines[ln.Num] {
				continue
			}
			if strings.Contains(ln.Text, "arc:allow") && opts.Approved {
				continue
			}
			if forbiddenHit(re, allow, ln.Text) {
				msg := r.Message
				if msg == "" {
					msg = fmt.Sprintf("forbidden pattern %q matched (%s)", r.Title, r.ID)
				}
				out = append(out, Violation{
					RuleID:   r.ID,
					Severity: sev,
					Path:     fc.Path,
					Line:     ln.Num,
					Message:  msg,
				})
			}
		}
	}
	return out
}

// forbiddenHit reports whether text holds a match of re that no allow
// expression accepts, each tried on the text from the match's start.
func forbiddenHit(re *regexp.Regexp, allow []*regexp.Regexp, text string) bool {
	for _, m := range re.FindAllStringIndex(text, -1) {
		allowed := false
		for _, a := range allow {
			allowed = allowed || a.MatchString(text[m[0]:])
		}
		if !allowed {
			return true
		}
	}
	return false
}

func evalForbiddenImport(r Rule, sev string, opts EvalOptions) []Violation {
	if r.FromGlob == "" || r.DenyGlob == "" {
		return nil
	}
	var files []string
	for _, fc := range opts.Changes.Files {
		if fc.Status == gitx.Deleted || isTestFile(fc.Path) {
			continue
		}
		if matchGlobOrAll(r.FromGlob, fc.Path) && !matchAnyGlob(r.AllowedIn, fc.Path) {
			files = append(files, fc.Path)
		}
	}
	if len(files) == 0 {
		return nil
	}
	readFn := opts.ReadFile
	var (
		imps map[string][]imports.Import
		err  error
	)
	if readFn != nil {
		imps, err = imports.ImportsWith(opts.Root, files, imports.ReadFunc(readFn))
	} else {
		imps, err = imports.Imports(opts.Root, files)
	}
	if err != nil {
		return nil
	}
	var out []Violation
	for _, f := range files {
		for _, imp := range imps[f] {
			target := imp.Path
			if target == "" {
				target = imp.Raw
			}
			if matchGlobOrAll(r.DenyGlob, target) {
				msg := r.Message
				if msg == "" {
					msg = fmt.Sprintf("forbidden import %q from %s (%s)", target, f, r.ID)
				}
				out = append(out, Violation{
					RuleID:   r.ID,
					Severity: sev,
					Path:     f,
					Line:     imp.Line,
					Message:  msg,
				})
			}
		}
	}
	return out
}

func evalRequiredPattern(r Rule, sev string, opts EvalOptions) []Violation {
	re, err := regexp.Compile(r.Pattern)
	if err != nil {
		return nil
	}
	var matchedFiles []string
	for _, fc := range opts.Changes.Files {
		if fc.Status == gitx.Deleted || isTestFile(fc.Path) {
			continue
		}
		if matchGlobOrAll(r.FileGlob, fc.Path) {
			matchedFiles = append(matchedFiles, fc.Path)
		}
	}
	if len(matchedFiles) == 0 {
		return nil
	}
	for _, f := range matchedFiles {
		if opts.ReadFile == nil {
			continue
		}
		data, ok, err := opts.ReadFile(f)
		if err != nil || !ok {
			continue
		}
		if re.Match(data) {
			return nil // satisfied by at least one matching changed file
		}
	}
	return []Violation{{
		RuleID:   r.ID,
		Severity: sev,
		Path:     matchedFiles[0],
		Message:  r.Message,
	}}
}

func matchGlobOrAll(glob, rel string) bool {
	if glob == "" || glob == "*" || glob == "**" {
		return true
	}
	ok, err := doublestar.PathMatch(glob, filepath.ToSlash(rel))
	return err == nil && ok
}

func matchAnyGlob(globs []string, rel string) bool {
	rel = filepath.ToSlash(rel)
	for _, g := range globs {
		if ok, err := doublestar.PathMatch(g, rel); err == nil && ok {
			return true
		}
	}
	return false
}

func isCommentLine(line string) bool {
	t := strings.TrimSpace(line)
	return strings.HasPrefix(t, "//") || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "/*") || strings.HasPrefix(t, "*")
}

func isTestFile(p string) bool {
	lower := strings.ToLower(filepath.ToSlash(p))
	return registry.IsTest(filepath.ToSlash(p)) ||
		strings.HasPrefix(path.Base(lower), "test_") ||
		strings.Contains(lower, ".test.") || strings.Contains(lower, ".spec.")
}

// rustTestCode returns the test-code lines (#[cfg(test)] modules and #[test]
// functions) of a Rust file as it is in the change, or nil for other
// languages or when the file cannot be read.
func rustTestCode(p string, opts EvalOptions) map[int]bool {
	if path.Ext(p) != ".rs" || opts.ReadFile == nil {
		return nil
	}
	data, ok, err := opts.ReadFile(p)
	if err != nil || !ok {
		return nil
	}
	return rustTestLines(data)
}
