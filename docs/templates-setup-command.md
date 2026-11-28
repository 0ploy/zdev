# Templates with a setup command (the older way)

> **For existing templates.** New templates scaffold at create time with a `.zdev/scaffold.sh` hook and install dependencies when the container boots, so `zdev start` is the only step - see [Templates](templates.md). The pattern on this page still works: a `setup` command the user runs once, and a `.setup-complete` marker the container waits for.

## The setup lifecycle

After `zdev create`, the user's workflow is:

```bash
zdev create <template> my-app
cd my-app
zdev run setup
```

`zdev run setup` runs `.zdev/run/setup.toml`, which handles everything: starting containers, installing dependencies, scaffolding the project (if needed), and signaling that the app is ready to run.

### Why a setup command is needed

Templates need a setup step because the container alone isn't enough. Dependencies must be installed, frameworks may need scaffolding, and the app needs to be configured before it can serve requests. Without a setup step, the container would start but have nothing to run.

The setup command runs on the **host** and uses `zdev exec` to run commands inside the container. This is important because `zdev exec` provides an interactive terminal - the user can respond to prompts from package managers and scaffolding tools. The container entrypoint has no terminal, so interactive prompts would crash there.



### Why .setup-complete is needed

There's a circular dependency between the container and setup:
- The container must be running for `zdev exec` to work (setup needs the container)
- But the app can't start until setup finishes (the container needs setup)

The `.setup-complete` marker file solves this. The container entrypoint checks for it:

```yaml
command: >-
  sh -c "
  if [ ! -f .setup-complete ]; then
    echo 'Waiting for setup... Run: zdev run setup';
    while [ ! -f .setup-complete ]; do sleep 2; done;
  fi;
  pnpm install && exec pnpm dev"
```

1. **First start** - no `.setup-complete` exists. The container enters a wait loop, staying alive without crashing. Now `zdev exec` works.
2. **Setup runs** - installs deps, scaffolds if needed, then `touch .setup-complete`. The wait loop detects the marker and starts the app.
3. **On restart** - `.setup-complete` exists, so the container skips the wait loop, runs dependency install (to pick up any new packages), and starts the app immediately.

The dependency install command (`pnpm install`, `composer install`, etc.) must be in the entrypoint so that restarting the container after adding a new package works without re-running setup.

A template of this kind also has to list `.setup-complete` in `mutagen.ignore`. Ignored, it lives only in the container's sync volume; synced, a deletion on one side would reach the other and break the setup state.

## Writing the setup command

Setup often runs thousands of lines of command output (package managers installing deps, scaffolders writing files, compilers building assets). Plain `echo "Installing PHP extensions..."` lines get buried in that noise and users lose track of which phase is running. Use `step "<message>"` instead - it prints two leading blank lines, a cyan `▶`, and the message in bold, so each phase reads as a clear section header even when the surrounding output is a wall of text. Styling is stripped when the output isn't a terminal, when `NO_COLOR` is set, or when the user has plain mode enabled in global config, so the same script works in logs and CI too.

```toml
# .zdev/run/setup.toml
description = "Install dependencies and start the app"
run = '''
zdev start -q
step "Installing dependencies"
zdev exec app sh -c "your install commands here && touch .setup-complete"
step "Setup complete! App will start automatically."
zdev info
'''
```

**Conventions:**
- Keep `setup.toml` a single job, so `zdev run setup` and `zdev create --auto-setup` run it directly
- `zdev start` goes first - the container must be running before `zdev exec`
- `touch .setup-complete` goes last in the exec - only after everything succeeds
- `step "<msg>"` for each top-level phase instead of `echo`; reserve plain `echo` for sub-detail lines that don't need to stand out
- The script stops at the first failing line; append `|| true` to a line that may fail
- Keep the script bash 3.2 compatible (macOS's bash), or use a `#!/usr/bin/env bash` shebang deliberately

## Scaffolding from the setup command

Frameworks like Nuxt and Symfony have their own scaffolding commands (`nuxi init`, `symfony new`), which expect an empty directory - and `.zdev/` is already there. There are two approaches depending on whether the scaffolding tool supports a force flag.

### Scaffold in-place (when the tool supports --force)

If the scaffolding command can run in a non-empty directory, scaffold directly in `/app`. This is the cleanest approach - no copying, no path issues.

On macOS with Mutagen, `.zdev` is in the ignore list so the container sees an essentially empty `/app`. On Linux with bind mounts, `.zdev/` is visible but scaffolding tools just add their own files alongside it.

**Example - Nuxt** (`nuxi init` supports `--force`) - `.zdev/run/setup.toml`:

```toml
description = "Scaffold the Nuxt app and start it"
run = '''
zdev start -q
step "Installing tools"
zdev exec app sh -c "corepack enable && apk add --no-cache git"
step "Scaffolding Nuxt project"
zdev exec app pnpm dlx nuxi@latest init . --template minimal --packageManager pnpm --gitInit=false --force
step "Preparing Nuxt modules"
zdev exec app npx nuxi prepare
step "Approving native module builds"
zdev exec app pnpm approve-builds --all
step "Finalizing"
zdev exec app sh -c "echo '.setup-complete' >> .gitignore && touch .setup-complete"
step "Setup complete! App will start automatically."
zdev info
'''
```

Key details:
- `nuxi init .` scaffolds into the current directory, not a temp dir
- `--force` allows a non-empty directory
- `npx nuxi prepare` runs Nuxt module initialization, which may prompt to install missing dependencies (e.g. `better-sqlite3` for `@nuxt/content`). This runs interactively via `zdev exec` so prompts work. Without this, the same prompts would fire in the container entrypoint where there's no terminal, crashing the container.
- `pnpm approve-builds --all` approves native module build scripts after prepare (which may have installed new packages)
- `echo '.setup-complete' >> .gitignore` appends our marker to the scaffolder's gitignore
- `COREPACK_ENABLE_DOWNLOAD_PROMPT` is set in config.yaml's environment, not repeated in each command

### Scaffold in /tmp (when the tool requires an empty directory)

Some scaffolding tools have no force flag and strictly require an empty directory. In this case, scaffold in `/tmp` inside the container, then copy the files to `/app`.

**This approach is safe for PHP** because Composer's autoloader uses `__DIR__` relative paths resolved at runtime. Moving `vendor/` between directories works fine. **It does NOT work reliably for Node.js/pnpm** because pnpm uses a symlink-based content-addressable store with paths tied to the install location.

**Example - Symfony** (`symfony new` requires an empty directory) - `.zdev/run/setup.toml`:

```toml
description = "Scaffold the Symfony app and start it"
run = '''
zdev start -q
step "Installing dependencies"
zdev exec app apk add --no-cache bash
step "Installing Composer"
zdev exec app sh -c "wget -qO- https://getcomposer.org/installer | php -- --install-dir=/usr/local/bin --filename=composer"
step "Installing Symfony CLI"
zdev exec app sh -c "wget https://get.symfony.com/cli/installer -O - 2>/dev/null | bash && cp \$HOME/.symfony5/bin/symfony /usr/local/bin/symfony"
step "Scaffolding Symfony project"
zdev exec app symfony new /tmp/app --no-git
step "Copying project files"
zdev exec app sh -c "cp -r /tmp/app/. /app/ && rm -rf /tmp/app && echo '.setup-complete' >> .gitignore && touch .setup-complete"
step "Setup complete! App will start automatically."
zdev info
'''
```

Key details:
- `symfony new /tmp/app --no-git` scaffolds into a temp directory (Symfony has no `--force` for existing dirs)
- `--no-git` skips git init, avoiding the need for git config in the container
- Composer and Symfony CLI are installed to `/usr/local/bin` so they're available in subsequent exec calls
- `cp -r /tmp/app/. /app/` copies all files (including dotfiles) into the project directory. The `.zdev/` directory in `/app` is preserved because Symfony doesn't create one.
- Composer and Symfony CLI are installed at runtime since `php:8.4-cli-alpine` doesn't include them

### When to use which approach

| Approach | Use when | Examples |
|----------|----------|---------|
| In-place with `--force` | The scaffolding tool supports non-empty directories | Nuxt (`nuxi init . --force`) |
| /tmp + copy | The tool strictly requires an empty directory AND the ecosystem's dependency dir is portable | Symfony (`symfony new`), Laravel |
| No scaffolding needed | The template includes all source files | Express, static sites |

**Rule of thumb:** Prefer in-place scaffolding when possible. Only use the /tmp approach when the tool has no force flag, and only when the language ecosystem supports moving the dependency directory (PHP/Composer: yes, Node.js/pnpm: no).

## Testing

```bash
zdev create ./my-template test-app
cd test-app
zdev run setup
```

Check that `zdev run setup` completes, the app URL loads, and `zdev restart` brings the app back without running setup again.

## Pitfalls of this pattern

**Container crashes before setup runs.** The command must keep the container alive while `.setup-complete` doesn't exist: use the wait loop, never a command that can fail before setup (like an unconditional `pnpm start`).

**`zdev exec` fails with "service not running".** The container crashed; `zdev logs` says why. Usual causes: a failing command, a missing wait loop, a shell syntax error.

**Framework prompts crash with "TTY initialization failed".** Some frameworks prompt at runtime (`@nuxt/content` asking to install `better-sqlite3`), and the container's command has no terminal. Trigger those checks during setup, where `zdev exec` provides one. For Nuxt: `npx nuxi prepare`.

**Scaffolder's `.gitignore`.** Don't ship a `.gitignore` the scaffolder also creates; append yours after scaffolding: `echo '.setup-complete' >> .gitignore`.
