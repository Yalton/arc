package hook

import (
	"os"
	"path"
	"path/filepath"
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

// readOnly commands may name a protected path as an operand: they only read
// it, and any write they make goes through a redirect, which is checked.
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
	// mentions: the raw line names a protected path anywhere, even in prose.
	// It guards what turns text into commands or paths: a shell or
	// interpreter reading stdin, and xargs.
	mentions bool
	// pathMentions: a protected path appears where it can become an operand:
	// an unquoted or single-token word, an assignment value, a command
	// substitution or a redirect. A variable operand is suspect only then,
	// so prose in a quoted --body or --description does not block the line
	// (arc-6q7).
	pathMentions bool
}

// shellWritesProtected reports whether a shell command line, run in the
// repository root, could modify a protected governance path.
func shellWritesProtected(cmd string) bool { return shellWritesProtectedIn(cmd, "") }

// shellWritesProtectedIn reports whether a shell command line run in cwd
// could modify a protected governance path. Known writers (redirects, rm,
// mv, cp targets, sed -i, inline scripts, dd, git checkout, find -delete) are
// judged by their targets; any other command that is not a known reader and
// is given a protected path as an operand is treated as a write (fail
// closed). Reads and quoted text passed to other tools, such as a bd create
// description naming the files, are allowed (arc-07v).
func shellWritesProtectedIn(cmd, cwd string) bool {
	c := &shellChecker{dir: ".", mentions: mentionsProtected(cmd)}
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

func (c *shellChecker) line(cmd string) bool {
	cmds := parseShell(cmd)
	c.pathMentions = c.pathMentions || pathMentionsIn(cmds)
	for _, sc := range cmds {
		if c.command(sc) {
			return true
		}
	}
	return false
}

// script checks a nested script (bash -c, eval, a here-document fed to a
// shell) from the current directory.
func (c *shellChecker) script(src string) bool {
	sub := *c
	return sub.line(src)
}

func (c *shellChecker) command(sc shellCmd) bool {
	for _, r := range sc.redirects {
		if c.protected(r) || c.pathMentions && strings.ContainsAny(r, "$`") {
			return true
		}
	}
	return c.words(sc.words)
}

func (c *shellChecker) words(words []string) bool {
	for len(words) > 0 && isAssignment(words[0]) {
		words = words[1:]
	}
	if len(words) == 0 {
		return false
	}
	name, flags, args := lastPathElem(words[0]), words[1:], operands(words[1:])
	switch name {
	case "if", "elif", "then", "else", "do", "while", "until", "!":
		// Compound-command keywords: the command follows them.
		return c.words(words[1:])
	case "for", "select", "case", "in", "done", "fi", "esac", "{", "}":
		// `for NAME in WORDS` lists values, not a command; the closing
		// keywords take nothing. Their redirects were already checked.
		return false
	case "cd", "pushd":
		c.cd(args)
		return false
	case "popd":
		c.dirUnknown = true
		return false
	case "eval":
		return c.script(strings.Join(flags, " "))
	}
	if wrappers[name] {
		inner := wrappedCommand(words)
		if inner == nil {
			return c.unknownWrites(args)
		}
		if name == "xargs" && c.mentions {
			// xargs adds operands read from stdin and splits them on
			// whitespace, so a protected path named anywhere on the line,
			// even in prose, may become one.
			inner = append(append([]string{}, inner...), "$stdin")
			sub := *c
			sub.pathMentions = true
			return sub.words(inner)
		}
		return c.words(inner)
	}
	if handled, writes := c.knownWriter(name, flags, args); handled {
		return writes
	}
	if readOnly[name] {
		return false
	}
	return c.unknownWrites(args)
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

// cd follows a directory change when its target is literal.
func (c *shellChecker) cd(args []string) {
	if len(args) == 0 || strings.ContainsAny(args[0], "$`~") || args[0] == "-" {
		c.dirUnknown = true
		return
	}
	c.dir = path.Clean(path.Join(c.dir, args[0]))
	if path.IsAbs(args[0]) {
		c.dir = path.Clean(args[0])
	}
}

// unknownWrites fails closed: a command arc has no rule for that is given a
// protected path is treated as writing it.
func (c *shellChecker) unknownWrites(args []string) bool {
	for _, a := range args {
		if strings.ContainsAny(a, " \t\n") {
			continue // quoted text, not a path
		}
		if c.protected(a) || c.pathMentions && strings.ContainsAny(a, "$`") {
			return true
		}
	}
	return false
}

// knownWriter judges commands whose write targets are known. handled is
// false for any other command.
func (c *shellChecker) knownWriter(name string, flags, args []string) (handled, writes bool) {
	switch {
	case mutateAnyArg[name]:
		return true, c.anyProtected(args) || c.pathMentions && anyVariable(args)
	case mutateLastArg[name]:
		return true, c.lastArgProtected(args) || c.pathMentions && len(args) > 0 && anyVariable(args[len(args)-1:])
	case name == "sed":
		in := hasInPlace(flags)
		return in, in && (c.anyProtected(args) || c.pathMentions && anyVariable(args))
	case (inlineScript[name] || name == "perl") && hasInline(flags):
		return true, inlineMentionsProtected(flags) ||
			hasInPlace(flags) && (c.anyProtected(args) || c.pathMentions && anyVariable(args))
	case subShell[name] && hasInline(flags):
		return true, c.subShellWrites(flags)
	case inlineScript[name] || subShell[name] || name == "perl":
		// A script file or stdin (a pipe, here-string or here-document):
		// what it writes is unknown, so it may not run on a line that names
		// a protected path, nor be given one.
		return true, c.mentions || c.unknownWrites(args)
	case name == "dd":
		return true, c.ddWrites(flags)
	case name == "git":
		return true, c.gitWrites(flags)
	case name == "find":
		return true, c.findDeletes(flags)
	}
	return false, false
}

func hasInline(flags []string) bool {
	for _, w := range flags {
		if strings.HasPrefix(w, "-") && !strings.HasPrefix(w, "--") && strings.ContainsAny(w, "ce") {
			return true
		}
	}
	return false
}

// anyVariable reports whether an operand is expanded from a variable or a
// substitution; callers only ask when the line names a protected path.
func anyVariable(args []string) bool {
	for _, a := range args {
		if strings.ContainsAny(a, "$`") {
			return true
		}
	}
	return false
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

// inlineMentionsProtected is conservative: an inline script that names a
// protected path at all is treated as writing it.
func inlineMentionsProtected(flags []string) bool {
	for i, w := range flags {
		if strings.HasPrefix(w, "-") && !strings.HasPrefix(w, "--") && strings.ContainsAny(w, "ceE") && i+1 < len(flags) {
			if mentionsProtected(flags[i+1]) {
				return true
			}
		}
	}
	return false
}

func (c *shellChecker) subShellWrites(flags []string) bool {
	for i, w := range flags {
		if strings.HasPrefix(w, "-") && !strings.HasPrefix(w, "--") && strings.Contains(w, "c") && i+1 < len(flags) {
			return c.script(flags[i+1])
		}
	}
	return false
}

func (c *shellChecker) ddWrites(flags []string) bool {
	for _, w := range flags {
		if v, ok := strings.CutPrefix(w, "of="); ok && (c.protected(v) || c.pathMentions && strings.ContainsAny(v, "$`")) {
			return true
		}
	}
	return false
}

// gitWrites checks the git subcommands that overwrite or remove working
// tree files, after git's global options (-C dir moves the directory).
func (c *shellChecker) gitWrites(words []string) bool {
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
			case "checkout", "restore", "rm", "mv", "update-index":
				rest := operands(words[i+1:])
				return g.anyProtected(rest) || g.pathMentions && anyVariable(rest)
			}
			return false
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
// checkout's .git may be removed (arc-07v review).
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
		return false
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

// pathMentionsIn reports whether a protected path appears in the parsed
// commands where it could become an operand: a redirect, an assignment
// value, a word holding a command substitution or variable, or a word with
// no whitespace. A quoted word with whitespace is prose, and here-document
// bodies read as data never become words.
func pathMentionsIn(cmds []shellCmd) bool {
	for _, sc := range cmds {
		for _, r := range sc.redirects {
			if mentionsProtected(r) {
				return true
			}
		}
		for _, w := range sc.words {
			if (isAssignment(w) || strings.ContainsAny(w, "$`") || !strings.ContainsAny(w, " \t\n")) && mentionsProtected(w) {
				return true
			}
		}
	}
	return false
}

func mentionsProtected(text string) bool {
	if strings.Contains(text, ".git/hooks") || strings.Contains(text, ".arch/cache") || strings.Contains(text, "arc-cache") {
		return true
	}
	for _, f := range protectedFiles {
		if strings.Contains(text, f) {
			return true
		}
	}
	return false
}
