package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/Yalton/arc/internal/gate"
)

// runBaseline records an external check's current findings as accepted
// (SPEC.md, "arc baseline").
func runBaseline(out *output, args []string) int {
	if len(args) > 0 && args[0] == "--builtin" {
		return runBuiltinBaseline(out, args[1:])
	}
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		return out.fail(exitUsage, "baseline: usage: arc baseline <check-id> | arc baseline --builtin [--staged] [--only <checks>]")
	}
	r, err := openRepo()
	if err != nil {
		return out.fail(exitUsage, err.Error())
	}
	k := gate.ExternalCheck(r.reg, args[0])
	if k == nil {
		var ids []string
		for _, c := range r.reg.Checks {
			ids = append(ids, c.ID)
		}
		known := "none; add one under checks in .arch/registry.yaml"
		if len(ids) > 0 {
			known = strings.Join(ids, ", ")
		}
		return out.fail(exitUsage, fmt.Sprintf("baseline: unknown check %q (known: %s)", args[0], known))
	}
	if !k.Baseline {
		return out.fail(exitUsage, fmt.Sprintf("baseline: checks[%s] has baseline: false, so a baseline would be ignored. Set baseline: true first.", k.ID))
	}
	res, err := gate.RecordBaseline(r.root, r.reg, *k)
	if err != nil {
		return out.fail(exitUsage, "baseline: "+err.Error())
	}
	text := fmt.Sprintf("%s: %d finding(s) accepted in %s (%d added, %d removed)",
		res.Check, res.Findings, res.Path, res.Added, res.Removed)
	if len(res.AddedSample) > 0 {
		// A misconfigured check is accepted too; show what was added.
		text += "\nnewly accepted"
		if res.Added > len(res.AddedSample) {
			text += fmt.Sprintf(" (first %d of %d)", len(res.AddedSample), res.Added)
		}
		text += ":\n  " + strings.Join(res.AddedSample, "\n  ")
	}
	out.result(text, res)
	return exitOK
}

// runBuiltinBaseline records the legacy findings of the built-in size,
// standards and analyzers checks so gate --all fails only what grows past
// them (SPEC.md, "arc baseline").
func runBuiltinBaseline(out *output, args []string) int {
	fs := flag.NewFlagSet("baseline --builtin", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var only stringList
	fs.Var(&only, "only", "record only these checks: "+strings.Join(gate.BuiltinBaselineChecks, ", ")+" (repeatable)")
	staged := fs.Bool("staged", false, "record the staged tree instead of the working tree")
	if err := fs.Parse(args); err != nil {
		return out.fail(exitUsage, "baseline: "+err.Error())
	}
	if fs.NArg() > 0 {
		return out.fail(exitUsage, "baseline: unexpected arguments: "+strings.Join(fs.Args(), " "))
	}
	r, err := openRepo()
	if err != nil {
		return out.fail(exitUsage, err.Error())
	}
	overrides, err := loadPolicyOverrides(r.root, r.reg)
	if err != nil {
		return out.fail(exitUsage, "baseline: "+err.Error())
	}
	ctx := &gate.Context{
		Root: r.root, Reg: r.reg, Files: r.files, All: true,
		Approved:          os.Getenv(gate.ApprovedEnv) == "1",
		AnalyzerOverrides: overrides,
		Now:               time.Now().UTC(),
	}
	if *staged {
		err = gate.UseStagedTree(ctx)
	} else {
		ctx.Changes, err = gate.WholeTree(r.root, r.files)
	}
	if err != nil {
		return out.fail(exitUsage, "baseline: "+err.Error())
	}
	res, err := gate.RecordBuiltinBaseline(ctx, only)
	if err != nil {
		return out.fail(exitUsage, "baseline: "+err.Error())
	}
	var b strings.Builder
	list := func(title string, items []string) {
		if len(items) == 0 {
			return
		}
		fmt.Fprintf(&b, "\n%s (%d):", title, len(items))
		for i, it := range items {
			if i == 20 {
				fmt.Fprintf(&b, "\n  ... %d more (--json lists all)", len(items)-i)
				break
			}
			b.WriteString("\n  " + it)
		}
	}
	switch {
	case res.Written && res.Pending:
		fmt.Fprintf(&b, "baseline: wrote only the lowered or dropped entries to %s; adding or raising entries needs approval (%s=1)", res.Path, gate.ApprovedEnv)
	case res.Written:
		fmt.Fprintf(&b, "built-in baseline written to %s: %d file(s), %d analyzer finding(s)", res.Path, res.Files, res.Analyzers)
	case len(res.Raised) > 0:
		fmt.Fprintf(&b, "baseline: not written; adding or raising entries needs approval (%s=1)", gate.ApprovedEnv)
	default:
		fmt.Fprintf(&b, "built-in baseline in %s is up to date", res.Path)
	}
	list("added or raised", res.Raised)
	list("lowered or dropped", res.Lowered)
	out.result(b.String(), res)
	if res.Pending {
		return exitViolations
	}
	return exitOK
}
