package analyzer

import (
	"path"
	"regexp"
	"strings"
)

// Declared names are not always the names code imports. This file maps a
// declared dependency to the evidence that it is used: its import names
// (bs4 for beautifulsoup4), a host package that loads it without an import
// (a database driver under SQLAlchemy, react-dom under Next.js), or an
// @import in a stylesheet (arc-j2z).

// pyImportNames lists import names that differ from the normalised
// distribution name. Keys are PEP 503 normalised (lower case, runs of
// '-', '_' and '.' as one '-').
var pyImportNames = map[string][]string{
	"beautifulsoup4":      {"bs4"},
	"pyyaml":              {"yaml"},
	"pillow":              {"PIL"},
	"scikit-learn":        {"sklearn"},
	"scikit-image":        {"skimage"},
	"python-dateutil":     {"dateutil"},
	"python-dotenv":       {"dotenv"},
	"pyjwt":               {"jwt"},
	"python-jose":         {"jose"},
	"python-multipart":    {"multipart"},
	"python-magic":        {"magic"},
	"python-slugify":      {"slugify"},
	"python-telegram-bot": {"telegram"},
	"discord-py":          {"discord"},
	"pymysql":             {"pymysql"},
	"mysqlclient":         {"MySQLdb"},
	"psycopg2-binary":     {"psycopg2"},
	"psycopg-binary":      {"psycopg"},
	"psycopg-pool":        {"psycopg_pool"},
	"protobuf":            {"google.protobuf"},
	"attrs":               {"attr", "attrs"},
	"pycryptodome":        {"Crypto"},
	"pycryptodomex":       {"Cryptodome"},
	"pyserial":            {"serial"},
	"pyzmq":               {"zmq"},
	"pyopenssl":           {"OpenSSL"},
	"pynacl":              {"nacl"},
	"pygithub":            {"github"},
	"gitpython":           {"git"},
	"websocket-client":    {"websocket"},
	"faiss-cpu":           {"faiss"},
	"faiss-gpu":           {"faiss"},
	"argon2-cffi":         {"argon2"},
	"setuptools":          {"pkg_resources", "setuptools"},
	"msgpack-python":      {"msgpack"},
	"ruamel-yaml":         {"ruamel"},
	"typing-extensions":   {"typing_extensions"},
	"email-validator":     {"email_validator"},
}

// pyImportPrefixes map distribution families to their shared top-level
// package: opencv-python-headless imports cv2, opentelemetry-sdk imports
// opentelemetry.
var pyImportPrefixes = []struct{ prefix, imp string }{
	{"opencv-", "cv2"},
	{"opentelemetry-", "opentelemetry"},
	{"google-cloud-", "google"},
	{"azure-", "azure"},
	{"zope-", "zope"},
}

// pyNeedles returns the lower-case strings that show a Python distribution
// is imported: the declared name, its underscore and dotless spellings, the
// names the distribution is known to import, and the name without a
// python-/py prefix (python-dotenv imports dotenv).
func pyNeedles(dep string) []string {
	norm := strings.ToLower(strings.NewReplacer("_", "-", ".", "-").Replace(dep))
	needles := []string{strings.ToLower(dep), strings.ReplaceAll(norm, "-", "_"), strings.ReplaceAll(norm, "-", ".")}
	for _, n := range pyImportNames[norm] {
		needles = append(needles, strings.ToLower(n))
	}
	for _, p := range pyImportPrefixes {
		if strings.HasPrefix(norm, p.prefix) {
			needles = append(needles, p.imp)
		}
	}
	if strings.HasPrefix(norm, "python-") {
		needles = append(needles, strings.ReplaceAll(strings.TrimPrefix(norm, "python-"), "-", "_"))
	}
	return needles
}

// hostedBy maps a dependency to the packages that load it without importing
// it: database drivers run under SQLAlchemy, and a framework requires its
// renderer as a peer dependency. A dependency counts as used when any host
// is itself used.
var hostedBy = func() map[string][]string {
	m := map[string][]string{
		"react-dom":    {"react", "next"},
		"react":        {"next"},
		"scheduler":    {"react-dom", "react", "next"},
		"sharp":        {"next"},
		"postcss":      {"tailwindcss", "@tailwindcss/postcss", "next"},
		"autoprefixer": {"postcss", "tailwindcss"},
	}
	sql := []string{"sqlalchemy", "sqlmodel", "alembic"}
	for _, d := range []string{"psycopg", "psycopg2", "psycopg2-binary", "psycopg-binary", "psycopg-pool", "asyncpg",
		"pymysql", "mysqlclient", "aiomysql", "aiosqlite", "pg8000", "mysql-connector-python", "oracledb", "cx-oracle"} {
		m[d] = sql
	}
	return m
}()

// hostUsed reports whether dep is loaded by a package that is declared and
// that the code does use.
func hostUsed(dep string, declared map[string]string, used func(string) bool) bool {
	for _, h := range hostedBy[strings.ToLower(dep)] {
		if _, ok := declared[h]; ok && used(h) {
			return true
		}
	}
	return false
}

var cssImportRe = regexp.MustCompile(`@(?:import|use|forward|plugin|config)\s+(?:url\(\s*)?["']([^"']+)["']`)

// cssPackages returns the npm packages stylesheets import
// (@import "tw-animate-css", @use "pkg/mixins", @import "~pkg/x.css"),
// lower-cased. Relative and absolute paths and URLs are not packages.
func cssPackages(files []string, read func(string) ([]byte, bool)) map[string]bool {
	out := map[string]bool{}
	for _, f := range files {
		switch strings.ToLower(path.Ext(f)) {
		case ".css", ".scss", ".sass", ".less", ".pcss", ".styl":
		default:
			continue
		}
		data, ok := read(f)
		if !ok {
			continue
		}
		for _, m := range cssImportRe.FindAllStringSubmatch(string(data), -1) {
			if name := npmPackageName(m[1]); name != "" {
				out[name] = true
			}
		}
	}
	return out
}

// npmPackageName returns the package a specifier such as
// "@fontsource/inter/400.css" or "~pkg/x" refers to, or "" for a path or URL.
func npmPackageName(spec string) string {
	spec = strings.TrimPrefix(spec, "~")
	if spec == "" || strings.HasPrefix(spec, ".") || strings.HasPrefix(spec, "/") || strings.Contains(spec, "://") || strings.HasPrefix(spec, "sass:") {
		return ""
	}
	parts := strings.Split(spec, "/")
	n := 1
	if strings.HasPrefix(spec, "@") {
		n = 2
	}
	if len(parts) < n {
		return ""
	}
	return strings.ToLower(strings.Join(parts[:n], "/"))
}

var pyDepsStartRe = regexp.MustCompile(`(?m)^[ \t]*dependencies[ \t]*=[ \t]*\[`)

// pyprojectDeps returns the names in the [project] dependencies array of a
// pyproject.toml. It reads to the array's own closing bracket, skipping
// comments and brackets inside strings, so an extra such as
// "psycopg[binary]>=3" does not end the list early.
func pyprojectDeps(toml string) []string {
	loc := pyDepsStartRe.FindStringIndex(toml)
	if loc == nil {
		return nil
	}
	var names []string
	for i := loc[1]; i < len(toml); i++ {
		switch c := toml[i]; c {
		case ']':
			return names
		case '#':
			for i < len(toml) && toml[i] != '\n' {
				i++
			}
		case '"', '\'':
			end := strings.IndexByte(toml[i+1:], c)
			if end < 0 {
				return names
			}
			if m := pyDepRe.FindStringSubmatch(`"` + toml[i+1:i+1+end] + `"`); m != nil {
				names = append(names, m[1])
			}
			i += end + 1
		}
	}
	return names
}
