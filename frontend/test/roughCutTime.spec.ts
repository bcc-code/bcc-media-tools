import { describe, expect, it } from "vitest";
import { framesToDuration, framesToTimecode } from "~/utils/roughCutTime";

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

describe("framesToDuration", () => {
    it("shows minutes and seconds, with hours from an hour", () => {
        expect(framesToDuration(137 * 25 + 24, 25)).toBe("2:17");
        expect(framesToDuration(0, 50)).toBe("0:00");
        expect(framesToDuration((3600 + 2 * 60 + 5) * 25, 25)).toBe("1:02:05");
        expect(framesToDuration(100, 0)).toBe("-:--");
    });

    it("adds frames when asked", () => {
        expect(framesToDuration(160 * 25 + 12, 25, true)).toBe("2:40.12");
        expect(framesToDuration(3, 25, true)).toBe("0:00.03");
    });
});
