# Rough Cut Editor — Implementation Plan

> Status: **Building** (backend save, opening a meeting, the player, the timeline, drafts, the save dialog, chapters, the intro/outro lists, marking in Source, adding clips from other videos, deleting drafts and resizable panels done) · Owner: Edvin Covaci · Target: internal/backoffice
>
> **Source of truth for building the Rough Cut Editor (RCE).** What it does for
> users: the ClickUp doc [RCE - First version](https://app.clickup.com/9004075864/docs/8cayjur-708495).
> Work: `RCE:` tickets in the 660 Media Platform backlog (see §5).
>
> A simple editor inside the tools app for cutting live meetings: pick segments
> from Mediabanken assets, add an intro/outro, and save the result to
> Mediabanken as a sequence. The editor does no video processing; the existing
> Export action renders the saved cut.
>
> **Keep this file current:** when a ticket is done, record decisions and
> surprises here (and in the ClickUp doc if user-facing behaviour changed).

## 1. Scope

MVP (from the original brief):

1. Open an asset from Mediabanken by VXID, play its proxy.
2. Preview player (source and assembled program), frame timecodes.
3. Single-track timeline: split, delete, trim, reorder, zoom, undo.
4. Chapters as checkboxes that add/remove their span, with partial state ("2:17 of 2:40").
5. Open another Mediabanken item inside the editor by pasting its VXID (decision 19).
6. Intro/outro picker (or none), lists managed in the editor.
7. Drafts, and Save / Save as new to Mediabanken.

Added after comparing with Cantemo 5's Rough Cut Editor (editors rely on these today):

8. **Frame rate shown** — the sequence's FPS next to its title and duration, and each
   asset's FPS in the source player (flags a mismatch, e.g. 25 vs 29.97, before it
   reaches the cut).
9. **Playback speed** — a speed control on both players (e.g. 0.5×, 1×, 1.5×, 2×).

Non-goals for v1: transitions, effects, more than one video track, audio mixing,
the **A2 music bed** (see §3), real-time collaboration (last write wins, as in
the editorial tool).

UI follows the tools app's look (Archivo, dark theme tokens in
`frontend/app/assets/css/main.css`, `Design*` components), using the layout from
the mockup attached to the ClickUp task: search + chapters left, player centre,
intro/outro right, timeline bottom.

## 2. What already exists in this repo

Most of the plumbing is already here. The editor mostly composes existing pieces.

| Need | Existing piece | Where |
|---|---|---|
| Proxy playback with seeking | Preview proxy that forwards `Range` headers to Cantemo | `backend/cmd/server/editorial_proxy.go`, `cantemo.Client.GetPreviewUrl` |
| Search Mediabanken | Vault search (Vidispine item search, facets, thumbnails) | `backend/cmd/server/vault.go`, `vault_proxy.go`, `frontend/app/components/vault/` |
| Chapters of an asset | Editorial imports Mediabanken chapters (Subclips timed metadata) | `backend/cmd/server/editorial_chapters.go` |
| Timecode maths | `<samples>@<timebase>` parsing, recording metadata | `backend/cmd/server/recording_window.go` |
| Draft storage | SQLite with goose migrations + sqlc queries | `backend/editorial/` |
| Waveform image | Vidispine waveform proxy | `backend/cmd/server/vault_waveform.go` |
| Per-tool permissions | `Permissions` proto + admin UI | `api/v1/api.proto`, `frontend/app/components/admin/` |
| Opening from Mediabanken | Iframe layout + `?id=VX-…` pattern | `frontend/app/layouts/iframe.vue`, `frontend/app/pages/cantemo.vue` |
| Running the pipeline | Temporal `VXExport` workflow | `backend/cmd/server/export.go` |

### The key finding: the pipeline already understands sequences

`bcc-media-flows` already reads **Vidispine sequences**: `vsapi.GetSequence`,
`vidispine.SeqToClips`, and chapter handling that converts timecodes to be
sequence-relative (`services/vidispine/clips.go`, `chapter.go`, `export.go`).
`VXExport` on a sequence item renders the clips in order.

A sequence is what Cantemo's current rough cut editor saves (see the "Sequence
(RCE result)" sample `VX-519568` in the ClickUp task). So the cut list **is a
Vidispine `SequenceDocument`** (confirmed 2026-11-26): video-track segments,
each with `VXID`, source in/out and sequence in/out as `samples@timebase`.

Two consequences:

- **The cut list format is a sequence.** Saving writes a sequence to a
  Vidispine item (proven on the sandbox, see §9). Rendering is the existing
  Export action (`VXExport`) on that item; not yet run on a tools-saved cut.
- **The A2 music bed is not supported by the pipeline.** `SeqToClips` skips audio
  tracks. Supporting it needs pipeline changes, so it stays out of v1.

`vsapi` has `GetSequence` and `CreatePlaceholder`, but no call to **write** a
sequence. We add a small REST call in our backend (the way `editorial_chapters.go`
already talks to Vidispine directly) and can upstream it later. The exact calls
are in §9.

## 3. Decisions

| # | Question (from brief) | Proposal | Why |
|---|---|---|---|
| 1 | Cut list format | **Decided:** Vidispine `SequenceDocument` on a sequence item (confirmed 2026-11-26) | Pipeline already reads it; same as today's Cantemo output |
| 2 | Proxy formats | Use the Cantemo preview URL as the editorial tool does; verify in Phase 0 | Already proxied with `Range` |
| 3 | A2 music bed | Out of v1 | Pipeline ignores audio tracks |
| 4 | Where drafts live | Tools SQLite (`editorial.db`, new tables) | Drafts change every few seconds; Cantemo stays clean until Save to Mediabanken |
| 5 | Intro/outro list | **Decided:** managed in the editor, by tools admins only (changed 2026-12-01, see 6); everyone picks from them. A "+" on the Intro / Outro headers opens a Mediabanken search; "Add as intro/outro" adds the video; entries can be removed. Stored in the tools database | Changed without a deploy |
| 6 | Users / approval | **Changed 2026-12-07 (security review):** using the editor needs its own `rough_cut` permission (`RoughCutPermission.enabled`, set in Admin; tools admins have it). It implies full read access to every asset in Mediabanken, because the editor reads with the service account (see 19). `canUseRoughCut` checks it for every RPC and for `/rough-cut/preview` and `/rough-cut/thumbnail`. **Before:** v1 is open to everyone who can log in to tools (cut, save, pick an intro/outro); only tools admins (`admin` in the permissions) add to and remove from the intro/outro lists, to keep them tidy (changed 2026-12-01); no approval step; the save button opens a summary dialog. Restrict later if needed: keep all access checks in one helper (e.g. `canUseRoughCut` / `canManageIntroOutro`, returning true for now) so a `rough_cut` permission (access + admin) can be added without touching handlers | No access list needed to start; easy to tighten later |
| 7 | Players | **Decided:** one player with a Source / Program toggle | Bigger player, cleaner screen; revisit side-by-side after user feedback |
| 8 | Meeting already has a cut | **Decided:** ask "Continue or start new?", and say the meeting already has a cut (title, who, when) | No surprises, one extra click |
| 9 | Where a ticked chapter lands | **Decided:** in meeting order | Matches how meetings are cut; editors can still drag |
| 10 | Adding clips from the source player | **Decided:** two buttons, "Add at playhead" and "Add at end" | Simpler than v5's insert/overwrite/replace |
| 11 | Saving again | **Decided:** both "Save" (update the same sequence) and "Save as new" | Same as v5 |
| 12 | Who sees drafts | **Decided:** everyone with editor access | A colleague can finish a cut |
| 13 | Link cut to the videos used | **Decided:** same as the current editor. Rely on the relations Vidispine creates when the sequence is written (relation from each source with `sequenceId`, type unknown). This links every item used (meeting, intro, outro, search clips). No extra Cantemo relation (`portal_metadata_cascade` copies metadata). Tools DB records which item is the source meeting | Same as v5, no extra work; **verified** on the sandbox (§9) |
| 14 | Does saving start processing? | **Decided:** no. Save / Save as new only write the sequence item; processing is started with the existing Export action on the saved cut (as in v5) | Save, check and fix without re-rendering; no export settings in the editor. |
| 15 | Save button name | **Decided:** "Save to Mediabanken" (not "Export") | Avoids a clash with the existing Export action that starts processing |
| 16 | Creator of the saved cut | **Decided:** the person who saved is recorded. Create the item with the Vidispine `RunAs` header (**verified**, §9): look up the Cantemo username by the login email; if there is no single match, or RunAs fails, save as the service account. Always store `saved_by` in the tools DB too | Users need to see who made a cut |
| 17 | Cuts made in the old editor | **Decided:** "Continue" works for v5 cuts too: load the existing SequenceDocument (video track only, ignore the 8 audio tracks; rebuild them on save) | Same storage format, no reason to block |
| 18 | Two people on one draft | **Decided:** show "_name_ is editing this draft", last save wins. Presence is the editor's live stream to the server (`WatchRoughCut`, as in the editorial tool), not a heartbeat stored in the database (changed in the Drafts ticket) | Simple; 3–4 uses a month makes conflicts rare. The stream is instant, needs no table or cleanup, and also brings saves made elsewhere |
| 19 | Who can play and search what | **Changed 2026-12-07:** only people with the `rough_cut` permission (decision 6). Whoever has it can still open any item by VXID, which is what the permission grants. **Before** (2026-11-27): the editor stays open to everyone logged in (decision 6), and so does `/rough-cut/preview`: it streams any item by VXID, without the Vault permission. The editor's "search" is not an exploration tool: paste a VXID, get that video (title, length, frame rate from `GetRoughCutAsset`). Browsing Mediabanken stays in Vault, which needs the Vault permission | A user without Vault access (e.g. a transcription volunteer) can only open items whose VXID they already have; accepted, since VXIDs are shared with the people who should work on them |
| 20 | Deleting drafts | **Decided** (Delete drafts ticket, 2026-12-02): from the drafts list, after a confirmation. Tools admins delete any draft, everyone else only the drafts they started (`created_by`). Deleting removes the draft from the tools database only: the cut in Mediabanken stays, and "Continue" on it makes a new draft from its sequence (decision 17). Tabs with the draft open are told who deleted it and stop saving; their unsaved changes are lost (the confirmation warns when someone has it open) | Keeps the list tidy without risking anything in Mediabanken; no undo needed, since the saved cut is the real result |
| 21 | Who can save over a cut in Mediabanken | **Decided** (code review, 2026-12-02): anyone may continue any cut (decision 17). A cut made by saving a draft (its first save, or Save as new) is the draft's: everyone working on the draft saves over it (drafts are shared, decision 18), recorded as `rough_cuts.saved_here`. A cut the draft was continued from was made elsewhere: only its creator in Mediabanken (Cantemo user) and tools admins save over it; everyone else gets "Save as new" only (the dialog says why after a refused Save and remembers it for that cut), and that new cut is then the draft's. Checked on the server before anything is written (`mayOverwrite`). **More open than Cantemo 5**, where a cut is its creator's alone: the old editor's `VX-519568` and our cuts saved with RunAs (`VX-519714`, `VX-519716`) carry only `OWNER` (the creator) and `WRITE` for `_transcoder` on the sandbox, no group access (meetings have `FullAccess`/`ReadOnly`), so other users can't open or save them in Cantemo. Our editor reads and writes as the service account, so Vidispine's access rules don't apply; matching Cantemo (write with RunAs and let Vidispine refuse) was considered and not chosen, as it brings back a new item per person on a shared draft | Continuing is open to everyone, so without this anyone could replace any sequence in Mediabanken, written by the service account; tying it to the draft keeps colleagues on one draft saving to one cut instead of making a new item each |

## 4. Architecture

### Backend (Go)

**`MediaSource` interface** (brief §Architecture), new file
`backend/cmd/server/roughcut_source.go`, implemented with Cantemo + Vidispine:

```go
type MediaSource interface {
    GetAsset(ctx context.Context, vxid string) (Asset, error)          // title, duration, frame rate, start timecode
    Search(ctx context.Context, q SearchQuery) ([]Asset, error)         // wraps the Vault search
    GetChapters(ctx context.Context, vxid string) ([]Chapter, error)    // wraps editorial chapter import
    PreviewURL(ctx context.Context, vxid string) (string, error)        // Cantemo preview
    WriteSequence(ctx context.Context, title string, segs []Segment) (vxid string, err error)
}
```

Replacing Cantemo later means a new implementation of this interface only.

**Time model.** Every in/out point is stored as integer `samples` plus a
`timebase` (e.g. `1500@25`), never as float seconds. Same representation as
Vidispine sequences, so saving is a direct mapping. Display converts to
`HH:MM:SS:FF` using the asset's frame rate. Mixed frame rates (meeting vs
intro/outro) are allowed in the editor, but **on save every timepoint is
converted to one sequence timebase** (1/50 covers 25 and 50 fps exactly),
because Cantemo ignores per-segment timebases (§9).

**Database** — one goose migration, `backend/editorial/migrations/00008_rough_cuts.sql`
(**done**), with a comment on every table and column. Like the other tables,
"not set" is `''` / `0`, not NULL. It was five migrations (00005–00009), one
per ticket; they were squashed into one before the RCE reached `main`, as no
database outside development had run them (2026-12-02). Numbered 00008 when
`main` was merged in: `main` had its own 00006 and 00007 (editorial
contributors and approvals), and a database already at 7 would refuse a
lower migration it never ran (goose does not apply out of order). A
development database that ran the RCE as 00005 needs nothing: the next start
applies 00006 and 00007, and 00008 finds its tables there (`IF NOT EXISTS`)
and keeps the drafts (checked on Edvin's). Its leftover goose version 5 does
no harm; deleting it from `goose_db_version` only tidies up.

- `rough_cuts`: `id`, `title`, `source_vxid` (indexed), `intro_vxid`,
  `outro_vxid`, `version` (bumped on every draft save; a stale save is
  refused), `created_by`, `created_at`, `updated_at`, `saved_vxid` (the
  sequence item in Mediabanken), `saved_by`, `saved_at`, `pending_vxid` (a new
  item whose sequence write failed; reused by the next new save),
  `updated_by` (who last saved the draft; presence is not stored, decision
  18), `saved_here` (1 when `saved_vxid` was made by saving this draft, first
  save or Save as new, so everyone working on the draft may save over it; 0
  when the draft saves to the cut it was continued from, decision 21; drafts
  from before it were filled in from `saved_by`: an email means made here, a
  Cantemo username continued).
- `rough_cut_segments`: `rough_cut_id`, `position`, `vxid`, `in_samples`,
  `out_samples`, `timebase` (samples per second, numerator 1), `chapter_id`
  (drives the checkbox state).
- `rough_cut_sources`: `rough_cut_id`, `position`, `vxid`, `keep_gaps`: the
  videos in the Sources panel, the meeting first, each with its own Keep gaps
  (Add clips). A draft without rows has just the meeting, Keep gaps on.
- `rough_cut_intro_outro`: `id`, `kind` (intro/outro), `vxid`, `title`,
  `frame_rate`, `duration_frames`, `added_by`, `added_at`; unique on
  (`kind`, `vxid`). Starts empty (decision 5).

Queries in `query.sql`, then `make sqlc`.

**API** — new RPCs in `api/v1/api.proto`, then `buf generate`:

| RPC | Purpose |
|---|---|
| `CreateRoughCut(source_vxid)` | New draft from a Mediabanken asset; a source that isn't a VXID (`VX-` and letters or digits) is `INVALID_ARGUMENT`, as in `GetRoughCutAsset` and `ContinueMediabankenCut` (**done**) |
| `ListRoughCuts(source_vxid?)` / `GetRoughCut(id)` | Drafts list (optionally for one meeting, for "already has a cut"), with who has each draft open now (`open_by`), and load (**done**) |
| `WatchRoughCut(id, client_id)` | Server stream while the editor is open: the draft after every save (to the draft or to Mediabanken) and who has it open; counts as the tab's presence (**done**) |
| `SaveRoughCut(draft, version)` | Save segments, intro, outro, sources (`RoughCutSource`: VXID, Keep gaps); a stale version fails with `ABORTED`. At most 2000 clips and 50 sources, and every VXID (clips, intro, outro, sources) must be one, else `INVALID_ARGUMENT` (**done**) |
| `GetRoughCutAsset(vxid)` | Title, frame rate, length, start timecode, whether the item is a cut, why it can't be cut (`no_video`, `frame_rate`), and its chapters (**done**) |
| `ListMediabankenCuts(source_vxid)` | Cuts in Mediabanken that use the item (this editor's and the old one's), with title, creator, date and the draft that saves to it, if any (**done**) |
| `ContinueMediabankenCut(vxid, source_vxid?)` | The draft that saves to a Mediabanken cut, or a new one read from its sequence (decision 17) (**done**) |
| `ListIntroOutro` / `AddIntroOutro` / `RemoveIntroOutro` | The common intro and outro lists (**done**) |
| `DeleteRoughCut(id)` | Deletes a draft (decision 20); `ListRoughCuts` says per draft whether the caller may (`can_delete`). `PERMISSION_DENIED` for others, `NOT_FOUND` when gone. Never touches Mediabanken (**done**) |
| `SaveRoughCutToMediabanken(id, as_new, version)` | Write the sequence (update `saved_vxid`, or a new item when `as_new`; the draft then points at the new item); return the VXID. A stale `version` fails with `ABORTED`, so a late autosave or a colleague's edit is never saved unseen. Saving over a cut the caller may not (decision 21) is `PERMISSION_DENIED`; a cut deleted in Mediabanken is `FAILED_PRECONDITION` with the reason `cut_gone` (a `google.protobuf.StringValue` error detail), which tells it apart from a cut that can't be saved as it is (same code, no reason). Does not start processing (**done**) |

Opening another item is a VXID lookup (`GetRoughCutAsset`), not `VaultSearch` (decision 19), so it needs no Vault permission.

**HTTP** — `/rough-cut/preview?vxid=…` (**done**): every preview route
(Vault, transcription, editorial, rough cut) uses one `previewProxy`
(`preview_proxy.go`) that forwards `Range` and **caches the resolved preview
URL per VXID for 10 min**, so a seek no longer waits ~2 s on Cantemo (§9,
Playback). Requests that arrive together share one lookup; an upstream error
drops the cached URL (a re-transcoded proxy is picked up), but a request the
browser cancels (every seek) does not. Each route keeps its own access check; the rough cut one is
`canUseRoughCut`, so it streams any item, including search results not yet in
the cut. Waveforms reuse `/vault/waveform`.

`/rough-cut/thumbnail?vxid=…` (**done**, Add clips): the Vault thumbnail
handler and its cache, with `canUseRoughCut` instead of the Vault/Shorts
check, so the editor shows thumbnails to users without Vault (decision 19).
It serves the poster only (`f` is ignored), so the wider access can't
cause a Vidispine fetch and a cache entry per frame asked for (code review).

**Permissions** — everyone logged in to tools uses the editor (decision 6);
only tools admins change the intro/outro lists. Every check goes through one
helper: `canUseRoughCut` (true for everyone logged in) and
`canManageIntroOutro` (`roughcut_intro_outro.go`, tools admins), and
`canDeleteRoughCut` (`roughcut_delete.go`, tools admins and the draft's
creator; the list learns it from `RoughCut.can_delete`). The editor
learns the second from `ListIntroOutroResponse.can_manage`, so it never
repeats the rule. If access is restricted further, add `RoughCutPermission`
to the `Permissions` message, the admin UI and `permissions.example.json`, and
change only the helper.

### Frontend (Nuxt)

Pages:

- `pages/rough-cut/index.vue` — drafts list + "Start from a video" (VXID)
  (**done**). Linked from the tools menu ("Rough cut", everyone).
- `pages/rough-cut/[id].vue` — the editor (full window, default layout).
  **Done** as a shell: title, source, FPS, length and clip count; the panels
  are placeholders until their tickets.
- `pages/rough-cut/open.vue?id=VX-…` — entry point: creates or reopens the
  draft for that asset and redirects to `[id]` (**done**).

Entry point: a new **"Rough cut"** chip in `useCantemoActions`. That list is
shown both on the Vault item page and in the tools panel embedded in Cantemo
(`pages/cantemo.vue`), so one chip gives an "Edit" button in both places. It
opens in a new tab like Export, and is shown to everyone in v1.

Saving the finished cut: the **Save to Mediabanken** button opens a summary
dialog with Save and Save as new, which write the sequence to Mediabanken. The
old editor's sequences (e.g. `VX-519568`) carry only item type "Sequence",
title, creator and creation time, so title (+ the automatic type) is enough
metadata for v1.

Components in `components/rough-cut/`:

| Component | Notes |
|---|---|
| `RoughCutAssetSearch` | A VXID box: paste an ID, show that item (title, length, FPS) with a slot for what to do with it; no browsing or filters (decision 19). With a thumbnail (`RoughCutThumbnail`). Used by the intro/outro add dialog, Start from a video and Add a video in Sources (**done**) |
| `RoughCutChapterList` | `DesignCheckbox` rows, partial state "2:17 of 2:40" (**done**, see Phase 4) |
| `RoughCutSourceClip` | The whole source as one row, the chapters (and gaps) under it: drag it onto the timeline, or "+" to add it at the end; a tick adds it in chapters (**done**, see Phase 4) |
| `RoughCutPlayer` | Source / Program via `DesignSegmentGroup`; two `<video>` elements that preload and swap at cuts; playback speed control (`playbackRate`); shows the asset's FPS (**done**, see Phase 2); I/O marks in Source, dragged or added to the cut (**done**, see Phase 4) |
| `RoughCutSources` | The left panel: the meeting and other videos (`RoughCutSourcePanel` each: card + chapters and gaps), "+" to add a video by VXID, Keep gaps for all; saved with the draft (**done**, see Phase 4) |
| `RoughCutSequenceInfo` | Title, FPS and duration of the cut |
| `RoughCutTimeline` | Ruler, chapter lane, V1; split, trim handles, drag reorder, zoom, snap (**done**, see Phase 3). A1 waveform later |
| `RoughCutIntroOutro` | Two radio lists incl. "None"; "+" opens search with "Add as intro/outro"; remove entries (**done**, see Phase 4) |
| `RoughCutPanels` | The panels with dividers to drag, Sources and Intro/Outro fold (`RoughCutFoldedStrip`); sizes remembered in the browser; stacked on narrow screens (**done**, see Phase 5) |
| `RoughCutSaveDialog` | Summary (title, length, FPS, clips, intro/outro, warnings) → Save / Save as new → link to the cut; the summary comes from `useRoughCutSaveSummary` (**done**, see Phase 5) |

State in a `useRoughCut` composable (**done**): clips, selection, undo/redo
(clips, intro and outro as each edit left them, up to 100), dirty flag, a quiet save
(`SaveRoughCut` 0.8 s after the last edit), and `receive` for drafts saved
elsewhere (Phase 5). The playhead is the player's `v-model:programTime`.
Pure time and timeline maths in `utils/roughCutTime.ts`,
`utils/roughCutProgram.ts` (intro + clips + outro as one program) and
`utils/roughCutTimeline.ts` (edits, chapter spans, snap), all **done** and
unit-tested without a browser.

i18n keys in `locales/en.json` and `locales/nb.json`.

## 5. Phases

Work is tracked as `RCE:` tickets in the 660 Media Platform backlog (ClickUp),
with blocked-by links. Mapping to the phases below:

| Ticket | Phase | Blocked by |
|---|---|---|
| [Check saving and playback on the sandbox](https://app.clickup.com/t/124kk1zfwtx) (**done** 2026-11-27) | 0 | – |
| [Save a cut to Mediabanken (backend)](https://app.clickup.com/t/124kk1zfwty) (**done** 2026-11-27) | 1 | Check saving |
| [Open a meeting in the editor](https://app.clickup.com/t/124kk1zfwu0) (**done** 2026-11-27) | 2 | Save a cut |
| [Player](https://app.clickup.com/t/124kk1zfwu1) (**done** 2026-11-27) | 2 | Check saving |
| [Timeline](https://app.clickup.com/t/124kk1zfwu2) (**done** 2026-11-27) | 3 | Player |
| [Chapters](https://app.clickup.com/t/124kk1zfwu3) (**done** 2026-11-30) | 4 | Timeline |
| [Add clips from other videos](https://app.clickup.com/t/124kk1zfwu4) (**done** 2026-12-01) | 4 | Timeline, Mark in and out |
| [Intro and outro lists](https://app.clickup.com/t/124kk1zfwu5) (**done** 2026-12-01) | 4 | Timeline |
| [Drafts](https://app.clickup.com/t/124kk1zfwu6) (**done** 2026-11-30) | 5 | Save a cut, Open a meeting |
| [Save to Mediabanken dialog](https://app.clickup.com/t/124kk1zfwu7) (**done** 2026-11-30) | 5 | Save a cut, Timeline |
| [Only admins manage the intro and outro lists](https://app.clickup.com/t/124kk1zge92) (**done** 2026-12-01) | 4 | Intro and outro lists |
| [Mark in and out in Source](https://app.clickup.com/t/124kk1zgdxa) (**done** 2026-12-01) | 4 | Timeline |
| [Delete drafts](https://app.clickup.com/t/124kk1zgeax) (**done** 2026-12-02) | 5 | Drafts |
| [Resizable panels](https://app.clickup.com/t/124kk1zgdxd) (**done** 2026-12-02) | 5 | Timeline |
| [Test with editors on a real meeting](https://app.clickup.com/t/124kk1zfwu8) | 5 | Chapters, Add clips, Intro/outro, Drafts, Save dialog, Delete drafts, Resizable panels |

### Phase 0 — Spikes and confirmations (done)

1. **Proxy playback.** **Done:** a 1 h 53 min meeting plays, seeks and changes
   speed in the browser; slow until the preview URL is cached (§9, Playback).
2. **Read the sample sequence.** **Done:** saved as
   `backend/testdata/roughcut/sequence-VX-519568.xml` (§9).
3. **Write a sequence.** **Done** for create, write, replace, links, mixed frame
   rates, `RunAs` creator, and the export pipeline reading the cut (dry run,
   §9). Playback in Mediabanken is not needed: Cantemo itself never plays
   sequences, only its rough cut editor does (§9). A real `VXExport` render
   moved to the editor test in Phase 5 (§8).
4. ~~Confirm that sequences are the cut list format.~~ **Done:** confirmed
   2026-11-26, the RCE result is saved as a sequence.
5. ~~Agree the decisions in §3.~~ Done.

### Phase 1 — Backend foundation

Done in [Save a cut to Mediabanken (backend)](https://app.clickup.com/t/124kk1zfwty):

- Migration, queries, sqlc; draft RPCs with the version check.
- Saving to Mediabanken: `backend/cmd/server/roughcut*.go`. The `MediaSource`
  interface was not built as one piece; saving uses small interfaces instead
  (`shapeReader`, `sequenceWriter`, `cantemoUsers`), so tests can fake them.
  Fold them into `MediaSource` when the other methods arrive.
- Refuses sources that aren't 25 or 50 fps on save (§8). Each clip must be in
  its source's frame rate (so cut points land on frames) and end within the
  source.
- `canUseRoughCut` helper (true for everyone logged in).
- Go tests: sequence building against the `VX-519568` fixture, mixed rates,
  channel gaps, handler tests with fakes, and an env-gated sandbox test
  (`roughcut_integration_test.go`, `-tags integration`) that saves, saves
  again, saves as new, checks the creator and links, then deletes the items
  and their relations.

Moved to the tickets that use them:

- Shared preview proxy + preview URL cache → Player.
- Asset info (`GetRoughCutAsset`) and reading a v5 sequence back into
  segments (decision 17) → Open a meeting.
- Intro/outro list storage → Intro and outro lists.
- Presence ("_name_ is editing") → Drafts.

### Phase 2 — Player and asset loading

Done in [Open a meeting in the editor](https://app.clickup.com/t/124kk1zfwu0):

- "Rough cut" chip in `useCantemoActions` (Vault item page and the Mediabanken
  panel), open to everyone; opens `/rough-cut/open?id=VX-…` in a new tab.
- `open.vue`: refuses items without video or not 25/50 fps, with a message.
  With no existing cut it creates a draft at once. Otherwise it lists the
  meeting's drafts and its cuts in Mediabanken (title, who, when) with
  Continue, plus Start new (decision 8). A cut saved from a listed draft is
  shown once, as the draft. Opening a cut itself (a sequence item) continues it.
- Existing cuts are found through the relations Vidispine adds when a
  sequence is written (`sequenceId` value, source → cut). Relations of deleted
  cuts stay behind (§7), so items that are gone or are not sequences are
  skipped; so are cuts that can't be read (logged). If the list can't be
  fetched at all, `open.vue` still shows the drafts and Start new, with a
  warning that a cut may be missing.
- Continuing a cut from Mediabanken (`ContinueMediabankenCut`, decision 17)
  reads the video track into a draft that points at the cut (`saved_vxid`),
  so Save updates it. Clips come back in timeline order (gaps closed), each
  in its source's frame rate; a clip off a frame, past the end of its source,
  or from a source that isn't 25/50 fps is refused, so a continued draft can
  always be saved. The draft's
  meeting is the item the user came from, or else the item with the most
  time in the cut. One draft per cut: continuing again opens the same draft.
- **Surprises:** a sequence doesn't say which clip is the intro or outro, so
  a continued old-editor cut brings them back as ordinary clips (the Intro
  and outro ticket may want to detect them from the lists). For those cuts
  `saved_by` is the Mediabanken username from the item, not an email.
- Sandbox check (`TestRoughCutOpenAgainstVidispine`): `VX-516952` lists the
  old editor's `VX-519568` (by `jannahaugen`), which continues into a draft
  with 1 clip at 50 fps.

Done in [Player](https://app.clickup.com/t/124kk1zfwu1)
(`components/rough-cut/RoughCutPlayer.vue`):

- One player with a Cut / Source switch (nb "Klippen / Kilde"). The editor
  opens on Cut when the cut has clips, else on Source. Changed in the Save
  dialog ticket: it was "Source / Program". Cut comes first because it is the
  usual view (the Source-left order of editing apps matters less with one
  player than with two monitors), and "Program" is editing-app jargon while
  the rest of the editor says "cut". The code still calls it `program`. In
  Norwegian the cut is "klippen" (en klipp), a clip "klippet" (et klipp).
- **Source** plays the meeting. Its timecode includes the item's start
  timecode, as Mediabanken shows it (e.g. `14:45:11:03`), and so does the
  time after the slash: where the recording ends (`16:38:01:09`), not its
  length (changed in the Save dialog ticket; "14:59 / 01:52" read as if the
  playhead were past the end). Program starts at `00:00:00:00`, with the
  cut's length after the slash. The FPS badge turns into a warning when the item's frame rate
  differs from the cut's.
- **Program** plays intro, clips and outro (`buildProgram`). Two `<video>`
  elements take turns: one plays, the other loads the next clip and seeks to
  its in point; a `requestAnimationFrame` loop switches half a frame before
  the out point, so cuts land within about a frame. `timeupdate` checks too,
  since a hidden tab gets no animation frames (there a cut can be up to
  ~0.25 s late). Clips are re-cued only when they change, not when a save
  returns a new draft object. Clips that continue
  straight on in the same file play through without a switch. Moving the
  playhead keeps playing if it was playing.
- Controls: play/pause, scrubber (with the clips marked above it in Program),
  ±1 frame, ±5 s, previous/next clip (Program), speed 0.5×–2×, J/K/L shuttle up to ±32× (see Player lab, §8) (kept across
  switches; a dropdown since Resizable panels). Mute (remembered in the browser). Keys: Space, M, ←/→ (one frame);
  not with Alt/Ctrl/Cmd (browser and system shortcuts), a held key acts
  once, arrows are left alone while the scrubber or a switch has focus,
  and Space never also clicks a focused button.
- Intro and outro come from `GetRoughCutAsset` (frame rate, length); one that
  can't be loaded is left out of the program with a warning. The header
  length is the program's, so it includes intro and outro.
- States: loading (spinner until the first frame), can't play (with Try
  again, which reloads the video), no video (the meeting couldn't be
  loaded), empty cut ("Show source"). Asset not found was already handled by the page.
- In/Out marks moved to the Timeline / Add clips tickets, which use them.
  Chapters come with the Chapters ticket.
- Checked in the browser on the sandbox: a draft with intro, 4 clips (25 and
  50 fps, two files, two clips back to back) and outro switched at
  `10:58:03` and `11:01:03` as expected, at the right source times; 2×,
  frame steps, ±5 s, stop at the end and replay work; the first range
  request took 2.0 s, the cached ones 0.06 s.
- **Surprises:** a string `ref` inside `v-for` gives an array (so the two
  program videos are written out); a long-running `pnpm dev` didn't generate
  Tailwind classes for files added after it started (restart it).

### Phase 3 — Timeline

Done in [Timeline](https://app.clickup.com/t/124kk1zfwu2)
(`components/rough-cut/RoughCutTimeline.vue`, `utils/roughCutTimeline.ts`,
`composables/useRoughCut.ts`):

- One video track with no gaps: intro, clips and outro (intro and outro are
  locked), a ruler, the playhead and a chapter lane above the clips.
- **Chapters:** `GetRoughCutAsset` now returns the item's chapters: its
  Cantemo subclips (`Subclips` group) that have a title, as Export does. In
  frames from the start of the file (start timecode taken off), cut to the
  item's length, in time order, id = the subclip's uuid (for `chapter_id`
  in the Chapters ticket). Only the `Subclips` group is fetched
  (`?group=Subclips`): a meeting's full metadata is megabytes of subtitle
  timespans (2.3 MB for `VX-519332`, 52 KB with the filter). A failed read is
  logged and the editor opens without chapters. The lane shows, over each meeting clip, the part of
  each chapter it covers; a chapter in clips that carry straight on in the
  source (a split clip) is one label, a chapter the cut skips part of gets a
  label per part, with square ends where it is cut off.
- **Edits:** split at the playhead (S), delete the selected clip
  (Del/Backspace), trim by dragging a clip's edge (the rest moves up; kept
  within the source and at least one frame, and only shortened while the
  source's length is unknown; the first and last clip can be pulled past the
  cut's ends; snaps to the playhead, clip
  edges, and the start and end of every chapter of the meeting, also ones
  outside the clip as it is now, so a clip can be trimmed exactly to a
  chapter; shows the new length while dragging; applied on release), drag a
  clip to reorder (a marker shows where it lands). A split keeps the clip's
  chapter on both parts; a clip shows its chapter's title, else its item's.
- **Very short clips:** a clip narrower than 16 px at the current zoom is
  drawn as a plain bar of its true width (no border, padding, text or trim
  handles); with them it was at least ~14 px wide and covered the start of
  the next clip. It can still be selected and dragged, and its tooltip shows
  title and length; zoom in to trim it (found in the Save dialog ticket).
- **Undo/redo:** ⌘/Ctrl+Z, ⇧⌘/Ctrl+Z, Ctrl+Y, and toolbar buttons; one step
  per edit. Escape cancels a drag or clears the selection.
- **Zoom:** a slider (fit … 150 px per second, logarithmic), ⌘/Ctrl + wheel
  around the cursor, and Fit. Opens fitted and stays fitted while clips
  change; scrolls to keep the playhead in view while it moves.
- Clicking the ruler or a clip moves the playhead (and switches the player to
  Program); dragging on the ruler scrubs. The playhead snaps to chapter
  starts and ends that are in the cut (not to edges where a clip cuts a
  chapter off), so split at the playhead (the usual way to cut, as in
  Premiere, Resolve and Final Cut) lands exactly on a chapter boundary.
- **Saving:** edits are saved to the draft quietly (decided for this ticket).
  A failed save shows a banner with Try again; a stale version (`ABORTED`)
  stops saving and asks to reload. Closing the tab with unsaved edits asks
  first. The saved indicator and presence stay with the Drafts ticket.
- The editor loads every item used in the cut (not only intro/outro) for
  clip titles and trim limits.
- Not in this ticket: I/O marks (Add clips), the A1 waveform (later, if
  editors ask for it).
- Checked in the browser on the sandbox (draft with intro, 4–5 clips at 25
  and 50 fps, outro): split, delete, undo/redo, trim with ripple, reorder,
  zoom and follow-the-playhead work, and the edits are there after a reload.
  Chapters checked against `VX-465120` (three subclips; Go test
  `TestRoughCutChaptersAgainstVidispine`, `-tags integration`); the lane was
  checked in the browser with test chapters.
- **Surprises:** few sandbox items have chapters; `VX-465120` (25 fps, start
  `900000@PAL`) has three, plus a `Reference` (Bible verse) group that is not
  a chapter. Subclip timespans can be in any timebase (`@PAL`, `@1000000`),
  so they are rounded to the nearest frame.

### Phase 4 — Chapters, search, intro/outro

Done in [Chapters](https://app.clickup.com/t/124kk1zfwu3)
(`components/rough-cut/RoughCutChapterList.vue`, `chapterUsage` /
`addChapter` / `removeChapter` in `utils/roughCutTimeline.ts`). Frontend only:
the chapters and `chapter_id` were already there.

- **Ticked comes from the cut, not from `chapter_id`:** a chapter is as used
  as the meeting's clips cover it (overlapping clips count once), whichever
  chapter they were added from. So splits, trims and clips added by hand show
  in the list too. Fully used → ticked; partly → a dash (`DesignCheckbox`
  got an `indeterminate` prop) and "2:17 of 2:40" (`framesToDuration`,
  whole seconds rounded down); unused → the chapter's length.
- **Ticking** adds the parts of the chapter the cut doesn't use yet (all of
  it, or the missing parts of a partly used one, decided for this ticket) as
  clips from the meeting tagged with the chapter. Each goes in meeting order
  (decision 9): before the first meeting clip that starts later in the
  meeting, else after the last meeting clip, else at the end; clips from
  other videos don't count. Missing parts are added as clips of their own
  next to the existing ones (they play straight on, and the chapter lane
  joins them), not by lengthening a clip. The first clip added is selected.
- **Unticking** takes the chapter out of every meeting clip: a clip inside
  it is removed, one that overlaps is trimmed, one it is in the middle of is
  split around it. What is left of a clip added from that chapter loses the
  tag (its title falls back to the item's).
- Each tick or untick is one undo step and is saved like any edit.
- **The list stays in meeting order**, also after clips are reordered on
  the timeline (decided after the first version). Unticked chapters have no
  place in the cut, a chapter can be in several clips, and meeting order
  makes it predictable where a ticked chapter lands. Instead the list shows
  where each chapter is in the cut:
  - **Clip numbers:** under a used chapter, the numbers of the clips that
    hold part of it, as on the timeline ("Clip 3", "Clips 2, 5";
    `chapterClips`). They follow reorders.
  - **Hover** (or keyboard focus) on a row highlights those clips on the
    timeline with a background (`highlight` prop on `RoughCutTimeline`).
  - **The other way round, the same way:** hovering a clip on the timeline
    gives its chapters a background in the list (`hover` event,
    `highlightClip`); the selected clip (clicked) gives them a border
    (`selectedClip`), as a selected clip has on the timeline. The first
    such chapter is scrolled into view.
  - **Clicking the title** of a used chapter selects its first clip in the
    cut and moves the playhead to where the chapter starts in it
    (`chapterStartInClip`); for an unused chapter it shows the chapter's
    start in the Source player.
- No chapters (or they couldn't be read) → "This meeting has no chapters in
  Mediabanken."
- Tests: vitest (`roughCutTimeline.spec.ts`: usage incl. overlap and 50 fps
  clips, meeting order when ticked out of order, filling a partly used
  chapter, untick removing / trimming / splitting, other items left alone;
  `chapterClips`, `chapterStartInClip`; `roughCutTime.spec.ts`:
  `framesToDuration`).
- Checked in the browser on the sandbox (`VX-465120`, three chapters, draft
  of one clip over all three): unticking the 2nd and 1st left the gap clips,
  ticking them back put them in meeting order (8:22:15 again); a split and
  delete showed "0:48 of 1:48" with a dash, ticking it filled the missing
  part; the title opened Source at the chapter; undo restored the draft.
  `VX-465120` has no preview on the sandbox (the preview route answers 404).
- **Test meeting with chapters that plays:** `VX-406972` (14 min, 25 fps,
  8 chapters with small gaps between them; it also has an old-editor cut,
  `VX-406983`). Ticking two chapters out of order put them in meeting order
  and the cut played; with all 8 ticked, hovering a chapter highlighted its
  clip and clicking it selected the clip and moved the playhead there;
  hovering clip 5 gave its chapter a background in the list, and
  selecting clip 6 gave its chapter a border. Other sandbox items with chapters and a preview:
  `VX-401634` (33 min, 6), `VX-399900` (66 min, 8), `VX-424917` (83 min,
  13). Found by searching Vidispine for the subclip type field
  (`portal_mf594493` = `sang`, `tale`, …); `portal_mf457300` (Export as
  Chapter) is set on none of them.

**The whole source as a clip** (added 2026-12-01, after the Chapters ticket;
`RoughCutSourceClip.vue`, `insertClip` / `clipDragData` /
`clipFromDragData` / `fitClip` / `gapAtTime` / `gapTime` in
`utils/roughCutTimeline.ts`):

- **Why:** a draft starts empty, and ticking chapters was the only way to
  fill it, so a meeting without chapters had no way in until Add clips.
- **Above the chapters** ("Source"): the source's title, "The whole video"
  and its length. Drag it onto the timeline (HTML drag and drop, type
  `application/x-rough-cut-clip`, the clip as JSON) and it lands in the gap
  under the pointer, with the same marker as a reorder (after the intro if
  there are no clips yet), and the lane gets a ring while a drop is over it.
  "+" adds it at the end. While a drop is over the timeline the clips are
  held like during a reorder (a draft saved elsewhere waits), since the gap
  is an index into them. Drag data is checked (whole numbers, int32
  timebase, int64 samples) and the clip is kept within its source's length,
  as any page can start a drag with that type. Either is one
  undo step and selects the new clip; split, trim and delete then cut it
  down. No chapter on the clip; the chapter list still shows chapters as
  used, since that comes from what the clips cover.
- The empty timeline says "Drag the source here", and mentions ticking
  chapters only when the meeting has some.
- Not filled automatically when there are no chapters: a cut emptied on
  purpose would come back on the next open.
- Add clips can reuse the drop for clips from the Source player (with I/O
  marks) and from other videos.
- Checked in the browser on the sandbox (`VX-519665`, no chapters): dropped
  on the empty timeline, "+" added a second at the end, a drop at the start
  became clip 1; undo three times emptied it again and the draft saved.
  With only an intro, the drop landed after it.

**Gaps between chapters** (added 2026-12-01; `RoughCutSourcePanel.vue`;
`sourceGaps`, `sourcePieces`, `addChapterWithGaps`, `removeChapterWithGaps`,
`addGapsBetweenUsed`, `removeGaps`, `isGapClip` in
`utils/roughCutTimeline.ts`):

- **Why:** editors sometimes want to keep the parts of a meeting between
  chapters, sometimes not. Decided with Edvin: a gap is its own clip, so it
  can be zoomed to, selected and deleted on its own.
- **Gaps:** the parts of the source outside every chapter, between two
  chapters or before the first / after the last. Overlapping chapters leave
  no gap. Gaps under a second (`MIN_GAP_SEC`, "short") are not listed;
  when added (Keep gaps) they are folded into the clip before them, or
  after them at the start (`foldShortGaps`), so the source with its gaps
  is whole: no sub-second clips, no jumps (`VX-406972` has three, 32
  frames in all).
- **The left panel** (`RoughCutSourcePanel`): "Source" with the source as a
  card (title, length, number of chapters, +), then a "Chapters" header
  like Intro / Outro (the arrow in front folds the section, then the
  count), a settings strip with one small switch, **Keep gaps**
  (`DesignSwitch` got `size="small"`), then the chapter list. The setting
  is kept out of the list so it doesn't read as a chapter.
  Rows are one line each: tick, title, the clips that hold it (a small
  "1, 3"), length ("0:48 / 1:48" when partly used).
- **Adding the source** (drag or +) puts it in as one clip per chapter,
  tagged with it, and with Keep gaps also one per gap; + says what it adds
  ("Add the 8 chapters and the gaps at the end of the cut"). Without
  chapters: one clip, and "This meeting has no chapters in Mediabanken".
- **Removed again: a "Use chapters" setting** (one clip instead of
  pieces, and hiding the list). The whole video as one clip plays the same
  as its chapters and gaps as clips, which are easier to edit, and hiding
  the list duplicated the arrow. If editors want one clip, a small menu on
  + can offer it.
- **Earlier versions** (a tick and an arrow on the source row, two-line
  rows, a big switch; then the settings as checkboxes in the list) were too
  busy or read as chapters, and were rebuilt.
- **Chapters stay tickable** (asked 2026-12-01): ticking is the quick way
  to build a cut in meeting order and shows how much of each chapter is
  used. Worth asking in the editor test; dragging a single chapter row to
  a spot on the timeline could come with Add clips.
- **Keep gaps** (on by default) acts on the cut. A gap is kept when every
  chapter next to it is used: both chapters for a gap between two, the
  first or last chapter for the gap before or after it. Switching it on
  adds those gaps, switching it off takes every gap out (splitting a clip
  that holds one); each is one undo step. While it is on, gaps are rows in
  the list (quieter, "Gap"), ticked on their own; ticking a chapter also
  adds the gaps next to it that are then kept, and unticking takes the
  gaps next to it out, also one ticked on its own (the switch's hint says
  so). While it is off, the gaps the cut uses are still rows (a draft made
  with it on, or by someone else), so they can be found and unticked.
  Screen readers hear a gap row as "Gap after Førsending" / "Gap before …". (At first the gaps at the start and end were never
  added; Edvin asked for them to be kept too.)
- Keep gaps and the arrow are remembered in the browser
  (`roughCut.keepGaps`, `roughCut.chaptersOpen`), not saved with the draft;
  by default Keep gaps is on and the chapters are open. (Changed in Add
  clips: Keep gaps is now per source and saved with the draft; only the
  meeting's arrow is still remembered in the browser.)
- The chapter list and the Intro / Outro lists scroll with the same thin
  scrollbar as the timeline (`scrollbar-minimal`).
- **On the timeline** a clip of the meeting outside every chapter is
  labelled "Gap", dashed and fainter; the chapter lane is empty above it.
- **Adding what is already in the cut** (decided 2026-12-01): when + or a
  drop would add parts of an item the cut already has, a dialog asks first
  ("Already in the cut … Add it again?", Cancel / Add; the button was
  "Add again" until the Mark in and out ticket); nothing changes until Add. First built as a toast with Undo; Edvin
  preferred asking first.
- Drag data is a list of clips (`application/x-rough-cut-clips`); the
  timeline emits `drop` and the page inserts, so + and drop share the
  duplicate check (`clipsOverlap`, tested: by time, so 25 and 50 fps
  compare; touching clips don't count).
- Checked in the browser on the sandbox (`VX-406972`, 8 chapters, 6 gaps of
  a second or more): + in chapters gave 8 clips, with Keep gaps 14; with
  two chapters ticked, switching Keep gaps on added the gap between them
  and off took it out; a second + opened the dialog, Cancel left the cut as
  it was, Add again added the copy.

Done in [Intro and outro lists](https://app.clickup.com/t/124kk1zfwu5)
(`components/rough-cut/RoughCutIntroOutro.vue`, `RoughCutAssetSearch.vue`,
`backend/cmd/server/roughcut_intro_outro.go`):

- **Lists:** one common Intro list and one Outro list in the tools DB,
  empty at the start, shared by everyone (`canManageIntroOutro`, true for
  everyone logged in). Sorted by title. A video can be in both lists, but in
  each only once. Title, frame rate and length are copied when it is added,
  so the panel shows without one Mediabanken lookup per entry. The panel
  reads the lists again whenever the tab is shown.
- **Adding:** "+" beside Intro / Outro opens a dialog with a VXID box
  (`RoughCutAssetSearch`; it takes a pasted Vault link too). It shows the
  item's title, length and FPS, and one Add button that adds it to the
  list whose "+" was clicked (changed after review: two buttons, "Add as
  intro / outro", were more than needed). Only items the editor
  can cut are accepted (not a cut, has video, 25/50 fps), checked again in
  the backend. Adding doesn't choose the video for the cut (decided for this
  ticket).
- **Choosing:** radio lists with "None", sorted by title in the reader's
  language. A choice made with the mouse gives focus back to the page, so
  ←/→ step frames again; from the keyboard the arrows move the choice, as in
  the Cut / Source switch. A radio no longer counts as a typing field
  (`isTypingTarget`), so S, Delete and ⌘Z work while one has focus. Locked,
  like the chapters, when the meeting can't be cut. Choosing is an undo step and saved
  like any edit: `useRoughCut` undo history now holds clips, intro and outro
  together (`setIntro` / `setOutro`). Intro and outro are always first and
  last: they are not clips, `buildProgram` places them (Phase 3).
- **Removing:** asks first (the lists are everyone's). Drafts that use the
  video keep it: the panel shows it as chosen, "Not in the list any more".
- **Continuing an old-editor cut** (decision 17, the surprise in Phase 2): a
  first clip that is a whole video from the Intro list becomes the intro, a
  last one that is a whole video from the Outro list the outro (a frame off
  at either end still counts, for rounding); at least one clip stays a
  clip. A trimmed intro stays an ordinary clip.
- Tests: Go (`roughcut_intro_outro_test.go`: add, refuse, duplicates,
  remove, drafts keep a removed video, intro/outro found when continuing a
  cut); vitest (`useRoughCut.spec.ts`: choosing as undo steps, saving,
  taking a remote draft's intro/outro).
- Checked in the browser on the sandbox (meeting `VX-406972`, test backend
  with its own database): the lists start empty; a .wav (`VX-406983`) is
  refused ("no video") with both Add buttons off; a pasted Vault link finds
  `VX-516952` (10:38, 50 fps), added to both lists, the second time with
  "Already in the Intro list" off; choosing it as intro and outro puts it
  first and last (12:18 → 22:56), ⌘Z / ⇧⌘Z undo and redo the choice;
  removing the outro entry kept it in the cut ("Not in the list any more");
  both survive a reload. Save to Mediabanken wrote `VX-519715` with the
  whole intro first and the whole outro last (1/50); continuing that cut
  from Mediabanken brought them back as intro and outro with the two
  meeting clips. Test item and relations deleted afterwards.
- **Fixed while checking:** the VXID box had no focus when the dialog
  opened (typing went nowhere); the remove confirmation squeezed the title,
  so it got its own line; and continuing a cut picked the intro/outro as
  the meeting when they were longer than the meeting's clips (the meeting
  is now chosen after they are taken out).

Done in [Only admins manage the intro and outro lists](https://app.clickup.com/t/124kk1zge92):

- `canManageIntroOutro` is now "tools admin" (`PermissionsForEmail(email).Admin`);
  `AddIntroOutro` and `RemoveIntroOutro` refuse everyone else with
  `PERMISSION_DENIED`, from any client. `ListIntroOutro` stays open and says
  `can_manage`.
- The panel shows "+" and the trash icons only with `can_manage`; others
  pick as before, and an empty list tells them a tools admin can add one.
  Rights lost while the editor is open: the next refused change says
  "Only tools admins can change the intro and outro lists", reloads the
  lists and hides the buttons.
- Tests: Go (`TestIntroOutroOnlyToolsAdmins`: admin can, non-admin and an
  unknown user can't add or remove, but can list and pick). The other
  intro/outro tests act as an admin (`actAsToolsAdmin`).
- `PermissionsForEmail` (shared by every tool) no longer panics on an
  entry without a `bmm` block, and keeps the parsed `permissions.json` until
  the file changes (modification time and size), so the check on every list
  doesn't read the file each time; callers get a copy. A write from the
  admin page forgets it at once, as an edit of the same size within the file
  system's time resolution would otherwise go unseen (`permissions_test.go`).
- Admins see their buttons at once: until the lists load, the panel uses
  what the app knows of the user (`usePermissions().isAdmin`), then the
  backend's `can_manage`. When the lists can't be loaded, the empty-list
  text is hidden (it told admins to ask an admin).
- Checked in the browser (test backend, `DEBUG_AUTH_EMAIL` set to a
  non-admin): as admin both "+" and the trash icons show; as non-admin none
  do, picking an intro saves, and `AddIntroOutro` / `RemoveIntroOutro` sent
  straight to the API answer `permission_denied` with the lists unchanged.
  The non-admin empty-list text was not seen in the browser (the test lists
  weren't empty).

Done in [Mark in and out in Source](https://app.clickup.com/t/124kk1zgdxa)
(`RoughCutPlayer.vue`, `utils/roughCutMarks.ts`, `addFromSource` in
`pages/rough-cut/[id].vue`). Frontend only.

- **Marks:** in Source, `I` marks the frame shown as the start and `O` as
  the end (that frame included, as in Premiere); `Alt+I`, `Alt+O`, `Alt+X`
  clear the start, the end, or both. A mark is the frame on screen: after
  a pause the Source time is read back from the video (the play loop only
  updates it while playing, so it could lag a frame). The Alt keys go by `event.code`
  (`KeyI`…): on a Mac Alt+I types "ˆ". Setting one mark past the other
  clears the other. Marks are whole frames of the item in Source, cleared
  when it changes (ready for Add clips), and not saved with the draft. I
  and O do nothing in Cut view (marking the cut would be lift/extract, not
  in v1), but `,` works in both: moving the playhead on the timeline
  switches the player to Cut (as in single-viewer editors: Final Cut,
  Resolve's single viewer), so "mark, click where it goes, press ," must
  work there.
- **Shown:** a band over the scrub bar (square ends where a mark is; one
  mark runs to the start or end), and under it one card for the part to
  add (rebuilt after review; the first version, a chip with "The whole
  video", two bracket icons and "At playhead / At end", was hard to read):
  grip, **In** and **Out** as Mediabanken timecode (`--:--:--:--` when not
  set, like the In/Out fields of editing apps; clicking one sets it to the
  frame shown), the length of what will be added (the whole video's when
  nothing is marked), then × (clear) or the hint "Press I and O to mark",
  and the two actions in the same card, **Insert at playhead** and **Add
  to end**, whose tooltips say what goes where ("Puts the marked part into
  the cut at the playhead, between two clips (,)"). The buttons have no
  icons (a download arrow and a plus read as something else); Insert at
  playhead shows its key, `,`, as a small key badge. Keeping the part and
  its actions in one card is what says *what* the buttons add.
- **Scrub bar knob:** dark on the dark panel before, hard to see.
  `DesignSlider` got a `prominent` prop (a thick accent ring around a dark
  gray centre, a bit larger on hover; a light centre was tried first); the
  player uses it. Other sliders (editorial,
  shorts, timeline zoom) keep the old knob.
- **Adding:** drag the card by its grip or its length (the rest of the card
  is buttons, so a press there is always a click) onto the timeline (the source card's drag type,
  so it lands between clips, never over one; while dragging, a small label
  with the part's start, end and length follows the pointer
  (`setDragImage`), not a picture of the whole card), `,` or **Insert at playhead**
  inserts it in the gap nearest the playhead (`gapAtTime`), **Add to end**
  adds it at the end. After an insert at the playhead the playhead moves to the
  end of the new clips, so the next `,` lands after them. All three go
  through `addClips`: the "Already in the cut" dialog, one undo step, the
  new clip selected. Where it goes and where the playhead ends up are
  `sourceInsertGap` / `playheadAfterInsert` in `utils/roughCutTimeline.ts`;
  the drag is `startClipsDrag` (shared with the source card), and the ⌘/⌥
  labels `useModifierLabels` (shared with the timeline).
- **What is added** (`markedClips`, decided for this ticket): without marks
  the whole video exactly as the source card adds it (a clip per chapter,
  and per gap with Keep gaps). With marks exactly the marked part, cut at
  the chapter edges and tagged with its chapter; the parts between
  chapters are always included, also with Keep gaps off (what was marked
  is what is added).
- **Not done:** a `.` key for Add to end (the ticket's "+" is the button; add
  if editors ask).
- Tests: vitest (`roughCutMarks.spec.ts`: setting and clearing, crossing
  marks, one frame, one mark only, within the item, 50 fps, the last
  frame, chapters with and without marks; `roughCutTimeline.spec.ts`:
  insert gap at the playhead over the intro, mid-clip and over the outro,
  at the end, into an empty cut, and the playhead after one or two clips).
- Checked in the browser on the sandbox (`VX-406972`, new draft, against
  the local dev backend): I/O set the marks and the band; `,` on an empty
  cut added the 0:30.01 part tagged Førsending; the same part again opened
  the dialog; a dropped chip (drag events sent from the page) landed
  before clip 1; At end added at the end; `,` with the playhead in clip 2
  inserted between clips 2 and 3 and moved the playhead after it; ⌘Z
  undid it; Alt+I / Alt+X cleared; I in Cut view did nothing. A real
  mouse drag and a 50 fps item were not tried in the browser (50 fps is
  in the unit tests).
- **Surprise:** an in mark on the frame the previous out mark included
  shares that frame, so the dialog asks; correct (the out frame is in the
  clip), but editors may trip on it. Ask in the editor test.

Done in [Add clips from other videos](https://app.clickup.com/t/124kk1zfwu4)
(`RoughCutSources.vue`, `RoughCutSourcePanel.vue` (one source),
`RoughCutThumbnail.vue`, `/rough-cut/thumbnail`, the `rough_cut_sources` table):

- **Sources panel** (decided with Edvin after a first version with a
  menu in the player's header, which hid the other video's chapters): the
  left panel is "Sources" with a "+" that finds a video by VXID
  (`RoughCutAssetSearch`, "Add"; refuses cuts, items without video and
  frame rates other than 25/50). Each source is a card and its own
  folding chapter list with gaps, exactly like the meeting's: the meeting
  first, then the videos added (in that order), then any other video the
  cut has clips from (not the intro or outro), so its chapters can always
  be found and unticked.
- **Saved with the draft:** `rough_cut_sources` (`rough_cut_id`,
  `position`, `vxid`, `keep_gaps`), sent as `sources` (`RoughCutSource`:
  VXID, Keep gaps) in `SaveRoughCut` and read back on `RoughCut` (not by
  `ListRoughCuts`). The meeting is always first (added, Keep gaps on, when
  missing); empty entries and repeats are dropped. Drafts are shared
  (decision 12), so a reload or a colleague sees the same panel. In
  `useRoughCut` `addSource` / `takeOutSource` are undo steps (below).
- **Ticking another video's chapter** uses the meeting's rule, per video:
  in that video's own order among its clips in the cut, else at the end.
  So the first chapters of a new video go at the end, in their own order
  when several are ticked, and a later one slots in between (checked:
  "Samvirk - Film" ticked first, then "Dugnads dag", which landed before
  it). Reorder by dragging on the timeline.
- **Showing it in Source:** clicking a card's title (the one playing has a
  ▶ and an accent border), or an unused chapter's title. Parts are then
  marked and added as in Mark in and out (I/O, `,`, Insert at playhead,
  Add to end, drag); marks clear when Source changes; the FPS badge warns
  when the rate differs from the cut's. The player's header shows the
  title of what plays. Adding a video shows it in Source and unfolds its
  chapters; otherwise only the meeting's start unfolded. Another video in
  Source starts paused: the browser drops the old file without a `pause`
  event, so the player stops itself (found by Edvin: the button stayed on
  "pause" while nothing played).
- **Taking a video out:** × on every card but the meeting's, and it
  always asks first ("Take “…” out of Sources?", saying whether its clips
  leave the cut too, and that undo brings it back; Cancel / Take out).
  Taking out removes the video and its clips as one undo step
  (`useRoughCut.takeOutSource`): ⌘Z brings both back, in their places.
  Source goes back to the meeting if it played there.
- **Videos stay in Sources:** a video the cut has clips from is put in the
  list (`listClipSources`, after every edit and undo) and stays there when
  its clips are deleted on the timeline: its + comes back. Only × takes it
  out. (Asked by Edvin; before, a video brought in only by its clips left
  the panel with its last clip, and × on a video without clips didn't ask
  and couldn't be undone.)
- **Undo and the Sources list:** adding a video and taking one out are
  undo steps, and every undo step holds the list, so undoing an earlier
  edit never drops a video added since: that adding is itself a step.
- **Hovering a source's box** highlights all its clips on the timeline
  (the chapter rows' highlight; a hovered or focused row inside the box
  narrows it to that chapter's clips). A selected clip shows both its
  ring and the highlight. Asked by Edvin; checked: hovering the second
  video's box lit its 11 clips and not the clip of the third video
  between them, and leaving cleared it.
- **+ only for videos not in the cut yet** (asked by Edvin): a card
  whose video already has clips in the cut has no +; dragging it still
  works, after the "Already in the cut" question. The + and × are round
  28 px icon buttons, close together.
- **Intro / Outro lists as boxes** (asked by Edvin; changes the Intro and
  outro lists ticket's radio rows): each entry is one box, the whole box
  is the choice (a radio underneath for the arrow keys and screen
  readers, no circle drawn). The chosen box has the accent border and
  background and a check over its thumbnail, now 112 px wide (was 56).
  "None" is a short text row with a check when chosen, and no picture
  ("No intro" / "No outro" was tried; Edvin preferred "None"). The trash icon (tools admins, on hover) sits
  over the box's top-right corner on its own background, so titles use
  the full width.
- **The In / Out card in Source, tidied** (asked by Edvin; changes the
  Mark in and out ticket's card): Insert at playhead and Add to end are
  round icon buttons, an arrow down onto a line (`arrow-bar-to-down`, in
  at the playhead) and an arrow right onto a line (`arrow-bar-to-right`,
  at the end); their names, keys ("Insert at playhead (,)") and what they
  add are in the tooltip and aria-label. "Press I and O to mark" is gone:
  each field has its key as a badge beside it (In … `I`, Out … `O`). The
  length is centred like the rest. A fuller redesign (mark buttons in the
  control row, the card drawn like a clip) was sketched and not built.
- **Main and other videos** (asked by Edvin): the meeting's card has a
  "Meeting" badge before its length, and the added videos are under an
  "Other videos" heading. No ▶ on the card any more: the accent border of
  the box alone shows what plays in Source.
- **What is saved:** the meeting and every video in the list, each with
  its Keep gaps (`panelVxids`), so a video brought in by its clips keeps
  its setting.
  `SaveRoughCut` refuses more than 50 sources or an entry that isn't
  VXID-shaped (`INVALID_ARGUMENT`; code review).
- **Source follows the list:** a video that leaves Sources some other way
  than × (undoing its adding, a draft saved elsewhere) leaves the Source
  player too, which goes back to the meeting (code review; before, Source
  kept playing it with no card marked).
- **Intro and outro are not sources:** a video chosen as intro or outro is
  not listed in Sources from its clips (decided in the code review).
- **Layout:** each source is one box: its card (grip, title, length and
  chapters, +, ×), then a divider and its
  Chapters drawer (the arrow folds it) with Keep gaps and the list. The
  box gets the accent border while the source plays in Source (asked by
  Edvin: the first version drew the card and the chapters apart, with
  Keep gaps at the top of the panel).
- **Keep gaps per source** (asked by Edvin; first it was one browser
  setting for all): each source's drawer has its own switch, saved with
  the draft (`keep_gaps`, on for a new source). It decides what + on that
  card and adding it from Source without marks put in, which gap rows its
  list shows, and whether ticking its chapters brings their gaps.
  Switching it adds the gaps between that source's used chapters or takes
  its gaps out; the switch and those clips are one undo step
  (`useRoughCut.setKeepGaps`, the setting is in the undo snapshot).
  The old browser setting `roughCut.keepGaps` is no longer used.
- **Timeline:** the chapter lane, "Gap" clips, chapter titles on clips
  and trim snapping work for every source (`sources: SourceChapters[]`
  instead of the meeting's chapters only).
- **Thumbnails** (`RoughCutThumbnail`, 16:9, a film icon while loading or
  when there is none) through `/rough-cut/thumbnail` (§4): on the found
  item in `RoughCutAssetSearch` (Add a video, intro/outro "+", Start from
  a video), and on every Intro / Outro row except "None" (it first had an
  empty dashed frame so titles lined up; removed after review, it read as
  a missing picture). The sandbox can't make one for some items
  (`VX-406972`: Vidispine answers 500), which then show the icon.
- **Start from a video** (drafts list) looks the item up first (title,
  thumbnail, length, FPS) and opens it with Open; a cut can be opened too
  (`allowCuts`: it continues it).
- Tests: Go (`TestRoughCutSources`: meeting first and added when missing,
  Keep gaps per source, empty / repeats dropped, replaced on save, not in
  the list; `TestRoughCutThumbnailAccess`); vitest (`useRoughCut.spec.ts`:
  adding a video and taking one out with its clips as undo steps, a video
  stays listed when its clips are deleted, videos with clips are saved but
  not the intro, Keep gaps per source with its clips as one undo step,
  taken from a draft saved elsewhere).
- Checked in the browser on the sandbox (meeting `VX-406972`, test
  backend with its own database): Add a video `VX-401634` (25 fps, 6
  chapters) showed it in Source with its chapters; ticking two of them
  out of order put them at the end in their own order, with the gap after
  the last chapter (Keep gaps); both lanes show; after a reload the panel
  had the same sources (added one folded); a video without clips got ×
  and removing it put Source back on the meeting. Marking and adding a
  part of another video (`VX-516952`, 50 fps) was checked in the first
  version (same player code). Keep gaps per source: switching the second
  video's off took out only its 5 gap clips (18 → 13 clips; the meeting's
  gaps stayed), ⌘Z / ⇧⌘Z undid and redid switch and clips together, and
  the setting was there after a reload.
- **Saved to Mediabanken with three videos** (checked 2026-12-02 on the
  sandbox, after the commit): a draft with 19 clips from the meeting
  (`VX-406972`, 8), a second video (`VX-401634`, 10) and a third
  (`VX-519623`, 1), the third also as whole intro and outro, saved from
  the dialog ("19 clips · from 3 videos") as `VX-519717`. The sequence had
  all 21 segments in order, every in/out the draft's 25 fps frame doubled
  to 1/50, back to back (48:51.64, the editor's 00:48:51:16); 16 audio
  tracks (the 2-channel video only on the first two); one link from each
  of the three videos to the cut (type `unknown`, `sequenceId`); and the
  cut was listed from all three (`ListMediabankenCuts`). Continued from
  Mediabanken (`ContinueMediabankenCut`, with the draft's link cleared in
  the test database so the sequence was really read): the same 19 clips
  and frames, the third video found again as intro and outro. Chapter tags
  don't come back (a sequence has none). Its Sources showed the meeting
  and the second video, not the third, which is the intro/outro (decided
  in the code review), although one ordinary clip is from it too. Item and
  its three relations deleted afterwards; the videos' relations are as
  before the test.
- **Found:** in a pane about 1024 px wide the app's top menu is wider than
  the window, so the page scrolls sideways a little (not the editor's).

### Phase 5 — Save, drafts, polish

Done in [Drafts](https://app.clickup.com/t/124kk1zfwu6):

- **Presence:** each open editor tab keeps a server stream
  (`WatchRoughCut`, `roughcut_watch.go`), like the editorial tool's
  `WatchEditorialSession`; both hubs are built on one `watchHub`
  (`watch_hub.go`). The stream is the presence: beside "Draft saved" the
  header shows "_Kari Nordmann_ is editing now" (or "Also open in another
  tab"), with the full sentence on hover ("…If you both make changes, the
  last save wins."). A banner took too much room. Names come from the email
  (`utils/people.ts`, shared with the editorial page). Presence lives in
  memory, so a server restart clears it until the tabs reconnect (they retry
  with backoff). A save is read once for all tabs that have the draft open.
- **Last save wins:** saves replace the whole draft, and every save (draft or
  Mediabanken) sends the draft to the other open tabs. A tab with nothing
  unsaved takes it at once (clips, intro, outro; undo history is cleared so
  undo can't quietly revert someone else's work) and shows "Updated with
  _name_'s changes"; the selected clip stays selected. A draft that arrives
  while this tab's own save is on its way, or during a drag on the timeline
  (the drag holds clip indexes), waits and is taken afterwards if it is still
  the newest. A tab with unsaved edits saves over it: it saves over the
  newest version it has heard of, and a save refused because another landed
  on the way is retried over that one. Without the stream, a refused save
  still shows the "reload" banner, as before.
- **Saved indicator** in the header: Saving… / Draft saved / Draft not saved,
  above "Saved to Mediabanken as …".
- **Drafts list** (`pages/rough-cut/index.vue`): every draft, newest first,
  with meeting, Mediabanken cut, who last edited it and when, and who has it
  open now (refreshed every 20 s while the tab is visible, and when it is
  shown again; only the newest answer is used); "Start from a video" takes a
  VXID to `open.vue`. `open.vue` shows who has a draft open too. Deleting
  came later, in Delete drafts (below).
- Tests: Go (`roughcut_watch_test.go`: presence, saves reaching other tabs,
  saving to Mediabanken, one entry per person, `updated_by`); vitest
  (`useRoughCut.spec.ts`: taking a remote draft, ignoring its own echo,
  last save wins, retry after a save landed meanwhile, recovering from stale,
  a draft that arrived during its own save or a drag, keeping the selection).
- Checked in the browser against the sandbox (`VX-516952`, test backend with
  its own database): two tabs on one draft show "also open in another tab";
  a save from outside (API) and a split in one tab reach the other idle tab
  (toast, undo cleared there, kept in the editing tab); deleting a clip in
  each tab at about the same time ends with the later save (version 4) in the
  database and in both tabs, no stale banner; leaving a tab clears the
  banner; the list and `open.vue` show "… is editing now" while the draft is
  open and not after; a closed draft reopens from the list with its clips.
  Presence of two *different* people is covered by the Go tests only (locally
  every request is the `DEBUG_AUTH_EMAIL` user).

Done in [Save to Mediabanken dialog](https://app.clickup.com/t/124kk1zfwu7)
(`components/rough-cut/RoughCutSaveDialog.vue`):

- **Save to Mediabanken** button in the editor header opens a summary: the
  title (editable, required; it is the draft's title, saved like an edit and
  shown in the header at once), length, frame rate, clips ("4 clips · from 1
  video"), intro and outro (title, or None), and what Save does ("replaces
  VX-… in Mediabanken" or "saves as a new item"; "Nothing is rendered yet").
- **Buttons:** never saved → one "Save to Mediabanken"; saved before → "Save"
  (the same item) and "Save as new". Enter saves.
- **Saving:** the draft is saved first (`useRoughCut.flush`: waits for a save
  on its way and saves edits made meanwhile, tries a failed save again), so the
  version sent to `SaveRoughCutToMediabanken` is the one with the user's last
  edits. Drafts from other tabs wait while it saves (`useRoughCut.hold`), so
  the draft written is this tab's with the title typed here (last save wins);
  one that lands during the request makes it fail as changed. The dialog
  can't be closed while saving (`DesignDialog` / `DesignSheet` got a
  `dismissable` prop: no Escape, outside click or close button). The
  editor's keyboard shortcuts ignore keys pressed inside a dialog
  (`isInDialog`, now part of `shortcutTarget`), so S, Delete or Space there
  can't edit or play the cut.
- **Refused saves:** a Save refused because the cut is someone else's
  (`PERMISSION_DENIED`, decision 21) or gone from Mediabanken (the
  `cut_gone` reason) leaves only Save as new, with the reason in the
  banner ("replaces VX-…" becomes "saves as a new item"). It is remembered
  for that cut while the editor is open, so the dialog opens that way next
  time instead of failing again. Any other `FAILED_PRECONDITION` (a clip past
  the end of its video, a frame rate) shows the server's message and keeps
  Save.
- The final frame rate is `renderFrameRate` in `utils/roughCutProgram.ts`
  (unit-tested), shown only once every item in the cut has loaded.
- **Frame rate** in the summary is the rate Export renders at, not the
  meeting's: Export (bcc-media-flows `MergeVideo`) trims each clip by seconds
  and joins them at the rate of the **longest** clip (the first on a tie; 50
  if it is over 40 fps, else 25), dropping or repeating frames in the others.
  VOD keeps that rate; playout (25i) and Isilon ProRes (50) set their own.
  With mixed rates the row adds "others converted". Worked out in the page
  (`renderRate`), from the rule in bcc-media-flows; not checked with a real
  render yet.
- **Can't save** (buttons disabled, with the reason): empty cut, the meeting
  can't be cut or loaded, the draft was changed elsewhere and this tab has no
  stream ("Reload first").
- **Warnings** (saving still works): intro/outro or a clip's item couldn't be
  loaded; clips with different frame rates (scope item 8), with the rate
  Export renders at and why ("…renders the cut at 50 fps, the rate of its
  longest clip (…), and converts the rest."). It doesn't mention the
  export formats' own rates (playout 25i, Isilon ProRes 50): those apply to
  every cut and are chosen in the Export action;
  someone else is editing the draft ("you save the cut as it is shown here").
- **Errors:** `ABORTED` → "the draft changed while saving, check and save
  again" (the stream brings the newer draft); `FAILED_PRECONDITION` (the cut
  was deleted in Mediabanken) → message, and only Save as new is offered.
- **Done:** "'_title_' is saved as VX-…", where the VXID is a button that
  copies it (copy icon beside it, a check for 2 s once copied; for everyone), a hint to use Export on the cut, and **Open in Vault**
  (`/vault/VX-…`, new tab; decided for this ticket) for users with the Vault
  permission. The header's "Saved to Mediabanken as VX-…" has a Vault icon
  link beside it.
- **Copyable VXIDs** (`RoughCutCopyVxid`): every VXID the editor shows
  (the meeting in the header, the saved cut in the header, in "Save replaces
  the cut VX-…" and in the confirmation) copies itself on click, with the
  same copy → check icon.
  Vault shows a cut as an empty file (no video, size or length), the same as
  the old editor's `VX-519568`: a sequence has no video until it is exported.
- Tests: vitest (`useRoughCut.spec.ts`: title saved without an undo step,
  flush waits for an in-flight save, retries, reports failed and stale).
- Checked in the browser on the sandbox (`VX-519332` draft with intro, 4
  clips and outro, 25 fps meeting + 50 fps intro/outro): the summary and the
  frame-rate warning; rename + first save created `VX-519712` (header and tab
  title updated); Save wrote the same item; Save as new created `VX-519713`
  and the draft moved to it; Vault showed the cut with the new title; after
  deleting the items, Save showed the "no longer in Mediabanken" message with
  only Save as new. Test items and their relations deleted afterwards. The
  empty-cut and `ABORTED` messages were not triggered in the browser.

Done in [Delete drafts](https://app.clickup.com/t/124kk1zgeax) (decision 20):

- **Drafts list:** a trash button on the drafts the user may delete
  (`can_delete`). It refreshes the list first, then asks: the draft's name;
  "_name_ is editing this draft now. Their changes will be lost." when
  someone has it open; "The cut VX-… stays in Mediabanken. You can continue
  it from there later, as a new draft." or, never saved, "…its clips will be
  gone". The dialog shows the draft as the list has it, so the 20 s refresh
  keeps "is editing now" current while it is open. A draft already gone
  counts as deleted. Not offered in `open.vue`.
- **Backend** (`roughcut_delete.go`): `DeleteRoughCut` takes the per-draft
  save lock (not in the middle of a save to Mediabanken), deletes the row
  (clips and sources cascade) and logs it, with the `pending_vxid` if there
  is one: that empty item stays in Mediabanken, like everything there.
  `ListRoughCuts` looks the caller's permissions up once (`roughCutDeleter`).
  `ContinueMediabankenCut` passes over a draft deleted between finding and
  reading it, so a Continue at that moment makes a new draft instead of
  failing.
- **Open tabs:** the hub remembers who deleted the draft (in memory) and
  wakes its watchers; finding the draft gone, each sends `RoughCutEvent`
  `deleted` + `deleted_by` and ends the stream. A tab reconnecting later gets
  the same event, or `NOT_FOUND` after a server restart, which the editor also
  takes as deleted. A save that finds the draft gone does too.
- **Editor:** `useRoughCut.markDeleted` makes the cut `readOnly`: no more
  saves, every edit the editor is given is refused in one place (`edit`
  wrapper), drafts from the stream are ignored, and leaving doesn't ask
  about unsaved changes. The page passes `readOnly` to every panel, so the
  controls are disabled, not just ignored: the timeline (`readonly`: no
  split, delete, trim handles, drag or drop; a click only moves the
  playhead), Sources, intro/outro and the player's add buttons. A banner
  says "_name_ deleted this draft. Changes made here aren't saved." with
  Back to drafts; Save to Mediabanken is disabled and the draft status is
  hidden. An open Save dialog stays open: it may show a save that went
  through just before (the delete waits for it), else it says the draft
  can't be saved any more. The cut stays on screen and can be played.
- Tests: Go (`roughcut_delete_test.go`: creator, other user, admin, email
  case, cascade, Mediabanken untouched, a later save gets `NOT_FOUND`, open
  and reconnecting tabs told who deleted it, a tab finding the draft gone
  without knowing who, a delete waiting for a save to Mediabanken,
  continuing the saved cut makes a new draft); vitest (`useRoughCut.spec.ts`: nothing saved or edited after
  `markDeleted`, a save answered `NOT_FOUND` marks it deleted).
- Checked in the browser on the sandbox (test backend with a copy of the
  database): deleting the saved draft of `VX-519716` while it was open in
  another tab showed "Edvin Covaci is editing…" in the confirmation, removed
  the row, and put the banner in the other tab, where Delete and S then
  changed nothing; `open.vue?id=VX-519716` continued the cut into a new draft
  that saves to it (8 clips; intro not detected, as before). An unsaved
  draft's confirmation says its clips will be gone. As a user who isn't a
  tools admin and started none of the drafts, the list showed no trash
  buttons. The admin case is covered by the Go tests only. After the code
  review: a draft deleted with its Save dialog open kept the dialog, with
  "can't be saved any more" and the button disabled; split, delete, undo,
  trim handles, chapter ticks and the intro/outro choice were disabled; a
  confirmation left open picked up "is editing now" at the next refresh.

Done in [Resizable panels](https://app.clickup.com/t/124kk1zgdxd)
(`components/rough-cut/RoughCutPanels.vue`, `RoughCutFoldedStrip.vue`,
`composables/useRoughCutLayout.ts`). Frontend only:

- **Dividers:** the three lines between the panels (Sources | player,
  player | Intro/Outro, the top row | timeline) can be dragged. Built on
  `@zag-js/splitter` (already used by the transcription editor), two
  splitters nested. The panels are rounded cards (12 px corners) with 4 px
  between them and around them (asked by Edvin, after trying 12 px gaps,
  6 px gaps and square panels edge to edge). A divider is that 4 px gap
  with a small grip in the middle (2 × 32 px): the grip turns grey on hover
  and takes the accent colour while dragged or focused from the keyboard
  (a highlighted gap or line was too much, said Edvin). The gap can be
  grabbed 4 px into each panel (`::before`, above the panels). The resize cursor comes from
  the library. The library focuses a divider on pointer down and the
  browser then shows the keyboard focus ring; the ring (and the grip's
  accent) stay off for a divider focused by the pointer until a key is
  pressed, so click then arrow keys still works (code review: blurring it
  after a drag lost that). Arrow
  keys move a focused divider (Shift for bigger steps), Enter folds or
  opens the side panel next to it, and a double-click puts that panel back
  to its default size (without selecting the text next to it). The player
  ignores ←/→ while a divider has focus (`[role=separator]` in its shortcut
  check), so the arrows don't also step a frame.
- **Spacing** (asked by Edvin, for a taller preview): 4 px between and
  around the panels (was 12), 10 px padding inside a panel (6 px above its
  header; was 16), 8 px between the player's rows (was 12).
- **Thinner header bars** (asked by Edvin): the icon buttons in the panel
  headers and the timeline toolbar are `DesignButton size="xsmall"` (23 px
  high, was 27), and Cut / Source is `DesignSegmentGroup size="small"`
  (24 px, was 36). Both sizes are new; other pages keep theirs.
- **Player controls on one row** (asked by Edvin): speed is a small
  dropdown ("1×", opens upwards) instead of four buttons, without the
  "Speed" label (the name is its screen-reader label and tooltip).
  `DesignSelect` got `size="small"` and `ariaLabel` for it. The player's
  Space and arrow shortcuts leave the dropdown alone. The row fits from
  about 640 px of player width (a window of about 1220 px with the default
  side panels) and wraps below that.
- **Smallest sizes:** Sources 14rem, player 20rem, Intro/Outro 13rem, top row
  16rem, timeline 10rem. The timeline doesn't fold.
- **Folding:** Sources and Intro/Outro have a fold button in their header
  (Intro/Outro got a heading for it, "Intro and outro"), and dragging one
  below its smallest size folds it too. A folded panel is a 40 px strip with
  an icon and its name written downwards; clicking it opens the panel at the
  width it had (not at its smallest). The folded panel stays mounted
  (`v-show`), so its state (open chapter drawers, the intro/outro list) is
  kept.
- **Remembered:** `roughCut.layout` in the browser: the widths of Sources and
  Intro/Outro, the timeline height (in pixels) and which side panels are
  folded. The same for every draft. A folded panel keeps its open width. The
  side panels and the timeline keep their size in pixels when the window
  changes (`preserve-pixel-size`); the player takes the rest. A stored value
  that isn't valid falls back to the default, field by field. The defaults
  are the fixed layout's sizes (288, 256, 240 px).
- **Narrow screens** (under 48rem): the same panels are stacked with CSS
  (`max-md:`, overriding the library's inline sizes), 4 px apart, with no
  dividers and no folding; the page scrolls. One component for both, so
  crossing the breakpoint doesn't remount the player (playback, loaded
  videos) or the lists (code review: two layouts remounted everything).
- **Cursors:** the track of every `DesignSlider` (the player's scrubber,
  the timeline zoom) shows a pointer, since a click there moves the thumb;
  it had the plain arrow. Buttons, labels, clips (grab), trim handles and
  the ruler already had the right one.
- **Surprises** (`@zag-js/splitter` 1.42): it sets a panel's smallest size
  as an inline `min-width`, so a folded panel needs `!min-w-0` or it stays
  at its minimum. Its own Enter only folds the panel before the divider
  (never Intro/Outro), from the layout it started with, and then doesn't
  report the fold; so the editor handles Enter itself (`trigger()` in
  `RoughCutPanels`). When a row changes size but not width (dragging the
  timeline divider changes the top row's height), it goes back to its
  `defaultSize`, which brought back the widths the editor opened with, also
  for a folded panel (found by Edvin); so `defaultSize` follows the
  layout. It is updated when a resize ends, not as the layout changes:
  folding or opening by drag changes the layout mid-drag, and the panel
  then snapped to its remembered width under the pointer (code review).
  The library's fold/open callbacks only fire relative to sizes it has
  reported itself, so a panel that starts folded and is dragged open was
  never reported; folded or not is read from its sizes
  (`isPanelCollapsed`). Only a drag or the arrow keys change the
  remembered sizes: it also reports the end of a resize for sizes the
  editor sets (folding, a reset), clamped to fit a small window, and
  storing those shrank the remembered widths for good (code review). A
  double-click on a divider would select the word next to it; the reset
  clears the selection (cancelling `mousedown` didn't work: the library
  cancels `pointerdown`, so `mousedown` never fires). Sizes are percentages of the whole row, dividers
  included, so a restored panel can be a few pixels off what was stored;
  it doesn't drift.
- Checked in the browser (draft "Chapters test (local)", 1440×900): drag
  each divider, fold by button, by dragging past the minimum and by Enter,
  open from the strip at the stored width (also after a reload), double-click
  reset, arrow keys on a divider (playhead unchanged), the layout back after
  a reload, defaults matching the old layout, and the stacked layout at
  700 px wide with no sideways scroll.

Done in the **code review of `feat/rce`** (2026-12-02, branch
`rce/review-fixes`):

- **Saving over a cut** (decision 21, `mayOverwrite`, `saved_here`): before,
  anyone could continue any sequence and overwrite it as the service
  account. The Save dialog handles the refusal (see above).
- **Draft checks** (`validateDraft`): at most 2000 clips; clip, intro, outro
  and source VXIDs must be VXIDs. `CreateRoughCut`, `GetRoughCutAsset` and
  `ContinueMediabankenCut` refuse a malformed VXID (`checkVXID`), and
  `open.vue` upper-cases `?id=`, so a draft whose autosave would refuse its
  own meeting can't be made.
- **Watching drafts** (`roughCutHub.current`): the draft is read without the
  hub's lock (a slow read no longer holds up other drafts' tabs or a save's
  `changed()`), the tabs one save wakes share one read (singleflight by draft
  and generation, not cut short when one tab closes), and a read overtaken by
  a change is sent but not cached.
- **Opening a meeting** (`ListMediabankenCuts`): reads only the drafts saved
  to the listed cuts (`ListRoughCutsSavedTo`) instead of every draft.
- **Player** (`cue`): a cue that a newer one replaced while it waited for
  the video's metadata no longer seeks the element.
- **Permissions:** the cache is forgotten when the admin page writes the file
  (see Phase 4).
- **Kept as decided:** `/rough-cut/preview` and `/rough-cut/thumbnail` stay
  open to everyone logged in (decision 19); requiring Vault there would block
  the editor itself.
- **One migration:** the RCE's five migrations were squashed into
  `00005_rough_cuts.sql`, now `00008_rough_cuts.sql` (see §4, Database). Checked: a fresh database and
  Edvin's development database brought in line have the same tables,
  columns, indexes, foreign keys and goose versions (0–5); the latter opens
  without running anything and keeps its drafts. The sqlc output is
  unchanged. Branches from before the squash (`feat/rce`, `rce/*`) would try
  to run 00006 again on such a database and fail; run the editor from
  `rce/review-fixes` or later.
- Tests: Go (`TestSaveOverSomeoneElsesCut`, `TestSaveOverTheDraftsOwnCut`,
  the `cut_gone` reason on and only on a deleted cut, draft and VXID
  validation, `TestRoughCutHubReadOvertakenByChange`,
  `TestRoughCutHubSharesConcurrentReads`, `TestPermissionsWriteForgetsCache`);
  the `saved_here` fill-in was checked on a database with drafts. Not checked in the browser yet: the Save dialog's refusals and the
  player change.

Done in the **DRY pass over `feat/rce`** (2026-12-02, branch `rce/dry`): code
written twice, often by two tickets, now lives once. Where the copies had
drifted apart, the merge fixed a bug (marked "fix").

- **Backend**
  - One Vidispine client, `vidispineREST` (`vidispine_rest.go`), for the
    editorial tool's metadata and the RCE's reading and writing of cuts,
    with one request helper (`do`) that turns a 404 into `errItemNotFound`
    and keeps the start of Vidispine's answer in errors. It replaces three
    clients built with the same settings.
  - Fix: a meeting's title is its item-level `title`, not a chapter's
    (`parseItemInfo`; the terse metadata lists chapter titles too).
  - One source check, `readSource` (shapes, then 25/50 fps), for saving,
    looking up an asset and the intro/outro lists; the "only 25 and 50 fps"
    message is `frameRateError`'s alone.
  - One VXID check, `vxidErr` / `checkVXID`; `ListMediabankenCuts` and
    `AddIntroOutro` now use it too.
  - Fix: chapters are measured from the start timecode in exact time
    (`framesBetween`), so a start between frames no longer puts a chapter
    that begins at the start on frame 1.
  - One `cantemoUsername` for RunAs and for who may save over a cut; one
    `vxidPreviewHandler` for `/vault/preview` and `/rough-cut/preview`.
  - `ContinueMediabankenCut` finds the draft with `ListRoughCutsSavedTo`
    (`GetRoughCutBySavedVxid` is gone); the cut list uses `errgroup`.
  - Removed: "Mediabanken is not configured" checks and nil-hub guards
    that could never trigger, and `mkseq.py` / `placeholder-metadata.xml`
    (the integration test saves a cut with the editor's own code; README
    updated).
  - Tests: `usePermissionsFile` (seven copies; `actAs` no longer leaks its
    file into later tests), one `testVideos` table for both fakes,
    `sandboxRoughCutAPI` for the integration tests.
- **Frontend**
  - Fix: one rule for where a trim edge may go (`trimLimits`), for the drag
    and the edit; a source now shorter than a clip's in point no longer
    stores a clip that ends before it starts.
  - Fix: clips are compared with chapters through one rounding
    (`clipFrames`), so a chapter's checkbox and its clip numbers agree for
    clips at another frame rate.
  - Fix: one `shortcutTarget` for the player, the timeline and the video
    controls; I, O, S, Delete and ⌘Z no longer act while the speed list is
    open.
  - `useRoughCutAssets`: the meeting and every other video in one store
    (fix: an intro or outro is looked up the same way as the meeting).
  - `useRoughCutMessages`: "VX-… isn't in Mediabanken", "…: server reason"
    and "can't be cut" texts; `firstVXID` (`utils/vxids.ts`) reads a VXID
    from text or a link, for the search and `open.vue`.
  - `RoughCutAddVideoDialog` (Sources, intro/outro), `RoughCutConfirmDialog`
    with `usePendingDialog` (add again, take out), `RoughCutDraftRow`
    (drafts list and `open.vue`; fix: `open.vue` showed emails).
  - Removed: `clipsFrames`, an unused `save` export, five i18n keys that
    repeated others word for word; spec helpers in `test/helpers/roughCut.ts`.
- Checked: Go tests (and `vet -tags integration`), typecheck, 389 vitest
  tests, Prettier; in the browser against the running backend (read only):
  the drafts list, `open.vue?id=vx-…`, the editor with its intro, and the
  "Add a video" dialog.
- Kept apart on purpose: the editorial and RCE watch loops, error mappers
  and metadata XML types (shared with the editorial tool; later).

Done after the **third code review** (2026-12-02, branch `rce/review-3-fixes`):

- The intro/outro lists refuse a video with its exact frame rate (29.97,
  not 30), as saving does: `lookupAsset` also returns why a video can't be
  cut.
- Vidispine's answer in an error is cut on a character boundary
  (`trimAnswer`), so it never ends in half an "ø".
- A background lookup that fails after the video was found by the search
  no longer marks it as failed (`useRoughCutAssets`).
- `open.vue?id=` with no VXID in it says it isn't a VXID, not "no video".
- A video taken out of Sources forgets its Keep gaps; added again, it starts
  with it on (undo brings the old setting back with the video).
- **Editor header in one row** (asked by Edvin: cleaner and lower): about
  41 px instead of 76. The draft's title (17 px), the meeting's VXID (copy)
  and "From _meeting_" only when the draft is called something else; then
  "25 fps · length · 8 clips" in one muted line (no badge); then presence,
  the draft's state and where it is in Mediabanken ("Not in Mediabanken
  yet", or the saved cut's VXID with the Vault link), with the long
  sentences on hover; then Save to Mediabanken. Narrower than 1280 px the
  three states show as icons (text on hover; a draft that didn't save still
  says so), so the title keeps its room; on a phone the row wraps. Checked
  in the browser at 1440, 1280, 980 and 375 px: one row from 980 up, the
  title whole, nothing overlapping.
- Header fixes after the **fourth code review** (branch `rce/header-fixes`):
  the saved cut's VXID now really hides below 1280 px (a `hidden` on the
  copy button lost to its own `inline-flex`; it is wrapped instead); the
  draft and Mediabanken states keep their text for screen readers
  (`sr-only`, not `hidden`, so the draft state's live region still says
  "Saving…" / "Draft saved"); saved and not saved have their own icons (an
  archive in the success colour, an archive crossed out); and their text is
  a focusable tooltip, as presence already was, so it shows on keyboard
  focus too, not only on mouse hover. Checked in the browser at 705 and
  1440 px, with Tab to each icon.

Still to do in Phase 5:

- Test with real editors on a real meeting (save, then the existing Export
  action); fix timeline UX.

## 6. Testing

- **Go:** unit tests for time maths and sequence building; handler tests with a
  fake `MediaSource` (pattern: `editorial_test.go`).
- **Frontend:** vitest for `roughCutTime`, `roughCutProgram`, `roughCutTimeline` (split, trim,
  reorder, insert, drag data, gap position, chapter spans, snap, gaps between chapters) and `useRoughCut` (undo/redo, saving) (**done**).
- **End to end (manual):** cut a real meeting, save, run Export, compare the rendered file
  to the timeline.

## 7. Risks

| Risk | Mitigation |
|---|---|
| Proxies don't play or seek in the browser | Phase 0 spike; if needed, trigger `TranscodePreviewVX` (already used by the tools) |
| Sequence write or export behaves differently than expected | Phase 0 test export before any UI work |
| Frame accuracy | Integer samples + timebase everywhere; preview is approximate, cut list is exact |
| Drop-frame / mixed frame rates | One timebase for the whole saved cut; 25 + 50 fps at 1/50 verified in Cantemo and the pipeline (§9). v1 supports 25 and 50 fps sources only (§8, Known limits) |
| Deleting a cut leaves dangling links | Sandbox test: `DELETE /item/{seq}` removed the item but the source → sequence relation stayed on the meeting; Cantemo's recycle-bin delete sat PENDING. If the editor ever deletes cuts, also delete relations whose target is the cut |
| Timeline UX takes iteration | Keep timeline maths pure and tested so UI changes are cheap; test with users in Phase 5 |

## 8. Still open

Nothing blocks Phase 1.

### Player lab (spike, 2026-12-09)

Goal: frame-exact playback, forward up to 32× and fast reverse with an
open-source player. `<video>` can't do this: Chrome caps the rate at 16× and
refuses negative rates. Two throwaway pages compared options on the real
proxy or a local file (both deleted after the spike):

- **A**, Omakase Player (Apache-2.0, HTML5 video + MSE): native rates up to
  16×, 32× and reverse emulated with one seek at a time. It felt the most
  promising, but that came from the shuttle code on a plain `<video>`, not
  from Omakase. Pre-buffering frames with hidden `<video>` elements was tried
  and made it worse. Omakase 1.x also needs a git dependency, which pnpm's
  `blockExoticSubdeps` refuses.
- **B**, WebCodecs + Mediabunny (MPL-2.0): a canvas player with exact frames,
  keyframes only above 4×, and reverse from decoded GOPs shown backwards.
  Not pursued.

**Result (2026-12-09):** the shuttle from A went into `RoughCutPlayer`, in
Source and Cut. L plays forward and J backward; another press the same way
doubles the speed (up to 32×), the other key starts at 1× its way, K stops.
Up to 16× forward plays natively. Faster, and backward, seek along with the
clock, one seek at a time, with no sound. Space still plays at the speed
list's speed. While shuttling, the speed list shows the shuttle speed with
nothing picked, so picking any speed ends the shuttle. Reviewed with Codex
(script-level tests of the component with stubbed media); the races it found
(a pause, scrub or cut edit during a pending cue or play(), seeks of an old
run, held keys, J at the start) are fixed. In Cut at native high speed a clip can overrun its
out point by a few frames before the switch (the switch is checked once per
animation frame).

**Known limits (v1)**

- **Only 25 and 50 fps sources.** Both convert exactly to the cut's 1/50
  timebase. A 29.97 fps (`1001/30000`) frame is not a whole 1/50 sample, and
  `SeqToClips` ignores the timebase numerator, so such clips can't be saved
  correctly yet. The editor refuses a source with another frame rate, with a
  clear message. If 29.97 material is needed later: save the cut at a common
  timebase with numerator 1 (e.g. 1/30000 fits 25, 50 and 29.97 exactly) and
  test it in Cantemo and Export first.

**Moved to later tickets**

- A real Export render of a tools-saved cut: the sandbox has no bcc-media-flows
  worker, so this is done in
  [Test with editors on a real meeting](https://app.clickup.com/t/124kk1zfwu8)
  (the export data step is already checked, §9).

**To ask in the editor test**
([Test with editors on a real meeting](https://app.clickup.com/t/124kk1zfwu8))

- **An Export button in the save confirmation.** After Save to Mediabanken
  the next step is always the Export action on the cut (decision 14), but
  the confirmation only offers Open in Vault and Copy VXID, so editors go
  through Vault (or Mediabanken) to start it. Ask whether they want an
  **Export** button there that opens `/export/?id=VX-…` (for users with the
  Export permission). Left out of v1 to keep the current flow.

- **Trimming the intro or outro.** In v1 they are whole videos, locked on
  the timeline (decision 5); the draft stores only their VXIDs and saving
  adds them whole. Check whether editors need to shorten them (e.g. black or
  silence at the end of an outro). If so, store an in/out point on the
  intro/outro **list entry**, set once by whoever manages the list, not per
  cut, so every cut using it stays the same. Until then: choose "None" and
  add the video as an ordinary clip (Add clips), or add a prepared shorter
  version to the list.

## 9. Sandbox findings (Phase 0)

Tested on 2026-11-23 and 2026-11-25 on the sandbox. Helper scripts:
`backend/scripts/rce/`.

**Environment**

- Sandbox: `c6.lan.bcc.media`, Cantemo 6.2.1. Vidispine at
  `http://c6.lan.bcc.media:8080/API`; Cantemo over http (self-signed cert).
  Credentials come from `backend/.env` (`VIDISPINE_*`, `CANTEMO_*`).
- No production access. Production (`vault.bcc.media`) still runs Cantemo 5
  with the old editor.
- Docs: Vidispine 5.7 reference pages under `apidoc.vidispine.com/5.7/ref/…`
  (the non-`ref` pages return 403). Cantemo API schema: `/APIdoc/schema/`
  (YAML; `?format=openapi-json` is 404).

**Old editor's sequence** (`VX-519568`, fixture
`backend/testdata/roughcut/sequence-VX-519568.xml`)

- 9 tracks: 1 video track (`sourceTrack` 1) and 8 audio tracks
  (`<audio>true</audio>`, `sourceTrack` 1–8, one per source channel), all with
  the same segments. Timebase 1/50.
- Each segment: `item` (VXID), `sourceTrack`, `in`/`out` (position in the cut)
  and `sourceIn`/`sourceOut` (position in the source), all
  `samples` + `timeBase`. The pipeline (`SeqToClips`) uses only the video track.
- Item metadata: group `Sequence`, title; type, creator and date are automatic.

**Saving a cut** (what `WriteSequence` must do)

1. Create the item: `POST /import/placeholder?container=1` with a
   `MetadataDocument` (group `Sequence`, field `title`). Without
   `container=1` Vidispine returns 400 "A shape must have at least one
   component". The empty shape disappears once the sequence is written.
2. Write the cut: `PUT /item/{id}/sequence/vidispine` with the
   `SequenceDocument`. Returns the sequence id. Write audio tracks like the old
   editor: **one per source audio channel** (`VX-516952` has 4 stereo
   components = 8 tracks; meetings such as `VX-519332` have 16 mono = 16
   tracks). With mixed sources, a clip with fewer channels is left out of the
   higher tracks; Vidispine accepts the gaps.
   - **Write every timepoint in one timebase.** Vidispine stores a timebase per
     timepoint, and the export pipeline honours it, but **Cantemo does not**: it
     reads every `sourceIn`/`sourceOut` in the cut's timebase. A 25 fps meeting
     clip written as `sourceIn 7500@25` (5:00) in a cut at 1/50 showed in
     Cantemo at 2:30 with half its length. Written fully at 1/25 or fully at
     1/50, Cantemo and the pipeline agree. A 50 fps intro + 25 fps meeting at
     1/50 for everything is correct in both (`VX-519696`). Cantemo's
     `GET /API/v2/items/{id}/sequence/items/` shows how it reads a cut.
   - The cut item gets no `durationSeconds` and no preview shape (the old
     editor's cut has none either).
3. **Save** = another PUT on the same item: replaces the sequence in place
   (same sequence id, `__sequence_size` stays 1).
4. **Save as new** = steps 1–2 on a new item.
5. Cantemo then lists it as `item_type: sequence`, type "Sequence", the same as
   `VX-519568`.

Don't use Cantemo `POST /API/v2/items/` to create the item: it fails with
"Could not find group." for every group tried.

**Links to the videos used**

- Writing the sequence makes Vidispine create a relation from each source item
  to the cut (type `unknown`, value `sequenceId`). They stay in sync on
  replace: clips added or removed add or remove links. Nothing extra to do.
- Don't add relations by hand: manual Vidispine relations break the Cantemo
  display (comment in bcc-media-flows `vsapi/relations.go`), and Cantemo's
  `AddRelation` uses `portal_metadata_cascade`, which copies metadata.

**Creator** (decision 16)

- A cut written with the service account shows creator `vsapiuser`.
- **`RunAs: <username>` works** with the service account: the placeholder
  created with it has `user` = that person, and Cantemo shows their full name
  as creator, like the old editor's cut (`VX-519568`, by its author). Later
  writes without RunAs keep the creator.
- Usernames are not emails (`edvin.covaci`, `jannahaugen`, …), and Vidispine
  users carry no email. Cantemo does: `GET /API/v2/users/?search=<email>&search_fields=email`
  returned exactly the right user. On the sandbox 95 of 169 users have an
  email, and 2 emails are on two users, so only use an exact single match.
- RunAs with an unknown user: `401` "User … does not exist". Fall back to the
  service account and `saved_by` in the tools DB.
- Not tested: RunAs as a user who cannot read a source item.
- Cantemo 6 answers the user search as `{"users": [...], "total": n}`; each
  user has `username` and `email` (checked 2026-11-27).

**How saving works in the backend** (`SaveRoughCutToMediabanken`)

- Frame rate, length and audio channels of every source come from its
  `original` shape (the one Export renders from): `realBaseFrameRate` (or the
  video `timeBase`), the video `duration`, and the sum of `channelCount` over
  the audio components. Intro and outro are added whole.
- A new item is recorded as `pending_vxid` as soon as it is created. If
  writing the sequence fails, the draft keeps pointing at its last good cut,
  and the next new save (first Save or Save as new) writes into the pending
  item rather than leaving another empty one behind.
- RunAs refused with 401 (unknown user) or 403 (may not create items) falls
  back to the service account.
- Save on a cut that was deleted in Mediabanken fails with
  `FAILED_PRECONDITION` ("use Save as new") and the reason `cut_gone`.
- Save over an existing cut first checks who may (`mayOverwrite`, decision
  21): the draft's own cut (`saved_here`), a tools admin, or the cut's
  creator in Mediabanken (its `user`, matched by the caller's Cantemo
  username). Nothing is written when it is refused.
- One save per draft at a time (a lock per draft), so a double click can't
  create two items.

**Playback** (Phase 0 item 1)

- Meeting `VX-519332` (1:52:50, 1.4 GB proxy) through the existing
  `/vault/preview?vxid=…` proxy: `206` with `Content-Range`, `video/mp4`,
  H.264 1280×720 + AAC. In the browser it plays, seeks to 10/50/95 % and
  plays on, and `playbackRate = 2` works.
- The `moov` index is **at the end** of the file (5.7 MB), so the browser
  needs extra range requests before it can start: about 11 s to metadata.
- Each seek took 3–4 s. Almost all of it is `cantemo.GetPreviewUrl`, which
  fetches the item's Cantemo metadata (~2 s) on **every** range request; the
  file itself answers in ~0.12 s. The preview URL is stable between lookups
  and has no token in it, so the shared proxy can cache it per VXID (§4).

**Export** (dry run, `backend/scripts/rce/exportcheck`)

- Runs bcc-media-flows `GetDataForExport` (the first step of `VXExport`)
  against the sandbox, without a workflow. On both test cuts it found the
  sequence (`__sequence_size` = 1), and listed the right clips with source
  and cut times, including the mixed 50 / 25 fps cut, the original `.mxf` /
  `.mov` paths on Isilon, and audio per language.
- The cut has no `languages_to_export` (portal_mf326592) or export audio
  source (portal_mf452504), so the Export form starts with no languages and
  the pipeline picks no audio unless languages are chosen. The old editor's
  cut has `nor` / `embedded`, but its sources have none, so those were most
  likely saved by an Export run (`persistSelections`), not by the editor.
  Same behaviour as v5; copying them from the meeting on save is optional.
- The resolutions offered come from the **first** clip's source, so with an
  intro the intro decides them.
- A real render needs a flows worker that can reach the sandbox Vidispine
  and Isilon; there is none locally (§8).

**Deleting** (test cleanup only; the editor does not delete cuts in v1)

- Cantemo `DELETE /API/v2/items/?selected_objects=VX-…` (recycle bin) returns
  a task that stayed `PENDING` on the sandbox; the item was not removed.
- Vidispine `DELETE /item/{id}` removes the item permanently, but **leaves the
  relation** on the source items. Remove it with `DELETE /relation/{id}`.

**Playback in Mediabanken**

- The sandbox Cantemo 6 item page shows a scissors icon instead of a player
  for **every** sequence: our cuts and the old editor's `VX-519568` alike. So
  playback can't be checked on the sandbox, and it isn't caused by how we
  save. No sequence has a preview shape; Cantemo 6 can render one
  (`/API/v2/items/{id}/sequence/render/` lists shape tags such as `lowres`).
- Cantemo reads our cuts' clip list the same way as the old editor's (once
  timepoints use one timebase, above).
- **Cantemo 5 doesn't play sequences either** (confirmed 2026-11-26): only
  its rough cut editor plays them; the item page itself does not. So in v5,
  watching a saved cut means opening it in the editor, and our editor does
  the same ("Continue", decision 17). "Plays in Mediabanken" is not a
  requirement; the Program player in our editor is where a cut is watched.

**Not tested yet:** a real `VXExport` render of a tools-saved cut (moved to
the editor test, §8).
