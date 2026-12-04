package analyzer

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/Yalton/arc/internal/symbols"
)

func init() {
	MustRegister(clonesAnalyzer{})
	MustRegister(specDriftAnalyzer{})
}

type clonesAnalyzer struct{}

func (clonesAnalyzer) Meta() Meta {
	return Meta{
		ID:    "clones",
		Title: "Cross-Component Code Clones & Duplicate Interfaces",

		Summary:     "Finds the same code copied between components.",
		Scope:       "component",
		DefaultMode: ModeBlock,
		DefaultThresholds: map[string]float64{
			"window_lines": 12,
		},
	}
}

func (clonesAnalyzer) Run(in Input) ([]Finding, error) {
	if in.Reg == nil {
		return nil, nil
	}
	window := int(in.Threshold("window_lines", 12))
	if window < 6 {
		window = 6
	}

	var out []Finding

	// 1. Duplicate exported interface symbols across different components.
	var codeFiles []string
	for _, f := range in.Files {
		if in.Reg.IsIgnored(f) || isTestFile(f) || !isCodeFile(f) {
			continue
		}
		if in.Reg.Owner(f) != nil {
			codeFiles = append(codeFiles, f)
		}
	}
	if symsByFile, err := symbols.Symbols(in.Root, codeFiles); err == nil {
		type ifaceLoc struct {
			comp, file string
			line       int
		}
		seenIface := map[string]ifaceLoc{}
		for _, f := range codeFiles {
			c := in.Reg.Owner(f)
			if c == nil {
				continue
			}
			for _, s := range symsByFile[f] {
				if s.Kind != symbols.KindInterface {
					continue
				}
				if prev, exists := seenIface[s.Name]; exists && prev.comp != c.ID {
					out = append(out, Finding{
						Code:      "AUDIT-CLONES",
						Component: c.ID,
						Path:      f,
						Line:      s.Line,
						Message:   fmt.Sprintf("duplicate interface %q across components %q (%s:%d) and %q", s.Name, prev.comp, prev.file, prev.line, c.ID),
					})
				} else if !exists {
					seenIface[s.Name] = ifaceLoc{comp: c.ID, file: f, line: s.Line}
				}
			}
		}
	}

	// 2. Sliding-window normalized code-block clones across different components.
	type blockLoc struct {
		comp, file string
		line       int
	}
	seenBlock := map[string]blockLoc{}
	reportedPair := map[string]bool{}
	for _, f := range codeFiles {
		c := in.Reg.Owner(f)
		if c == nil {
			continue
		}
		data, ok := readFile(in, f)
		if !ok {
			continue
		}
		var norm []string
		var origLine []int
		for idx, raw := range strings.Split(string(data), "\n") {
			t := strings.TrimSpace(raw)
			if t == "" || strings.HasPrefix(t, "//") || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "import ") || t == "{" || t == "}" {
				continue
			}
			norm = append(norm, t)
			origLine = append(origLine, idx+1)
		}
		for i := 0; i+window <= len(norm); i++ {
			sum := sha1.Sum([]byte(strings.Join(norm[i:i+window], "\n")))
			key := hex.EncodeToString(sum[:8])
			if prev, exists := seenBlock[key]; exists && prev.comp != c.ID {
				pair := prev.file + "->" + f
				if !reportedPair[pair] {
					reportedPair[pair] = true
					out = append(out, Finding{
						Code:      "AUDIT-CLONES",
						Component: c.ID,
						Path:      f,
						Line:      origLine[i],
						Message:   fmt.Sprintf("cross-component code clone (%d+ lines) duplicated from %s:%d (%s)", window, prev.file, prev.line, prev.comp),
					})
				}
			} else if !exists {
				seenBlock[key] = blockLoc{comp: c.ID, file: f, line: origLine[i]}
			}
		}
	}
	return out, nil
}

type specDriftAnalyzer struct{}

func (specDriftAnalyzer) Meta() Meta {
	return Meta{
		ID:    "spec-drift",
		Title: "Overlapping Component Responsibilities (Spec Drift)",

		Summary:     "Finds components whose descriptions overlap, a sign two of them do the same job.",
		Scope:       "component",
		DefaultMode: ModeWarn,
		DefaultThresholds: map[string]float64{
			"jaccard_threshold": 0.60,
		},
	}
}

func (specDriftAnalyzer) Run(in Input) ([]Finding, error) {
	if in.Reg == nil || len(in.Reg.Concepts) < 2 {
		return nil, nil
	}
	thresh := in.Threshold("jaccard_threshold", 0.60)
	tokens := make([]map[string]bool, len(in.Reg.Concepts))
	for i, c := range in.Reg.Concepts {
		set := map[string]bool{}
		text := strings.ToLower(c.Summary + " " + strings.Join(c.Aliases, " "))
		for _, w := range strings.FieldsFunc(text, func(r rune) bool { return !(r >= 'a' && r <= 'z') }) {
			if len(w) >= 4 && !isStopword(w) {
				set[w] = true
			}
		}
		tokens[i] = set
	}
	var out []Finding
	for i := 0; i < len(in.Reg.Concepts); i++ {
		if len(tokens[i]) < 3 {
			continue
		}
		for j := i + 1; j < len(in.Reg.Concepts); j++ {
			if len(tokens[j]) < 3 {
				continue
			}
			inter, union := 0, len(tokens[i])
			for w := range tokens[j] {
				if tokens[i][w] {
					inter++
				} else {
					union++
				}
			}
			if union > 0 && float64(inter)/float64(union) >= thresh {
				out = append(out, Finding{
					Code:      "AUDIT-SPEC-DRIFT",
					Component: in.Reg.Concepts[i].ID,
					Path:      in.Reg.Concepts[i].ID,
					Metric:    float64(inter) / float64(union),
					Message:   fmt.Sprintf("concepts %q and %q have %.0f%% overlapping responsibility terms; clarify or consolidate", in.Reg.Concepts[i].ID, in.Reg.Concepts[j].ID, 100*float64(inter)/float64(union)),
				})
			}
		}
	}
	return out, nil
}

func isStopword(w string) bool {
	switch w {
	case "that", "this", "with", "from", "into", "only", "when", "where", "each", "over", "used", "files", "code", "every":
		return true
	}
	return false
}
