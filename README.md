# arc

arc is a single-binary Go CLI that keeps agent-built codebases inside their declared architecture by enforcing file ownership, import boundaries, leak checks, and size limits in hooks and CI without calling an LLM.

```text
.arch/registry.yaml
  ├──▶ arc brief / place / find   context for coding agents before edits
  ├──▶ arc gate (--staged / CI)   blocks unowned files, bad imports, leaks
  └──▶ arc sync / serve           LikeC4 map, Web UI, and MCP (/mcp)
```

## Who it is for

Use arc in repositories where AI coding agents or fast-moving teams tend to create parallel modules, drop files into ad-hoc folders, cross package boundaries, or leave temporary flags and private paths behind. A small `.arch/registry.yaml` declares which concept owns which paths, tells agents what already exists before they edit, and blocks drift in pre-commit hooks and CI.

Do not use arc for small single-package scripts, throwaway prototypes, or projects where you want an LLM-driven code reviewer rather than deterministic rules.

## Quick start

Requires Go 1.26 or newer.

```sh
go install github.com/Yalton/arc/cmd/arc@latest
```

Initialize a repository, promote the proposed draft concepts, and run the gate:

```sh
cd your-repo
arc init
arc concept promote <id> --summary "What this owns" --reason "Why it is separate"
arc gate
```

`arc init` inspects your repository, creates `.arch/registry.yaml` with draft concepts for existing packages, renders `ARCHITECTURE.md` and agent instructions in `AGENTS.md`, installs a git `pre-commit` hook, and wires detected CI and agent hooks.

> [!TIP]
> Prebuilt binaries are published on [GitHub Releases](https://github.com/Yalton/arc/releases). To run the `arc serve` daemon in a container instead of installing Go locally, build the included [Dockerfile](Dockerfile):
>
> ```sh
> docker build -t arc .
> docker run -p 127.0.0.1:8910:8910 -v arc-data:/data arc
> ```
>
> Set `ARC_ADMIN_TOKEN` and `ARC_AGENT_TOKEN` before opening the port to other machines.

### Connect a client

- **Agent harnesses:** `arc init` detects installed harnesses and writes thin hook adapters for Claude Code (`.claude/settings.json`), Codex (`.codex/hooks.json`), opencode (`.opencode/plugins/arc.js`), and Antigravity (`.gemini/hooks.json`).
- **MCP clients:** start `arc serve` and point your client at `http://127.0.0.1:8742/mcp` (Streamable HTTP) or run `arc serve --stdio`. See [docs/serve-and-mcp.md](docs/serve-and-mcp.md) for authentication and tool schemas.

## An example

In a Go repository with `cmd/app/main.go` and `internal/store/store.go`:

```sh
arc init --no-detect --scan
arc concept promote app --summary "CLI entry point" --reason "User-facing binary" --kind entrypoint
arc concept promote store --summary "Data persistence" --reason "Single owner for storage"
arc brief internal/store/store.go
```

`arc brief` prints the owning concept, why it exists, and exported symbols to extend:

```text
System: demo-app: TODO: 3-5 lines on what the system does and for whom.
Paths:
- internal/store/store.go: store
Concept store (Store): Data persistence
  why: Single owner for storage
  provides (extend these before adding new code):
    internal/store/store.go: Ping
```

If an agent later adds a file outside any registered concept, `arc gate` exits `1` and points to the fix:

```sh
mkdir -p internal/cache
printf 'package cache\n\nfunc Get(k string) string { return "" }\n' > internal/cache/cache.go
arc gate
```

```text
[placement] internal/cache/cache.go: unowned. Closest: store (internal/store). Extend one, or add a concept with 'arc concept add <id> --summary ... --reason ... --path <glob>'.
[leaks] info: personal names not checked: NO_LEAKS_NAMES is unset or empty (set it from the CI secret or Actions variable of the same name)
gate: 1 error(s), 0 warning(s)
```

Every command supports `--json` and uses consistent exit codes: `0` ok, `1` violations, `2` usage or configuration error.

## Configuration

Most behavior is configured in `.arch/registry.yaml` (`system`, `concepts`, `boundaries`, `limits`, `ignore`, `beads`, and `leaks.visibility`). Run `arc validate` after manual edits; `arc render` (and `arc gate --staged`) refreshes `ARCHITECTURE.md` and the marked section in `AGENTS.md` (and `CLAUDE.md` if present).

Common environment variables:

| Variable | Purpose |
|---|---|
| `ARC_APPROVED` | Set to `1` in CI when a PR carries the `arch-approved` label to allow structural registry edits |
| `NO_LEAKS_NAMES` | Newline-separated personal names for the `leaks` check (usually provided via a CI secret) |
| `ARC_SERVER_URL` | Optional `arc serve` URL for `arc sync` snapshot pushes and local rule-cache refreshes |
| `ARC_ADMIN_TOKEN` | Admin bearer token for `arc serve` rule approvals, baselines, and overrides |
| `ARC_AGENT_TOKEN` | Read/report-only bearer token for `arc sync` and `/mcp` clients (cannot mutate governance rules) |
| `ARC_SIGNING_SECRET` | HMAC-SHA256 secret used by `arc serve` to sign cached `.arch/cache/policy.json` bundles |

Client settings (`ARC_SERVER_URL`, `ARC_AGENT_TOKEN`, `ARC_SIGNING_SECRET`, `ARC_HOLD_LABEL`) may also be stored in `~/.config/arc/tokens.env` as `KEY=value` lines.

**Daemon data, backup, and upgrade:** `arc serve` stores snapshots and rules in one SQLite database (`$XDG_DATA_HOME/arc/arc.db`, or `--db <path>`). Back it up with `sqlite3 <db> ".backup arc-backup.db"` or copy the file while stopped; upgrade by replacing the `arc` binary and restarting `arc serve`.

Full references: [CLI reference](docs/cli-reference.md), [Daemon and MCP server](docs/serve-and-mcp.md), and the behaviour specification in [SPEC.md](SPEC.md).

## Status and known limits

- **Maturity:** pre-1.0 (`v0.5.0`) in active use; registry schema is `version: 1`.
- **No model calls:** arc is strictly deterministic and never calls an LLM or agent CLI. Architectural judgment remains with the caller.
- **Language coverage:** import boundary resolution supports Go, Python, TypeScript/JavaScript, C#, and GDScript (symbol extraction also supports Rust). Other languages still get placement, size, leak, and external checks.
- **Harness setup:** Codex asks you to trust repository hooks once via `/hooks`. opencode (v2) requires `arc` on its process `PATH` at startup; if missing, its plugin fails open so it never blocks work.

> [!NOTE]
> On pull requests, structural registry changes (new concepts, wider paths or ignores, loosened boundaries, raised limits) fail CI until a maintainer adds the `arch-approved` label (`ARC_APPROVED=1`). The `leaks` check skips personal-name matching unless `NO_LEAKS_NAMES` is set.

## Development

```sh
go build ./...
go test ./...
go vet ./...
go run ./cmd/arc gate --all
```

Behaviour and schema rules are specified in [SPEC.md](SPEC.md). The rendered architecture view of this repository is in [ARCHITECTURE.md](ARCHITECTURE.md).

## License

MIT — see [LICENSE](LICENSE).
