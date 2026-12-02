package initcmd

import (
	"encoding/json"
	"os"
	"path/filepath"
)

const antigravityHooksPath = ".gemini/hooks.json"

// ensureAntigravity installs or updates .gemini/hooks.json with Arc's
// Antigravity hook entries (SessionStart, PreToolUse, PostToolUse).
// Idempotent: existing user hooks are preserved.
func ensureAntigravity(root string, res *Result) error {
	p := filepath.Join(root, filepath.FromSlash(antigravityHooksPath))
	doc := map[string]any{}
	existed := false
	if raw, err := os.ReadFile(p); err == nil {
		existed = true
		_ = json.Unmarshal(raw, &doc)
	}
	hooks, _ := doc["hooks"].(map[string]any)
	if hooks == nil {
		hooks = map[string]any{}
	}
	changed := false
	for _, ev := range []string{"SessionStart", "PreToolUse", "PostToolUse"} {
		list, _ := hooks[ev].([]any)
		if hasArcAntigravityHook(list) {
			continue
		}
		entry := map[string]any{
			"hooks": []any{
				map[string]any{
					"type":    "command",
					"command": "arc hook antigravity",
				},
			},
		}
		hooks[ev] = append(list, entry)
		changed = true
	}
	if !changed && existed {
		return nil
	}
	doc["hooks"] = hooks
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(p, append(data, '\n'), 0o644); err != nil {
		return err
	}
	if existed {
		res.updated(antigravityHooksPath)
	} else {
		res.created(antigravityHooksPath)
	}
	return nil
}

func hasArcAntigravityHook(list []any) bool {
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if cmd, _ := m["command"].(string); cmd == "arc hook antigravity" {
			return true
		}
		inner, _ := m["hooks"].([]any)
		for _, sub := range inner {
			if sm, ok := sub.(map[string]any); ok {
				if cmd, _ := sm["command"].(string); cmd == "arc hook antigravity" {
					return true
				}
			}
		}
	}
	return false
}
