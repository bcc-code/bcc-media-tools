import { describe, expect, it } from "vitest";
import {
    buildProgram,
    programContinues,
    programLocate,
    programTimeOf,
    renderFrameRate,
    secondsToFrames,
    type ProgramClip,
} from "~/utils/roughCutProgram";

function clip(
    VXID: string,
    inFrames: number,
    outFrames: number,
    timebase: number,
): ProgramClip {
    return {
        VXID,
        inSamples: BigInt(inFrames),
        outSamples: BigInt(outFrames),
        timebase,
    };
}

describe("buildProgram", () => {
    it("places intro, clips and outro one after the other", () => {
        const p = buildProgram(
            [clip("VX-M", 250, 500, 25), clip("VX-M", 1000, 1250, 25)],
            { vxid: "VX-I", fps: 50, durationFrames: 100 },
            { vxid: "VX-O", fps: 25, durationFrames: 75 },
        );
        expect(
            p.entries.map((e) => [e.kind, e.vxid, e.startSec, e.endSec]),
        ).toEqual([
            ["intro", "VX-I", 0, 2],
            ["clip", "VX-M", 2, 12],
            ["clip", "VX-M", 12, 22],
            ["outro", "VX-O", 22, 25],
        ]);
        expect(p.duration).toBe(25);
        expect(p.entries[1]).toMatchObject({
            clipIndex: 0,
            inSec: 10,
            outSec: 20,
        });
        expect(p.entries[3]!.clipIndex).toBe(-1);
    });

    it("sums mixed frame rates exactly", () => {
        // 3 frames at 50 fps (0.06 s) a thousand times does not drift.
        const clips = Array.from({ length: 1000 }, (_, i) =>
            clip("VX-A", i * 10, i * 10 + 3, 50),
        );
        clips.push(clip("VX-B", 0, 1, 25));
        const p = buildProgram(clips);
        expect(p.duration).toBe(60.04);
        expect(p.entries.at(-1)!.startSec).toBe(60);
    });

    it("leaves out empty clips and unknown bookends", () => {
        const p = buildProgram(
            [
                clip("VX-M", 10, 10, 25),
                clip("VX-M", 0, 25, 0),
                clip("VX-M", 0, 25, 25),
            ],
            { vxid: "VX-I", fps: 0, durationFrames: 100 },
            { vxid: "", fps: 25, durationFrames: 100 },
        );
        expect(p.entries).toHaveLength(1);
        expect(p.entries[0]!.clipIndex).toBe(2);
        expect(p.duration).toBe(1);
    });

    it("is empty without clips", () => {
        const p = buildProgram([]);
        expect(p.entries).toEqual([]);
        expect(p.duration).toBe(0);
        expect(programLocate(p, 3)).toBeUndefined();
    });
});

describe("programLocate", () => {
    const p = buildProgram([
        clip("VX-A", 250, 500, 25),
        clip("VX-B", 0, 100, 50),
    ]);

    it("finds the entry and source time", () => {
        expect(programLocate(p, 0)).toMatchObject({ index: 0, sourceSec: 10 });
        expect(programLocate(p, 4.5)).toMatchObject({
            index: 0,
            sourceSec: 14.5,
        });
    });

    it("gives the next entry at a cut", () => {
        expect(programLocate(p, 10)).toMatchObject({ index: 1, sourceSec: 0 });
    });

    it("stops on the last frame at and after the end", () => {
        expect(programLocate(p, 12)).toMatchObject({
            index: 1,
            sourceSec: 1.98,
        });
        expect(programLocate(p, 99)).toMatchObject({
            index: 1,
            sourceSec: 1.98,
        });
    });

    it("treats negative times as the start", () => {
        expect(programLocate(p, -1)).toMatchObject({ index: 0, sourceSec: 10 });
    });
});

describe("programTimeOf", () => {
    const p = buildProgram([
        clip("VX-A", 250, 500, 25),
        clip("VX-B", 50, 100, 50),
    ]);
    it("maps source time back into the program, clamped to the entry", () => {
        expect(programTimeOf(p.entries[1]!, 1.5)).toBe(10.5);
        expect(programTimeOf(p.entries[1]!, 0)).toBe(10);
        expect(programTimeOf(p.entries[1]!, 5)).toBe(11);
    });
});

describe("programContinues", () => {
    it("is true only for the next frames of the same file", () => {
        const p = buildProgram([
            clip("VX-A", 0, 25, 25),
            clip("VX-A", 25, 50, 25),
            clip("VX-A", 75, 100, 25),
            clip("VX-B", 100, 125, 25),
        ]);
        const [a, b, c, d] = p.entries;
        expect(programContinues(a!, b!)).toBe(true);
        expect(programContinues(b!, c!)).toBe(false);
        expect(programContinues(c!, d!)).toBe(false);
    });
});

describe("secondsToFrames", () => {
    it("rounds down to whole frames, tolerating float error", () => {
        expect(secondsToFrames(0.12, 25)).toBe(3);
        expect(secondsToFrames(0.1199999, 25)).toBe(3);
        expect(secondsToFrames(0.13, 25)).toBe(3);
        expect(secondsToFrames(-1, 25)).toBe(0);
        expect(secondsToFrames(1, 0)).toBe(0);
    });
});

describe("renderFrameRate", () => {
    const part = (vxid: string, fps: number, sec: number) => ({
        vxid,
        fps,
        sec,
    });

    it("takes the rate of the longest part", () => {
        const r = renderFrameRate([
            part("VX-I", 50, 638),
            part("VX-M", 25, 3),
            part("VX-M", 25, 27),
        ]);
        expect(r.fps).toBe(50);
        expect(r.rates).toEqual([25, 50]);
        expect(r.longest?.vxid).toBe("VX-I");
    });

    it("takes the first longest part on a tie", () => {
        expect(
            renderFrameRate([part("A", 25, 10), part("B", 50, 10)]).fps,
        ).toBe(25);
    });

    it("rounds to 25 or 50", () => {
        expect(renderFrameRate([part("A", 30, 1)]).fps).toBe(25);
        expect(renderFrameRate([part("A", 60, 1)]).fps).toBe(50);
    });

    it("is 0 for an empty cut", () => {
        expect(renderFrameRate([])).toEqual({ fps: 0, rates: [] });
    });
});
