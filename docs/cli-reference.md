# CLI Reference

Every `arc` command accepts `--json` in any position before `--`.

Exit codes:

- `0`: ok (no blocking violations)
- `1`: violations found (or `arc find` matched nothing)
- `2`: usage, configuration, or environment error

## Commands

| Command | Description |
|---|---|
| `arc init [flags]` | Initialize `.arch/registry.yaml`, rendered docs, pre-commit hook, CI workflow, and detected harness hooks |
| `arc detect` | Print detected stack tags and unmapped dependencies for the repository |
| `arc place <path>...` | Report which concept owns each path, or the closest concepts if unowned |
| `arc brief [<path>... \| --concept <id> \| --bead <id> \| --modules]` | Print targeted concept rules, boundaries, and exported symbols |
| `arc find <query>` | Search modules, concepts, and exported symbols (Go, Python, TS/JS, C#, GDScript, Rust) |
| `arc gate [--staged \| --base <ref> \| --all] [--only <check>] [--verbose] [--timeout <dur>]` | Run deterministic architecture, leak, size, boundary, and rule checks |
| `arc baseline <check-id>` / `arc baseline --builtin [--only <checks>]` | Record current findings of an external or built-in check as accepted baseline |
| `arc concept add <id> ...` / `arc concept promote <id> ...` | Add a new concept or finalize a draft concept in `.arch/registry.yaml` and re-render |
| `arc module set\|rm\|list` | Register, remove, or list locked shared or third-party modules |
| `arc render` | Regenerate `ARCHITECTURE.md` and marked blocks in `AGENTS.md` / `CLAUDE.md` |
| `arc validate` | Validate `.arch/registry.yaml` syntax, paths, and references |
| `arc sync [flags]` | Generate `architecture/<name>.c4`, re-render docs, run graph audits, and optionally push to `arc serve` |
| `arc audit [--since <N>d\|<N>w] [--gate] [--prompt] [--file-beads]` | Produce a deterministic drift report or an architect prompt (never calls a model) |
| `arc triage [--new]` | Check beads issues against the registry when [beads](https://github.com/gastownhall/beads) (`bd`) is installed |
| `arc hook <harness> <event>` | Entry point invoked by harness hook adapters |
| `arc serve [flags]` | Run the HTTP daemon, Web UI, SQLite store, and MCP server |
| `arc version` | Print the installed `arc` version |

## What `arc init` sets up

By default, `arc init` detects what the repository uses, prints what it detected and why, and configures:

- `.arch/registry.yaml` with one draft concept per top-level package when the repository already has source files (`--scan`).
- Rendered views in `ARCHITECTURE.md` and marked agent instructions in `AGENTS.md` (and `CLAUDE.md` if present).
- A git `pre-commit` hook that runs `arc gate --staged` (refreshing generated blocks in `ARCHITECTURE.md` and the LikeC4 map). Existing hooks are preserved.
- Agent harness adapters when the harness directory exists or its CLI is on `PATH`:
  - Claude Code: `.claude/settings.json` (`--claude`)
  - Codex: `.codex/hooks.json` (`--codex`)
  - opencode: `.opencode/plugins/arc.js` (`--opencode`)
  - Antigravity: `.gemini/hooks.json` (`--antigravity`)
- `beads: true` in a new registry when `.beads/` exists (`--beads`).
- A CI workflow inferred from the `origin` remote: `.github/workflows/arc.yml` for GitHub, or `.gitea/workflows/arc.yml` (`.forgejo/workflows/arc.yml` if `.forgejo/workflows/` exists) for Gitea/Forgejo (`--ci github|gitea|none`, `--ci-runner <label>`).
- Duplicate-code checks when [dupl](https://github.com/mibk/dupl) (`--dupl`) or [jscpd](https://github.com/kucherenko/jscpd) (`--jscpd`) is on `PATH`, baselining pre-existing clones.
- Optional `.fleet.json` profile via `--project-type <type>` (`game`, `game-kit`, `agent-tool`, `web-service`, `infrastructure`, `library`, `plugin`).

Pass `--no-detect` to disable auto-detection and apply only explicit flags (or set any flag to `=false`, such as `--ci none` or `--codex=false`).

## Built-in `arc gate` checks

`arc gate` runs these built-in checks (selectable with `--only <check>`), followed by any external checks declared under `checks` in `.arch/registry.yaml`:

- `registry`: registry validity and generated-file freshness (`ARCHITECTURE.md`, agent snippets, LikeC4 map)
- `placement`: every changed non-ignored source file is owned by a concept or module
- `boundaries`: forbidden cross-concept imports
- `reasons`: newly added registry entries include a `reason`
- `approval`: structural registry changes on PRs require `ARC_APPROVED=1` (from the `arch-approved` PR label)
- `flags`: expired feature flags
- `removals`: overdue scheduled removals
- `size`: file and function line limits (`limits.file_lines`, `limits.function_lines`)
- `baseline`: flags stale entries in `.arch/baseline.json`
- `modules`: locked module usage rules
- `tile`: active bead tile contracts (`allowed_paths`, `read_only_interfaces`) when `ARC_BEAD_ID` is set
- `standards`: project-type standards checks
- `analyzers`: architectural flaw analyzers (`AUDIT-CYCLES`, `AUDIT-LAYERS`, `AUDIT-HUBS`, `AUDIT-DEAD`, `AUDIT-HOTSPOTS`, and configured analyzers)
- `leaks`: hardcoded secrets, private IPs, workstation paths, and personal names (`NO_LEAKS_NAMES`, `ARC_LEAKS_CONFIG`, `ARC_LEAKS_PATH_PREFIXES`)
- `rules`: locally cached approved rules synced from `arc serve`
- `drafts`: warns when draft concepts remain in `.arch/registry.yaml`

## Harness notes

- **Claude Code:** hooks merge into `.claude/settings.json` without overwriting existing entries.
- **Codex:** runs repository hooks only in trusted projects and prompts you to trust each hook once via `/hooks`.
- **opencode (v2):** loads `.opencode/plugins/arc.js` at startup; `arc` must be on the `PATH` of the opencode process. If `arc` is missing, the plugin allows actions with no block.
- **Antigravity:** hooks merge into `.gemini/hooks.json`.
- **No harness hooks:** any repository still gets agent instructions (`AGENTS.md`), the git `pre-commit` hook, and CI enforcement; hooks only add earlier feedback during editing.
