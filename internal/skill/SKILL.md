---
name: clank
description: Deploy a project to Clank and manage Clank — projects, services, deploys, logs, env vars, endpoints, domains, databases, backups, servers. Use when the user wants to deploy, ship or host something on Clank, or asks about something running there.
---

# /clank

Deploy to and manage the Clank PaaS platform. All operations use the `clank` CLI.

## Usage

```
/clank <natural language request>
```

Examples:
- `/clank list my projects`
- `/clank deploy the ghost service`
- `/clank set DATABASE_URL on service abc123`
- `/clank restart the wordpress service`
- `/clank show servers`

## Before Any Operation

1. Run `clank whoami` to confirm authentication.
2. If it fails, ask the user to run `clank login` (it opens a browser), or to set `CLANK_TOKEN` to an access key.
3. A key may be limited to one project (`clank whoami` says so). If a command fails with "This access key cannot ...", do not retry or look for another login. Tell the user what you need.

## Deploy This Project

`clank ship` uploads the current folder, builds it on the user's server and prints the live URL. Nothing needs to be committed or pushed, and no Dockerfile is needed. The first run creates the project and service; later runs reuse them through `.clank/link.json`.

1. **Check first**, in the app's folder: `clank ship --plan -o json`. It changes nothing.
   - `ready: false` means something in `needs` is blocking. Fix items marked `"who": "agent"` yourself; ask the user about `"who": "human"`, all in one message.
   - `ENV_NOT_SET` does not block. Ask the user for values the app needs, have them in a `.env` file, and pass `--env-file .env`.
2. **Deploy**: `clank ship -o json`. Exit code 0 means live, 1 failed, 2 timed out.
   - `.env`, `*.pem` and `*.key` files are never uploaded. They are listed in `skipped_secrets`.
3. **Report** the `url`. If `verified` is false, say so and pass on the `note`.
4. **If it fails**, read `error_message` and `log_tail`, fix the cause, and run it again. The previous version stays live. The error on stderr has a `type`:

| `type` | What to do |
|---|---|
| `BUILD_FAILED` | Fix the code or add a Dockerfile. |
| `HEALTH_CHECK_FAILED` | The app must listen on `0.0.0.0`, on the port in `clank.toml`. Clank sets `PORT` only for Node.js servers it builds without a Dockerfile. |
| `CHOOSE_SERVER` | Ask the user which server, then pass `--server`. |
| `NO_SERVER`, `SERVER_OFFLINE`, `SERVER_NOT_RESPONDING` | The user must connect or start a server. |
| `SERVICE_NOT_UPLOADED` | That service builds from a Git repo. Use `clank deploy`, or pass `--name` for a separate one. |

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

## CLI Commands Reference

`<service>` is a name, slug or ID. `<project>` and `<server>` accept the same. Deleting a project needs its full ID.

With `-o json`, results go to stdout and errors go to stderr as `{"error": {"message", "status_code", "type", "hint"}}`.

### Projects
```bash
clank projects list                          # List all projects
clank projects create "My Project"           # Create project
clank projects delete <project-id>           # Delete project
```

### Services
```bash
clank services list --project <project>      # List services in project (or --all)
clank services info <service>             # Service details
clank services create --project <project> --name web --repo owner/repo --server <server>
clank services create --project <project> --name "app" --image nginx:latest --server <server>
clank services update <service> --server <server>  # Reassign server
clank services update <service> --name "new-name"     # Rename
clank services update <service> --port 3000           # Also --branch, --health-check-path, --dockerfile-path
clank services delete <service>
```

### Deploy & Rollback
```bash
clank deploy <service>                    # Deploy latest (streams logs)
clank deploy <service> --image <ref>      # Deploy pre-built image (skip build)
clank deploy <service> --wait -o json        # Deploy, block until finished, print the result
clank rollback <service>                  # Rollback to previous deployment
clank rollback <service> --to <deploy-id> # Rollback to specific deployment
```

### Logs
Piped output and `-o json` print recent logs and exit; add `--follow` to keep streaming.
```bash
clank logs <service>                         # Recent runtime logs
clank logs <service> --since 1h --tail 500   # Time window
clank logs <service> --build <deploy-id>     # Build logs of a deployment
```

### Run Commands and Databases
```bash
clank exec <service> -- <command>            # Run a command in the container
clank db shell <service> -c "SELECT 1"       # One-shot database query
```

### Several Services at Once
```bash
clank up <project> --dry-run                 # Preview a clank.toml with [[services]] and [[databases]]
clank up <project> --server <server> --deploy
```

### Environment Variables
```bash
clank env list <service>                  # List env vars (secrets masked)
clank env set <service> KEY=VALUE         # Set a variable (an existing secret stays secret)
clank env set <service> KEY=VALUE --secret # Set as secret
clank env set <service> K1=V1 K2=V2       # Set multiple at once
clank env set <service> -f .env           # Load from .env file
clank env reveal <service> KEY            # Show secret value
clank env delete <service> KEY            # Delete a variable
```

### Service Control
```bash
clank restart <service>                   # Restart the container
clank stop <service>                      # Stop the container
clank start <service>                     # Start a stopped container
```

### Custom Domains
```bash
clank domains list <service>              # List domains
clank domains add <service> example.com   # Add a domain
clank domains add <service> example.com --primary  # Add as primary
clank domains remove <domain-id>             # Remove a domain
clank domains recheck <domain-id>            # Re-check DNS verification
```

### Deployment History
```bash
clank deployments list <service>          # List all deployments (alias: deps)
clank deployments info <deployment-id>       # Deployment details
clank deployments events <deployment-id>     # Lifecycle events
clank deployments cancel <deployment-id>     # Cancel stuck deployment
clank deployments push <deployment-id>       # Push image to registry
```

### Push to Registry
```bash
clank push <service>                      # Push current deployment to registry
clank push <service> --no-follow          # Push without waiting for completion
```

### Backups
```bash
clank backups list <service>              # List backups
clank backups create <service>            # Create a backup
clank backups delete <service> <backup-id> # Delete a backup
```

### Resources (CPU & Memory)
```bash
clank resources <service>                 # View CPU/memory limits + server capacity
clank resources set <service> --cpu 1     # Set CPU limit (vCPU)
clank resources set <service> --memory 2048  # Set memory limit (MB)
clank resources set <service> --cpu 0.5 --memory 1024  # Set both
```

### Endpoints
```bash
clank endpoints list <service>            # List endpoints (alias: clank ep list)
clank endpoints create <service>             # Give a service a generated public URL
clank endpoints create <service> --hostname app.example.com --primary
clank endpoints update <endpoint-id> --hostname app.example.com  # Update hostname
clank endpoints update <endpoint-id> --primary  # Set as primary
clank endpoints remove <endpoint-id>         # Remove an endpoint
clank endpoints check <endpoint-id>          # Verify endpoint health
```

### Servers (Agent Hosts)
```bash
clank servers list                           # List enrolled servers
clank servers add "my-server"                # Register server, get install command
clank servers remove <server-id>             # Decommission server
```

### Access Keys
Keys for coding agents and CI. Create one only when the user asks, and prefer `--project` over `--full`.
- `clank keys create "<name>" --project <project> [--level read] [--expires 7d]`
- `clank keys list`, `clank keys revoke <id>`

### Teams
```bash
clank team list                              # List teams
clank team create "Team Name"                # Create team
clank team switch <name-or-id>               # Switch active team
clank team current                           # Show active team
clank team members                           # List members
clank team invite user@example.com           # Invite member
clank team invite user@example.com --role admin  # Invite with role
clank team role user@example.com developer   # Change role
clank team remove user@example.com           # Remove member
```

### Other
```bash
clank whoami                                 # Current user info
clank open <service> --print                 # Print the service URL (without --print: open it)
clank version                                # CLI version
clank update                                 # Self-update CLI
clank config get <key>                       # Get config value (base_url, team_id)
clank config set <key> <value>               # Set config value
clank skill install                          # Install this skill for Claude Code
```

## Critical Rules

- **Always verify auth first** with `clank whoami` before running commands
- **Use `-o json`** when piping CLI output into another command or parsing it
- **Use table format** (default) when showing results to the user
- **Never expose secret env var values** in output unless the user explicitly asks to reveal them
- **Ask before deleting** a service, project, endpoint or backup, and before `clank env reveal`
- **Agent servers** connect outbound via gRPC — if a server shows offline, the agent may have lost connection
