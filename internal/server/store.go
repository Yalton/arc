// Package server implements 'arc serve': the single-binary HTTP server,
// SQLite store, embedded Web UI, and local rule-bundle cache client.
package server

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/Yalton/arc/internal/analyzer"
)

// RepoRecord stores a registered repository's latest architecture snapshot.
type RepoRecord struct {
	Name         string   `json:"name"`
	ProjectType  string   `json:"project_type,omitempty"`
	Summary      string   `json:"summary,omitempty"`
	HealthScore  int      `json:"health_score"`
	StackTags    []string `json:"stack_tags,omitempty"`
	UnmappedDeps []string `json:"unmapped_deps,omitempty"`
	LikeC4Source string   `json:"likec4_source,omitempty"`
	GraphJSON    string   `json:"graph_json,omitempty"`
	RegistryJSON string   `json:"registry_json,omitempty"`
	UpdatedAt    string   `json:"updated_at"`
	FindingCount int      `json:"finding_count,omitempty"`
}

// RepoRuleOverride stores a per-repo mode/threshold override set by Admin.
type RepoRuleOverride struct {
	Repo       string             `json:"repo"`
	RuleID     string             `json:"rule_id"`
	Mode       string             `json:"mode"` // "block", "warn", "off"
	Thresholds map[string]float64 `json:"thresholds,omitempty"`
	Reason     string             `json:"reason,omitempty"`
	UpdatedAt  string             `json:"updated_at"`
}

// RepoFinding is one persisted architecture/audit/gate finding for a repo.
type RepoFinding struct {
	ID        int64  `json:"id,omitempty"`
	Repo      string `json:"repo"`
	Code      string `json:"code"`
	Severity  string `json:"severity"`
	Path      string `json:"path,omitempty"`
	Line      int    `json:"line,omitempty"`
	Message   string `json:"message"`
	CreatedAt string `json:"created_at,omitempty"`
}

// RuleRecord is a candidate, approved, or rejected engineering standard rule.
type RuleRecord struct {
	ID           string   `json:"id"`
	Title        string   `json:"title"`
	ProjectTypes []string `json:"project_types,omitempty"`
	Kind         string   `json:"kind"` // "regex", "forbidden_pattern", "ast_grep", "linter_cmd", "forbidden_import", "required_pattern", "path"
	Pattern      string   `json:"pattern"`
	FileGlob     string   `json:"file_glob,omitempty"`
	AllowedIn    []string `json:"allowed_in,omitempty"`
	Language     string   `json:"language,omitempty"`
	Command      []string `json:"command,omitempty"`
	FromGlob     string   `json:"from_glob,omitempty"`
	DenyGlob     string   `json:"deny_glob,omitempty"`
	DocURL       string   `json:"doc_url,omitempty"`
	Message      string   `json:"message"`
	Severity     string   `json:"severity"` // "error", "warning"
	Status       string   `json:"status"`   // "candidate", "approved", "rejected"
	ProposedBy   string   `json:"proposed_by,omitempty"`
	SourceRepo   string   `json:"source_repo,omitempty"`
	CreatedAt    string   `json:"created_at"`
	DecidedAt    string   `json:"decided_at,omitempty"`
	DecidedBy    string   `json:"decided_by,omitempty"`
}

// RuleBundle is the cacheable set of approved rules downloaded by local clients
// for offline <1s gate and hook checks.
type RuleBundle struct {
	Version     int          `json:"version"`
	GeneratedAt string       `json:"generated_at"`
	ProjectType string       `json:"project_type,omitempty"`
	Rules       []RuleRecord `json:"rules"`
}

// Store wraps the SQLite database backing 'arc serve'.
type Store struct {
	db *sql.DB
}

// OpenStore opens or creates the SQLite database at dbPath (or ":memory:").
func OpenStore(dbPath string) (*Store, error) {
	if dbPath != ":memory:" && !strings.HasPrefix(dbPath, "file:") {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
			return nil, fmt.Errorf("create db dir: %w", err)
		}
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)
	if dbPath != ":memory:" {
		_, _ = db.Exec(`PRAGMA journal_mode=WAL;`)
	}
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the underlying SQLite connection.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *Store) migrate() error {
	const schema = `
CREATE TABLE IF NOT EXISTS repos (
	name TEXT PRIMARY KEY,
	project_type TEXT NOT NULL DEFAULT '',
	summary TEXT NOT NULL DEFAULT '',
	health_score INTEGER NOT NULL DEFAULT 100,
	likec4_source TEXT NOT NULL DEFAULT '',
	graph_json TEXT NOT NULL DEFAULT '',
	registry_json TEXT NOT NULL DEFAULT '',
	updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS findings (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	repo TEXT NOT NULL,
	code TEXT NOT NULL,
	severity TEXT NOT NULL,
	path TEXT NOT NULL DEFAULT '',
	line INTEGER NOT NULL DEFAULT 0,
	message TEXT NOT NULL,
	created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_findings_repo ON findings(repo);

CREATE TABLE IF NOT EXISTS rules (
	id TEXT PRIMARY KEY,
	title TEXT NOT NULL,
	project_types TEXT NOT NULL DEFAULT '[]',
	kind TEXT NOT NULL,
	pattern TEXT NOT NULL,
	message TEXT NOT NULL,
	severity TEXT NOT NULL DEFAULT 'error',
	status TEXT NOT NULL DEFAULT 'candidate',
	proposed_by TEXT NOT NULL DEFAULT '',
	source_repo TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	decided_at TEXT NOT NULL DEFAULT '',
	decided_by TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS repo_rule_overrides (
	repo TEXT NOT NULL,
	rule_id TEXT NOT NULL,
	mode TEXT NOT NULL,
	thresholds_json TEXT NOT NULL DEFAULT '{}',
	reason TEXT NOT NULL DEFAULT '',
	updated_at TEXT NOT NULL,
	PRIMARY KEY (repo, rule_id)
);

CREATE TABLE IF NOT EXISTS repo_baselines (
	repo TEXT PRIMARY KEY,
	baseline_json TEXT NOT NULL DEFAULT '{}',
	updated_at TEXT NOT NULL
);
`
	if _, err := s.db.Exec(schema); err != nil {
		return err
	}
	// Idempotent column additions for existing databases.
	_, _ = s.db.Exec(`ALTER TABLE repos ADD COLUMN stack_tags_json TEXT NOT NULL DEFAULT '[]'`)
	_, _ = s.db.Exec(`ALTER TABLE repos ADD COLUMN unmapped_deps_json TEXT NOT NULL DEFAULT '[]'`)
	return nil
}

// UpsertRepo inserts or updates a repository snapshot.
func (s *Store) UpsertRepo(r RepoRecord) error {
	if strings.TrimSpace(r.Name) == "" {
		return errors.New("repo name is required")
	}
	if r.UpdatedAt == "" {
		r.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	tagsJSON, _ := json.Marshal(r.StackTags)
	unmappedJSON, _ := json.Marshal(r.UnmappedDeps)
	_, err := s.db.Exec(`
INSERT INTO repos (name, project_type, summary, health_score, stack_tags_json, unmapped_deps_json, likec4_source, graph_json, registry_json, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(name) DO UPDATE SET
	project_type = excluded.project_type,
	summary = excluded.summary,
	health_score = excluded.health_score,
	stack_tags_json = excluded.stack_tags_json,
	unmapped_deps_json = excluded.unmapped_deps_json,
	likec4_source = excluded.likec4_source,
	graph_json = excluded.graph_json,
	registry_json = excluded.registry_json,
	updated_at = excluded.updated_at
`, r.Name, r.ProjectType, r.Summary, r.HealthScore, string(tagsJSON), string(unmappedJSON), r.LikeC4Source, r.GraphJSON, r.RegistryJSON, r.UpdatedAt)
	return err
}

// GetRepo returns a single repo snapshot, or nil if not found.
func (s *Store) GetRepo(name string) (*RepoRecord, error) {
	var r RepoRecord
	var tagsJSON, unmappedJSON string
	err := s.db.QueryRow(`
SELECT r.name, r.project_type, r.summary, r.health_score, r.stack_tags_json, r.unmapped_deps_json, r.likec4_source, r.graph_json, r.registry_json, r.updated_at,
       (SELECT COUNT(*) FROM findings f WHERE f.repo = r.name)
FROM repos r WHERE r.name = ?`, name).Scan(
		&r.Name, &r.ProjectType, &r.Summary, &r.HealthScore, &tagsJSON, &unmappedJSON,
		&r.LikeC4Source, &r.GraphJSON, &r.RegistryJSON, &r.UpdatedAt, &r.FindingCount,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(tagsJSON), &r.StackTags)
	_ = json.Unmarshal([]byte(unmappedJSON), &r.UnmappedDeps)
	return &r, nil
}

// ListRepos returns all registered repositories ordered by name.
func (s *Store) ListRepos() ([]RepoRecord, error) {
	rows, err := s.db.Query(`
SELECT r.name, r.project_type, r.summary, r.health_score, r.updated_at,
       (SELECT COUNT(*) FROM findings f WHERE f.repo = r.name)
FROM repos r ORDER BY r.name ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RepoRecord{}
	for rows.Next() {
		var r RepoRecord
		if err := rows.Scan(&r.Name, &r.ProjectType, &r.Summary, &r.HealthScore, &r.UpdatedAt, &r.FindingCount); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ReplaceFindings replaces all stored findings for repo atomically.
func (s *Store) ReplaceFindings(repo string, findings []RepoFinding) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM findings WHERE repo = ?`, repo); err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	for _, f := range findings {
		created := f.CreatedAt
		if created == "" {
			created = now
		}
		sev := f.Severity
		if sev == "" {
			sev = "warning"
		}
		if _, err := tx.Exec(`
INSERT INTO findings (repo, code, severity, path, line, message, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?)`, repo, f.Code, sev, f.Path, f.Line, f.Message, created); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// DeleteRepo removes a repository with its findings, rule overrides and
// baseline. It reports whether the repository existed.
func (s *Store) DeleteRepo(name string) (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.Exec(`DELETE FROM repos WHERE name = ?`, name)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	for _, q := range []string{
		`DELETE FROM findings WHERE repo = ?`,
		`DELETE FROM repo_rule_overrides WHERE repo = ?`,
		`DELETE FROM repo_baselines WHERE repo = ?`,
	} {
		if _, err := tx.Exec(q, name); err != nil {
			return false, err
		}
	}
	return n > 0, tx.Commit()
}

// ListFindings returns findings filtered by optional repo and severity.
func (s *Store) ListFindings(repo, severity string) ([]RepoFinding, error) {
	query := `SELECT id, repo, code, severity, path, line, message, created_at FROM findings WHERE 1=1`
	var args []any
	if repo != "" {
		query += ` AND repo = ?`
		args = append(args, repo)
	}
	if severity != "" {
		query += ` AND severity = ?`
		args = append(args, severity)
	}
	query += ` ORDER BY repo ASC, id ASC`
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RepoFinding{}
	for rows.Next() {
		var f RepoFinding
		if err := rows.Scan(&f.ID, &f.Repo, &f.Code, &f.Severity, &f.Path, &f.Line, &f.Message, &f.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// ruleID is the form of a rule id a client may choose. Ids end up in URLs and
// pages, so quotes, markup, spaces and slashes are refused (arc-8il).
var ruleID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)

// ProposeRule inserts a new candidate rule. Candidate rules are never
// auto-approved; they require explicit human approval via DecideRule.
func (s *Store) ProposeRule(r RuleRecord) (RuleRecord, error) {
	if strings.TrimSpace(r.Title) == "" || strings.TrimSpace(r.Pattern) == "" {
		return RuleRecord{}, errors.New("rule title and pattern are required")
	}
	if r.ID == "" {
		r.ID = fmt.Sprintf("rule-%d", time.Now().UTC().UnixNano())
	} else if !ruleID.MatchString(r.ID) {
		return RuleRecord{}, errors.New("rule id may hold only letters, digits, '.', '_' and '-', start with a letter or digit, and be at most 100 characters; leave it out to get one")
	}
	if r.Kind == "" {
		r.Kind = "regex"
	}
	if r.Severity == "" {
		r.Severity = "error"
	}
	// Always force candidate status on proposal so agents cannot self-approve.
	r.Status = "candidate"
	if r.CreatedAt == "" {
		r.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	ptJSON, err := json.Marshal(r.ProjectTypes)
	if err != nil {
		return RuleRecord{}, err
	}
	_, err = s.db.Exec(`
INSERT INTO rules (id, title, project_types, kind, pattern, message, severity, status, proposed_by, source_repo, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.Title, string(ptJSON), r.Kind, r.Pattern, r.Message, r.Severity, r.Status, r.ProposedBy, r.SourceRepo, r.CreatedAt)
	if err != nil {
		return RuleRecord{}, err
	}
	return r, nil
}

// ListRules returns rules filtered by optional status and projectType.
func (s *Store) ListRules(status, projectType string) ([]RuleRecord, error) {
	query := `SELECT id, title, project_types, kind, pattern, message, severity, status, proposed_by, source_repo, created_at, decided_at, decided_by FROM rules WHERE 1=1`
	var args []any
	if status != "" {
		query += ` AND status = ?`
		args = append(args, status)
	}
	query += ` ORDER BY created_at DESC, id ASC`
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RuleRecord{}
	for rows.Next() {
		var r RuleRecord
		var ptJSON string
		if err := rows.Scan(&r.ID, &r.Title, &ptJSON, &r.Kind, &r.Pattern, &r.Message, &r.Severity, &r.Status, &r.ProposedBy, &r.SourceRepo, &r.CreatedAt, &r.DecidedAt, &r.DecidedBy); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(ptJSON), &r.ProjectTypes)
		if projectType != "" && !ruleAppliesTo(r.ProjectTypes, projectType) {
			continue
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// DecideRule approves or rejects a candidate rule.
func (s *Store) DecideRule(id, status, decidedBy string) (*RuleRecord, error) {
	if status != "approved" && status != "rejected" {
		return nil, fmt.Errorf("invalid rule status %q (must be approved or rejected)", status)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	res, err := s.db.Exec(`UPDATE rules SET status = ?, decided_at = ?, decided_by = ? WHERE id = ?`, status, now, decidedBy, id)
	if err != nil {
		return nil, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return nil, nil
	}
	rules, err := s.ListRules("", "")
	if err != nil {
		return nil, err
	}
	for i := range rules {
		if rules[i].ID == id {
			return &rules[i], nil
		}
	}
	return nil, nil
}

// ApprovedRuleBundle returns all approved rules matching projectType (or global
// rules with empty ProjectTypes) for local client caching.
func (s *Store) ApprovedRuleBundle(projectType string) (RuleBundle, error) {
	rules, err := s.ListRules("approved", projectType)
	if err != nil {
		return RuleBundle{}, err
	}
	return RuleBundle{
		Version:     1,
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		ProjectType: projectType,
		Rules:       rules,
	}, nil
}

func ruleAppliesTo(types []string, target string) bool {
	if len(types) == 0 {
		return true // applies to all project types
	}
	for _, t := range types {
		if strings.EqualFold(t, target) || t == "*" {
			return true
		}
	}
	return false
}

// SetRepoRuleOverride stores an Admin per-repo mode/threshold override.
func (s *Store) SetRepoRuleOverride(ov RepoRuleOverride) error {
	if ov.Repo == "" || ov.RuleID == "" {
		return errors.New("repo and rule_id are required")
	}
	switch ov.Mode {
	case "block", "warn", "off":
	default:
		return fmt.Errorf("invalid mode %q (must be block, warn, or off)", ov.Mode)
	}
	if ov.UpdatedAt == "" {
		ov.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	thJSON, _ := json.Marshal(ov.Thresholds)
	_, err := s.db.Exec(`
INSERT INTO repo_rule_overrides (repo, rule_id, mode, thresholds_json, reason, updated_at)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT(repo, rule_id) DO UPDATE SET
	mode = excluded.mode,
	thresholds_json = excluded.thresholds_json,
	reason = excluded.reason,
	updated_at = excluded.updated_at`,
		ov.Repo, ov.RuleID, ov.Mode, string(thJSON), ov.Reason, ov.UpdatedAt)
	return err
}

// ListRepoRuleOverrides returns all per-repo rule overrides keyed by rule_id.
func (s *Store) ListRepoRuleOverrides(repo string) (map[string]RepoRuleOverride, error) {
	rows, err := s.db.Query(`SELECT repo, rule_id, mode, thresholds_json, reason, updated_at FROM repo_rule_overrides WHERE repo = ?`, repo)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]RepoRuleOverride{}
	for rows.Next() {
		var ov RepoRuleOverride
		var thJSON string
		if err := rows.Scan(&ov.Repo, &ov.RuleID, &ov.Mode, &thJSON, &ov.Reason, &ov.UpdatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(thJSON), &ov.Thresholds)
		out[ov.RuleID] = ov
	}
	return out, rows.Err()
}

// SetRepoBaseline stores the Admin-approved baseline JSON for repo.
func (s *Store) SetRepoBaseline(repo, baselineJSON string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.Exec(`
INSERT INTO repo_baselines (repo, baseline_json, updated_at) VALUES (?, ?, ?)
ON CONFLICT(repo) DO UPDATE SET baseline_json = excluded.baseline_json, updated_at = excluded.updated_at`,
		repo, baselineJSON, now)
	return err
}

// GetRepoBaseline returns the stored baseline JSON for repo, or "".
func (s *Store) GetRepoBaseline(repo string) (string, error) {
	var raw string
	err := s.db.QueryRow(`SELECT baseline_json FROM repo_baselines WHERE repo = ?`, repo).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return raw, err
}

// BuildRepoPolicy constructs the PolicyBundle for repo (before HMAC signing).
func (s *Store) BuildRepoPolicy(repoName string) (*PolicyBundle, error) {
	repo, err := s.GetRepo(repoName)
	if err != nil {
		return nil, err
	}
	projectType := ""
	var tags []string
	if repo != nil {
		projectType = repo.ProjectType
		tags = repo.StackTags
	}
	overrides, err := s.ListRepoRuleOverrides(repoName)
	if err != nil {
		return nil, err
	}
	anOverrides := map[string]analyzer.RuleConfig{}
	for id, ov := range overrides {
		anOverrides[id] = analyzer.RuleConfig{
			Mode:       analyzer.Mode(ov.Mode),
			Thresholds: ov.Thresholds,
		}
	}
	approvedRules, err := s.ListRules("approved", projectType)
	if err != nil {
		return nil, err
	}
	baseline, err := s.GetRepoBaseline(repoName)
	if err != nil {
		return nil, err
	}
	return &PolicyBundle{
		Version:           1,
		Repo:              repoName,
		GeneratedAt:       time.Now().UTC().Format(time.RFC3339),
		StackTags:         tags,
		AnalyzerOverrides: anOverrides,
		Rules:             approvedRules,
		BaselineJSON:      baseline,
	}, nil
}
