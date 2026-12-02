// Test data for the Rough Cut Editor's specs.
import type { TimelineChapter, TimelineClip } from "~/utils/roughCutTimeline";

/** A clip of VXID: frames [inFrames, outFrames) at timebase fps. */
export function clip(
    VXID: string,
    inFrames: number,
    outFrames: number,
    timebase = 25,
    chapterId = "",
): TimelineClip {
    return {
        VXID,
        inSamples: BigInt(inFrames),
        outSamples: BigInt(outFrames),
        timebase,
        chapterId,
    };
}

/** A chapter: frames [inFrames, outFrames); its title is its id in
 * capitals. */
export function chapter(
    id: string,
    inFrames: number,
    outFrames: number,
): TimelineChapter {
    return {
        id,
        title: id.toUpperCase(),
        inFrames: BigInt(inFrames),
        outFrames: BigInt(outFrames),
    };
}

/** [VXID, in, out] of each clip. */
export const frames = (clips: TimelineClip[]) =>
    clips.map((c) => [c.VXID, Number(c.inSamples), Number(c.outSamples)]);

/** [in, out] of each clip. */
export const spans = (clips: { inSamples: bigint; outSamples: bigint }[]) =>
    clips.map((c) => [Number(c.inSamples), Number(c.outSamples)]);
