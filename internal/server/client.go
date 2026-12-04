package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/Yalton/arc/internal/gitx"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// BundleCachePath is where local clients cache the approved rule bundle so
// <1s hook and gate checks work offline without network I/O: in arc's cache
// directory (gitx.CacheDir).
func BundleCachePath(root string) string {
	return filepath.Join(gitx.CacheDir(root), "rules-bundle.json")
}

// SnapshotRequest is the payload pushed to POST /api/repos/{name}/snapshot.
type SnapshotRequest struct {
	Name         string        `json:"name"`
	ProjectType  string        `json:"project_type,omitempty"`
	Summary      string        `json:"summary,omitempty"`
	HealthScore  int           `json:"health_score"`
	StackTags    []string      `json:"stack_tags,omitempty"`
	UnmappedDeps []string      `json:"unmapped_deps,omitempty"`
	LikeC4Source string        `json:"likec4_source,omitempty"`
	GraphJSON    string        `json:"graph_json,omitempty"`
	RegistryJSON string        `json:"registry_json,omitempty"`
	Findings     []RepoFinding `json:"findings,omitempty"`
}

// Client talks to a remote or local 'arc serve' daemon over HTTP.
type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

// EnvOrFileSetting reads key from the process environment first, falling back
// to ~/.config/arc/tokens.env (skipping ~/.config fallback when ARC_NO_USER_CONFIG=1
// in isolated tests).
func EnvOrFileSetting(key string) string {
	if v, ok := os.LookupEnv(key); ok {
		return strings.TrimSpace(v)
	}
	if os.Getenv("ARC_NO_USER_CONFIG") == "1" {
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(home, ".config", "arc", "tokens.env"))
	if err != nil {
		return ""
	}
	found := ""
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, val, ok := strings.Cut(line, "=")
		if ok && strings.TrimSpace(k) == key {
			found = strings.TrimSpace(val)
		}
	}
	return found
}

// SigningSecretFromEnv returns ARC_SIGNING_SECRET from env or ~/.config/arc/tokens.env.
func SigningSecretFromEnv() string {
	return EnvOrFileSetting("ARC_SIGNING_SECRET")
}

// NewClientFromEnv returns a Client configured from ARC_SERVER_URL and
// ARC_AGENT_TOKEN / ARC_SERVER_TOKEN (env or ~/.config/arc/tokens.env), or nil
// if ARC_SERVER_URL is unset.
func NewClientFromEnv() *Client {
	u := EnvOrFileSetting("ARC_SERVER_URL")
	if u == "" {
		return nil
	}
	tok := EnvOrFileSetting("ARC_AGENT_TOKEN")
	if tok == "" {
		tok = EnvOrFileSetting("ARC_SERVER_TOKEN")
	}
	return NewClient(u, tok)
}

// FetchPolicy downloads the HMAC-signed PolicyBundle for repo.
func (c *Client) FetchPolicy(repo string) (*PolicyBundle, error) {
	endpoint := c.BaseURL + "/api/v1/repos/" + url.PathEscape(repo) + "/policy"
	req, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return nil, fmt.Errorf("arc server policy returned %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var b PolicyBundle
	if err := json.NewDecoder(resp.Body).Decode(&b); err != nil {
		return nil, fmt.Errorf("decode policy: %w", err)
	}
	return &b, nil
}

// SyncLocalPolicy fetches the signed PolicyBundle and writes it atomically to
// the repo's cache directory.
func (c *Client) SyncLocalPolicy(root, repo string) (*PolicyBundle, error) {
	b, err := c.FetchPolicy(repo)
	if err != nil {
		return nil, err
	}
	if err := WriteCachedPolicy(root, *b); err != nil {
		return nil, err
	}
	return b, nil
}

// NewClient returns a Client for baseURL with optional bearer token.
func NewClient(baseURL, token string) *Client {
	return &Client{
		BaseURL: strings.TrimRight(baseURL, "/"),
		Token:   token,
		HTTP:    &http.Client{Timeout: 5 * time.Second},
	}
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 5 * time.Second}
}

// FetchRuleBundle downloads the approved rule bundle for projectType.
func (c *Client) FetchRuleBundle(projectType string) (*RuleBundle, error) {
	endpoint := c.BaseURL + "/api/bundle"
	if projectType != "" {
		endpoint += "?project_type=" + url.QueryEscape(projectType)
	}
	req, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return nil, fmt.Errorf("arc server returned %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var bundle RuleBundle
	if err := json.NewDecoder(resp.Body).Decode(&bundle); err != nil {
		return nil, fmt.Errorf("decode rule bundle: %w", err)
	}
	return &bundle, nil
}

// PushSnapshot uploads a repository's architecture snapshot and audit findings.
func (c *Client) PushSnapshot(snap SnapshotRequest) error {
	data, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	endpoint := c.BaseURL + "/api/repos/" + url.PathEscape(snap.Name) + "/snapshot"
	req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("arc server snapshot failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

// SyncLocalCache fetches the approved rule bundle and writes it atomically to
// <root>/.arch/cache/rules-bundle.json.
func (c *Client) SyncLocalCache(root, projectType string) (*RuleBundle, error) {
	bundle, err := c.FetchRuleBundle(projectType)
	if err != nil {
		return nil, err
	}
	if err := WriteCachedRuleBundle(root, *bundle); err != nil {
		return nil, err
	}
	return bundle, nil
}

// WriteCachedRuleBundle persists bundle atomically to the repo's local cache.
func WriteCachedRuleBundle(root string, bundle RuleBundle) error {
	p := BundleCachePath(root)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(bundle, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		return err
	}
	gitx.RemoveLegacyCache(root)
	return nil
}

// LoadCachedRuleBundle reads the local offline rule bundle cache, returning
// (nil, nil) if no cache file exists.
func LoadCachedRuleBundle(root string) (*RuleBundle, error) {
	p := BundleCachePath(root)
	data, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var bundle RuleBundle
	if err := json.Unmarshal(data, &bundle); err != nil {
		return nil, err
	}
	return &bundle, nil
}
