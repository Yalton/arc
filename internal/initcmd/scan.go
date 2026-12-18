package initcmd

import (
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/Yalton/arc/internal/registry"
)

// conventionalRoots hold packages one level down; --scan proposes a concept
// per second-level directory beneath them (matched case-insensitively).
var conventionalRoots = map[string]bool{
	"internal": true, "pkg": true, "src": true, "cmd": true,
	"lib": true, "apps": true, "packages": true,
	"scripts": true, "autoload": true, "services": true, "modules": true,
	"server": true, "client": true, "engine": true, "components": true,
	"crates": true, "app": true,
}

// draft is one concept proposed by --scan.
type draft struct {
	id, name string
	paths    []string // globs owning the draft's files; never overlapping another draft's
	parent   string   // conventional root or split directory, "" for top-level directories
	base     string   // directory name the id derives from
	script   string   // a file run directly without a shebang; "" if none
	wide     []string // subdirectories big enough to be concepts of their own (splitHints)
}

// scanEnv is what scan may ask about a file beyond its path. Both
// functions may be nil.
type scanEnv struct {
	ignore   []string
	isScript func(string) bool // a file run directly without a shebang
	lines    func(string) int  // line count of a file, for the split hint
	// htmlEntry returns the module an index.html loads ("" if none), so
	// the page joins the draft that owns its code (arc-8qb).
	htmlEntry func(string) string
}

// scanResult is what --scan proposes.
type scanResult struct {
	drafts    []draft  // sorted by first path
	rootFiles int      // non-ignored root-level files left unowned
	dataDirs  []string // globs of directories holding no code, proposed as ignore entries
	hints     []string // notices naming drafts that look like several concepts
}

// scan proposes draft concepts for files (repo-relative) that are not
// ignored. A directory is one draft, except that a feature container
// inside it (see splitFeatures) gives one draft per feature; a directory
// holding no code file is proposed as an ignore entry instead. A script
// run directly makes its draft kind: entrypoint.
func scan(files []string, env scanEnv) scanResult {
	var res scanResult
	groups := map[string][]string{} // group glob prefix -> files
	parents := map[string]string{}
	var pages []string
	for _, f := range files {
		if matchAny(env.ignore, f) {
			continue
		}
		parts := strings.Split(f, "/")
		if path.Base(f) == "index.html" && env.htmlEntry != nil {
			pages = append(pages, f)
		}
		if len(parts) == 1 {
			// Tool configuration (vite.config.ts) needs no owner.
			if !matchAny(registry.ToolConfig, f) {
				res.rootFiles++
			}
			continue
		}
		top := parts[0]
		if strings.HasPrefix(top, ".") {
			continue
		}
		switch {
		case !conventionalRoots[strings.ToLower(top)]:
			groups[top] = append(groups[top], f)
		case len(parts) == 2:
			// Files directly in the conventional root: '*' does not cross
			// '/', so this cannot overlap the second-level concepts.
			groups[top+"/*"] = append(groups[top+"/*"], f)
		case strings.HasPrefix(parts[1], "."):
			continue
		default:
			g := top + "/" + parts[1]
			groups[g] = append(groups[g], f)
			parents[g] = top
		}
	}
	for g, fs := range groups {
		if strings.HasSuffix(g, "/*") {
			dir := strings.TrimSuffix(g, "/*")
			res.add(draft{paths: []string{globEscape(dir) + "/*"}, base: dir}, fs, env)
			continue
		}
		res.splitGroup(g, parents[g], fs, env)
	}
	res.claimPages(pages, env)
	sort.Slice(res.drafts, func(i, j int) bool { return res.drafts[i].paths[0] < res.drafts[j].paths[0] })
	sort.Strings(res.dataDirs)
	assignIDs(res.drafts)
	for _, d := range res.drafts {
		if len(d.wide) > 0 {
			res.hints = append(res.hints, fmt.Sprintf("--scan draft %s (%s) holds %d subdirectories with %d+ lines of code each (%s); consider one concept per subdirectory",
				d.id, d.paths[0], len(d.wide), hintMinLines, strings.Join(d.wide, ", ")))
		}
	}
	return res
}

// claimPages adds each index.html no draft owns to the paths of the draft
// owning the module it loads (<script type="module" src="/src/main.tsx">),
// so a Vite app's page is owned with its code (arc-8qb).
func (res *scanResult) claimPages(pages []string, env scanEnv) {
	for _, page := range pages {
		if res.owner(page) != nil {
			continue
		}
		entry := env.htmlEntry(page)
		if entry == "" {
			continue
		}
		if d := res.owner(entry); d != nil {
			d.paths = append(d.paths, globEscape(page))
			if !strings.Contains(page, "/") {
				res.rootFiles--
			}
		}
	}
}

// owner returns the draft whose paths match f, nil if none.
func (res *scanResult) owner(f string) *draft {
	for i := range res.drafts {
		if matchAny(res.drafts[i].paths, f) {
			return &res.drafts[i]
		}
	}
	return nil
}

// add keeps d when its files hold code, and proposes its globs as ignore
// entries when they hold none (data, fixtures, fonts, images).
func (res *scanResult) add(d draft, fs []string, env scanEnv) {
	if !anyCode(fs) {
		res.dataDirs = append(res.dataDirs, d.paths...)
		return
	}
	if env.isScript != nil {
		for _, f := range fs {
			if env.isScript(f) {
				d.script = f
				break
			}
		}
	}
	res.drafts = append(res.drafts, d)
}

// codeExts are the extensions of files a person writes as program code;
// a directory with none of them is data or assets, not architecture.
var codeExts = map[string]bool{
	".go": true, ".py": true, ".js": true, ".jsx": true, ".ts": true, ".tsx": true,
	".mjs": true, ".cjs": true, ".mts": true, ".cts": true, ".vue": true, ".svelte": true,
	".cs": true, ".fs": true, ".vb": true, ".gd": true, ".rs": true, ".c": true, ".h": true,
	".cc": true, ".cpp": true, ".hpp": true, ".java": true, ".kt": true, ".kts": true,
	".scala": true, ".swift": true, ".m": true, ".rb": true, ".php": true, ".lua": true,
	".ex": true, ".exs": true, ".erl": true, ".dart": true, ".zig": true, ".sh": true,
	".bash": true, ".ps1": true, ".sql": true, ".tf": true, ".hs": true, ".ml": true,
	".clj": true, ".r": true, ".jl": true, ".nim": true,
}

func isCode(f string) bool {
	return codeExts[strings.ToLower(path.Ext(f))] && !registry.IsNotSource(f)
}

func anyCode(fs []string) bool {
	for _, f := range fs {
		if isCode(f) {
			return true
		}
	}
	return false
}

// assignIDs derives ids from directory names; names shared by several
// drafts are prefixed with their parent (cmd-arc), and numbered if still
// ambiguous.
func assignIDs(ds []draft) {
	count := map[string]int{}
	for _, d := range ds {
		count[slug(d.base)]++
	}
	used := map[string]bool{}
	for i := range ds {
		id := slug(ds[i].base)
		if count[id] > 1 && ds[i].parent != "" {
			id = slug(ds[i].parent) + "-" + id
		}
		if used[id] {
			n := 2
			for used[id+"-"+strconv.Itoa(n)] {
				n++
			}
			id += "-" + strconv.Itoa(n)
		}
		used[id] = true
		ds[i].id = id
		ds[i].name = title(id)
	}
}

// slug lowercases s and replaces runs of non-alphanumerics with '-'.
func slug(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	id := strings.TrimRight(b.String(), "-")
	if id == "" {
		id = "concept"
	}
	return id
}

// title turns an id like cmd-arc into "Cmd Arc".
func title(id string) string {
	words := strings.Split(id, "-")
	for i, w := range words {
		r := []rune(w)
		r[0] = unicode.ToUpper(r[0])
		words[i] = string(r)
	}
	return strings.Join(words, " ")
}

// globEscape backslash-escapes doublestar metacharacters in a literal path
// component, so directories like "[locale]" match themselves.
func globEscape(s string) string {
	var b strings.Builder
	for _, r := range s {
		if strings.ContainsRune(`*?[]{}\\`, r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}
