import { describe, expect, it } from "vitest";
import { buildProgram } from "~/utils/roughCutProgram";
import {
    chapterBoundaries,
    chapterEdges,
    chapterSpans,
    clipAt,
    moveClip,
    movedIndex,
    removeClip,
    rulerStep,
    snapTime,
    splitClip,
    trimClip,
    type TimelineChapter,
    type TimelineClip,
} from "~/utils/roughCutTimeline";

function clip(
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

const frames = (clips: TimelineClip[]) =>
    clips.map((c) => [c.VXID, Number(c.inSamples), Number(c.outSamples)]);

function chapter(id: string, inFrames: number, outFrames: number) {
    return {
        id,
        title: id.toUpperCase(),
        inFrames: BigInt(inFrames),
        outFrames: BigInt(outFrames),
    } satisfies TimelineChapter;
}

describe("splitClip", () => {
    it("splits a clip in two at a frame inside it, keeping its chapter", () => {
        const clips = [clip("A", 100, 200, 25, "ch1"), clip("B", 0, 50)];
        const out = splitClip(clips, 0, 150);
        expect(frames(out)).toEqual([
            ["A", 100, 150],
            ["A", 150, 200],
            ["B", 0, 50],
        ]);
        expect(out.map((c) => c.chapterId)).toEqual(["ch1", "ch1", ""]);
        expect(frames(clips)).toEqual([
            ["A", 100, 200],
            ["B", 0, 50],
        ]);
    });

    it("leaves the clips alone at or outside the clip's ends", () => {
        const clips = [clip("A", 100, 200)];
        expect(splitClip(clips, 0, 100)).toBe(clips);
        expect(splitClip(clips, 0, 200)).toBe(clips);
        expect(splitClip(clips, 0, 50)).toBe(clips);
        expect(splitClip(clips, 3, 150)).toBe(clips);
    });
});

describe("removeClip", () => {
    it("removes a clip and closes the gap", () => {
        const clips = [clip("A", 0, 10), clip("B", 0, 10), clip("C", 0, 10)];
        expect(frames(removeClip(clips, 1)).map((c) => c[0])).toEqual([
            "A",
            "C",
        ]);
        expect(removeClip(clips, 5)).toBe(clips);
    });
});

describe("trimClip", () => {
    const clips = [clip("A", 100, 200), clip("B", 0, 50)];

    it("moves the in point within the clip", () => {
        expect(frames(trimClip(clips, 0, "in", 120, 1000))[0]).toEqual([
            "A",
            120,
            200,
        ]);
        // not past the source start
        expect(frames(trimClip(clips, 0, "in", -40, 1000))[0]).toEqual([
            "A",
            0,
            200,
        ]);
        // at least one frame long
        expect(frames(trimClip(clips, 0, "in", 400, 1000))[0]).toEqual([
            "A",
            199,
            200,
        ]);
    });

    it("moves the out point within the source", () => {
        expect(frames(trimClip(clips, 0, "out", 300, 1000))[0]).toEqual([
            "A",
            100,
            300,
        ]);
        expect(frames(trimClip(clips, 0, "out", 5000, 1000))[0]).toEqual([
            "A",
            100,
            1000,
        ]);
        expect(frames(trimClip(clips, 0, "out", 50, 1000))[0]).toEqual([
            "A",
            100,
            101,
        ]);
    });

    it("only shortens when the source length is unknown", () => {
        expect(trimClip(clips, 0, "out", 5000)).toBe(clips);
        expect(frames(trimClip(clips, 0, "out", 150))[0]).toEqual([
            "A",
            100,
            150,
        ]);
    });

    it("returns the same clips when nothing moves", () => {
        expect(trimClip(clips, 0, "in", 100, 1000)).toBe(clips);
        expect(trimClip(clips, 0, "out", 200, 1000)).toBe(clips);
        expect(trimClip(clips, 9, "out", 300, 1000)).toBe(clips);
    });
});

describe("moveClip", () => {
    const clips = ["A", "B", "C", "D"].map((v) => clip(v, 0, 10));
    const order = (c: TimelineClip[]) => c.map((x) => x.VXID).join("");

    it("moves a clip into a gap", () => {
        expect(order(moveClip(clips, 0, 4))).toBe("BCDA");
        expect(order(moveClip(clips, 0, 2))).toBe("BACD");
        expect(order(moveClip(clips, 3, 0))).toBe("DABC");
        expect(order(moveClip(clips, 2, 1))).toBe("ACBD");
    });

    it("leaves the clips alone when the clip lands where it is", () => {
        expect(moveClip(clips, 1, 1)).toBe(clips);
        expect(moveClip(clips, 1, 2)).toBe(clips);
        expect(moveClip(clips, 7, 0)).toBe(clips);
    });

    it("gives the clip's new index", () => {
        expect(movedIndex(0, 4)).toBe(3);
        expect(movedIndex(3, 0)).toBe(0);
        expect(movedIndex(2, 1)).toBe(1);
    });
});

describe("clipAt", () => {
    const program = buildProgram(
        [clip("A", 100, 200), clip("B", 50, 100, 50)],
        { vxid: "I", fps: 25, durationFrames: 50 },
    );

    it("finds the clip and source frame at a program time", () => {
        // intro 0–2 s, A 2–6 s, B 6–7 s
        expect(clipAt(program, 2)).toEqual({ clipIndex: 0, frame: 100 });
        expect(clipAt(program, 3.5)).toEqual({ clipIndex: 0, frame: 137 });
        expect(clipAt(program, 6.5)).toEqual({ clipIndex: 1, frame: 75 });
    });

    it("gives nothing over the intro", () => {
        expect(clipAt(program, 1)).toBeUndefined();
        expect(clipAt(buildProgram([]), 0)).toBeUndefined();
    });

    it("stays on the clip's last frame at the very end", () => {
        expect(clipAt(program, 99)).toEqual({ clipIndex: 1, frame: 99 });
    });
});

describe("chapterSpans", () => {
    const chapters = [chapter("a", 0, 500), chapter("b", 500, 1000)];

    it("shows the part of each chapter in each meeting clip", () => {
        const program = buildProgram([
            clip("M", 400, 600),
            clip("X", 0, 100),
            clip("M", 900, 1100),
        ]);
        // M 400–600 = 0–8 s, X = 8–12 s, M 900–1100 = 12–20 s
        expect(chapterSpans(program, "M", chapters, 25)).toEqual([
            {
                id: "a",
                title: "A",
                startSec: 0,
                endSec: 4,
                startsHere: false,
                endsHere: true,
            },
            {
                id: "b",
                title: "B",
                startSec: 4,
                endSec: 8,
                startsHere: true,
                endsHere: false,
            },
            {
                id: "b",
                title: "B",
                startSec: 12,
                endSec: 16,
                startsHere: false,
                endsHere: true,
            },
        ]);
    });

    it("joins one chapter across clips that follow on", () => {
        // a split clip: two clips back to back in the same chapter
        const program = buildProgram([clip("M", 0, 200), clip("M", 200, 500)]);
        expect(chapterSpans(program, "M", chapters, 25)).toEqual([
            {
                id: "a",
                title: "A",
                startSec: 0,
                endSec: 20,
                startsHere: true,
                endsHere: true,
            },
        ]);
    });

    it("keeps a chapter apart where the cut skips part of it", () => {
        // 200–300 is cut out of chapter a: two spans, each cut off at the cut
        const program = buildProgram([clip("M", 0, 200), clip("M", 300, 500)]);
        expect(
            chapterSpans(program, "M", chapters, 25).map((s) => [
                s.id,
                s.startSec,
                s.endSec,
                s.startsHere,
                s.endsHere,
            ]),
        ).toEqual([
            ["a", 0, 8, true, false],
            ["a", 8, 16, false, true],
        ]);
    });

    it("converts chapter frames to the clip's frame rate", () => {
        const program = buildProgram([clip("M", 0, 1000, 50)]);
        const spans = chapterSpans(program, "M", chapters, 25);
        expect(spans.map((s) => [s.id, s.startSec, s.endSec])).toEqual([
            ["a", 0, 20],
        ]);
    });

    it("shows nothing for other items or an unknown frame rate", () => {
        const program = buildProgram([clip("X", 0, 500)]);
        expect(chapterSpans(program, "M", chapters, 25)).toEqual([]);
        expect(
            chapterSpans(buildProgram([clip("M", 0, 500)]), "M", chapters, 0),
        ).toEqual([]);
    });
});

describe("chapterBoundaries", () => {
    it("gives the chapters' own starts and ends in the cut, not cut-off edges", () => {
        const chapters = [chapter("a", 0, 500), chapter("b", 500, 1000)];
        // M 400–600 = 0–8 s: a ends at 4 s, b starts at 4 s; the cut-off
        // edges at 0 s and 8 s are clip edges, not chapter boundaries
        const program = buildProgram([clip("M", 400, 600)]);
        expect(
            chapterBoundaries(chapterSpans(program, "M", chapters, 25)),
        ).toEqual([4, 4]);
        // the whole of a: both of its ends
        const whole = buildProgram([clip("M", 0, 500)]);
        expect(
            chapterBoundaries(chapterSpans(whole, "M", chapters, 25)),
        ).toEqual([0, 20]);
    });
});

describe("chapterEdges", () => {
    const chapters = [chapter("a", 0, 500), chapter("b", 500, 1000)];

    it("places chapter edges where a trimmed clip would put them", () => {
        // intro 0–2 s, then M 250–750 at 25 fps from 2 s
        const program = buildProgram([clip("M", 250, 750)], {
            vxid: "I",
            fps: 25,
            durationFrames: 50,
        });
        const entry = program.entries[1]!;
        // frame 0 is 10 s before the clip's in point: 2 - 10 = -8 s
        expect(chapterEdges(entry, "M", chapters, 25)).toEqual([
            -8, 12, 12, 32,
        ]);
    });

    it("converts chapter frames to the clip's frame rate", () => {
        const entry = buildProgram([clip("M", 0, 1000, 50)]).entries[0]!;
        expect(chapterEdges(entry, "M", chapters, 25)).toEqual([0, 20, 20, 40]);
    });

    it("gives none for other items, the intro or an unknown frame rate", () => {
        const program = buildProgram([clip("X", 0, 100)], {
            vxid: "M",
            fps: 25,
            durationFrames: 50,
        });
        expect(chapterEdges(program.entries[0]!, "M", chapters, 25)).toEqual(
            [],
        );
        expect(chapterEdges(program.entries[1]!, "M", chapters, 25)).toEqual(
            [],
        );
        expect(chapterEdges(program.entries[1]!, "X", chapters, 0)).toEqual([]);
    });
});

describe("snapTime", () => {
    it("snaps to the nearest target within the tolerance", () => {
        expect(snapTime(10.1, [5, 10, 10.15], 0.2)).toBe(10.15);
        expect(snapTime(10.1, [5, 11], 0.2)).toBe(10.1);
        expect(snapTime(4.9, [5], 0.1)).toBe(5);
    });
});

describe("rulerStep", () => {
    it("keeps labels apart", () => {
        expect(rulerStep(100)).toBe(1);
        expect(rulerStep(10)).toBe(10);
        expect(rulerStep(1)).toBe(120);
        expect(rulerStep(0.01)).toBe(3600);
        expect(rulerStep(0)).toBe(3600);
    });
});
