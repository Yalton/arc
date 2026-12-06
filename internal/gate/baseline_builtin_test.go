package gate

import (
	"strings"
	"testing"

	"github.com/Yalton/arc/internal/registry"
)

// recordBuiltin runs arc baseline --builtin on the working tree.
func (r *testRepo) recordBuiltin(only ...string) *BuiltinBaselineResult {
	r.t.Helper()
	reg, err := registry.Load(r.root)
	if err != nil {
		r.t.Fatal(err)
	}
	files, err := registry.RepoFiles(r.root)
	if err != nil {
		r.t.Fatal(err)
	}
	ctx := &Context{Root: r.root, Reg: reg, Files: files, All: true, Approved: r.approved}
	if ctx.Changes, err = WholeTree(r.root, files); err != nil {
		r.t.Fatal(err)
	}
	res, err := RecordBuiltinBaseline(ctx, only)
	if err != nil {
		r.t.Fatal(err)
	}
	return res
}

// failing lists the findings of rep that are not info.
func failing(rep *Report) string {
	var s []string
	for _, f := range rep.Findings {
		if f.Severity != Info {
			s = append(s, f.String())
		}
	}
	return strings.Join(s, "\n")
}

const legacyRegistry = `version: 1
system: {name: demo, summary: Demo.}
ignore: ["*.md", ".arch/**"]
limits: {file_lines: 5, function_lines: 100}
concepts:
  - {id: app, name: App, summary: App., paths: ["app/**"]}
`

func lines(n int, line string) string {
	return strings.Repeat(line+"\n", n)
}

// The legacy shape of an enrolled repository: a file over the size limit
// and a file with standards errors. Recording the baseline makes gate --all
// pass; growing either fails again (arc-0d9).
func TestBuiltinBaselineRatchetsLegacyFindings(t *testing.T) {
	r := newRepo(t, legacyRegistry)
	r.write("app/big.py", lines(8, "x = 1"))
	r.write("app/net.py", "a = '192.168.1.10'\nb = '192.168.1.11'\n")
	r.commitAll("legacy")
	if got := failing(r.gate("all", "size", "standards")); !strings.Contains(got, "app/big.py") || !strings.Contains(got, "app/net.py") {
		t.Fatalf("fixture: want size and standards errors, got:\n%s", got)
	}

	if res := r.recordBuiltin(); res.Written || len(res.Raised) == 0 {
		t.Fatalf("unapproved first record must not write: %+v", res)
	}
	r.approved = true
	if res := r.recordBuiltin(); !res.Written || res.Files != 2 {
		t.Fatalf("approved record: %+v", res)
	}
	r.approved = false
	if got := failing(r.gate("all", "size", "standards")); got != "" {
		t.Fatalf("baselined legacy findings still fail --all:\n%s", got)
	}
	if res := r.recordBuiltin(); res.Written || len(res.Raised)+len(res.Lowered) != 0 {
		t.Fatalf("re-record of an unchanged tree: %+v", res)
	}

	r.write("app/big.py", lines(9, "x = 1"))
	r.write("app/net.py", "a = '192.168.1.10'\nb = '192.168.1.11'\nc = '192.168.1.12'\n")
	got := failing(r.gate("all", "size", "standards"))
	if !strings.Contains(got, "app/big.py: ratchet violation: 9 lines") || strings.Count(got, "app/net.py:") != 3 {
		t.Fatalf("growth must fail --all, got:\n%s", got)
	}
	if res := r.recordBuiltin(); res.Written || len(res.Raised) != 2 {
		t.Fatalf("raising needs approval: %+v", res)
	}

	// Fixing debt lowers the baseline without approval.
	r.write("app/big.py", lines(6, "x = 1"))
	r.write("app/net.py", "a = '192.168.1.10'\n")
	res := r.recordBuiltin()
	if !res.Written || len(res.Raised) != 0 || len(res.Lowered) != 2 {
		t.Fatalf("lowering: %+v", res)
	}
	r.write("app/big.py", lines(7, "x = 1"))
	if got := failing(r.gate("all", "size")); !strings.Contains(got, "7 lines grew past baselined ceiling of 6") {
		t.Fatalf("lowered ceiling not enforced:\n%s", got)
	}
}

// An analyzer finding is accepted while its metric does not grow: a hub
// that gains an importer fails --all again.
func TestBuiltinBaselineAnalyzers(t *testing.T) {
	r := hubRepo(t)
	if got := hubFindings(r.gate("all")); got == "" {
		t.Fatal("fixture: want a hub finding")
	}
	r.approved = true
	if res := r.recordBuiltin(); !res.Written || res.Analyzers == 0 {
		t.Fatalf("record: %+v", res)
	}
	r.approved = false
	for _, f := range r.gate("all").Findings {
		if strings.Contains(f.Message, "AUDIT-HUBS") && f.Severity != Info {
			t.Fatalf("baselined hub still reported as %s: %s", f.Severity, f)
		}
	}
	r.write("h7/h.go", "package h7\n\nimport \"example.com/m/store\"\n\nfunc F() int { return store.Get() }\n")
	grew := false
	for _, f := range r.gate("all").Findings {
		grew = grew || strings.Contains(f.Message, `god-hub "store"`) && f.Severity != Info
	}
	if !grew {
		t.Fatalf("a hub with a new importer must fail --all:\n%s", findings(r.gate("all")))
	}
}

// Legacy boundary crossings are recorded per file; a new crossing in the
// same file fails --all again (arc-5q7).
func TestBuiltinBaselineBoundaries(t *testing.T) {
	r := csBoundariesRepo(t)
	r.write("src/runtime/App/Main.cs", "namespace Game.App;\n\npublic class Main\n{\n    private Game.Net.FakeClient fake;\n}\n")
	r.commitAll("legacy crossing")
	if got := failing(r.gate("all", "boundaries")); !strings.Contains(got, "crossing boundary runtime-not-tests") {
		t.Fatalf("fixture: want a crossing, got:\n%s", got)
	}
	r.approved = true
	if res := r.recordBuiltin(); !res.Written || res.Files != 1 {
		t.Fatalf("record: %+v", res)
	}
	r.approved = false
	if got := failing(r.gate("all", "boundaries")); got != "" {
		t.Fatalf("baselined crossing still fails --all:\n%s", got)
	}
	r.write("tests/Net/FakeServer.cs", "namespace Game.Net\n{\n    internal sealed class FakeServer {}\n}\n")
	r.write("src/runtime/App/Main.cs", "namespace Game.App;\n\npublic class Main\n{\n    private Game.Net.FakeClient fake;\n    private Game.Net.FakeServer other;\n}\n")
	if got := failing(r.gate("all", "boundaries")); strings.Count(got, "crossing boundary") != 2 {
		t.Fatalf("a second crossing must fail --all, got:\n%s", got)
	}
	if res := r.recordBuiltin(); res.Written || len(res.Raised) != 1 || !strings.Contains(res.Raised[0], "boundaries errors 2 (was 1)") {
		t.Fatalf("raising needs approval: %+v", res)
	}
}

// --only records just the named checks and keeps the other entries as they
// are (arc-742).
func TestBuiltinBaselineOnly(t *testing.T) {
	r := newRepo(t, legacyRegistry)
	r.write("app/big.py", lines(8, "x = 1"))
	r.write("app/net.py", "a = '192.168.1.10'\n")
	r.commitAll("legacy")
	r.approved = true
	if res := r.recordBuiltin("standards"); !res.Written || res.Files != 1 {
		t.Fatalf("--only standards: %+v", res)
	}
	base, _ := LoadBaseline(r.root)
	if _, ok := base.Files["app/big.py"]; ok || base.Files["app/net.py"].Violations != 1 {
		t.Fatalf("--only standards recorded %+v", base.Files)
	}
	if res := r.recordBuiltin("size"); !res.Written || res.Files != 2 {
		t.Fatalf("--only size: %+v", res)
	}
	// The big file grows and the IP is fixed; recording only size raises the
	// ceiling and keeps the stale standards count.
	r.write("app/big.py", lines(9, "x = 1"))
	r.write("app/net.py", "a = 1\n")
	if res := r.recordBuiltin("size"); !res.Written || len(res.Lowered) != 0 || len(res.Raised) != 1 {
		t.Fatalf("--only size after growth: %+v", res)
	}
	base, _ = LoadBaseline(r.root)
	if base.Files["app/big.py"].Lines != 9 || base.Files["app/net.py"].Violations != 1 {
		t.Fatalf("after --only size: %+v", base.Files)
	}
	ctx := &Context{Root: r.root, Reg: &registry.Registry{}, All: true}
	if _, err := RecordBuiltinBaseline(ctx, []string{"nope"}); err == nil || !strings.Contains(err.Error(), `unknown check "nope"`) {
		t.Fatalf("unknown check: %v", err)
	}
}

// Legacy structure errors (unregistered env vars or CREATE TABLE) are recorded
// per file; a new one in the same file fails --all again, and --only preserves
// structure counts (arc-05g).
func TestBuiltinBaselineStructure(t *testing.T) {
	r := newRepo(t, legacyRegistry)
	r.write("app/cfg.py", "import os\nA = os.getenv('LEGACY_ONE')\n")
	r.commitAll("legacy structure")
	if got := failing(r.gate("all", "structure")); !strings.Contains(got, `env var "LEGACY_ONE" is not registered`) {
		t.Fatalf("fixture: want a structure error, got:\n%s", got)
	}
	r.approved = true
	if res := r.recordBuiltin(); !res.Written || res.Files != 1 {
		t.Fatalf("record: %+v", res)
	}
	r.approved = false
	if got := failing(r.gate("all", "structure")); got != "" {
		t.Fatalf("baselined structure error still fails --all:\n%s", got)
	}
	// Recording --only size preserves the recorded structure count.
	r.write("app/big.py", lines(8, "x = 1"))
	r.approved = true
	if res := r.recordBuiltin("size"); !res.Written {
		t.Fatalf("--only size: %+v", res)
	}
	r.approved = false
	if base, _ := LoadBaseline(r.root); base.Files["app/cfg.py"].Structure != 1 {
		t.Fatalf("--only size dropped structure count: %+v", base.Files)
	}
	// Adding a second unregistered structure item fails --all again.
	r.write("app/cfg.py", "import os\nA = os.getenv('LEGACY_ONE')\nSQL = 'CREATE TABLE legacy_tbl (id int)'\n")
	if got := failing(r.gate("all", "structure")); strings.Count(got, "app/cfg.py:") != 2 {
		t.Fatalf("a second structure error must fail --all, got:\n%s", got)
	}
	if res := r.recordBuiltin(); res.Written || len(res.Raised) != 1 || !strings.Contains(res.Raised[0], "structure errors 2 (was 1)") {
		t.Fatalf("raising needs approval: %+v", res)
	}
}
