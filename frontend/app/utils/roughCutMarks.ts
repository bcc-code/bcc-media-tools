// In and out marks in the Source player (docs/rough-cut-editor-plan.md,
// Phase 4, "Mark in and out in Source"). Marks are whole frames of the item
// in Source: `in` is the first frame of the marked part, `out` the frame
// after its last (out is exclusive, as a clip's outSamples).
import {
    sourceGaps,
    sourcePieces,
    type TimelineChapter,
    type TimelineClip,
} from "~/utils/roughCutTimeline";

export interface Marks {
    in?: number;
    out?: number;
}

/** In at frame; an out at or before it is cleared. */
export function setMarkIn(marks: Marks, frame: number): Marks {
    const f = Math.max(0, Math.floor(frame));
    const out =
        marks.out !== undefined && marks.out > f ? marks.out : undefined;
    return { in: f, out };
}

/** Out after frame (the frame shown is the last one marked); an in after
 * it is cleared. */
export function setMarkOut(marks: Marks, frame: number): Marks {
    const f = Math.max(0, Math.floor(frame)) + 1;
    const inn = marks.in !== undefined && marks.in < f ? marks.in : undefined;
    return { in: inn, out: f };
}

export function hasMarks(marks: Marks): boolean {
    return marks.in !== undefined || marks.out !== undefined;
}

/**
 * The marked frames lo..hi (hi exclusive) within 0..durationFrames: from the
 * in mark (else the start) to the out mark (else the end). undefined without
 * marks, or when nothing is left of them.
 */
export function markedRange(
    marks: Marks,
    durationFrames: number,
): { lo: number; hi: number } | undefined {
    if (!hasMarks(marks) || durationFrames <= 0) return undefined;
    const lo = Math.min(Math.max(marks.in ?? 0, 0), durationFrames);
    const hi = Math.min(marks.out ?? durationFrames, durationFrames);
    return hi > lo ? { lo, hi } : undefined;
}

/**
 * What adding from Source puts in the cut. Without marks, the whole item as
 * the source card adds it: a piece per chapter, and per gap when keepGaps.
 * With marks, exactly the marked part, cut at the chapter edges (each piece
 * tagged with its chapter, the parts between chapters untagged), gaps
 * always included: what was marked is what is added.
 */
export function markedClips(
    vxid: string,
    durationFrames: number,
    fps: number,
    chapters: readonly TimelineChapter[],
    marks: Marks,
    keepGaps: boolean,
): TimelineClip[] {
    if (fps <= 0 || durationFrames <= 0) return [];
    const gaps = sourceGaps(chapters, durationFrames, fps);
    const range = markedRange(marks, durationFrames);
    if (!range) {
        return sourcePieces(
            vxid,
            durationFrames,
            fps,
            chapters,
            keepGaps ? gaps : [],
        );
    }
    const lo = BigInt(range.lo);
    const hi = BigInt(range.hi);
    const out: TimelineClip[] = [];
    for (const p of sourcePieces(vxid, durationFrames, fps, chapters, gaps)) {
        const a = p.inSamples > lo ? p.inSamples : lo;
        const b = p.outSamples < hi ? p.outSamples : hi;
        if (b > a) out.push({ ...p, inSamples: a, outSamples: b });
    }
    return out;
}
