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
