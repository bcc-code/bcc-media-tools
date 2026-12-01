-- +goose Up
-- The common intro and outro lists of the Rough Cut Editor (plan decision 5),
-- managed in the editor. kind is 'intro' or 'outro'; a video is in each list
-- at most once. title, frame_rate and duration_frames are copied from
-- Mediabanken when the entry is added, so the lists show without a lookup per
-- entry. Removing an entry leaves drafts that use it as they are.
CREATE TABLE IF NOT EXISTS rough_cut_intro_outro (
    id              TEXT PRIMARY KEY,
    kind            TEXT NOT NULL,
    vxid            TEXT NOT NULL,
    title           TEXT NOT NULL DEFAULT '',
    frame_rate      INTEGER NOT NULL DEFAULT 0,
    duration_frames INTEGER NOT NULL DEFAULT 0,
    added_by        TEXT NOT NULL,
    added_at        INTEGER NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_rough_cut_intro_outro_kind_vxid
    ON rough_cut_intro_outro(kind, vxid);

-- +goose Down
DROP INDEX IF EXISTS idx_rough_cut_intro_outro_kind_vxid;
DROP TABLE IF EXISTS rough_cut_intro_outro;
