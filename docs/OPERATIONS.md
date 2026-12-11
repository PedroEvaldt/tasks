# Operations

How to run `trilhas` on Proxmox in an LXC container with Docker Compose,
and connect claude.ai to it through Tailscale Funnel.

```text
claude.ai ── https://trilhas.<tailnet>.ts.net/mcp ──▶ Funnel ──▶ [tailscale sidecar] ──▶ app :8081
you (tailnet) ── https://trilhas.<tailnet>.ts.net:8443 ─────────▶ [tailscale sidecar] ──▶ app :8080
```

The sidecar (`tailscale` in `compose.yaml`) joins your tailnet as the
machine `trilhas` and proxies to the app over the compose network
(`deploy/tailscale/serve.json`). Only `/mcp` (behind the Bearer token) is public; the UI is
reachable only from devices on your tailnet. No router port is opened.

## 1. LXC container

- Debian 12, 1 vCPU, 1 GB RAM, 8 GB disk.
- Features: `nesting=1` (Docker needs it). For an unprivileged container,
  also `keyctl=1`.
- Network: any VLAN **with outbound internet access** (Docker Hub, Tailscale,
  YouTube oEmbed, Discord). No inbound rule is needed.
- `/dev/net/tun` is **not** needed: the sidecar uses userspace networking.

Inside the container:

```sh
apt update && apt install -y ca-certificates curl git
curl -fsSL https://get.docker.com | sh
curl -sI https://controlplane.tailscale.com | head -1   # expect an HTTP status line
```

## 2. Tailscale admin console (once)

1. **DNS** page: enable **MagicDNS** and **HTTPS Certificates**. Note your
   tailnet name (`<something>.ts.net`).
2. **Access controls** (policy file): own a tag for the server and allow it
   to use Funnel:

   ```json
   "tagOwners": {
     "tag:trilhas": ["autogroup:admin"]
   },
   "nodeAttrs": [
     { "target": ["tag:trilhas"], "attr": ["funnel"] }
   ]
   ```

3. **Settings → Keys**: generate an auth key with **Reusable off**,
   **Ephemeral off**, **Tags: tag:trilhas**. Tagged nodes have key expiry
   disabled, so the server does not drop off after 180 days.

## 3. Configure and start

```sh
git clone <repo> /opt/tasks && cd /opt/tasks
cp .env.example .env
```

Fill in `.env` (generate each secret with `openssl rand -hex 32`):

| Variable | Value |
|---|---|
| `POSTGRES_PASSWORD`, `UI_PASSWORD`, `SESSION_SECRET`, `MCP_TOKEN`, `API_TOKEN` | random secrets (the five must differ) |
| `TS_AUTHKEY` | the key from step 2 |
| `PUBLIC_UI_URL` | `https://trilhas.<tailnet>.ts.net:8443` |
| `UI_BIND` | `127.0.0.1` (tailnet only) or the container's LAN IP for plain-HTTP LAN access |
| `UI_PORT` | host port for that access, if 8080 is taken (default 8080) |
| `DISCORD_WEBHOOK_URL` | optional, see step 6 |

```sh
docker compose up -d --build
docker compose logs -f tailscale app
```

The sidecar logs in once with the key and keeps its identity in the
`tsstate` volume; after that the key is no longer used.

## 4. Check

```sh
docker compose ps                                   # db, tailscale, app up; app healthy
docker compose exec tailscale tailscale status      # trilhas online
docker compose exec tailscale tailscale serve status
curl -s -o /dev/null -w "%{http_code}\n" -X POST https://trilhas.<tailnet>.ts.net/mcp   # 401 (no token)
```

Then, from a device on the tailnet, open `https://trilhas.<tailnet>.ts.net:8443`
and log in with `UI_PASSWORD`.

`tailscale netcheck` inside the sidecar shows whether traffic goes direct
or through Tailscale's relays (a VLAN that blocks outbound UDP only makes it
use the relays).

If the tailnet-only port 8443 does not come up, the UI is still reachable
over HTTP at the container's LAN IP when `UI_BIND` is set to it (through a
subnet router, also from the tailnet).

## 5. Connect Claude

**claude.ai (web, desktop and mobile apps):** Settings → Connectors → add a
custom connector:

- URL: `https://trilhas.<tailnet>.ts.net/mcp`
- Authentication: a custom header `Authorization` with the value
  `Bearer <MCP_TOKEN>` (static headers work on every plan; the free plan
  allows one custom connector).

Then ask, in a chat with the connector on: "onde eu parei nas minhas
trilhas?" or "monte uma trilha de redes de computadores com vídeos do
YouTube".

If the connector screen offers no header field, the fallback is OAuth on
the server (not implemented yet).

**Claude Code:**

```sh
claude mcp add --transport http trilhas https://trilhas.<tailnet>.ts.net/mcp \
  --header "Authorization: Bearer $MCP_TOKEN"
```

### Rotating the MCP token

Change `MCP_TOKEN` in `.env`, run `docker compose up -d`, then remove the
connector in claude.ai and add it again with the new header (connector
authentication cannot be edited after it is added).

## 6. Discord digest (optional)

In Discord: Server settings → Integrations → Webhooks → New webhook, copy
the URL into `DISCORD_WEBHOOK_URL`, then:

```sh
docker compose up -d
docker compose exec app trilhas digest         # preview
docker compose exec app trilhas digest --now   # send now
```

### Summaries and questions in the app (optional)

Create an API key in the Anthropic Console (or reuse one), put it in
`ANTHROPIC_API_KEY` in `.env` and pick the model in `AI_MODEL`, then run
`docker compose up -d`. The app container needs outbound HTTPS to
`api.anthropic.com`. The log line `Claude summaries and questions on` confirms
it at startup; the buttons show up on each step. Setting a spending limit on
the key's workspace in the Console caps what the buttons can cost.

### Udemy sync (optional)

Generate a token (`openssl rand -hex 32`, different from the others), put it
in `SYNC_TOKEN` in `.env` and run `docker compose up -d`. Then install the
extension as described in
[`extensions/udemy-sync/README.md`](../extensions/udemy-sync/README.md). To
rotate the token, change it in `.env`, restart, and paste the new one in the
extension's options.

## 7. Backups

Two things hold your data: the `pgdata` volume (tracks, progress, notes) and
the `files` volume (uploaded PDFs, Markdown, images). `deploy/backup.sh`
writes both to `/opt/tasks/backups/` and keeps the last 14 days, as a pair
named by the same timestamp:

- `trilhas-YYYY-MM-DD-HHMMSS.sql.gz`: database dump;
- `trilhas-files-YYYY-MM-DD-HHMMSS.tar.gz`: the uploaded files.

Both are written and checked before either gets its final name, so a
failed run exits with an error and leaves nothing that looks like a backup. Create the folder once (cron opens the log file before the
script runs), then run it daily from the container's crontab (`crontab -e`):

```sh
mkdir -p /opt/tasks/backups
```

```cron
0 3 * * * /opt/tasks/deploy/backup.sh >> /opt/tasks/backups/backup.log 2>&1
```

`BACKUP_DIR` and `BACKUP_KEEP_DAYS` change the folder and the retention.
Deleting a material removes it from the site at once; its file stays on
disk for a day before the app's sweep reclaims it, so a dump always finds
the files it references in the archive taken right after it.
Copy the backups off the container too (another disk or machine): a backup
on the same disk does not survive losing that disk.

Restore a pair (same timestamp) with the app stopped, into a recreated
empty database; the restore runs in one transaction and stops at the
first error:

```sh
cd /opt/tasks
B=backups/trilhas-2026-12-04-030000      # the pair to restore, without extension
docker compose stop app
docker compose exec -T db psql -U trilhas -d postgres -v ON_ERROR_STOP=1 \
  -c 'DROP DATABASE trilhas' -c 'CREATE DATABASE trilhas OWNER trilhas'
gunzip -c "$B.sql.gz" | docker compose exec -T db psql -U trilhas -d trilhas -v ON_ERROR_STOP=1 --single-transaction -q
gunzip -c "${B/trilhas-/trilhas-files-}.tar.gz" | \
  docker compose run --rm --no-deps -T --entrypoint tar app -C /data/files -xf -
docker compose up -d
```

The app runs its migrations on startup; on a restored database they are
already applied, so nothing changes.

## 8. Updating

```sh
git pull && docker compose up -d --build
```

Migrations run on startup; the app refuses to start if one fails. The app
and the sidecar have separate networks, so either can be restarted or
recreated on its own.

No port of the database or of the MCP listener is published on the host.
The only host port is the optional UI port (`UI_BIND`:`UI_PORT`); if 8080 is
taken on the host, set `UI_PORT` to a free one.
