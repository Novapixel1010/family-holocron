-- Every person and media item keeps one unique, permanent identifier (uid).
-- The UNIQUE constraint exists since 0001; these triggers also forbid empty uids and
-- changing a uid once assigned. Any empty uid is first given a random one.
UPDATE person SET uid = lower(hex(randomblob(12))) WHERE trim(uid) = '';
UPDATE media  SET uid = lower(hex(randomblob(12))) WHERE trim(uid) = '';

CREATE TRIGGER person_uid_required BEFORE INSERT ON person
WHEN NEW.uid IS NULL OR trim(NEW.uid) = ''
BEGIN SELECT RAISE(ABORT, 'person uid is required'); END;

CREATE TRIGGER person_uid_immutable BEFORE UPDATE OF uid ON person
WHEN NEW.uid IS NOT OLD.uid
BEGIN SELECT RAISE(ABORT, 'person uid cannot change'); END;

CREATE TRIGGER media_uid_required BEFORE INSERT ON media
WHEN NEW.uid IS NULL OR trim(NEW.uid) = ''
BEGIN SELECT RAISE(ABORT, 'media uid is required'); END;

CREATE TRIGGER media_uid_immutable BEFORE UPDATE OF uid ON media
WHEN NEW.uid IS NOT OLD.uid
BEGIN SELECT RAISE(ABORT, 'media uid cannot change'); END;
