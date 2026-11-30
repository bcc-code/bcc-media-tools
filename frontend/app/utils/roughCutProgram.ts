// The Program of a rough cut: intro, clips and outro played one after the
// other. Positions are kept exact (integer frames, rational seconds) and only
// turned into float seconds for the <video> elements; see
// docs/rough-cut-editor-plan.md §4 (Time model).
import type { Ref } from "vue";
import type { RoughCutClip } from "~/utils/roughCutTime";

/**
 * The playhead in the program (seconds), shared by the player, which moves
 * it every frame while playing, and the timeline, which draws it. Passed as
 * a holder (markRaw) rather than a number so that only the components that
 * read it re-render, not the page between them.
 */
export interface Playhead {
    time: Ref<number>;
}

/** A whole item placed first or last in the cut. */
export interface ProgramBookend {
    vxid: string;
    /** whole frames per second of the item */
    fps: number;
    /** length in frames at fps */
    durationFrames: number;
}

export interface ProgramClip extends RoughCutClip {
    VXID: string;
}

export interface ProgramEntry {
    kind: "intro" | "clip" | "outro";
    /** index in the draft's segments; -1 for the intro and outro */
    clipIndex: number;
    vxid: string;
    /** the source's frame rate */
    fps: number;
    /** source frames [inFrame, outFrame) at fps */
    inFrame: number;
    outFrame: number;
    /** source seconds of inFrame / outFrame */
    inSec: number;
    outSec: number;
    /** position in the program, in seconds (exact sums, not rounded) */
    startSec: number;
    endSec: number;
}

export interface Program {
    entries: ProgramEntry[];
    /** length in seconds */
    duration: number;
}

/**
 * Builds the program from the intro, the draft's clips and the outro. A
 * bookend whose frame rate or length is unknown is left out, as is a clip
 * with no frames or timebase.
 */
export function buildProgram(
    clips: ProgramClip[],
    intro?: ProgramBookend,
    outro?: ProgramBookend,
): Program {
    type Part = Omit<ProgramEntry, "inSec" | "outSec" | "startSec" | "endSec">;
    const parts: Part[] = [];
    const bookend = (kind: "intro" | "outro", b?: ProgramBookend) => {
        if (!b?.vxid || b.fps <= 0 || b.durationFrames <= 0) return;
        parts.push({
            kind,
            clipIndex: -1,
            vxid: b.vxid,
            fps: b.fps,
            inFrame: 0,
            outFrame: b.durationFrames,
        });
    };

    bookend("intro", intro);
    clips.forEach((c, i) => {
        const inFrame = Number(c.inSamples);
        const outFrame = Number(c.outSamples);
        if (c.timebase <= 0 || outFrame <= inFrame) return;
        parts.push({
            kind: "clip",
            clipIndex: i,
            vxid: c.VXID,
            fps: c.timebase,
            inFrame,
            outFrame,
        });
    });
    bookend("outro", outro);

    // Sum lengths in whole units of 1/common seconds so that many clips at
    // mixed rates don't drift.
    const common = parts.reduce((l, p) => lcm(l, p.fps), 1);
    let at = 0; // program position in 1/common seconds
    const entries = parts.map((p) => {
        const startSec = at / common;
        at += (p.outFrame - p.inFrame) * (common / p.fps);
        return {
            ...p,
            inSec: p.inFrame / p.fps,
            outSec: p.outFrame / p.fps,
            startSec,
            endSec: at / common,
        };
    });
    return { entries, duration: at / common };
}

/**
 * The entry playing at program time t (seconds) and the source time to show.
 * At a cut the next entry wins; at or after the end it is the last frame of
 * the last entry. undefined for an empty program.
 */
export function programLocate(
    program: Program,
    t: number,
): { index: number; entry: ProgramEntry; sourceSec: number } | undefined {
    const { entries } = program;
    if (entries.length === 0) return undefined;
    const clamped = Math.max(0, t);
    let index = entries.findIndex((e) => clamped < e.endSec - 1e-9);
    if (index < 0) {
        index = entries.length - 1;
        const entry = entries[index]!;
        // Last frame, not past it.
        return { index, entry, sourceSec: entry.outSec - 1 / entry.fps };
    }
    const entry = entries[index]!;
    return {
        index,
        entry,
        sourceSec: entry.inSec + (clamped - entry.startSec),
    };
}

/** Program time (seconds) for a source time inside an entry. */
export function programTimeOf(entry: ProgramEntry, sourceSec: number): number {
    const offset = Math.min(
        Math.max(sourceSec - entry.inSec, 0),
        entry.outSec - entry.inSec,
    );
    return entry.startSec + offset;
}

/**
 * Whether entry b continues straight on from entry a in the same file, so the
 * player can keep playing instead of switching video.
 */
export function programContinues(a: ProgramEntry, b: ProgramEntry): boolean {
    return a.vxid === b.vxid && a.fps === b.fps && a.outFrame === b.inFrame;
}

/** Whole frames at fps in t seconds; tolerant of float error just below a frame. */
export function secondsToFrames(t: number, fps: number): number {
    if (fps <= 0) return 0;
    return Math.max(0, Math.floor(t * fps + 1e-3));
}

function lcm(a: number, b: number): number {
    let x = a;
    let y = b;
    while (y) [x, y] = [y, x % y];
    return (a * b) / x;
}

/** One part of a cut as Export joins it: an item, its frame rate and how
 * long it is in the cut. */
export interface RenderPart {
    vxid: string;
    fps: number;
    sec: number;
}

/**
 * The frame rate Export renders a cut at, and the frame rates in it.
 *
 * Export (bcc-media-flows `MergeVideo`) joins the parts (intro, clips, outro;
 * one per sequence segment) at the rate of the longest one, the first on a
 * tie: 50 if that is over 40 fps, else 25; the other parts are converted.
 * VOD keeps that rate; playout (25) and Isilon ProRes (50) set their own.
 * fps is 0 for an empty cut.
 */
export function renderFrameRate(parts: RenderPart[]): {
    fps: number;
    rates: number[];
    longest?: RenderPart;
} {
    const rates = [...new Set(parts.map((p) => p.fps))].sort((a, b) => a - b);
    let longest: RenderPart | undefined;
    for (const p of parts) if (!longest || p.sec > longest.sec) longest = p;
    if (!longest) return { fps: 0, rates };
    return { fps: longest.fps > 40 ? 50 : 25, rates, longest };
}
