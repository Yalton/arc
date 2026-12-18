package analyzer

import (
	"path"
	"regexp"
	"strings"
)

// quotedLit matches a string literal in either quote style, capturing the
// body in one of two groups.
const quotedLit = `(?:"([^"]+)"|'([^']+)')`

// Env-var reads with a literal name, per language. The gate's structure
// check and the scattered-config analyzer share them (arc-knj).
var (
	goEnvRe = []*regexp.Regexp{
		regexp.MustCompile("\\bos\\.(?:Getenv|LookupEnv)\\(\\s*(?:\"([^\"]+)\"|`([^`]+)`)"),
	}
	pyEnvRe = []*regexp.Regexp{
		regexp.MustCompile(`\bos\.environ\[\s*` + quotedLit + `\s*\]`),
		regexp.MustCompile(`\bos\.environ\.get\(\s*` + quotedLit),
		regexp.MustCompile(`\bos\.getenv\(\s*` + quotedLit),
	}
	jsEnvRe = []*regexp.Regexp{
		regexp.MustCompile(`\bprocess\.env\.([A-Za-z_$][A-Za-z0-9_$]*)`),
		regexp.MustCompile("\\bprocess\\.env\\[\\s*(?:\"([^\"]+)\"|'([^']+)'|`([^`$]+)`)\\s*\\]"),
	}
)

// standardEnv lists variables set by the operating system, shell, CI
// runners or the language runtime. Reading them is not part of a system's
// structure, so they never need registering (arc-azp) and reading them
// outside config paths is not scattered configuration (arc-knj).
var standardEnv = map[string]bool{
	"CI": true, "PATH": true, "HOME": true, "USER": true, "USERNAME": true, "LOGNAME": true, "SHELL": true,
	"TERM": true, "PWD": true, "TMPDIR": true, "TMP": true, "TEMP": true, "LANG": true, "LC_ALL": true,
	"TZ": true, "HOSTNAME": true, "EDITOR": true, "NO_COLOR": true, "FORCE_COLOR": true,
	"USERPROFILE": true, "APPDATA": true, "LOCALAPPDATA": true,
	"XDG_CONFIG_HOME": true, "XDG_DATA_HOME": true, "XDG_CACHE_HOME": true, "XDG_STATE_HOME": true, "XDG_RUNTIME_DIR": true,
	"GITHUB_ACTIONS": true, "GITLAB_CI": true, "NODE_ENV": true, "GOPATH": true, "PYTHONPATH": true, "VIRTUAL_ENV": true,
}

// IsStandardEnv reports whether name is a standard variable (standardEnv)
// that needs no registration.
func IsStandardEnv(name string) bool { return standardEnv[name] }

// EnvRead is one env-var read with a literal name: the name and the byte
// offset in the line where the read starts.
type EnvRead struct {
	Name  string
	Start int
}

// EnvReads returns the env-var reads with a literal name in one line of
// file p, chosen by p's extension (Go, Python, JS/TS); nil for other
// languages. Reads whose name is computed are not returned.
func EnvReads(p, line string) []EnvRead {
	var out []EnvRead
	for _, re := range envPatterns(p) {
		for _, m := range re.FindAllStringSubmatchIndex(line, -1) {
			for g := 2; g+1 < len(m); g += 2 {
				if m[g] >= 0 {
					out = append(out, EnvRead{Name: line[m[g]:m[g+1]], Start: m[0]})
					break
				}
			}
		}
	}
	return out
}

func envPatterns(p string) []*regexp.Regexp {
	switch strings.ToLower(path.Ext(p)) {
	case ".go":
		return goEnvRe
	case ".py":
		return pyEnvRe
	case ".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs", ".mts", ".cts":
		return jsEnvRe
	}
	return nil
}
