package rules

// BuiltInPacks returns Arc v0.2's curated, zero-hallucination composable
// starter rules across [base], [lang:*], [fw:*], and [type:*].
func BuiltInPacks() []Rule {
	return []Rule{
		// --- [base] universal rules ---
		{
			ID:        "base:hardcoded-ip",
			Title:     "No hardcoded private LAN IPs",
			Tags:      []string{"base"},
			Kind:      KindForbiddenPattern,
			Mode:      "block",
			Pattern:   `\b(?:192\.168\.\d{1,3}\.\d{1,3}|10\.\d{1,3}\.\d{1,3}\.\d{1,3}|172\.(?:1[6-9]|2\d|3[0-1])\.\d{1,3}\.\d{1,3})\b`,
			AllowedIn: []string{"**/*.md", "**/*.json", "**/*.yaml", "**/*.yml"},
			// The RFC 1918 blocks themselves, as written in a blocklist such
			// as an SSRF guard, name no host (arc-z0r). A host or any other
			// subnet in those ranges still matches.
			AllowValues: []string{`(?:10\.0\.0\.0/8|172\.16\.0\.0/12|192\.168\.0\.0/16)\b`},
			Message:     "hardcoded private IP; read endpoints from config or environment",
		},
		{
			ID:        "base:hardcoded-host-path",
			Title:     "No hardcoded personal/host absolute paths",
			Tags:      []string{"base"},
			Kind:      KindForbiddenPattern,
			Mode:      "block",
			Pattern:   `(?:/home/[A-Za-z0-9._-]+/|/Users/[A-Za-z0-9._-]+/|[A-Za-z]:\\Users\\[A-Za-z0-9._-]+\\)`,
			AllowedIn: []string{"**/*.md", "**/*.json", "**/*.yaml", "**/*.yml"},
			Message:   "hardcoded host path; use relative paths, config, or os.UserHomeDir()",
		},
		{
			ID:        "base:hardcoded-model-id",
			Title:     "No hardcoded LLM model identifiers",
			Tags:      []string{"base"},
			Kind:      KindForbiddenPattern,
			Mode:      "block",
			Pattern:   `\b(?:ornith-[A-Za-z0-9._-]+|inkling-[A-Za-z0-9._-]+|gemma-[A-Za-z0-9._-]+|mellum-[A-Za-z0-9._-]+|openjev-[A-Za-z0-9._-]+|qwen2\.5-[A-Za-z0-9._-]+|llama-3(?:\.\d)?-[A-Za-z0-9._-]+|claude-(?:3|3\.5|3-5|3-7|sonnet|opus|haiku)-[A-Za-z0-9._-]+|gpt-(?:4o|4-turbo|4\.1|5)[A-Za-z0-9._-]*|gemini-(?:1\.5|2\.0|2\.5|3)-[A-Za-z0-9._-]+)\b`,
			AllowedIn: []string{"**/*.md", "**/*.yaml", "**/*.yml"},
			Message:   "hardcoded model string; request a role (local-fast, local-deep, frontier) or read from config",
		},
		{
			ID:       "base:silent-bare-except",
			Title:    "No silent bare except / catch blocks",
			Tags:     []string{"base"},
			Kind:     KindForbiddenPattern,
			Mode:     "warn",
			FileGlob: "**/*.{py,cs,ts,js}",
			Pattern:  `(?:except\s*:\s*pass|catch\s*\([^)]*\)\s*\{\s*\})`,
			Message:  "silent empty catch/except swallows errors; log, handle, or rethrow",
		},

		// --- [lang:csharp] + [fw:godot-4] ---
		{
			ID:       "godot4-cs:no-process-linq",
			Title:    "Avoid LINQ allocations in Godot C# hot loops",
			Tags:     []string{"lang:csharp", "fw:godot-4"},
			Kind:     KindForbiddenPattern,
			Mode:     "block",
			FileGlob: "**/*.cs",
			Pattern:  `\b(?:_Process|_PhysicsProcess)\b[^\n]*\.(?:ToList|ToArray|Select|Where|OrderBy)\s*\(`,
			Message:  "LINQ allocation inside _Process/_PhysicsProcess causes GC frame spikes; use preallocated loops",
		},
		{
			ID:        "godot4-cs:no-root-getnode",
			Title:     "No GetNode('/root/...') outside autoload adapters",
			Tags:      []string{"lang:csharp", "fw:godot-4"},
			Kind:      KindForbiddenPattern,
			Mode:      "block",
			FileGlob:  "**/*.cs",
			AllowedIn: []string{"**/autoload/**", "**/Autoload/**", "**/Core/Bootstrap/**"},
			Pattern:   `GetNode(?:<[^>]+>)?\s*\(\s*"/root/`,
			Message:   "GetNode(\"/root/...\") couples scene scripts to global tree paths; inject via interface or autoload adapter",
		},
		{
			ID:       "godot4-cs:no-async-void",
			Title:    "Ban async void in C# (unobservable exceptions)",
			Tags:     []string{"lang:csharp", "fw:godot-4"},
			Kind:     KindForbiddenPattern,
			Mode:     "block",
			FileGlob: "**/*.cs",
			Pattern:  `\basync\s+void\s+[A-Za-z_][A-Za-z0-9_]*\s*\(`,
			Message:  "async void crashes silently on exceptions; return Task or handle explicitly",
		},

		// --- [lang:csharp] + [fw:aspnet] ---
		{
			ID:        "aspnet-cs:no-new-httpclient",
			Title:     "Ban new HttpClient() (socket exhaustion)",
			Tags:      []string{"lang:csharp", "fw:aspnet"},
			Kind:      KindForbiddenPattern,
			Mode:      "block",
			FileGlob:  "**/*.cs",
			AllowedIn: []string{"**/adapter/**", "**/adapters/**"},
			Pattern:   `\bnew\s+HttpClient\s*\(`,
			Message:   "new HttpClient() causes socket exhaustion; inject IHttpClientFactory",
		},

		// --- [lang:python] + [fw:fastapi] ---
		{
			ID:       "fastapi-py:ruff-fast-async",
			Title:    "Ruff FastAPI & async best-practice lint",
			Tags:     []string{"lang:python", "fw:fastapi"},
			Kind:     KindLinterCmd,
			Mode:     "block",
			FileGlob: "**/*.py",
			Command:  []string{"ruff", "check", "--select", "FAST,ASYNC,BLE,B,PERF", "{changed_files}"},
			Message:  "ruff FastAPI/async check failed on changed Python files",
		},

		// --- [lang:rust] + [fw:bevy] ---
		{
			ID:        "bevy-rs:no-prod-unwrap",
			Title:     "Ban .unwrap() in production Bevy systems",
			Tags:      []string{"lang:rust", "fw:bevy"},
			Kind:      KindForbiddenPattern,
			Mode:      "block",
			FileGlob:  "**/*.rs",
			CrateDeps: []string{"bevy"},
			Pattern:   `\.unwrap\(\)`,
			Message:   "avoid .unwrap() in production Bevy code; propagate Result or handle Option safely",
		},
	}
}
