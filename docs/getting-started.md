# Getting started

One project, grown step by step: from an empty directory to a running app with a database, a command, a secret and a coding agent in a sandbox. Each step links to the page with the details. You need zdev installed ([Installation](installation.md)) and Docker running.

## 1. A running project

```bash
zdev create express my-app
cd my-app
zdev start
```

`zdev start` pulls the image, starts the container, installs the dependencies and prints the project's URL: `https://my-app.0ploy.dev`. Open it with `zdev open`. Your code is in `my-app/` on your machine; edits show up in the container at once.

Everything zdev knows about the project is in one file, `.zdev/config.yaml` (shortened here):

```yaml
version: 1
name: ${PROJECTDIR}
domain: ${PROJECTNAME}.${ZDEV_DOMAIN}

services:
  app:
    image: node:24-alpine
    command: sh -c "corepack enable && pnpm install && exec pnpm start"
    working_dir: /app
    volumes:
      - ${PROJECTPATH}:/app
    environment:
      PORT: "3000"
    routing:
      port: 3000
```

Day to day you need four commands: `zdev start`, `zdev stop`, `zdev status` (what runs, and where) and `zdev logs -f app`. The rest is in the [CLI reference](cli.md).

## 2. Add a service

The app needs a database. Add a service next to `app`, give the app its address, and turn on the shared database UI:

```yaml
shared:
  db: true                  # Adminer, the database UI

services:
  app:
    # ... as before
    environment:
      PORT: "3000"
      DATABASE_URL: postgres://app:app@db:5432/app   # "db" is the service's name

  db:
    image: postgres:17
    volumes:
      - db_data:/var/lib/postgresql/data   # a named volume: survives zdev down
    environment:
      POSTGRES_USER: app
      POSTGRES_PASSWORD: app
      POSTGRES_DB: app
```

Apply it:

```bash
zdev start
```

`zdev start` compares the config with what runs: it creates `db`, recreates `app` because its environment changed, and leaves everything else alone. Run it after every config change.

Inside the project's network, services reach each other by name (`db:5432`). From your machine, `zdev open db` opens Adminer, which lists the project's database. Only services with a `routing:` block get a URL.

More: [Configuration](configuration.md) for every field, [Examples](examples.md) for complete configs, [Routing](routing.md) for more domains and TCP ports, [Shared services](shared-services.md) for mail, Redis and logs.

## 3. Add a command

Tasks you would otherwise put in a README go into `.zdev/run/`, one file per command:

```toml
# .zdev/run/db.toml
description = "Database tasks"
service = "db"             # run inside the db container

[jobs.shell]
description = "Open psql"
run = '''
psql -U app app
'''

[jobs.reset]
description = "Drop and recreate the database"
confirm = "Delete all data in the app database?"
run = '''
dropdb -U app --if-exists app
createdb -U app app
'''
```

```bash
zdev run              # list every command and job, with descriptions
zdev run db shell
zdev run db reset
```

Leave out `service` and the script runs on your machine, in the project directory, where it can call `zdev exec` itself. More: [Project commands](project-commands.md).

## 4. Add a secret

Real API keys don't belong in the config or in a `.env` file passed around the team. Put them in a [1Password Environment](https://www.1password.dev/environments) and reference it:

```yaml
variables:
  op-env: b7qmzx3kfpwj4hn2c6t8vydl5a   # the Environment's ID; not a secret, safe to commit

services:
  app:
    op-env: ${op-env}                   # every variable of the Environment becomes an env var
```

```bash
zdev start
```

zdev asks 1Password once (a Touch ID prompt) when it creates the container. A teammate who clones the repo runs `zdev start` and has the same secrets. After a value changed in 1Password: `zdev start --refresh-secrets`. More: [Secrets](secrets.md).

## 5. Let a coding agent work on it

```bash
zdev agent setup      # once per project: gets Claude Code, checks the login, offers a GitHub or GitLab token
zdev claude
```

Claude Code runs in a container built from the `app` service's image: it has the project's toolchain and source, reaches the project's services, and can run `zdev exec`, `zdev logs` and `zdev start` for this project. The sandbox itself can't reach your machine, your other projects or your tokens. That holds for the sandbox container only: a command Claude runs in the app's container with `zdev exec` has that container's normal network. Log in with `/login` the first time. The sandbox needs `bash` and `git` in the image; when they are missing (as in `node:alpine`), `zdev claude` prints the Dockerfile lines that add them. More: [Agents](agents.md).

To let an agent that runs on your machine operate zdev instead, install the skill: `npx skills add 0ploy/zdev`.

## When you are done

```bash
zdev stop             # stop the containers, keep everything
zdev down             # remove containers and network; volumes (the database) stay
zdev down -v          # remove the volumes too
```

## Where to go next

- An existing project without zdev: ask your coding agent to *"set up zdev for this project"* (with the skill installed), or write the config from [Configuration](configuration.md) and [Examples](examples.md).
- Something doesn't work: [Troubleshooting](troubleshooting.md) and [Stack notes](stack-notes.md).
- Two projects that need to talk: [Routing](routing.md#calling-other-projects-from-a-container) and [Linking](linking.md).
