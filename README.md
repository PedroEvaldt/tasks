# trilhas

> Self-hosted tracker for learning tracks: see where you stopped in each one,
> resume YouTube videos at the exact second, and get reminded of the tracks you
> forgot.

Learning tracks planned with Claude end up scattered across conversations.
`trilhas` keeps them in one place. Claude can create and update tracks through
an MCP endpoint, tracks can be imported from YAML, and they can be edited by
hand in a small htmx web UI.

## Status

Built in phases; each one ends with tests, lint and a Codex review.

| Phase | Scope | State |
|---|---|---|
| 0 | Skeleton: config, migrations, Docker, Makefile | done |
| 1 | Domain and database: `internal/track`, `internal/youtube`, sqlc queries | done |
| 2 | Web UI (htmx): dashboard, roadmap, YouTube player with resume | done |
| 3 | YAML import (UI and CLI) | done |
| 4 | MCP endpoint for claude.ai | done |
| 5 | Discord digest of stale tracks | done |
| 6 | Notebook (notes, drafts, summaries), summaries and practice questions with Claude | done |
| 7 | Udemy sync: a Chrome extension marks steps as lectures are completed | done |

Next: Kubernetes manifests and a Woodpecker pipeline, as in `recall`.

## Architecture

```text
claude.ai ──HTTPS──▶ Funnel ──▶ tailscale sidecar ──compose net──▶ :8081  /mcp only (Bearer token)
browser (tailnet) ──HTTPS :8443──▶ tailscale sidecar ──────────▶ :8080  web UI + /api/import, /api/udemy (password login, tokens)
                                                                   │
                                          internal/track (rules) ──▶ PostgreSQL 16
                                                                   │
                                          internal/notify ──▶ Discord webhook
```

- Two listeners in one binary: only the MCP port is ever published to the
  internet; the UI stays on the tailnet (and optionally the LAN).
- A Tailscale sidecar in `compose.yaml` joins the tailnet as `trilhas` and
  proxies to the app over the compose network
  ([`deploy/tailscale/serve.json`](deploy/tailscale/serve.json)). It runs in
  userspace mode: no `/dev/net/tun` needed.
- `internal/track` is the only place with business rules. The UI, the import
  and the MCP tools are thin adapters over it.
- YouTube links are checked through the public oEmbed endpoint, which catches
  videos that do not exist. The server never fetches user-supplied URLs.

### Rules

- **Current step**: the first step in progress, otherwise the first one not
  started, in module and step order.
- **Progress**: (done + skipped) / total steps.
- **Stale**: an active track with no activity for `STALE_DAYS`. Pausing a
  track takes it off the stale list.
- Materials are links (YouTube videos, courses, articles) or files: PDFs,
  Markdown, text and images open in the page; Word, PowerPoint, sheets,
  EPUB and ZIP download. Claude can add Markdown materials through MCP.
  Files live in the `files` volume (checked by content, at most
  `MAX_UPLOAD_MB` each) and are backed up with the database.
- **Notebook** (`/anotacoes`, and the *Anotações* tab of each track): notes,
  drafts and summaries, general or tied to a track or a step, with search,
  pins and autosave. A step's own notes field stays where it was.
- **Practice questions** (`/questoes/{id}`): multiple choice is corrected by
  the app; open questions show the expected answer and you mark whether you
  got it right. A set can be restarted; the attempt counts stay.
- A video counts as watched at 90%. Playing a video or noting course progress
  starts its step; starting a step of a paused track reactivates it; finishing
  every step finishes the track.

## Claude (MCP)

The MCP listener (`MCP_ADDR`, port 8081) serves only `/mcp` and requires
`Authorization: Bearer <MCP_TOKEN>`. Tools:

| Tool | What it does |
|---|---|
| `list_tracks` | Progress, current step, next resource and stale flag of every track ("onde parei?") |
| `get_track` | One track with every module, step and resource, with ids |
| `create_track` | Creates a whole track; returns its URL and warnings about broken YouTube links |
| `add_steps` | Appends steps to a module (created when missing) |
| `add_resource` | Attaches a link to a step (e.g. to replace a broken video), or a Markdown document Claude writes |
| `add_file` | Attaches a file: downloaded from a public URL, or sent as base64 (up to 5 MB) |
| `update_step` | Changes a step's status, description, and adds Claude's notes |
| `update_track` | Pauses, finishes, archives or renames a track |
| `delete_note` | Deletes one of Claude's notes |
| `list_notebook` | Lists notebook notes, drafts and summaries (by track, step, kind or words) |
| `get_notebook_note` | Reads one notebook note in full |
| `add_notebook_note` | Saves a summary (or note, draft) written by Claude, on a step, a track or general |
| `get_study_material` | A step's description, notes, notebook notes and the text of its Markdown/text materials |
| `save_quiz` | Saves practice questions about a step |

`add_file` only downloads from public internet addresses: the check runs on
every connection, after DNS and on each redirect, so the server cannot be
pointed at the home network, the tailnet or other containers. The only thing
that can be deleted through MCP is Claude's own notes. Setting it up for claude.ai (Tailscale
Funnel, connector header) is in [docs/OPERATIONS.md](docs/OPERATIONS.md).

## Summaries and questions in the app

With `ANTHROPIC_API_KEY` set, each step gets two buttons: **Gerar resumo** and
**Gerar questões**. They send the step's description, your notes, its notebook
notes, its Markdown and text materials and its PDFs (up to 20 MB in all) to the
Claude API, and save the answer as a summary in the notebook or as a set of
questions. Videos and links are only named, by title. `AI_MODEL` picks the
model (default `claude-opus-5-5`; `claude-haiku-5-5` is much cheaper). With
the Opus, Sonnet and Fable models, a request the model declines for a safety
reason is answered by a fallback model in the same call
(`server-side-fallback-2026-07-01`). Each call is billed to the key's
Anthropic account; without a key the buttons are hidden and the same work can
be asked of Claude through MCP.

## Udemy sync

The Chrome extension in [`extensions/udemy-sync`](extensions/udemy-sync)
runs on the Udemy course player. It reads the course curriculum and your
completed lectures from the API the player itself uses (signed in as you; your
Udemy session never leaves Udemy) and posts only lecture ids, titles and
done/not done to `POST /api/udemy/sync` with the `SYNC_TOKEN` Bearer token.

- The track is the one with a resource linking to the course page
  (`https://www.udemy.com/course/<slug>/`). Later syncs find it by course id.
- The first time, each lecture is linked to the step that lists its title
  under **Aulas na Udemy** in the description (or whose title is the lecture
  title), in the module named after the Udemy section. Titles are compared
  without "(optional)", "(2025 Updates)", punctuation or case, and small
  changes still match. From then on the link is by lecture id, so a renamed
  lecture keeps its step.
- A lecture no step lists becomes a new step in its section's module, so
  lectures Udemy adds later show up. If most lectures match nothing, the sync
  refuses, because it is probably the wrong track.
- A step is done when all its lectures are complete (lab solutions marked
  "(optional)" are not required), and doing when some are. A sync never
  reopens a step, and a step you delete stays deleted.
- Optionally the other way: steps you finish in Trilhas send their open
  lectures back, and the extension marks them complete on Udemy (off by
  default, in the extension's options).

## Discord digest

With `DISCORD_WEBHOOK_URL` set, the server posts once a day, from
`DIGEST_HOUR` (in `TIMEZONE`), the list of stale tracks with their next step
and link. Nothing is sent on days with no stale track; a failed post is
retried 15 minutes later. Mentions are disabled, so a title cannot ping
anyone.

```sh
docker compose exec app trilhas digest        # print what would be sent
docker compose exec app trilhas digest --now  # send it now
```

## Importing a track

Ask Claude for a track in the format shown on the `/import` page (the page
has a ready prompt), then paste the whole answer there, or send a file:

```sh
export TRILHAS_URL=http://proxmox:8080 TRILHAS_API_TOKEN=...   # the server's API_TOKEN
trilhas import docs/example-track.yaml
pbpaste | trilhas import -                                     # from the clipboard
```

The format is the same as the MCP `create_track` input; see
[`docs/example-track.yaml`](docs/example-track.yaml). Unknown keys are
rejected, so typos do not vanish silently.

## Development

Requirements: Go 1.26 (see `mise.toml`), Docker (integration tests use
testcontainers), `sqlc` and `golangci-lint`.

```sh
cp .env.example .env   # fill in the secrets
make up                # PostgreSQL + app in Docker
make test              # unit + integration tests
make lint
make sqlc              # after changing internal/db/queries or migrations
```

## Known limitations

- Autosaved fields (video position, notes, course progress) are ordered per
  page: a late request cannot overwrite a newer value from the same page.
  Across two devices editing at the same time, the last save to arrive wins.
- Summaries and questions read text and PDF materials only: videos are not
  transcribed, and images, Word and PowerPoint files are not read.

## License

MIT
