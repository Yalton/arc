// Package mcp implements Arc's Streamable HTTP and stdio MCP server
// (JSON-RPC 2.0) backed by the server Store. It never invokes an LLM.
package mcp

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/Yalton/arc/internal/registry"
	"github.com/Yalton/arc/internal/server"
)

const protocolVersion = "2025-03-26"

// Handler serves MCP JSON-RPC 2.0 over Streamable HTTP and stdio.
type Handler struct {
	Store   *server.Store
	Version string
}

// NewHandler creates an MCP handler backed by store.
func NewHandler(store *server.Store, version string) *Handler {
	if version == "" {
		version = "dev"
	}
	return &Handler{Store: store, Version: version}
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type toolDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

type toolCallParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

type toolResult struct {
	Content []contentBlock `json:"content"`
	IsError bool           `json:"isError,omitempty"`
}

type contentBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// ServeHTTP handles Streamable HTTP MCP requests on /mcp.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"name":            "arc",
			"version":         h.Version,
			"protocolVersion": protocolVersion,
			"transport":       "streamable-http",
		})
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		http.Error(w, "failed to read body", http.StatusBadRequest)
		return
	}
	resp, ok := h.HandleRaw(body)
	if !ok {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

// ServeStdio reads newline-delimited JSON-RPC requests from r and writes
// responses to w until EOF.
func (h *Handler) ServeStdio(r io.Reader, w io.Writer) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 4<<20)
	enc := json.NewEncoder(w)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		if resp, ok := h.HandleRaw([]byte(line)); ok {
			if err := enc.Encode(resp); err != nil {
				return err
			}
		}
	}
	return scanner.Err()
}

// HandleRaw dispatches one JSON-RPC 2.0 message. ok is false for notifications.
func (h *Handler) HandleRaw(raw []byte) (rpcResponse, bool) {
	var req rpcRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return rpcResponse{
			JSONRPC: "2.0",
			Error:   &rpcError{Code: -32700, Message: "parse error: " + err.Error()},
		}, true
	}
	if strings.HasPrefix(req.Method, "notifications/") {
		return rpcResponse{}, false
	}
	switch req.Method {
	case "initialize":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": protocolVersion,
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "arc", "version": h.Version},
			},
		}, true
	case "ping":
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}}, true
	case "tools/list":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{"tools": toolDefinitions()},
		}, true
	case "tools/call":
		var p toolCallParams
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &rpcError{Code: -32602, Message: "invalid params: " + err.Error()},
			}, true
		}
		res := h.callTool(p.Name, p.Arguments)
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: res}, true
	default:
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: -32601, Message: "method not found: " + req.Method},
		}, true
	}
}

func toolDefinitions() []toolDef {
	return []toolDef{
		{
			Name:        "arc_get_architecture",
			Description: "Get the stored LikeC4 architecture, graph JSON, registry concepts, and health score for a repository (or list all registered repos when repo is omitted).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"repo":   map[string]any{"type": "string", "description": "Repository name (omit to list registered repos)"},
					"format": map[string]any{"type": "string", "enum": []string{"json", "likec4"}, "description": "Output format (default: json)"},
				},
			},
		},
		{
			Name:        "arc_suggest_tile",
			Description: "Suggest allowed_paths and read_only_interfaces for a bead tile contract based on a repository's stored architecture registry.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"repo", "task"},
				"properties": map[string]any{
					"repo":  map[string]any{"type": "string", "description": "Repository name"},
					"task":  map[string]any{"type": "string", "description": "Short description of the bead/task"},
					"paths": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional candidate paths"},
				},
			},
		},
		{
			Name:        "arc_repo_findings",
			Description: "List stored architecture audit and gate findings for a repository or across all repositories.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"repo":     map[string]any{"type": "string", "description": "Optional repository name filter"},
					"severity": map[string]any{"type": "string", "enum": []string{"error", "warning", "info"}, "description": "Optional severity filter"},
				},
			},
		},
		{
			Name:        "arc_get_standards",
			Description: "Get the approved engineering standards rule bundle for a project type.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"project_type": map[string]any{"type": "string", "description": "Project type (e.g. game, web-service, agent-tool, library)"},
				},
			},
		},
		{
			Name:        "arc_propose_rule",
			Description: "Submit a candidate rule to the human approval queue. Candidate rules do not enforce until explicitly approved in the Web UI.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"title", "pattern", "message"},
				"properties": map[string]any{
					"title":         map[string]any{"type": "string", "description": "Short human-readable rule title"},
					"kind":          map[string]any{"type": "string", "enum": []string{"regex", "semgrep", "path", "policy"}, "description": "Rule kind (default: regex)"},
					"pattern":       map[string]any{"type": "string", "description": "Pattern or rule body"},
					"message":       map[string]any{"type": "string", "description": "Actionable violation message"},
					"severity":      map[string]any{"type": "string", "enum": []string{"error", "warning"}, "description": "Severity (default: error)"},
					"project_types": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Target project types (empty = all)"},
					"source_repo":   map[string]any{"type": "string", "description": "Repository where the anti-pattern was observed"},
					"proposed_by":   map[string]any{"type": "string", "description": "Agent or person proposing the rule"},
				},
			},
		},
	}
}

func (h *Handler) callTool(name string, rawArgs json.RawMessage) toolResult {
	switch name {
	case "arc_get_architecture":
		return h.toolGetArchitecture(rawArgs)
	case "arc_suggest_tile":
		return h.toolSuggestTile(rawArgs)
	case "arc_repo_findings":
		return h.toolRepoFindings(rawArgs)
	case "arc_get_standards":
		return h.toolGetStandards(rawArgs)
	case "arc_propose_rule":
		return h.toolProposeRule(rawArgs)
	default:
		return errResult("unknown tool: " + name)
	}
}

func (h *Handler) toolGetArchitecture(rawArgs json.RawMessage) toolResult {
	var args struct {
		Repo   string `json:"repo"`
		Format string `json:"format"`
	}
	_ = json.Unmarshal(rawArgs, &args)
	if args.Repo == "" {
		repos, err := h.Store.ListRepos()
		if err != nil {
			return errResult(err.Error())
		}
		return jsonResult(map[string]any{"repos": repos})
	}
	repo, err := h.Store.GetRepo(args.Repo)
	if err != nil {
		return errResult(err.Error())
	}
	if repo == nil {
		return errResult("repository not found: " + args.Repo)
	}
	if args.Format == "likec4" {
		return textResult(repo.LikeC4Source)
	}
	return jsonResult(repo)
}

func (h *Handler) toolSuggestTile(rawArgs json.RawMessage) toolResult {
	var args struct {
		Repo  string   `json:"repo"`
		Task  string   `json:"task"`
		Paths []string `json:"paths"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return errResult("invalid arguments: " + err.Error())
	}
	if args.Repo == "" {
		return errResult("repo is required")
	}
	repo, err := h.Store.GetRepo(args.Repo)
	if err != nil {
		return errResult(err.Error())
	}
	if repo == nil {
		return errResult("repository not found: " + args.Repo)
	}

	var allowed, readonly []string
	var matchedConcepts []string
	if repo.RegistryJSON != "" {
		var reg registry.Registry
		if err := json.Unmarshal([]byte(repo.RegistryJSON), &reg); err == nil {
			taskLower := strings.ToLower(args.Task)
			for _, c := range reg.Concepts {
				hit := strings.Contains(taskLower, strings.ToLower(c.ID)) ||
					strings.Contains(taskLower, strings.ToLower(c.Name))
				if !hit {
					for _, a := range c.Aliases {
						if len(a) >= 3 && strings.Contains(taskLower, strings.ToLower(a)) {
							hit = true
							break
						}
					}
				}
				if hit {
					matchedConcepts = append(matchedConcepts, c.ID)
					allowed = append(allowed, c.Paths...)
				}
			}
			// Any module paths are locked read-only by default.
			for _, m := range reg.Modules {
				readonly = append(readonly, m.Paths...)
			}
		}
	}
	if len(allowed) == 0 && len(args.Paths) > 0 {
		allowed = append(allowed, args.Paths...)
	}
	return jsonResult(map[string]any{
		"repo":                 args.Repo,
		"matched_concepts":     matchedConcepts,
		"allowed_paths":        allowed,
		"read_only_interfaces": readonly,
	})
}

func (h *Handler) toolRepoFindings(rawArgs json.RawMessage) toolResult {
	var args struct {
		Repo     string `json:"repo"`
		Severity string `json:"severity"`
	}
	_ = json.Unmarshal(rawArgs, &args)
	findings, err := h.Store.ListFindings(args.Repo, args.Severity)
	if err != nil {
		return errResult(err.Error())
	}
	return jsonResult(map[string]any{"count": len(findings), "findings": findings})
}

func (h *Handler) toolGetStandards(rawArgs json.RawMessage) toolResult {
	var args struct {
		ProjectType string `json:"project_type"`
	}
	_ = json.Unmarshal(rawArgs, &args)
	bundle, err := h.Store.ApprovedRuleBundle(args.ProjectType)
	if err != nil {
		return errResult(err.Error())
	}
	return jsonResult(bundle)
}

func (h *Handler) toolProposeRule(rawArgs json.RawMessage) toolResult {
	var args server.RuleRecord
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return errResult("invalid arguments: " + err.Error())
	}
	created, err := h.Store.ProposeRule(args)
	if err != nil {
		return errResult(err.Error())
	}
	return jsonResult(map[string]any{
		"status":  "queued_for_human_approval",
		"rule":    created,
		"message": fmt.Sprintf("Candidate rule %q queued as %s; it will not enforce until human-approved in the Arc Web UI.", created.Title, created.ID),
	})
}

func jsonResult(v any) toolResult {
	b, _ := json.MarshalIndent(v, "", "  ")
	return textResult(string(b))
}

func textResult(s string) toolResult {
	return toolResult{Content: []contentBlock{{Type: "text", Text: s}}}
}

func errResult(msg string) toolResult {
	return toolResult{Content: []contentBlock{{Type: "text", Text: msg}}, IsError: true}
}
