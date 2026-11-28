# Troubleshooting

## "DNS doesn't resolve"

`0ploy.dev` uses wildcard DNS pointing to `127.0.0.1`. If it doesn't work:

1. Check: `dig my-app.0ploy.dev` should answer `127.0.0.1`.
2. No answer at all: many home and office routers drop DNS answers that point at 127.0.0.1 (DNS rebinding protection). Run `zdev dns enable`: it resolves the zdev domain on your machine and leaves all other DNS alone ([HTTPS and DNS](https-and-dns.md)).
3. Corporate VPNs sometimes block external DNS: `zdev dns enable` covers that too.

## "Can't reach another project's URL from a container"

`https://other.0ploy.dev` from inside a container should go through the router (see [Routing](routing.md#calling-other-projects-from-a-container)). If it doesn't:

- `zdev exec app getent hosts other.0ploy.dev` prints `127.0.0.1`: the hostname isn't known to the router. Start the target project once (that registers its hostnames), then `zdev start` the calling project. Both need `shared.router` enabled.
- A certificate error: the client doesn't trust the zdev CA. zdev mounts a bundle with it over the system CA files and sets `NODE_EXTRA_CA_CERTS` and `REQUESTS_CA_BUNDLE` (see [HTTPS from inside containers](https-and-dns.md#https-from-inside-containers)). Check `zdev exec app ls /etc/zdev`: if it's empty or missing, run `zdev update` to recreate the containers. Java needs the CA imported into its keystore.

## "Containers won't start"

```bash
zdev down           # clean up
zdev start          # try again
zdev logs -f app    # check what's happening
```

## "File sync is slow" (macOS)

```bash
zdev mutagen status   # check if Mutagen is running
zdev mutagen reset    # recreate sync sessions if stuck
```

## A mounted file is stale in the container

A bind mount of a single file is resolved to an inode, not a name. When an editor (or any tool that writes a temp file and renames it into place) replaces the file, the container keeps the old, deleted one: the host copy looks fine while the container reads stale content or nothing at all. `zdev status` reports which service and which path; `zdev restart <service>` reattaches the mount.

## "Port already in use"

zdev uses ports 80 and 443 for the shared router. Check what's using them:

```bash
lsof -i :80
lsof -i :443
```

## 1Password: "No accounts configured for use with 1Password CLI" (macOS)

`op` finds your account through the 1Password desktop app, not its own config. If `op account list`
prints nothing:

1. The 1Password app is installed in `/Applications`, signed in and unlocked as the same macOS user
   that runs `op`.
2. In the app, **Settings > Developer > Integrate with 1Password CLI** is on. Quit the app (⌘Q),
   reopen it, then open a new terminal window.
3. **macOS permission (common on fresh installs):** the first time `op` talks to the app, macOS asks
   whether your terminal may access data from another app. If that prompt was dismissed or denied,
   `op` silently finds no accounts. Allow your terminal (Terminal, iTerm, Ghostty, cmux, …) under
   **System Settings > Privacy & Security > App Management**, or reset the decision so macOS asks
   again: `tccutil reset All <terminal-bundle-id>` (e.g. `com.apple.Terminal`), restart the
   terminal, run `op account list` and click **Allow**.

If `op account list --debug` still shows nothing useful, try the built-in Terminal.app: if it works
there, the permission in step 3 is the cause.

## Symfony/Sylius/Laravel: stuck "Loading…" debug toolbar, broken admin login, mixed-content errors

Traefik terminates HTTPS and forwards plain HTTP to your app on its internal port. Without a
trusted-proxy config, Symfony (and Laravel) treat the inbound request as HTTP and generate
`http://` URLs inside the HTTPS page - the browser blocks them as mixed content, so the Symfony
debug toolbar hangs on "Loading…" and features that redirect or build absolute URLs (admin login,
password reset emails, asset manifests) break.

Fix - add one env var on the app service:

```yaml
services:
  app:
    environment:
      SYMFONY_TRUSTED_PROXIES: private_ranges    # Symfony/Sylius (RFC1918 + 127.0.0.1)
      # Laravel equivalent:
      # TRUSTED_PROXIES: "*"                      # for the TrustProxies middleware
```

Then apply with `zdev update`. Any framework that generates absolute URLs while running behind
a reverse proxy needs similar awareness.

More on particular stacks (pnpm, Composer, asset builds, trusted proxies): [Stack notes](stack-notes.md).
