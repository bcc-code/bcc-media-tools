-- +goose Up
-- The videos in a draft's Sources panel, the meeting first, then the others
-- in the order they were added (docs/rough-cut-editor-plan.md, Phase 4, "Add
-- clips from other videos"), each with its own "Keep gaps" setting. Saved
-- with the draft, so a reload or a colleague sees the same panel. A draft
-- without rows has only the meeting, with Keep gaps on.
CREATE TABLE IF NOT EXISTS rough_cut_sources (
    rough_cut_id TEXT NOT NULL REFERENCES rough_cuts(id) ON DELETE CASCADE,
    position     INTEGER NOT NULL,
    vxid         TEXT NOT NULL,
    keep_gaps    INTEGER NOT NULL DEFAULT 1,
    PRIMARY KEY (rough_cut_id, position)
);

-- +goose Down
DROP TABLE IF EXISTS rough_cut_sources;
