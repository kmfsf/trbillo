<!--
What to enter in Railway's template editor (Workspace ▸ Templates ▸ New
Template). Templates are made in its web pages; this is the copy of record.
Published at https://railway.com/deploy/trbillo

Template name:        Trbillo
Short description:    Kanban boards for your team and its AI agents, on a server of your own.
Service name:         trbillo
Source:               Docker image  ghcr.io/kmfsf/trbillo:latest
Volume:               mount path /data
Networking:           public HTTP, port 8080
Healthcheck path:     /healthz
Variables:
  TRBILLO_ADMIN_PASSWORD  = ${{secret(24)}}
      description: The admin account's password (username "admin"). Used once, on the first start.
  PORT                    = 8080
      description: The port the server listens on. Leave as is.

Everything below is the template's overview, in the structure Railway requires.
-->

# Deploy and Host Trbillo on Railway

Trbillo is a shared kanban board on a server of your own: boards, lists and cards with labels, due dates, checklists and comments, updated live for everyone looking. AI agents can work on the same boards through its built-in MCP server.

## About Hosting Trbillo

Trbillo is a single container with a single volume. Accounts and boards are in one SQLite file in the volume at `/data`, so there is no separate database to run. Railway provides the HTTPS address. Hosting it means using the volume's backups and redeploying when a newer image is published.

## Common Use Cases

- Task boards for a team that wants its data on infrastructure it controls
- Boards that people and AI agents, such as Claude Code, work on together
- A personal board without a subscription

## Dependencies for Trbillo Hosting

- A Railway volume mounted at `/data` (included in this template)

### Implementation Details

- Website and guides: https://trbillo.com
- Source code: https://github.com/kmfsf/trbillo
- Container image: `ghcr.io/kmfsf/trbillo`

After deploying:

1. Open the service's public domain and sign in as `admin`. The password was generated for you: it is `TRBILLO_ADMIN_PASSWORD` on the service's Variables tab.
2. On the Teams tab, create a team with an invitation code.
3. Sign out, register your own account with that code, and give the code to your team. The admin account manages people and has no boards of its own.

Changing `TRBILLO_ADMIN_PASSWORD` later changes nothing. To set a new admin password, run `trbilloctl -set-admin` in the service's shell.

## Why Deploy Trbillo on Railway?

Railway is a singular platform to deploy your infrastructure stack. Railway will host your infrastructure so you don't have to deal with configuration, while allowing you to vertically and horizontally scale it.

By deploying Trbillo on Railway, you are one step closer to supporting a complete full-stack application with minimal burden. Host your servers, databases, AI agents, and more on Railway.
