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
	var testFiles []string

	for _, f := range in.Files {
		if isTestFile(f) {
			testFiles = append(testFiles, f)
			if c := in.Reg.Owner(f); c != nil {
				hasTest[c.ID] = true
			}
			// Also check by directory match against concept paths (e.g. *_test.go is in registry ignore).
			dir := path.Dir(f)
			if c := in.Reg.Owner(dir + "/_code.go"); c != nil {
				hasTest[c.ID] = true
			}
			continue
		}
		if in.Reg.IsIgnored(f) || !isCodeFile(f) {
			continue
		}
		if c := in.Reg.Owner(f); c != nil {
			hasCode[c.ID] = true
		}
	}

	// Also mark any component whose ID or directory is referenced by a test file.
	for _, tf := range testFiles {
		data, ok := readFile(in, tf)
		if !ok {
			continue
		}
		txt := string(data)
		for _, c := range in.Reg.Concepts {
			if hasTest[c.ID] || !hasCode[c.ID] {
				continue
			}
			if strings.Contains(txt, "/"+c.ID) || strings.Contains(txt, "."+c.ID) {
				hasTest[c.ID] = true
			}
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
