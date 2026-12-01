# Arc v0.2 Specification — Pluggable 12-Audit Engine, Un-Bypassable Hooks & Per-Repo Web UI Governance

- **Date:** 2026-12-01
- **Status:** Approved by Owner — Ready for Implementation
- **Supersedes:** Sparse v0.1 shortcuts in `9afbe62` (`internal/gate/standards.go`, `rules_cache.go`, manual-only `arc sync`, Go-only `size.go`, passive-only graph audits)
- **Prior Art Ported From:** `/data/fast/Projects/map/decisions/2026-11-24-architecture-map-fidelity.md`, `/data/fast/Projects/map/engine/arch_audits.py`, `arch_fidelity.py`, `arch_maps.py`

---

## 1. Core Design Goals

1. **Agents Physically Cannot Ignore `Arc` or Bypass Gates — With Near-Zero Token Overhead ("Silent Until Relevant"):**
   - **Zero MCP Schema Tax (`0 tokens/turn`):** Do NOT register `Arc` as an always-loaded MCP toolset inside coding agents (`arc serve` HTTP/MCP is strictly for the operator Web UI, silent cache sync, and Slim Map).
   - **Silent `SessionStart` (`0 stdout tokens`):** `SessionStart` syncs `.arch/cache/policy.json` in the background (`500ms` timeout) with **zero** stdout token dump of repo-wide legacy warnings.
   - **Targeted `PreWrite` & `pre-commit` Feedback Only:** Clean edits and passing commits inject `0 tokens` (aside from the one-time ~80-token concept-exports brief on first touch of a directory, or a 1-line ~30-token ratchet notice when editing a baselined God-file). Violation lines (~25 tokens each) appear *only* when an edit or commit actually breaks an active rule.
   - **Un-Bypassable Lock:** Global harness hooks (`Claude Code`, `Codex`, `OpenCode`, and `Antigravity`) + git `pre-commit` + CI enforce rules in `<1s` locally. `PreToolUse` hard-blocks `git commit --no-verify` (`-n`), agent edits to `.arch/registry.yaml`, `.arch/baseline.json`, `.arch/cache/policy.json`, or `.git/hooks/*`, and `arc:allow` suppression comments without human `ARC_APPROVED=1`.
2. **Polyglot by Design (Off-the-Shelf Tools Over Custom Go Parsers):**
   - **Symbols, Function/Method Spans & Class Sizes (`120+` languages):** Use `Universal Ctags` (`ctags --output-format=json --fields=+neK`, `<30ms` on changed files) with existing Go/regex fallback instead of writing bespoke symbol parsers per language.
   - **Structural AST Patterns (`30+` languages):** Use `ast-grep` (single-binary Tree-sitter runner, `<80ms`) + fast regex/glob rules rather than heavy Python Semgrep startup or custom Go AST walkers.
   - **Standard Ecosystem Linters on `{changed_files}`:** Delegate language idioms to native fast linters (`ruff`, `go vet`/`golangci-lint`, `cargo clippy`/`rustfmt`, `gdlint`, `biome`, `dotnet format`) invoked *only* on changed files.
   - **Declarative Import Resolution (`languages.yaml`):** Drive cross-file import graph edges from a declarative language table (shipping Go, Python, TS/JS, C#, GDScript, Rust, C/C++, Lua) so supporting a new language requires ~5 lines of YAML, zero Go code.
2. **Hard Split Between Human Operator Auth and Agent Auth (`arc serve`):**
   - **Admin (`ARC_ADMIN_TOKEN` / Web UI session):** Exclusive authority to toggle rules (`block` | `warn` | `off`) per repo or project type, adjust thresholds, ratchet/baseline legacy violations, and create/approve rules.
   - **Agent (`ARC_AGENT_TOKEN`):** Strictly read/report/propose (`GET /api/v1/repos/{repo}/policy`, `POST /api/v1/repos/{repo}/snapshot`, `POST /api/v1/rules/propose`). Any attempt by an agent token to disable a rule, raise thresholds, or modify baselines returns `403 Forbidden`.
   - Cached local policy bundles (`.arch/cache/policy.json`) are HMAC-signed by `arc serve` so offline/local sessions verify integrity without blocking when offline.
3. **Cold-Start Existing Repo Detection + One-Way Ratchet:**
   - Dropping `Arc` into an existing messy repo (`sundering`, `SlopSuite`, etc.) immediately surfaces all existing architectural flaws across all 12 built-in audits + multi-language size checks in `arc audit` and the `arc serve` Web UI.
   - Baselined legacy debt allows unrelated bugfixes to land, **but acts as a strict one-way ratchet**: touching a baselined God-file/component fails `arc gate` if line count, method length, fan-out, or cycle count increases.
4. **Cross-Machine & Cross-Repo Sync:**
   - Approving a rule or updating a `.fleet.json` Type Pack (`base`, `game`, `game-kit`, `web-service`, `agent-tool`, `agent-pipeline`, `infrastructure`, `knowledge`, `orchestrator`) on `arc serve` propagates automatically on `SessionStart` / `arc sync` to every matching repo on Linux Workstation, macOS MacBook, and `Vapula` workers.

---

## 2. Uniform Rule Catalog & Default Modes

All built-in analyzers, `.fleet.json` Type Pack rules, and custom declarative rules share one uniform model (`id`, `title`, `scope`, `kind`, `default_mode`, `thresholds`) and are individually configurable per repo in the `arc serve` Web UI:

| ID | Audit / Rule | Default Mode | Notes / Thresholds |
| :--- | :--- | :--- | :--- |
| `cycles` | #1 Component dependency cycles (Tarjan SCC) | **`block`** | Zero new cycles allowed |
| `layers` | #2 Upward or layer-skipping imports (`layers` order) | **`block`** | Enforces adjacent-layer DAG |
| `god-hubs` | #3 Hub fan-in/fan-out/`lines*cc > 3x` median + multi-language file & method caps | **`block`** | Enforces `max_file_lines` & `max_function_lines` across **Go, Python, TS/JS, C#, GDScript** |
| `dead-code` | #4 Unreferenced modules not declared as entry points | **`block`** | Checks imports + manifest entrypoints |
| `outside-adapters` | #5 External HTTP/DB/SDK client libraries imported in >1 component | **`block`** | Must route through declared adapter component/paths |
| `data-ownership` | #6 >1 component mutating the same DB table / persistent store | **`block`** | Deterministic SQL/store-write ownership scan |
| `scattered-config` | #7 Env/settings reads (`Getenv`, `os.environ`, `process.env`, `ProjectSettings`) outside config paths | **`block`** | Configurable `allowed_in` globs (default `**/config*`, `cmd/**`) |
| `undocumented-interfaces` | #8 HTTP routes, MCP tools, or CLI commands missing from registry/LikeC4 | **`block`** | Keeps interface surface honest |
| `untested-components` | #9 Component imported by 0 test files | **`block` (new) / `warn` (legacy)** | New components require tests; legacy surfaced in UI |
| `unused-packages` | #10 Declared dependency (`go.mod`, `pyproject.toml`, `package.json`, `.csproj`) with 0 imports | **`block`** | Prevents dependency bloat |
| `hotspots` | #11 High `git log` churn $\times$ high complexity | **`warn`** | Surfaced in Web UI & `SessionStart` brief; promotable to `block` |
| `clones` | #12a Cross-component code clones & duplicate exported interfaces | **`block`** | Deterministic token/line clone + symbol check |
| `spec-drift` | #12b Duplicate component prose responsibility / spec drift | **`warn`** | Surfaced in `arc audit` / Web UI |
| `likec4-readability` | LikeC4 staleness + 5 `ARCH-READABILITY` invariants (`<=10` nodes, `<=16` edges, `<=6` hub degree, no mixed C3+C4 canvas, explicit `autoLayout`) | **`block`** | Auto-synced on `pre-commit` via `arc sync` |

---

## 3. Composable Stack Profiles & Declarative Rules (Zero Hallucination)

### 3.1 Three-Tier Stack Best-Practice System
1. **Tier 1 (Automatic, Deterministic, Zero Hallucination):** `arc detect` inspects manifest files (`project.godot` + `*.csproj`, `pyproject.toml`, `Cargo.toml`, `package.json`, `go.mod`) and attaches composable stack tags (`[base]`, `[lang:go|python|csharp|gdscript|rust|ts]`, `[fw:godot-4|aspnet|fastapi|bevy|react]`, `[type:*]`), activating vetted upstream linter codes (e.g. Ruff `FAST,ASYNC,BLE,B,PERF` for `python`+`fastapi`; Godot 4 `_Process` allocation/`GetNode("/root/...")`/`async void` `ast-grep` rules for `csharp`+`godot-4`; `new HttpClient()` ban for `csharp`+`aspnet`; Bevy ECS query checks for `rust`+`bevy`). Unknown dependencies are **never** guessed at by an LLM; they appear passively as `Unmapped dependency: <name>@<ver>` in the Repo Web UI.
2. **Tier 2 (Explicit Operator `[Pull Pack]` Only — Grounded in Live Docs & Dry-Run Tested):** Only when the operator explicitly clicks `[Pull Pack]` in the Web UI (or runs `arc pack pull <pkg>@<ver>`), `arc serve` fetches current official versioned docs/linter rules via `Waygate`/`Beelze` (never raw LLM memory), requires every candidate rule to attach **(a)** source doc URL citation, **(b)** passing positive/negative `ast-grep` test snippet, and **(c)** dry-run hit count against the target repo, and places survivors in the Pending Queue (`off` until human approval).
3. **Tier 3 (Failure-Driven Promotion):** Operators promote real PR/review mistakes in 1 click from the Web UI into `base`, `lang:*`, `fw:*`, or `repo:*`.

### 3.2 Declarative Rule Building Blocks (Zero Go Recompile)
Operators can add new rules (`#13+`) in the `arc serve` Web UI scoped to `base`, `lang:<name>`, `fw:<name>`, `type:<fleet_type>`, or `repo:<name>`:
1. **`ast_grep` / `forbidden_pattern`:** Tree-sitter `ast-grep` rule or fast regex + `file_glob` + **`allowed_in` adapter exemption globs** + remediation message.
2. **`linter_cmd`:** Standard language linter invoked only on `{changed_files}` (`ruff`, `golangci-lint`/`go vet`, `gdlint`, `biome`, `clippy`/`rustfmt`, `dotnet format`).
3. **`forbidden_import`:** `from_glob` $\rightarrow$ `deny_glob` + reason.
4. **`required_pattern` & `threshold_override`:** Assert required routes/markers (e.g. `/healthz` in `web-service`) or override `max_file_lines`, `max_function_lines`, `hub_multiplier`, or `likec4` caps.
