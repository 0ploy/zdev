# Publishing to 0ploy

A project that runs in zdev goes to [0ploy](https://app.zeroploy.eu) with one command:

```sh
zdev 0ploy login      # once: sign in through the browser
zdev publish          # a preview, or the stack; prints the URL
zdev publish --prod   # an app straight to production
```

`zdev publish` is a front end to the 0ploy CLI: the upload, the build log and the URL at the end are 0ploy's, and its flags have the same names as `0ploy publish` and `0ploy stack publish`, so a command line works with either tool. `zdev 0ploy <args>` runs any other 0ploy command in the project, unchanged (`zdev 0ploy logs -f`, `zdev 0ploy env add STRIPE_KEY`, `zdev 0ploy promote <deployment>`). zdev reads no flag after `0ploy`.

## The 0ploy CLI

zdev uses the `0ploy` on your PATH when it is version 0.8.0 or newer. Otherwise it downloads its own copy into `~/.zdev/bin` on first use (one line on stderr, checked against a SHA-256 pinned in zdev) and keeps it at the version that zdev release pins. The login is shared: signing in with `zdev 0ploy login` or with a standalone `0ploy login` is the same thing.

## App or stack

- **An app:** the project has one service, built from the project folder (a bind mount of the project), with no volume. It goes out with `0ploy publish`: a preview with its own URL, or production with `--prod`. Railpack builds it, as it builds any folder. Its `environment:` is not sent with an app publish; zdev lists the variables that would apply, and `zdev 0ploy env add <NAME>` sets each once.
- **A stack:** anything else, for example an app and its database. It goes out with `0ploy stack publish`, from `0ploy.stack.yaml`.

When the project has no `0ploy.stack.yaml` yet, the first stack publish writes it from `.zdev/config.yaml`, then publishes it. Commit the file: from then on it is yours, and `zdev publish` publishes it as it is (edit it to change disks, ports or variables). `zdev publish --regenerate` writes it again from the zdev config and overwrites your edits.

## What the stack file gets from the zdev config

zdev takes out what only exists on your machine, lists every change, and hands the rest to 0ploy, which maps databases and caches to its managed services, points addresses such as `db:3306` at the stack's own services, and generates secrets (`*_SECRET`, `*_PASSWORD`, ...) per stack:

| In `.zdev/config.yaml` | In the stack |
|---|---|
| A service with a bind mount of the project (or of a folder in it with a `package.json`, `composer.json`, `go.mod`, ...) | Built from that folder for production; the service's `dockerfile:`, `image:` and `command:` belong to the dev setup and are not used |
| `dockerfile:` without such a mount | Built from that Dockerfile |
| `image:` | The image, or 0ploy's managed service for databases and caches it offers |
| `routing.port` | The port, reachable from the internet |
| Named volumes | Disks (they start empty) |
| Other bind mounts | Left out: put the files into the image, or use a disk |
| `environment:` (project and service level) | The variables, except the ones below |
| `op-env://` and `op://` values | Asked for on the first publish (`--set <service>__<NAME>=value`); zdev never resolves a secret into the file |
| `op-env:` on a service | Not included; set its variables with `zdev 0ploy env add` |
| Dev settings: `NODE_ENV=development`, `APP_ENV=dev`, `APP_DEBUG=1` and the like | Left out |
| Values with the zdev domain (`https://shop.0ploy.dev`) or a path on your machine | Left out: set them to the deployment's address |
| The shared mail catcher (`smtp://mail:1025`, `SMTP_HOST: mail`) | Left out: set your mail server |
| Shared services, Mutagen, labels | Not needed |

## Flags

`--message`, `--name`, `--no-wait`, `--json`, `-q`, `-y`, `--org`, `--debug` and `--no-color` apply to both. `--prod`, `--git`, `--upload`, `--no-logs`, `--force`, `--timeout` and `--prebuilt` apply to an app, `--set` and `--remove` to a stack: zdev refuses a flag the project's kind doesn't have instead of ignoring it. The [CLI reference](cli.md#publishing-to-0ploy) has every flag.

Only 0ploy writes to stdout, as with 0ploy itself: `URL=$(zdev publish -q)` holds the URL. zdev ends with 0ploy's exit code (2 for a missing flag or a stack file that needs changes, 5 for a failed build, 6 for a failed deployment).

## From an agent sandbox

`zdev publish` and `zdev 0ploy` work in `zdev claude` and `zdev pi`: the 0ploy CLI is in every sandbox, and both commands run there, not on your machine. Your login does not come along. To let an agent publish, create a token for it in the 0ploy dashboard (account page; tokens are created only there, so a token can't mint more of itself). Leave secret access unticked unless the agent must read secret values. Store the token in 1Password or an owner-only file, and add it as a credential for `app.zeroploy.eu` in the variable `ZEROPLOY_TOKEN`:

```sh
zdev agent credentials add 0ploy --host app.zeroploy.eu --env ZEROPLOY_TOKEN \
  --secret op://Private/0ploy-agent/credential --grant
```

The sandbox gets a placeholder, and the proxy swaps the token in for `app.zeroploy.eu` only ([Agents](agents.md)). The agent can do whatever the token can, `zdev 0ploy apps rm` included: give it its own token, and revoke it with `zdev 0ploy tokens rm` when it's no longer needed. Under `egress: enforce`, also add the storage host that uploads go to (the session's egress log names it) to `allow_hosts`.
