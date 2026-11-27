// Time maths for the Rough Cut Editor. In/out points are whole frames
// (samples at a timebase of frames per second), never float seconds; see
// docs/rough-cut-editor-plan.md §4 (Time model).

/** A clip of a cut: frames inSamples..outSamples at timebase fps. */
export interface RoughCutClip {
    inSamples: bigint;
    outSamples: bigint;
    timebase: number;
}

/** Frames at fps as HH:MM:SS:FF (non-drop-frame). */
export function framesToTimecode(frames: bigint | number, fps: number): string {
    if (!fps || fps <= 0) return "--:--:--:--";
    let f = Math.max(0, Math.floor(Number(frames)));
    const ff = f % fps;
    f = Math.floor(f / fps);
    const ss = f % 60;
    f = Math.floor(f / 60);
    const mm = f % 60;
    const hh = Math.floor(f / 60);
    return [hh, mm, ss, ff].map((n) => String(n).padStart(2, "0")).join(":");
}

/** Total length of the clips in frames at fps (rounded down). Exact: the
 * clips are summed over a common timebase in integers, never float seconds. */
export function clipsFrames(clips: RoughCutClip[], fps: number): number {
    if (!fps || fps <= 0) return 0;
    const used = clips.filter((c) => c.timebase > 0);
    // Least common multiple of the timebases (25 and 50 → 50).
    const common = used.reduce(
        (l, c) => (l * c.timebase) / gcd(l, c.timebase),
        1,
    );
    let total = 0n; // frames at fps, times `common`
    for (const c of used) {
        total +=
            (c.outSamples - c.inSamples) *
            BigInt(fps) *
            BigInt(common / c.timebase);
    }
    return Number(total / BigInt(common));
}

function gcd(a: number, b: number): number {
    while (b) [a, b] = [b, a % b];
    return a;
}
