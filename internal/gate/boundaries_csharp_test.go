package gate

import "testing"

// The namespace Game.Net is declared both in runtime code and in tests, the
// shape Sundering has (arc-0tb). A using directive must be charged only to
// the directories whose types the file references.
const csBoundariesRegistry = `version: 1
system: {name: demo, summary: Demo.}
ignore: ["*.md", ".arch/**"]
concepts:
  - id: app
    name: App
    summary: App.
    paths: ["src/**", "tests/**"]
boundaries:
  - id: runtime-not-tests
    from: ["src/**"]
    deny: ["tests/**"]
    reason: Runtime code never depends on tests.
`

func csBoundariesRepo(t *testing.T) *testRepo {
	r := newRepo(t, csBoundariesRegistry)
	r.write("src/runtime/Net/Client.cs", "namespace Game.Net;\n\npublic class Client {}\n")
	r.write("tests/Net/FakeClient.cs", "namespace Game.Net\n{\n    internal sealed class FakeClient {}\n}\n")
	r.commitAll("init")
	return r
}

func TestBoundariesCSharpSharedNamespaceChargesOnlyReferencedDir(t *testing.T) {
	r := csBoundariesRepo(t)
	r.write("src/runtime/App/Main.cs", "using Game.Net;\n\nnamespace Game.App;\n\npublic class Main\n{\n    private Client client = new Client();\n}\n")
	r.git("add", "-A")
	if rep := r.gate("staged", "boundaries"); len(rep.Findings) != 0 {
		t.Fatalf("runtime file uses only the runtime type:\n%s", findings(rep))
	}
	if rep := r.gate("all", "boundaries"); len(rep.Findings) != 0 {
		t.Fatalf("--all:\n%s", findings(rep))
	}
}

func TestBoundariesCSharpSharedNamespaceTestTypeFails(t *testing.T) {
	r := csBoundariesRepo(t)
	r.write("src/runtime/App/Main.cs", "using Game.Net;\n\nnamespace Game.App;\n\npublic class Main\n{\n    private FakeClient client;\n}\n")
	r.git("add", "-A")
	wantFindings(t, r.gate("staged", "boundaries").Findings,
		"src/runtime/App/Main.cs:7: imports Game.Net (tests/Net), crossing boundary runtime-not-tests")
}

// A using that was already committed must not hide a newly added reference
// to a test-only type: the finding sits on the line that adds it.
func TestBoundariesCSharpNewReferenceUnderOldUsingFails(t *testing.T) {
	r := csBoundariesRepo(t)
	r.write("src/runtime/App/Main.cs", "using Game.Net;\n\nnamespace Game.App;\n\npublic class Main\n{\n    private Client client;\n}\n")
	r.commitAll("runtime only")
	r.write("src/runtime/App/Main.cs", "using Game.Net;\n\nnamespace Game.App;\n\npublic class Main\n{\n    private Client client;\n    private FakeClient fake;\n}\n")
	r.git("add", "-A")
	wantFindings(t, r.gate("staged", "boundaries").Findings,
		"src/runtime/App/Main.cs:8: imports Game.Net (tests/Net), crossing boundary runtime-not-tests")
}

// A runtime file in the shared namespace names a test-only type without a
// using: still a crossing (arc-gqs).
func TestBoundariesCSharpSameNamespaceReferenceFails(t *testing.T) {
	r := csBoundariesRepo(t)
	r.write("src/runtime/Net/Session.cs", "namespace Game.Net;\n\npublic class Session\n{\n    private Client c;\n    private FakeClient f;\n}\n")
	r.write("src/runtime/Net/Clean.cs", "namespace Game.Net;\n\npublic class Clean { private Client c; }\n")
	r.git("add", "-A")
	wantFindings(t, r.gate("staged", "boundaries").Findings,
		"src/runtime/Net/Session.cs:6: imports Game.Net (tests/Net), crossing boundary runtime-not-tests")
}

// A test-only type written out in full, with no using, still crosses the
// boundary; the finding sits on the line that names it (arc-qqx).
func TestBoundariesCSharpFullyQualifiedReferenceFails(t *testing.T) {
	r := csBoundariesRepo(t)
	r.write("src/runtime/App/Main.cs", "namespace Game.App;\n\npublic class Main\n{\n    private Game.Net.Client client;\n    private Game.Net.FakeClient fake;\n}\n")
	r.git("add", "-A")
	wantFindings(t, r.gate("staged", "boundaries").Findings,
		"src/runtime/App/Main.cs:6: imports Game.Net.FakeClient (tests/Net), crossing boundary runtime-not-tests")
}
