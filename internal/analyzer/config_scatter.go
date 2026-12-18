package analyzer

import (
	"fmt"
	"regexp"
	"strings"
)

func init() { MustRegister(configScatterAnalyzer{}) }

type configScatterAnalyzer struct{}

func (configScatterAnalyzer) Meta() Meta {
	return Meta{
		ID:    "scattered-config",
		Title: "Scattered Environment & Settings Reads",

		Summary:     "Finds environment and settings reads spread across the code instead of one place.",
		Scope:       "file",
		DefaultMode: ModeBlock,
	}
}

var envReadRe = regexp.MustCompile(`\b(?:os\.Getenv|os\.LookupEnv|os\.environ|os\.getenv|process\.env\.|Environment\.GetEnvironmentVariable|ProjectSettings\.GetSetting)\b`)

var defaultConfigGlobs = []string{
	"**/config/**", "**/config.*", "**/*config*.*", "**/settings/**", "**/settings.*", "cmd/**",
}

func (configScatterAnalyzer) Run(in Input) ([]Finding, error) {
	if in.Reg == nil {
		return nil, nil
	}
	allowed := in.AllowedIn
	if len(allowed) == 0 {
		allowed = defaultConfigGlobs
	}
	files := in.ChangedFiles
	if len(files) == 0 {
		files = in.Files
	}
	var out []Finding
	for _, f := range files {
		if in.Reg.IsIgnored(f) || isTestFile(f) || !isCodeFile(f) || matchAnyGlob(allowed, f) {
			continue
		}
		c := in.Reg.Owner(f)
		compID := ""
		if c != nil {
			compID = c.ID
			// Concepts that explicitly declare env vars in .arch/registry.yaml own them.
			if len(c.Env) > 0 {
				continue
			}
		}
		data, ok := readFile(in, f)
		if !ok {
			continue
		}
		lines := strings.Split(string(data), "\n")
		for idx, ln := range lines {
			t := strings.TrimSpace(ln)
			if strings.HasPrefix(t, "//") || strings.HasPrefix(t, "#") {
				continue
			}
			if m := scatteredRead(f, ln); m != "" {
				out = append(out, Finding{
					Code:      "AUDIT-SCATTERED-CONFIG",
					Component: compID,
					Path:      f,
					Line:      idx + 1,
					Message:   fmt.Sprintf("direct config/env read %q outside config paths (or declare env in .arch/registry.yaml)", m),
				})
				break // one finding per file
			}
		}
	}
	return out, nil
}

// scatteredRead returns the first env or settings read in line that is not
// a read of a standard variable (IsStandardEnv, arc-knj), or "". A read
// whose name is computed, or in a language EnvReads does not name, counts.
func scatteredRead(file, line string) string {
	locs := envReadRe.FindAllStringIndex(line, -1)
	if len(locs) == 0 {
		return ""
	}
	standard := map[int]bool{}
	for _, rd := range EnvReads(file, line) {
		if IsStandardEnv(rd.Name) {
			standard[rd.Start] = true
		}
	}
	for _, loc := range locs {
		if !standard[loc[0]] {
			return line[loc[0]:loc[1]]
		}
	}
	return ""
}
