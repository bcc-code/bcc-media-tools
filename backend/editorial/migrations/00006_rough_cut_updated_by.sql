-- +goose Up
-- Who last saved the draft, for the drafts list and the editor's "updated
-- with name's changes". Existing drafts take their creator.
ALTER TABLE rough_cuts ADD COLUMN updated_by TEXT NOT NULL DEFAULT '';
UPDATE rough_cuts SET updated_by = created_by;

-- +goose Down
ALTER TABLE rough_cuts DROP COLUMN updated_by;
