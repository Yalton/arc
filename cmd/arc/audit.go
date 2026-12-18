package main

import (
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/Yalton/arc/internal/analyzer"
	"github.com/Yalton/arc/internal/audit"
	"github.com/Yalton/arc/internal/beads"
	"github.com/Yalton/arc/internal/gate"
	"github.com/Yalton/arc/internal/registry"
	"github.com/Yalton/arc/internal/server"
)

// auditOutput is the --json output of arc audit: the report, plus the
// filing outcome with --file-beads.
type auditOutput struct {
	*audit.Report
	FileBeads *fileBeadsOutput `json:"file_beads,omitempty"`
	// Gate holds the whole-tree gate checks run with --gate (arc-7ni).
	Gate *gate.Report `json:"gate,omitempty"`
}

// auditGateChecks are the gate checks --gate runs over the whole tree: the
// ones whose findings the drift report does not already carry (it has
// placement as unowned files, size, analyzers, flags, removals, drafts and
// the registry's external checks).
var auditGateChecks = []string{"registry", "structure", "boundaries", "modules", "standards", "leaks", "rules", "likec4"}

// gateNotRun is the notice a plain audit prints, so a reader knows the
// report is not the whole picture.
const gateNotRun = "gate-only checks not run (env var and table registration, boundaries, module wiring, standards, leaks, rules, LikeC4 sync); add --gate, or run 'arc gate --all'"

type fileBeadsOutput struct {
	Notice string        `json:"notice,omitempty"`
	Filed  []audit.Filed `json:"filed"`
}

// runAudit prints the deterministic drift report (SPEC.md, "arc audit"),
// or with --prompt the architect prompt around it. --file-beads also files
// a bead per expired flag and overdue removal. Findings are information,
// not failures: it exits 0 unless arguments, the registry, git or bd fail.
func runAudit(out *output, args []string) int {
	fs := flag.NewFlagSet("audit", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	since := fs.String("since", audit.DefaultSince, "history window: <N>d or <N>w")
	prompt := fs.Bool("prompt", false, "print the architect prompt with the report embedded")
	fileBeads := fs.Bool("file-beads", false, "file a bead per expired flag and overdue removal")
	withGate := fs.Bool("gate", false, "also run the gate-only checks over the whole tree")
	if err := fs.Parse(args); err != nil {
		return out.fail(exitUsage, "audit: "+err.Error())
	}
	if fs.NArg() > 0 {
		return out.fail(exitUsage, "audit: unexpected argument "+fs.Arg(0))
	}
	if *prompt && *fileBeads {
		// The prompt is piped to an agent; filing output would pollute it.
		return out.fail(exitUsage, "audit: use --prompt or --file-beads, not both")
	}
	if _, err := audit.ParseSince(*since); err != nil {
		return out.fail(exitUsage, "audit: "+err.Error())
	}
	r, err := openRepo()
	if err != nil {
		return out.fail(exitUsage, err.Error())
	}
	now := time.Now().UTC()
	overrides, err := loadPolicyOverrides(r.root, r.reg)
	if err != nil {
		return out.fail(exitUsage, "audit: "+err.Error())
	}
	opts := audit.Options{
		Root: r.root, Reg: r.reg, Files: r.files, Now: now, Since: *since,
		AnalyzerOverrides: overrides,
	}
	var bd *beads.Client
	notice := ""
	if *fileBeads || removalBeads(r) {
		bd, notice = beads.Open(r.root)
		opts.BeadsNotice = notice
		if bd != nil {
			opts.BeadStatus = func(id string) (string, error) {
				b, err := bd.Show(id)
				return b.Status, err
			}
		}
	}
	rep, err := audit.Build(opts)
	if err != nil {
		return out.fail(exitUsage, "audit: "+err.Error())
	}
	var gateRep *gate.Report
	if *withGate {
		if gateRep, err = auditGate(r, overrides); err != nil {
			return out.fail(exitUsage, "audit: gate: "+err.Error())
		}
	}
	if *prompt {
		// arc never runs a model (SPEC.md, Principle 1); the caller does.
		text := audit.Prompt(rep, r.reg, now) + gateText(gateRep)
		out.result(text, map[string]string{"prompt": text})
		return exitOK
	}
	res := auditOutput{Report: rep, Gate: gateRep}
	text := rep.Text() + gateText(gateRep)
	code := exitOK
	if *fileBeads {
		res.FileBeads = &fileBeadsOutput{Notice: notice, Filed: []audit.Filed{}}
		lines := []string{"", "File beads:"}
		if bd == nil {
			lines = append(lines, "  "+notice)
		} else {
			filed, err := audit.FileBeads(bd, audit.Proposals(rep))
			if err != nil {
				return out.fail(exitUsage, "audit: "+err.Error())
			}
			res.FileBeads.Filed = filed
			for _, f := range filed {
				lines = append(lines, "  "+f.Summary())
				if f.Error != "" {
					code = exitUsage
				}
			}
			if len(filed) == 0 {
				lines = append(lines, "  nothing to file (no expired flags or overdue removals)")
			}
		}
		text += "\n" + strings.Join(lines, "\n")
	}
	out.result(text, res)
	return code
}

// auditGate runs auditGateChecks over the whole tree, as 'arc gate --all'
// would. Its findings are information like the rest of the audit: they
// never change the exit code.
func auditGate(r *repo, overrides map[string]analyzer.RuleConfig) (*gate.Report, error) {
	ctx := gateContext(r, overrides)
	ctx.All = true
	var err error
	if ctx.Changes, err = gate.WholeTree(r.root, r.files); err != nil {
		return nil, err
	}
	return gate.Run(ctx, auditGateChecks)
}

// gateText renders the --gate section: findings in review order and a
// count per check; without --gate, a line saying those checks did not run
// (--json omits the gate key instead).
func gateText(rep *gate.Report) string {
	if rep == nil {
		return "\n\nNote: " + gateNotRun
	}
	var b strings.Builder
	b.WriteString("\n\nGate checks (whole tree, as 'arc gate --all'; " + strings.Join(rep.Checks, ", ") + "):\n")
	for _, f := range gate.ReviewOrder(rep.Findings) {
		b.WriteString("  " + f.String() + "\n")
	}
	if len(rep.Findings) == 0 {
		b.WriteString("  none")
	} else {
		fmt.Fprintf(&b, "  %d error(s), %d warning(s) (%s)", rep.Errors, rep.Warnings, gate.CheckSummary(rep.Findings))
	}
	return b.String()
}

// removalBeads reports whether any removal names a bead, so beads is only
// consulted when the report needs it.
func removalBeads(r *repo) bool {
	for _, rm := range r.reg.Removals {
		if rm.Bead != "" {
			return true
		}
	}
	return false
}

// loadPolicyOverrides merges analyzer overrides from .arch/registry.yaml with
// verified .arch/cache/policy.json (policy wins on conflict).
func loadPolicyOverrides(root string, reg *registry.Registry) (map[string]analyzer.RuleConfig, error) {
	out := map[string]analyzer.RuleConfig{}
	if reg != nil {
		for id, rc := range reg.Analyzers {
			out[id] = analyzer.RuleConfig{
				Mode:       analyzer.Mode(rc.Mode),
				Thresholds: rc.Thresholds,
				AllowedIn:  rc.AllowedIn,
			}
		}
	}
	pol, err := server.LoadCachedPolicy(root, server.SigningSecretFromEnv())
	if err != nil {
		return nil, err
	}
	if pol != nil {
		for id, ov := range pol.AnalyzerOverrides {
			out[id] = ov
		}
	}
	return out, nil
}
