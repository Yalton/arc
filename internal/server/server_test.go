package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestServer_LifecycleAuthAndRuleQueue(t *testing.T) {
	store, err := OpenStore(":memory:")
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	defer store.Close()

	srv := New(Config{Store: store, Token: "secret-tok", Version: "test"})
	ts := httptest.NewServer(srv)
	defer ts.Close()

	// 1. /healthz is open without auth.
	resp, err := http.Get(ts.URL + "/healthz")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz failed: %v, status=%v", err, resp)
	}
	resp.Body.Close()

	// 2. /api/repos rejects missing bearer token.
	resp, err = http.Get(ts.URL + "/api/repos")
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %v / %v", err, resp.StatusCode)
	}
	resp.Body.Close()

	// 3. Push snapshot via Client with bearer token.
	client := NewClient(ts.URL, "secret-tok")
	err = client.PushSnapshot(SnapshotRequest{
		Name:         "demo-game",
		ProjectType:  "game",
		Summary:      "Demo game repo",
		HealthScore:  92,
		LikeC4Source: "specification { element component }\nmodel { component combat }\n",
		Findings: []RepoFinding{
			{Code: "AUDIT-HUBS", Severity: "warning", Path: "src/core", Message: "high fan-in"},
		},
	})
	if err != nil {
		t.Fatalf("PushSnapshot: %v", err)
	}

	// 4. Propose a candidate rule -> should NOT appear in approved bundle until approved.
	body := `{"title":"No hardcoded LAN IPs","kind":"regex","pattern":"192\\.168\\.[0-9]+\\.[0-9]+","message":"Use config instead of hardcoded IP","project_types":["game"]}`
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/rules", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer secret-tok")
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/rules failed: %v status=%v", err, resp.StatusCode)
	}
	var created RuleRecord
	_ = json.NewDecoder(resp.Body).Decode(&created)
	resp.Body.Close()
	if created.Status != "candidate" {
		t.Fatalf("expected candidate status, got %q", created.Status)
	}

	bundle, err := client.FetchRuleBundle("game")
	if err != nil {
		t.Fatalf("FetchRuleBundle: %v", err)
	}
	if len(bundle.Rules) != 0 {
		t.Fatalf("candidate rule must not appear in approved bundle: %+v", bundle.Rules)
	}

	// 5. Approve rule -> now appears in bundle and syncs to local cache.
	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/api/rules/"+created.ID+"/approve", bytes.NewBufferString(`{"decided_by":"owner"}`))
	req.Header.Set("Authorization", "Bearer secret-tok")
	resp, err = http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("approve failed: %v status=%v", err, resp.StatusCode)
	}
	resp.Body.Close()

	repoDir := t.TempDir()
	synced, err := client.SyncLocalCache(repoDir, "game")
	if err != nil {
		t.Fatalf("SyncLocalCache: %v", err)
	}
	if len(synced.Rules) != 1 || synced.Rules[0].ID != created.ID {
		t.Fatalf("expected 1 approved rule, got %+v", synced.Rules)
	}

	cached, err := LoadCachedRuleBundle(repoDir)
	if err != nil || cached == nil || len(cached.Rules) != 1 {
		t.Fatalf("LoadCachedRuleBundle: %v, %+v", err, cached)
	}

	// 6. Embed endpoint returns LikeC4 view HTML.
	req, _ = http.NewRequest(http.MethodGet, ts.URL+"/api/repos/demo-game/embed", nil)
	req.Header.Set("Authorization", "Bearer secret-tok")
	resp, err = http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("embed failed: %v status=%v", err, resp.StatusCode)
	}
	resp.Body.Close()
}
