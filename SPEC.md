# arc — v1 specification

`arc` keeps agent-built codebases from outgrowing their architecture. It is a
single deterministic CLI (Go, one static binary) that reads a per-repo
architecture registry and:

- tells an agent, cheaply and at the moment it matters, which concept owns the
  code it is touching and what already exists (`brief`, `place`, `find`,
  harness hooks);
- fails commits and CI when new code lands without an owner, when boundaries
  are crossed, when flags or scheduled removals expire, or when oversized code
  is added (`gate`);
- protects installed third-party modules: writes inside them are refused,
  and the gate fails when one is edited or left unwired (`modules`);
- checks beads against the registry and enriches them when beads is installed
  (`triage`);
- produces a deterministic drift report for an architect agent (`audit`).

Background and rationale: `../AGENT_ARCHITECTURE_GUARDRAILS.md`.

## Principles

1. **No model calls.** arc never invokes an LLM or an agent CLI. Where judgment
   is needed (`audit --prompt`), arc prints a prompt with data embedded and the
   caller decides what runs it.
2. **Agent agnostic.** All logic lives in the binary. Harness integrations are
   thin adapters that call `arc hook <harness>`. Enforcement that every agent
   hits regardless of harness lives in git hooks and CI.
3. **One source of truth.** `.arch/registry.yaml` is authoritative.
   `ARCHITECTURE.md` contains a rendered section generated from it; the
   pre-commit gate keeps that section current.
4. **Beads optional, first class when present.** arc talks to beads only
   through the `bd` CLI. If `bd` is missing or the repo has no workspace, bead
   features are skipped with a notice, never an error.
5. **Wrap, don't reimplement.** Dead-code and lint tools (`deadcode`,
   `staticcheck`, `knip`, `vulture`, …) are run as configured commands.
6. **Incremental adoption.** Checks that would flag pre-existing problems
   compare against the base ref or a baseline file, so a messy repo can adopt
   arc without fixing everything first.

## Enforcement layers

| Layer | Mechanism | Reaches |
|---|---|---|
| CI | `arc gate --base origin/main` | Every agent and human; authoritative |
| Pre-commit | `arc gate --staged` (installed by `arc init`) | Every local committer |
| Harness hooks (before writes, after shell commands) | `arc hook claude\|codex\|opencode` | Agents in supported harnesses; earliest feedback |
| Instructions | Snippet in `AGENTS.md` / `CLAUDE.md` | Everything that reads instructions |

A harness without hooks loses only early feedback, not enforcement.

## Repository files

```
.arch/
  registry.yaml          # source of truth
  baseline/              # accepted pre-existing findings, per check
    deadcode.txt
  cache/                 # gitignored: hook session state
ARCHITECTURE.md          # prose + <!-- arc:begin --> … <!-- arc:end --> rendered block
AGENTS.md / CLAUDE.md    # arc snippet between <!-- arc:begin/end --> markers
```

## Registry schema (`.arch/registry.yaml`)

```yaml
version: 1

system:
  name: vapula
  summary: |
    3-5 lines: what the system does and for whom.
  likec4:                      # optional: how arc sync's map joins the operation map
    extends: hostId.vapula     # operation-map element to extend (dotted LikeC4 id)
    deployment:                # optional: environments the system runs in
      - id: homelab            # LikeC4 id: letters, digits, _
        title: Homelab
        nodes:
          - id: worker         # a role, never a VM host name
            title: Job worker
            description: Runs queued jobs in containers.

non_goals:
  - id: no-web-ui
    text: No browser UI; operators use the CLI and Gitea.
    keywords: [web ui, dashboard, frontend, react]   # used by triage

ignore_defaults: true       # also ignore registry.DefaultIgnore (see below)
ignore:                     # never subject to placement checks
  - "**/*_test.go"
  - "vendor/**"
  - "docs/**"

concepts:
  - id: goal
    name: Goal
    summary: The only representation of an operator goal.
    paths: ["internal/workgraph/**"]      # files this concept owns
    storage: [work_nodes]                 # tables / collections / buckets
    env: [WORKGRAPH_DB_URL]               # env var names owned
    aliases: [goal, objective, target]    # used by triage and brief lookup
    # why it exists; gate requires it on concepts a change adds:
    reason: Goals were split across three tables; one model ends that.
    rules:                                # short, agent-facing
      - Goals are work_nodes with kind=goal; no separate goals table.
    draft: false                          # true = proposed by arc init --scan
    kind: entrypoint                      # optional: entrypoint | data | deploy
    talks_to:                             # optional runtime links (not imports)
      - {to: scheduler, via: "HTTP /api/jobs"}   # to: concept id; via: how
    tests: ["e2e/goals/**"]               # optional: test files arc cannot link itself
    hub: "shared by all tool groups"      # optional: written reason to skip AUDIT-HUBS fan-in

  - id: shared
    name: Shared utilities
    summary: Small helpers with no domain meaning.
    paths: ["internal/util/**"]
    rules: [Nothing domain-specific; if it names a concept it belongs there.]

boundaries:
  - id: writes-through-actions
    from: ["internal/api/**", "internal/hermes/**"]
    deny: ["internal/store/**"]
    reason: All writes go through internal/actions.

flags:
  - name: USE_NEW_SCHEDULER
    concept: scheduler
    purpose: Gate the v2 scheduler during rollout.
    expires: 2026-12-01
    bead: vap-123

removals:
  - id: old-queue
    what: internal/queue (v1 job queue)
    paths: ["internal/queue/**"]
    replaced_by: scheduler
    remove_by: 2026-11-15
    bead: vap-130

modules:                       # installed third-party code (see "Modules")
  - id: CursorKit              # unique among modules
    summary: Push/pop stack that owns the mouse cursor mode.
    paths: ["addons/CursorKit/**"]   # installed files; may be empty (go modules)
    covers:                    # what it replaces; matched by find, brief, triage
      - a stack of mouse-mode owners for menus and overlays
    entry: [InputModeManager.Instance, InputModeManager.Push]  # public surface
    import: ""                 # go import path; wiring via go list -deps
    rules: [Configure it through its autoload; never edit files under addons/CursorKit.]
    source: artifactory        # free text: who manages this entry

limits:
  file_lines: 1000
  function_lines: 150          # enforced for Go natively in v1
  include_generated: false     # optional: also judge generated files (see "size")

checks:                         # external tools, run by gate
  - id: deadcode
    command: ["deadcode", "./..."]
    baseline: true              # only findings beyond the baseline fail
  - id: staticcheck
    command: ["staticcheck", "./..."]
    baseline: true

beads: true                     # repo tracks work in beads (snippet bead line)

leaks:                          # optional: the gate's leaks check (see "leaks")
  visibility: public            # public | private (default private)
```

`ignore_defaults: true` adds `registry.DefaultIgnore` to `ignore` (arc-yhi):
test files and fixtures for Go, Python, JS/TS, C# and GDScript; `vendor/`,
`node_modules/`, `__pycache__/`, `architecture/`; `docs/`, root `*.md`,
`README*`, `LICENSE*`; tool and harness metadata directories (`.arch/`,
`.beads/`, `.worktrees/`, `.claude/`, `.codex/`, `.github/`, `.gitea/`,
`.forgejo/`, `.vapula/` and similar), `.gitignore`, `.fleet.json`,
`.deploy.json`; lockfiles at any depth and minified bundles; root build
manifests (`Dockerfile*`, compose files, `Makefile`, `go.mod`,
`pyproject.toml`, `Cargo.toml`, `package.json`, `project.godot`) and Godot
`.uid`/`.import` files; and at any depth (arc-7ni) .NET solution, project
and tool manifests (`*.csproj`, `*.fsproj`, `*.vbproj`, `*.sln`, `*.slnx`,
`Directory.Build.props`/`.targets`, `Directory.Packages.props`,
`global.json`, `nuget.config`, `.config/dotnet-tools.json`,
`Properties/launchSettings.json`), nested `package.json` and
`tsconfig*.json`, and editor, lint, format and runtime-version files
(`.editorconfig`, `.dockerignore`, `.devcontainer/`, `.vscode/`, `.husky/`,
`.nvmrc`, `.node-version`, `.npmrc`, `.tool-versions`, `.python-version`,
`.prettierrc*`, `.eslintrc*`, `.oxlintrc.json`, `.stylelintrc*` and their
ignore files). The same key makes tool configuration need no owner
(`registry.ToolConfig`: `*.config.{ts,mts,cts,js,mjs,cjs}` at any depth,
`appsettings*.json`, `.storybook/`): `place` reports such a file, when no
concept owns it, as `config` (`<path>: tool configuration (needs no
owner)`, exit 0), and placement and the audit's unowned list skip it, but
unlike an ignored file every other check still judges it, so a secret in a
`vite.config.ts` is still reported by `leaks`; test-runner configuration
(`playwright.config.ts`) counts as a test file. `arc init` writes the
key, so a new registry stays short. A registry without it is unaffected: older registries carry their own copy of the list. Turning it on widens the
ignore list, so it needs approval like any other widening. arc binaries
older than v0.3.10 reject the key (unknown keys are errors).

A registry that does not parse stops every command with exit 2. The error
quotes the source line the YAML parser reports and, for the common mistakes
(an unquoted `: ` in a value, a tab, an unclosed quote or list, a
misaligned line, a misspelled field), says what usually causes it (arc-x72).

Validation rules (`arc validate`, also run by `gate`):

- ids unique; every `concept` reference resolves;
- every glob in `paths`, `from`, `deny` matches at least one existing file,
  except `removals[].paths` after the removal is done (then the entry must be
  deleted, see gate);
- no file is owned by more than one concept (most specific glob does not win;
  overlap is an error, so ownership stays unambiguous). Files under a module
  path are left out of this check: module paths take precedence over concept
  paths (see "Modules"), so a concept and a module never overlap, and two
  concepts that meet only inside a module path do not either;
- `expires` / `remove_by` are valid dates;
- `concepts[].kind`, when set, is `entrypoint`, `data` or `deploy`; each
  `talks_to` entry has a `to` naming another existing concept (not the
  concept itself, no `to` twice in one concept) and a non-empty `via`;
- every `concepts[].tests` glob is valid and matches at least one file.
  `tests` grants no ownership and is left out of the overlap check: several
  concepts may list the same test files;
- `beads`, when present, is a boolean (default `false`);
- `leaks.visibility`, when set, is `public` or `private`;
- `modules`: unknown keys in an entry are errors, like everywhere else; `id`
  is required, unique among modules and matches `[A-Za-z0-9][A-Za-z0-9._-]*`
  (upper case allowed, so a module keeps its own name); every `paths` glob
  matches at least one repository file, where a git submodule's gitlink path
  `dir` counts as a match for `dir/**` (and for any glob that matches `dir`
  itself); no file is under the paths of more than one module; each entry
  has at least one of `entry` and `import`.

### Modules

A module is installed third-party code the project uses but never edits: a
vendored copy, a git submodule, or a Go module (which lives outside the repo,
so its `paths` are empty). Any tool or person may write module entries; arc
reads nothing but the registry. Field names are lowercase and identical in
YAML and in `--json` output (`id summary paths covers entry import rules
source`); `--json` omits empty fields.

- **Precedence.** Module paths win over concept paths. A concept glob such
  as `**` may cover a module's folder, but a file under a module path
  belongs to the module: `Owner(path)` returns no concept for it and
  `ModuleOf(path)` returns the module. Matching uses the same globs as
  concepts, and `dir/**` also matches the gitlink path `dir` of a
  submodule, so the gitlink itself is a module path.
- **Exemptions.** Third-party code is not judged by the project's rules.
  Module paths are exempt from `placement` and `size`, from
  the post-shell unowned feedback and from `arc audit`'s unowned files.
  `place` reports them as `module`. A clone whose two sides are both under
  module paths is dropped by `dupl`/`jscpd` in the gate, `arc baseline` and
  `audit`; a clone between a module file and a project file is kept, since
  copying module code is what modules exist to prevent.
- **Ignore.** `.gitmodules` is a built-in ignore, because `git submodule
  add` writes it. A module path that is also ignored is still a module:
  module protection is checked before ignore.
- **Word matching.** `brief` and `triage` match modules against text with
  `arc find`'s tokenizer (lowercase, camelCase and `snake_case` split,
  stopwords dropped, crude stemming). A `covers` phrase matches text when at
  least two distinct tokens of the phrase, and at least half of them, occur
  in the text. An `entry` matches when its leading identifier (the text
  before its first `.`, or the whole entry when there is none) occurs in the
  text as a whole word, case-insensitively.
- **Wiring.** A module is wired by one of two tests, chosen by `import`:
  - when `import` is set, only when `go list -deps` of the repository's main packages
    (`go list -f '{{if eq .Name "main"}}{{.ImportPath}}{{end}}' ./...`, then
    `go list -deps <mains>`, with network and toolchain downloads off as for
    `boundaries`) lists `import` or a package under `import/`. The text
    match below is not used for such a module: a Go entry's leading
    identifier is its package name, which occurs in `go.mod`'s `require`
    line and in `go.sum` whenever the module is installed, whether or not
    any program uses it;
  - when `import` is empty, when an `entry`, or its leading identifier (the whole entry when the text
    before its first `.` is empty, as in `.X`), occurs as a whole word in a
    repository file. Plain text, no language parsing: `\b` is put only on a
    side whose edge character is a word character (`[A-Za-z0-9_]`); a side
    that starts or ends with another character (`$Kit`, `@scope/pkg`) is
    bounded by a non-word character or the start or end of the text instead
    (`(?:^|[^\w])` before, `(?:[^\w]|$)` after). The files searched
    are repository files (tracked, or untracked and not git-ignored) that
    are not ignored. Here
    "ignored" means all of: git-ignored; arc's built-in ignores
    (`.arch/**`, `ARCHITECTURE.md`, `AGENTS.md`, `CLAUDE.md`, `.claude/**`,
    `.codex/**`, `.opencode/**`, `.agents/**`, `.gitmodules`); the registry's `ignore`
    globs; module paths; `*.md` files; files named `go.mod`, `go.sum`,
    `go.work` or `go.work.sum` (in any directory: they name installed
    modules, not uses of them); binary files (a NUL byte in the first
    8 KiB); and files over 1 MiB. Test files not covered by `ignore` count. Markdown is left
    out because documentation files print setup lines that would wire every
    module. The leading identifier counts because some modules are wired
    only through configuration: the Godot autoload line
    `InputModeManager="*res://addons/CursorKit/InputModeManager.cs"` in
    `project.godot` wires the entry `InputModeManager.Instance`. An entry
    equal to the module's folder name (`CursorKit` for
    `addons/CursorKit/**`) is wired by any mention of that path, such as a
    `res://addons/CursorKit/...` line, so installers should name a type or
    function instead.

  arc never runs project code to check wiring; runtime liveness is the
  caller's business.
- **Public surface.** Messages name a module's public surface as its `entry`
  list joined with `, `, or `import <import>` when `entry` is empty.

## Commands

All commands accept `--json`. Exit codes: `0` ok, `1` violations found, `2`
usage, configuration or environment error (including a failed `bd` call).

### `arc init [--scan] [--claude] [--codex] [--opencode] [--beads] [--dupl] [--jscpd] [--ci github|gitea|none] [--ci-runner LABEL] [--no-detect]`

Creates `.arch/registry.yaml` (a short skeleton of about 25 lines:
`version`, `system`, `ignore_defaults: true`, an empty `ignore`, `concepts`,
`limits` and `beads`; the schema lists the optional keys),
`.arch/.gitignore` for `cache/`,
the rendered block in `ARCHITECTURE.md`, the instruction snippet in
`AGENTS.md` (and `CLAUDE.md` if present), and the pre-commit hook (respecting
`core.hooksPath`). An existing pre-commit hook is kept: arc appends its own
block between `# --- BEGIN ARC ---` / `# --- END ARC ---` markers and
refreshes that block in place on rerun, so tools that manage their own
marker sections (e.g. beads) coexist. If the existing hook ends in an
unconditional `exec` or `exit`, the block could never run; arc then moves
the hook to `pre-commit.local` and installs a hook that runs it first.
Harness flags install the matching adapter: for Claude Code,
`.claude/settings.json` entries running `arc hook claude` on `PreToolUse`
(matcher `Write|Edit|MultiEdit|NotebookEdit`) and `PostToolUse` (matcher
`Bash`); for Codex, `.codex/hooks.json` entries running `arc hook codex` on
`PreToolUse` (`^apply_patch$`) and `PostToolUse` (`^Bash$`); for opencode,
the plugin shim, which forwards file-writing tools before they run and
shell tools after. Hook files are merged per event: an event that already
runs arc's command is left alone and a missing one is added, so rerunning
init on an older install adds the shell post-hook. Idempotent.

Plain `arc init` sets up everything that applies: each of `--claude`,
`--codex`, `--opencode`, `--ci`, `--scan`, `--beads`, `--dupl` and `--jscpd` that is not given on the command
line is detected, reading only the repository, `PATH` and git config:

- a harness when its project directory (`.claude/`, `.codex/`, `.opencode/`)
  exists or its CLI (`claude`, `codex`, `opencode`) is on `PATH`;
- the CI provider from the host of `git remote get-url origin`: `github.com`
  is `github`; GitLab (`gitlab.com`, `gitlab.*`) and `bitbucket.org` get no
  workflow; any other host is `gitea` (Gitea or Forgejo); no origin or a
  local path gets none;
- `--scan` only when init creates the registry and the repository has a file
  neither the default ignore list nor the built-in ignores cover;
- `--beads` (write `beads: true` in the new registry) only when init creates
  the registry and a `.beads/` directory exists. For an existing registry
  without `beads: true`, init prints a notice suggesting the field when
  `.beads/` exists (or `--beads` is given) and leaves the registry alone;
- the duplicate-code checks: `--dupl` when the repository has Go files and
  `dupl` is on `PATH`, `--jscpd` when `jscpd` is on `PATH`. A missing tool's
  line names its install command (`go install github.com/mibk/dupl@latest`,
  `npm install -g jscpd`).

Each enabled duplicate-code check is added to `checks` only when the
registry (new or existing) has no check with that id, as `{id: dupl,
command: ["dupl", "-plumbing", "."], baseline: true}` or `{id: jscpd,
command: ["jscpd", "--reporters", "xcode", "--no-colors", "--no-tips", "."],
baseline: true}`. The registry is edited as text, touching only the `checks`
lines, so comments survive: the items are appended to a block list,
replace a `checks: []` line, or start a new `checks:` key at the end. When
none of those applies (e.g. a non-empty flow list), or the edited file would
not parse to the same registry plus the new checks, init leaves the file
alone and prints the exact YAML to add. For each check it added, init then
records the baseline (`arc baseline <id>`), so only new duplicates fail.

Init prints one line per item before what it created, e.g. `detected claude:
.claude/ exists`, `not detected codex: no .codex/ and codex not on PATH`,
`flag ci: none (--ci none)`; `--json` lists them under `detected`. Only the
remote's host is printed, never its URL. A flag given explicitly wins over
detection for that item: `--claude=false` (likewise `--codex`, `--opencode`,
`--scan`) and `--ci none` opt out of one item, and `--no-detect` turns
detection off so only the given flags apply. When the
CI provider was detected rather than requested, an existing workflow file
without arc's marker is left alone with a notice instead of failing init.

`--ci github|gitea` writes `.github/workflows/arc.yml`, or for `gitea`
`arc.yml` in the first existing directory of `.forgejo/workflows`,
`.gitea/workflows` and `.github/workflows` (Forgejo, and Gitea for the last
two, runs only the first that exists), else `.gitea/workflows/arc.yml`. An
arc-managed `gitea` workflow left in a directory the host now skips is
removed. The gate job runs on `ubuntu-latest`, within 15 minutes;
`--ci-runner LABEL` sets another label, such as that of a runner for light
checks, so the gate does not queue behind long test jobs (arc-0s6). For
`gitea`, `ARC_CI_RUNNER` (environment or `~/.config/arc/tokens.env`) sets it
for every repository of a machine.
The workflow runs `arc gate --base
origin/<target>` on pull requests (with `ARC_APPROVED` from the
`arch-approved` label, rerun on label changes; see `approval`), checking out with full history.
The workflow installs arc with `actions/setup-go` and `go install
github.com/Yalton/arc/cmd/arc@<version>`, pinned to the version of the arc
that wrote it; when that arc is not a release build (`dev`, a
pseudo-version, `+dirty`) it installs `@latest` and init prints a notice.
Rerunning init with a newer arc moves the pin. The file's first line
is an arc marker comment: rerun refreshes a marked file and refuses to touch
an unmarked one.

`--scan` proposes one `draft: true` concept per top-level package directory
(per second-level directory under a conventional root such as `src/`,
`internal/` or `packages/`), with `paths` filled in. A feature container
inside such a directory, up to three levels down (a directory named
`features`, `feature`, `domains`, `areas` or `slices`, case-insensitive,
with at least two subdirectories holding code: `src/App.Api/Features/*` in
.NET, `src/features/*` or `web/src/features/*` in a React app), gives one
draft per feature subdirectory; the enclosing directory's draft then owns
the rest through globs that never reach into a feature (`dir/*` for loose
files, `dir/**` per sibling subtree), so drafts still never overlap
(arc-e1s). A draft glob whose files include no program code (by extension:
data, fonts, images, HTML templates, JSON fixtures) is not proposed as a
concept: it is written to `ignore` under a comment and named in a notice,
so asset and data folders neither become concepts nor fail placement.
When an unsplit draft has four or more subdirectories each holding 300 or
more lines of code, init prints a notice naming them, since that is the
sign the draft is several concepts. Drafts are meant to be refined by a human or an
architect agent; `gate` warns while drafts exist. A draft holding a script
run directly that has no shebang line (Python with an
`if __name__ == "__main__"` guard, Go `package main`, JavaScript checking
`require.main === module` or `import.meta.main`), or a file a
`package.json` script runs (`node tools/gen.mjs`, `tsx scripts/x.ts`,
arc-8qb), is proposed with
`kind: entrypoint` and a comment naming the script, so `AUDIT-DEAD` does not
flag it; the owner confirms or removes it with the rest of the draft
(arc-jt6). An `index.html` no draft owns (the root page of a Vite app) is added
to the paths of the draft owning the module its `<script type="module"
src>` loads, and root-level tool configuration (`vite.config.ts`) is not
counted among the root files left unowned (arc-8qb).

### `arc place <path>...`

For each path: the owning concept, or exit 1 with "unowned" and the three
closest concepts (by shared path prefix, then alias match on path segments).
Ignored paths report `ignored`. Besides the registry's `ignore` list, arc
always ignores the files it manages or installs: `.arch/**`,
`ARCHITECTURE.md`, the root `AGENTS.md` and `CLAUDE.md`, the harness
adapter directories `.claude/**`, `.codex/**` and `.opencode/**`, the
shared agent-skill directory `.agents/**`, and `.gitmodules`. A path under a module (checked first) reports status
`module` with the module id, as `<path>: module <id> (installed; use, never
edit)`, exit 0 (`brief.Place` returns `StatusModule`).
Test code no concept owns (any file `registry.IsTest` recognises: specs,
test-runner configuration, and everything under a `test/`, `tests/`,
`testdata/`, `__tests__/`, `e2e/` or `cypress/` directory, such as e2e
global setup and page objects) reports `test`, as `<path>: test code (needs
no owner)`, exit 0 (`brief.Place` returns `StatusTest`, arc-clo). Placement
and the audit's unowned list skip it with or without `ignore_defaults`, but
unlike an ignored file it stays subject to the other checks (size and leaks
still judge it). An owner
wins: a concept whose paths cover a test file still owns it.

### `arc brief [<path>... | --bead <id> | --concept <id>]`

Prints the agent-facing context for the given scope, sized to stay small
(target under 1,500 tokens for one concept):

- system summary (one line), relevant non-goals;
- each owning concept: summary, rules, storage, env, and what it already
  provides: the exported symbols of its non-ignored, non-test files (Go
  exported funcs, types, consts, vars and methods as `Type.Method`; Python
  top-level `def`/`class` not starting with `_`; TS/JS `export`ed
  function, class, const/let/var, interface, type and enum; Rust `pub` and
  `pub(crate)` fn, struct, enum, union, type, trait, const and static items
  at module level (inline modules included, `#[cfg(test)]` items skipped)
  and `pub` methods and consts of inherent impls as `Type.name`), with the first
  sentence of each doc comment or docstring. Text lists up to 25 names per
  concept grouped by file, methods cut first, then `+N more`; `--json` has
  every symbol with kind, doc, file and line;
- boundaries whose `from` matches the paths;
- active flags and pending removals touching those concepts;
- a Modules section (below) with the modules relevant to the scope.

With no arguments, prints the whole registry in compact form (the
"always-loaded" view, target under 4,000 tokens; warns if exceeded). It
omits provides and ends with a line pointing to `arc brief <path>` and
`arc find` for them.
`--bead` resolves concepts from the bead's text via aliases and paths.

The Modules section starts with the header line `Modules (installed; use,
never edit):` and lists each module as `<id> — <summary>`, then an
indented `entry:` line (its public surface, see "Modules") and a `rules:`
line when it has rules. Which modules it lists:

- the bare `arc brief`: every module;
- a scoped brief (paths, `--concept`, `--bead`): each module that owns one
  of the paths, and each module whose `covers` or `entry` matches (see
  "Word matching") the owning concepts' summaries or, for `--bead`, the
  bead's text.

The section is capped at 800 tokens (the brief's estimate, text length / 4),
counting its header line: modules are added in registry order until the
next would pass the cap, and the rest are cut with a final line `(N more:
arc brief --modules)`. The first module is always shown, even when it alone
passes the cap. Entries are joined with `, ` and rules with `; `. `arc
brief --modules` prints every module with no cap and nothing else; it takes
no other scope (exit 2). `--json` has a `modules` list of the entries shown
and `modules_more` with the count cut. With no modules in the registry the
section and its fields are absent.

### `arc find <words>...`

Ranks installed modules, concepts and exported symbols (the provides of
`arc brief`) against the words, so an agent checks for existing code before
planning new code.
Deterministic: words are lowercased, split at camelCase and `snake_case`,
stopwords dropped and crudely stemmed (`s`/`es`/`ies`, `ing`, `ed`, a final
`e`), so `parsing labels` meets `parseLabel`. Each query word scores once,
at the best field it matches; an exact token match counts in full, a prefix
match (shorter token at least 4 letters) half:

| Target | Field | Weight |
|---|---|---|
| symbol | name | 6 |
| symbol | doc | 3 |
| symbol | file path segments | 2 |
| concept | id, name, aliases | 6 |
| concept | summary, reason, rules | 2 |
| module | id, entry | 6 |
| module | covers | 4 |
| module | summary, rules | 2 |

Module `entry` values are split at `.` as well as camelCase. Prints up to 3
modules by score (then registry order) first, since a module hit means the
work is already installed, as `- <id> [module]: <summary> [why]; use this;
do not reimplement`; then up to 3 concepts by score (then registry order)
with why they matched (`label (alias)`), then up to 10 symbols by score,
then shorter name, file and line, as `file:line Name - doc (concept)`;
symbols under a third of the best score are dropped. Files under module
paths have no concept, so their symbols are never listed. `--json` adds
`modules`, each with `id`, `summary`, `entry`, `score`, `why`, `"kind":
"module"` and `"note": "use this; do not reimplement"`. Exit 0 with results
(a module hit alone counts), 1 when nothing matches, 2 with no words.

### `arc gate [--base <ref> | --staged | --all] [--only <check>...] [--verbose] [--timeout <duration>]`

Runs deterministic checks against the change set (diff vs base, or staged).
With no mode flag it judges uncommitted work against `HEAD`: staged and
unstaged changes plus untracked, non-ignored files. The pre-commit hook uses
`--staged`; CI uses `--base`. Gate takes no path arguments (exit 2 names
them and points to `place`/`brief`); giving two mode flags is also exit 2.
With `--all` the text output is a review of the whole tree: findings are
listed by check with defects first (`leaks`, `boundaries`,
`analyzers`, `standards`, `rules`, `size`, ...) and `placement` last, and
the summary line counts them per check (`gate: 3 error(s), 2 warning(s)
(leaks 1, analyzers 2, placement 2)`); `--json` keeps run order (arc-7ni).

**Generated files are repaired, not judged.** `--staged` first brings two
blocks up to date in the index: the registry view in `ARCHITECTURE.md` and
the system's LikeC4 map. It uses the staged registry and the staged file
contents (imports resolve against the working tree, as in `boundaries`), adds
exactly the files it changed to the commit, and names them on stderr. Only
the text between arc's markers changes, so unstaged work in the same file
stays unstaged; the working copy gets the same block unless it already holds
another one. Files that are untracked, hand-written (no markers) or ambiguous
are left alone, a commit that changes nothing stays empty, and `--only`
without `registry` skips the step. A staged registry that cannot be read is an
error (exit 2); an invalid one is refused by `registry` and refreshes
nothing. `--base` and `--all` never write and never report an old
copy: CI cannot repair it, and an old copy is not worth a red pull request.
Nothing stays old for long, because every commit through the hook refreshes
both files whatever it changes, so a merge, rebase or web edit that left one
behind is caught up by the next commit.

Older registries and baselines may hold entries for checks arc no longer runs
(`structure` counts, `analyzers` settings for `outside-adapters`,
`undocumented-interfaces` or `dead-code`); they are accepted and ignored.
`storage` and `env` list what a concept owns for `brief`, `find`, the rendered
view and `audit`; `env` also tells `scattered-config` which direct reads are
declared, and that analyzer never reports a line that reads only standard
variables (`CI`, `PATH`, `HOME`, `TMPDIR`, `NODE_ENV`, `GITHUB_ACTIONS` and
the like; arc-knj). Nothing requires a table or variable to be listed. Unreferenced
components (`AUDIT-DEAD`) are listed by `arc audit` and `arc sync` only.

A check still running after 5 s prints `arc gate: <check>: still running
after 5s` on stderr, and its run time when it ends, so a slow gate does not
look like a hang; `--verbose` prints every check's run time. `--timeout
<duration>` (Go syntax, e.g. `2m`; default no limit) stops the gate with
exit 2 and `gate: timed out after <duration>, in check <check>` when the
deadline passes. Progress lines never go to stdout, so `--json` output is
unchanged.

| Check | Fails when |
|---|---|
| `registry` | registry invalid |
| `placement` | an added non-ignored file is owned by no concept and is neither tool configuration nor test code |
| `boundaries` | an import in a changed file crosses a `deny` boundary (Go via `go list -json`; Python and TS/JS via import-line parsing) |
| `flags` | a flag is past `expires` |
| `removals` | a removal is past `remove_by`; or its paths no longer exist but the entry remains (delete the entry) |
| `size` | a changed file exceeds `file_lines`, or a touched function exceeds `function_lines`; a file or function already over its limit at the comparison commit fails only when it grows |
| `modules` | a file under an installed module changed, a submodule module has local changes, `go.mod` replaces a module's `import`, or a module is not wired (below) |
| `checks.*` | an external command reports a finding not in its baseline (compared as a multiset: a finding fails when its normalized form occurs more times than in the baseline); for the duplicate-code ids `dupl` and `jscpd` the message is `duplicates existing code: <line>; extend or reuse the existing code instead of copying` |
| `reasons` | the change adds a non-draft concept (or turns a draft into one) without a `reason`; skipped when the comparison point has no registry (adoption); with `--all`, every non-draft concept needs one |
| `approval` | `--base` only: the registry change is structural (below) and the pull request lacks the `arch-approved` label |
| `leaks` | an added line carries a secret, email address, phone number, `.lan` host name, private IP address, home or workstation path or one of the owner's personal names, in a class the repository's visibility blocks (see "leaks"); in a public repository with `--base`, a commit message from the merge base to HEAD carrying one of the message classes does too, as does a commit whose author or committer address is not on the allow list |
| `drafts` | warning only: draft concepts exist; in diff modes only when the change touches the registry or a draft's files (arc-fkf); `--all` lists every draft |
| `baseline` | never fails: an info line when `.arch/baseline.json` has file entries for paths the repository no longer has, naming `arc baseline --builtin` to drop them without approval (arc-u6e) |

Import resolution (`internal/imports`, shared by `boundaries` and the audit
graph) resolves a TS/JS bare specifier, after relative ones, in this order:
the nearest `tsconfig.json` above the file that declares `compilerOptions.paths`
or `baseUrl` (following relative `extends`; `paths` patterns with one `*`,
targets relative to `baseUrl`, else to the declaring file; a child's `paths`
replace its parent's); then a workspace package named in the repository root's
`pnpm-workspace.yaml` `packages` globs or `package.json` `workspaces` (a bare
name resolves to the package directory, `name/sub` to `sub` or `src/sub`
inside it when that exists, else to the directory). A target that does not
exist leaves the specifier external.

C# is charged from `using` directives and also from types written out in
full on code lines (`Game.UI.PauseMenu.Open()`, `global::Game.UI.Theme`, or
`UI.PauseMenu` relative to a namespace the file declares): the longest
prefix that is an indexed namespace is taken, and the directory that
declares the next segment as a type in it is charged at the lines that name
it. A type declared in several directories (a partial type) charges none;
when no directory is known to declare it, a namespace declared in one
directory is charged as a `using` would be (arc-qqx).

`modules` runs in every mode and reports, with fixed messages (the finding's
`path` holds the file, submodule directory or `go.mod`, and `entry` the
module id):

- `module <id>: file changed under module path`: a file modified or
  deleted in the change set under the paths of a module that exists in the
  comparison point's registry (the base for `--base`, `HEAD` for `--staged`
  and working mode). A change set that adds the module entry is installing
  it, so its files are not findings, and neither is a moved submodule
  pointer (the gitlink itself): committing inside a submodule only moves
  the pointer, and the hook already denies writes there. Added files are
  not findings either, because tools generate files next to installed
  ones (Godot writes `*.uid` and `*.import` files beside a kit's scripts
  and assets when it imports them); the hook still denies agent edits and
  new files under module paths. This catches edited vendored copies. `--all` has
  no change set and skips this sub-check, so installed files are never
  findings there. With `ARC_APPROVED=1` (set by CI from the `arch-approved`
  label exactly as for `approval`) this sub-check is skipped with the same
  info line `approval` prints, so a deliberate vendored upgrade can land;
  the other three sub-checks still run;
- `module <id>: submodule has local changes`: a gitlink under a module's
  paths whose submodule work tree has modified tracked files (`git -C <dir>
  status --porcelain --untracked-files=no` prints anything). Untracked
  files are left out for the same reason as added files above: generated
  `*.uid` and `*.import` files are not edits. The superproject tracks only
  the gitlink, so this is how edits to a submodule kit are caught. A submodule that is
  not checked out (no `.git` in `<dir>`) is skipped;
- `module <id>: go.mod replaces <import>`: a tracked `go.mod` outside module
  paths has a `replace` directive (single or in a block, spaced or not, as
  in `replace(` or `a=>b`) whose left side is the module's `import` or a
  path prefix of it at a `/`; one finding per `go.mod` and module;
- `module <id>: not wired (no reference to <entries> outside module paths)`
  for a module without `import`, `module <id>: not wired (no main package
  depends on <import>)` for one with it: the module is not wired (see
  "Modules"); `<entries>` is the `entry` list joined with `, `. When `go
  list` fails for a module with `import`, the finding is the warning
  `module <id>: wiring not checked (go list failed)` instead. A submodule
  whose `git status` fails gives the warning `module <id>: submodule
  status not checked (<error>)` instead of stopping the gate. With `--staged`, a module
  absent from the `HEAD` registry is being installed by this commit and is
  not judged for wiring, so an install commit passes pre-commit; `--base`,
  working mode and `--all` judge every module.

The fix for the first two is to revert the edit and use the module's public
surface; for the last, reference it from the program's real entry point.

`approval` compares the registry at the merge base with the head and fails
each structural change with `needs human approval: <change>. A maintainer
approves by adding the arch-approved label to the pull request.` Structural
changes: an added concept, or a draft promoted to a concept; a `leaks.visibility`
of `public` lowered or removed (`leaks visibility lowered from public`); a removed
boundary, or one whose `deny` no longer covers a file it covered or whose
`from` now covers a file it did not; a rule removed from a concept (also by
removing the concept); a flag's `expires` or a removal's `remove_by` moved
later; a concept whose `paths` now own a file they did not; an `ignore`
list that now exempts a file it did not (built-in ignores count on both
sides); a `limits` value (`file_lines`, `function_lines`) raised, or
removed or set to 0 where the base had one (adding or lowering a limit is
not listed); a module entry removed (`module <id> removed`), or a module
whose `paths` no longer cover a file they covered (`module <id> paths
narrowed, no longer covering <file>`). Adding a module, or widening its
paths, is not listed: it adds a guardrail. An entry the head's baseline
file adds or raises over the merge base's (the comparison `arc baseline
--builtin` prints) is listed as `needs human approval: <n> baseline entries
added or raised (...)`, since baseline entries excuse findings in every mode;
lowering or dropping entries is not listed (arc-im0). (Rewording an existing rule
counts as removing it, so a pull request that only rewords a rule still
needs the label.) Coverage is judged on the files
in the head tree, gitlinks included. The check runs only with `--base` and
only when the base has a registry (adoption is not judged); pre-commit,
`--staged`, working and `--all` modes skip it, so local agents can still
propose such changes. With `ARC_APPROVED=1` it is skipped with an info line,
which is printed but counted as neither error nor warning. The CI workflows
set `ARC_APPROVED` through `env` from
`contains(github.event.pull_request.labels.*.name, 'arch-approved')` and
trigger on `pull_request` types `opened`, `synchronize`, `reopened`,
`labeled` and `unlabeled`, so adding or removing the label reruns the gate.
Gitea and Forgejo runners evaluate expressions with act, which supports
`contains()` and the `.*` object filter, and their `pull_request` payload
carries `labels`; this is read from the runner source and docs, not tested
on a live instance.

Pre-existing violations in untouched files do not fail `placement`, `size`
or `boundaries`; only the change set is judged. `size` also judges growth
rather than legacy size: a file, or a function matched by name, that was
already over its limit at the comparison commit passes while the change does
not make it longer (with an info line), so enrolling a repository with
oversized legacy files does not fail every commit that touches one
(arc-puk). A new file, one that crosses the limit and any growth fail;
ceilings stored in the ratchet baseline file, when present, take precedence.
`size` and `standards` also skip files that are not source
(`registry.IsNotSource`), whether or not the registry ignores them: lockfiles
at any depth (`package-lock.json`, `pnpm-lock.yaml`, `yarn.lock`,
`Cargo.lock`, `go.sum`, `poetry.lock`, `uv.lock` and similar), files under
`vendor/` or `node_modules/`, minified files (`*.min.js`, `*.min.css`,
source maps) and asset or editor-written data (`.gltf`, `.tscn`, `.tres`,
`.import`, `.uid`, `.svg` and similar) and log or fixture data (`.jsonl`, `.ndjson`, `.csv`, `.tsv`). The default ignore list (`ignore_defaults`)
covers the same lockfiles with `**/` globs (new repositories only).
`size` also skips generated files (`registry.IsGenerated`, arc-hnn): by
path, `*.Designer.cs`, `*.g.cs`, `*.g.i.cs`, `*.generated.cs`, and under a
`Migrations` directory EF Core's `<14-digit timestamp>_<Name>.cs`
migrations and `*ModelSnapshot.cs`; by content, a generator marker in the
first 2 KiB (`// Code generated ... DO NOT EDIT.`, `<auto-generated`,
`@generated`). `limits.include_generated: true` judges them again.
Built-in pattern rules (`base:hardcoded-*`, `bevy-rs:no-prod-unwrap`) skip
test code: files `registry.IsTest` recognises (Go, Python, JS/TS, GDScript,
C#, and Rust `*_test.rs`, `*_tests.rs`, `tests.rs`, `tests/` directories) and,
in Rust files, `#[cfg(test)]` items and `#[test]`/`#[tokio::test]` functions
(found by a lexical brace scan of the file as staged, best effort).
A rule with `crate_deps` applies to a Rust file only when the nearest
`Cargo.toml` above it lists one of those crates (or a sub-crate such as
`bevy_ecs` for `bevy`) in its `[dependencies]`, `[dev-dependencies]`,
`[build-dependencies]` or `[target.*.dependencies]`; `[workspace.dependencies]`
does not count. `bevy-rs:no-prod-unwrap` uses `crate_deps: [bevy]`, so plain
crates in a Bevy workspace are not judged by it (arc-bxj).
The graph analyzers (`cycles`, `god-hubs`, `layers`) are judged
against the comparison commit (`HEAD`, or the merge-base with `--base`):
the gate also runs them on that commit and drops each finding it already
had at the same or a higher metric, so deleting code from a module that is
already a hub passes. A finding that remains is new or worse because of the
change and is reported even when the component it names is not in the
change set, so adding an importer to a hub fails (arc-8oq).
`cycles` is also compared by
membership: a cycle whose components all sat in one cycle on the
comparison commit is a shrunk or split cycle and passes, even when its
attributed component changed; a cycle that gains a component fails
(arc-im0). `placement` and
`size` skip files under module paths, including a staged gitlink. `arc gate
--all` judges the whole tree (used by `audit`).

The checks with id `dupl` and `jscpd` are clone detectors. Their output is
canonicalized to one sorted line per clone, `<path>:<start>-<end>: duplicate
of <path>:<start>-<end>` (dupl `-plumbing` prints it; jscpd's xcode
reporter line `a.js:1:14: warning: Found 8 lines (1-9) duplicated on file
b.js (1-9)` is rewritten to it, and its `Found N clones.` and `time:`
summary lines are dropped). Formats verified with dupl (mibk/dupl, latest
as of 2026-10) and jscpd 5.4.2; other lines are kept as they are. A clone
with either side in a test file (Go `_test.go`, Python `test_*.py` and
`*_test.py`, JS/TS `.test.*`, `.spec.*` and `.cy.*`, test-runner
configuration such as `playwright.config.ts`, `vitest.config.mts` or
`jest.config.js`, or under a `test`, `tests`, `testdata`, `__tests__`,
`e2e` or `cypress` directory) or in a file the registry ignores is
dropped, in the gate, `arc baseline` and `audit` alike: table-driven tests
repeat by design. So is a clone with both sides under module paths
(third-party code). dupl reports a group of N copies as N pairs, so the
pairs between non-test copies of a group still fail.

Every failure message names the registry entry involved and the fix, e.g.
`internal/foo/x.go: unowned. Closest: goal (internal/workgraph), shared.
Extend one, or add a concept with 'arc concept add <id> --summary ... --reason ... --path <glob>'.`

### `arc baseline <check-id>`

Records the current findings of an external check as accepted. The baseline
file holds one normalized line per finding (line and column numbers, and
`<start>-<end>` line ranges, after a path stripped), sorted, duplicates kept. Any output is accepted, since linters
exit non-zero with findings, so the command reports added/removed counts and
prints up to 5 newly accepted lines (`added_sample` in `--json`) for a human
to check that the check is configured right.

### `arc baseline --builtin [--staged] [--only <checks>]`

Records the legacy findings of the built-in `size`, `standards`,
`boundaries` and `analyzers` checks over the whole tree in `.arch/baseline.json`, so a
repository enrolled with old debt can run `gate --all` on its default branch
and fail only what gets worse (arc-0d9). Per file it stores the line count
and longest function when over the limits, and the numbers of `standards`
and `boundaries` errors; per analyzer finding of error or warning
severity, its key (analyzer, code, component, path and message with numbers
removed) and metric.
Component entries already in the file are kept.
`--only <checks>` (comma-separated or repeated; `size`, `standards`,
`boundaries`, `analyzers`) records just those checks and keeps the entries
of the others as they are, so a repository records only the checks its CI
runs (arc-742). An unknown id is a usage error.

`--staged` records the tree in the index instead of the working tree, which is
what the pre-commit hook judges. Use it when unstaged work lies on top of the
commit: without it the recorded keys describe a tree that is not being
committed. The file is still written to the working tree, so stage it
afterwards (arc-u5q).

Under `gate --all`, a baselined file passes while it stays at or below its
line and function ceilings (a metric not recorded is held to the clean
limit); its `standards` and `boundaries` errors are reported as info while
each check's count stays at or below the recorded one, and all of them fail once it is exceeded,
since `--all` cannot tell which is new. Each recorded analyzer entry turns
one finding with the same key and a metric no higher into info. Diff-scoped
runs (`--base`, `--staged`) judge the change as before, except that a graph
analyzer finding the base comparison keeps (new or worse) is still turned
into info by a recorded entry that covers it, so an owner-approved baseline
unblocks a local commit (arc-im0); per-file analyzers and the other checks
are not excused this way. A renamed file is no new code: in diff-scoped runs
`standards` and `rules` drop a finding the file already had at its old path, with
the same rule and the same line, so a pure move passes; an edited line, or a
line only the new path forbids, still fails (arc-bdo).

Adding or raising an entry needs `ARC_APPROVED=1`; without it those
entries are not written, they are listed and the command exits 1. Lowering a
ceiling or dropping a fixed entry (including entries for files that no
longer exist) never needs approval, so rerunning the command after paying
down debt tightens the baseline; without approval it still writes the
lowered and dropped entries while additions wait, says so, and reports
`pending_approval` in `--json` (arc-u6e). An unchanged tree leaves the file
untouched.

### `arc render`

Rewrites the rendered block in `ARCHITECTURE.md` and the snippet in
`AGENTS.md`/`CLAUDE.md`. The snippet tells agents to run `arc brief` before
feature work and `arc find <what you need>` before adding a new file,
package or concept. When the registry sets `beads: true`, the snippet
gains a line telling agents to give new beads the `triage` template fields,
with `Concepts touched` listing registry concept ids separated by commas.
When the registry has modules, `ARCHITECTURE.md` gains a `### Modules`
table after the concepts, in registry order, with columns `| Module |
Summary | Paths | Entry | Rules |`: Module is the id, Summary one line,
Paths the globs in backticks joined with `, `, Entry the public surface
(see "Modules") with each entry in backticks joined with `, `, and Rules
joined with `; ` (`|` escaped as in the other tables). The snippet gains
these three
lines after its fixed rules, before the beads line:

```
- Use an installed module (listed by `arc brief`) before writing your own version of what it covers.
- Never edit files inside an installed module; configure or wrap it through its public surface.
- Wire every installed module into the program's real entry point.
```

The text is fixed and generic. With no modules the output is byte-identical
to a registry without the `modules` key.
Output depends only on tracked files (the registry and the managed files),
never on untracked state such as a `.beads/` directory, so every clone
renders the same.

### `arc concept add <id> --summary S --reason R --path GLOB... [--name N] [--kind K] [--rule R...]`

Appends a concept to the registry so agents need not hand-edit YAML
(arc-xza). `--summary`, `--reason` and at least one `--path` are required;
`--name` defaults to the id, capitalised. After the last existing concept
the entry is inserted as text, so the rest of the file is byte-identical;
an empty or flow-style `concepts` list is rewritten as a block. The result
is validated like `arc module set`: on any problem the previous file is
restored, the problems are printed and the command exits 1; an id already
in the list exits 2. On success it renders.

### `arc concept promote <id> --summary S --reason R [--name N] [--kind K] [--rule R...]`

Finishes a draft concept that `arc init --scan` proposed (arc-fkf): sets
the given fields (rules replace the draft's), removes `draft: true`,
validates and renders like `arc concept add`. Other entries and comments
are kept. An unknown id or a concept that is not a draft exits 2. Promoting
a draft is a structural change, so on a pull request it needs the
`arch-approved` label like any other (see `approval`).

### `arc module set|rm|list`

Writes and lists module entries, so a tool that installs third-party code
registers it without editing registry text itself.

- `arc module set <id> --summary S [--path G]... [--covers C]... [--entry
  E]... [--import P] [--rule R]... [--source S]` creates the entry, or
  replaces an entry with that id in place (same position; fields not given
  are cleared). A new entry is appended to `modules`, and the `modules` key
  is created at the end of the file when absent. `--summary` is required
  (exit 2 without it).
- `arc module rm <id>` removes the entry. An id not in the registry is a
  notice, exit 0, and nothing is written.
- `arc module list` prints one line per module (`<id> — <summary>`), exit 0
  even when there are none; `--json` prints `{"modules":[...]}` with the
  entries as in the registry (lowercase field names, empty fields omitted).
  Its presence is how other tools detect module support.

With `--json`, `set` prints `{"module":{...}}` (the entry as written) and
`rm` prints `{"removed":"<id>","existed":true|false}`; a validation failure
prints `{"problems":[...]}` with exit 1.

`set` and `rm` edit the YAML through `yaml.Node`, touching only the
`modules` entry concerned, so comments and the order of everything else
survive; arc never marshals the whole registry back to disk. After the edit
they validate the whole registry, as `arc validate` does. If validation
fails, the previous file is restored byte for byte, the problems are
printed, and the exit code is 1. On success they render, as `arc render`
does. No registry is exit 2 (run `arc init`).

### `arc hook <claude|codex|opencode> [<event>]`

Reads the harness's hook payload on stdin, answers in the harness's format.

- **Finding the registry:** the repository is `git rev-parse
  --show-toplevel` of the target (or cwd). When that has no
  `.arch/registry.yaml`, arc asks `git rev-parse
  --show-superproject-working-tree` (empty output, exit 0, outside a
  submodule) and uses the superproject only when it has a registry and the
  target, as a path relative to the superproject, is under the paths of
  one of that registry's modules. So a write inside a submodule kit finds
  the project's registry; a repository with its own registry that is
  itself a submodule keeps its own; and any other submodule (a plain
  vendored library, docs) has no registry, so arc stays silent there as it
  does in any repository without one. The superproject is only asked when
  the top-level's `.git` is a file (a submodule's or linked worktree's),
  not a directory. A target in a
  directory that does not exist yet resolves from its nearest existing
  ancestor. The target is then matched against modules and concepts as a
  path relative to the resolved root (for `addons/Kit/a.cs` written from
  inside the submodule, the superproject-relative path).
- **Before a file write/edit:** if the target is under a module's paths, new
  or existing, ignored or not, deny with `<path> is inside installed module
  <id>; do not edit it.`, then the module's `rules` joined with spaces, then
  `Use its public surface: <entry list>.` (see "Public surface"). This is
  the only deny besides placement. Otherwise, if the target is unowned and
  new, deny with the `place` message. Otherwise allow and attach `brief
  <path>` as added context, once per concept per session (session id from
  the payload; state in arc's cache directory, see "Local cache"). Creating a new file in an owned
  concept that was already briefed this session attaches that concept's
  provides again (a new file is where duplication starts). The first
  allowed write of a session, when the registry has modules, also carries
  the line `Installed modules (use, never edit): A, B — arc brief for
  details` (module ids in registry order), once per session; without a
  session id it comes with every allowed write. arc has no session-start
  hook (nor does opencode), so this is the session-start channel.
- **After any shell command:** find the files it changed, with one
  `git --no-optional-locks status --porcelain=v1 -z --untracked-files=all
  --no-renames --ignore-submodules=all` call compared with the session's snapshot of dirty paths
  (porcelain code, modification time and size per path, kept in the same
  cache-directory state file as the briefed concepts). A dirty path whose
  signature differs from the snapshot counts as changed; on the session's
  first shell command, when there is no snapshot yet, only paths modified
  in the last 10 minutes count, so files that were dirty before the session
  are not blamed on it. Deleted paths and non-regular files are skipped,
  except as below for module paths.
  Of the changed files:
  - a new file (untracked or added to the index) that no concept owns gets
    feedback listing the `place` message of each (at most 10, then a count):
    move it into an existing concept's paths or register an owner. The
    command already ran, so this cannot deny; Claude Code gets it as the
    `PostToolUse` `{"decision": "block", "reason": ...}` feedback (the
    command's output is kept); Codex and opencode get it as added context,
    because Codex's `PostToolUse` block replaces the command's output with
    the reason and opencode's `execute.after` has no feedback channel. A
    pre-existing unowned file the command only modified is allowed, as
    before a write;
  - owned files get the same added context as a write: the brief of each
    concept not briefed this session, and a concept's provides again for a
    new file in an already briefed concept;
  - a modified or deleted tracked file under a module path (a vendored
    copy) gets feedback, on the same channel as unowned files: the
    pre-write deny reason followed by `Revert the change.` A deleted file
    has no modification time, so it counts as changed when its porcelain
    code differs from the snapshot, and not on the session's first shell
    command. A new file (untracked or added to the index) under a module
    path gets none, as in the gate: tools generate files there (Godot's
    `*.uid` and `*.import`), and the pre-write hook still denies files an
    agent writes;
  - submodules are not in the status above (`--ignore-submodules=all`
    keeps git from visiting every submodule work tree on each command).
    When the snapshot registry (below) has modules, arc lists the gitlinks
    (`git ls-files -s`) and, for each checked-out one under a module's
    paths, runs `git -C <dir> status --porcelain --untracked-files=no`, as
    the gate does; a registry with no modules runs neither. When that prints
    anything and differs from what the session last recorded for the
    submodule, the feedback is `module <id>: submodule has local changes;
    revert them in <dir> and use its public surface: <entry list>.` A moved
    pointer with a clean work tree is not reported, and neither are
    untracked files, because builds generate them there (Godot and dotnet
    write `*.uid` and `*.import` files beside a kit's files). Files inside a submodule never appear in the superproject's
    status, so this is how shell edits to a submodule kit are seen.

  Module paths here are judged by the registry as it was in the session's
  snapshot before the command (stored with the snapshot; with no snapshot,
  the registry in `HEAD`, or none). A module whose entry first appears
  after the command was registered by that command, for example an
  installer that writes the files and runs `arc module set`; its files and
  submodule get no module feedback.

  Each new file is announced once per session, whether by a write hook or a
  shell hook. Claude Code runs `PostToolUse` only for tools
  that succeed and the opencode shim forwards only completed calls; files
  a failed command wrote are reported after the next command. Without a session id nothing persists, so every shell command
  is judged as a first one.
- **After a shell command that mentions `bd create` or `bd q`:** ask `bd` for
  every non-closed bead created in the last two minutes that carries no arc
  triage note yet, run `triage` on them, and return the result as added
  context. Detection matches `bd` as a word followed by `create` or `q` (with
  optional flags between them) and takes the target directory from a leading
  `cd` or `bd`'s `-C`, falling back to the working directory; ordinary
  commands never call `bd`, and a bead created inside an external script file
  is not seen by the hook. When a bead is held for matching a non-goal, the
  context names the matched non-goal sentence, states that the task now waits,
  instructs the agent to hand it to whoever runs the project (who may remove
  the hold label, change the title, or close it, asking the owner only when
  unsure), and tells the agent not to remove the hold label itself.
- Any internal error allows the action and prints a warning; a broken arc
  install must never block an agent.

Exact payload formats are pinned per harness at implementation time and
covered by fixture tests (Claude Code `PreToolUse`/`PostToolUse`; Codex hooks
— `codex features list` reports `hooks` stable; opencode v2 plugin
`ctx.tool.hook("execute.before"/"execute.after")` via a small JS shim in
`adapters/opencode`, installed as `.opencode/plugins/arc.js`).

### `arc triage [<bead-id>... | --new]` (beads only)

For each bead (`--new`: open beads without an arc triage note):

1. Template fields present: `Replaces / removes`, `Concepts touched`,
   `Closest existing thing`.
2. Concepts resolved from the text (aliases, paths); the brief is appended as
   a bead note.
3. Non-goal keywords matched against the **title only**, skipping beads of
   type `bug` and titles that say something is removed, retired, deleted,
   dropped, deprecated, extracted, split out, or moved/migrated elsewhere.
   The `non_goals` list is read from `refs/remotes/origin/HEAD:.arch/registry.yaml`
   (the last-fetched default branch of `origin`, with no network call or fetch)
   so a stale working tree or feature branch cannot miss or bypass the agreed
   list; without a remote, without that ref, without the file there, or when
   the remote file does not parse, triage falls back to the local registry
   (everything else keeps reading the local file).
   When `Closest existing thing` is missing or `none`, the title and
   description are searched as `arc find` does; a symbol whose name has at
   least two words (for a method, ignoring the receiver type), all present
   in that text, is strong evidence, and up to 3 such symbols add a reason
   `existing code may already cover this: <file:line Name>, ...`.
   Likewise, unless `Closest existing thing` names the module id, a module
   whose `covers` matches the title and description (see "Word matching")
   adds the reason `module <id> covers this`.
4. Hold label on non-goal match: when a bead matches a non-goal not already
   recorded in an earlier arc triage note on that bead, triage adds the hold
   label (`ARC_HOLD_LABEL`, from the environment or `~/.config/arc/tokens.env`,
   default `arch:held`). Once a held task is let through (the hold label is
   removed), re-triaging does not add the label again for that non-goal; if
   the title later matches another non-goal, it is held again. Triage never
   adds or removes any other label (no `arch:ok` / `arch:review`). Missing
   template fields, unknown concepts, existing-code hints and module hints
   are recorded in the note and reported to the agent without adding a label.

`--dry-run` prints without writing. Re-triage skips the note when the bead's
most recent arc triage note has the same reasons (the brief in it changes
with the date). arc never closes, reprioritizes, deletes beads, or removes
labels.

### `arc audit [--since 7d] [--gate] [--prompt] [--file-beads]`

Deterministic drift report:

- non-test LOC per concept, now vs `--since` (from git history), and files
  over `limits` (all of them in `--json`; the text lists the ten largest and
  summarises the rest by folder). Both leave out files that are not source
  and, unless `limits.include_generated` is set, generated files (as for
  the gate's `size`); those are listed under `generated_files` with a
  notice saying how many were skipped;
- lines added vs deleted; `fix:` vs `feat:` commit ratio;
- hotspot files (most fix commits);
- unowned files (module paths excluded); draft concepts; non-draft concepts
  without a `reason`;
  concepts owning several tables;
- expired flags, overdue removals, removals whose bead is closed but paths
  remain;
- external check findings, including baselined ones (with counts).

`--gate` also runs, over the whole tree as `arc gate --all` would, the gate
checks whose findings the report does not already carry: `registry`,
`boundaries`, `modules`, `standards`, `leaks` and `rules`. They print in a `Gate checks`
section in review order with a count per check, and under `gate` in
`--json`; like every audit finding they never change the exit code.
Without `--gate` the text ends with a note that those checks did not run
(arc-7ni).

`--prompt` prints the architect prompt with the report embedded, for any agent
to run. `--file-beads` (beads only) creates one bead per expired flag and
overdue removal, labelled `arch:consolidation`, deduplicated by an
`arc:<entry-id>` label on any bead, open or closed, so closed work is not
filed again.

### `arc validate`

Registry validation only, including the `modules` rules under "Registry
schema".

### `arc sync [--write] [--out <path>] [--server <url>] [--token <tok>] [--push]`

Deterministic L4 architecture sync and graph audit (0 LLM calls):

- Builds the concept-level dependency graph from `.arch/registry.yaml`,
  `internal/imports` (Go, Python, TS/JS, C#, GDScript), and `internal/symbols`.
  Python absolute imports resolve against the repository root, `src/`, the
  roots declared in `pyproject.toml` (`[tool.setuptools] package-dir`,
  `[tool.setuptools.packages.find] where`, `[tool.poetry] packages` `from`,
  `[tool.pytest.ini_options] pythonpath`) and `setup.cfg` (`package_dir`,
  `[options.packages.find] where`; each applies under its config's directory),
  then the importing file's ancestor directories that are not packages
  themselves (sys.path of a script run from there), accepted only when the
  top-level name is a package (`__init__.py`) or `.py` module directly under
  that directory. Anything else stays external.
- Runs four deterministic graph audits and computes a 0–100 health score:
  - `AUDIT-CYCLES` (error): strongly connected components with >= 2 concepts.
  - `AUDIT-LAYERS` (error): edges violating `boundaries` (`from` -> `deny`).
  - `AUDIT-HUBS` (warning): concepts with fan-in > 3x median (and > 3), or fan-out > 3x median (and > 4). Entry points (`kind: entrypoint`, a conventional entry id, or a script run directly, as for `AUDIT-DEAD`) are not judged on fan-out: wiring the other components together is their job; their fan-in still is (arc-qvi). Concepts with a non-empty `hub: "<reason>"` field are not judged on fan-in in that repository (an empty value fails `arc validate`, fan-out is still judged, and adding `hub` to a concept requires `arch-approved`).
  - `AUDIT-DEAD` (warning): non-entry concepts with source files arc reads imports from and 0 incoming/outgoing concept edges. Concepts holding only assets, data or docs are not judged. Not judged either: concepts with a `kind` (`entrypoint`, `data`, `deploy`), concepts with a conventional entry id (`cli`, `cmd`, `main`, `app`, `entry`, `entrypoint`, `bin`), concepts holding a source file that starts with a shebang line (`#!`: a script run directly, arc-jt6) or that a `package.json` script runs (arc-8qb), and concepts at either end of a `talks_to` link (HTTP, D-Bus, cron: links imports do not show). `talks_to` feeds only AUDIT-DEAD and the LikeC4 map; `AUDIT-CYCLES`, `AUDIT-LAYERS`, `AUDIT-HUBS` and `boundaries` stay import-based.
  - `AUDIT-UNTESTED-COMPONENTS` (warning, an analyzer): concepts with code files and no test linked to them. Test files count even when the registry ignores them. A test file covers the owner of its path or directory, the owner of the code file it is named after (`FooTests.cs`, `test_foo.py`, `foo.spec.ts`), concepts whose id or path names appear on its import lines, the concepts its imports resolve to (as for the graph audits; a C# `using` reaches the directories declaring the namespace; Go test files are left to the earlier rules), and the concepts whose HTTP routes its string literals request. Routes are the string literals on route-declaring lines (`MapGet`/`MapGroup`, `[Route]`/`[HttpGet]`, `router.get`, `@app.get`, `HandleFunc`, `path(`, `@GetMapping`) that hold a slash, or any literal in a `[Route]`/`[Http…]` attribute, with parameters (`{id}`, `:id`, `<int:id>`) as wildcards; in a controller, `[controller]` is the class name and a relative method route sits under the class's `[Route]` template. Route groups compose across files: a group variable (`var shop = app.MapGroup("/shops/{id}")`, Go `rg.Group("/x")`) passed to a method whose first parameter is a route builder (`shop.MapCoupons()`, `MapGifts(shop)`, `this RouteGroupBuilder group`, `*gin.RouterGroup`), and a builder method that returns a group (`app.MapShopGroup()`), give the routes declared inside under the composed prefix, owned by the concept of the file that declares them; a prefix that cannot be resolved adds nothing (arc-ql7). A route needs a static segment other than `api` or a version, and must match from the start of the request path, after any leading `api` or version segments, so a relative route (`/{id}/items`) never matches a request for another resource that only ends the same way. On the test side, string constants (`const string Base = "/shops/"`, `ShopUrl => $"/shops/{id}"`, `const SHOP = '/shops/'`) declared in any test file are filled into interpolations and concatenations (`Base + id + "/coupons"`), and URL helpers returning one built string (`Url(string rest) => $"/shops/{id}/{rest}"`) are expanded at their calls; unknown parts become parameters. Literals on import lines and relative paths (`../x`) are not requests. A request literal is charged only to the most specific route it hits, and a route declared by more than one concept credits none. Browser end-to-end tests are linked through page routes, kept apart from HTTP routes: client-side route declarations (React Router objects with `path` and `element`, `Component` or `lazy: () => import(...)`, and `<Route path element>` elements, children composed under their parents) are charged to the concept owning the page component they render, resolved through the router file's imports (tsconfig aliases included), and file-based routes (Next.js `app/**/page.tsx` and `pages/`, `routes/` folders; groups and pathless parts dropped, `[id]` and `$id` as parameters) to their own file. They are matched, with the same start-anchored and most-specific rules, only against the URLs a test navigates to (`goto`, `visit`, `navigate`, `waitForURL`, `toHaveURL`, `router.push`), with a leading interpolated origin (`${baseURL}/orders`) and a hash router's `#` dropped (arc-cj2). Shared UI reached only through pages is not credited; list its tests under `tests`. Test project references are not used: they would mark every concept of the referenced project tested. Where nothing links a concept to its tests, its `tests` globs do; Rust files with `#[cfg(test)]` test themselves (arc-zhu, arc-2o6, arc-ql7, arc-cj2).
- Emits marker-delimited LikeC4 (`// arc:likec4:begin` … `// arc:likec4:end`)
  to `architecture/<system>.c4` (preserving manual notes outside the markers).
  An existing file with content but no markers is a hand-written map: sync
  leaves it byte-identical, prints a notice and still exits 0.
  Adding the two marker lines opts the
  file in (arc-t6d).
  Which file is "the system's map" is resolved before writing (arc-p71),
  and the commit-time refresh writes the same file. A
  candidate is a `.c4` file directly in `architecture/` (not `_spec.c4`)
  that (a) has arc's markers, (b) is named `<system>.c4` ignoring case, or
  (c) declares the system's element id (ignoring case) as `<id> = system`
  or, inside an `extend X { ... }` block, `<id> = container`. Rules:
  files with markers win over the rest, so a marked `slop-infra.c4` is
  updated in place and no `infra.c4` appears; with no marked file, a single
  candidate is used, and if it has no markers it is a hand-written map and
  is left alone with the notice above, never joined by a sibling; with no
  candidate sync writes `architecture/<system>.c4`. When several files of
  the same rank match (two marked files, or two unmarked candidates), sync
  does not guess: it prints a notice naming them, writes
  nothing, exits 0, and the JSON reports `likec4_skipped: true`,
  `likec4_match: "ambiguous"` and `likec4_candidates`. `likec4_match` is
  otherwise `new`, `marked`, `name`, `system-id` or `explicit` (`--out`,
  which bypasses resolution). A map that names its system differently from
  the registry (`slop_infra` against system `infra`) matches no rule: set
  `system.name` to the map's name.
  The generated block has no `specification`: repo maps must not define their
  own, so it uses only kinds from the operation map's base grammar
  (`system`, `component`, `uses`). arc writes that grammar to
  `architecture/_spec.c4` (headed `// arc:likec4-spec:`; rewritten on each
  sync while the header stays, left alone once it is removed), so the
  directory validates on its own and hand-written files can use the shared
  kinds, including `deployment` with `environment` and `node`. The operation
  map skips `_spec.c4` (arc-dy8).
  Each `talks_to` link is drawn as its own relation
  `<from> -[uses]-> <to>` with title `<via>`, description `runtime: <via>`, a solid line (imports stay untitled and dashed) and
  `metadata { runtime 'yes' }`, next to the import relation between the same
  pair when there is one. Views count runtime links as edges for grouping and
  the readability limits. Without `talks_to` the output is unchanged.
  The readability analyzer judges each view on the elements it draws:
  `include a.*` resolves to a's direct children, `a.**` to all its
  descendants, and `*` in a view scoped `of a` to a and its children, from
  the model's nesting (including `extend` blocks); only relations with both
  ends drawn count toward `R-EDGES` and `R-HUB`. An include arc cannot
  resolve (a relation expression, `*` in an unscoped view, an element the
  file does not declare) still counts the whole model (arc-5o1).
  With `system.likec4.extends`, the system is emitted as a `container`
  inside `extend <extends> { ... }` and every relation and view refers to it
  by its full id, so the map hangs off its operation-map node. With
  `system.likec4.deployment`, a `deployment` block puts an instance of the
  system in each listed `environment` / `node`, and a deployment view draws
  it. Nodes name roles, not VM hosts: placement on hosts belongs to the
  operation map (fidelity decision 2026-11-24, rule 8). Without these fields
  the output is unchanged (arc-3ky).
  Writes `architecture/likec4.config.json` when missing, with the project
  named after the registry system (never the working directory, which in a
  linked worktree is the worktree folder). Views follow the
  ARCH-READABILITY limits; a system too large for one view is split by
  connectivity, so linked components share a view, every edge is drawn on
  at least one view, and components with no edges share their own view.
- With `--write` (the default), also runs `arc render`, so one
  command brings every generated file up to date. With `--stage` (the
  pre-commit hook) it writes no files and only pushes the snapshot, when a
  server is configured: the gate that follows refreshes the generated files.
- `--token` defaults to `ARC_AGENT_TOKEN`, then `ARC_SERVER_TOKEN`, then
  `~/.config/arc/tokens.env`, read after flags are parsed: no secret is
  ever a flag default, so `--help` never prints one (the same holds for
  `arc serve`).
- When `--server` or `ARC_SERVER_URL` is set, pushes the snapshot (LikeC4,
  graph JSON, registry JSON, findings, health score, `.fleet.json` project type)
  to `arc serve` and refreshes `rules-bundle.json` in arc's cache directory.

### `arc serve [--listen 127.0.0.1:8742] [--db <path>] [--token <tok>] [--stdio]`

Single-binary daemon (pure-Go SQLite via `modernc.org/sqlite`, zero CGO):

- **HTTP endpoints:**
  - `GET /healthz` — public health and version check.
  - `GET /` — embedded Web UI showing registered repos, health scores, an
    interactive SVG component dependency graph, collapsible LikeC4 source,
    findings, and a human-only Candidate Rule Approval Queue.
  - `POST /mcp` — Streamable HTTP JSON-RPC 2.0 MCP server (`--stdio` serves
    the same tools over stdin/stdout).
  - `GET /api/v1/auth/status`, `POST /api/v1/auth/login`, `POST /api/v1/auth/logout` — Web UI role check and HMAC session cookie sign-in/out.
  - `GET /api/repos`, `GET /api/repos/{name}`, `POST /api/repos/{name}/snapshot`,
    `GET /api/repos/{name}/findings`, `GET /api/repos/{name}/graph`,
    `GET /api/repos/{name}/embed`, and `/api/v1/repos/` governance routes
    (`GET /api/v1/repos/{name}/policy`, `GET /api/v1/repos/{name}/matrix`,
    `PUT /api/v1/repos/{name}/rules/{rule_id}`, `POST /api/v1/repos/{name}/baseline`,
    `POST /api/v1/repos/{name}/pull-pack`, and admin-only
    `DELETE /api/v1/repos/{name}`, which removes a stale or renamed repository
    with its findings, overrides and baseline; it reappears if it syncs again).
  - `GET /api/rules`, `POST /api/rules`, `POST /api/v1/rules/propose`,
    `POST /api/rules/{id}/approve`, `POST /api/rules/{id}/reject`,
    `/api/v1/rules/`, `GET /api/bundle`.
- **Local cache:** the signed `policy.json`, the `rules-bundle.json` and the
  per-session hook state live in the working tree's own git directory:
  `.git/arc-cache/` for the main worktree and `.git/worktrees/<id>/arc-cache/`
  for a linked one, so nothing arc writes appears in the working tree and
  `git worktree remove` takes the cache with it. Outside a git repository the
  cache is `.arch/cache/`. When arc writes its cache in a git working tree it
  removes the files it left in `.arch/cache/` before this change (arc-bt4).
  The policy and rule bundle are protected from agent edits wherever they
  live.
- **Auth:** hard Admin (`--admin-token` / `ARC_ADMIN_TOKEN`) vs. Agent (`--agent-token` / `ARC_AGENT_TOKEN`, `403 Forbidden` on governance mutations) split, plus `--signing-secret` (`ARC_SIGNING_SECRET`) HMAC-SHA256 signing for the cached `policy.json`.
- **MCP tools:** `arc_get_architecture`, `arc_suggest_tile`,
  `arc_repo_findings`, `arc_get_standards`, `arc_propose_rule`. Candidate rules
  submitted via `arc_propose_rule` or `POST /api/rules` never enforce until
  explicitly approved by a human in the Web UI.

### Additional built-in gate checks (`tile`, `standards`, `rules`)

- **`tile`:** enforces active/claimed bead "numbered tile" contracts
  (`allowed_paths` and `read_only_interfaces`) in both `arc hook` (`PreWrite`)
  and local `arc gate`. Locked `read_only_interfaces` take precedence over
  `allowed_paths`, and Artifactory module locks take precedence over both.
  Violations instruct the worker to flag `interface_change_needed`. Set
  `ARC_BEAD_ID` to pin a single bead in parallel sessions.
- **`standards`:** reads canonical project types from `.fleet.json` (`game`,
  `game-kit`, `agent-tool`, `agent-pipeline`, `web-service`, `infrastructure`,
  `knowledge`, `orchestrator`, `library`, `plugin`; scaffolded via `arc init --project-type`).
  Blocks hardcoded private RFC1918 IPs and personal host paths
  on added code lines (skipped for `infrastructure`/`knowledge` repos,
  test files, and lines marked `arc:allow`; the RFC 1918 blocks written as
  `10.0.0.0/8`, `172.16.0.0/12` and `192.168.0.0/16`, as in an SSRF guard's
  blocklist, name no host and pass, while hosts and other subnets in them
  still match, arc-z0r), and blocks newly added files that
  duplicate an existing exported interface symbol.
- **`leaks`:** the fleet rule no-leaks (yalt/rulebook `fleet/rules.json`,
  owner decision 2026-12-13, orchestrator-4fu route b), so no repository
  needs its own CI copy of it. It reads every added line of every changed
  file, comments, docs and data files included; it does not skip test,
  ignored or non-source files the way `standards` does, and `arc:allow` does
  not suppress it. Its patterns, allow lists and actions come from the
  built-in `internal/gate/leaks.yaml`, or from the file named by
  `ARC_LEAKS_CONFIG` (read from the gate's environment, never from the
  judged repository, so a repository cannot loosen its own check). A config
  that does not load or whose patterns do not compile stops the gate with
  exit 2. Classes: `secret` (the rules of gitleaks v8.30.1's default
  config, generated from it with their secret groups, entropy thresholds,
  keywords, paths and allowlists; left out are `generic-api-key`, which
  gitleaks scores with stopwords and line conditions, and the multi-line
  `kubernetes-secret-yaml`; `private-key` matches the key's header line),
  `email`, `phone` (fictional 555 numbers pass: the 555 exchange and the
  unassigned 555 area code, arc-age), `lan`, `private-ip` (the RFC 1918 ranges, link-local
  and unique-local IPv6; the RFC 5737 documentation ranges are public
  addresses by definition and never match, and the reserved blocks
  themselves, `10.0.0.0/8`, `169.254.0.0/16`, `172.16.0.0/12` and
  `192.168.0.0/16`, pass as an SSRF blocklist writes them, arc-z0r; so do exact
  values that identify no one's network: the gateways of Docker's first two
  bridge networks and four textbook example hosts, listed in `leaks.yaml`)
  and `host-path` (the home
  directories `/home/`, `/Users/` and `C:\Users\`, plus the workstation
  path prefixes in the class's `prefixes` list and the lines of its
  `env` variable, one per line as the names list is read, `#` and blank
  lines skipped; unset means the `prefixes` alone, which ship with
  `/data/`; the home folders of the container image users `worker` and
  `jenkins` and of the placeholder `someone` pass), each with a `public` and a `private` action: `block`,
  `warn`, `allow`, or `rule` (warn before the config's `warn_until`, block
  from it). The repository's visibility is the registry's
  `leaks.visibility`, private when unset. The defaults follow the rulebook:
  public repositories block every class; private ones allow `.lan` names,
  private addresses and workstation paths (the `standards` check's
  `base:hardcoded-ip` and `base:hardcoded-host-path` keep covering those
  there) and apply `rule` to the rest. A finding in a file matching a
  class's `warn_files` (test files, for `secret` and `lan`) warns where it
  would block, but only in private repositories: in a public one every
  class blocks everywhere, test files included (arc-4ze). With `--all`
  nothing blocks (existing lines warn), since the rule judges what a
  change adds. It judges the net change set, so a
  secret added and removed again within one pull request passes, where
  gitleaks scanned each commit; rotate a secret that was ever pushed. Personal names are read, one per line
  (`#` and blank lines skipped), from the environment variable the config's
  `names.env` names (`NO_LEAKS_NAMES`, set from the CI secret of the same
  name); each matches case-insensitively as whole words. When it is unset or
  empty the check prints the info line `personal names not checked:
  NO_LEAKS_NAMES is unset or empty ...` and goes on. A finding names the
  file, line and rule (`leaks:email`, `leaks:secret:github-pat`,
  `leaks:private-ip:ipv4`, `leaks:host-path:prefix`, `leaks:name`), never
  the matched text. In a public repository judged with `--base`, the full
  message of every commit from the merge base to HEAD, merge commits
  included, is scanned too for the classes that opt in with `messages:
  true` (`lan`, `email` and `private-ip` by default); a finding names the
  commit's short hash and the rule, never the message. Private repositories
  do not read commit messages. The same commits are judged by who made them
  (the config's `commits` block, with its own `public` and `private` action):
  an author or committer address that no `allow_emails` expression matches
  (by default every address at a `noreply.` or `users.noreply.` host, and
  `noreply@` anywhere) is `leaks:author` or `leaks:committer`.
  Signed commits pass by default (`signed: false`); a configuration with
  `signed: true` reports a commit whose header carries a signature as
  `leaks:signature`, because a signature names its key. A finding names the
  commit and the field, never the address. Commits already on the target
  branch, such as the forge's merges of other pull requests, are not read,
  nor is the trial merge a forge checks out to test a pull request (HEAD,
  with the merge base as first parent and an allowed committer), which is
  never pushed (arc-ifq). The workstation path prefixes come from the
  class's `env` variable (`ARC_LEAKS_PATH_PREFIXES`, one prefix per line,
  added to the configured `prefixes`; a missing trailing separator is
  added), never from code.
  The CI workflow `arc init --ci` writes passes `NO_LEAKS_NAMES` and
  `ARC_LEAKS_PATH_PREFIXES` from the
  secret of that name and, when the secret is empty or unset, from the Actions
  variable of that name, so one instance-wide variable (Forgejo and Gitea site
  administration, Actions, Variables) covers every organization without a
  secret in each. Variables are not masked in job logs, so the step first
  emits an `::add-mask::` line for each name before arc runs. arc binaries older than v0.3.13 reject the registry's `leaks` key
  (unknown keys are errors), so set it only once the repository's CI pin
  is at v0.3.13 or later.
- **`rules`:** runs approved `regex` rules from the local offline cache
  (`rules-bundle.json` in arc's cache directory) in `<1ms` without network I/O; `arc hook`
  similarly enforces approved `path` rules offline. Starter packs apply
  by the stack tags `arc detect` prints (`base`, `lang:*`, `fw:*`,
  `type:*`), read from manifests only. .NET projects are found at any
  depth among the repository files (`*.csproj`, `*.fsproj`, `*.vbproj`
  outside `bin/`, `obj/`, `packages/`, `node_modules/`) and from the
  project paths a `.sln` or XML `.slnx` solution lists; a `.csproj` gives
  `lang:csharp`, and a project on `Microsoft.NET.Sdk.Web` or referencing
  `Microsoft.AspNetCore` gives `fw:aspnet` (arc-7r5).

## Beads integration details

- Detection: `bd` on `PATH` and `bd where` succeeds.
- All access via `bd show --json`, `bd list --json`, `bd label add`/`bd label remove`,
  `bd note`/`bd update`, `bd create`. No direct database access.
- Labels used: the configurable hold label (`ARC_HOLD_LABEL`, default `arch:held`)
  on non-goal matches, `arch:consolidation`, `arc:<entry-id>`,
  `interface_change_needed` (advisory flag for workers).
- `brief --bead`, `triage`, `hook`/`gate` (active tile contracts), and `audit`
  (removal bead status, and `--file-beads` deduplication) read beads;
  `audit --file-beads` and `triage` are the only ones that write.

## Code layout (arc's own)

```
cmd/arc/            main, flag parsing, commands (incl. arc module, serve, sync)
internal/registry/  schema, load, validate, glob ownership, render,
                    yaml.Node edits for arc module
internal/gitx/      diff, staged set, history stats; gittest/ keeps git quiet in tests
internal/gate/      one file per check (incl. tile, standards, rules)
internal/imports/   import extraction: go, python, ts/js, c#, gdscript
internal/brief/     brief and place
internal/symbols/   exported symbol extraction (go, python, ts/js, c#, gdscript, rust) and find
internal/initcmd/   arc init: scaffold, --scan, hooks, adapters, .fleet.json profiles
internal/hook/      harness payload adapters (claude, codex, opencode)
internal/beads/     bd CLI wrapper, triage, and active bead tile contracts
internal/audit/     drift report, prompt template, dependency graph audits, LikeC4 emitter
internal/server/    arc serve HTTP server, SQLite store, embedded Web UI, bundle cache client
internal/mcp/       Streamable HTTP and stdio JSON-RPC 2.0 MCP server
adapters/claude/    plugin: hook config + short skill
adapters/opencode/  JS plugin shim
testdata/           fixture repos and hook payloads
```

arc dogfoods itself: its repo has its own `.arch/registry.yaml` and runs
`arc gate` in CI.

## Milestones

- **M1 — usable on a pilot:** registry load/validate/render, `place`,
  `brief`, `gate` (`registry`, `placement`, `flags`, `removals`,
  `size`), `init` (incl. `--scan`, pre-commit, snippet), Claude hook adapter.
- **M2:** `boundaries`, external `checks` with baselines, beads `triage` and
  `brief --bead`, Codex adapter.
- **M3:** `audit` (+ `--prompt`, `--file-beads`), opencode adapter, CI
  snippets.
- **M4 (Pillar 2 / `arc-bd4`):** `arc serve` daemon (SQLite, Web UI with
  interactive SVG graph & rule approval queue, Streamable HTTP/stdio MCP),
  `arc sync` (LikeC4 emitter + graph audits), active bead tile contracts,
  C#/GDScript extractors, and `.fleet.json` standards packs.

## Out of scope

- Any LLM or agent invocation inside `arc` CLI/gate itself (Principle 1 remains permanent).
- Syncing beads to remote trackers.
