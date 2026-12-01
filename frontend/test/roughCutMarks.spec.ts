import { describe, expect, it } from "vitest";
import {
    hasMarks,
    markedClips,
    markedRange,
    setMarkIn,
    setMarkOut,
} from "~/utils/roughCutMarks";
import type { TimelineChapter } from "~/utils/roughCutTimeline";

function chapter(id: string, lo: number, hi: number): TimelineChapter {
    return { id, title: id, inFrames: BigInt(lo), outFrames: BigInt(hi) };
}

const spans = (clips: { inSamples: bigint; outSamples: bigint }[]) =>
    clips.map((c) => [Number(c.inSamples), Number(c.outSamples)]);

describe("setMarkIn / setMarkOut", () => {
    it("marks the frame shown, out inclusive", () => {
        expect(setMarkIn({}, 10)).toEqual({ in: 10, out: undefined });
        expect(setMarkOut({}, 20)).toEqual({ in: undefined, out: 21 });
        expect(setMarkOut({ in: 10 }, 20)).toEqual({ in: 10, out: 21 });
    });

    it("one frame: in and out on the same frame", () => {
        expect(setMarkOut({ in: 10 }, 10)).toEqual({ in: 10, out: 11 });
        expect(setMarkIn({ out: 11 }, 10)).toEqual({ in: 10, out: 11 });
    });

    it("clears the other mark when they would cross", () => {
        expect(setMarkIn({ in: 5, out: 21 }, 21)).toEqual({
            in: 21,
            out: undefined,
        });
        expect(setMarkIn({ out: 21 }, 30)).toEqual({ in: 30, out: undefined });
        expect(setMarkOut({ in: 30, out: 40 }, 20)).toEqual({
            in: undefined,
            out: 21,
        });
    });

    it("rounds and keeps frames at or after 0", () => {
        expect(setMarkIn({}, -3)).toEqual({ in: 0, out: undefined });
        expect(setMarkIn({}, 4.7)).toEqual({ in: 4, out: undefined });
    });
});

describe("markedRange", () => {
    it("is undefined without marks", () => {
        expect(hasMarks({})).toBe(false);
        expect(markedRange({}, 100)).toBeUndefined();
    });

    it("runs from the start or to the end with one mark", () => {
        expect(markedRange({ in: 40 }, 100)).toEqual({ lo: 40, hi: 100 });
        expect(markedRange({ out: 30 }, 100)).toEqual({ lo: 0, hi: 30 });
    });

    it("stays within the item", () => {
        expect(markedRange({ in: 10, out: 500 }, 100)).toEqual({
            lo: 10,
            hi: 100,
        });
        expect(markedRange({ in: 100 }, 100)).toBeUndefined();
        expect(markedRange({ in: 0 }, 0)).toBeUndefined();
    });
});

describe("markedClips", () => {
    it("without chapters: the whole item, or the marked part", () => {
        expect(spans(markedClips("VX-1", 1000, 25, [], {}, true))).toEqual([
            [0, 1000],
        ]);
        const c = markedClips(
            "VX-1",
            1000,
            25,
            [],
            { in: 100, out: 251 },
            true,
        );
        expect(spans(c)).toEqual([[100, 251]]);
        expect(c[0]).toMatchObject({
            VXID: "VX-1",
            timebase: 25,
            chapterId: "",
        });
    });

    it("works at 50 fps", () => {
        const c = markedClips("VX-1", 2000, 50, [], { out: 1500 }, true);
        expect(spans(c)).toEqual([[0, 1500]]);
        expect(c[0]!.timebase).toBe(50);
    });

    it("the last frame can be marked", () => {
        const c = markedClips("VX-1", 1000, 25, [], setMarkOut({}, 999), true);
        expect(spans(c)).toEqual([[0, 1000]]);
    });

    // Chapters a 100–300, b 400–600 in a 1000-frame item at 25 fps: gaps
    // 0–100, 300–400, 600–1000 (all over a second).
    const chapters = [chapter("a", 100, 300), chapter("b", 400, 600)];

    it("without marks: as the source card, Keep gaps or not", () => {
        expect(
            spans(markedClips("VX-1", 1000, 25, chapters, {}, false)),
        ).toEqual([
            [100, 300],
            [400, 600],
        ]);
        expect(
            spans(markedClips("VX-1", 1000, 25, chapters, {}, true)),
        ).toEqual([
            [0, 100],
            [100, 300],
            [300, 400],
            [400, 600],
            [600, 1000],
        ]);
    });

    it("with marks: exactly the marked part, cut at chapter edges", () => {
        const c = markedClips(
            "VX-1",
            1000,
            25,
            chapters,
            { in: 200, out: 450 },
            false, // gaps are kept anyway: they were marked
        );
        expect(spans(c)).toEqual([
            [200, 300],
            [300, 400],
            [400, 450],
        ]);
        expect(c.map((x) => x.chapterId)).toEqual(["a", "", "b"]);
    });

    it("a mark inside one chapter gives one clip of it", () => {
        const c = markedClips(
            "VX-1",
            1000,
            25,
            chapters,
            { in: 120, out: 130 },
            true,
        );
        expect(spans(c)).toEqual([[120, 130]]);
        expect(c[0]!.chapterId).toBe("a");
    });

    it("nothing without a frame rate or length", () => {
        expect(markedClips("VX-1", 1000, 0, [], {}, true)).toEqual([]);
        expect(markedClips("VX-1", 0, 25, [], { in: 3 }, true)).toEqual([]);
    });
});
