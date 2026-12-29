# Trbillo

A small, self-hosted, real-time collaborative Kanban board. Single Go
binary, SQLite for storage, no JavaScript build step, no external services.

## Features

- Boards, lists, cards with drag-and-drop reordering and moves between
  lists
- Cards have a title, body, link, due date, labels, assignees, checklist,
  and threaded comments
- Real-time multi-user sync over WebSockets
- Per-user accounts with bcrypt-hashed passwords, server-side sessions,
  CSRF protection, and Origin-based same-site enforcement
- Invitation-code signups: an open `PUBLIC` code for 30-day trial
  accounts, plus admin-created teams with rotatable signup codes whose
  members can find each other when inviting people to boards
- Reserved `admin` account with an admin panel: read-only view of every
  board, user management (create/delete, set passwords, change teams),
  team/code management, board-member and ownership administration
- API tokens, and a built-in MCP server (`trbillo mcp`) so an AI agent can
  create boards, add and edit cards, and move them along
- Themable UI (dark, light, autumn, spring)
- Mountable under a URL subpath (e.g. `/trbillo`) via `BASE_PATH`, so it
  can sit alongside other apps, or a static site, on one domain: routes,
  assets and the session cookie all live under the prefix, and `/` and
  the bare prefix redirect to it (trbillo.com runs this way, with its
  marketing pages at the root and the app at `/app/`)
- Statically linked single binary (~10 MB) — drop it onto any Linux box

## Quick start (local dev)

```bash
go run .
```

Then open <http://localhost:8080>. The SQLite file is created at
`./trbillo.db` on first run. Register an account on the auth screen and
you're in.

Environment variables (all optional):

| Env | Default | Purpose |
|---|---|---|
| `BASE_PATH` | empty | URL prefix to mount under (`/trbillo`, `/app`); see DEPLOY.md |
| `BIND_HOST` | `127.0.0.1` | Interface to bind; `0.0.0.0` exposes the server to other hosts |
| `PORT` | `8080` | TCP port to bind |
| `DB_PATH` | `./trbillo.db` | SQLite file location |
| `STATIC_DIR` | `./static` | Frontend assets directory |
| `PUBLIC_CODE` | `PUBLIC` | The PUBLIC team's invitation code in a new database |
| `CLIENT_IP_HEADER` | empty | Header with the visitor's address, set by a proxy on another machine or in another container. Only for a server reachable solely through a proxy that overwrites it; a proxy on the same machine needs no setting |

`GET /healthz` answers `ok` while the server and its database work.

## Resetting a password

There is no self-service "forgot password" flow (the server sends no
email). Instead, the binary doubles as an admin CLI:

```bash
./trbillo -reset-password alice        # or go run . -reset-password alice
```

Accepts a username or email, prompts for the new password twice (input
hidden), and logs the user out of all existing sessions. It uses
`DB_PATH` to find the database, so on a production install run it as
the service user with the production path:

```bash
sudo -u trbillo DB_PATH=/var/lib/trbillo/trbillo.db \
  /opt/trbillo/trbillo -reset-password alice
```

Safe to run while the server is up. For scripted use, pipe the new
password as a single line on stdin.

## Teams and invitation codes

Creating an account requires an invitation code. Each code belongs to a
**team**: the code is the secret people type at signup, the team is who
they permanently become. Because they're separate, the admin can rotate
a team's code at any time (say, if it leaks or attracts spam) without
affecting existing members — only future signups need the new code.

- The **`PUBLIC` team** always exists (seeded at startup with code
  `PUBLIC`) and lets anybody register — that's what makes a deployment
  work as an open demo. PUBLIC accounts are **trial accounts**: an
  hourly server job deletes them 30 days after signup, *including any
  boards they own*, and they see a banner showing their deletion date.
  Getting spammed? Rotate the PUBLIC code. To keep a trial user, the
  admin can move them to a real team from the Users tab.
- **Other teams** are created by the admin (Teams tab) with a name
  (e.g. `Snakkos`) and a code (e.g. `LUNCHTIME`). Their accounts are
  permanent, and teammates see each other in the board invite dialog's
  "Your Team" list — by team name only, so people can be invited across
  boards without anyone learning a signup code.
- Accounts with **no team** (the admin user, accounts created by the
  admin without a team, and accounts that predate this feature) are
  permanent and belong to no team.

Deleting a team closes it for new signups; existing accounts keep their
team and visibility.

## Admin user

The username `admin` is reserved: nobody can register it, and the server
creates the account automatically at startup with an unusable password,
so it stays locked until you explicitly enable it:

```bash
./trbillo -set-admin     # creates admin if needed, prompts for a password
```

(`-reset-password admin` also works once the account exists.)

Logging in as `admin` opens an admin panel instead of the normal
dashboard (`/admin` leads to it too), with three tabs:

- **Boards** — a sortable, filterable, searchable index of every board
  with owner and member counts. From here the admin can open any board
  in a strictly read-only view (no card/list editing, no drag-and-drop),
  inspect each board's membership, remove members, and transfer board
  ownership (the previous owner stays on the board as a member).
- **Users** — a sortable, searchable table of every account with its
  team. The admin can create users (optionally on a team), change a
  user's team (e.g. move someone from PUBLIC onto a real team to make
  them permanent), set passwords (logging that user out everywhere),
  and delete users. Deleting a user who still owns boards is blocked
  until their boards are reassigned or deleted.
- **Teams** — create teams (name + signup code), rotate a team's code,
  see member counts, and delete teams (PUBLIC is protected).

The admin account itself cannot be deleted, cannot own or join boards,
and cannot edit board content — it is a management account, not a
collaborator.

## Agents

An agent is an account for a program, such as an AI agent. It has no
password, only a token, and it sees only the boards it makes and the ones it
is invited to. Everyone can make their own (up to ten) from the key button at
the bottom of the sidebar, and there replace an agent's token or delete it.

An agent belongs to the person who made it: it is on their team, its boards
become theirs when it is deleted, and it is deleted with them. Agents can't
make agents or tokens.

In the admin panel's Users tab agents are marked, and the admin can make them,
replace their tokens, delete them and change whose they are. An agent made
there or on the command line can belong to nobody.

## API tokens

A program can use the REST API as a user, without that user's password, by
sending a token:

```bash
curl -H "Authorization: Bearer trb_..." https://example.com/api/boards
```

Make and revoke tokens for your own account from the same key button.
A token can do whatever its user can do on boards, but it can't create or
list tokens, and `admin` can't have one. Tokens don't expire. Only a hash is
stored, so a token is shown once. Resetting an account's password revokes
its tokens.

On the server, the binary manages them too (with `DB_PATH` set, as for
`-reset-password` above). The token is the only thing on stdout, so it can
go straight into a file:

```bash
./trbillo -new-agent robot > token      # new agent that belongs to nobody, plus a token
./trbillo -new-agent robot -team Acme   # the same, on a team
./trbillo -new-token alice > token      # another token for an existing account
./trbillo -revoke-tokens robot          # revoke all of an account's tokens
```

The routes are listed in `routes` in `main.go`. In a `PATCH`, a field you
leave out keeps its value, so moving a card is just
`PATCH /api/tasks/{id}` with `{"list_id": "..."}`; it lands at the bottom of
that list. Send `"due_date": null` to clear a due date.

## AI agents (MCP)

Trbillo is a [Model Context Protocol](https://modelcontextprotocol.io)
server, so an AI agent can work on boards. Make an agent with the key button
in the sidebar: it shows a command that adds Trbillo to Claude Code, like
this one.

```bash
claude mcp add --transport http --scope user trbillo https://example.com/mcp \
  --header "Authorization: Bearer trb_..."
```

Any other MCP client that speaks HTTP and can send a header works too. The
address is where Trbillo is, including any base path, plus `/mcp`.

For clients that can only start a local program, `trbillo mcp` offers the
same tools over stdin and stdout. It runs next to the agent and talks to your
Trbillo over HTTPS.

| Env | Default | Purpose |
|---|---|---|
| `TRBILLO_URL` | required | Where Trbillo is, including any base path |
| `TRBILLO_TOKEN_FILE` | `~/.trbillo/token` | File holding the API token |
| `TRBILLO_TOKEN` | empty | The token itself, instead of a file |

The tools list, read, create and share boards; add and rename lists; add,
edit, move, label, assign and comment on cards; and work their checklists.
None of them deletes anything. Give each AI agent its own account (see
[Agents](#agents)), so the activity log says who did what, and invite it only
to the boards it should work on.

## In a container (Docker, Railway)

```bash
docker run -d --name trbillo -p 127.0.0.1:8080:8080 -v trbillo:/data \
    -e TRBILLO_ADMIN_PASSWORD='choose one' ghcr.io/kmfsf/trbillo:latest
```

Everything it stores is in the one volume. On Railway, deploy it from the
template: https://railway.com/deploy/trbillo. See
[deploy/docker/README.md](deploy/docker/README.md) for Railway, updates and
settings.

## Production deployment

See [DEPLOY.md](DEPLOY.md) for the full guide: cross-compile, systemd
unit, Caddy reverse-proxy config (automatic HTTPS), backups, upgrades.

The short version:

```bash
./deploy.sh user@your-server
# then on the server:
ssh user@your-server
tar xzf trbillo-install.tar.gz && cd trbillo-install && sudo ./install.sh
```

## Project layout

```
main.go           HTTP routing, env config, static-asset templating
handlers.go       REST + WebSocket handlers, middleware, validation
db.go             SQLite schema, migrations, query helpers
models.go         Domain types
agents.go         Accounts for programs: who may make and manage them
tokens.go         API tokens: storage, handlers, command line
mcp.go            The MCP server for AI agents (a client of the REST API)
mcphttp.go        The same MCP tools over HTTP, at /mcp
ws.go             WebSocket hub: per-board and per-user broadcasts
static/           HTML / CSS / JS (no build step)
deploy/           systemd unit, Caddy snippet, install.sh, README
deploy.sh         Build + scp the install bundle
DEPLOY.md         Production deployment guide
```

## Tech

- **Backend**: Go 1.22+ standard library router, `gorilla/websocket`,
  `modernc.org/sqlite` (CGO-free, statically linkable)
- **Frontend**: plain JavaScript (no build step), native CSS, native
  `<dialog>` modals
- **Database**: SQLite — single file, no external DB needed

## License

MIT — see [LICENSE](LICENSE).
