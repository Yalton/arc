package hook

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// protectedFiles are the governance files agents may not change without
// ARC_APPROVED=1; .git/hooks/ is protected as a whole directory.
var protectedFiles = []string{
	".arch/baseline.json", ".arch/cache/policy.json", ".arch/cache/rules-bundle.json",
	".git/arc-cache/policy.json", ".git/arc-cache/rules-bundle.json",
}

// protectedPatterns match the cache files of linked worktrees, which live
// in the main repository's .git/worktrees/<id>/arc-cache (arc-bt4), and the
// cache directories themselves.
var protectedPatterns = []string{
	".git/worktrees/*/arc-cache/policy.json", ".git/worktrees/*/arc-cache/rules-bundle.json",
	".git/worktrees/*/arc-cache", ".git/arc-cache",
}

// Commands that may modify, remove or open for writing any of their operands.
var mutateAnyArg = map[string]bool{
	"rm": true, "mv": true, "truncate": true, "chmod": true, "chown": true, "ln": true,
	"unlink": true, "shred": true, "tee": true, "touch": true,
	"vi": true, "vim": true, "nvim": true, "nano": true, "emacs": true, "ed": true, "ex": true, "code": true,
}

// Commands that write only their last operand (the destination).
var mutateLastArg = map[string]bool{"cp": true, "install": true, "rsync": true}

// Interpreters whose inline script (-c / -e) may write anything.
var inlineScript = map[string]bool{"python": true, "python3": true, "node": true, "ruby": true}

// Shells whose -c script is itself a command line.
var subShell = map[string]bool{"sh": true, "bash": true, "zsh": true, "dash": true}

// Wrappers that run the command that follows them, after their own options.
var wrappers = map[string]bool{
	"sudo": true, "doas": true, "env": true, "command": true, "builtin": true, "nohup": true,
	"xargs": true, "exec": true, "time": true, "timeout": true, "nice": true, "ionice": true,
	"stdbuf": true, "chronic": true, "unbuffer": true, "setsid": true, "flock": true, "watch": true,
}

// readOnly commands only read their operands. The list tells wrappedCommand
// where a wrapped command starts, so `sudo grep rm FILE` is a grep.
var readOnly = map[string]bool{
	"cat": true, "less": true, "more": true, "head": true, "tail": true, "ls": true, "stat": true,
	"file": true, "wc": true, "grep": true, "egrep": true, "fgrep": true, "rg": true, "ag": true,
	"jq": true, "yq": true, "diff": true, "cmp": true, "sha256sum": true, "sha1sum": true,
	"md5sum": true, "b2sum": true, "xxd": true, "od": true, "hexdump": true, "strings": true,
	"bat": true, "echo": true, "printf": true, "test": true, "[": true, "realpath": true,
	"readlink": true, "dirname": true, "basename": true, "tree": true, "du": true, "bd": true,
	"sed": true,
}

// shellChecker judges one shell command line. Paths are resolved against the
// repository root: dir is the current directory relative to the root (after
// any cd earlier on the line), and dirUnknown is set once a cd goes somewhere
// that cannot be worked out from the text.
type shellChecker struct {
	root       string // absolute repository root, "" when unknown
	dir        string // current directory: root-relative, or absolute outside the root
	dirUnknown bool
}

// shellWritesProtected reports whether a shell command line, run in the
// repository root, could modify a protected governance path.
func shellWritesProtected(cmd string) bool { return shellWritesProtectedIn(cmd, "") }

// shellWritesProtectedIn reports whether a shell command line run in cwd
// writes a protected governance path in one of the plain forms: a redirect,
// rm, mv, a cp destination, tee, sed -i, truncate, git checkout and the like,
// or an inline script that opens the file for writing. It catches the
// ordinary mistake, not a disguised one: a path built from a variable, a
// pipe or a script file passes, and so does any command that only names or
// reads the file. The gate's approval check and the review of the change are
// the real protection (arc-lji).
func shellWritesProtectedIn(cmd, cwd string) bool {
	return shellTamperReason(cmd, cwd) == reasonProtectedWrite
}

// shellTamperReason judges a parsed shell command line in cwd and returns the
// denial reason if it skips commit hooks or writes a protected governance file.
func shellTamperReason(cmd, cwd string) string {
	c := &shellChecker{dir: "."}
	if root := repoRoot(cwd); root != "" {
		c.root = root
		if rel, err := filepath.Rel(root, cwd); err == nil {
			c.dir = filepath.ToSlash(rel)
		}
	}
	return c.line(cmd)
}

// repoRoot returns the nearest directory at or above cwd holding .git.
func repoRoot(cwd string) string {
	if cwd == "" || !filepath.IsAbs(cwd) {
		return ""
	}
	for d := filepath.Clean(cwd); ; d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			return d
		}
		if filepath.Dir(d) == d {
			return ""
		}
	}
}

func (c *shellChecker) line(cmd string) string {
	for _, sc := range parseShell(cmd) {
		if reason := c.command(sc); reason != "" {
			return reason
		}
	}
	return ""
}

// script checks a nested script (bash -c, eval, a here-document fed to a
// shell) from the current directory.
func (c *shellChecker) script(src string) string {
	sub := *c
	return sub.line(src)
}

func (c *shellChecker) command(sc shellCmd) string {
	if c.anyProtected(sc.redirects) {
		return reasonProtectedWrite
	}
	return c.words(sc.words)
}

func (c *shellChecker) words(words []string) string {
	for len(words) > 0 && isAssignment(words[0]) {
		words = words[1:]
	}
	if len(words) == 0 {
		return ""
	}
	name, flags, args := lastPathElem(words[0]), words[1:], operands(words[1:])
	switch name {
	case "if", "elif", "then", "else", "do", "while", "until", "!":
		// Compound-command keywords: the command follows them.
		return c.words(words[1:])
	case "for", "select", "case", "in", "done", "fi", "esac", "{", "}":
		// `for NAME in WORDS` lists values, not a command; the closing
		// keywords take nothing. Their redirects were already checked.
		return ""
	case "cd", "pushd":
		c.cd(args)
		return ""
	case "popd":
		c.dirUnknown = true
		return ""
	case "eval":
		return c.script(strings.Join(flags, " "))
	}
	if wrappers[name] {
		return c.words(wrappedCommand(words))
	}
	return c.knownWriter(name, flags, args)
}

// wrappedCommand returns the command a wrapper runs: from the first later
// word that names a command arc has a rule for, since which wrapper options
// take a value varies. It returns nil when there is none.
func wrappedCommand(words []string) []string {
	for i := 1; i < len(words); i++ {
		if knownCommand(lastPathElem(words[i])) {
			return words[i:]
		}
	}
	return nil
}

// knownCommand reports whether arc has a rule for the command name.
func knownCommand(name string) bool {
	return readOnly[name] || wrappers[name] || mutateAnyArg[name] || mutateLastArg[name] ||
		inlineScript[name] || subShell[name] || name == "eval" || name == "perl" ||
		name == "dd" || name == "git" || name == "find" || name == "cd" || name == "pushd"
}

// cdDir resolves a literal cd target against base; ok is false for dynamic or
// special targets (variables, ~, -).
func cdDir(base, target string) (string, bool) {
	if target == "" || strings.ContainsAny(target, "$`~") || target == "-" {
		return "", false
	}
	if path.IsAbs(target) {
		return path.Clean(target), true
	}
	return path.Clean(path.Join(base, target)), true
}

// cd follows a directory change when its target is literal.
func (c *shellChecker) cd(args []string) {
	if len(args) > 0 {
		if next, ok := cdDir(c.dir, args[0]); ok {
			c.dir = next
			return
		}
	}
	c.dirUnknown = true
}

// knownWriter judges the commands whose write targets or hook-skipping flags
// are known; every other command passes.
func (c *shellChecker) knownWriter(name string, flags, args []string) string {
	switch {
	case subShell[name]:
		return c.subShell(flags)
	case name == "git":
		return c.git(flags)
	case mutateAnyArg[name] && c.anyProtected(args):
		return reasonProtectedWrite
	case mutateLastArg[name] && c.lastArgProtected(args):
		return reasonProtectedWrite
	case name == "sed" && hasInPlace(flags) && c.anyProtected(args):
		return reasonProtectedWrite
	case (inlineScript[name] || name == "perl") && (inlineWritesProtected(flags) || name == "perl" && hasInPlace(flags) && c.anyProtected(args)):
		return reasonProtectedWrite
	case name == "dd" && c.ddWrites(flags):
		return reasonProtectedWrite
	case name == "find" && c.findDeletes(flags):
		return reasonProtectedWrite
	}
	return ""
}

func isAssignment(w string) bool {
	i := strings.IndexByte(w, '=')
	return i > 0 && !strings.ContainsAny(w[:i], "-/.")
}

// operands returns the non-option words.
func operands(words []string) []string {
	var out []string
	for _, w := range words {
		if !strings.HasPrefix(w, "-") || w == "-" {
			out = append(out, w)
		}
	}
	return out
}

func (c *shellChecker) anyProtected(args []string) bool {
	for _, a := range args {
		if c.protected(a) {
			return true
		}
	}
	return false
}

// lastArgProtected checks a cp-style destination, which may be a directory
// that receives files under their own names.
func (c *shellChecker) lastArgProtected(args []string) bool {
	if len(args) < 2 {
		return false
	}
	dst := args[len(args)-1]
	if c.protected(dst) && !c.ancestorOnly(dst) {
		return true
	}
	for _, src := range args[:len(args)-1] {
		if c.protected(strings.TrimSuffix(dst, "/") + "/" + path.Base(src)) {
			return true
		}
	}
	return false
}

// ancestorOnly reports whether a is a directory above protected files
// (.arch, .arch/cache, .git) rather than a protected path itself: copying
// into it only matters when the copied file lands on a protected name.
func (c *shellChecker) ancestorOnly(a string) bool {
	p, rooted := c.resolve(a)
	return rooted && (p == ".arch" || p == ".arch/cache" || p == ".git")
}

func hasInPlace(flags []string) bool {
	for _, w := range flags {
		if strings.HasPrefix(w, "--in-place") {
			return true
		}
		if strings.HasPrefix(w, "-") && !strings.HasPrefix(w, "--") && strings.Contains(w, "i") {
			return true
		}
	}
	return false
}

// scriptPath matches a string literal that is a protected path, not prose
// naming one; scriptWrite matches a call that writes or removes a file.
var (
	scriptPath  = regexp.MustCompile(`["'][^"'\s]*(\.arch/baseline\.json|\.arch/cache|\.git/hooks|arc-cache)[^"'\s]*["']`)
	scriptWrite = regexp.MustCompile(`open\([^()]*,\s*(mode=)?["'][rbt]*[wax+]|\.(write_text|write_bytes|unlink|remove|rename|rmtree)\(|\b(writeFile|unlink|rename|rm)(Sync)?\(`)
)

// inlineWritesProtected reports whether an inline script (-c, -e or a
// here-document) both holds a protected path as a string and writes a file.
func inlineWritesProtected(flags []string) bool {
	for i, w := range flags {
		if strings.HasPrefix(w, "-") && !strings.HasPrefix(w, "--") && strings.ContainsAny(w, "ceE") && i+1 < len(flags) {
			if scriptPath.MatchString(flags[i+1]) && scriptWrite.MatchString(flags[i+1]) {
				return true
			}
		}
	}
	return false
}

func (c *shellChecker) subShell(flags []string) string {
	for i, w := range flags {
		if strings.HasPrefix(w, "-") && !strings.HasPrefix(w, "--") && strings.Contains(w, "c") && i+1 < len(flags) {
			return c.script(flags[i+1])
		}
	}
	return ""
}

func (c *shellChecker) ddWrites(flags []string) bool {
	for _, w := range flags {
		if v, ok := strings.CutPrefix(w, "of="); ok && c.protected(v) {
			return true
		}
	}
	return false
}

// git checks git subcommands that skip commit hooks or overwrite working tree
// files, after git's global options (-C dir moves the directory).
func (c *shellChecker) git(words []string) string {
	g := *c
	for i := 0; i < len(words); i++ {
		w := words[i]
		switch {
		case w == "-C" && i+1 < len(words):
			g.cd(words[i+1 : i+2])
			i++
		case (w == "-c" || w == "--git-dir" || w == "--work-tree" || w == "--namespace") && i+1 < len(words):
			i++
		case strings.HasPrefix(w, "-"):
		default:
			switch w {
			case "commit":
				if commitSkipsHooks(words[i+1:]) {
					return reasonGitNoVerify
				}
			case "checkout", "restore", "rm", "mv", "update-index":
				if g.anyProtected(operands(words[i+1:])) {
					return reasonProtectedWrite
				}
			}
			return ""
		}
	}
	return ""
}

// gitCommitValueFlags are long flags to `git commit` that consume the next word.
var gitCommitValueFlags = map[string]bool{
	"--message": true, "--file": true, "--reedit-message": true, "--reuse-message": true,
	"--template": true, "--author": true, "--date": true, "--cleanup": true,
	"--fixup": true, "--squash": true, "--pathspec-from-file": true, "--trailer": true,
}

// commitSkipsHooks reports whether `git commit` arguments pass --no-verify or -n.
func commitSkipsHooks(args []string) bool {
	for i := 0; i < len(args); i++ {
		w := args[i]
		if w == "--" {
			return false
		}
		if w == "--no-verify" {
			return true
		}
		if gitCommitValueFlags[w] {
			i++
			continue
		}
		if strings.HasPrefix(w, "-") && !strings.HasPrefix(w, "--") {
			for j := 1; j < len(w); j++ {
				switch w[j] {
				case 'n':
					return true
				case 'm', 'F', 'c', 'C', 't':
					if j == len(w)-1 {
						i++
					}
					j = len(w)
				case 'S', 'u':
					j = len(w)
				}
			}
		}
	}
	return false
}

func (c *shellChecker) findDeletes(flags []string) bool {
	writes := false
	for _, w := range flags {
		if w == "-delete" || w == "-exec" || w == "-execdir" {
			writes = true
		}
	}
	return writes && c.anyProtected(operands(flags))
}

// resolve turns an operand into a path relative to the repository root.
// rooted is false when that cannot be done: the operand expands a variable,
// a cd went somewhere unknown, or the path lies outside the root; p is then
// the cleaned operand.
func (c *shellChecker) resolve(a string) (p string, rooted bool) {
	a = strings.TrimSpace(a)
	if a == "" || strings.ContainsAny(a, "$`") || strings.HasPrefix(a, "~") {
		return path.Clean(a), false
	}
	p = path.Clean(a)
	if !path.IsAbs(p) {
		if c.dirUnknown {
			return p, false
		}
		p = path.Clean(path.Join(c.dir, p))
	}
	if path.IsAbs(p) {
		if c.root == "" {
			return p, false
		}
		rel, err := filepath.Rel(c.root, filepath.FromSlash(p))
		if err != nil {
			return p, false
		}
		p = filepath.ToSlash(rel)
	}
	if p == ".." || strings.HasPrefix(p, "../") {
		return path.Clean(a), false
	}
	return p, true
}

// protected reports whether a path operand names a protected file, the
// hooks directory or a file in it, a directory holding a protected file, or
// a glob matching one. Whole directories (.arch, .arch/cache, .git) count
// only when the operand resolves inside this repository: another
// checkout's .git may be removed (arc-07v review). The exception is the
// cache directory behind a variable.
func (c *shellChecker) protected(a string) bool {
	p, rooted := c.resolve(a)
	if !rooted {
		p = normalizeShellPath(p)
		if p == "" {
			return false
		}
	}
	if p == ".git/hooks" || strings.HasPrefix(p, ".git/hooks/") {
		return true
	}
	for _, f := range protectedFiles {
		if p == f {
			return true
		}
		if ok, _ := path.Match(p, f); ok {
			return true
		}
	}
	for _, pat := range protectedPatterns {
		if ok, _ := path.Match(pat, p); ok {
			return true
		}
	}
	if !rooted {
		// `rm -rf $WT/.arch/cache`: which checkout it means is unknown.
		return p == ".arch/cache" && strings.Contains(a, "$")
	}
	if p == ".git" || strings.HasPrefix(".git/hooks", p+"/") {
		return true
	}
	for _, f := range protectedFiles {
		if strings.HasPrefix(f, p+"/") {
			return true
		}
	}
	return false
}

// normalizeShellPath reduces a path to the part starting at .arch or .git
// when it points into one of them, and "" otherwise.
func normalizeShellPath(a string) string {
	p := path.Clean(strings.TrimSpace(a))
	for _, dir := range []string{".arch", ".git"} {
		if p == dir || strings.HasPrefix(p, dir+"/") {
			return p
		}
		if strings.HasSuffix(p, "/"+dir) {
			return dir
		}
		if i := strings.LastIndex(p, "/"+dir+"/"); i >= 0 {
			return p[i+1:]
		}
	}
	return ""
}
