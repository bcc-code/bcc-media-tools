// Timeline edits and layout for the Rough Cut Editor. One video track with no
// gaps: every edit returns a new list of clips, and the program (see
// roughCutProgram.ts) is rebuilt from it. In/out points stay whole frames of
// each clip's source; see docs/rough-cut-editor-plan.md §4 (Time model).
import {
    programLocate,
    secondsToFrames,
    type Program,
    type ProgramEntry,
} from "~/utils/roughCutProgram";

/** The fields of a draft segment the timeline edits. */
export interface TimelineClip {
    VXID: string;
    inSamples: bigint;
    outSamples: bigint;
    timebase: number;
    chapterId: string;
}

/** A chapter of an item: frames [inFrames, outFrames) at the item's fps. */
export interface TimelineChapter {
    id: string;
    title: string;
    inFrames: bigint;
    outFrames: bigint;
}

/** A source in the Sources panel (the meeting or another video) with its
 * chapters, in frames of its own frame rate. */
export interface SourceChapters {
    vxid: string;
    chapters: readonly TimelineChapter[];
    fps: number;
}

/**
 * Splits clip index at source frame `frame`. Both parts keep the clip's
 * chapter. Unchanged (the same array) unless the frame is strictly inside.
 */
export function splitClip<T extends TimelineClip>(
    clips: T[],
    index: number,
    frame: number,
): T[] {
    const c = clips[index];
    if (!c) return clips;
    const f = BigInt(Math.round(frame));
    if (f <= c.inSamples || f >= c.outSamples) return clips;
    return [
        ...clips.slice(0, index),
        { ...c, outSamples: f },
        { ...c, inSamples: f },
        ...clips.slice(index + 1),
    ];
}

/** Removes clip index; the clips after it move up (no gap). */
export function removeClip<T extends TimelineClip>(
    clips: T[],
    index: number,
): T[] {
    if (index < 0 || index >= clips.length) return clips;
    return [...clips.slice(0, index), ...clips.slice(index + 1)];
}

/**
 * Where a trim edge of the clip [inFrame, outFrame) may go, [lowest,
 * highest] in source frames: the in point from 0 to a frame before the out
 * point, the out point from a frame after the in point to the end of the
 * source (sourceFrames; unknown: only in, as the source may end there). The
 * clip stays at least one frame long, also when the source now ends before
 * its in point. The timeline's drag and trimClip both use it.
 */
export function trimLimits(
    inFrame: number,
    outFrame: number,
    edge: "in" | "out",
    sourceFrames?: number,
): [number, number] {
    if (edge === "in") return [0, outFrame - 1];
    const lowest = inFrame + 1;
    const end = sourceFrames && sourceFrames > 0 ? sourceFrames : outFrame;
    return [lowest, Math.max(end, lowest)];
}

/** frame moved into [lowest, highest] (trimLimits). */
export function clampFrame(
    frame: number,
    [lowest, highest]: [number, number],
): number {
    return Math.min(Math.max(frame, lowest), highest);
}

/**
 * Moves the in or out point of clip index to source frame `frame`, within
 * trimLimits. The clips after it move (ripple). Unchanged (the same array)
 * when the point doesn't move.
 */
export function trimClip<T extends TimelineClip>(
    clips: T[],
    index: number,
    edge: "in" | "out",
    frame: number,
    sourceFrames?: number,
): T[] {
    const c = clips[index];
    if (!c) return clips;
    const limits = trimLimits(
        Number(c.inSamples),
        Number(c.outSamples),
        edge,
        sourceFrames,
    );
    const v = BigInt(clampFrame(Math.round(frame), limits));
    if (edge === "in") {
        if (v === c.inSamples) return clips;
        return clips.map((x, i) => (i === index ? { ...c, inSamples: v } : x));
    }
    if (v === c.outSamples) return clips;
    return clips.map((x, i) => (i === index ? { ...c, outSamples: v } : x));
}

/**
 * Moves clip `from` into gap `gap` (0 = before the first clip, length =
 * after the last), measured in the list before the move. Unchanged (the same
 * array) when the clip would land where it is.
 */
export function moveClip<T extends TimelineClip>(
    clips: T[],
    from: number,
    gap: number,
): T[] {
    if (from < 0 || from >= clips.length) return clips;
    const g = Math.min(Math.max(gap, 0), clips.length);
    if (g === from || g === from + 1) return clips;
    const out = [...clips];
    const [c] = out.splice(from, 1);
    out.splice(g > from ? g - 1 : g, 0, c!);
    return out;
}

/** The clip index after moving clip `from` into gap `gap`. */
export function movedIndex(from: number, gap: number): number {
    return gap > from ? gap - 1 : gap;
}

/**
 * Inserts the clips, in order, into gap `gap` (0 = before the first clip,
 * clips.length = after the last; clamped). The first lands at the clamped
 * gap's index.
 */
export function insertClips<T extends TimelineClip>(
    clips: T[],
    gap: number,
    added: T[],
): T[] {
    const g = Math.min(Math.max(gap, 0), clips.length);
    return [...clips.slice(0, g), ...added, ...clips.slice(g)];
}

/**
 * The drag-and-drop type of clips dragged onto the timeline (e.g. the whole
 * source, in one piece or in chapters). Its data is clipsDragData's JSON.
 */
export const CLIP_DRAG_TYPE = "application/x-rough-cut-clips";

/** Clips as drag data (bigints as strings). */
export function clipsDragData(clips: readonly TimelineClip[]): string {
    return JSON.stringify(
        clips.map((c) => ({
            VXID: c.VXID,
            inSamples: c.inSamples.toString(),
            outSamples: c.outSamples.toString(),
            timebase: c.timebase,
            chapterId: c.chapterId,
        })),
    );
}

/**
 * Starts dragging clips onto the timeline (CLIP_DRAG_TYPE); with image,
 * that element follows the pointer instead of a picture of the dragged one.
 * Without clips the drag is cancelled.
 */
export function startClipsDrag(
    e: DragEvent,
    clips: readonly TimelineClip[],
    image?: HTMLElement | null,
): void {
    if (!clips.length || !e.dataTransfer) {
        e.preventDefault();
        return;
    }
    e.dataTransfer.setData(CLIP_DRAG_TYPE, clipsDragData(clips));
    e.dataTransfer.effectAllowed = "copy";
    if (image) e.dataTransfer.setDragImage(image, 12, 12);
}

/**
 * The clips in drag data, or undefined unless it is a non-empty list of
 * usable clips (whole frames, an int32 timebase, int64 samples).
 */
export function clipsFromDragData(data: string): TimelineClip[] | undefined {
    let list: unknown;
    try {
        list = JSON.parse(data);
    } catch {
        return undefined;
    }
    if (!Array.isArray(list) || list.length === 0) return undefined;
    const out: TimelineClip[] = [];
    for (const item of list) {
        const c = dragClip(item);
        if (!c) return undefined;
        out.push(c);
    }
    return out;
}

function dragClip(item: unknown): TimelineClip | undefined {
    if (typeof item !== "object" || item === null) return undefined;
    const v = item as Record<string, unknown>;
    if (typeof v.VXID !== "string" || !v.VXID) return undefined;
    const tb = v.timebase;
    if (typeof tb !== "number" || !Number.isInteger(tb) || tb <= 0)
        return undefined;
    if (tb > 2 ** 31 - 1) return undefined;
    const whole = /^\d{1,18}$/; // fits int64
    if (typeof v.inSamples !== "string" || !whole.test(v.inSamples))
        return undefined;
    if (typeof v.outSamples !== "string" || !whole.test(v.outSamples))
        return undefined;
    const inSamples = BigInt(v.inSamples);
    const outSamples = BigInt(v.outSamples);
    if (outSamples <= inSamples) return undefined;
    return {
        VXID: v.VXID,
        inSamples,
        outSamples,
        timebase: tb,
        chapterId: typeof v.chapterId === "string" ? v.chapterId : "",
    };
}

/**
 * The clip kept within its source (0..sourceFrames, as trimClip): the out
 * point is pulled in to the end; undefined if nothing of it is left. With
 * sourceFrames unknown the clip is taken as it is.
 */
export function fitClip<T extends TimelineClip>(
    clip: T,
    sourceFrames?: number,
): T | undefined {
    if (!sourceFrames || sourceFrames <= 0) return clip;
    const end = BigInt(sourceFrames);
    if (clip.outSamples <= end) return clip;
    if (clip.inSamples >= end) return undefined;
    return { ...clip, outSamples: end };
}

/**
 * The gap (between clips) nearest to program time sec: the clip whose middle
 * is after it, else after the last of clipCount clips.
 */
export function gapAtTime(
    program: Program,
    clipCount: number,
    sec: number,
): number {
    for (const e of program.entries) {
        if (e.kind !== "clip") continue;
        if (sec < (e.startSec + e.endSec) / 2) return e.clipIndex;
    }
    return clipCount;
}

/**
 * Program time of gap `gap`: where clip `gap` starts, else the end of the
 * last clip, else the end of the intro (no clips yet), else 0.
 */
export function gapTime(program: Program, gap: number): number {
    const clipsIn = program.entries.filter((e) => e.kind === "clip");
    const at = clipsIn.find((e) => e.clipIndex === gap);
    if (at) return at.startSec;
    const before =
        clipsIn.at(-1) ?? program.entries.find((e) => e.kind === "intro");
    return before ? before.endSec : 0;
}

/**
 * The gap clips added from Source go into: after the last clip ("end"), or
 * the gap nearest the playhead at program time sec ("playhead"), never over
 * a clip.
 */
export function sourceInsertGap(
    program: Program,
    clipCount: number,
    where: "playhead" | "end",
    sec: number,
): number {
    return where === "end" ? clipCount : gapAtTime(program, clipCount, sec);
}

/**
 * Where the playhead goes after `count` clips were inserted at the playhead
 * into gap `gap`: the end of the new clips, in the program after the insert,
 * so the next insert lands after them.
 */
export function playheadAfterInsert(
    after: Program,
    gap: number,
    count: number,
): number {
    return gapTime(after, gap + count);
}

/**
 * The clip at program time t and the source frame shown there, for split at
 * playhead. undefined over the intro, the outro or an empty program.
 */
export function clipAt(
    program: Program,
    t: number,
): { clipIndex: number; frame: number } | undefined {
    const at = programLocate(program, t);
    if (!at || at.entry.kind !== "clip") return undefined;
    const { entry } = at;
    const frame =
        entry.inFrame + secondsToFrames(t - entry.startSec, entry.fps);
    return {
        clipIndex: entry.clipIndex,
        frame: Math.min(frame, entry.outFrame - 1),
    };
}

/** A chapter's part in the program, for the chapter lane. */
export interface ChapterSpan {
    id: string;
    title: string;
    startSec: number;
    endSec: number;
    /** whether the chapter's own start / end is in the cut here */
    startsHere: boolean;
    endsHere: boolean;
}

/**
 * Where the meeting's chapters are in the program: each clip from the
 * meeting shows the part of every chapter it covers. Spans of one chapter in
 * clips that follow on in the program are joined. Clips from other items show
 * none.
 */
export function chapterSpans(
    program: Program,
    meetingVxid: string,
    chapters: TimelineChapter[],
    chapterFps: number,
): ChapterSpan[] {
    const out: ChapterSpan[] = [];
    if (chapterFps <= 0) return out;
    // where each span ends in the source (seconds), to join only spans that
    // carry straight on there too
    const sourceEnd = new Map<ChapterSpan, number>();
    for (const e of program.entries) {
        if (e.kind !== "clip" || e.vxid !== meetingVxid) continue;
        // chapter frames at the clip's own frame rate
        const scale = e.fps / chapterFps;
        for (const ch of chapters) {
            const cIn = Number(ch.inFrames) * scale;
            const cOut = Number(ch.outFrames) * scale;
            const lo = Math.max(cIn, e.inFrame);
            const hi = Math.min(cOut, e.outFrame);
            if (hi <= lo) continue;
            const span: ChapterSpan = {
                id: ch.id,
                title: ch.title,
                startSec: e.startSec + (lo - e.inFrame) / e.fps,
                endSec: e.startSec + (hi - e.inFrame) / e.fps,
                startsHere: lo === cIn,
                endsHere: hi === cOut,
            };
            const prev = out.findLast((s) => s.id === ch.id);
            if (
                prev &&
                Math.abs(prev.endSec - span.startSec) < 1e-6 &&
                Math.abs(sourceEnd.get(prev)! - lo / e.fps) < 1e-6
            ) {
                prev.endSec = span.endSec;
                prev.endsHere = span.endsHere;
                sourceEnd.set(prev, hi / e.fps);
            } else {
                out.push(span);
                sourceEnd.set(span, hi / e.fps);
            }
        }
    }
    return out.sort((a, b) => a.startSec - b.startSec);
}

/**
 * The chapters' own starts and ends that are in the cut, in program
 * seconds, for snapping the playhead (where a span is cut off by a clip
 * edge, that edge is not a chapter boundary).
 */
export function chapterBoundaries(spans: ChapterSpan[]): number[] {
    return spans.flatMap((s) => [
        ...(s.startsHere ? [s.startSec] : []),
        ...(s.endsHere ? [s.endSec] : []),
    ]);
}

/**
 * Where the starts and ends of the meeting's chapters would be in the
 * program if a clip from the meeting were trimmed to them, in program
 * seconds, for snapping that clip's trim edges. Includes chapter edges
 * outside the clip as it is now (trimming can extend it). Empty for clips
 * from other items.
 */
export function chapterEdges(
    entry: ProgramEntry,
    meetingVxid: string,
    chapters: TimelineChapter[],
    chapterFps: number,
): number[] {
    if (entry.kind !== "clip" || entry.vxid !== meetingVxid) return [];
    if (chapterFps <= 0) return [];
    const scale = entry.fps / chapterFps;
    const at = (frames: bigint) =>
        entry.startSec + (Number(frames) * scale - entry.inFrame) / entry.fps;
    return chapters.flatMap((c) => [at(c.inFrames), at(c.outFrames)]);
}

/** sec moved to the nearest target within tolerance (seconds), if any. */
export function snapTime(
    sec: number,
    targets: number[],
    tolerance: number,
): number {
    let best = sec;
    let bestDist = tolerance;
    for (const t of targets) {
        const d = Math.abs(t - sec);
        if (d <= bestDist) {
            best = t;
            bestDist = d;
        }
    }
    return best;
}

const RULER_STEPS = [
    1, 2, 5, 10, 15, 30, 60, 120, 300, 600, 900, 1800, 3600,
] as const;

/** Seconds between ruler labels, so labels are at least minPx apart. */
export function rulerStep(pxPerSec: number, minPx = 80): number {
    if (pxPerSec <= 0) return RULER_STEPS.at(-1)!;
    return (
        RULER_STEPS.find((s) => s * pxPerSec >= minPx) ?? RULER_STEPS.at(-1)!
    );
}

// ── Chapters as checkboxes ────────────────────────────────
// A chapter is used as far as the meeting's clips cover it, whatever chapter
// the clips were added from (a split, a trim or a clip added by hand counts
// too). Frames here are the chapter's: frames at chapterFps from the start
// of the meeting's file.

/** How much of a chapter the cut uses: frames at the chapter's fps. */
export interface ChapterUsage {
    usedFrames: number;
    totalFrames: number;
    state: "none" | "partial" | "full";
}

/** [from, to) in frames at the chapter's fps. */
type Range = [number, number];

/**
 * The frames of its source a clip shows, at fps (a chapter's), rounded to
 * whole frames. Every comparison of clips with chapters goes through it, so
 * the checkboxes, the clip numbers and the gaps agree.
 */
function clipFrames(c: TimelineClip, fps: number): Range {
    const scale = fps / c.timebase;
    return [
        Math.round(Number(c.inSamples) * scale),
        Math.round(Number(c.outSamples) * scale),
    ];
}

function chapterFrames(c: TimelineChapter): Range {
    return [Number(c.inFrames), Number(c.outFrames)];
}

/** Whether two ranges share at least a frame. */
function overlaps([a0, a1]: Range, [b0, b1]: Range): boolean {
    return Math.min(a1, b1) > Math.max(a0, b0);
}

// The last covered ranges worked out per list of clips: the chapter list
// asks for every chapter of the same (unchanged) list.
const coveredCache = new WeakMap<
    readonly TimelineClip[],
    { meetingVxid: string; chapterFps: number; ranges: Range[] }
>();

/** The parts of the meeting the clips cover, joined, in meeting order. */
function coveredRanges(
    clips: readonly TimelineClip[],
    meetingVxid: string,
    chapterFps: number,
): Range[] {
    const hit = coveredCache.get(clips);
    if (hit && hit.meetingVxid === meetingVxid && hit.chapterFps === chapterFps)
        return hit.ranges;
    const ranges = computeCoveredRanges(clips, meetingVxid, chapterFps);
    coveredCache.set(clips, { meetingVxid, chapterFps, ranges });
    return ranges;
}

function computeCoveredRanges(
    clips: readonly TimelineClip[],
    meetingVxid: string,
    chapterFps: number,
): Range[] {
    const ranges = clips
        .filter((c) => c.VXID === meetingVxid && c.timebase > 0)
        .map((c) => clipFrames(c, chapterFps))
        .filter(([lo, hi]) => hi > lo)
        .sort((a, b) => a[0] - b[0]);
    const out: Range[] = [];
    for (const r of ranges) {
        const last = out.at(-1);
        if (last && r[0] <= last[1]) last[1] = Math.max(last[1], r[1]);
        else out.push([...r]);
    }
    return out;
}

/** The parts of a chapter the clips don't cover, in meeting order. */
function chapterGaps(
    clips: TimelineClip[],
    meetingVxid: string,
    chapter: TimelineChapter,
    chapterFps: number,
): Range[] {
    const cIn = Number(chapter.inFrames);
    const cOut = Number(chapter.outFrames);
    const gaps: Range[] = [];
    let at = cIn;
    for (const [lo, hi] of coveredRanges(clips, meetingVxid, chapterFps)) {
        if (hi <= at) continue;
        if (lo >= cOut) break;
        if (lo > at) gaps.push([at, lo]);
        at = Math.max(at, hi);
    }
    if (at < cOut) gaps.push([at, cOut]);
    return gaps;
}

/** How much of the chapter the meeting's clips cover (each frame once). */
export function chapterUsage(
    clips: TimelineClip[],
    meetingVxid: string,
    chapter: TimelineChapter,
    chapterFps: number,
): ChapterUsage {
    const totalFrames = Math.max(
        0,
        Number(chapter.outFrames - chapter.inFrames),
    );
    if (chapterFps <= 0 || totalFrames === 0)
        return { usedFrames: 0, totalFrames, state: "none" };
    const missing = chapterGaps(clips, meetingVxid, chapter, chapterFps).reduce(
        (n, [lo, hi]) => n + hi - lo,
        0,
    );
    const usedFrames = totalFrames - missing;
    return {
        usedFrames,
        totalFrames,
        state:
            usedFrames <= 0
                ? "none"
                : usedFrames >= totalFrames
                  ? "full"
                  : "partial",
    };
}

/**
 * Adds the parts of the chapter the cut doesn't use yet (all of it, for an
 * unused chapter) as clips from the meeting, each in meeting order: before
 * the first clip from the meeting that starts later in the meeting, else
 * after the last clip from the meeting, else at the end. `make` builds a
 * clip of the list's type. Returns the new list and the index of the first
 * clip added; the same array (and -1) when nothing is missing.
 */
export function addChapter<T extends TimelineClip>(
    clips: T[],
    meetingVxid: string,
    chapter: TimelineChapter,
    chapterFps: number,
    make: (clip: TimelineClip) => T,
): { clips: T[]; index: number } {
    if (chapterFps <= 0) return { clips, index: -1 };
    const gaps = chapterGaps(clips, meetingVxid, chapter, chapterFps);
    let out = clips;
    let first = -1;
    for (const [lo, hi] of gaps) {
        let at = out.findIndex(
            (c) =>
                c.VXID === meetingVxid &&
                c.timebase > 0 &&
                clipFrames(c, chapterFps)[0] > lo,
        );
        if (at < 0) {
            const last = out.findLastIndex((c) => c.VXID === meetingVxid);
            at = last < 0 ? out.length : last + 1;
        }
        const added = make({
            VXID: meetingVxid,
            inSamples: BigInt(lo),
            outSamples: BigInt(hi),
            timebase: chapterFps,
            chapterId: chapter.id,
        });
        out = [...out.slice(0, at), added, ...out.slice(at)];
        if (first < 0 || at <= first) first = at;
    }
    return { clips: out, index: first };
}

/**
 * Takes the chapter out of the cut: clips from the meeting lose the part
 * inside it (a clip wholly inside is removed, one that overlaps is trimmed,
 * one the chapter is in the middle of is split around it). What is left of
 * a clip added from this chapter is no longer tagged with it. The same
 * array when no clip covers the chapter.
 */
export function removeChapter<T extends TimelineClip>(
    clips: T[],
    meetingVxid: string,
    chapter: TimelineChapter,
    chapterFps: number,
): T[] {
    if (chapterFps <= 0) return clips;
    let changed = false;
    const out: T[] = [];
    for (const c of clips) {
        if (c.VXID !== meetingVxid || c.timebase <= 0) {
            out.push(c);
            continue;
        }
        // The chapter in the clip's own frames.
        const scale = c.timebase / chapterFps;
        const cIn = BigInt(Math.round(Number(chapter.inFrames) * scale));
        const cOut = BigInt(Math.round(Number(chapter.outFrames) * scale));
        if (cOut <= c.inSamples || cIn >= c.outSamples) {
            out.push(c);
            continue;
        }
        changed = true;
        const chapterId = c.chapterId === chapter.id ? "" : c.chapterId;
        if (cIn > c.inSamples) out.push({ ...c, outSamples: cIn, chapterId });
        if (cOut < c.outSamples) out.push({ ...c, inSamples: cOut, chapterId });
    }
    return changed ? out : clips;
}

/**
 * The clips (indexes, in cut order) that hold part of the chapter: clips
 * from the meeting that overlap it by at least a frame.
 */
export function chapterClips(
    clips: readonly TimelineClip[],
    meetingVxid: string,
    chapter: TimelineChapter,
    chapterFps: number,
): number[] {
    if (chapterFps <= 0) return [];
    const out: number[] = [];
    const ch = chapterFrames(chapter);
    clips.forEach((c, i) => {
        if (c.VXID !== meetingVxid || c.timebase <= 0) return;
        if (overlaps(clipFrames(c, chapterFps), ch)) out.push(i);
    });
    return out;
}

/**
 * Where the chapter starts in clip clipIndex, in program seconds: the
 * chapter's own start, or the clip's start when the clip begins inside the
 * chapter. undefined when the clip isn't in the program.
 */
export function chapterStartInClip(
    program: Program,
    clipIndex: number,
    chapter: TimelineChapter,
    chapterFps: number,
): number | undefined {
    const e = program.entries.find(
        (x) => x.kind === "clip" && x.clipIndex === clipIndex,
    );
    if (!e || chapterFps <= 0) return undefined;
    const start = (Number(chapter.inFrames) * e.fps) / chapterFps;
    const frame = Math.min(Math.max(start, e.inFrame), e.outFrame);
    return e.startSec + (frame - e.inFrame) / e.fps;
}

/**
 * Whether any of `added` shows a part of an item that one of `clips`
 * already shows (by time, so 25 and 50 fps clips compare; touching clips
 * don't overlap).
 */
export function clipsOverlap(
    added: readonly TimelineClip[],
    clips: readonly TimelineClip[],
): boolean {
    const sec = (samples: bigint, tb: number) => Number(samples) / tb;
    return added.some(
        (a) =>
            a.timebase > 0 &&
            clips.some(
                (c) =>
                    c.VXID === a.VXID &&
                    c.timebase > 0 &&
                    sec(c.inSamples, c.timebase) <
                        sec(a.outSamples, a.timebase) &&
                    sec(a.inSamples, a.timebase) <
                        sec(c.outSamples, c.timebase),
            ),
    );
}

// ---- Gaps between chapters --------------------------------------------------

/**
 * Gaps shorter than this are "short": not listed, and when added they are
 * folded into the clip next to them rather than being a clip of their own.
 */
const MIN_GAP_SEC = 1;

/**
 * A part of the source outside every chapter: between two chapters, or
 * before the first / after the last. As a TimelineChapter (id "", so clips
 * added from it carry no chapter) it works with addChapter, removeChapter,
 * chapterUsage and chapterClips.
 */
export interface SourceGap extends TimelineChapter {
    /** stable key for lists */
    key: string;
    /** index of the chapter before it, -1 at the start of the source */
    before: number;
    /** index of the chapter after it, -1 at the end of the source */
    after: number;
    /** shorter than MIN_GAP_SEC: not listed, folded into a neighbour */
    short: boolean;
}

/**
 * The gaps of a source with these chapters (in meeting order, as the API
 * sends them; overlapping chapters leave no gap), those under MIN_GAP_SEC
 * marked short. Frames at fps from the file's start. Empty without
 * chapters.
 */
export function sourceGaps(
    chapters: readonly TimelineChapter[],
    durationFrames: number,
    fps: number,
): SourceGap[] {
    if (!chapters.length || fps <= 0) return [];
    const min = MIN_GAP_SEC * fps;
    const out: SourceGap[] = [];
    const push = (lo: number, hi: number, before: number, after: number) => {
        if (hi <= lo) return;
        out.push({
            id: "",
            title: "",
            key: `gap:${lo}-${hi}`,
            inFrames: BigInt(lo),
            outFrames: BigInt(hi),
            before,
            after,
            short: hi - lo < min,
        });
    };
    let end = 0; // furthest chapter end so far
    let last = -1; // the chapter that reaches it
    chapters.forEach((c, i) => {
        push(end, Number(c.inFrames), last, i);
        if (Number(c.outFrames) > end) {
            end = Number(c.outFrames);
            last = i;
        }
    });
    if (durationFrames > 0) push(end, durationFrames, last, -1);
    return out;
}

/**
 * The whole source as clips: one per chapter (tagged with it) and one per
 * gap given, in meeting order, overlaps cut off so no frame is in twice.
 * Without chapters or gaps: one clip of the whole source.
 */
export function sourcePieces(
    vxid: string,
    durationFrames: number,
    fps: number,
    chapters: readonly TimelineChapter[],
    gaps: readonly SourceGap[],
): TimelineClip[] {
    const clip = (lo: number, hi: number, chapterId: string) => ({
        VXID: vxid,
        inSamples: BigInt(lo),
        outSamples: BigInt(hi),
        timebase: fps,
        chapterId,
    });
    if (fps <= 0 || durationFrames <= 0) return [];
    if (!chapters.length) return [clip(0, durationFrames, "")];
    const parts = [...chapters, ...gaps]
        .map((c) => ({
            lo: Number(c.inFrames),
            hi: Math.min(Number(c.outFrames), durationFrames),
            id: c.id,
        }))
        .sort((a, b) => a.lo - b.lo || a.hi - b.hi);
    const out: TimelineClip[] = [];
    let at = 0;
    for (const p of parts) {
        const lo = Math.max(p.lo, at);
        if (p.hi <= lo) continue;
        out.push(clip(lo, p.hi, p.id));
        at = p.hi;
    }
    return foldShortGaps(out, vxid, gaps, fps);
}

/**
 * Folds each short gap that is a clip of its own into the clip before it
 * (or after it, for the first) when that clip continues it in the source,
 * so a cut with its gaps has no sub-second clips and no jumps. The same
 * array when nothing is folded.
 */
export function foldShortGaps<T extends TimelineClip>(
    clips: T[],
    meetingVxid: string,
    gaps: readonly SourceGap[],
    chapterFps: number,
): T[] {
    const short = gaps.filter((g) => g.short);
    if (!short.length || chapterFps <= 0) return clips;
    let out = clips;
    for (const g of short) {
        const i = out.findIndex(
            (c) =>
                c.VXID === meetingVxid &&
                c.timebase > 0 &&
                c.chapterId === "" &&
                sameFrames(c, g, chapterFps),
        );
        if (i < 0) continue;
        const gapClip = out[i]!;
        const prev = out[i - 1];
        const next = out[i + 1];
        if (prev && continues(prev, gapClip)) {
            const joined = { ...prev, outSamples: gapClip.outSamples };
            out = [...out.slice(0, i - 1), joined, ...out.slice(i + 1)];
        } else if (next && continues(gapClip, next)) {
            const joined = { ...next, inSamples: gapClip.inSamples };
            out = [...out.slice(0, i), joined, ...out.slice(i + 2)];
        }
    }
    return out;
}

/** Whether clip c covers exactly the frames of g (at chapterFps). */
function sameFrames(
    c: TimelineClip,
    g: TimelineChapter,
    chapterFps: number,
): boolean {
    const [lo, hi] = clipFrames(c, chapterFps);
    const [gLo, gHi] = chapterFrames(g);
    return lo === gLo && hi === gHi;
}

/** Whether b starts in the source exactly where a ends. */
function continues(a: TimelineClip, b: TimelineClip): boolean {
    return (
        a.VXID === b.VXID &&
        a.timebase === b.timebase &&
        a.outSamples === b.inSamples
    );
}

/**
 * Ticks chapter `index` with "keep gaps": adds it (addChapter), then the
 * gaps next to it that now have a used chapter on every side: the gap to a
 * neighbouring chapter the cut uses, and the gap before the first or after
 * the last chapter when this is that chapter. Returns the new list and the
 * index of the chapter's first clip (-1 if nothing was added).
 */
export function addChapterWithGaps<T extends TimelineClip>(
    clips: T[],
    meetingVxid: string,
    chapters: readonly TimelineChapter[],
    index: number,
    gaps: readonly SourceGap[],
    chapterFps: number,
    make: (clip: TimelineClip) => T,
): { clips: T[]; index: number } {
    const chapter = chapters[index];
    if (!chapter) return { clips, index: -1 };
    const added = addChapter(clips, meetingVxid, chapter, chapterFps, make);
    const sel = added.clips[added.index];
    let out = added.clips;
    for (const g of gaps) {
        if (g.before !== index && g.after !== index) continue;
        if (!gapKept(out, meetingVxid, chapters, g, chapterFps)) continue;
        out = addChapter(out, meetingVxid, g, chapterFps, make).clips;
    }
    out = foldShortGaps(out, meetingVxid, gaps, chapterFps);
    // The chapter's clip may have taken in a short gap: find it by a frame
    // it still holds.
    const at = sel
        ? out.findIndex(
              (c) =>
                  c === sel ||
                  (c.VXID === sel.VXID &&
                      c.timebase === sel.timebase &&
                      c.inSamples <= sel.inSamples &&
                      sel.inSamples < c.outSamples),
          )
        : -1;
    return { clips: out, index: at };
}

/**
 * Unticks chapter `index` with "keep gaps": takes it out (removeChapter),
 * and the gaps next to it (to its neighbours, or at the start or end),
 * which no longer have a used chapter on every side.
 */
export function removeChapterWithGaps<T extends TimelineClip>(
    clips: T[],
    meetingVxid: string,
    chapters: readonly TimelineChapter[],
    index: number,
    gaps: readonly SourceGap[],
    chapterFps: number,
): T[] {
    const chapter = chapters[index];
    if (!chapter) return clips;
    let out = removeChapter(clips, meetingVxid, chapter, chapterFps);
    for (const g of gaps) {
        if (g.before !== index && g.after !== index) continue;
        out = removeChapter(out, meetingVxid, g, chapterFps);
    }
    return out;
}

/**
 * Whether "keep gaps" keeps gap g: every chapter next to it (one for the gap
 * at the start or end, two between chapters) is used by the cut.
 */
function gapKept(
    clips: readonly TimelineClip[],
    meetingVxid: string,
    chapters: readonly TimelineChapter[],
    g: SourceGap,
    chapterFps: number,
): boolean {
    const sides = [g.before, g.after].filter((i) => i >= 0);
    return (
        sides.length > 0 &&
        sides.every(
            (i) =>
                chapterUsage(
                    clips as TimelineClip[],
                    meetingVxid,
                    chapters[i]!,
                    chapterFps,
                ).state !== "none",
        )
    );
}

/**
 * "Keep gaps" switched on: adds every gap with a used chapter on every side
 * (between two used chapters, or before the first / after the last when
 * that chapter is used), the parts of it not in yet, each in meeting order.
 * The same array when nothing is missing.
 */
export function addGapsBetweenUsed<T extends TimelineClip>(
    clips: T[],
    meetingVxid: string,
    chapters: readonly TimelineChapter[],
    gaps: readonly SourceGap[],
    chapterFps: number,
    make: (clip: TimelineClip) => T,
): T[] {
    let out = clips;
    for (const g of gaps) {
        // judged on the cut before any gap is added
        if (!gapKept(clips, meetingVxid, chapters, g, chapterFps)) continue;
        out = addChapter(out, meetingVxid, g, chapterFps, make).clips;
    }
    return out === clips
        ? clips
        : foldShortGaps(out, meetingVxid, gaps, chapterFps);
}

/**
 * "Keep gaps" switched off: takes every gap (between, before and after the
 * chapters) out of the cut. The same array when no clip covers one.
 */
export function removeGaps<T extends TimelineClip>(
    clips: T[],
    meetingVxid: string,
    gaps: readonly SourceGap[],
    chapterFps: number,
): T[] {
    let out = clips;
    for (const g of gaps) out = removeChapter(out, meetingVxid, g, chapterFps);
    return out;
}

/**
 * Whether a clip is wholly outside the meeting's chapters (a gap): from the
 * meeting, with chapters, overlapping none of them.
 */
export function isGapClip(
    clip: TimelineClip,
    meetingVxid: string,
    chapters: readonly TimelineChapter[],
    chapterFps: number,
): boolean {
    if (clip.VXID !== meetingVxid || !chapters.length) return false;
    if (clip.timebase <= 0 || chapterFps <= 0) return false;
    const frames = clipFrames(clip, chapterFps);
    return !chapters.some((c) => overlaps(frames, chapterFrames(c)));
}
