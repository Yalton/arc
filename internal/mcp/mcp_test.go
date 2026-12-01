package mcp

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Yalton/arc/internal/server"
)

func TestMCP_AllToolsAndStdio(t *testing.T) {
	store, err := server.OpenStore(":memory:")
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	defer store.Close()

	_ = store.UpsertRepo(server.RepoRecord{
		Name:         "sundering",
		ProjectType:  "game",
		HealthScore:  88,
		LikeC4Source: "model { component combat }",
		RegistryJSON: `{"concepts":[{"id":"combat","name":"Combat","paths":["src/combat/**"],"aliases":["damage"]}],"modules":[{"id":"kit","paths":["addons/kit/**"]}]}`,
	})
	_ = store.ReplaceFindings("sundering", []server.RepoFinding{
		{Code: "AUDIT-CYCLES", Severity: "error", Path: "src/combat", Message: "cycle detected"},
	})

	h := NewHandler(store, "test")

	// 1. tools/list over Streamable HTTP.
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("tools/list status=%d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "arc_get_architecture") ||
		!strings.Contains(rec.Body.String(), "arc_suggest_tile") ||
		!strings.Contains(rec.Body.String(), "arc_repo_findings") ||
		!strings.Contains(rec.Body.String(), "arc_get_standards") ||
		!strings.Contains(rec.Body.String(), "arc_propose_rule") {
		t.Fatalf("missing expected tools in %s", rec.Body.String())
	}

	// 2. Call arc_suggest_tile over stdio.
	in := strings.NewReader(
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"arc_suggest_tile","arguments":{"repo":"sundering","task":"Fix combat damage"}}}` + "\n" +
			`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"arc_propose_rule","arguments":{"title":"No hardcoded IP","pattern":"192\\.168\\.","message":"Use config"}}}` + "\n" +
			`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"arc_repo_findings","arguments":{"repo":"sundering"}}}` + "\n",
	)
	var out bytes.Buffer
	if err := h.ServeStdio(in, &out); err != nil {
		t.Fatalf("ServeStdio: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 responses, got %d: %s", len(lines), out.String())
	}
	if !strings.Contains(lines[0], "src/combat/**") || !strings.Contains(lines[0], "addons/kit/**") {
		t.Errorf("unexpected arc_suggest_tile response: %s", lines[0])
	}
	if !strings.Contains(lines[1], "queued_for_human_approval") {
		t.Errorf("unexpected arc_propose_rule response: %s", lines[1])
	}
	if !strings.Contains(lines[2], "AUDIT-CYCLES") {
		t.Errorf("unexpected arc_repo_findings response: %s", lines[2])
	}

	// Verify arc_get_standards does NOT include the unapproved candidate rule.
	resp, ok := h.HandleRaw([]byte(`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"arc_get_standards","arguments":{"project_type":"game"}}}`))
	if !ok || resp.Error != nil {
		t.Fatalf("arc_get_standards failed: %+v", resp)
	}
	b, _ := json.Marshal(resp.Result)
	if strings.Contains(string(b), "No hardcoded IP") {
		t.Errorf("unapproved candidate rule leaked into arc_get_standards: %s", string(b))
	}
}
