# Daemon and MCP Server (`arc serve`)

`arc serve` runs a single-binary daemon with an embedded Web UI, SQLite storage, REST API, and JSON-RPC 2.0 MCP server.

## Starting the daemon

Local default (loopback only, no auth tokens required):

```sh
arc serve
```

This listens on `http://127.0.0.1:8742` and stores state in `$XDG_DATA_HOME/arc/arc.db` (falling back to `~/.local/share/arc/arc.db`).

Shared host with separate admin and agent tokens:

```sh
export ARC_ADMIN_TOKEN="replace-with-admin-secret"
export ARC_AGENT_TOKEN="replace-with-agent-secret"
export ARC_SIGNING_SECRET="replace-with-hmac-secret"

arc serve --listen 0.0.0.0:8910 --db /var/lib/arc/arc.db
```

### Flags

| Flag | Default | Description |
|---|---|---|
| `--listen` | `127.0.0.1:8742` | Address and port to bind |
| `--db` | `$XDG_DATA_HOME/arc/arc.db` | SQLite database file path |
| `--admin-token` | `$ARC_ADMIN_TOKEN` | Admin bearer token for rule approvals, overrides, and baselines |
| `--agent-token` | `$ARC_AGENT_TOKEN` | Read/report-only bearer token (`403` on governance mutations) |
| `--token` | `$ARC_SERVER_TOKEN` | Legacy single bearer token (treated as admin token if `--admin-token` is unset) |
| `--signing-secret` | `$ARC_SIGNING_SECRET` | HMAC-SHA256 signing key for cached `.arch/cache/policy.json` bundles |
| `--stdio` | `false` | Serve MCP over stdin/stdout instead of starting an HTTP listener |

## Running with Docker

The repository includes a multi-stage [Dockerfile](../Dockerfile) that exposes port `8910` and persists SQLite data under `/data`. Bind to loopback by default, and set `ARC_ADMIN_TOKEN` and `ARC_AGENT_TOKEN` before opening the port to other machines:

```sh
docker build -t arc .
docker run -d \
  --name arc \
  -p 127.0.0.1:8910:8910 \
  -v arc-data:/data \
  -e ARC_ADMIN_TOKEN="replace-with-admin-secret" \
  -e ARC_AGENT_TOKEN="replace-with-agent-secret" \
  -e ARC_SIGNING_SECRET="replace-with-hmac-secret" \
  arc
```

Check health via `GET http://127.0.0.1:8910/healthz`.

## Web UI and HTTP API

- **Web UI (`/`):** lists repositories reporting via `arc sync` ordered by health score, shows interactive component import graphs and grouped check findings, lets admins adjust analyzer modes or baseline legacy findings, and provides a human approval queue for proposed rules.
- **Health:** `GET /healthz`
- **Repository views:** `GET /api/repos`, `GET /api/repos/<name>/graph`, `GET /api/repos/<name>/embed`, `POST /api/repos/<name>/snapshot`
- **Rules and policy bundles:** `GET /api/rules`, `POST /api/v1/rules/propose`, `GET /api/bundle`

## Offline local rule cache

When `ARC_SERVER_URL` is configured (in the environment or `~/.config/arc/tokens.env`), running `arc sync` pushes the repository snapshot and refreshes two local caches:

- Approved rules bundle in arc's git cache directory (`.git/arc-cache/rules-bundle.json`)
- Signed per-repo analyzer policy in `.arch/cache/policy.json`

`arc gate` and `arc hook` read these local caches with no network I/O. Candidate rules proposed by agents never enforce until explicitly approved by an admin in the Web UI.

## MCP server

`arc serve` exposes MCP (JSON-RPC 2.0, protocol `2025-03-26`) over Streamable HTTP at `/mcp` or over stdio via `arc serve --stdio`.

### Tools

| Tool | Description |
|---|---|
| `arc_get_architecture` | Return stored LikeC4 source, graph JSON, registry concepts, and health score for a repository (or list all repositories) |
| `arc_suggest_tile` | Suggest `allowed_paths` and `read_only_interfaces` for a task based on a repository's stored registry |
| `arc_repo_findings` | List stored audit and gate findings for one repository or across all repositories |
| `arc_get_standards` | Return the approved engineering standards rule bundle for a project type |
| `arc_propose_rule` | Submit a candidate rule to the human approval queue (does not enforce until approved) |

Example MCP client configuration (Streamable HTTP):

```json
{
  "mcpServers": {
    "arc": {
      "url": "http://127.0.0.1:8742/mcp",
      "headers": {
        "Authorization": "Bearer ${ARC_AGENT_TOKEN}"
      }
    }
  }
}
```

Example stdio configuration:

```json
{
  "mcpServers": {
    "arc": {
      "command": "arc",
      "args": ["serve", "--stdio", "--db", "/path/to/arc.db"]
    }
  }
}
```

## Backup, restore, and upgrade

- **Backup:** run `sqlite3 /path/to/arc.db ".backup /path/to/arc-backup.db"` (safe while running) or copy the database file after stopping `arc serve`.
- **Restore:** stop `arc serve`, replace the SQLite database file with your backup, and restart `arc serve`.
- **Upgrade:** stop `arc serve`, replace the `arc` binary (or rebuild the Docker image), and start `arc serve` against the same `--db` path.
