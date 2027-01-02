package gate

import (
	"strings"
	"testing"
)

// growHub adds a seventh importer to hubRepo's store, which makes the
// store god-hub worse than at the base revision.
func growHub(r *testRepo) {
	r.write("h7/h.go", "package h7\n\nimport \"example.com/m/store\"\n\nfunc F() int { return store.Get() }\n")
}

// TestBaselineExcusesStagedHub guards arc-im0: an owner-approved baseline
// that records the worse hub lets the staged commit through, reported as
// baselined info.
func TestBaselineExcusesStagedHub(t *testing.T) {
	r := hubRepo(t)
	growHub(r)
	r.approved = true
	r.recordBuiltin("analyzers")
	r.approved = false
	r.git("add", "-A")
	rep := r.gate("staged")
	if got := hubFindings(rep); !strings.Contains(got, "baselined:") {
		t.Errorf("expected the hub reported as baselined info, got:\n%s", got)
	}
	if got := failing(rep); strings.Contains(got, "AUDIT-HUBS") {
		t.Errorf("baselined hub still fails the staged gate:\n%s", got)
	}
}

// TestBaselineExcusesHubOnBase: the same with a committed branch judged by
// --base.
func TestBaselineExcusesHubOnBase(t *testing.T) {
	r := hubRepo(t)
	r.git("checkout", "-q", "-b", "feature")
	growHub(r)
	r.approved = true
	r.recordBuiltin("analyzers")
	r.commitAll("grow hub, baseline it")
	// approved: CI on a pull request labelled arch-approved.
	if got := failing(r.gate("main")); got != "" && strings.Contains(got, "[analyzers] store") {
		t.Errorf("--base: baselined hub still fails:\n%s", got)
	}
}

func approvalFindings(rep *Report) string {
	var s []string
	for _, f := range rep.Findings {
		if f.Entry == "baseline" && strings.Contains(f.Message, "needs human approval") {
			s = append(s, f.String())
		}
	}
	return strings.Join(s, "\n")
}

// TestBaselineRaiseNeedsApproval: a pull request that adds or raises
// baseline entries needs the approval label; with it the check is skipped.
func TestBaselineRaiseNeedsApproval(t *testing.T) {
	r := hubRepo(t)
	r.git("checkout", "-q", "-b", "feature")
	growHub(r)
	r.approved = true
	r.recordBuiltin("analyzers")
	r.approved = false
	r.commitAll("grow hub, baseline it")
	if got := approvalFindings(r.gate("main")); !strings.Contains(got, "baseline entries added or raised") {
		t.Errorf("raising the baseline in a pull request needs no approval, findings:\n%s", failing(r.gate("main")))
	}
	r.approved = true
	if got := approvalFindings(r.gate("main")); got != "" {
		t.Errorf("approved pull request still flagged:\n%s", got)
	}
}

// TestBaselineLowerNeedsNoApproval: dropping fixed entries needs no label.
func TestBaselineLowerNeedsNoApproval(t *testing.T) {
	r := hubRepo(t)
	r.approved = true
	r.recordBuiltin("analyzers")
	r.approved = false
	r.commitAll("baseline")
	r.git("checkout", "-q", "-b", "feature")
	r.write("store/store.go", "package store\n\nfunc Get() int { return 1 }\n")
	for i := 1; i <= 6; i++ {
		r.write("h"+string(rune('0'+i))+"/h.go", "package h"+string(rune('0'+i))+"\n\nfunc F() int { return 1 }\n")
	}
	r.recordBuiltin("analyzers")
	r.commitAll("pay down hub, lower baseline")
	if got := approvalFindings(r.gate("main")); got != "" {
		t.Errorf("lowering the baseline needed approval:\n%s", got)
	}
}

// TestBaselineDoesNotCoverWorse: a baseline recorded before the change
// does not excuse a hub made worse than it records.
func TestBaselineDoesNotCoverWorse(t *testing.T) {
	r := hubRepo(t)
	r.approved = true
	r.recordBuiltin("analyzers")
	r.approved = false
	r.commitAll("baseline")
	growHub(r)
	r.git("add", "-A")
	if got := hubFindings(r.gate("staged")); !strings.Contains(got, `god-hub "store" has fan-in 7`) || strings.Contains(got, "baselined:") {
		t.Errorf("hub worse than the baseline passed, findings:\n%s", got)
	}
}

// cycleRepo has a, b and c importing each other in one loop, plus d.
func cycleRepo(t *testing.T) *testRepo {
	t.Helper()
	r := newRepo(t, `version: 1
system: {name: demo, summary: Demo.}
ignore: [".arch/**", "go.mod", "ARCHITECTURE.md"]
concepts:
  - {id: a, name: A, summary: A., paths: ["a/**"]}
  - {id: b, name: B, summary: B., paths: ["b/**"]}
  - {id: c, name: C, summary: C., paths: ["c/**"]}
  - {id: d, name: D, summary: D., paths: ["d/**"]}
`)
	r.write("go.mod", "module example.com/m\n\ngo 1.22\n")
	r.write("a/a.go", "package a\n\nimport \"example.com/m/b\"\n\nfunc F() int { return b.F() }\n")
	r.write("b/b.go", "package b\n\nimport \"example.com/m/c\"\n\nfunc F() int { return c.F() }\n")
	r.write("c/c.go", "package c\n\nimport \"example.com/m/a\"\n\nvar _ = a.F\n\nfunc F() int { return 1 }\n")
	r.write("c/d.go", "package c\n\nimport \"example.com/m/d\"\n\nvar _ = d.F\n")
	r.write("d/d.go", "package d\n\nfunc F() int { return 1 }\n")
	r.render()
	r.commitAll("base")
	return r
}

func cycleFindings(rep *Report) string {
	var s []string
	for _, f := range rep.Findings {
		if strings.Contains(f.Message, "AUDIT-CYCLES") && f.Severity != Info {
			s = append(s, f.String())
		}
	}
	return strings.Join(s, "\n")
}

// TestCycleShrinkPasses guards arc-im0's second gap: a cycle that loses a
// member is an improvement, even though the attributed component and the
// member list change.
func TestCycleShrinkPasses(t *testing.T) {
	r := cycleRepo(t)
	// a leaves the loop; b <-> c remains.
	r.write("a/a.go", "package a\n\nfunc F() int { return 1 }\n")
	r.write("b/b.go", "package b\n\nimport \"example.com/m/c\"\n\nfunc F() int { return c.F() }\n")
	r.write("c/c.go", "package c\n\nimport \"example.com/m/b\"\n\nvar _ = b.F\n\nfunc F() int { return 1 }\n")
	r.git("add", "-A")
	if got := cycleFindings(r.gate("staged")); got != "" {
		t.Errorf("shrinking a cycle failed the gate:\n%s", got)
	}
}

// TestCycleGrowthFails: a cycle that gains a member still fails.
func TestCycleGrowthFails(t *testing.T) {
	r := cycleRepo(t)
	r.write("d/d.go", "package d\n\nimport \"example.com/m/a\"\n\nvar _ = a.F\n\nfunc F() int { return 1 }\n")
	r.git("add", "-A")
	if got := cycleFindings(r.gate("staged")); !strings.Contains(got, "a <-> b <-> c <-> d") {
		t.Errorf("growing a cycle passed the gate, findings:\n%s", got)
	}
}

// TestCycleSplitPasses: one cycle split into two smaller ones is not new.
func TestCycleSplitPasses(t *testing.T) {
	r := cycleRepo(t)
	// d joins first so the base has a <-> b <-> c <-> d, then split it.
	r.write("d/d.go", "package d\n\nimport \"example.com/m/c\"\n\nvar _ = c.F\n\nfunc F() int { return 1 }\n")
	r.commitAll("four-cycle")
	if got := cycleFindings(r.gate("all")); !strings.Contains(got, "c <-> d") {
		t.Fatalf("fixture: expected a cycle with c and d, got:\n%s", got)
	}
	// Now a <-> b and c <-> d.
	r.write("a/a.go", "package a\n\nimport \"example.com/m/b\"\n\nfunc F() int { return b.F() }\n")
	r.write("b/b.go", "package b\n\nimport \"example.com/m/a\"\n\nvar _ = a.F\n\nfunc F() int { return 1 }\n")
	r.write("c/c.go", "package c\n\nfunc F() int { return 1 }\n")
	r.write("c/d.go", "package c\n\nimport \"example.com/m/d\"\n\nvar _ = d.F\n")
	r.git("add", "-A")
	if got := cycleFindings(r.gate("staged")); got != "" {
		t.Errorf("splitting a cycle failed the gate:\n%s", got)
	}
}

// stackedCycle stages a change that grows cycleRepo's loop to four members
// and lays unstaged work on top that gives the working tree another loop.
func stackedCycle(t *testing.T) *testRepo {
	t.Helper()
	r := cycleRepo(t)
	r.write("d/d.go", "package d\n\nimport \"example.com/m/a\"\n\nvar _ = a.F\n\nfunc F() int { return 1 }\n")
	r.git("add", "-A")
	r.write("a/a.go", "package a\n\nimport \"example.com/m/c\"\n\nfunc F() int { return c.F() }\n")
	r.write("e/new.go", "package e\n")
	return r
}

// TestStagedBaselineCoversStagedCommit guards arc-u5q: with more work on top
// of the commit, arc baseline --builtin --staged records what the hook judges.
func TestStagedBaselineCoversStagedCommit(t *testing.T) {
	r := stackedCycle(t)
	r.approved = true
	r.record(true, "analyzers")
	r.approved = false
	if got := cycleFindings(r.gate("staged")); got != "" {
		t.Errorf("the staged baseline does not cover the staged cycle:\n%s", got)
	}

	// The same without --staged records the working tree's loop instead.
	r = stackedCycle(t)
	r.approved = true
	r.record(false, "analyzers")
	r.approved = false
	if got := cycleFindings(r.gate("staged")); got == "" {
		t.Error("fixture: the working tree must have another cycle than the index")
	}
}

// TestStagedAnalyzersIgnoreUnstagedDeletion: a file deleted only in the
// working tree is still part of the commit the hook judges.
func TestStagedAnalyzersIgnoreUnstagedDeletion(t *testing.T) {
	r := cycleRepo(t)
	r.write("d/d.go", "package d\n\nimport \"example.com/m/a\"\n\nvar _ = a.F\n\nfunc F() int { return 1 }\n")
	r.git("add", "-A")
	r.remove("c/d.go") // the edge c -> d closes the larger loop
	if got := cycleFindings(r.gate("staged")); !strings.Contains(got, "a <-> b <-> c <-> d") {
		t.Errorf("an unstaged deletion hid the staged cycle, findings:\n%s", got)
	}
}
