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

// Wrappers that run the command that follows them.
var wrappers = map[string]bool{"sudo": true, "env": true, "command": true, "nohup": true, "xargs": true, "exec": true, "time": true}

// shellWritesProtected reports whether a shell command line would modify a
// protected governance path. Reads (cat, ls, grep) and quoted text passed to
// other tools (a bd create description naming the file) are not writes
// (arc-07v).
func shellWritesProtected(cmd string) bool {
	for _, c := range parseShell(cmd) {
		if commandWritesProtected(c) {
			return true
		}
	}
	return false
}

func commandWritesProtected(c shellCmd) bool {
	if anyProtected(c.redirects) {
		return true
	}
	words := stripPrefixWords(c.words)
	if len(words) == 0 {
		return false
	}
	name, flags, args := path.Base(words[0]), words[1:], operands(words[1:])
	switch {
	case mutateAnyArg[name]:
		return anyProtected(args)
	case mutateLastArg[name]:
		return lastArgProtected(args)
	case name == "sed":
		return hasInPlace(flags) && anyProtected(args)
	case name == "perl":
		return hasInPlace(flags) && anyProtected(args) || inlineMentionsProtected(flags)
	case inlineScript[name]:
		return inlineMentionsProtected(flags)
	case subShell[name]:
		return subShellWritesProtected(flags)
	case name == "dd":
		return ddWritesProtected(flags)
	case name == "git":
		return gitWritesProtected(args)
	case name == "find":
		return findDeletesProtected(flags)
	}
	return false
}

// stripPrefixWords drops leading VAR=value assignments and wrappers such as
// sudo, env and xargs (with their options), so the real command comes first.
func stripPrefixWords(words []string) []string {
	wrapped, skipValue := false, false
	for len(words) > 0 {
		w := words[0]
		switch {
		case skipValue:
			skipValue = false
		case !wrapped && isAssignment(w):
		case wrappers[w]:
			wrapped = true
		case wrapped && (strings.HasPrefix(w, "-") || isAssignment(w)):
			// "sudo -u root", "xargs -I {}", "env -C dir": these options take a value.
			skipValue = len(w) == 2 && strings.ContainsRune("ugCDhprtUIinPLsS", rune(w[1]))
		default:
			return words
		}
		words = words[1:]
	}
	return words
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
	if p == ".git/hooks" || strings.HasPrefix(p, ".git/hooks/") || p == ".git" {
		return true
	}
	for _, f := range protectedFiles {
		if p == f || strings.HasPrefix(f, p+"/") {
			return true
		}
		if ok, _ := path.Match(p, f); ok {
			return true
		}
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
	if strings.Contains(text, ".git/hooks") {
		return true
	}
	for _, f := range protectedFiles {
		if strings.Contains(text, f) {
			return true
		}
	}
	return false
}
