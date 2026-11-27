import { describe, expect, it } from "vitest";
import { clipsFrames, framesToTimecode } from "~/utils/roughCutTime";

describe("framesToTimecode", () => {
    it("formats frames at the frame rate", () => {
        expect(framesToTimecode(0, 25)).toBe("00:00:00:00");
        expect(framesToTimecode(24, 25)).toBe("00:00:00:24");
        expect(framesToTimecode(25, 25)).toBe("00:00:01:00");
        expect(framesToTimecode(450000n, 25)).toBe("05:00:00:00");
        expect(framesToTimecode(169256n, 25)).toBe("01:52:50:06");
        expect(framesToTimecode(31907n, 50)).toBe("00:10:38:07");
    });

    it("has a placeholder without a frame rate", () => {
        expect(framesToTimecode(100, 0)).toBe("--:--:--:--");
    });
});

describe("clipsFrames", () => {
    it("adds clips of different frame rates", () => {
        const clips = [
            { inSamples: 0n, outSamples: 500n, timebase: 50 }, // 10 s
            { inSamples: 7500n, outSamples: 9000n, timebase: 25 }, // 60 s
        ];
        expect(clipsFrames(clips, 25)).toBe(1750);
        expect(clipsFrames(clips, 50)).toBe(3500);
        expect(clipsFrames([], 25)).toBe(0);
    });

    it("rounds down a 50 fps clip shown at 25 fps", () => {
        // 3 frames at 50 fps = 1.5 frames at 25 fps
        expect(
            clipsFrames([{ inSamples: 0n, outSamples: 3n, timebase: 50 }], 25),
        ).toBe(1);
        expect(
            clipsFrames([{ inSamples: 0n, outSamples: 3n, timebase: 50 }], 0),
        ).toBe(0);
    });
});
