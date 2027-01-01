# arc

arc keeps agent-built codebases from outgrowing their architecture. It reads a
small registry (`.arch/registry.yaml`) that says which concept owns which code,
then tells agents who owns what before they write, enforces active bead tile
contracts (`allowed_paths` and `read_only_interfaces`), blocks commits and CI
when new code lands without an owner, boundaries are crossed, hardcoded
IPs/paths or duplicate interfaces slip in, or flags and scheduled
removals expire. It ships as one deterministic Go binary — running locally as a
CLI or as a lightweight `arc serve` daemon with an embedded Web UI, SQLite
store, and MCP server — and never calls a model.

## Quick start

1. **Install arc.**

   ```sh
   go install github.com/Yalton/arc/cmd/arc@latest
   ```

   Or download a binary for your platform from the
   [releases page](https://github.com/Yalton/arc/releases) and put it on your
   `PATH`.

2. **Set up a repository.**

   ```sh
   cd your-repo
   arc init
   ```

   `arc init` detects what the repository uses and sets it up. It prints what
   it detected and why.

3. **Review and commit.** Open `.arch/registry.yaml`, refine the draft
   concepts `init` proposed (summary, rules, a `reason`, then remove
   `draft: true`), run `arc render`, and commit.

## What `arc init` sets up

- `.arch/registry.yaml`, with one draft concept per top-level package when the
  repository already has code.
- The rendered view in `ARCHITECTURE.md` and agent instructions in `AGENTS.md`
  (and `CLAUDE.md` if present).
- A git pre-commit hook that runs `arc gate --staged`, which also refreshes
  the generated parts of `ARCHITECTURE.md` and the LikeC4 map in the
  commit. An existing hook is kept; arc adds its own marked block.
- Agent hooks for each harness it finds (its config directory exists or its
  CLI is on `PATH`):
  - Claude Code: `.claude/settings.json`
  - Codex: `.codex/hooks.json`
  - opencode: `.opencode/plugins/arc.js`
- `beads: true` in a new registry when the repository has a `.beads/`
  directory, so the agent instructions ask for the bead fields `arc triage`
  checks.
- A CI workflow from the `origin` remote: `.github/workflows/arc.yml` for
  GitHub, `.gitea/workflows/arc.yml` for Gitea or Forgejo. It installs the same
  arc version with `go install` and needs no secrets.
  On pull requests, structural registry changes (a new concept, a loosened
  boundary, a removed rule, a later deadline, wider concept paths, a wider
  ignore list, a raised size limit) fail until
  a maintainer adds the `arch-approved` label, so an agent cannot approve its
  own architecture change.
- Duplicate-code checks when [dupl](https://github.com/mibk/dupl) (Go) or
  [jscpd](https://github.com/kucherenko/jscpd) is on `PATH`, with today's
  duplicates accepted as a baseline so only new copies fail the gate.
  Clones involving test files or ignored files are not reported.

Any item can be turned off or forced: `--claude=false`, `--codex=false`,
`--opencode=false`, `--scan=false`, `--beads=false`, `--dupl=false`,
`--jscpd=false`, `--ci none|github|gitea`, `--project-type <type>` (writes a
canonical `.fleet.json` profile such as `game`, `game-kit`, `agent-tool`,
`web-service`, `infrastructure`, `library`, `plugin`). `--no-detect` applies only the
flags you pass.

## Everyday commands

| Command | What it does |
|---|---|
| `arc brief [<path>...]` | The concepts, rules and boundaries for some paths (or everything) |
| `arc place <path>...` | Which concept owns a path, or the closest ones if none does |
| `arc find <query>` | Search registry concepts, modules, and exported symbols (Go, Python, TS/JS, C#, GDScript) |
| `arc gate` | Judge uncommitted work (`--staged`, `--base <ref>`, `--all`); includes tile contracts, standards, and cached approved rules |
| `arc render` / `arc validate` | Regenerate the rendered views / check the registry |
| `arc sync` | Emit factual LikeC4 (`architecture/<name>.c4`), re-render `ARCHITECTURE.md` and the agent snippets, run graph audits (`AUDIT-CYCLES`, `AUDIT-LAYERS`, `AUDIT-HUBS`, `AUDIT-DEAD`), push snapshots to `ARC_SERVER_URL`, and refresh local rule cache |
| `arc serve` | Run the single-binary daemon (embedded Web UI with interactive SVG graph & rule approval queue, SQLite store, Streamable HTTP `/mcp` or `--stdio`) |
| `arc baseline <check>` | Accept the current findings of an external check |
| `arc triage [--new]` | Check beads against the registry (when [beads](https://github.com/gastownhall/beads) is installed) |
| `arc audit [--gate] [--prompt]` | Drift report (with `--gate`, plus the whole-tree gate checks), or a prompt for an architect agent |
| `arc module` | Register, inspect, or remove locked third-party modules |

Every command accepts `--json`. Exit codes: `0` ok, `1` violations, `2`
usage, configuration or environment error.

## Daemon & MCP (`arc serve`)

![Repositories reporting to arc, least healthy first](docs/images/web-ui-repos.png)

The Checks tab puts failing checks first, in plain language, and folds the
passing ones away:

![Checks for one repository: one failing check with its findings](docs/images/web-ui-checks.png)

The Architecture tab draws the component map from the import graph. Point at
a component to see what it imports and what imports it:

![Component map of a small Go service, with its findings below](docs/images/web-ui-map.png)

`arc serve` runs locally on `127.0.0.1:8742` by default or on a shared host
with `--listen 0.0.0.0:8742 --token <secret>`:

- **Web UI (`/`):** every repository that runs `arc sync`, with a health
  score, its component map, and the checks it fails. Admins can change how a
  check behaves, accept an existing codebase's findings so only new ones fail
  the gate, and approve rules that agents propose.
- **Embeddable & JSON views:** `/api/repos/<name>/graph` and
  `/api/repos/<name>/embed`.
- **MCP server (`/mcp` or `arc serve --stdio`):** exposes
  `arc_get_architecture`, `arc_suggest_tile`, `arc_repo_findings`,
  `arc_get_standards`, and `arc_propose_rule`.
- **Offline `<1s` local checks:** `arc sync` caches approved rules to
  `rules-bundle.json` in arc's cache directory (`.git/arc-cache/`), so `arc gate` and `arc hook` enforce them
  locally with zero network I/O.

## Harness notes

- **Codex** runs repository hooks only in a trusted project, and asks you to
  trust each hook once through `/hooks`.
- **opencode** (v2) loads the plugin at startup; `arc` must be on the `PATH` of
  the opencode process. If it is missing, the plugin allows everything.
- A harness without hooks still gets the instructions, the pre-commit hook
  and CI; it loses only the early feedback.

## More

The full design, registry schema and check list are in [SPEC.md](SPEC.md).

## Deploy

The daemon runs on ancillabox from the `/opt/arc` checkout. Jenkins
stack-deploy runs `docker compose up -d --build --remove-orphans` there on every
push to `main` (`.deploy.json`). The checkout's `.env` sets
`COMPOSE_FILE=docs/deploy/ancillabox-compose.yaml` and holds `ARC_ADMIN_TOKEN`,
`ARC_AGENT_TOKEN` and `ARC_SIGNING_SECRET`; Jenkins backs it up as a host config file. The data
volume is `ancilla_arc-data`, created when arc still ran in Ancilla-Suite, and
is declared external.

Rollback: `cd /opt/arc && docker compose down` (the volume stays), then bring
the service back wherever it ran before (until Ancilla-Suite-pwgor.4 merges,
`./compose.sh up -d arc` in `/opt/ancilla/deploy/ancillabox`).
