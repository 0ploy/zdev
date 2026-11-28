# CLI reference

Every command supports `--help`. Project commands (`zdev run`) are documented in [project-commands.md](project-commands.md).

## Lifecycle

```bash
zdev start              # Start the project, or apply config changes to a running one
zdev start <service>    # The same for a single service (project setup runs idempotently)
zdev start --refresh-secrets  # Also check 1Password and recreate services whose secrets changed
zdev start --build      # Force rebuilding dockerfile: images
zdev start --no-build   # Never build; fail if a dockerfile: image is missing
zdev stop               # Stop containers (keeps them for quick restart)
zdev stop <service>     # Stop a single service container
zdev restart            # Stop + start every service (applies config changes too)
zdev restart <service>  # Bounce a single service container in-place, as it is
zdev update             # Another name for zdev start
zdev down        # Remove containers and network
zdev down -v     # Remove everything including volumes
zdev rename <n>  # Rename project, migrate volumes, restart
```

`zdev start` makes the project match its config, whatever state it is in: it creates what is missing, recreates the services whose config changed (image, environment, volumes, command, routing, ports, or the Dockerfile of a `dockerfile:` image), starts what is stopped and removes the containers of services no longer in the config. Running services whose config is unchanged are left alone, so running it again is cheap. A recreated container starts from its image again: anything written outside its volumes is gone.

## Development

```bash
zdev exec app bash              # Shell into a container
zdev exec app pnpm test         # Run a command
zdev run                        # List project commands (.zdev/run/)
zdev run <cmd> [job] [args]     # Run a project command
zdev logs                       # View logs
zdev logs -f app                # Follow logs for a service
zdev claude [service] [args]    # Claude Code in a sandbox of the project; shortcut for zdev agent run claude, every argument (--help too) goes to Claude (see docs/agents.md)
zdev pi [service] [args]        # pi in a sandbox of the project; shortcut for zdev agent run pi (see docs/agents.md)
zdev agent run claude|pi [service] [args]  # the same, spelled out
zdev agent update [claude|pi]  # get the newest Claude Code release / build the newest pi release now (default: both)
zdev agent setup [claude|pi]   # get the agent's build (and wait for it), check the login, pick the sandbox's service if it's ambiguous, give the project a GitHub or GitLab token
zdev agent credentials         # list the tokens sandboxes get, and which projects get them
zdev agent credentials add NAME  # add a token (asks, or: --host, --env, --command/--secret/--file, --placeholder-prefix, --preset npm|anthropic)
zdev agent credentials grant|revoke NAME [--all]  # for this project, or every project
zdev agent credentials test NAME  # read it as a session would (prints its length, never the value)
zdev agent credentials remove NAME
```

## Information

```bash
zdev status      # The project: URLs, services, volumes, sandboxes, shared services, notes (zdev info is the same)
zdev list        # List all projects
zdev config      # Show resolved configuration
zdev open        # Open the current project's URL in the browser
zdev open my-app # Open another registered project's URL
zdev open mail   # Open a shared service's UI: mail, db, redis, logs, router, or docs
```

`zdev status` works without Docker too, showing the config with unknown states. `zdev mail`, `zdev db`, `zdev redis`, `zdev docs` and `zdev volumes` still work for now and say what replaces them.

`zdev status` also lists running **agent sandboxes** (`zdev claude`) and warns when the sandbox's git sync stopped on a conflict (fix: `zdev mutagen repair-git`). `zdev stop` and `zdev down` end the project's sandboxes (a `zdev stop` from inside a sandbox doesn't end itself).

`zdev status` also flags **stale file mounts**. A bind mount of a single file is resolved to an inode, not a name, so when an editor (or any tool that writes a temp file and renames it into place) replaces the file, the container keeps the old, deleted one - the host copy looks perfectly fine while the container reads stale content or nothing at all. zdev reports which service and which path, and restarting that service reattaches the mount.

## Shared Services

```bash
zdev services status    # Check shared service status
zdev services start     # Start shared services
zdev services stop      # Stop shared services
zdev services recreate  # Rebuild shared service containers
```

## Link networks

```bash
zdev link create <name>                        # Create a named link network
zdev link join <name> <member> [<member>...]   # Add projects or services
zdev link leave <name> <member> [<member>...]  # Remove members
zdev link delete <name>                        # Remove link and disconnect all
zdev link ls                                   # List all links
zdev link status <name>                        # Show members and connection state
```

Details: [linking.md](linking.md).

## File Sync (macOS)

```bash
zdev mutagen status  # Check sync status
zdev mutagen flush   # Wait for sync to complete
zdev mutagen reset   # Recreate sync sessions (if stuck)
zdev mutagen repair-git  # Resolve .git sync conflicts with an agent sandbox
```

`zdev mutagen status` reports one line per synced directory, with the state of that mount's own sync session.

## Maintenance

```bash
zdev cleanup         # Prune resources no live project owns
zdev cleanup --force # ...without the confirmation prompt
zdev cleanup --purge-missing # ...including projects whose directory is missing, with their volumes
```

`zdev cleanup` lists what it would delete and asks before touching anything. It covers containers and volumes that no registered project's current config references, networks that no project or link owns, and state entries whose project directory is gone from disk. A project whose directory is missing keeps its volumes (its databases) and its registration, since the directory may only be away for now (an unmounted drive, a moved checkout); cleanup lists them, and `--purge-missing` removes them once they are gone for good.

Networks matter more than their size suggests: Docker's default address pool runs out after roughly 31 of them, and every project that was started and then deleted without `zdev down` leaves one behind. A network is kept whenever any container still references it, stopped ones included, because a container pins its network by ID and would otherwise refuse to start. A project whose config cannot be read is skipped with a warning and everything belonging to it is preserved.
