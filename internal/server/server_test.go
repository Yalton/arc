package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestServer_AdminVsAgentAuthAndSignedPolicy(t *testing.T) {
	store, err := OpenStore(":memory:")
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	defer store.Close()

	srv := New(Config{
		Store:         store,
		AdminToken:    "admin-secret",
		AgentToken:    "agent-secret",
		SigningSecret: "hmac-secret-key",
		Version:       "test",
	})
	ts := httptest.NewServer(srv)
	defer ts.Close()

	// 1. /healthz is public.
	resp, err := http.Get(ts.URL + "/healthz")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz failed: %v", err)
	}
	resp.Body.Close()

	// 2. Agent token can push snapshot and propose candidate rule.
	agentClient := NewClient(ts.URL, "agent-secret")
	if err := agentClient.PushSnapshot(SnapshotRequest{
		Name:         "sundering",
		ProjectType:  "game",
		HealthScore:  85,
		StackTags:    []string{"base", "lang:csharp", "fw:godot-4"},
		UnmappedDeps: []string{"MessagePack@2.5.140"},
		Findings:     []RepoFinding{{Code: "AUDIT-HUBS", Severity: "warning", Path: "src/core", Message: "hub"}},
	}); err != nil {
		t.Fatalf("agent PushSnapshot: %v", err)
	}

	doReq := func(method, path, token, body string) *http.Response {
		t.Helper()
		req, _ := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		req.Header.Set("Content-Type", "application/json")
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		return r
	}

	// Agent proposes candidate rule -> 201 Created.
	r := doReq(http.MethodPost, "/api/v1/rules/propose", "agent-secret",
		`{"title":"No hardcoded IP","kind":"forbidden_pattern","pattern":"192\\.168\\.","message":"Use config"}`)
	if r.StatusCode != http.StatusCreated {
		t.Fatalf("agent propose status=%d, want 201", r.StatusCode)
	}
	var created RuleRecord
	_ = json.NewDecoder(r.Body).Decode(&created)
	r.Body.Close()

	// A client may choose an id, but not one that carries markup or a path.
	for id, want := range map[string]int{
		"no-print_2.1":  http.StatusCreated,
		"x')+alert('1":  http.StatusBadRequest,
		"<b>x</b>":      http.StatusBadRequest,
		"../approve":    http.StatusBadRequest,
		"-starts-wrong": http.StatusBadRequest,
	} {
		body, _ := json.Marshal(RuleRecord{ID: id, Title: "t", Pattern: "p"})
		resp := doReq(http.MethodPost, "/api/v1/rules/propose", "agent-secret", string(body))
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("propose id %q: status=%d, want %d", id, resp.StatusCode, want)
		}
	}

	// 3. Agent token MUST get 403 Forbidden on ALL admin mutations!
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPut, "/api/v1/repos/sundering/rules/cycles", `{"mode":"off"}`},
		{http.MethodPost, "/api/v1/repos/sundering/baseline", `{}`},
		{http.MethodPost, "/api/v1/repos/sundering/pull-pack", `{"dependency":"foo"}`},
		{http.MethodPost, "/api/rules/" + created.ID + "/approve", `{}`},
	} {
		resp := doReq(tc.method, tc.path, "agent-secret", tc.body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("agent %s %s: status=%d, want 403 Forbidden", tc.method, tc.path, resp.StatusCode)
		}
	}

	// 4. Admin token succeeds on rule toggle, approval, baseline, and grounded pull-pack.
	r = doReq(http.MethodPut, "/api/v1/repos/sundering/rules/cycles", "admin-secret", `{"mode":"warn","reason":"temp"}`)
	r.Body.Close()
	if r.StatusCode != http.StatusOK {
		t.Fatalf("admin rule toggle status=%d, want 200", r.StatusCode)
	}

	r = doReq(http.MethodPost, "/api/rules/"+created.ID+"/approve", "admin-secret", `{"decided_by":"owner"}`)
	r.Body.Close()
	if r.StatusCode != http.StatusOK {
		t.Fatalf("admin approve status=%d, want 200", r.StatusCode)
	}

	// Pull-pack rejects ungrounded candidate and queues grounded candidate as 'candidate'.
	r = doReq(http.MethodPost, "/api/v1/repos/sundering/pull-pack", "admin-secret", `{
		"dependency": "MessagePack@2.5.140",
		"candidates": [
			{"title":"Ungrounded","pattern":"foo","message":"bad"},
			{"title":"Grounded","kind":"forbidden_pattern","pattern":"MessagePackSerializer\\.Typeless","message":"Avoid typeless","doc_url":"https://github.com/MessagePack-CSharp/MessagePack-CSharp","positive_snippet":"MessagePackSerializer.Typeless.Deserialize(b)","negative_snippet":"MessagePackSerializer.Deserialize<Foo>(b)"}
		]
	}`)
	var pp struct {
		Queued   []RuleRecord `json:"queued"`
		Rejected []string     `json:"rejected"`
	}
	_ = json.NewDecoder(r.Body).Decode(&pp)
	r.Body.Close()
	if len(pp.Queued) != 1 || len(pp.Rejected) != 1 || pp.Queued[0].Status != "candidate" {
		t.Fatalf("unexpected pull-pack result: %+v", pp)
	}

	// 5. Agent fetches HMAC-signed policy bundle & verifies integrity offline.
	repoDir := t.TempDir()
	pol, err := agentClient.SyncLocalPolicy(repoDir, "sundering")
	if err != nil {
		t.Fatalf("SyncLocalPolicy: %v", err)
	}
	if pol.Signature == "" {
		t.Fatal("expected non-empty HMAC signature on policy bundle")
	}
	if err := VerifyPolicy(*pol, "hmac-secret-key"); err != nil {
		t.Fatalf("VerifyPolicy failed: %v", err)
	}

	// Tampering with the cached policy fails VerifyPolicy!
	tampered := *pol
	tampered.AnalyzerOverrides["cycles"] = pol.AnalyzerOverrides["cycles"]
	tampered.Repo = "tampered"
	if err := VerifyPolicy(tampered, "hmac-secret-key"); err == nil {
		t.Fatal("expected VerifyPolicy to reject tampered policy")
	}

	// 6. Legacy compatibility: FetchRuleBundle still works.
	bundle, err := agentClient.FetchRuleBundle("game")
	if err != nil || len(bundle.Rules) != 1 {
		t.Fatalf("FetchRuleBundle: err=%v rules=%+v", err, bundle)
	}

	// 7. Matrix endpoint returns built-in analyzers + overrides.
	r = doReq(http.MethodGet, "/api/v1/repos/sundering/matrix", "admin-secret", "")
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(r.Body)
	r.Body.Close()
	if r.StatusCode != http.StatusOK || !strings.Contains(buf.String(), "cycles") {
		t.Fatalf("matrix endpoint failed: status=%d body=%s", r.StatusCode, buf.String())
	}

	// 8. Web UI auth status, HMAC cookie sign-in (never raw token), 403 on agent login, and sign-out.
	r = doReq(http.MethodGet, "/api/v1/auth/status", "", "")
	r.Body.Close()
	if r.StatusCode != http.StatusOK {
		t.Fatalf("auth status failed: %d", r.StatusCode)
	}
	r = doReq(http.MethodPost, "/api/v1/auth/login", "", `{"token":"agent-secret"}`)
	r.Body.Close()
	if r.StatusCode != http.StatusForbidden {
		t.Fatalf("agent login status=%d, want 403", r.StatusCode)
	}
	r = doReq(http.MethodPost, "/api/v1/auth/login", "", `{"token":"admin-secret"}`)
	cookies := r.Cookies()
	r.Body.Close()
	if r.StatusCode != http.StatusOK || len(cookies) != 1 || cookies[0].Value == "admin-secret" || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("unexpected admin login cookie: status=%d cookies=%+v", r.StatusCode, cookies)
	}
}

// TestMatrixRowsMatchFindingsAndStack: each analyzer row carries the
// findings it emitted even when the code differs from its id (god-hubs emits
// AUDIT-HUBS), every analyzer row has a plain-language summary, and only
// rule packs for the repo's stack are listed.
func TestMatrixRowsMatchFindingsAndStack(t *testing.T) {
	store, err := OpenStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ts := httptest.NewServer(New(Config{Store: store, Version: "test"}))
	defer ts.Close()
	if err := NewClient(ts.URL, "").PushSnapshot(SnapshotRequest{
		Name:      "svc",
		StackTags: []string{"base", "lang:go"},
		Findings: []RepoFinding{
			{Code: "AUDIT-HUBS", Severity: "warning", Path: "store", Message: "hub"},
			{Code: "AUDIT-DEAD", Severity: "warning", Path: "old", Message: "dead"},
			{Code: "AUDIT-CYCLES", Severity: "error", Path: "a", Message: "cycle"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get(ts.URL + "/api/v1/repos/svc/matrix")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var m struct {
		Rows []struct {
			ID       string        `json:"id"`
			Kind     string        `json:"kind"`
			Summary  string        `json:"summary"`
			Findings []RepoFinding `json:"findings"`
		} `json:"rows"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&m); err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, r := range m.Rows {
		got[r.ID] = len(r.Findings)
		if r.Summary == "" {
			t.Errorf("row %s has no summary", r.ID)
		}
		if strings.HasPrefix(r.ID, "godot4-cs:") || strings.HasPrefix(r.ID, "bevy-rs:") {
			t.Errorf("row %s is for another stack", r.ID)
		}
	}
	for id, want := range map[string]int{"god-hubs": 1, "dead-code": 1, "cycles": 1, "layers": 0} {
		if got[id] != want {
			t.Errorf("%s: %d findings, want %d", id, got[id], want)
		}
	}
	if _, ok := got["base:hardcoded-ip"]; !ok {
		t.Errorf("base rules missing from the matrix")
	}
}

// TestDeleteRepoAdminOnly: removing a repository needs the admin token and
// clears it from the list.
func TestDeleteRepoAdminOnly(t *testing.T) {
	store, err := OpenStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ts := httptest.NewServer(New(Config{Store: store, AdminToken: "adm", AgentToken: "agt", Version: "test"}))
	defer ts.Close()
	if err := NewClient(ts.URL, "agt").PushSnapshot(SnapshotRequest{Name: "stale",
		Findings: []RepoFinding{{Code: "AUDIT-DEAD", Severity: "warning", Message: "x"}}}); err != nil {
		t.Fatal(err)
	}
	del := func(tok, name string) int {
		req, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/v1/repos/"+name, nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		return r.StatusCode
	}
	if c := del("agt", "stale"); c != http.StatusForbidden {
		t.Errorf("agent delete status=%d, want 403", c)
	}
	if c := del("adm", "stale"); c != http.StatusOK {
		t.Errorf("admin delete status=%d, want 200", c)
	}
	if c := del("adm", "stale"); c != http.StatusNotFound {
		t.Errorf("second delete status=%d, want 404", c)
	}
	if fs, _ := store.ListFindings("stale", ""); len(fs) != 0 {
		t.Errorf("findings left after delete: %+v", fs)
	}
	if rs, _ := store.ListRepos(); len(rs) != 0 {
		t.Errorf("repos left after delete: %+v", rs)
	}
}
