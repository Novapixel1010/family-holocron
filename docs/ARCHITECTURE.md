# Family Holocron — Architecture

Family Holocron is a self-hosted family tree application shipped as a **single Go
binary** with an embedded React SPA and an embedded SQLite database. The layout
follows the structure popularised by `usememos/memos` (separate `server/`,
`store/` and `web/` trees, pure-Go SQLite, embedded Vite build, multi-stage
Docker image) but is scoped strictly to genealogy and to a plugin model that
lets specialised features (e.g. `family-holocron-dna`) live outside the core.

---

## 1. Repository layout

```
family-holocron/
├── bin/holocron/            # main(): `serve` (default), `healthcheck`, `version`
├── internal/
│   ├── profile/             # runtime configuration (flags + HOLOCRON_* env)
│   ├── version/             # build version, schema compatibility
│   ├── gendate/             # genealogical date parsing ("ABT 1850", "1850-03-12", …)
│   └── gedcom/              # GEDCOM 5.5.1 reader/writer (pure, no store deps)
├── store/                   # domain models + Driver interface (no SQL here)
│   ├── store.go             # Store = Driver + change dispatch to plugins
│   ├── *.go                 # User, Session, Person, Relationship, Event, Note, Media, Audit…
│   └── db/sqlite/           # the SQLite Driver (modernc.org/sqlite, WAL, FKs)
│       └── migration/       # embedded, versioned *.sql migrations
├── server/
│   ├── server.go            # wiring: modules, plugins, frontend, middleware
│   ├── apidoc.go            # OpenAPI general info, //go:generate swag, /api/docs mount
│   ├── apidocs/             # generated spec (make docs) — do not edit by hand
│   ├── apiutil/             # router w/ access levels, JSON + error helpers, auth ctx
│   ├── frontend/            # go:embed of web build output + SPA fallback
│   └── module/              # one package per domain
│       ├── auth/            # setup, login/logout, sessions, users, roles
│       ├── person/          # people, relationships, notes
│       ├── tree/            # ancestor/descendant tree assembly
│       ├── timeline/        # events CRUD + chronological timeline
│       ├── media/           # uploads, files, person links
│       ├── backup/          # archive create / validate / restore
│       ├── exchange/        # GEDCOM import + export
│       ├── audit/           # change log queries
│       └── system/          # health, status, settings, plugin manifests
├── plugin/                  # core plugin API (interfaces + registry); no plugins live here
│   ├── plugin.go            # Plugin interfaces (manifest, routes, migrations, hooks)
│   ├── registry.go          # registry, enable/disable, route gating
├── plugins/                 # compile-time plugin registry: one folder per plugin
│   ├── plugins.go           # All(): the Go list of compiled-in plugins
│   ├── web.ts               # the matching list of plugin web UIs
│   ├── stats/               # Family statistics (Go + web/)
│   ├── task/                # Research Tasks: Go, migrations/, web/
│   └── whcc/                # WHCC print albums: Go, whccapi/ client, migrations/, web/
├── web/                     # React + TS + Vite + Tailwind SPA
│   └── src/
│       ├── app/             # router, layout, providers
│       ├── api/             # typed API client + types
│       ├── components/ui/   # Button, Modal, Loading/Empty/Error states, …
│       ├── features/        # auth, people, person, tree, timeline, media, settings, home
│       └── plugins/         # web slot registry + core profile tabs (plugin UIs live in /plugins)
├── Dockerfile               # node → go (CGO_ENABLED=0) → alpine runtime
├── compose.yaml             # docker compose up -d
└── .env.example
```

Dependency direction: `bin → server → module/* → store ← store/db/sqlite`.
Modules never import each other's internals; they share only `store` and
`apiutil`. Plugins see the `plugin.Host` (store, logger, change bus) only.

---

## 2. SQLite schema (migration `0001_init.sql`)

Conventions: `INTEGER PRIMARY KEY` ids, unix-second timestamps, every
user-editable genealogical record carries the **attribution quartet**
`created_by_user_id`, `updated_by_user_id`, `created_at`, `updated_at`
(user FKs are `ON DELETE SET NULL`, so history survives user removal).
Every mutation writes an `audit_log` row **in the same transaction**.

| Table | Purpose / key columns |
|---|---|
| `user` | `username` (unique, nocase), `display_name`, `email`, `password_hash` (bcrypt; empty = no local password, reserved for identity-provider accounts), `must_change_password` (temporary password; a CHECK allows it only with a local password), `role` (`admin`/`editor`/`viewer`), `status` |
| `session` | `token_hash` (sha256 of cookie token), `user_id`, `expires_at`, `last_seen_at` |
| `tree_layout_settings` | the family tree layout template, one row (`id = 1`, migration `0008`): `node_spacing` (20–300), `rank_spacing` (60–400, generation gap), `edge_style` (`step`/`smoothstep`/`straight`), `partner_line_style` (`solid`/`dashed`/`dotted`), `stroke_width` (1–6), and per kind of line a `#rrggbb` colour + pattern (migration `0009`): `partner_color`/`partner_line_style`, `biological_color`/`biological_line_style`, `step_color`/`step_line_style`; `updated_by_user_id`, `updated_at`. CHECK constraints mirror the API's validation; a missing row reads as the defaults (80 / 120 / smoothstep / 2 px; partner #f43f5e solid, biological #a8a29e solid, step #d97706 dashed) |
| `user_access_tokens` | personal access tokens: `user_id` (cascade), `description`, `token_hash` (unique sha256 hex; the plaintext is never stored), `expires_at` (NULL = never), `last_used_at`, `created_at` (migration `0004`) |
| `person` | `uid` (stable external id — see *Unique IDs* below), `given_name`, `middle_name` (optional, migration `0006`; shown in full on profiles and as initials on tree cards), `surname`, `nickname`, `sex` (`M`/`F`/`U` only — the API answers anything else with `400 invalid_sex`; migration `0005` turned the former `X` into `U`), `birth_date`/`birth_sort`/`birth_place`, `death_date`/`death_sort`/`death_place`, `deceased` (the form's Living/Deceased **Status**: Living saves `deceased=false` with no death date or place; Deceased keeps the death date optional), **`about`** (Markdown biography), `portrait_media_id`, attribution |
| `relationship` | `type` (`parent`/`spouse`), `person1_id`, `person2_id` (parent→child; spouses normalised low→high), `subtype` (biological/adopted/step/foster · married/partner/divorced/separated), `start_date`, `end_date`, `notes`, attribution; unique `(type, person1_id, person2_id)` |
| `event` | `type` (marriage, residence, baptism, …, `custom`, `family`, `historical`), `title`, `date`/`sort_date`, `place`, `description` (Markdown), `relationship_id`, attribution |
| `event_participant` | `(event_id, person_id, role)` — many people per event |
| `note` | `person_id`, `title`, `body` (Markdown), attribution |
| `media` | `uid`, `storage_path`, `original_name`, `mime_type`, `size_bytes`, `sha256`, `title`, `description`, `taken_date`, attribution |
| `media_person` | `(media_id, person_id)` tags |
| `audit_log` | `user_id`, `username` snapshot, `action` (create/update/delete/import/restore/backup…), `entity_type`, `entity_id`, `entity_label`, `person_id` (for per-person history), `changes` (JSON field diff) |
| `bio_templates` | admin-managed Markdown templates for the About section: `name` (unique, nocase), `description`, `content_md`, `sort_order`, attribution. A starter "Standard Biography" is seeded once per database (marker `bio_templates.seeded`), so deleting every template sticks across restarts |
| `system_setting` | key/value instance settings (e.g. `plugin.<id>.enabled`) |
| `plugin_kv` | `(plugin_id, key) → value` scratch storage for plugins |
| `plugin_migration` | per-plugin applied migration versions (plugins own their tables, prefixed `plg_<id>_`) |
| `schema_migration` | core migration versions |

Birth and death live on `person` (they are 1:1 vital facts and drive the tree
display); the timeline merges them in as synthetic `birth`/`death` items, so
the user sees a single chronological stream.

**Date standard.** Every date a person enters — birth and death, event dates and
relationship start/end dates — is ISO `YYYY-MM-DD`, or `YYYY-MM` / `YYYY` when the day
or month is unknown, and every date is displayed that way (profile, tree, timeline,
family cards). The API (`POST`/`PUT /persons`, `/events`, `/relationships`) normalizes
padding (`1890-3-5` → `1890-03-05`) and rejects anything else, impossible calendar
dates, and future dates (except family milestones, which may be upcoming); a death
before the birth or a relationship ending before it starts is rejected, compared at
the precision both share (`1890-06` vs `1890` is fine). Values that predate the
standard (e.g. `ABT 1850` from a GEDCOM import) stay accepted while left unchanged, so
such records remain editable; the UI shows them gracefully (`c. 1850`, `before 1880`,
`12 MAR 1850` → `1850-03-12`) and offers to replace them. Forms use `DateField`:
typeable, clearable, with a calendar popover (portaled above modals, flips/clamps to
stay on screen, keyboard operable). GEDCOM import still accepts any GEDCOM date.
Media "date taken" keeps the flexible format.

---

## 3. HTTP API (`/api/v1`, JSON, camelCase)

Access levels: **public**, **viewer** (any signed-in user), **editor**, **admin**.

| Method & path | Access | Notes |
|---|---|---|
| `GET /healthz` | public | liveness + DB ping (used by Docker healthcheck) |
| `GET /api/docs/` · `GET /api/openapi.json` (= `/api/docs/doc.json`) | public | Swagger UI and the generated OpenAPI 2.0 spec (base path `/api`); see "API documentation" below |
| `GET /api/v1/status` | public | version, `setupRequired` |
| `POST /api/v1/auth/setup` | public | creates the first admin; 409 once any user exists |
| `POST /api/v1/auth/signin` · `POST /auth/signout` · `GET /auth/me` | public/viewer | cookie session (HttpOnly, SameSite=Lax); sign in with username or email; responses include `mustChangePassword` |
| `POST /api/v1/auth/change-password` | viewer | checks the current password, length rules and that the new one differs; clears `mustChangePassword`; signs out other devices |
| `PATCH /api/v1/auth/me` | viewer | own display name / email |
| `GET /api/v1/identity-providers` · `GET /auth/oauth/callback` | public | **reserved** for OIDC/OAuth2: an empty list and `501` until identity providers exist, so adding SSO changes no existing URL |
| `GET/POST /api/v1/user/access-tokens` · `DELETE /user/access-tokens/{id}` | viewer | the caller's own personal access tokens; `POST {description, expiresInDays}` (`null` = never) returns the plaintext `token` once; creating needs a browser session (a token can't mint tokens) |
| `GET/POST /api/v1/users` · `PATCH /users/{id}` | admin | user management |
| `GET/POST /api/v1/persons` · `GET/PUT/DELETE /persons/{id}` | viewer/editor | `?q=&uid=&limit=&offset=&sort=` |
| `PUT /api/v1/persons/{id}/portrait` | editor | `{mediaId}` sets the profile photo (an image; links it), `null` removes it |
| `GET /api/v1/persons/{id}/family` | viewer | parents, spouses, children, siblings |
| `GET/POST /api/v1/relationships` · `PUT/DELETE /relationships/{id}` | viewer/editor | cycle prevention for parent links |
| `GET/POST /api/v1/persons/{id}/notes` · `PUT/DELETE /notes/{id}` | viewer/editor | |
| `GET/POST /api/v1/events` · `GET/PUT/DELETE /events/{id}` | viewer/editor | participants inline |
| `GET /api/v1/timeline` | viewer | `?personId=&types=&q=&from=&to=` |
| `GET /api/v1/tree-layout` · `PUT /api/v1/admin/tree-layout` | viewer / admin | the shared tree layout template (+ `defaults`), including per-relationship line colours and patterns; PUT changes only the fields sent; edited in Settings → Tree layout with a live preview and key; audited |
| `GET /api/v1/tree/{id}` | viewer | `?generations=1..12&direction=ancestors\|descendants`; returns a de-duplicated `people` + `links` graph (incl. couples, co-parents and partners) and a nested `root` |
| `GET/POST /api/v1/media` · `GET/PUT/DELETE /media/{id}` · `GET /media/{id}/file` | viewer/editor | multipart upload |
| `GET /api/v1/audit` | viewer | `?entityType=&entityId=&personId=&userId=&before=&limit=` |
| `GET /api/v1/bio-templates` · `POST /bio-templates` · `PUT/DELETE /bio-templates/{id}` | viewer / admin | biography templates (ordered by `sort_order`, `name`); the About editor's "Insert template" menu appends or replaces only on the user's explicit choice |
| `GET /api/v1/stats` | viewer | dashboard counts |
| `GET /api/v1/backups` · `POST /backups` · `GET /backups/download` | admin | list stored / create stored / stream a fresh archive |
| `GET /backups/{name}/download` · `DELETE /backups/{name}` | admin | |
| `POST /api/v1/backups/upload` | admin | validates + stages an uploaded archive, returns its manifest |
| `POST /api/v1/backups/{name}/restore` | admin | body `{"confirm":"RESTORE"}`; takes a pre-restore safety snapshot first |
| `POST /api/v1/gedcom/import` · `GET /gedcom/export` | editor/viewer | GEDCOM 5.5.1 |
| `GET /api/v1/plugins` · `PUT /plugins/{id}` | viewer/admin | manifests + UI slots; enable/disable |
| `* /api/v1/plugins/{id}/…` | per route | plugin-owned routes, 404 when disabled |

Errors: `{"error":{"code":"not_found","message":"…","fields":{…}}}`.

**Temporary passwords.** Admins can create users or reset passwords with
`mustChangePassword: true`. Until that user calls `POST /auth/change-password`, the
shared router refuses every non-public route except `GET /auth/me`,
`POST /auth/change-password` and `POST /auth/signout` with
`403 {"error":{"code":"password_change_required"}}`, and the SPA shows only the
Change Temporary Password screen.

**Unique IDs.** Every person and media item has an integer `id` (used by all foreign
keys, `ON DELETE CASCADE` for links such as `media_person`, relationships, notes,
event participants and the Research Tasks join tables; `ON DELETE SET NULL` for
`person.portrait_media_id`) and a globally unique `uid`: 24 random hex digits
(96 bits) generated server-side, `NOT NULL UNIQUE`, returned in every response and
searchable with `?uid=` on `GET /persons` and `GET /media`. Migration `0007` adds
triggers so a uid can never be empty or change; a client-supplied person uid must
match `[A-Za-z0-9._:-]{1,64}`, and GEDCOM imports always get fresh ones. Backups copy
the rows as they are, so ids, uids, links and profile photos survive a restore.

**Profile photos.** `PUT /persons/{id}/portrait {mediaId|null}` sets or removes a
person's photo: the media must be an image, and picking it also links the person to
it. Deleting a media item first clears it as anyone's photo, with a "Profile photo
removed (the file was deleted)" audit entry per person. Media responses include the
linked people (`people: [{id, uid, name}]`), shown as "Linked to …" under each title.

**API documentation.** Handlers carry [swag](https://github.com/swaggo/swag)
annotations (`@Summary`, `@Param`, `@Success`, `@Failure`, `@Security BearerAuth`,
`@Router`); the general info lives in `server/apidoc.go`. `make docs` (=
`go generate ./server`, which runs the `swag` tool pinned in `go.mod`) writes the
spec to `server/apidocs`, which the binary embeds and serves with
`swaggo/http-swagger` (the router is the standard library `net/http` ServeMux, not
Echo). The Docker build regenerates it before compiling, and
`TestAPIDocsCoverEveryRoute` fails when a registered route (core or plugin) has no
documented operation or the spec lists a route that no longer exists. Swagger UI's
"Authorize" takes `Bearer fh_pat_…`; its page gets a CSP that allows its inline
boot script, while the app's own CSP is unchanged.

**Personal access tokens** (modeled on usememos/memos). Scripts and integrations send
`Authorization: Bearer fh_pat_<32 base62 chars>` (from `crypto/rand`). The auth
middleware hashes it with SHA-256, looks it up in `user_access_tokens` and loads the
owner into the request context exactly like a cookie session, so role checks, the
temporary-password lock and `created_by`/`updated_by`/audit attribution all apply
unchanged. A bearer header takes precedence over the cookie; an unknown, revoked or
malformed token is `401 invalid_token`, an expired one `401 token_expired`, and a
disabled owner's token `401 disabled`, on every route. `last_used_at` is written at
most once a minute per token. Creating and revoking tokens is audited against the
owner. Tokens are ordinary rows, so backups include them and a restore brings back
the backup's tokens.

### Backup archive format (`holocron-backup-YYYYMMDD-HHMMSS.tar.gz`)

```
manifest.json     # format=1, appVersion, schemaVersion, createdAt, createdBy, counts, sha256 of every file
holocron.db       # consistent snapshot via VACUUM INTO
export.json       # portable JSON of all genealogical records (no SQLite needed to read)
media/…           # every stored media file
```

Restore = validate (manifest, checksums, `PRAGMA integrity_check`, schema
version ≤ current, migrate a temporary copy) → write a **pre-restore safety
snapshot** to the backups directory → copy all tables from the attached copy in
one transaction (deferred FK checks + `foreign_key_check`) → swap media
directory contents → invalidate other sessions → audit `restore` entry.

---

## 4. Frontend routes & UI slots

| Route | Screen |
|---|---|
| `/setup`, `/auth` | first-admin setup, sign-in (old `/login` links redirect); `/auth/callback` is reserved for identity-provider redirects |
| `/` | dashboard: counts, recent activity, quick actions |
| `/people`, `/people/new`, `/people/:id`, `/people/:id/edit` | directory and profile |
| `/tree`, `/tree/:id` | interactive ancestor/descendant tree (pan/zoom, expand/collapse, focus), rendered with React Flow and laid out with Dagre — see below |
| `/timeline` | chronological timeline with person/type/text filters |
| `/media` | media library |
| `/settings/:section` | account, users, backup & restore, import/export, activity, plugins |
| `/x/:pluginId/*` | plugin-contributed pages |

Tree view pipeline (`web/src/features/tree/graph.ts`, unit-tested):

1. The API's flat graph is merged with any "load more" sub-graphs (by person id and
   relationship id, so nothing is duplicated or overwritten).
2. `visibleGraph` walks from the root, skipping collapsed people; a shared ancestor
   stays visible while any other path reaches it.
3. `familyUnits` turns parent sets and couples into small junction nodes
   (parents → junction → children). Dagre cannot pin partners to the same rank, so
   the shared junction is what keeps couples side by side. Children with mixed
   birth/adoptive parents get separate edges so each keeps its style.
4. Dagre lays out fixed-size cards (`rankdir` `BT` for ancestors, `TB` for
   descendants) using the shared **layout template** (below); centre-anchored
   positions are shifted to React Flow's top-left anchor. A generation spans two Dagre
   ranks (person → junction → person), so `ranksep = (rankSpacing − junction) / 2`, and
   single-parent links use `minlen: 2` so every generation lines up on one row.
   Lines use the custom `family` edge with routing from the template. Every line is
   classified — **partner** (partner → couple junction), **ended** (divorced/separated
   partners), **biological** (parent subtype biological or unknown) or **step**
   (step, adopted, foster, guardian) — and `lineAppearance(layout, category)` gives
   its stroke colour, dash pattern and opacity. The tree's **Key** (next to
   Generations; a toggle on narrower screens) is built from the same function via
   `legendItems`, so it always matches the lines. Half-siblings need no line type of
   their own: they hang from different parent junctions.
   `assignTracks` gives lines whose horizontal runs would overlap in the same band
   different heights, so two families' lines never share a run.
5. React Flow renders `PersonNode` / `UnionNode` (module-level `nodeTypes`) and fits
   the view whenever the root, direction or depth changes. The route is lazy-loaded,
   so React Flow and Dagre are only downloaded for the tree page.

Editors get a `+` button on each card (next to ⌖) with **Add Partner** / **Add Child**
(`QuickAddMenu.tsx`, portaled so neighbouring cards can't cover it; it stops event
propagation so the card isn't selected, and closes on outside click, `Escape` or when
the canvas moves). Both open the shared `AddRelativeModal` (also used by the profile's
Family tab) on "A new person"; Add Child offers the person's partners as the other
parent (preselected when there is exactly one). The tree then refetches; "load more"
merges and collapsed branches belong to the view (root, direction, depth), so they
survive the refetch and the viewport is not refitted. If the new relative falls
outside the current view (e.g. a child in the Ancestors view) a toast says so.

UI extension slots (`web/src/plugins/registry.ts`):

* `nav` — sidebar entries + routes under `/x/<plugin>`.
* `person.tab` — tabs on the person profile. The core About / Facts &
  Events / Family / Notes / Media / History tabs are themselves registered
  through this slot, so plugins are first-class peers.
* `settings.section` — extra settings sections.

A web plugin is shown only when the server reports the plugin as installed
and enabled (`GET /api/v1/plugins`).

## 5. Plugin hook interface (Go)

```go
type Plugin interface {
    Manifest() Manifest                     // id, name, version, UI slots
    Init(ctx context.Context, host Host) error
}
// Optional capabilities, discovered by type assertion:
type RouteProvider  interface { Routes() []Route }          // mounted under /api/v1/plugins/<id>/
type Migrator       interface { Migrations() []Migration }   // own tables: plg_<id>_*
type ChangeListener interface { OnChange(ctx context.Context, c store.Change) } // after commit
```

Plugins get SQL access to their own tables through `store.PluginDB`
(`Query`, `QueryRow`, and `WriteTx`, which writes audit-log entries in the same
transaction). They may read core tables but only write their own.

### Compile-time registry and the On/Off switch

Each plugin lives in `plugins/<name>/` with its Go code, `migrations/*.sql` and
`web/` UI. Adding one means listing it in `plugins/plugins.go` and
`plugins/web.ts`; Vite resolves `@plugins/*` to that folder and dedupes React etc.
so plugin UIs share the app's libraries. **Settings → Plugins** turns a plugin
on or off (admins only); the choice is stored in `system_setting`
(`plugin.<id>.enabled`) and survives restarts. While a plugin is off, its routes
return `404 plugin_disabled`, its nav items and profile tabs are hidden, and its
data is kept. `HOLOCRON_DISABLED_PLUGINS` forces plugins off at the server level.

Restore never replaces `schema_migration` / `plugin_migration`: they describe the
live database's schema, so restoring a backup taken before a plugin existed
can't make the plugin re-run its migrations on the next start.

### Research Tasks (`plugins/task`)

Tables `plg_task_task` (title, `description_md`, status
`open|in_progress|blocked|done`, priority, `claimed_by_user_id`/`claimed_at`, the
attribution quartet), `plg_task_tag`, `plg_task_person` and `plg_task_media` (links
cascade when a person or media item is deleted), and `plg_task_comments` (research
notes: `task_id` cascading, `user_id` set null if the account is removed, `body_md`,
`edited`, timestamps). Routes under `/api/v1/plugins/task/`:

| Route | Notes |
|---|---|
| `GET/POST /tasks`, `GET/PUT/DELETE /tasks/{id}` | list items carry `commentCount` |
| `POST /tasks/{id}/claim` | `{"takeOver": true}` to take over someone else's claim; an open task becomes `in_progress` |
| `POST /tasks/{id}/unclaim` | claimer or admin; `in_progress` returns to `open` |
| `PATCH /tasks/{id}/status` | quick switch between `in_progress`, `blocked`, `done`; `409 not_claimed` if the task is unclaimed |
| `GET/POST /tasks/{id}/comments` | chronological; author is the current user |
| `PATCH/DELETE /tasks/{id}/comments/{commentId}` | author or admin only |
| `GET /tags` | tags in use with counts |

Every change (including claims, quick status changes and notes) is audited and
appears in each linked person's History. UI: a "Research tasks" nav page whose
cards have an inline status menu once claimed and a 💬 note count, a task detail
view with a research-notes thread, and a "Tasks" tab on person profiles.

### WHCC Albums (`plugins/whcc`)

Off by default. `whccapi/` is the WHCC client: it is pinned to the test host
(`https://apis-stage.whcc.com/api`, `WHCC-API-Version: 2026-10`) and refuses any other
URL. It reads `WHCC_SANDBOX_API_KEY` from the environment or `.env` and stops for good
on a missing key or a 401/403. It follows action links as returned and writes one
notes line per call (method, path, status, IDs; never the key or a signing secret).
`steps.go` holds the Quick Start steps, one function each; `bin/whcc-quickstart` runs them.

Tables:

- `plg_whcc_album`: title, size (`10x10|11x14_h|11x14_v|12x12|9x12_h|9x12_v`), `cover_template` (`.psd`) and options (API only; the UI leaves these to WHCC's editor), photo media ids, the WHCC `configured_product_id` (created once, so the design survives; only an explicit start-over replaces it), `sent_photo_media_ids` (WHCC's API can't add photos to an existing album, so photos are fixed once it exists), `whcc_snapshot` (the choices, price and proof link from WHCC's create response, which its status read doesn't repeat), `editor_state` (`not_started|in_editor|finished`) with a hashed, single-use editor return token, and `archived_at`.
- `plg_whcc_order_prep` (WhccOrderPrep): `state` (`draft|prepared|submitted|failed`), quantity, recipient, shipping, catalog and pricing snapshots, validation, assets, the reserved `Idempotency-Key`, the submission id and status, orders, last event, error, and who prepared and submitted it.
- `plg_whcc_order_block`: one row per user restricted from placing orders.
- `plg_whcc_event`: received events, unique on (confirmation id, sequence, type).
- `plg_whcc_subscription`: the subscription this server created, with the secret's SHA-256 only.

Routes under `/api/v1/plugins/whcc/`:

| Route | Notes |
|---|---|
| `GET /status` | config presence (never values), sizes, the caller's order permission |
| `GET /catalog` | album sizes with Catalog Explorer prices and option fields (cached 15 min) |
| `GET/POST /albums`, `GET/PUT/DELETE /albums/{id}` | the size is fixed once the WHCC item exists; delete is refused once an order was sent |
| `POST /albums/{id}/editor-link` | returns WHCC's editor URL (a credential: not logged or stored) |
| `GET /albums/{id}/whcc-details` | the create-time choices and price, plus a fresh status read and a product-only calculate (current name, price, ready or not) |
| `POST /albums/{id}/archive`, `POST /albums/{id}/unarchive` | archived albums leave the main list (`GET /albums?archived=true` lists them) and are read-only (`409` on edits, the editor, start-over and order changes); orders, including sent ones, are kept and their status still updates |
| `POST /albums/{id}/start-over` | `{"confirm": true}`; forgets the WHCC item so the next editor open creates a new one with the current photos and size (the old layout isn't carried over); refused once an order was sent |
| `GET /editor-return` | public; checks the one-time token, marks the design finished |
| `GET/POST /albums/{id}/orders`, `PUT/DELETE /orders/{id}` | editing a sent order is refused |
| `POST /orders/{id}/prepare` | item status, catalog price, WHCC calculate; `prepared` only when WHCC says it can be submitted |
| `POST /orders/{id}/submit` | `{"confirm": true}` required; permission checked first (`403 order_placement_restricted` without calling WHCC); reuses the order's `Idempotency-Key` on retry; reads the submission once it settles |
| `POST /orders/{id}/refresh` | re-reads the submission |
| `GET/PUT /settings` | admin; the public https address (`409` while `WHCC_PUBLIC_BASE_URL` sets it) and the account name shown for orders ("Mom's account"; default "the family's WHCC account"); omitted fields are kept |
| `GET /restrictions`, `PUT /restrictions/{userId}` | admin only; restricted users keep view and edit |
| `POST /events` | public; verifies `WHCC-Signature` (HMAC-SHA256, 5-minute tolerance), deduplicates |
| `GET/POST /subscription`, `POST /subscription/test` | admin; lists first and reuses a fitting subscription; never deletes |
| `GET /photo/{token}` | public, signed and expiring link so WHCC can fetch album photos |

Viewers, anonymous callers and restricted users can't place orders. The UI disables
"Place order" for restricted users and explains why. Album, order and restriction
changes are audited. UI: a "Print albums" page (`/x/whcc/albums`, `/x/whcc/albums/{id}`)
and an admin-only **Settings → WHCC printing** section.

A DNA plugin would add `plg_dna_*` tables (kits, matches, segments), expose
`/api/v1/plugins/dna/...`, contribute a `person.tab` ("DNA") and a `nav`
entry ("Chromosome browser"), and react to `person` deletions via
`ChangeListener` — without touching any core table or view. Plugin tables
live in the same SQLite file, so backups and restores carry them automatically.
