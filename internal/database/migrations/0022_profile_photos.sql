-- Administrator-managed profile photos (spec section 5). photo_id names a
-- re-encoded image in the private <data-dir>/profile-photos directory; the file
-- itself is never addressed by user name. NULL means no photo.
ALTER TABLE users ADD COLUMN photo_id TEXT
    CHECK (photo_id IS NULL OR (length(photo_id) = 32 AND photo_id NOT GLOB '*[^0-9a-f]*'));
CREATE UNIQUE INDEX users_photo_id ON users(photo_id) WHERE photo_id IS NOT NULL;
