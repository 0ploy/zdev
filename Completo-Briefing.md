# zdev - Completo Project Briefing

## Project Summary

zdev is a local development environment framework for web applications, built in Go. It provides single-command startup (`zdev start`), shared infrastructure (Traefik reverse proxy, Mailpit email catcher, Adminer DB UI, Redis Insights, Dozzle logs, an optional local DNS fallback), project isolation via Docker networks, cross-project link networks, project commands (`zdev run`), project templates (`zdev create`), team secrets from 1Password, and sandboxes for coding agents (`zdev claude`, `zdev pi`). Target users are web developers on macOS and Linux who run multiple projects locally. Designed to be operable by AI coding agents with deterministic, zero-ambiguity environments. Distributed as a single binary with self-update via GitHub Releases. An installable skill (`skills/zdev/`) teaches AI agents the CLI and config format.

## Domain Model

```
GlobalConfig    - singleton at ~/.zdev/global-config.yaml; domain, SSL, Mutagen, shared service images
ProjectConfig   - per-project at .zdev/config.yaml; services, environment, shared flags
State           - singleton at ~/.zdev/state.yaml; registered projects + link networks + routing ports
Service         - a container definition within a project (image or dockerfile build, volumes, env, routing)
SharedService   - infrastructure containers (DNS fallback, Router, Mail, DB UI, Redis UI, Logs) in zdev_shared network
Volume          - named Docker volume, auto-discovered from service volume mounts (no top-level declaration)
Network         - per-project Docker network + shared zdev_shared + per-link zdev_link_<name>
Link            - runtime relationship between projects, stored in global state (not project config)
LinkMember      - a project or project.service attached to a link network
MutagenSession  - file sync session between a host directory and a Docker volume (macOS), one per synced directory
SyncContainer   - idle container sync.<service>.<project>.zdev per synced service; Mutagen syncs into it, not into the service
JobFile         - project command in .zdev/run/<name>.toml, run with `zdev run <name> [job] [args]`
Justfile        - DEPRECATED command definition in .zdev/commands/<name>.just (converted with `zdev run --convert-just`)
Sandbox         - per-session container running a coding agent (Claude Code, pi), built from a service's config
Credential      - a token a sandbox may use (hosts + env names + source); the real value never enters the sandbox
Template        - GitHub repo or local dir with .zdev/ config for `zdev create`
ConfigHash      - sha256 label stamped on every container covering its full expected config
Environment     - a 1Password Environment (key-value secret store); services attach one via op-env
SecretsHash     - zdev.secrets-hash label: sha256 over a container's injected secret values
```

**Key relationships:**
- A Project has many Services, JobFiles and optionally MutagenSessions. Every service with synced directories has one SyncContainer; the sync is complete BEFORE the service's container is created or started, so services start with their own command and entrypoint (no wait wrapper).
- A Sandbox belongs to a project but is not one of its services: it gets the service's image, env and mounts, never its name, routes or ports. It reaches the host only through a relay (allowlisted zdev commands, checked on the host) and the internet only through an egress proxy on the host, which swaps placeholder tokens for real Credentials on allowed hosts.
- Named volumes are auto-discovered from service `volumes:` entries (if the source doesn't start with `/`, `.`, or `${`, it's a named volume) - no top-level `volumes:` section needed (unlike Docker Compose).
- SharedServices are global singletons connected to project networks on demand.
- Links are runtime relationships stored in global state. Each creates its own Docker network (`zdev_link_<name>`). A Link can have whole projects or individual services as members.
- Across a link, containers reach each other by the long FQDN `<service>.<project>.zdev`, not by project domain (wildcard DNS points at 127.0.0.1).
- State aggregates routing ports across all projects for Traefik config.
- JobFiles hold project-specific commands. A job runs on the host (cwd = project root) or inside a service (`service = "app"`); arguments reach the script as `"$@"`. They are never invoked as `zdev <name>`, only as `zdev run <name>`.

## Workflow & Lifecycle

Default project lifecycle: `zdev start` -> develop -> `zdev stop` (or `zdev down` to tear down, `zdev remove <name>` for a project by name, also when its directory is gone).

**Start converges.** `zdev start` makes the project match its config in whatever state it is: remove containers of services no longer in the config -> check ports -> create network and volumes -> bring up sync containers and wait for the file sync (macOS) -> per service: create it if missing, recreate it if its `zdev.config-hash` label, its `dockerfile:` image (Dockerfile contents changed, `zdev.build-hash`) or, with `--refresh-secrets`, its secrets changed, start it if stopped -> register in state, issue certificates, connect shared services and links. Unchanged running services are left alone. 1Password secrets are resolved only when a container is created, after the config hash is stamped (the hash covers the unresolved references). A service whose sync cannot complete is not started and the command exits non-zero.

**`zdev update` is an alias of `zdev start`** (one code path). `zdev restart` (whole project) is stop + start and therefore applies config changes too. Only `zdev restart <service>` bounces the existing container as it is and prints a hint when its config drifted. `start`, `stop` and `restart` accept an optional service name; a single-service start converges only that service. Changed 1Password secrets are NOT auto-detected: `--refresh-secrets` resolves fresh values, compares against the `zdev.secrets-hash` label and recreates only affected services. A recreated container starts from its image again (anything outside its volumes is lost).

**Stop:** pause Mutagen sessions -> stop containers -> stop sync containers. `zdev stop <service>` leaves that service's sync running. Stop and down also end the project's sandboxes.

**Down:** terminate Mutagen -> stop -> remove containers -> remove network -> disconnect from links -> optionally remove volumes (`-v`) -> unregister from state.

**Rename:** stop -> migrate volumes via temp container (Docker has no native volume rename, so we copy data) -> remove old network -> update state + link memberships -> rewrite `name:` in config.yaml (preserving formatting) -> reload and start.

## Key Design Decisions

- **Config-hash drift detection:** Every container (project and shared) gets a `zdev.config-hash` label: a deterministic sha256 of image, env, volumes, command, working dir, routing labels, ports and network aliases. `zdev start` and shared-service start compare the stamped hash to the freshly built expected config and recreate on drift. Any new config field that should shape a container MUST flow through `buildContainerConfig` / the shared-service `*ContainerConfig` functions, or drift won't be detected. The hash must depend only on config and stable host facts, or containers are recreated on every start.
- **Named volume auto-discovery:** `parseVolumeMount()` detects named vs bind volumes from service definitions. No separate `volumes:` declaration needed - a deliberate departure from Docker Compose convention.
- **Single shared-service registry:** `AllSharedServices()` in `internal/services/registry.go` is the one place that lists every shared service (name, container, start/stop/status/connect/disconnect, project opt-in flag). Adding a new shared service is a single-file change.
- **Bootstrap helpers:** `withProject(timeout, fn)` and `withDocker(timeout, fn)` in `cmd/shared.go` collapse the timeout + `requireDocker` + `project.Load()` boilerplate every command used to repeat.
- **Atomic state updates:** All mutating state operations (`RegisterProject`, `CreateLink`, `AddLinkMembers`, `RenameProject`) use a `Mutate(fn)` helper that holds the manager's in-process lock for the entire read-modify-write cycle. Cross-process concurrency is also protected: `Mutate` takes a `flock` on the state file (`withFileLock`, unix), so two concurrent `zdev` invocations serialize instead of racing.
- **Link networks are state, not config:** Links live in `~/.zdev/state.yaml`, not in any project's `config.yaml`. `zdev link create/join/leave/delete` mutates state. On `zdev start`, a project auto-connects to every link it's a member of.
- **Cross-link DNS:** Containers on a link network reach each other by `<service>.<project>.zdev` (FQDN). The short service alias is only injected on the project's own network (since multiple linked projects can have a service called `app`). Always use FQDN + internal port for cross-project calls, not `https://*.0ploy.dev` (resolves to 127.0.0.1 inside containers).
- **Install layout with symlink:** zdev lives at `~/.zdev/bin/zdev` with a symlink at `/usr/local/bin/zdev`. Enables sudo-less auto-update. Legacy plain-file installs are silently migrated on first run.
- **Background auto-update with banner:** Update check runs at most once per 24h (conditional GET with ETag), downloads the new binary into `~/.zdev/bin/zdev` silently, and the NEXT invocation prints a banner. Opt out via `ZDEV_NO_UPDATE_CHECK=1`.
- **Checksum verification:** Every path that downloads an zdev binary (`install.sh`, `self-update`, background auto-update) fetches `checksums.txt` alongside the binary and verifies SHA256 before marking executable. Releases without `checksums.txt` are rejected, not silently installed.
- **Runtime abstraction:** All Docker operations go through a `Runtime` interface. The `DockerCLI` implementation shells out to the `docker` binary. Exists for future Podman support; do not introduce the Docker SDK.
- **Config variables are NOT env vars:** `variables:` are `${VAR}` placeholders substituted at config-load time (second pass of `LoadProject()`). They do not reach containers - that's what `environment:` is for.
- **Per-service routing domain:** `routing.domain` allows individual services to have custom domains (HTTP/HTTPS only). Useful for frontend + backend splits on the same project.
- **Project templates:** `zdev create` downloads GitHub repos or copies local dirs. Template repos are named `zdev-template-<name>`. Current pattern: dependencies install when the container boots, and frameworks with a generator are scaffolded once at create time by a `.zdev/scaffold.sh` hook (run in a throwaway container, renamed to `.disabled` afterwards), so `zdev start` is the only step. The older pattern (a `setup` command plus a `.setup-complete` marker the container waits for) still works but is legacy. Guides: `docs/templates.md`, `docs/templates-setup-command.md`.
- **Progress markers:** Framework-level progress messages use `ui.StatusStep` (bold cyan `▶`, two blank leading lines) to stand out from nested command output. Job scripts get the same from the built-in `step "..."` shell helper. `zdev step` exists only for legacy justfiles.
- **1Password secrets (op-env):** Two config forms of one token: `services.<name>.op-env: <environment-id>` injects EVERY variable of a 1Password Environment into the container env (explicit `environment:` entries win), and `op-env://<environment-id>/<VARIABLE>` env values inject single variables (self-contained, so one project can mix Environments). The Environment ID is not secret and commits safely; `${VAR}` substitution keeps it DRY. Resolution happens ONLY at container creation via the 1Password CLI 2.42+ (stable; `op environment secret list --reveal --format json`, one call per Environment, cached per process) - a `start` that creates nothing, `restart <service>` and `status` never contact 1Password. The config hash covers the UNRESOLVED reference plus the attached ID (`zdev.op-env` label), so rotation never causes surprise recreates; `--refresh-secrets` is the explicit rotation path. On recreates, secrets resolve BEFORE the old container is removed. Never log resolved values; op's stdout may contain secrets and must never be folded into errors. CI uses `OP_SERVICE_ACCOUNT_TOKEN`. A reference must be the entire env value (no mid-string interpolation); multiline values arrive intact.
- **Sync container (macOS):** Mutagen's endpoint is the idle `sync.<service>.<project>.zdev` container (the service's image, no network, only the sync volumes), never the service container. It carries the `zdev.project` label so `down` removes it. `/.zdev-sync-ready` is still touched after each start of a synced service because older template entrypoints wait on it (removal tracked separately). `mutagen.no_sync` keeps a directory a plain bind.
- **Agent sandboxes:** `zdev claude` / `zdev pi` (shortcuts for `zdev agent run <agent>`) pass every argument to the agent; zdev's own agent commands live under `zdev agent` (`setup`, `update`, `credentials`). All checks run on the host; the container side is untrusted. From a sandbox only `exec`, `logs`, `status`, `info`, `start`, `stop`, `restart`, `update` are relayed, and config changes that reach outside the project beyond what the developer applied before (recorded baseline) are refused. A session runs the agent build that is installed, waits (with progress) only when none is, and announces newer releases; `zdev agent update` fetches them. The whole feature is unreleased so far.
- **One command per job:** `zdev status` (alias `info`) is the single overview; `zdev open [project|mail|db|redis|logs|router|docs]` opens URLs. `zdev mail`, `db`, `redis`, `docs`, `volumes` are hidden and deprecated.
- **Project commands are files, not config:** `.zdev/run/*.toml`; unknown keys are warnings so newer job files work on older binaries. New keys in `.zdev/config.yaml` break older released binaries (strict parsing), so config features must ship before any project adopts them.
- **ZDEV_HOME** relocates the entire zdev home (config, state, certs, downloaded tools; default `~/.zdev`). Every storage path flows through `config.GetZdevHome()`.

## Tech Stack & Architecture

| Component | Technology |
|-----------|-----------|
| Language | Go 1.27 |
| CLI | Cobra |
| Container runtime | Docker CLI (shell out, not SDK - enables future Podman support) |
| File sync | Mutagen (auto-enabled on macOS, disabled on Linux) |
| Project commands | built-in runner for `.zdev/run/*.toml` job files (`zdev run`); just is deprecated |
| SSL | mkcert (locally-trusted certs) |
| Secrets | 1Password CLI 2.42+ (stable, user-installed via brew) |
| Config format | YAML with `${VAR}` substitution |
| State storage | YAML files |

**Architecture:** Single Go binary, no external dependencies beyond Docker. Packages:
- `cmd/` - Cobra commands (one file per command), bootstrap helpers in `shared.go`
- `internal/config/` - parsing, `defaults.go` (single source of truth for images/versions/domain), two-pass variable substitution
- `internal/runtime/` - Docker abstraction interface + DockerCLI implementation + `confighash.go`
- `internal/project/` - lifecycle (`project.go`), shared service connections, Mutagen sync, link connections, rename, secret resolution hook
- `internal/secrets/` - 1Password Environment resolver (`Resolver` interface, `OnePasswordCLI` with interactive install/signin recovery, `Mock` for tests)
- `internal/services/` - shared infra (router, mail, adminer, redis insights, dozzle) + `registry.go` (single source of truth) + `webui.go` (shared Traefik config builder)
- `internal/state/` - global registry with `Mutate()` atomic helper
- `internal/mutagen/` - Mutagen binary wrapper
- `internal/create/` - template resolution, validation, local copy, GitHub tarball download
- `internal/tools/` - external tool download (mkcert, just, mutagen), checksum-verified
- `internal/run/` - the job-file runner behind `zdev run`
- `internal/agent/` - agent sandboxes: relay, egress proxy, fence, agent builds, credentials
- `internal/ssl/`, `internal/resolver/` - certificates (main wildcard + per-project) and the local DNS fallback
- `internal/ui/` - terminal output helpers (colors, hyperlinks, `StatusStep`)
- `internal/updatecheck/` - background update checker + auto-installer
- `skills/zdev/` - AI agent skill: a lean `SKILL.md` router plus one `references/*.md` per task
- `docs/` - human docs, one topic per file (`getting-started`, `cli`, `configuration`, `agents`, `templates`, `stack-notes`, ...); `README.md` stays a lean entry page

## Naming Conventions

| Entity | Pattern | Example |
|--------|---------|---------|
| Container | `{service}.{project}.zdev` | `app.myshop.zdev` |
| Network (project) | `{project}.zdev` | `myshop.zdev` |
| Network (link) | `zdev_link_{name}` | `zdev_link_backend` |
| Volume | `{volume}.{project}.zdev` | `db_data.myshop.zdev` |
| Shared container | `zdev_{service}` | `zdev_router` |
| Shared network | `zdev_shared` | - |
| Mutagen session | `zdev-{project}-{service}` | `zdev-myshop-app` |
| Mutagen sync volume | `sync.{service}.{project}.zdev` | `sync.app.myshop.zdev` (per mount when a service has several) |
| Sync container | `sync.{service}.{project}.zdev` | `sync.app.myshop.zdev` |
| Shared service URL | `{service}.shared.{domain}` | `mail.shared.0ploy.dev` |
| Project URL | `{project}.{domain}` | `myshop.0ploy.dev` |
| Config hash label | `zdev.config-hash` | stamped on every container |
| Secrets labels | `zdev.op-env`, `zdev.secrets-hash` | attached Environment ID / injected-values hash |
| Secret reference | `op-env://{environment-id}/{VARIABLE}` | `op-env://b7qmzx.../API_KEY` |

## CLI Commands

**Lifecycle:** `create <template> [name]`, `start [service] [-q] [--build|--no-build] [--refresh-secrets]` (alias `update`), `stop [service]`, `restart [service]`, `down [-v]`, `remove <name>`, `rename <new-name>`
**Container interaction:** `exec <service> <cmd>`, `logs [-f] [--tail N] [service]`
**Project commands:** `run [command] [job] [args]`, `run --show|--json|--convert-just`
**Info:** `status` (alias `info`), `list`, `config`, `open [project|mail|db|redis|logs|router|docs]`
**Shared services (mgmt):** `services start|stop|status|recreate`, `dns enable|disable|status`
**Cross-project networks:** `link create|delete|join|leave|ls|status`
**Mutagen:** `mutagen status|reset|flush|repair-git`
**Agents:** `claude [service] [args]`, `pi [service] [args]`, `agent run|setup|update|credentials`
**System:** `systemcheck [--install-ca]`, `version`, `self-update`, `cleanup [--purge-missing]`
**Deprecated (hidden, still work):** `mail`, `db`, `redis`, `docs`, `volumes`, `step`, and `zdev <name>` for `.zdev/commands/<name>.just`

## Shared Services

| Service | Container | URL pattern | Purpose |
|---------|-----------|-------------|---------|
| DNS | `zdev_dns` | none (no web UI) | Optional dnsmasq fallback for hosts whose router blocks DNS answers pointing at 127.0.0.1; exists only where `zdev dns enable` installed the host resolver |
| Router | `zdev_router` | `router.shared.<domain>` | Traefik reverse proxy + SSL termination; 404 catch-all routes to docs page |
| Mail | `zdev_mail` | `mail.shared.<domain>` | Mailpit email catcher (SMTP on port 1025, container name `mail`) |
| DB UI | `zdev_db` | `db.shared.<domain>` | Adminer with auto-detected database servers |
| Redis UI | `zdev_redis` | `redis.shared.<domain>` | Redis Insights browser |
| Logs | `zdev_logs` | `logs.shared.<domain>` | Dozzle log viewer, grouped per project (opt-in via `shared.logs`, on by default) |
| Docs | via Traefik | `docs.shared.<domain>` | Dynamic docs page, also the 404 catch-all |

Default domain: `0ploy.dev` (wildcard DNS -> 127.0.0.1 - not a real site, just a resolver trick).

## Configuration

**Two config files:**
1. `~/.zdev/global-config.yaml` - domain, SSL, Mutagen mode, shared service images
2. `.zdev/config.yaml` - per-project services, environment, shared service flags

**Variable substitution** (two-pass to resolve PROJECTNAME):
Built-in: `${PROJECTNAME}`, `${PROJECTPATH}`, `${PROJECTDIR}`, `${ZDEV_HOME}`, `${ZDEV_DOMAIN}`, `${USER}`, `${HOME}`, plus any env var.
User-defined: `variables:` section defines custom `${VAR}` placeholders (resolved in second pass, can reference built-ins; cannot reference each other).

**Key project config flags:**
- `variables: map` - reusable `${VAR}` substitution values (not passed to containers)
- `services.<name>.dockerfile: path` - build a local dev image from this Dockerfile instead of pulling (context is always the project root; `image:` optionally names the tag, default `zdev-<project>-<service>:latest`)
- `services.<name>.op-env: <environment-id>` - inject every variable of a 1Password Environment into the container env (explicit `environment:` entries win); single variables use `op-env://<environment-id>/<VARIABLE>` env values
- `auto_open_at_start: bool` - open browser after start
- `shared.router|mail|db|redis|logs: bool` - connect to shared services
- `services.<name>.register_to_dbui: bool` - explicitly register in Adminer (auto-detected for db/mysql/postgres names)
- `services.<name>.routing.protocol: http|https|tcp|udp` - routing type
- `services.<name>.routing.domain: string` - custom domain for this service (http/https only)
- `mutagen.ignore: [paths]` - excluded from sync

**No top-level `volumes:` section.** Named volumes auto-discovered from service `volumes:` entries.

## External Tools

Downloaded to `~/.zdev/bin/` on first use: mkcert, just, mutagen (system PATH checked first). Every download is pinned to a version and verified against a platform-specific SHA-256; all pins live in `internal/config/defaults.go` and are bumped by Renovate. The 1Password CLI (`op`, 2.42+) is NOT auto-downloaded: the user installs it via brew; zdev offers the install interactively and drives `op signin` when needed. Agent builds (Claude Code downloads, pi built from source for glibc and musl) live in Docker volumes.

## Build & Release

- The Go toolchain lives in the project's own `app` container: `zdev run build`, `zdev run install`
- Version injected via ldflags
- GitHub Actions CI builds binaries + `checksums.txt` + creates releases on tag push
- `zdev self-update` and background auto-update both verify SHA256 against the checksums file
- Install: `curl -fsSL https://raw.githubusercontent.com/.../install.sh | sh`

## Testing

- Unit tests + vet: `zdev run test all` (mock runtime in `internal/runtime/mock.go`). Run before every commit.
- Integration tests: `zdev run test integration` (real Docker, `//go:build integration` tag). Run before releases, or when changing project lifecycle / routing / Mutagen / runtime code.
- Test fixtures in `testdata/projects/`.
- Integration tests that tear down shared services MUST snapshot + restore them via `snapshotSharedServices` / `restoreSharedServices` - otherwise they silently break the developer's running environment.

## Terminology

| Term | Meaning |
|------|---------|
| Project | A web application with `.zdev/config.yaml` |
| Service | A container definition within a project config |
| Shared service | Global infrastructure (router, mail, db, redis, logs, dns) |
| Link / link network | A shared Docker network joining selected projects/services across isolation boundaries |
| Named volume | Auto-discovered persistent storage from service volume mounts |
| Project command / job file | `.zdev/run/<name>.toml`, run with `zdev run`; a file holds one job or several `[jobs.<name>]` |
| Justfile | Deprecated predecessor in `.zdev/commands/<name>.just` |
| Sync container | Idle per-service container Mutagen syncs into (`sync.<service>.<project>.zdev`) |
| Sandbox / agent mode | A coding agent running in a container of the project; a project used with `zdev claude` is in agent mode |
| Relay / egress proxy | How a sandbox reaches host zdev (allowlisted commands) and the internet (logged, tokens swapped in) |
| Scaffold hook | `.zdev/scaffold.sh`, run once by `zdev create` to generate a project |
| State | Global registry of projects + links at `~/.zdev/state.yaml` |
| Config-hash label | `zdev.config-hash` label stamped on every container for drift detection |
| Domain | Base domain for URL generation (default: `0ploy.dev`) |
| First-run / systemcheck | Initial setup: install CA, generate certs, verify Docker |
| Skill | AI agent integration file at `skills/zdev/SKILL.md` |
| Template | GitHub repo or local dir for `zdev create` scaffolding |
| .setup-complete | Legacy template marker file a container waits for until `zdev run setup` ran |
| op-env / Environment | 1Password Environment (key-value secret store); `op-env:` attaches one to a service, `op-env://` references one variable |
| Secrets hash | `zdev.secrets-hash` label enabling `--refresh-secrets` rotation detection without storing secret material |

## Ticket Conventions

**Common categories:** feature (new CLI command, new shared service, config option), bug fix, refactor, UX improvement (output formatting, error messages), documentation, security hardening, template improvement.

**Acceptance criteria** should be checklists. Include:
- What the command/feature/fix does observably
- Config options or flags if applicable
- Edge cases (what happens on error, missing Docker, project not registered, etc.)
- Whether `zdev run test all` / `zdev run test integration` should pass
- Which docs must stay in sync: the matching `docs/<topic>.md` (every command and flag has a row in `docs/cli.md`) AND the agent skill (`skills/zdev/references/<topic>.md`), plus `CLAUDE.md` / `CONTRIBUTING.md` for internal rules
- A `CHANGELOG.md` entry under `## Unreleased` only for user-visible changes
- For removals of user-facing behavior: deprecate first (hidden, still working, with a notice naming the replacement), remove in a later release

**Scope:** One concern per ticket. A new shared service is one ticket. Adding a flag to an existing command is one ticket. Don't combine unrelated changes.

**When proposing internal changes**, reference the correct anchors: `buildContainerConfig()` for container config drift, `syncMounts()` / the sync container for file sync, `convergeService()` for start/update behavior, `AllSharedServices()` registry for shared services, `Mutate()` for state updates, `ContainerNameFor()` for container naming without a loaded Project.

## Example Tickets

### Example: Feature ticket (new CLI command)
**Title:** Add `zdev open` command to launch project URL in the browser
**Description:**
Currently there's no way to re-open a project's URL after `zdev start` - users run `zdev status` and copy-paste. Add `zdev open` (current project) and `zdev open <name>` (registered project).

**Acceptance criteria:**
- [ ] `zdev open` loads the current project and opens `http(s)://<domain>` in the browser
- [ ] `zdev open <name>` looks up the project in state and opens its domain
- [ ] Protocol respects global SSL config (http vs https)
- [ ] Clear error when `<name>` is not registered
- [ ] Tab completion for project names via existing `completeProjectNames` helper
- [ ] Row added to `docs/cli.md`
- [ ] Skill CLI block in `skills/zdev/SKILL.md` updated

### Example: Bug fix
**Title:** Fix shared services silently starting stale after config drift
**Description:**
When a shared service was created with one config (e.g., SSL off) and the global config later changed (SSL on, image bump, domain change), `zdev services start` would just start the stale container. Traefik labels, images, and ports wouldn't match the new config.

**Acceptance criteria:**
- [ ] Every shared-service `*ContainerConfig` function stamps `runtime.StampConfigHash`
- [ ] `services.Manager.startService` compares the running container's hash against the expected config and recreates on mismatch
- [ ] Router has a port-superset carve-out (doesn't recreate just because another project shrank its ports)
- [ ] Integration test that flips SSL and asserts shared containers are recreated

### Example: Template ticket
**Title:** Create Django template for `zdev create django`
**Description:**
Add a project template at `0ploy/zdev-template-django` that scaffolds a Django project with PostgreSQL. `django-admin startproject` is a generator, so the template ships only `.zdev/` and scaffolds at create time.

**Acceptance criteria:**
- [ ] `.zdev/config.yaml` with `name: ${PROJECTDIR}`, a `dockerfile:` dev image (Python 3.13), PostgreSQL with a named volume, Mutagen ignores
- [ ] `.zdev/scaffold.sh` runs `django-admin startproject` without installing dependencies, with a non-interactive fallback
- [ ] Dependencies install when the container boots; no `.setup-complete` marker, no setup command
- [ ] Dev server binds to `0.0.0.0:8000`
- [ ] `zdev create django my-app && cd my-app && zdev start` produces a working project; a fresh clone of it starts with `zdev start` alone
- [ ] `.zdev/run/manage.toml` wraps `manage.py` (`zdev run manage migrate`)
- [ ] README with usage instructions

### Example: Deprecation ticket
**Title:** Remove the deprecated, hidden CLI commands (mail, db, redis, docs, volumes)
**Description:**
These commands were replaced by `zdev open <name>` and `zdev status`, hidden from `--help` and given a deprecation notice. After the notice shipped in a release, remove them.

**Acceptance criteria:**
- [ ] Commands removed; `zdev open mail|db|redis|docs` and `zdev status` unaffected
- [ ] Decision recorded for `zdev volumes --global`, which has no replacement
- [ ] "Deprecated" rows removed from `docs/cli.md`; skill checked for mentions
- [ ] Changelog entry for the removal

## Out of Scope

- Cloud deployment or production use - zdev is strictly for local development
- Windows support - macOS and Linux only
- Docker Compose compatibility - zdev has its own config format
- Multi-machine or remote Docker - local Docker daemon only
- Compose-parity image builds - `dockerfile:` deliberately stays a single field (no build args, targets, custom contexts, multi-arch); anything fancier is a custom build command plus `image:`
- A TUI or dashboard: the CLI prints and gets out of the way
- Running the agent sandbox as a security boundary for hostile code: it limits a coding agent's reach, and services with the Docker socket are excluded from it
- Secret backends other than 1Password Environments (no Vault, no AWS Secrets Manager, no vault-item `op://` references)
- Docker SDK integration - we shell out to the CLI to keep the door open for Podman
