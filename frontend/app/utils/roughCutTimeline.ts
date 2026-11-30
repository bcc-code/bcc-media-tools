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
