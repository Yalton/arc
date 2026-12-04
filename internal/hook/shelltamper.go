package hook

import (
	"path"
	"strings"
)

// protectedFiles are the governance files agents may not change without
// ARC_APPROVED=1; .git/hooks/ is protected as a whole directory.
var protectedFiles = []string{".arch/baseline.json", ".arch/cache/policy.json", ".arch/cache/rules-bundle.json"}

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
	"cd": true, "pushd": true, "sed": true,
}

// shellWritesProtected reports whether a shell command line could modify a
// protected governance path. Known writers (redirects, rm, mv, cp targets,
// sed -i, inline scripts, dd, git checkout, find -delete) are judged by
// their targets; any other command that is not a known reader and is given
// a protected path as an operand is treated as a write (fail closed). Reads
// and quoted text passed to other tools, such as a bd create description
// naming the files, are allowed (arc-07v).
func shellWritesProtected(cmd string) bool {
	mentions := mentionsProtected(cmd)
	for _, c := range parseShell(cmd) {
		if commandWritesProtected(c, mentions) {
			return true
		}
	}
	return false
}

// commandWritesProtected checks one simple command. mentions says whether
// the whole line names a protected path, so a write through a variable
// (f=<protected path>; rm "$f") is caught.
func commandWritesProtected(c shellCmd, mentions bool) bool {
	for _, r := range c.redirects {
		if isProtectedArg(r) || mentions && strings.Contains(r, "$") {
			return true
		}
	}
	return wordsWriteProtected(c.words, mentions)
}

func wordsWriteProtected(words []string, mentions bool) bool {
	for len(words) > 0 && isAssignment(words[0]) {
		words = words[1:]
	}
	if len(words) == 0 {
		return false
	}
	name, flags, args := path.Base(words[0]), words[1:], operands(words[1:])
	if name == "eval" {
		return shellWritesProtected(strings.Join(flags, " "))
	}
	if wrappers[name] {
		// Which wrapper options take a value varies, so the wrapped command
		// is the first later word that names a command arc knows; with none,
		// the operands are judged as for an unknown command.
		for i := 1; i < len(words); i++ {
			if knownCommand(lastPathElem(words[i])) {
				return wordsWriteProtected(words[i:], mentions)
			}
		}
		return unknownWritesProtected(args, mentions)
	}
	if handled, writes := knownWriter(name, flags, args, mentions); handled {
		return writes
	}
	if readOnly[name] {
		return false
	}
	return unknownWritesProtected(args, mentions)
}

// knownCommand reports whether arc has a rule for the command name.
func knownCommand(name string) bool {
	return readOnly[name] || wrappers[name] || mutateAnyArg[name] || mutateLastArg[name] ||
		inlineScript[name] || subShell[name] || name == "eval" || name == "perl" ||
		name == "dd" || name == "git" || name == "find"
}

// unknownWritesProtected fails closed: a command arc has no rule for that
// is given a protected path is treated as writing it.
func unknownWritesProtected(args []string, mentions bool) bool {
	for _, a := range args {
		if strings.ContainsAny(a, " \t\n") {
			continue // quoted text, not a path
		}
		if isProtectedArg(a) || mentions && strings.Contains(a, "$") {
			return true
		}
	}
	return false
}

// knownWriter judges commands whose write targets are known. handled is
// false for any other command.
func knownWriter(name string, flags, args []string, mentions bool) (handled, writes bool) {
	switch {
	case mutateAnyArg[name]:
		return true, anyProtected(args) || mentions && anyVariable(args)
	case mutateLastArg[name]:
		return true, lastArgProtected(args) || mentions && len(args) > 0 && anyVariable(args[len(args)-1:])
	case name == "sed":
		return hasInPlace(flags), hasInPlace(flags) && (anyProtected(args) || mentions && anyVariable(args))
	case name == "perl":
		return true, hasInPlace(flags) && anyProtected(args) || inlineMentionsProtected(flags)
	case inlineScript[name] && hasInline(flags):
		return true, inlineMentionsProtected(flags)
	case subShell[name] && hasInline(flags):
		return true, subShellWritesProtected(flags)
	case name == "dd":
		return true, ddWritesProtected(flags)
	case name == "git":
		return true, gitWritesProtected(args)
	case name == "find":
		return true, findDeletesProtected(flags)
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
		if strings.Contains(a, "$") {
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

func anyProtected(args []string) bool {
	for _, a := range args {
		if isProtectedArg(a) {
			return true
		}
	}
	return false
}

// lastArgProtected checks a cp-style destination, which may be a directory
// that receives files under their own names.
func lastArgProtected(args []string) bool {
	if len(args) < 2 {
		return false
	}
	dst := args[len(args)-1]
	if isProtectedArg(dst) && !isAncestorOnly(dst) {
		return true
	}
	for _, src := range args[:len(args)-1] {
		if isProtectedArg(strings.TrimSuffix(dst, "/") + "/" + path.Base(src)) {
			return true
		}
	}
	return false
}

// isAncestorOnly reports whether a is a directory above protected files
// (.arch, .arch/cache) rather than a protected path itself: copying into it
// only matters when the copied file lands on a protected name.
func isAncestorOnly(a string) bool {
	p := normalizeShellPath(a)
	return p == ".arch" || p == ".arch/cache" || p == ".git"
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
		if (w == "-c" || w == "-e" || w == "-E") && i+1 < len(flags) {
			return mentionsProtected(flags[i+1])
		}
	}
	return false
}

func subShellWritesProtected(flags []string) bool {
	for i, w := range flags {
		if strings.HasPrefix(w, "-") && !strings.HasPrefix(w, "--") && strings.Contains(w, "c") && i+1 < len(flags) {
			return shellWritesProtected(flags[i+1])
		}
	}
	return false
}

func ddWritesProtected(flags []string) bool {
	for _, w := range flags {
		if strings.HasPrefix(w, "of=") && isProtectedArg(strings.TrimPrefix(w, "of=")) {
			return true
		}
	}
	return false
}

func gitWritesProtected(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "checkout", "restore", "rm", "mv", "update-index":
		return anyProtected(args[1:])
	}
	return false
}

func findDeletesProtected(flags []string) bool {
	writes := false
	for _, w := range flags {
		if w == "-delete" || w == "-exec" || w == "-execdir" {
			writes = true
		}
	}
	return writes && anyProtected(operands(flags))
}

// isProtectedArg reports whether a path operand names a protected file, a
// directory holding one, or a glob matching one.
func isProtectedArg(a string) bool {
	p := normalizeShellPath(a)
	if p == "" {
		return false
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
	// A whole directory above protected files (.arch, .arch/cache, .git)
	// counts only when named relative to the working directory: an
	// absolute or deeper path such as /tmp/x/repo/.git is some other
	// repository's (arc-07v review).
	if p == ".git" || strings.HasPrefix(".git/hooks", p+"/") || ancestorOfProtectedFile(p) {
		return isRelativeToCwd(a)
	}
	return false
}

func ancestorOfProtectedFile(p string) bool {
	for _, f := range protectedFiles {
		if strings.HasPrefix(f, p+"/") {
			return true
		}
	}
	return false
}

// isRelativeToCwd reports whether a reaches .arch or .git only through
// "." and ".." components.
func isRelativeToCwd(a string) bool {
	p := path.Clean(strings.TrimSpace(a))
	for _, part := range strings.Split(p, "/") {
		switch part {
		case ".", "..":
			continue
		case ".arch", ".git":
			return true
		}
		return false
	}
	return false
}

// normalizeShellPath reduces an operand to a path starting at .arch or .git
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

func mentionsProtected(text string) bool {
	if strings.Contains(text, ".git/hooks") || strings.Contains(text, ".arch/cache") {
		return true
	}
	for _, f := range protectedFiles {
		if strings.Contains(text, f) {
			return true
		}
	}
	return false
}
