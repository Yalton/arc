package gate

import (
	"testing"

	"github.com/Yalton/arc/internal/registry"
)

// TestRetiredChecksDoNotBlock: registries and baselines written for the
// checks arc no longer runs stay valid, and what those checks refused
// passes in every mode, also where a registry asks for "mode: block".
func TestRetiredChecksDoNotBlock(t *testing.T) {
	r := newRepo(t, `version: 1
system: {name: demo, summary: Demo.}
ignore: [".arch/**", "ARCHITECTURE.md"]
concepts:
  - {id: lone, summary: Lone., reason: R., paths: ["lone/**"], env: [OLD_VAR], storage: [old_table]}
  - {id: store, summary: Store., reason: R., paths: ["store/**"]}
  - {id: web, summary: Web., reason: R., paths: ["web/**"]}
analyzers:
  dead-code: {mode: block}
  outside-adapters: {mode: block, allowed_in: ["store/**"]}
  undocumented-interfaces: {mode: block}
`)
	r.write(BaselineRelPath, `{"version": 1, "files": {"lone/a.py": {"structure": 2}}}`)
	r.write("lone/a.py", "X = 1\n")
	r.write("store/config.py", "X = 1\n")
	r.write("web/app.py", "import store.config\n")
	r.commitAll("base")
	r.git("branch", "-M", "main")
	reg, err := registry.Load(r.root)
	if err != nil {
		t.Fatal(err)
	}
	if ps := reg.Validate([]string{"lone/a.py", "store/config.py", "web/app.py"}); len(ps) != 0 {
		t.Fatalf("old keys are not valid: %v", ps)
	}

	// web no longer imports store, so both are dead; the rest is one line
	// per retired check.
	r.write("web/app.py", "import requests\nMODEL = \"gpt-4o-mini\"\n@app.get(\"/secret\")\ndef f(): pass\n")
	r.write("store/config.py", "import os\nimport requests\nA = os.environ[\"NEW_VAR\"]\nQ = \"CREATE TABLE orders (id int)\"\n")
	r.git("add", "-A")
	for _, mode := range []string{"staged", "working", "all"} {
		wantRetired(t, r.gate(mode), mode)
	}
	r.commitAll("change")
	wantRetired(t, r.gate("main~1"), "base")
}

// wantRetired allows only the fixture's missing tests to be mentioned.
func wantRetired(t *testing.T, rep *Report, mode string) {
	t.Helper()
	for _, f := range rep.Findings {
		if f.Severity == Error || f.Severity == Warning && f.Entry != "AUDIT-UNTESTED-COMPONENTS" {
			t.Errorf("%s: %s", mode, f)
		}
	}
}
