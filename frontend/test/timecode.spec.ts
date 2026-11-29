import { describe, expect, it } from "vitest";
import { formatTimecode, parseTimecode } from "~/utils/timecode";

describe("timecode", () => {
    it("formats with and without milliseconds", () => {
        expect(formatTimecode(3_723_045)).toBe("01:02:03");
        expect(formatTimecode(3_723_045, true)).toBe("01:02:03.045");
        expect(formatTimecode(-5, true)).toBe("00:00:00.000");
    });

    it("never reads .1000", () => {
        expect(formatTimecode(1999.6, true)).toBe("00:00:02.000");
    });

    it("parses what it formats, and shorter forms", () => {
        expect(parseTimecode("01:02:03.045")).toBe(3_723_045);
        expect(parseTimecode("02:03")).toBe(123_000);
        expect(parseTimecode("7")).toBe(7_000);
        expect(parseTimecode("x:01")).toBe(0);
    });
});
