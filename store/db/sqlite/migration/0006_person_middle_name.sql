-- Optional middle name(s). Existing people and older backups get '' (no middle name).
ALTER TABLE person ADD COLUMN middle_name TEXT NOT NULL DEFAULT '';
