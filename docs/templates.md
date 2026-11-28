# Templates

## Using templates

Create new projects from starter templates with `zdev create`:

```bash
zdev create express my-app            # Express.js
zdev create nuxt4 my-app              # Nuxt 4
zdev create symfony my-app            # Symfony
zdev create myorg/my-template my-app  # Any GitHub repo
```

Then `cd my-app && zdev start`. Templates install their dependencies when the container boots, and the ones for frameworks with a generator (Nuxt, Symfony) scaffold the project during `zdev create` itself. If a template needs one more step, the next steps `zdev create` prints say so.

Browse all available templates on GitHub: [0ploy repositories matching `zdev-template-`](https://github.com/orgs/0ploy/repositories?q=zdev-template-). Each template's README explains what it includes.

## Creating a template

A template is a GitHub repository or local directory with a `.zdev/` configuration and, optionally, starter files. `zdev create` copies it, names the project and, if the template ships one, runs its scaffold hook.

```bash
zdev create myorg/my-template my-app   # Any GitHub repo
zdev create express my-app             # Shorthand for 0ploy/zdev-template-express
zdev create ./local-dir my-app         # Local directory (for development and testing)
```

> [!TIP]
> **Let a coding agent build it.** Install the `zdev` skill (`npx skills add 0ploy/zdev`) and ask Claude Code to *"create a zdev template for Foo"*: it knows the config format, the scaffold hook and the pitfalls below.

### The goal: `zdev start` is the only step

A project created from a good template needs nothing but `zdev start`, on the day it is created and on every teammate's machine after a `git clone`. Two rules get you there:

1. **Dependencies install when the container boots**, never in a one-time step. A boot-time install also picks up packages a teammate added.
2. **Generated files are generated once, at create time**, by the scaffold hook. The created project carries no generator and no "has setup run yet" state.

zdev syncs the project directory before it starts a service, so the boot-time install always finds `package.json` or `composer.json` in place; nothing has to wait for the sync.

### Two shapes

**The template ships its source** - for stacks without a generator. The Express template is `app.js`, `package.json` and this config:

```
my-template/
  .zdev/config.yaml
  app.js
  package.json
  README.md
```

```yaml
version: 1
name: ${PROJECTDIR}
domain: ${PROJECTNAME}.${ZDEV_DOMAIN}

info: |
  ## ${PROJECTNAME}

  `zdev start` installs dependencies and runs it.

services:
  app:
    image: node:24-alpine
    command: sh -c "corepack enable && pnpm install && exec pnpm start"   # install at boot, then run
    working_dir: /app
    volumes:
      - ${PROJECTPATH}:/app
    environment:
      COREPACK_ENABLE_DOWNLOAD_PROMPT: "0"
      PORT: "3000"
    routing:
      port: 3000

mutagen:
  ignore:
    - node_modules
    - .pnpm-store
```

**The template scaffolds at create time** - for frameworks with a generator (`nuxi init`, `symfony new`). It ships only `.zdev/`, with a Dockerfile for the dev image and the hook that runs the generator:

```
my-template/
  .zdev/
    config.yaml     # services.app.dockerfile: .zdev/Dockerfile
    Dockerfile      # the dev image: runtime, package manager, the install-at-boot step
    scaffold.sh     # runs once during zdev create
  README.md
```

Don't ship files the generator also creates (`.gitignore`, `README.md` inside the app, `package.json`): the generator's versions win, or it refuses to run.

### The scaffold hook (`.zdev/scaffold.sh`)

Ship a `.zdev/scaffold.sh`. `zdev create` runs it **once**, right after copying the template, inside a throwaway container built from your `.zdev/Dockerfile`, with the entrypoint overridden to a plain shell (`docker run --entrypoint sh`). Because the image's normal entrypoint is bypassed, whatever process manager it bakes in (zpinit, a PHP entrypoint) does not run - the hook generates the project and nothing else. The project directory is bind-mounted at `/app`, so files land on the host synchronously.

Local template symlinks are preserved only when their relative target stays inside the template directory. Absolute or escaping symlinks are rejected, as are unsafe links and paths in downloaded template archives.

```sh
# .zdev/scaffold.sh - runs inside the throwaway container (cwd /app)
#!/bin/sh
set -eu
# `zdev create` attaches a TTY when run from a terminal, so the hook can prompt
# interactively (create-nuxt's template/module picker). Keep a non-interactive
# fallback for CI/piped runs, where nuxi needs an explicit --template.
if [ -t 0 ]; then
  pnpm dlx nuxi@latest init . --no-install --packageManager pnpm --gitInit=false --force
else
  pnpm dlx nuxi@latest init . --template minimal --no-install --packageManager pnpm --gitInit=false --force
fi
```

Key points:

- **Interactive when a terminal is present.** zdev attaches a TTY to the hook when `zdev create` runs from a terminal, so a scaffolder can prompt (framework/module pickers). Always keep a `[ -t 0 ]` non-interactive fallback so `zdev create` in CI/piped contexts doesn't block on a prompt it can't show.
- **Install is NOT the hook's job.** Scaffold source only (`--no-install`); install dependencies at boot instead (e.g. a `zpinit` `entrypoint.d/` step, or the container `command:`). That way a teammate who clones the generated project just runs `zdev start` - no re-scaffold - and pulled dependency changes are picked up on boot. Install-at-scaffold-time would only populate the one-time bind mount, not the persistent volume.
- **No gate, no marker.** Because scaffolding happens at create time, the steady-state image needs no `.setup-complete` wait loop and the created project carries no re-scaffolding setup command.
- **zdev disables the hook automatically, never deletes it.** After a successful run zdev renames `scaffold.sh` to `scaffold.sh.disabled` - retained for reference but inert. A `.disabled` hook is skipped by `zdev create`, so reusing a scaffolded project as a template won't re-scaffold over your work. Delete it whenever you like. (Auto-disabling means it's safe even if the user never reads the create output.)
- **Trust:** because the hook runs during `zdev create` (not later at `zdev start`), a user creating from your template executes its scaffold code at create time. It runs in a throwaway container with only the project dir bind-mounted, but note the timing - the same trust considerations as any setup command apply, just earlier.
- The scaffold runs in the sole service, or the one named `app`. It requires Docker (build/pull + run).

### What a template's config needs

The format is the same as any project's: see [Configuration](configuration.md). What matters for a template in particular:

- **`name: ${PROJECTDIR}`** and **`domain: ${PROJECTNAME}.${ZDEV_DOMAIN}`**, so the project takes its directory's name. Never a fixed name.
- **`info:`** with one or two lines on how to use the project; `zdev start` and `zdev status` print it.
- **The dev server listens on all interfaces** (`HOST: "0.0.0.0"` or the framework's flag). On `localhost` the router can't reach it.
- **Dependency and build directories in `mutagen.ignore`** (`node_modules`, `.pnpm-store`, `vendor`, `.nuxt`, `var/cache`): they stay in the container at native speed. See [File sync](file-sync.md).
- **`mutagen.user` / `group`** when the image runs as a non-root user (`www-data`, `node`), so it can read the synced files.
- **A custom dev image** through `services.<name>.dockerfile` when stock images lack what the project needs; `zdev start` builds it.
- **`.zdev/local/` in `.gitignore`**: it holds each developer's own overrides.
- **No 1Password Environment ID.** Every team has its own; document attaching one as a step after create ([Secrets](secrets.md)).

> **Iterating on baked files:** rebuild-staleness hashes the **Dockerfile contents only**, not the build context. If you edit a file the Dockerfile `COPY`s into the image (baked config like a zpinit `entrypoint.d/` script) without changing the Dockerfile, `zdev start` won't rebuild - force it with `zdev start --build`. A fresh `zdev create` always builds, so end users don't hit this; it's a template-author iteration gotcha.

### Project commands

Ship the commands that are useful day to day in `.zdev/run/` (a `console.toml` wrapping the framework's CLI, `test.toml`, ...). The format is in [Project commands](project-commands.md). A CLI wrapper is three lines:

```toml
# .zdev/run/console.toml  ->  zdev run console cache:clear
description = "Symfony console"
run = '''
zdev exec app php bin/console "$@"
'''
```

## Naming and publishing

Name your template repository `zdev-template-<name>`:

```
myorg/zdev-template-react    -> zdev create myorg/zdev-template-react my-app
myorg/zdev-template-django   -> zdev create myorg/zdev-template-django my-app
```

The `0ploy` org has a shorthand - bare names resolve to `0ploy/zdev-template-<name>`:

```
zdev create express   -> 0ploy/zdev-template-express
zdev create nuxt4     -> 0ploy/zdev-template-nuxt4
```

## Testing

Test a template locally by pointing `zdev create` at its directory:

```bash
zdev create ./my-template test-app
cd test-app
zdev start
```

Check that:

- `zdev start` completes and the app URL (`https://test-app.0ploy.dev`) loads in a browser, without console errors
- a file change shows up (HMR or the watcher restarts the app)
- `zdev down && zdev start` brings the app back (the boot-time install runs again)
- a fresh `git clone` of the created project starts with `zdev start` alone
- `zdev create` also works without a terminal (CI), if the hook prompts

## Common pitfalls

**A service exits at once with `sh: 0: Illegal option --`.** `command:` is run as `sh -c "<value>"`, not passed as arguments to the image's entrypoint. `command: --max-connections=500` hands the flag to `sh`. Name the binary: `command: exec mariadbd --max-connections=500`, or mount a config file instead.

**The app is not reachable in the browser.** The dev server listens on `localhost` inside the container. Bind it to `0.0.0.0`.

**Changes on the host don't reach the container, or the other way round.** The path is in `mutagen.ignore`: ignored paths are not synced in either direction. Dependencies belong there, source files don't.

**An edit to a file the Dockerfile `COPY`s has no effect.** Only the Dockerfile's own content triggers a rebuild: run `zdev start --build`.

**`zdev create` hangs in CI.** The hook prompts and nothing answers. Keep the `[ -t 0 ]` fallback shown above.

Stack-specific trouble (pnpm build scripts, corepack prompts, PHP extensions, trusted proxies, asset builds) is in [Stack notes](stack-notes.md).

## The older way: a setup command

Templates written before the scaffold hook have the user run `zdev run setup` once after create, and keep the container waiting for a `.setup-complete` marker until then. That still works and is described in [Templates with a setup command](templates-setup-command.md); new templates don't need it.
