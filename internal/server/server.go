package server

import (
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"html"
	"io"
	"net/http"
	"regexp"
	"strings"

	"github.com/Yalton/arc/internal/analyzer"
	"github.com/Yalton/arc/internal/rules"
)

//go:embed ui.html
var uiHTML []byte

// Config configures the HTTP server for 'arc serve'.
type Config struct {
	Store         *Store
	MCPHandler    http.Handler
	Token         string // legacy single bearer token (treated as AdminToken if AdminToken empty)
	AdminToken    string // ARC_ADMIN_TOKEN: exclusive authority for rule toggles/baselines/approvals
	AgentToken    string // ARC_AGENT_TOKEN: strictly read policy, push snapshot, propose rule (403 on mutations)
	SigningSecret string // ARC_SIGNING_SECRET: HMAC-SHA256 key for .arch/cache/policy.json
	Version       string
}

// Server serves Arc's Web UI, REST API, embeddable architecture views, and MCP endpoint.
type Server struct {
	cfg Config
	mux *http.ServeMux
}

// New constructs a Server ready to mount on net/http.
func New(cfg Config) *Server {
	if cfg.Version == "" {
		cfg.Version = "dev"
	}
	s := &Server{cfg: cfg, mux: http.NewServeMux()}
	s.routes()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

func (s *Server) signingSecret() string {
	if s.cfg.SigningSecret != "" {
		return s.cfg.SigningSecret
	}
	return s.effectiveAdminToken()
}

func (s *Server) routes() {
	s.mux.HandleFunc("/healthz", s.handleHealthz)
	s.mux.HandleFunc("/", s.handleUI)
	s.mux.HandleFunc("/api/v1/auth/status", s.handleAuthStatus)
	s.mux.HandleFunc("/api/v1/auth/login", s.handleAdminLogin)
	s.mux.HandleFunc("/api/v1/auth/logout", s.handleAdminLogout)
	if s.cfg.MCPHandler != nil {
		s.mux.Handle("/mcp", s.requireAgentOrAdmin(s.cfg.MCPHandler))
	}

	// Legacy & v1 repo endpoints
	s.mux.Handle("/api/repos", s.requireAgentOrAdmin(http.HandlerFunc(s.handleRepos)))
	s.mux.Handle("/api/repos/", http.HandlerFunc(s.handleRepoSub))
	s.mux.Handle("/api/v1/repos/", http.HandlerFunc(s.handleRepoSub))

	// Rules & bundle endpoints
	s.mux.Handle("/api/rules", s.requireAgentOrAdmin(http.HandlerFunc(s.handleRules)))
	s.mux.Handle("/api/v1/rules/propose", s.requireAgentOrAdmin(http.HandlerFunc(s.handleProposeRule)))
	s.mux.Handle("/api/rules/", s.requireAdmin(http.HandlerFunc(s.handleRuleSub)))
	s.mux.Handle("/api/v1/rules/", s.requireAdmin(http.HandlerFunc(s.handleRuleSub)))
	s.mux.Handle("/api/bundle", s.requireAgentOrAdmin(http.HandlerFunc(s.handleBundle)))
}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	authRequired := s.effectiveAdminToken() != "" || s.cfg.AgentToken != ""
	writeJSON(w, http.StatusOK, map[string]any{
		"role":          string(s.resolveRole(r)),
		"auth_required": authRequired,
	})
}

func (s *Server) handleAdminLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Token string `json:"token"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body)
	tok := strings.TrimSpace(body.Token)
	want := s.effectiveAdminToken()
	if want == "" {
		if s.cfg.AgentToken != "" {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "ARC_ADMIN_TOKEN is not configured"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "role": "admin"})
		return
	}
	if subtle.ConstantTimeCompare([]byte(tok), []byte(want)) != 1 {
		if s.cfg.AgentToken != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(s.cfg.AgentToken)) == 1 {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden: agent tokens cannot sign into admin UI"})
			return
		}
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid admin token"})
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     adminCookieName,
		Value:    adminSessionCookieValue(want),
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   86400 * 7,
	})
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "role": "admin"})
}

func (s *Server) handleAdminLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     adminCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   -1,
	})
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "version": s.cfg.Version})
}

func (s *Server) handleUI(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(uiHTML)
}

func (s *Server) handleRepos(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	repos, err := s.cfg.Store.ListRepos()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"repos": repos})
}

func (s *Server) handleRepoSub(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/v1/repos/")
	rest = strings.TrimPrefix(rest, "/api/repos/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		http.NotFound(w, r)
		return
	}
	name := parts[0]
	action := ""
	if len(parts) > 1 {
		action = parts[1]
	}

	// Removing a repository (a stale or renamed entry) is admin-only.
	if action == "" && r.Method == http.MethodDelete {
		s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			s.handleDeleteRepo(w, name)
		})).ServeHTTP(w, r)
		return
	}

	// Admin-only mutations on repo governance:
	if h := s.repoAdminHandler(name, action, parts); h != nil {
		s.requireAdmin(h).ServeHTTP(w, r)
		return
	}

	// Agent-or-Admin endpoints:
	s.requireAgentOrAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.dispatchRepoAgentAction(w, r, name, action)
	})).ServeHTTP(w, r)
}

// handleDeleteRepo removes a repository and everything stored for it. A repo
// that syncs again reappears.
func (s *Server) handleDeleteRepo(w http.ResponseWriter, name string) {
	found, err := s.cfg.Store.DeleteRepo(name)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if !found {
		http.Error(w, "repository not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"deleted": name})
}

// repoAdminHandler returns the admin-only handler for a repo sub-route, or nil if the action is not admin-only.
func (s *Server) repoAdminHandler(name, action string, parts []string) http.Handler {
	switch action {
	case "rules":
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			s.handleRepoRuleOverride(w, r, name, parts)
		})
	case "baseline":
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			s.handleRepoBaseline(w, r, name)
		})
	case "pull-pack":
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			s.handlePullPack(w, r, name)
		})
	}
	return nil
}

// dispatchRepoAgentAction routes the agent-or-admin repo sub-routes.
func (s *Server) dispatchRepoAgentAction(w http.ResponseWriter, r *http.Request, name, action string) {
	switch action {
	case "":
		s.handleRepoGet(w, r, name)
	case "policy":
		s.handleRepoPolicy(w, r, name)
	case "matrix":
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		s.handleRepoMatrix(w, name)
	case "snapshot":
		s.handleRepoSnapshot(w, r, name)
	case "findings":
		s.handleRepoFindings(w, r, name)
	case "embed":
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		s.handleEmbed(w, name)
	case "graph":
		s.handleRepoGraph(w, r, name)
	default:
		http.NotFound(w, r)
	}
}

// handleRepoRuleOverride sets a per-repo rule override (PUT/POST .../rules/{rule_id}).
func (s *Server) handleRepoRuleOverride(w http.ResponseWriter, r *http.Request, name string, parts []string) {
	if r.Method != http.MethodPut && r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if len(parts) < 3 || parts[2] == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "rule_id required"})
		return
	}
	var req RepoRuleOverride
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json: " + err.Error()})
		return
	}
	req.Repo = name
	req.RuleID = parts[2]
	if err := s.cfg.Store.SetRepoRuleOverride(req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "override": req})
}

// handleRepoBaseline stores a repo baseline (POST .../baseline), snapshotting current findings when the body is empty.
func (s *Server) handleRepoBaseline(w http.ResponseWriter, r *http.Request, name string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	raw := strings.TrimSpace(string(body))
	if raw == "" {
		// Snapshot current findings into baseline metadata.
		fs, _ := s.cfg.Store.ListFindings(name, "")
		b, _ := json.Marshal(map[string]any{"baselined_findings": len(fs), "findings": fs})
		raw = string(b)
	}
	if err := s.cfg.Store.SetRepoBaseline(name, raw); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "repo": name})
}

// handleRepoGet returns the repo record (GET /repos/{name}).
func (s *Server) handleRepoGet(w http.ResponseWriter, r *http.Request, name string) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	repo, err := s.cfg.Store.GetRepo(name)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if repo == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "repo not found"})
		return
	}
	writeJSON(w, http.StatusOK, repo)
}

// handleRepoPolicy returns the signed repo policy (GET .../policy).
func (s *Server) handleRepoPolicy(w http.ResponseWriter, r *http.Request, name string) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	pol, err := s.cfg.Store.BuildRepoPolicy(name)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if err := SignPolicy(pol, s.signingSecret()); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, pol)
}

// handleRepoSnapshot upserts a repo record and replaces its findings (POST .../snapshot).
func (s *Server) handleRepoSnapshot(w http.ResponseWriter, r *http.Request, name string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	var req SnapshotRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json: " + err.Error()})
		return
	}
	req.Name = name
	if err := s.cfg.Store.UpsertRepo(RepoRecord{
		Name:         req.Name,
		ProjectType:  req.ProjectType,
		Summary:      req.Summary,
		HealthScore:  req.HealthScore,
		StackTags:    req.StackTags,
		UnmappedDeps: req.UnmappedDeps,
		LikeC4Source: req.LikeC4Source,
		GraphJSON:    req.GraphJSON,
		RegistryJSON: req.RegistryJSON,
	}); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if req.Findings != nil {
		if err := s.cfg.Store.ReplaceFindings(req.Name, req.Findings); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "repo": req.Name})
}

// handleRepoFindings lists a repo's findings, optionally filtered by severity (GET .../findings).
func (s *Server) handleRepoFindings(w http.ResponseWriter, r *http.Request, name string) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	findings, err := s.cfg.Store.ListFindings(name, r.URL.Query().Get("severity"))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"repo": name, "findings": findings})
}

// handleRepoGraph serves the stored graph JSON, or an empty graph when none is stored (GET .../graph).
func (s *Server) handleRepoGraph(w http.ResponseWriter, r *http.Request, name string) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	repo, err := s.cfg.Store.GetRepo(name)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if repo == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "repo not found"})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if repo.GraphJSON == "" {
		_, _ = w.Write([]byte(`{"nodes":[],"edges":[],"findings":[]}`))
		return
	}
	_, _ = w.Write([]byte(repo.GraphJSON))
}

func (s *Server) handleRepoMatrix(w http.ResponseWriter, repoName string) {
	repo, err := s.cfg.Store.GetRepo(repoName)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	overrides, _ := s.cfg.Store.ListRepoRuleOverrides(repoName)
	findings, _ := s.cfg.Store.ListFindings(repoName, "")
	baseline, _ := s.cfg.Store.GetRepoBaseline(repoName)

	type matrixRow struct {
		ID         string             `json:"id"`
		Title      string             `json:"title"`
		Summary    string             `json:"summary,omitempty"`
		Scope      string             `json:"scope"`
		Kind       string             `json:"kind"`
		Mode       string             `json:"mode"`
		Thresholds map[string]float64 `json:"thresholds,omitempty"`
		Findings   []RepoFinding      `json:"findings"`
	}

	findingsByCode := map[string][]RepoFinding{}
	for _, f := range findings {
		findingsByCode[strings.ToLower(f.Code)] = append(findingsByCode[strings.ToLower(f.Code)], f)
	}
	// analyzerFindings returns the findings an analyzer emitted. Codes do not
	// always follow the analyzer id (god-hubs emits AUDIT-HUBS).
	analyzerFindings := func(m analyzer.Meta) []RepoFinding {
		out := []RepoFinding{}
		for _, f := range findings {
			if m.EmitsCode(f.Code) {
				out = append(out, f)
			}
		}
		return out
	}
	active := map[string]bool{}
	if repo != nil {
		for _, t := range repo.StackTags {
			active[strings.ToLower(t)] = true
		}
	}

	var rows []matrixRow
	for _, a := range analyzer.Default.All() {
		m := a.Meta()
		mode := string(m.DefaultMode)
		th := m.DefaultThresholds
		if ov, ok := overrides[m.ID]; ok {
			mode = ov.Mode
			if len(ov.Thresholds) > 0 {
				th = ov.Thresholds
			}
		}
		fs := analyzerFindings(m)
		rows = append(rows, matrixRow{
			ID:         m.ID,
			Title:      m.Title,
			Summary:    m.Summary,
			Scope:      m.Scope,
			Kind:       "builtin_analyzer",
			Mode:       mode,
			Thresholds: th,
			Findings:   fs,
		})
	}
	for _, r := range rules.BuiltInPacks() {
		// Only packs for the repo's stack apply; a Go service is not shown
		// the Godot or Bevy rules.
		if !r.ActiveForTags(active) {
			continue
		}
		mode := r.Mode
		if ov, ok := overrides[r.ID]; ok {
			mode = ov.Mode
		}
		rows = append(rows, matrixRow{
			ID:       r.ID,
			Title:    r.Title,
			Summary:  r.Message,
			Scope:    strings.Join(r.Tags, ", "),
			Kind:     string(r.Kind),
			Mode:     mode,
			Findings: findingsByCode[strings.ToLower(r.ID)],
		})
	}

	var tags, unmapped []string
	if repo != nil {
		tags = repo.StackTags
		unmapped = repo.UnmappedDeps
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"repo":          repoName,
		"stack_tags":    tags,
		"unmapped_deps": unmapped,
		"has_baseline":  baseline != "",
		"rows":          rows,
	})
}

// handlePullPack validates grounded candidate rules for an unmapped dependency
// (requiring a doc URL citation + passing positive/negative test snippet) and
// queues survivors as 'candidate' (never auto-approved).
func (s *Server) handlePullPack(w http.ResponseWriter, r *http.Request, repoName string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Dependency string `json:"dependency"`
		Candidates []struct {
			Title           string `json:"title"`
			Kind            string `json:"kind"`
			Pattern         string `json:"pattern"`
			Message         string `json:"message"`
			DocURL          string `json:"doc_url"`
			PositiveSnippet string `json:"positive_snippet"`
			NegativeSnippet string `json:"negative_snippet"`
		} `json:"candidates"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json: " + err.Error()})
		return
	}
	if strings.TrimSpace(req.Dependency) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "dependency is required"})
		return
	}
	var queued []RuleRecord
	var rejected []string
	for _, c := range req.Candidates {
		if !strings.HasPrefix(c.DocURL, "http://") && !strings.HasPrefix(c.DocURL, "https://") {
			rejected = append(rejected, c.Title+": missing doc_url citation")
			continue
		}
		re, err := regexp.Compile(c.Pattern)
		if err != nil {
			rejected = append(rejected, c.Title+": invalid pattern: "+err.Error())
			continue
		}
		if c.PositiveSnippet == "" || !re.MatchString(c.PositiveSnippet) {
			rejected = append(rejected, c.Title+": positive_snippet did not match pattern")
			continue
		}
		if c.NegativeSnippet != "" && re.MatchString(c.NegativeSnippet) {
			rejected = append(rejected, c.Title+": negative_snippet falsely matched pattern")
			continue
		}
		rec, err := s.cfg.Store.ProposeRule(RuleRecord{
			Title:      c.Title,
			Kind:       c.Kind,
			Pattern:    c.Pattern,
			Message:    c.Message,
			DocURL:     c.DocURL,
			SourceRepo: repoName,
			ProposedBy: "pull-pack:" + req.Dependency,
		})
		if err == nil {
			queued = append(queued, rec)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"dependency": req.Dependency,
		"queued":     queued,
		"rejected":   rejected,
	})
}

func (s *Server) handleEmbed(w http.ResponseWriter, name string) {
	repo, err := s.cfg.Store.GetRepo(name)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if repo == nil {
		http.NotFound(w, nil)
		return
	}
	findings, _ := s.cfg.Store.ListFindings(name, "")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	var b strings.Builder
	b.WriteString("<!DOCTYPE html><html><head><meta charset=\"utf-8\"><title>")
	b.WriteString(html.EscapeString(repo.Name))
	b.WriteString(" — Arc Architecture</title><style>body{margin:0;padding:16px;font-family:system-ui,sans-serif;background:#0f1117;color:#e6ebf5}pre{background:#181c25;border:1px solid #282e3d;padding:12px;border-radius:8px;overflow:auto;font-size:12px;white-space:pre-wrap;word-break:break-word}.meta{color:#8b95ab;font-size:13px;margin-bottom:12px}</style></head><body>")
	b.WriteString("<h2>" + html.EscapeString(repo.Name) + "</h2>")
	b.WriteString(`<div class="meta">Type: ` + html.EscapeString(repo.ProjectType) + ` &middot; Health: ` + html.EscapeString(itoa(repo.HealthScore)) + ` &middot; Findings: ` + html.EscapeString(itoa(len(findings))) + `</div>`)
	b.WriteString("<pre>" + html.EscapeString(repo.LikeC4Source) + "</pre>")
	b.WriteString("</body></html>")
	_, _ = w.Write([]byte(b.String()))
}

func (s *Server) handleProposeRule(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	var req RuleRecord
	if err := json.Unmarshal(body, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json: " + err.Error()})
		return
	}
	created, err := s.cfg.Store.ProposeRule(req)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleRules(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		status := r.URL.Query().Get("status")
		pt := r.URL.Query().Get("project_type")
		rulesList, err := s.cfg.Store.ListRules(status, pt)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"rules": rulesList})
	case http.MethodPost:
		s.handleProposeRule(w, r)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleRuleSub(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/api/v1/rules/")
	rest = strings.TrimPrefix(rest, "/api/rules/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) != 2 {
		http.NotFound(w, r)
		return
	}
	id, action := parts[0], parts[1]
	status := ""
	switch action {
	case "approve":
		status = "approved"
	case "reject":
		status = "rejected"
	default:
		http.NotFound(w, r)
		return
	}
	var payload struct {
		DecidedBy string `json:"decided_by"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&payload)
	if payload.DecidedBy == "" {
		payload.DecidedBy = "human"
	}
	updated, err := s.cfg.Store.DecideRule(id, status, payload.DecidedBy)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if updated == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "rule not found"})
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleBundle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	bundle, err := s.cfg.Store.ApprovedRuleBundle(r.URL.Query().Get("project_type"))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, bundle)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}
