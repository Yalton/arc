package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"strings"
)

// Role represents the caller's authorization tier on 'arc serve'.
type Role string

const (
	RoleNone  Role = ""
	RoleAgent Role = "agent"
	RoleAdmin Role = "admin"
)

const adminCookieName = "arc_admin"

func adminSessionCookieValue(adminToken string) string {
	mac := hmac.New(sha256.New, []byte(adminToken))
	mac.Write([]byte("arc-admin-session-v1"))
	return hex.EncodeToString(mac.Sum(nil))
}

// resolveRole determines whether r carries Admin credentials (ARC_ADMIN_TOKEN
// bearer header or valid HMAC admin session cookie), Agent credentials
// (ARC_AGENT_TOKEN bearer header), or neither.
// When no tokens are configured at all (local single-developer mode), requests
// are treated as RoleAdmin.
func (s *Server) resolveRole(r *http.Request) Role {
	adminTok := s.effectiveAdminToken()
	agentTok := s.cfg.AgentToken

	if adminTok == "" && agentTok == "" {
		return RoleAdmin
	}

	// 1. Check Bearer token header.
	auth := r.Header.Get("Authorization")
	if strings.HasPrefix(auth, "Bearer ") {
		tok := strings.TrimPrefix(auth, "Bearer ")
		if adminTok != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(adminTok)) == 1 {
			return RoleAdmin
		}
		if agentTok != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(agentTok)) == 1 {
			return RoleAgent
		}
		return RoleNone
	}

	// 2. Check Web UI HMAC admin session cookie (never stores raw bearer token).
	if adminTok != "" {
		if c, err := r.Cookie(adminCookieName); err == nil && c.Value != "" {
			expected := adminSessionCookieValue(adminTok)
			if subtle.ConstantTimeCompare([]byte(c.Value), []byte(expected)) == 1 {
				return RoleAdmin
			}
		}
	}

	return RoleNone
}

func (s *Server) effectiveAdminToken() string {
	if s.cfg.AdminToken != "" {
		return s.cfg.AdminToken
	}
	return s.cfg.Token // legacy single-token compatibility
}

// requireAdmin enforces RoleAdmin. Returns 401 if unauthenticated and
// 403 Forbidden if authenticated as an Agent token!
func (s *Server) requireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch s.resolveRole(r) {
		case RoleAdmin:
			next.ServeHTTP(w, r)
		case RoleAgent:
			writeJSON(w, http.StatusForbidden, map[string]string{
				"error": "forbidden: agent tokens cannot modify rules, thresholds, baselines, or approvals",
			})
		default:
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		}
	})
}

// requireAgentOrAdmin allows either RoleAgent or RoleAdmin (read policy,
// push snapshot, propose candidate rule).
func (s *Server) requireAgentOrAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		role := s.resolveRole(r)
		if role == RoleAdmin || role == RoleAgent {
			next.ServeHTTP(w, r)
			return
		}
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
	})
}
