// Command arc keeps agent-built codebases inside their architecture.
// See SPEC.md for behaviour.
package main

import (
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"strings"

	"github.com/Yalton/arc/internal/initcmd"
)

// version is set at build time with -ldflags "-X main.version=..."; when
// empty, arcVersion falls back to the module version Go recorded.
var version string

var commands = []string{
	"init", "detect", "place", "brief", "find", "gate", "baseline", "render",
	"hook", "triage", "audit", "validate", "module", "concept", "serve", "sync", "version",
}

// handlers maps implemented commands to their entry points.
var handlers = map[string]func(*output, []string) int{
	"gate":     runGate,
	"audit":    runAudit,
	"baseline": runBaseline,
	"concept":  runConcept,
	"brief":    runBrief,
	"detect":   runDetect,
	"find":     runFind,
	"hook":     runHook,
	"init":     runInit,
	"module":   runModule,
	"place":    runPlace,
	"render":   runRender,
	"serve":    runServe,
	"sync":     runSync,
	"triage":   runTriage,
	"validate": runValidate,
	"version":  runVersion,
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run executes arc with args and returns the process exit code.
func run(args []string, stdout, stderr io.Writer) int {
	out := &output{stdout: stdout, stderr: stderr}
	initcmd.ArcVersion = arcVersion()
	args, out.json = extractJSONFlag(args)

	if len(args) == 0 {
		fmt.Fprint(stderr, usage())
		return exitUsage
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "-h", "--help", "help":
		fmt.Fprint(stdout, usage())
		return exitOK
	}
	if h, ok := handlers[cmd]; ok {
		return h(out, rest)
	}
	for _, c := range commands {
		if c == cmd {
			return out.fail(exitUsage, cmd+": not implemented")
		}
	}
	return out.fail(exitUsage, fmt.Sprintf("unknown command %q\n\n%s", cmd, usage()))
}

// extractJSONFlag removes --json from args (before any "--") so every
// command accepts it in any position.
func extractJSONFlag(args []string) ([]string, bool) {
	var kept []string
	found := false
	for i, a := range args {
		if a == "--" {
			kept = append(kept, args[i:]...)
			break
		}
		if a == "--json" || a == "-json" {
			found = true
			continue
		}
		kept = append(kept, a)
	}
	return kept, found
}

func runVersion(out *output, args []string) int {
	if len(args) > 0 {
		return out.fail(exitUsage, "version: takes no arguments")
	}
	v := arcVersion()
	out.result("arc "+v, map[string]string{"version": v})
	return exitOK
}

// arcVersion is the -ldflags version, else the module version of a
// 'go install module@vX' build, else "dev".
func arcVersion() string {
	info, ok := debug.ReadBuildInfo()
	return resolveVersion(version, info, ok)
}

func resolveVersion(stamped string, info *debug.BuildInfo, ok bool) string {
	if stamped != "" {
		return stamped
	}
	if ok && info != nil && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	if ok && info != nil {
		return "dev" + sourceRevision(info)
	}
	return "dev"
}

// sourceRevision names the commit a source build was made from
// ("+<12 characters>", "-dirty" with uncommitted changes), "" when the build
// recorded none (arc-c7k).
func sourceRevision(info *debug.BuildInfo) string {
	var rev, dirty string
	for _, s := range info.Settings {
		switch {
		case s.Key == "vcs.revision":
			rev = s.Value[:min(12, len(s.Value))]
		case s.Key == "vcs.modified" && s.Value == "true":
			dirty = "-dirty"
		}
	}
	if rev == "" {
		return ""
	}
	return "+" + rev + dirty
}

func usage() string {
	return "usage: arc [--json] <command> [args]\n\ncommands: " +
		strings.Join(commands, ", ") + "\n"
}
