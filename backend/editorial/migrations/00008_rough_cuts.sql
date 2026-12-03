-- +goose Up
-- The Rough Cut Editor (docs/rough-cut-editor-plan.md §4, Data model): its
-- drafts, their clips and Sources panel, and the common intro and outro
-- lists. A draft is what the editor works on; Save to Mediabanken writes it
-- as a Vidispine sequence. Empty strings / 0 mean "not set", as in the other
-- tables.

-- A draft, cut from one meeting (source_vxid); its clips may come from any
-- item.
--   version       goes up on every draft save, so a save made from an old
--                 version is refused (the last save wins, decision 18).
--   updated_by    who last saved the draft ("updated with name's changes").
--   saved_vxid    the cut in Mediabanken the draft saves to ('' until the
--                 first save); saved_by / saved_at: who saved it there, when
--                 (a Cantemo username for a draft continued from a cut made
--                 elsewhere, an email otherwise).
--   saved_here    1 when saved_vxid was made by saving this draft (its first
--                 save, or Save as new): everyone working on the draft may
--                 save over it. 0 when the draft saves to the cut it was
--                 continued from: only that cut's creator and tools admins
--                 may (decision 21).
--   pending_vxid  a cut item created for a new save whose sequence was not
--                 written yet (the write failed); the next new save reuses
--                 it instead of leaving another empty item in Mediabanken.
CREATE TABLE IF NOT EXISTS rough_cuts (
    id           TEXT PRIMARY KEY,
    title        TEXT NOT NULL DEFAULT '',
    source_vxid  TEXT NOT NULL,
    intro_vxid   TEXT NOT NULL DEFAULT '',
    outro_vxid   TEXT NOT NULL DEFAULT '',
    version      INTEGER NOT NULL DEFAULT 1,
    created_by   TEXT NOT NULL,
    created_at   INTEGER NOT NULL,
    updated_at   INTEGER NOT NULL,
    saved_vxid   TEXT NOT NULL DEFAULT '',
    saved_by     TEXT NOT NULL DEFAULT '',
    saved_at     INTEGER NOT NULL DEFAULT 0,
    pending_vxid TEXT NOT NULL DEFAULT '',
    updated_by   TEXT NOT NULL DEFAULT '',
    saved_here   INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_rough_cuts_source ON rough_cuts(source_vxid);

-- The clips of a draft, in order. in/out are positions in the source item,
-- in samples at timebase samples per second (numerator 1). chapter_id: the
-- meeting chapter the clip was added from (drives the chapter checkboxes).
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

-- The videos in a draft's Sources panel, the meeting first, then the others
-- in the order they were added, each with its own "Keep gaps" setting. Saved
-- with the draft, so a reload or a colleague sees the same panel. A draft
-- without rows has only the meeting, with Keep gaps on.
CREATE TABLE IF NOT EXISTS rough_cut_sources (
    rough_cut_id TEXT NOT NULL REFERENCES rough_cuts(id) ON DELETE CASCADE,
    position     INTEGER NOT NULL,
    vxid         TEXT NOT NULL,
    keep_gaps    INTEGER NOT NULL DEFAULT 1,
    PRIMARY KEY (rough_cut_id, position)
);

-- The common intro and outro lists (decision 5): tools admins add and remove
-- entries, everyone picks from them. kind is 'intro' or 'outro'; a video is
-- in each list at most once. title, frame_rate and duration_frames are copied
-- from Mediabanken when the entry is added, so the lists show without a
-- lookup per entry. Removing an entry leaves drafts that use it as they are.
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
DROP TABLE IF EXISTS rough_cut_sources;
DROP TABLE IF EXISTS rough_cut_segments;
DROP INDEX IF EXISTS idx_rough_cuts_source;
DROP TABLE IF EXISTS rough_cuts;
