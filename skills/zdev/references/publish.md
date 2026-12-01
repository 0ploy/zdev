# Publishing to 0ploy

`zdev publish` runs the 0ploy CLI with 0ploy's own flag names; `zdev 0ploy <args>` runs any 0ploy command in the project, unchanged (zdev reads no flag after `0ploy`). Human docs: `docs/publish.md` in the zdev repo.

## Rules

- **Sign in first:** `zdev 0ploy login` (browser). Exit code 3 means not logged in or not allowed.
- **Which kind:** one service built from the project folder (bind mount of the project, no volume) = an app (`0ploy publish`, preview by default, `--prod` for production). Anything else = a stack (`0ploy stack publish`). zdev refuses app flags (`--prod`, `--git`, `--upload`, `--no-logs`, `--force`, `--timeout`, `--prebuilt`) on a stack and stack flags (`--set`, `--remove`) on an app.
- **`0ploy.stack.yaml` is the developer's once it exists:** the first stack publish writes it from `.zdev/config.yaml`; later runs deploy it as it is. Edit that file to change the deployment, not `.zdev/config.yaml`. `--regenerate` overwrites edits: only when asked.
- **What the conversion leaves out** (zdev prints each): bind mounts (the source is built for production; the service's `dockerfile:`/`image:`/`command:` are dev-only), dev settings (`NODE_ENV=development`, `APP_ENV=dev`, `APP_DEBUG=1`), values with the zdev domain or a host path, the shared mail catcher (`smtp://mail:1025`). Tell the developer what needs a production value (mail server, `APP_URL`).
- **1Password values are never written into the file:** `op-env://`/`op://` become questions answered on the first stack publish with `--set <service>__<NAME>=<value>`; `op-env:` Environments are not included (`zdev 0ploy env add <NAME>`). Never put a secret into `0ploy.stack.yaml` or a command line in shell history; `zdev 0ploy env add NAME --secret < file` reads stdin.
- **An app publish sends no `environment:`:** set variables once with `zdev 0ploy env add <NAME>`.
- **stdout is 0ploy's only:** `URL=$(zdev publish -q)`. Exit codes are 0ploy's: 2 usage or a stack file that needs changes (fix it, then publish again), 5 build failed (`zdev 0ploy logs --build`), 6 deployment failed after the build (`zdev 0ploy logs`).
- **Deleting a service:** a service removed from the stack file is deleted with its disks and snapshots, confirmed per service with `--remove <service>`. Never pass `--remove` without the developer's explicit go.

## In an agent sandbox

Both commands run in the sandbox; the developer's login does not come along. Without a granted 0ploy credential (`ZEROPLOY_TOKEN`, a placeholder the proxy swaps for `app.zeroploy.eu`), 0ploy answers exit 3: ask the developer to create a token in the 0ploy dashboard and add it with `zdev agent credentials add 0ploy --host app.zeroploy.eu --env ZEROPLOY_TOKEN ... --grant` on the host. Tokens can't be created from the CLI.
