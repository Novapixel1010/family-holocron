# Family Holocron

A self-hosted, modular family tree for your family's history. It ships as a single Go binary with an embedded React UI and a SQLite database, and `docker compose up -d` starts it.

- **Interactive tree.** Ancestor and descendant views with pan and zoom, expand and collapse, click-to-inspect, and refocusing on any person.
- **Timeline.** Births, deaths, marriages, residences, custom life events, family milestones and historical events in order. Filter by person, type, text and year range.
- **Person profiles.** Structured vital facts plus a Markdown **About** biography. There are also notes, media, family links and a per-person change history.
- **Attribution everywhere.** Every person, relationship, event, note and media item records who created it and who last changed it. Each change also writes an audit-log entry with a field-by-field diff, and the UI shows both.
- **Backup and restore.** One archive holds the database, media and a portable JSON export. Restore needs explicit confirmation. The archive is checked against checksums, an integrity check and the schema version, and a safety snapshot of the current data is taken before anything changes.
- **No lock-in.** GEDCOM 5.5.1 import and export, plus a full JSON export.
- **Research tasks.** A shared research to-do list (built-in plugin): Markdown descriptions, status and priority, tags, links to people and source media, and claiming so relatives don't duplicate work.
- **WHCC print albums.** An optional plugin (off by default) for designing family albums in WHCC sizes (10x10, 11x14 H/V, 12x12, 9x12 H/V) with a cover `.psd` template, laying them out in WHCC's Album Editor, and staging orders on the family's own WHCC account. There is no checkout or payment step. Admins can stop individual people from placing orders while they keep view and edit access to albums. It only talks to WHCC's test host.
- **Plugins.** Each optional feature lives in `plugins/<name>/` and is compiled in. Plugins can add their own tables, API routes, nav pages and profile tabs without touching core tables, and admins turn them on or off in **Settings → Plugins**. The planned `family-holocron-dna` plugin is meant to use this.

## Quick start (Docker Compose)

```bash
cp .env.example .env    # optional
docker compose up -d
```

Open <http://localhost:8080>. On the first visit you create the administrator account. After that you can invite relatives from **Settings → Users** as viewers, editors or admins.

Data lives in two named volumes:

| Volume | Mount | Contents |
|---|---|---|
| `holocron-data` | `/var/opt/holocron/data` | `holocron.db` (SQLite, WAL) and `backups/` |
| `holocron-media` | `/var/opt/holocron/media` | uploaded photos and documents |

The container runs as an unprivileged user (uid 10001) and has a built-in healthcheck (`holocron healthcheck`). If you put it behind HTTPS, set `HOLOCRON_SECURE_COOKIES=true`.

## Configuration

| Env var | Flag | Default |
|---|---|---|
| `HOLOCRON_PORT` / `HOLOCRON_ADDR` | `--port` / `--addr` | `8080` |
| `HOLOCRON_DATA_DIR` | `--data` | `./data` |
| `HOLOCRON_MEDIA_DIR` | `--media` | `<data>/media` |
| `HOLOCRON_BACKUP_DIR` | `--backups` | `<data>/backups` |
| `HOLOCRON_MAX_UPLOAD_MB` | `--max-upload-mb` | `64` |
| `HOLOCRON_SESSION_TTL_HOURS` | `--session-ttl-hours` | `720` |
| `HOLOCRON_SECURE_COOKIES` | `--secure-cookies` | `false` |
| `HOLOCRON_DISABLED_PLUGINS` | | (none) |
| `HOLOCRON_DEV` | `--dev` | `false` |

The WHCC Albums plugin keeps its secrets in the environment (or a gitignored `.env`), so they stay out of the database and its backups; their values are never shown in the UI or written to logs. Its public address is an admin setting in **Settings → WHCC printing** instead, unless `WHCC_PUBLIC_BASE_URL` sets it.

| Env var | Purpose |
|---|---|
| `WHCC_SANDBOX_API_KEY` | WHCC API key, sent only in the `Authorization` header to the test host `https://apis-stage.whcc.com`. If it is missing, or WHCC answers 401/403, the plugin stops calling WHCC and says so. |
| `WHCC_WEBHOOK_SIGNING_SECRET` | A secret you make up (32–255 characters, no spaces, e.g. `openssl rand -base64 48`). **Set up subscription** in Settings registers it with WHCC, and WHCC signs order events with it. Comma-separate two during rotation. Order events are refused without it. |
| `WHCC_PUBLIC_BASE_URL` | Optional. This server's public `https://` address; when set, it overrides and locks the Settings value. |
| `WHCC_NOTES_FILE` | API call notes: one line per call (method, path, status, IDs). Default `<data>/whcc-api-notes.log`. |

`go run ./bin/whcc-quickstart` walks WHCC's Quick Start against the test host one step per function (list products, product detail, choose options, build, calculate); it only submits with `-submit`. `go run ./bin/whcc-tunnel -public-url https://…` serves a local signed-event handler behind a tunnel you start, reuses or creates the account's event subscription, and on Ctrl-C deletes only a subscription it created.

## Development

Requirements: Go 1.26+ and Node 22+.

```bash
cd web && npm install && npm run build && cd ..   # builds into server/frontend/dist
go run ./bin/holocron --data ./data                # http://localhost:8080
```

Or use `make build` (OpenAPI docs + web UI + binary) and `make test`.

### API docs (OpenAPI / Swagger)

Every running instance serves interactive API docs at **`/api/docs/`** (Swagger UI) and the spec at **`/api/openapi.json`** (also `/api/docs/doc.json`). Authorize with a personal access token from Settings → Your account → Access Tokens by entering `Bearer fh_pat_…`; in a signed-in browser, Try it out also works with your session.

The spec is generated by [swag](https://github.com/swaggo/swag) from the `// @Summary`, `// @Param`, `// @Router` … comments above each handler, into `server/apidocs`. After adding or changing a route, update its comments and run:

```bash
make docs            # same as: go generate ./server
```

`go test ./server` fails if a registered route has no documented operation (or the spec lists a route that no longer exists), and the Docker build regenerates the spec before compiling.

For frontend hot reload, run the Go server and then start Vite with `cd web && npm run dev` (port 5173). Vite proxies `/api` to the Go server.

Tests:

```bash
go test -race ./...
```

```bash
cd web && npm run typecheck && npm test
```

The Go tests cover the SQLite driver (WAL and foreign keys, persistence across reopen, attribution and audit for every entity, cycle prevention, concurrent writes, snapshot and restore), the full HTTP API (setup, roles, attribution, tree, timeline, media, backup, tampered archives, restore, rollback to the safety snapshot, GEDCOM round trip, plugin gating), archive path-traversal guards, GEDCOM and date parsing, and the Research Tasks plugin (claim rules, concurrent claims, the On/Off switch surviving restarts, and backup/restore of tasks and their media).

## Architecture

The repository layout, SQLite schema, API routes, UI slots and plugin interface are described in [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md).

## License

Apache 2.0. See [LICENSE](LICENSE).
