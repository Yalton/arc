package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/Yalton/arc/internal/gitx"
	"os"
	"path/filepath"
	"time"

	"github.com/Yalton/arc/internal/analyzer"
)

// PolicyCacheRelPath is where local clients cache the HMAC-signed repo policy
// bundle so <1s offline gate and hook checks verify integrity without network.
func PolicyCachePath(root string) string {
	return filepath.Join(gitx.CacheDir(root), "policy.json")
}

// PolicyBundle is the HMAC-signed per-repo governance policy exported by
// GET /api/v1/repos/{repo}/policy.
type PolicyBundle struct {
	Version           int                            `json:"version"`
	Repo              string                         `json:"repo"`
	GeneratedAt       string                         `json:"generated_at"`
	StackTags         []string                       `json:"stack_tags,omitempty"`
	AnalyzerOverrides map[string]analyzer.RuleConfig `json:"analyzer_overrides,omitempty"`
	Rules             []RuleRecord                   `json:"rules,omitempty"`
	BaselineJSON      string                         `json:"baseline_json,omitempty"`
	Signature         string                         `json:"signature,omitempty"`
}

// SignPolicy computes and attaches an HMAC-SHA256 signature over b's canonical
// JSON payload (with Signature cleared). Empty secret leaves Signature empty.
func SignPolicy(b *PolicyBundle, secret string) error {
	if b == nil || secret == "" {
		return nil
	}
	if b.Version == 0 {
		b.Version = 1
	}
	if b.GeneratedAt == "" {
		b.GeneratedAt = time.Now().UTC().Format(time.RFC3339)
	}
	sig, err := computePolicyHMAC(*b, secret)
	if err != nil {
		return err
	}
	b.Signature = sig
	return nil
}

// VerifyPolicy checks b.Signature against secret. Returns nil when secret is
// empty (unsigned localhost mode) or when the signature matches.
func VerifyPolicy(b PolicyBundle, secret string) error {
	if secret == "" {
		return nil
	}
	if b.Signature == "" {
		return errors.New("policy bundle is missing HMAC signature")
	}
	want, err := computePolicyHMAC(b, secret)
	if err != nil {
		return err
	}
	if !hmac.Equal([]byte(b.Signature), []byte(want)) {
		return errors.New("policy bundle HMAC signature mismatch (possible local cache tampering)")
	}
	return nil
}

func computePolicyHMAC(b PolicyBundle, secret string) (string, error) {
	b.Signature = ""
	payload, err := json.Marshal(b)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(payload)
	return hex.EncodeToString(mac.Sum(nil)), nil
}

// WriteCachedPolicy writes b atomically to PolicyCachePath(root) and removes
// the cache files older arc versions left in .arch/cache.
func WriteCachedPolicy(root string, b PolicyBundle) error {
	p := PolicyCachePath(root)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(b, "", "  ")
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

// LoadCachedPolicy reads PolicyCachePath(root) and verifies its HMAC
// signature when secret is non-empty. Returns (nil, nil) if no cache exists.
func LoadCachedPolicy(root, secret string) (*PolicyBundle, error) {
	p := PolicyCachePath(root)
	data, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var b PolicyBundle
	if err := json.Unmarshal(data, &b); err != nil {
		return nil, err
	}
	if err := VerifyPolicy(b, secret); err != nil {
		return nil, err
	}
	return &b, nil
}
