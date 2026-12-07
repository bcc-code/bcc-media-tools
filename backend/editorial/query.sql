-- name: CreateSession :exec
INSERT INTO sessions (id, vxid, title, status, created_by, created_at, updated_at, kind, playout_event_id, clock_start_ms)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListSessions :many
SELECT * FROM sessions
ORDER BY created_at DESC;

-- name: GetSession :one
SELECT * FROM sessions
WHERE id = ?;

-- name: UpdateSessionTitle :execrows
UPDATE sessions SET title = ?, updated_at = ?
WHERE id = ?;

-- name: UpdateSessionInfo :execrows
UPDATE sessions SET title = ?, vxid = ?, playout_event_id = ?, clock_start_ms = ?, recording_start_ms = ?, recording_end_ms = ?, updated_at = ?
WHERE id = ?;

-- name: ShiftMarkers :exec
-- Moves every marker of a session by delta_ms; an open end (0) stays open.
UPDATE markers SET start_ms = start_ms + sqlc.arg(delta_ms), end_ms = CASE WHEN end_ms = 0 THEN 0 ELSE end_ms + sqlc.arg(delta_ms) END
WHERE session_id = sqlc.arg(session_id);

-- name: TouchSession :exec
UPDATE sessions SET updated_at = ?
WHERE id = ?;

-- name: DeleteSession :execrows
DELETE FROM sessions
WHERE id = ?;

-- name: ListMarkersForSession :many
SELECT * FROM markers
WHERE session_id = ?
ORDER BY sort_order ASC;

-- name: DeleteMarkersForSession :exec
DELETE FROM markers
WHERE session_id = ?;

-- name: InsertMarker :exec
INSERT INTO markers (id, session_id, sort_order, name, comment, bible_verses, type, start_ms, end_ms, publish_bmm, publish_bcc, source, created_at, updated_at, playout_key, playout_synced)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListContributorsForSession :many
SELECT c.* FROM marker_contributors c
JOIN markers m ON m.id = c.marker_id
WHERE m.session_id = ?
ORDER BY m.sort_order, c.position;

-- name: ListLinkedContributors :many
-- Each linked person under each name they were saved with, most used first.
SELECT member_uid, name FROM marker_contributors
WHERE member_uid IS NOT NULL
GROUP BY member_uid, name
ORDER BY count(*) DESC, name;

-- name: InsertMarkerContributor :exec
INSERT INTO marker_contributors (marker_id, position, name, member_uid)
VALUES (?, ?, ?, ?);

-- name: DeleteContributorsForMarker :exec
DELETE FROM marker_contributors
WHERE marker_id = ?;

-- name: SetMarkerPublish :execrows
UPDATE markers SET publish_bmm = ?, publish_bcc = ?, updated_at = ?
WHERE id = ? AND session_id = ?;

-- name: SetRedactionalApproval :execrows
UPDATE sessions SET redactional_approved = sqlc.arg(approved), redactional_approved_by = sqlc.arg(approved_by), redactional_approved_at = sqlc.arg(approved_at), updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id);

-- name: SetTechnicalApproval :execrows
UPDATE sessions SET technical_approved = sqlc.arg(approved), technical_approved_by = sqlc.arg(approved_by), technical_approved_at = sqlc.arg(approved_at), updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id);

-- name: SetMarkerComment :execrows
UPDATE markers SET comment = ?, updated_at = ?
WHERE id = ? AND session_id = ?;

-- name: SetMarkerName :execrows
-- A hand-edited title stops Playout from refreshing the row.
UPDATE markers SET name = ?, playout_synced = 0, updated_at = ?
WHERE id = ? AND session_id = ?;

-- name: SetMarkerDetails :execrows
-- Hand-edited details stop Playout from refreshing the row.
UPDATE markers SET name = ?, type = ?, bible_verses = ?, playout_synced = 0, updated_at = ?
WHERE id = ? AND session_id = ?;

-- name: SetPlayoutWindow :execrows
UPDATE sessions SET playout_event_id = ?, recording_start_ms = ?, recording_end_ms = ?, updated_at = ?
WHERE id = ?;

-- name: AttachRecording :execrows
UPDATE sessions SET vxid = ?, kind = ?, updated_at = ?
WHERE id = ?;

-- name: ListDismissedPlayoutKeys :many
SELECT playout_key FROM playout_dismissed
WHERE session_id = ?;

-- name: DismissPlayoutKey :exec
INSERT OR IGNORE INTO playout_dismissed (session_id, playout_key)
VALUES (?, ?);

-- name: ListExportedChapters :many
SELECT * FROM exported_chapters
WHERE session_id = ? AND vxid = ?;

-- name: DeleteExportedChapter :exec
DELETE FROM exported_chapters
WHERE session_id = ? AND uuid = ?;

-- name: InsertExportedChapter :exec
INSERT INTO exported_chapters (session_id, vxid, uuid, start_tc, end_tc, exported_at)
VALUES (?, ?, ?, ?, ?, ?);

-- name: CreateRoughCut :exec
INSERT INTO rough_cuts (id, title, source_vxid, created_by, created_at, updated_at, updated_by)
VALUES (?, ?, ?, ?, ?, ?, ?);

-- name: CreateRoughCutFromSaved :exec
-- A draft continued from a cut already in Mediabanken: it saves back to it.
INSERT INTO rough_cuts (id, title, source_vxid, intro_vxid, outro_vxid, created_by, created_at, updated_at, updated_by, saved_vxid, saved_by, saved_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: GetRoughCut :one
SELECT * FROM rough_cuts
WHERE id = ?;

-- name: ListRoughCutsSavedTo :many
-- The drafts that save to these Mediabanken cuts, newest first.
SELECT id, saved_vxid FROM rough_cuts
WHERE saved_vxid IN (sqlc.slice(saved_vxids))
ORDER BY updated_at DESC;

-- name: ListRoughCuts :many
SELECT * FROM rough_cuts
ORDER BY updated_at DESC;

-- name: ListRoughCutsForSource :many
SELECT * FROM rough_cuts
WHERE source_vxid = ?
ORDER BY updated_at DESC;

-- name: UpdateRoughCut :execrows
-- Only succeeds when the caller saw the current version; bumps it.
UPDATE rough_cuts SET title = ?, intro_vxid = ?, outro_vxid = ?, version = version + 1, updated_at = ?, updated_by = ?
WHERE id = ? AND version = ?;

-- name: DeleteRoughCut :execrows
-- Its segments and sources go with it (ON DELETE CASCADE).
DELETE FROM rough_cuts
WHERE id = ?;

-- name: SetRoughCutPendingVxid :execrows
-- Records a new Mediabanken item as soon as it exists, so a failed write is
-- retried into the same item.
UPDATE rough_cuts SET pending_vxid = ?
WHERE id = ?;

-- name: SetRoughCutSaved :execrows
-- The item is no longer pending once its sequence is written. saved_here:
-- the item was made by saving this draft (1), or the draft saved over the
-- cut it was continued from (unchanged).
UPDATE rough_cuts
SET saved_vxid = sqlc.arg(saved_vxid), saved_by = sqlc.arg(saved_by), saved_at = sqlc.arg(saved_at),
    saved_here = sqlc.arg(saved_here),
    pending_vxid = CASE WHEN pending_vxid = sqlc.arg(saved_vxid) THEN '' ELSE pending_vxid END
WHERE id = sqlc.arg(id);

-- name: ListRoughCutSegments :many
SELECT * FROM rough_cut_segments
WHERE rough_cut_id = ?
ORDER BY position ASC;

-- name: DeleteRoughCutSegments :exec
DELETE FROM rough_cut_segments
WHERE rough_cut_id = ?;

-- name: InsertRoughCutSegment :exec
INSERT INTO rough_cut_segments (rough_cut_id, position, vxid, in_samples, out_samples, timebase, chapter_id)
VALUES (?, ?, ?, ?, ?, ?, ?);

-- name: ListRoughCutSources :many
SELECT vxid, keep_gaps FROM rough_cut_sources
WHERE rough_cut_id = ?
ORDER BY position ASC;

-- name: DeleteRoughCutSources :exec
DELETE FROM rough_cut_sources
WHERE rough_cut_id = ?;

-- name: InsertRoughCutSource :exec
INSERT INTO rough_cut_sources (rough_cut_id, position, vxid, keep_gaps)
VALUES (?, ?, ?, ?);

-- name: ListIntroOutro :many
-- By kind, then oldest first; the editor sorts the titles for the reader.
SELECT * FROM rough_cut_intro_outro
ORDER BY kind ASC, added_at ASC, rowid ASC;

-- name: AddIntroOutro :execrows
-- 0 rows: the video is in that list already.
INSERT INTO rough_cut_intro_outro (id, kind, vxid, title, frame_rate, duration_frames, added_by, added_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (kind, vxid) DO NOTHING;

-- name: RemoveIntroOutro :execrows
DELETE FROM rough_cut_intro_outro
WHERE id = ?;
