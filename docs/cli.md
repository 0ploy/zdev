# CLI reference

Every command and flag, one line each. `zdev <command> --help` has the long form. All commands take `--config <dir>` to act on the project in another directory instead of the one found from the working directory.

## Day to day

| Command | What it does |
|---|---|
| `zdev start` | Start the project, or apply config changes to a running one |
| `zdev start <service>` | The same for one service (network and volumes are still set up) |
| `zdev stop [service]` | Stop the project or one service; containers are kept |
| `zdev restart` | Stop and start the project, applying config changes |
| `zdev restart <service>` | Bounce one container as it is, without applying config changes |
| `zdev status` | The project: URLs, services, volumes, sandboxes, shared services, notes |
| `zdev open` | Open the project in the browser |
| `zdev exec <service> <command>` | Run a command in a service's container (`zdev exec app bash` for a shell) |
| `zdev logs [service]` | Show logs |
| `zdev run [command] [job] [args]` | Run a project command from `.zdev/run/`; without arguments, list them ([Project commands](project-commands.md)) |

`zdev start` makes the project match its config, whatever state it is in: it creates what is missing, recreates the services whose config changed (image, environment, volumes, command, routing, ports, or the Dockerfile of a `dockerfile:` image), starts what is stopped and removes the containers of services no longer in the config. Running services whose config is unchanged are left alone, so running it again is cheap. A recreated container starts from its image again: anything written outside its volumes is gone. `zdev update` is another name for `zdev start`, and `zdev info` for `zdev status`.

| Flag | On | Meaning |
|---|---|---|
| `--build` | `start` | Rebuild `dockerfile:` images even if the Dockerfile is unchanged |
| `--no-build` | `start` | Never build; fail if a `dockerfile:` image is missing |
| `--refresh-secrets` | `start` | Ask 1Password again and recreate services whose secrets changed ([Secrets](secrets.md)) |
| `-q`, `--quiet` | `start` | Don't print the project overview afterwards |
| `--raw` | `status` | Print the config's notes as plain text, not rendered Markdown |
| `-u`, `--user <name>` | `exec` | Run as this user or UID |
| `-w`, `--workdir <dir>` | `exec` | Run in this directory of the container |
| `-f`, `--follow` | `logs` | Keep streaming |
| `--tail <n>` | `logs` | Lines from the end (default 100, 0 for all) |
| `--open` | `logs` | Open the log viewer in the browser (same as `zdev open logs`) |
| `--show` | `run` | Print what a job would run, without running it |
| `--json` | `run` | List all commands and jobs as JSON |
| `-y`, `--yes` | `run` | Answer yes to a job's confirm prompt |
| `-v`, `--verbose` | `run` | Show the output of quiet jobs |
| `--convert-just` | `run` | Convert legacy `.zdev/commands/*.just` files ([justfiles](project-commands-justfile.md)) |

`zdev status` works without Docker too, showing the config with unknown states. It also lists running agent sandboxes, warns when a sandbox's git sync stopped on a conflict (fix: `zdev mutagen repair-git`), and flags stale file mounts ([Troubleshooting](troubleshooting.md#a-mounted-file-is-stale-in-the-container)).

## Projects

| Command | What it does |
|---|---|
| `zdev create <template> [name]` | Create a project from a template ([Templates](templates.md)) |
| `zdev list` | All projects zdev knows, with their state and path |
| `zdev open <project>` | Open another project in the browser |
| `zdev config` | The project's config after local overrides and variable substitution |
| `zdev rename <new-name>` | Rename the project and move its volumes |
| `zdev down` | Remove the project's containers and network; volumes stay |
| `zdev remove <name>` | The same for a project by name, also when its directory is gone |
| `zdev cleanup` | Remove containers, volumes and networks no project owns |

| Flag | On | Meaning |
|---|---|---|
| `--auto-start` | `create` | Run `zdev start` afterwards |
| `--auto-setup` | `create` | Also run the project's `setup` command, if it has one |
| `--branch <name>`, `--tag <name>` | `create` | Take the template from this branch or tag |
| `-v`, `--volumes` | `down`, `remove` | Also delete the volumes (the databases) |
| `--json` | `list` | Projects (name, path, status, last start, running agent sandboxes) and links as JSON |
| `-f`, `--force` | `down`, `remove`, `rename`, `cleanup` | Don't ask |
| `--purge-missing` | `cleanup` | Also remove projects whose directory is missing, with their volumes |

`zdev cleanup` lists what it would delete and asks first. A project whose directory is missing keeps its volumes and its registration unless you pass `--purge-missing`, since the directory may only be away for now (an unmounted drive, a moved checkout). Worth running now and then: Docker's default address pool runs out after roughly 31 networks, and every project deleted without `zdev down` leaves one behind.

## Shared services

| Command | What it does |
|---|---|
| `zdev open mail` | Mailpit, which catches the mail projects send |
| `zdev open db` | Adminer, the database UI |
| `zdev open redis` | Redis Insights |
| `zdev open logs` | Dozzle, the log viewer |
| `zdev open router` | The Traefik dashboard |
| `zdev open docs` | The docs page linking all of them |
| `zdev services status` | Which shared services run |
| `zdev services start` / `stop` | Start or stop them all |
| `zdev services recreate` | Recreate their containers |
| `zdev dns enable` / `disable` / `status` | The local DNS fallback, for routers that block answers pointing at 127.0.0.1 ([HTTPS and DNS](https-and-dns.md)) |

More in [Shared services](shared-services.md).

## Links between projects

| Command | What it does |
|---|---|
| `zdev link create <name>` | Create a named link network |
| `zdev link join <name> <member>...` | Add projects or single services (`project.service`) |
| `zdev link leave <name> <member>...` | Remove members |
| `zdev link delete <name>` | Remove the link and disconnect everyone |
| `zdev link ls` | List all links |
| `zdev link status <name>` | Members and connection state |

More in [Linking](linking.md).

## File sync (macOS)

| Command | What it does |
|---|---|
| `zdev mutagen status` | One line per synced directory with its session's state |
| `zdev mutagen flush` | Wait until everything is synced |
| `zdev mutagen reset` | Recreate the sync sessions; the host's version wins where the two differ |
| `zdev mutagen repair-git` | Resolve `.git` sync conflicts with an agent sandbox |

More in [File sync](file-sync.md).

## Publishing to 0ploy

| Command | What it does |
|---|---|
| `zdev publish` | Publish the project to 0ploy: an app with `0ploy publish`, anything else as a stack with `0ploy stack publish` (the first run writes `0ploy.stack.yaml` from `.zdev/config.yaml`) |
| `zdev 0ploy [args]` | Run the 0ploy CLI in the project with these arguments, unchanged (`zdev 0ploy login`, `zdev 0ploy logs -f`) |

| Flag | On | Meaning |
|---|---|---|
| `-m`, `--message <text>` | `publish` | Shown on the deployment |
| `--name <name>` | `publish` | The preview's name (app), or the stack's name on its first publish |
| `--no-wait` | `publish` | Return once the build is queued |
| `--json` | `publish` | Machine-readable output from 0ploy |
| `-q`, `--quiet` | `publish` | Print only the result: the URL |
| `-y`, `--yes` | `publish` | Answer every 0ploy prompt with yes or its default |
| `--org <id>` | `publish` | The 0ploy organization (id or slug) |
| `--debug` | `publish` | Print every 0ploy API request |
| `--no-color` | `publish` | No colors |
| `--prod` | `publish` (app) | Publish to production instead of a preview |
| `--git` | `publish` (app) | Build the pushed HEAD commit instead of uploading the folder |
| `--upload` | `publish` (app) | Upload the folder even when it is a clean, pushed checkout |
| `--no-logs` | `publish` (app) | Don't print the build log |
| `-f`, `--force` | `publish` (app) | Publish again even when nothing changed |
| `--timeout <d>` | `publish` (app) | Give up waiting after this long (default 20m) |
| `--prebuilt` | `publish` (app) | Publish the image made by `zdev 0ploy build` |
| `--set <svc>__<NAME>=<value>` | `publish` (stack) | A value the stack file asks for (repeatable) |
| `--remove <service>` | `publish` (stack) | Confirm that a service left out of the file is deleted with its disks (repeatable) |
| `--regenerate` | `publish` | Write `0ploy.stack.yaml` again from `.zdev/config.yaml`, overwriting edits |

More in [Publishing to 0ploy](publish.md).

## Coding agents

| Command | What it does |
|---|---|
| `zdev claude [service] [args]` | Claude Code in a sandbox of the project; every argument after it goes to Claude, `--help` included |
| `zdev pi [service] [args]` | The same for pi |
| `zdev agent run claude\|pi [service] [args]` | The two above, spelled out |
| `zdev agent setup [claude\|pi]` | Get the agent's build, check the login, give the project a GitHub or GitLab token |
| `zdev agent update [claude\|pi]` | Get the newest release now (default: both) |
| `zdev agent credentials` | List the tokens sandboxes get and which projects get them |
| `zdev agent credentials add <name>` | Add a token; asks for what isn't given as `--host`, `--env`, `--command`/`--secret`/`--file`, `--preset npm\|anthropic` |
| `zdev agent credentials grant\|revoke <name> [--all]` | For this project, or every project |
| `zdev agent credentials test <name>` | Read it as a session would; prints its length, never the value |
| `zdev agent credentials remove <name>` | Delete it and every grant of it |

`zdev stop` and `zdev down` end the project's sandboxes. More in [Agents](agents.md).

## zdev itself

| Command | What it does |
|---|---|
| `zdev systemcheck` | Check Docker, DNS, certificates and helper tools |
| `zdev systemcheck --install-ca` | Install the local certificate authority |
| `zdev self-update` | Update zdev to the newest release |
| `zdev version` | Print the version |
| `zdev completion <shell>` | Print a shell completion script |

## Deprecated

These still work, are hidden from `zdev --help`, and print what replaces them.

| Command | Use instead |
|---|---|
| `zdev mail`, `zdev db`, `zdev redis`, `zdev docs` | `zdev open mail`, `db`, `redis`, `docs` |
| `zdev volumes` | `zdev status` for the project's volumes, `docker volume ls` for all |
| `zdev <name>` for `.zdev/commands/<name>.just`, `zdev step` | `zdev run <name>` after `zdev run --convert-just` |
