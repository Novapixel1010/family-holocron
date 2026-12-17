-- Photos actually sent to WHCC when the album was created there. WHCC's API has no
-- call to add photos to an existing album, so this is what its editor's photo
-- strip holds (besides anything uploaded inside the editor).
ALTER TABLE plg_whcc_album ADD COLUMN sent_photo_media_ids TEXT NOT NULL DEFAULT '[]';
UPDATE plg_whcc_album SET sent_photo_media_ids = photo_media_ids WHERE configured_product_id <> '';

-- What WHCC's create response reported for the album: the choices it was built
-- with, its price and its proof link. WHCC's status read doesn't repeat these.
ALTER TABLE plg_whcc_album ADD COLUMN whcc_snapshot TEXT NOT NULL DEFAULT '{}';
