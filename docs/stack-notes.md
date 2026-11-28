# Stack notes

What tends to go wrong with particular stacks in a container behind zdev's router, and the fix. For errors that aren't stack-specific see [Troubleshooting](troubleshooting.md).

## Node.js with pnpm

**Corepack prompt:** Node.js ships with corepack but pnpm must be downloaded on first use. Suppress the confirmation prompt:

```sh
export COREPACK_ENABLE_DOWNLOAD_PROMPT=0 && corepack enable
```

Always `export` the variable so it applies to all subsequent commands in the same `sh -c`.

**Native module build scripts:** pnpm v10 blocks build scripts by default. After installing dependencies, run:

```sh
pnpm approve-builds --all
```

This approves all pending native modules (like `better-sqlite3`, `esbuild`, `@parcel/watcher`) non-interactively and triggers their build/download of prebuilt binaries. Run it AFTER `pnpm install` so there are packages to approve. It saves the approvals to `package.json` so they persist across reinstalls.

**File watching:** Use Node.js built-in `--watch` mode (Node 22+) for automatic restarts:

```json
"scripts": {
  "start": "node --watch app.js"
}
```

Frameworks like Nuxt and Next.js have their own HMR - no extra config needed.

**Runtime dependency prompts:** Some Nuxt modules (like `@nuxt/content`) prompt to install missing dependencies at runtime. These prompts need a terminal, which a container's command doesn't have. Run the framework's prepare step where there is one: `zdev exec app npx nuxi prepare`.

## PHP with Composer

**Installing Composer:** The `php:*-cli-alpine` images don't include Composer. Install it at runtime:

```sh
wget -qO- https://getcomposer.org/installer | php -- --install-dir=/usr/local/bin --filename=composer
```

**Installing Symfony CLI:** For the Symfony dev server and `symfony new` command:

```sh
apk add --no-cache bash
wget https://get.symfony.com/cli/installer -O - 2>/dev/null | bash
export PATH="$HOME/.symfony5/bin:$PATH"
```

**Dev server:** Use the Symfony CLI server for full compatibility:

```sh
symfony server:start --no-tls --port=8000 --allow-all-ip
```

`--no-tls` because zdev handles HTTPS via Traefik. `--allow-all-ip` binds to `0.0.0.0`.

**vendor/ portability:** Unlike Node.js, PHP's `vendor/` directory uses `__DIR__` for path resolution at runtime. Copying `vendor/` between directories (e.g. from `/tmp/app` to `/app`) works fine. Node's `node_modules` (pnpm especially) can't be moved like that.

**Raise `memory_limit`:** the PHP CLI default (128 MB) OOMs on Symfony `cache:clear` post-install scripts, Composer dependency solving on large projects, and anything that loads the full container. Add a drop-in ini file, in the image (`dockerfile:`) so it survives container recreation:

```sh
printf 'memory_limit=-1\n' > /usr/local/etc/php/conf.d/zz-app.ini
```

**Install missing PHP extensions:** `php:8.3-cli-alpine` ships only a minimal set. Projects like Sylius, Shopware, and Akeneo need `intl pdo_mysql gd bcmath opcache exif zip` at minimum. Bake them into a dev image via `dockerfile:` so they survive container recreates instead of being reinstalled by the entrypoint every time:

```yaml
# .zdev/config.yaml
services:
  app:
    dockerfile: .zdev/Dockerfile
```

```dockerfile
# .zdev/Dockerfile
FROM php:8.3-cli-alpine
ADD --chmod=755 https://github.com/mlocati/docker-php-extension-installer/releases/latest/download/install-php-extensions /usr/local/bin/
RUN install-php-extensions intl pdo_mysql gd bcmath opcache exif zip
```

([install-php-extensions](https://github.com/mlocati/docker-php-extension-installer) resolves each extension's build deps automatically.)

**Trusted proxies (Symfony/Sylius/Laravel/Shopware):** Traefik terminates HTTPS and forwards HTTP to the app. Without a trusted-proxy config, Symfony generates `http://` URLs inside the HTTPS page - the browser blocks them as mixed content, the debug toolbar hangs on "Loading…", and admin login breaks. Set this in the app service `environment:`:

```yaml
environment:
  SYMFONY_TRUSTED_PROXIES: private_ranges    # Symfony 6.3+ shorthand
  # Laravel equivalent uses TRUSTED_PROXIES=* for the TrustProxies middleware
```

This is required for any PHP framework that builds absolute URLs while running behind a reverse proxy. It's the single most common runtime surprise on PHP framework templates.

**Asset pipelines (Webpack Encore, Vite):** Many PHP framework templates ship a `package.json` and build JS/CSS at install time (Sylius 2.x via Webpack Encore, Shopware 6 admin, most custom themes). Add Node to the app container and build the assets:

```sh
apk add --no-cache nodejs npm
npm install --no-audit --no-fund && npm run build
```

Make it an idempotent step at container boot, so `zdev down && zdev start` regenerates the bundle:

```sh
if [ -f package.json ] && [ ! -f public/build/shop/manifest.json ]; then
  npm install --no-audit --no-fund && npm run build;
fi
```

This matters because `public/build` lives in `mutagen.ignore` (binary, regenerable), so it's lost on container recreation. Without the rebuild at boot, the first page load after a clean start 500s on a missing `manifest.json`.

**Mailer DSN:** for any Symfony/Sylius app, wire mail to Mailpit with `MAILER_DSN: "smtp://mail:1025"` (no auth, no TLS). For Laravel: `MAIL_HOST=mail MAIL_PORT=1025 MAIL_ENCRYPTION=null`.

**Log retention with `shared.logs: true`:** Dozzle streams from Docker's per-container log buffer; it does not store logs itself. Logs survive `zdev down` and Docker Desktop restarts, but are lost whenever the container is recreated (a `zdev start` after a config change, `zdev down`, or `zdev services recreate`). Anything you need to keep belongs in a file inside the project.


## Any framework behind the router

**The dev server must listen on all interfaces.** Dev servers default to `localhost`, which nothing outside the container can reach. Set `HOST=0.0.0.0` (Node), `--host 0.0.0.0` (Vite), or `--allow-all-ip` (Symfony CLI).

**`curl` returns 200 but the browser shows errors.** Mixed content, CSP violations and JS errors only show in a browser. Check the console and the network tab, not just the status code.
