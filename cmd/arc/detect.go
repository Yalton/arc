package main

import (
	"fmt"
	"strings"

	"github.com/Yalton/arc/internal/rules"
)

func runDetect(out *output, args []string) int {
	if len(args) > 0 {
		return out.fail(exitUsage, "detect: takes no arguments")
	}
	root, err := repoRoot()
	if err != nil {
		return out.fail(exitUsage, err.Error())
	}
	prof := rules.DetectStack(root)
	var b strings.Builder
	fmt.Fprintf(&b, "stack tags: %s\n", strings.Join(prof.Tags, ", "))
	if len(prof.UnmappedDeps) > 0 {
		fmt.Fprintf(&b, "unmapped dependencies: %s\n", strings.Join(prof.UnmappedDeps, ", "))
	}
	out.result(strings.TrimRight(b.String(), "\n"), prof)
	return exitOK
}
