-- Archived albums are hidden from the main list and read-only, but kept with
-- their orders (an album with an order sent to WHCC can't be deleted).
ALTER TABLE plg_whcc_album ADD COLUMN archived_at INTEGER;
