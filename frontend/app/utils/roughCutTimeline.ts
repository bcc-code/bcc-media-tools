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
 * Moves the in or out point of clip index to source frame `frame`, kept
 * within the source (0..sourceFrames; with sourceFrames unknown the out
 * point can only move in, as the source may end there) and at least one
 * frame long. The clips after it move (ripple). Unchanged
 * (the same array) when the point doesn't move.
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
    const f = BigInt(Math.round(frame));
    let next: T;
    if (edge === "in") {
        const v = clamp(f, 0n, c.outSamples - 1n);
        if (v === c.inSamples) return clips;
        next = { ...c, inSamples: v };
    } else {
        const max =
            sourceFrames && sourceFrames > 0
                ? BigInt(sourceFrames)
                : c.outSamples;
        const v = clamp(f, c.inSamples + 1n, max);
        if (v === c.outSamples) return clips;
        next = { ...c, outSamples: v };
    }
    return clips.map((x, i) => (i === index ? next : x));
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
 * Inserts clip into gap `gap` (0 = before the first clip, clips.length =
 * after the last; clamped). The clip lands at the clamped gap's index.
 */
export function insertClip<T extends TimelineClip>(
    clips: T[],
    gap: number,
    clip: T,
): T[] {
    const g = Math.min(Math.max(gap, 0), clips.length);
    return [...clips.slice(0, g), clip, ...clips.slice(g)];
}

/**
 * The drag-and-drop type of a clip dragged onto the timeline (e.g. the
 * whole source from the chapters panel). Its data is clipDragData's JSON.
 */
export const CLIP_DRAG_TYPE = "application/x-rough-cut-clip";

/** A clip as drag data (bigints as strings). */
export function clipDragData(clip: TimelineClip): string {
    return JSON.stringify({
        VXID: clip.VXID,
        inSamples: clip.inSamples.toString(),
        outSamples: clip.outSamples.toString(),
        timebase: clip.timebase,
        chapterId: clip.chapterId,
    });
}

/** The clip in drag data, or undefined if it isn't a usable clip. */
export function clipFromDragData(data: string): TimelineClip | undefined {
    try {
        const v = JSON.parse(data) as Record<string, unknown>;
        if (typeof v.VXID !== "string" || !v.VXID) return undefined;
        // a whole number of samples per second (int32 in the API)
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
    } catch {
        return undefined;
    }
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

function clamp(v: bigint, lo: bigint, hi: bigint): bigint {
    return v < lo ? lo : v > hi ? hi : v;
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
        .map((c): Range => {
            const scale = chapterFps / c.timebase;
            return [
                Math.round(Number(c.inSamples) * scale),
                Math.round(Number(c.outSamples) * scale),
            ];
        })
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
        const startOf = (c: TimelineClip) =>
            (Number(c.inSamples) * chapterFps) / c.timebase;
        let at = out.findIndex(
            (c) => c.VXID === meetingVxid && c.timebase > 0 && startOf(c) > lo,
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
    clips.forEach((c, i) => {
        if (c.VXID !== meetingVxid || c.timebase <= 0) return;
        const scale = chapterFps / c.timebase;
        const lo = Math.max(
            Number(c.inSamples) * scale,
            Number(chapter.inFrames),
        );
        const hi = Math.min(
            Number(c.outSamples) * scale,
            Number(chapter.outFrames),
        );
        if (hi > lo) out.push(i);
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
