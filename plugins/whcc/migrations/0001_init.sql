-- WHCC Albums plugin, schema v1. Tables are prefixed plg_whcc_ and live in the main
-- SQLite file, so Settings → Backup & restore includes them. No API key or signing
-- secret is ever stored here.

-- An album being designed: one of the six supported sizes, the WHCC cover template
-- it follows, extra WHCC options, and the photos chosen from Holocron's media.
CREATE TABLE plg_whcc_album (
  id                    INTEGER PRIMARY KEY AUTOINCREMENT,
  title                 TEXT    NOT NULL,
  size                  TEXT    NOT NULL CHECK (size IN ('10x10', '11x14_h', '11x14_v', '12x12', '9x12_h', '9x12_v')),
  cover_template        TEXT    NOT NULL DEFAULT '',   -- e.g. "10x10 - Cover A.psd" (reference metadata)
  options               TEXT    NOT NULL DEFAULT '{}', -- extra WHCC selections, e.g. {"cover_material": "linen_navy"}
  photo_media_ids       TEXT    NOT NULL DEFAULT '[]', -- JSON array of media ids
  notes                 TEXT    NOT NULL DEFAULT '',
  -- WHCC's configured product for this album (created once; designed in WHCC's editor).
  configured_product_id TEXT    NOT NULL DEFAULT '',
  editor_state          TEXT    NOT NULL DEFAULT 'not_started' CHECK (editor_state IN ('not_started', 'in_editor', 'finished')),
  editor_token_hash     TEXT    NOT NULL DEFAULT '',   -- sha256 of the one-time return token
  editor_finished_at    INTEGER,
  created_by_user_id    INTEGER REFERENCES user(id) ON DELETE SET NULL,
  updated_by_user_id    INTEGER REFERENCES user(id) ON DELETE SET NULL,
  created_at            INTEGER NOT NULL,
  updated_at            INTEGER NOT NULL
);

-- A prepared (staged) order for an album: everything needed to submit it under the
-- account's WHCC account, reviewed before an explicit Place Order step.
CREATE TABLE plg_whcc_order_prep (
  id                   INTEGER PRIMARY KEY AUTOINCREMENT,
  album_id             INTEGER NOT NULL REFERENCES plg_whcc_album(id) ON DELETE CASCADE,
  state                TEXT    NOT NULL DEFAULT 'draft' CHECK (state IN ('draft', 'prepared', 'submitted', 'failed')),
  quantity             INTEGER NOT NULL DEFAULT 1 CHECK (quantity BETWEEN 1 AND 100),
  recipient            TEXT    NOT NULL DEFAULT '{}', -- ship-to address (JSON)
  shipping_priority    TEXT    NOT NULL DEFAULT '',
  instructions         TEXT    NOT NULL DEFAULT '',
  reference            TEXT    NOT NULL DEFAULT '',
  catalog_snapshot     TEXT    NOT NULL DEFAULT '{}', -- product, size, selections, catalog price when prepared
  pricing_snapshot     TEXT    NOT NULL DEFAULT '{}', -- WHCC calculate result when prepared
  validation           TEXT    NOT NULL DEFAULT '{}', -- {"isValidForSubmit": bool, "issues": [...]}
  assets               TEXT    NOT NULL DEFAULT '{}', -- configured product id, photo media ids, editor state
  request              TEXT    NOT NULL DEFAULT '{}', -- the exact body priced, and submitted unchanged
  idempotency_key      TEXT    NOT NULL DEFAULT '',   -- saved before submitting; reused on retry
  submission_id        TEXT    NOT NULL DEFAULT '',
  submission_status    TEXT    NOT NULL DEFAULT '',
  orders               TEXT    NOT NULL DEFAULT '[]', -- submission orders[] (confirmation ids, status)
  last_event           TEXT    NOT NULL DEFAULT '',
  error                TEXT    NOT NULL DEFAULT '',
  prepared_by_user_id  INTEGER REFERENCES user(id) ON DELETE SET NULL,
  prepared_at          INTEGER,
  submitted_by_user_id INTEGER REFERENCES user(id) ON DELETE SET NULL,
  submitted_at         INTEGER,
  created_by_user_id   INTEGER REFERENCES user(id) ON DELETE SET NULL,
  updated_by_user_id   INTEGER REFERENCES user(id) ON DELETE SET NULL,
  created_at           INTEGER NOT NULL,
  updated_at           INTEGER NOT NULL
);
CREATE INDEX idx_plg_whcc_order_prep_album ON plg_whcc_order_prep(album_id);
CREATE INDEX idx_plg_whcc_order_prep_submission ON plg_whcc_order_prep(submission_id);

-- Users who may view and edit albums but not place orders.
CREATE TABLE plg_whcc_order_block (
  user_id            INTEGER PRIMARY KEY REFERENCES user(id) ON DELETE CASCADE,
  blocked_by_user_id INTEGER REFERENCES user(id) ON DELETE SET NULL,
  created_at         INTEGER NOT NULL
);

-- Order events received from WHCC, de-duplicated as the docs require.
CREATE TABLE plg_whcc_event (
  id              INTEGER PRIMARY KEY AUTOINCREMENT,
  confirmation_id TEXT    NOT NULL,
  sequence_number TEXT    NOT NULL DEFAULT '',
  event_type      TEXT    NOT NULL,
  order_prep_id   INTEGER REFERENCES plg_whcc_order_prep(id) ON DELETE SET NULL,
  payload         TEXT    NOT NULL,
  received_at     INTEGER NOT NULL,
  UNIQUE (confirmation_id, sequence_number, event_type)
);

-- Event subscriptions this app created, so it can tell whether their signing secret
-- is the one in the environment (only its SHA-256 is kept).
CREATE TABLE plg_whcc_subscription (
  id            TEXT    PRIMARY KEY,
  callback_uri  TEXT    NOT NULL,
  secret_sha256 TEXT    NOT NULL,
  created_at    INTEGER NOT NULL
);
