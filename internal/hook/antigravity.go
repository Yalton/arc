package hook

import (
	"encoding/json"
	"io"
	"strings"
	"time"
)

// Antigravity hook payloads (~/.gemini/config/hooks.json).
type antigravityPayload struct {
	SessionID     string               `json:"session_id"`
	Cwd           string               `json:"cwd"`
	HookEventName string               `json:"hook_event_name"`
	Event         string               `json:"event"` // alternate field name
	ToolName      string               `json:"tool_name"`
	ToolInput     antigravityToolInput `json:"tool_input"`
	ToolResponse  json.RawMessage      `json:"tool_response"`
}

type antigravityToolInput struct {
	Path        string `json:"Path"`        // Antigravity write_file / edit_file
	FilePath    string `json:"file_path"`   // fallback
	Content     string `json:"Content"`     // write_file
	Replacement string `json:"Replacement"` // edit_file
	CommandLine string `json:"CommandLine"` // Antigravity run_command
	Command     string `json:"command"`     // fallback
}

type antigravityResponse struct {
	Decision      string `json:"decision,omitempty"` // "block" or ""
	Reason        string `json:"reason,omitempty"`
	SystemMessage string `json:"systemMessage,omitempty"`
}

// AntigravityEvent translates an Antigravity hook payload into a shared Event.
func AntigravityEvent(payload []byte) (Event, string, error) {
	var p antigravityPayload
	if err := json.Unmarshal(payload, &p); err != nil {
		return Event{}, "", err
	}
	evName := p.HookEventName
	if evName == "" {
		evName = p.Event
	}
	ev := Event{SessionID: p.SessionID, Cwd: p.Cwd}
	switch evName {
	case "SessionStart":
		ev.Kind = SessionStart
	case "PreToolUse":
		switch p.ToolName {
		case "write_file", "edit_file", "Write", "Edit", "MultiEdit":
			target := p.ToolInput.Path
			if target == "" {
				target = p.ToolInput.FilePath
			}
			content := p.ToolInput.Content
			if content == "" {
				content = p.ToolInput.Replacement
			}
			ev.Kind, ev.Paths, ev.Content = PreWrite, nonEmpty(target), content
		case "run_command", "Bash":
			cmd := p.ToolInput.CommandLine
			if cmd == "" {
				cmd = p.ToolInput.Command
			}
			ev.Kind, ev.Command = PreShell, cmd
		}
	case "PostToolUse":
		if p.ToolName == "run_command" || p.ToolName == "Bash" {
			cmd := p.ToolInput.CommandLine
			if cmd == "" {
				cmd = p.ToolInput.Command
			}
			ev.Kind, ev.Command = PostShell, cmd
		}
	}
	return ev, evName, nil
}

// Antigravity runs the Antigravity hook adapter: reads JSON on stdin, writes
// JSON on stdout (0 bytes on clean SessionStart / silent allow!), and exits 0.
func Antigravity(stdin io.Reader, stdout, stderr io.Writer, now time.Time) int {
	raw, err := io.ReadAll(stdin)
	if err != nil {
		return 0
	}
	ev, _, err := AntigravityEvent(raw)
	if err != nil {
		return 0
	}
	d := Decide(ev, now)
	if d.Warning != "" && stderr != nil {
		_, _ = io.WriteString(stderr, d.Warning+"\n")
	}
	// Silent Until Relevant: emit 0 bytes on stdout when there is nothing to deny or inject.
	if !d.Deny && d.Context == "" && d.Feedback == "" {
		return 0
	}
	resp := antigravityResponse{}
	if d.Deny {
		resp.Decision = "block"
		resp.Reason = d.Reason
	} else {
		msg := strings.TrimSpace(d.Feedback)
		if d.Context != "" {
			if msg != "" {
				msg += "\n\n"
			}
			msg += d.Context
		}
		resp.SystemMessage = msg
	}
	_ = json.NewEncoder(stdout).Encode(resp)
	return 0
}
