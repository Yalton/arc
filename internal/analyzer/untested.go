package analyzer

import (
	"fmt"
	"path"
	"strings"
)

func init() { MustRegister(untestedAnalyzer{}) }

type untestedAnalyzer struct{}

func (untestedAnalyzer) Meta() Meta {
	return Meta{
		ID:    "untested-components",
		Title: "Untested Components",

		Summary:     "Finds components with no tests.",
		Scope:       "component",
		DefaultMode: ModeWarn,
	}
}

func (untestedAnalyzer) Run(in Input) ([]Finding, error) {
	if in.Reg == nil {
		return nil, nil
	}
	hasCode := map[string]bool{}
	hasTest := map[string]bool{}
	stems := map[string][]string{}
	var testFiles []string

	// Test files count whatever the registry ignores: init's default ignore
	// globs hide them from placement, not from this audit.
	for _, f := range in.Files {
		if isTestFile(f) {
			testFiles = append(testFiles, f)
			continue
		}
		if in.Reg.IsIgnored(f) || !isCodeFile(f) {
			continue
		}
		c := in.Reg.Owner(f)
		if c == nil {
			continue
		}
		hasCode[c.ID] = true
		stem := strings.ToLower(strings.TrimSuffix(path.Base(f), path.Ext(f)))
		stems[stem] = append(stems[stem], c.ID)
		if strings.HasSuffix(f, ".rs") {
			if data, ok := readFile(in, f); ok && hasInlineRustTests(data) {
				hasTest[c.ID] = true
			}
		}
	}

	tt := newTestTargets(in, stems)
	for _, tf := range testFiles {
		for _, id := range tt.covered(tf) {
			hasTest[id] = true
		}
	}

	var out []Finding
	for _, c := range in.Reg.Concepts {
		if !hasCode[c.ID] || hasTest[c.ID] {
			continue
		}
		out = append(out, Finding{
			Code:      "AUDIT-UNTESTED-COMPONENTS",
			Component: c.ID,
			Path:      c.ID,
			Message:   fmt.Sprintf("component %q has code files but 0 test files or test references", c.ID),
		})
	}
	return out, nil
}
