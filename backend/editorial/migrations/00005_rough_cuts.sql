-- +goose Up
-- Rough Cut Editor drafts. A draft is cut from one source meeting; its
-- segments may come from any item. saved_vxid is the sequence item in
-- Mediabanken the draft was last saved to ('' until the first save).
-- pending_vxid is a sequence item created for a new save whose sequence was
-- not written yet (the write failed); the next new save reuses it instead of
-- leaving another empty item in Mediabanken.
-- version goes up on every draft save, so a stale save can be refused.
-- Empty strings / 0 mean "not set", as in the other tables.
CREATE TABLE IF NOT EXISTS rough_cuts (
    id          TEXT PRIMARY KEY,
    title       TEXT NOT NULL DEFAULT '',
    source_vxid TEXT NOT NULL,
    intro_vxid  TEXT NOT NULL DEFAULT '',
    outro_vxid  TEXT NOT NULL DEFAULT '',
    version     INTEGER NOT NULL DEFAULT 1,
    created_by  TEXT NOT NULL,
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL,
    saved_vxid  TEXT NOT NULL DEFAULT '',
    saved_by    TEXT NOT NULL DEFAULT '',
    saved_at    INTEGER NOT NULL DEFAULT 0,
    pending_vxid TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_rough_cuts_source ON rough_cuts(source_vxid);

-- The clips of a draft, in order. in/out are positions in the source item,
-- in samples at timebase samples per second (numerator 1).
CREATE TABLE IF NOT EXISTS rough_cut_segments (
    rough_cut_id TEXT NOT NULL REFERENCES rough_cuts(id) ON DELETE CASCADE,
    position     INTEGER NOT NULL,
    vxid         TEXT NOT NULL,
    in_samples   INTEGER NOT NULL,
    out_samples  INTEGER NOT NULL,
    timebase     INTEGER NOT NULL,
    chapter_id   TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (rough_cut_id, position)
);

-- +goose Down
DROP TABLE IF EXISTS rough_cut_segments;
DROP INDEX IF EXISTS idx_rough_cuts_source;
DROP TABLE IF EXISTS rough_cuts;
