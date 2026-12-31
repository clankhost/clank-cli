---
name: clank
description: Deploy a project to Clank and manage Clank — projects, services, deploys, logs, env vars, endpoints, domains, databases, backups, servers. Use when the user wants to deploy, ship or host something on Clank, secure a server or connect it to Clank, or asks about something running there.
---

# /clank

Deploy to and manage the Clank PaaS platform. All operations use the `clank` CLI.

## Before Any Operation

1. Run `clank whoami` to confirm authentication.
2. If it fails, ask the user to run `clank login` (it opens a browser), or to set `CLANK_TOKEN` to an access key.
3. A key may be limited to one project (`clank whoami` says so). If a command fails with "This access key cannot ...", do not retry or look for another login. Tell the user what you need.

## Deploy This Project

`clank ship` uploads the current folder, builds it on the user's server and prints the live URL. Nothing needs to be committed or pushed, and no Dockerfile is needed. The first run creates the project and service; later runs reuse them through `.clank/link.json`.

1. **Check first**, in the app's folder: `clank ship --plan -o json`. It changes nothing.
   - `ready: false` means something in `needs` is blocking. Fix items marked `"who": "agent"` yourself; ask the user about `"who": "human"`, all in one message.
   - `ENV_NOT_SET` does not block. Ask the user to put the values the app needs in a `.env` file themselves, not in the chat, and pass `--env-file .env`.
2. **Deploy**: `clank ship -o json`. Exit code 0 means live, 1 failed, 2 timed out.
   - `.env`, `*.pem` and `*.key` files are never uploaded. They are listed in `skipped_secrets`.
3. **Report** the `url`. If `verified` is false, say so and pass on the `note`.
4. **If it fails**, read `error_message` and `log_tail`, fix the cause, and run it again. The previous version stays live. The error on stderr has a `type`:

| `type` | What to do |
|---|---|
| `BUILD_FAILED` | Fix the code or add a Dockerfile. |
| `HEALTH_CHECK_FAILED` | The app must listen on `0.0.0.0`, on the port in `clank.toml`. Clank sets `PORT` only for Node.js servers it builds without a Dockerfile. |
| `CHOOSE_SERVER` | Ask the user which server, then pass `--server`. |
| `NO_SERVER` | Ask the user for a Linux server that `ssh` can reach, then follow Set Up a Server. |
| `SERVER_OFFLINE`, `SERVER_NOT_RESPONDING` | The user must start the server or its agent. |
| `PLAN_LIMIT` | The plan has no room for another project or service. Show the user the message and let them choose. Never delete anything to make room without asking. |
| `SERVICE_NOT_UPLOADED` | That service builds from a Git repo. Use `clank deploy`, or pass `--name` for a separate one. |

### If the app saves data

Each deployment starts with a fresh copy of the app, so anything it wrote is gone unless you keep it. Choose before writing the app:

- **Files or SQLite** (the simplest, and enough for most small apps): write to one folder of its own, `/app/data`, and create the folder at startup. Deploy with `clank ship --volume /app/data -o json`. Later runs remember it. Never use `/app` itself. In Git Bash on Windows, write `//app/data`.
- **Postgres, MySQL, MongoDB or Redis**: put this in `stack.toml`, create the project if it is new (`clank projects create <project>`), and run `clank up <project> -f stack.toml --server <server> --deploy`:

  ```toml
  [project]
  name = "<project>"

  [[databases]]
  name = "app-db"
  engine = "postgres" # or mysql, mongo, redis
  ```

  Then put `DATABASE_URL=${{app-db.DATABASE_URL}}` in the `.env` file and deploy with `clank ship --project <project> --env-file .env -o json`. The others are `MYSQL_URL`, `MONGO_URL` and `REDIS_URL`. The database has no TLS and is only reachable inside the project.

### Deploy from a Git repo instead

Use this when the user wants deploys on every push (GitHub only), or the service already builds from a repo. Ask before committing or pushing.

```bash
clank services create --project <project> --name web --repo owner/repo --server <server> -o json
clank env set web -f .env --secret
clank deploy web --wait -o json
clank open web --print
```

Leave out `--port` and `--health-check-path` unless you know them; Clank detects both.

### When a deploy fails

1. Read `error_message` in the deploy output.
2. `clank deployments events <deployment-id>` shows which step failed.
3. `clank logs web --build <deployment-id>` shows the build and startup logs.

| Symptom | Usual fix |
|---|---|
| Health check failed, connection refused | The app listens on another port or on `127.0.0.1`. Fix it, or run `clank services update web --port <port>`. |
| Health check failed with 404 | Run `clank services update web --health-check-path ""` to let Clank find a path. |
| Repository not found | The user must connect the repo in the dashboard under Settings > Integrations. |
| Works, then crashes | Check `clank logs web` for a missing env var. |

## Set Up a Server

When the user wants a server secured ("lock down", "harden") or connected to Clank. You need a Linux server `ssh` can reach with a key, such as `root@203.0.113.10`. Never ask for a password or a private key. Every script step that worked prints a last line starting with `OK:`. Without it, the step failed, whatever the exit code; `STOPPED:` gives the reason.

1. **Look first.** This changes nothing:

   ```bash
   ssh root@<server> "curl -fsSL https://docs.clank.host/secure-server.sh | sh -s -- check"
   ```

2. **Show the plan, then stop and wait for a yes**, even if the user already asked you to lock it down. In a few short lines: automatic security updates, a new `deploy` login with the same SSH key and passwordless sudo, no passwords or root over SSH, and a firewall that opens only SSH, 80 and 443. Ask about anything under `Other open ports`, and what to call the server in Clank if that is not clear.
3. **Apply.** SSH and the firewall go back by themselves after 5 minutes unless you confirm, so do step 4 right away. Add `--allow <port>` for each other port to keep open, `--close-others` to close the rest, or `--no-web` if 80 and 443 should stay closed.

   ```bash
   ssh root@<server> "curl -fsSL https://docs.clank.host/secure-server.sh | sh -s -- apply"
   ```

4. **Confirm from a new login.** This proves nobody is locked out. If it fails, do not work around it: the settings go back on their own.

   ```bash
   ssh -o ControlPath=none deploy@<server> "curl -fsSL https://docs.clank.host/secure-server.sh | sudo -n sh -s -- confirm"
   ```

5. **Connect it**, unless the user only asked to secure it: `clank servers add <name> --ssh deploy@<server>`. It installs Docker if it is missing and finishes when the server is online.
6. **Report** what changed and the new login (`ssh deploy@<server>`).

If the user only wants the server connected, do only step 5, with the login that works now. If they log in as someone other than root, run every step as that user with `sudo -n sh`; they keep that login and no `deploy` is created. The script supports Ubuntu and Debian. Never reboot, or remove users, keys or packages, without asking.

## Everything Else

`clank --help` lists every command and `clank <command> --help` shows its flags. Check there instead of guessing. `<service>`, `<project>` and `<server>` accept a name, slug or ID.

```bash
clank projects list
clank services list --all
clank logs <service> --since 1h          # Prints recent logs and exits; --follow keeps streaming
clank env set <service> KEY=VALUE        # Add --secret for secrets, or -f .env for a file
clank rollback <service>
clank restart <service>
clank exec <service> -- <command>
clank endpoints create <service> --hostname example.com --primary  # Point its DNS at the server first
clank up <project> --dry-run             # Several services from one clank.toml
```

With `-o json`, results go to stdout and errors go to stderr as `{"error": {"message", "status_code", "type", "hint"}}`.

## Rules

- Never print secret values unless the user asks to see them.
- Ask before deleting anything, and before `clank env reveal`.
- Create an access key only when the user asks, and prefer `clank keys create --project <project>` over `--full`.
- For a private Docker image, ask the user to run `clank registries add <registry> --username <name>` themselves. Never ask for the token in chat.
- An offline server is one whose agent lost its connection. The user must check that machine.
