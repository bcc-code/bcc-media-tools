import { describe, expect, it } from "vitest";
import { buildProgram } from "~/utils/roughCutProgram";
import {
    addChapter,
    chapterBoundaries,
    chapterClips,
    chapterStartInClip,
    chapterUsage,
    chapterEdges,
    chapterSpans,
    clipAt,
    clipDragData,
    clipFromDragData,
    fitClip,
    gapAtTime,
    gapTime,
    insertClip,
    moveClip,
    movedIndex,
    removeChapter,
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

describe("insertClip", () => {
    const a = clip("A", 0, 10);
    const b = clip("B", 0, 10);
    const n = clip("N", 0, 5);
    it("inserts into a gap", () => {
        expect(insertClip([a, b], 0, n)).toEqual([n, a, b]);
        expect(insertClip([a, b], 1, n)).toEqual([a, n, b]);
        expect(insertClip([a, b], 2, n)).toEqual([a, b, n]);
    });
    it("clamps the gap and fills an empty cut", () => {
        expect(insertClip([a], 9, n)).toEqual([a, n]);
        expect(insertClip([a], -1, n)).toEqual([n, a]);
        expect(insertClip([], 0, n)).toEqual([n]);
    });
    it("leaves the list it was given alone", () => {
        const list = [a, b];
        insertClip(list, 1, n);
        expect(list).toEqual([a, b]);
    });
});

describe("clip drag data", () => {
    it("round-trips a clip, bigints included", () => {
        const c = clip("VX-1", 0, 169_800, 50, "ch");
        expect(clipFromDragData(clipDragData(c))).toEqual(c);
    });
    it("rejects data that isn't a usable clip", () => {
        const ok = JSON.parse(clipDragData(clip("VX-1", 0, 10)));
        for (const bad of [
            "",
            "not json",
            "null",
            JSON.stringify({ ...ok, VXID: "" }),
            JSON.stringify({ ...ok, timebase: 0 }),
            JSON.stringify({ ...ok, inSamples: 10 }),
            JSON.stringify({ ...ok, outSamples: "x" }),
            JSON.stringify({ ...ok, inSamples: "10", outSamples: "10" }),
            JSON.stringify({ ...ok, inSamples: "-1" }),
            JSON.stringify({ ...ok, inSamples: "" }),
            JSON.stringify({ ...ok, outSamples: "1.5" }),
            JSON.stringify({ ...ok, outSamples: "1e3" }),
            JSON.stringify({ ...ok, outSamples: "9".repeat(19) }),
            JSON.stringify({ ...ok, timebase: 25.5 }),
            JSON.stringify({ ...ok, timebase: 2 ** 31 }),
        ])
            expect(clipFromDragData(bad), bad).toBeUndefined();
    });
    it("defaults a missing chapter to none", () => {
        const { chapterId: _, ...rest } = JSON.parse(
            clipDragData(clip("VX-1", 0, 10)),
        );
        expect(clipFromDragData(JSON.stringify(rest))?.chapterId).toBe("");
    });
});

describe("fitClip", () => {
    const c = clip("A", 100, 500);
    it("keeps a clip that fits, or with the length unknown", () => {
        expect(fitClip(c, 500)).toBe(c);
        expect(fitClip(c, undefined)).toBe(c);
        expect(fitClip(c, 0)).toBe(c);
    });
    it("pulls the out point in to the end of the source", () => {
        expect(frames([fitClip(c, 300)!])).toEqual([["A", 100, 300]]);
    });
    it("drops a clip that starts at or after the end", () => {
        expect(fitClip(c, 100)).toBeUndefined();
        expect(fitClip(c, 50)).toBeUndefined();
    });
});

describe("gap position", () => {
    // intro 0–2 s, A 2–6 s, B 6–7 s
    const withIntro = buildProgram(
        [clip("A", 100, 200), clip("B", 50, 100, 50)],
        { vxid: "I", fps: 25, durationFrames: 50 },
    );
    it("finds the gap nearest a time, by each clip's middle", () => {
        expect(gapAtTime(withIntro, 2, 0)).toBe(0); // over the intro
        expect(gapAtTime(withIntro, 2, 3.9)).toBe(0);
        expect(gapAtTime(withIntro, 2, 4.1)).toBe(1);
        expect(gapAtTime(withIntro, 2, 6.6)).toBe(2);
    });
    it("places a gap at a clip's start, else after the last clip", () => {
        expect(gapTime(withIntro, 0)).toBe(2);
        expect(gapTime(withIntro, 1)).toBe(6);
        expect(gapTime(withIntro, 2)).toBe(7);
    });
    it("places the only gap after the intro, or at 0", () => {
        const introOnly = buildProgram([], {
            vxid: "I",
            fps: 25,
            durationFrames: 50,
        });
        expect(gapAtTime(introOnly, 0, 1)).toBe(0);
        expect(gapTime(introOnly, 0)).toBe(2);
        const outroOnly = buildProgram([], undefined, {
            vxid: "O",
            fps: 25,
            durationFrames: 50,
        });
        expect(gapTime(outroOnly, 0)).toBe(0);
        expect(gapTime(buildProgram([]), 0)).toBe(0);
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

const make = (c: TimelineClip) => c;
const tagged = (clips: TimelineClip[]) =>
    clips.map((c) => [
        c.VXID,
        Number(c.inSamples),
        Number(c.outSamples),
        c.chapterId,
    ]);

describe("chapterUsage", () => {
    const ch = chapter("a", 100, 200);

    it("is none, partial or full by the meeting clips covering it", () => {
        expect(chapterUsage([], "M", ch, 25)).toEqual({
            usedFrames: 0,
            totalFrames: 100,
            state: "none",
        });
        expect(chapterUsage([clip("M", 150, 300)], "M", ch, 25)).toEqual({
            usedFrames: 50,
            totalFrames: 100,
            state: "partial",
        });
        expect(
            chapterUsage([clip("M", 150, 200), clip("M", 0, 150)], "M", ch, 25)
                .state,
        ).toBe("full");
    });

    it("counts overlapping clips once and ignores other items", () => {
        const clips = [
            clip("M", 100, 160),
            clip("M", 120, 170),
            clip("X", 100, 200),
        ];
        expect(chapterUsage(clips, "M", ch, 25).usedFrames).toBe(70);
    });

    it("converts clips at another timebase to the chapter's frames", () => {
        // 50 fps clip over frames 100..150 at 25 fps
        expect(
            chapterUsage([clip("M", 200, 300, 50)], "M", ch, 25).usedFrames,
        ).toBe(50);
    });
});

describe("addChapter", () => {
    it("adds an unused chapter at the end of an empty cut", () => {
        const out = addChapter([], "M", chapter("a", 100, 200), 25, make);
        expect(tagged(out.clips)).toEqual([["M", 100, 200, "a"]]);
        expect(out.index).toBe(0);
    });

    it("places chapters in meeting order, whatever order they are ticked in", () => {
        let clips: TimelineClip[] = [];
        for (const c of [
            chapter("c", 500, 600),
            chapter("a", 100, 200),
            chapter("b", 300, 400),
        ]) {
            clips = addChapter(clips, "M", c, 25, make).clips;
        }
        expect(tagged(clips).map((c) => c[3])).toEqual(["a", "b", "c"]);
    });

    it("goes after the last meeting clip when nothing later is in the cut", () => {
        const clips = [clip("M", 0, 50), clip("X", 0, 10)];
        const out = addChapter(clips, "M", chapter("a", 100, 200), 25, make);
        expect(out.index).toBe(1);
        expect(tagged(out.clips).map((c) => c[0])).toEqual(["M", "M", "X"]);
    });

    it("goes before the first meeting clip that starts later, past other items", () => {
        const clips = [clip("X", 0, 10), clip("M", 300, 400)];
        const out = addChapter(clips, "M", chapter("a", 100, 200), 25, make);
        expect(out.index).toBe(1);
        expect(frames(out.clips)).toEqual([
            ["X", 0, 10],
            ["M", 100, 200],
            ["M", 300, 400],
        ]);
    });

    it("fills in only the missing parts of a partly used chapter", () => {
        const clips = [clip("M", 130, 160, 25, "a")];
        const out = addChapter(clips, "M", chapter("a", 100, 200), 25, make);
        expect(tagged(out.clips)).toEqual([
            ["M", 100, 130, "a"],
            ["M", 130, 160, "a"],
            ["M", 160, 200, "a"],
        ]);
        expect(out.index).toBe(0);
        expect(
            chapterUsage(out.clips, "M", chapter("a", 100, 200), 25).state,
        ).toBe("full");
    });

    it("changes nothing for a fully used chapter", () => {
        const clips = [clip("M", 0, 300)];
        const out = addChapter(clips, "M", chapter("a", 100, 200), 25, make);
        expect(out.clips).toBe(clips);
        expect(out.index).toBe(-1);
    });
});

describe("removeChapter", () => {
    const ch = chapter("a", 100, 200);

    it("removes, trims and splits meeting clips around the chapter", () => {
        const clips = [
            clip("M", 120, 180, 25, "a"),
            clip("M", 50, 150),
            clip("X", 100, 200),
            clip("M", 0, 300, 25, "b"),
        ];
        expect(tagged(removeChapter(clips, "M", ch, 25))).toEqual([
            ["M", 50, 100, ""],
            ["X", 100, 200, ""],
            ["M", 0, 100, "b"],
            ["M", 200, 300, "b"],
        ]);
    });

    it("untags what is left of a clip added from the chapter", () => {
        const out = removeChapter([clip("M", 150, 250, 25, "a")], "M", ch, 25);
        expect(tagged(out)).toEqual([["M", 200, 250, ""]]);
    });

    it("converts the chapter to a clip's own timebase", () => {
        const out = removeChapter([clip("M", 0, 500, 50)], "M", ch, 25);
        expect(frames(out)).toEqual([
            ["M", 0, 200],
            ["M", 400, 500],
        ]);
    });

    it("returns the same array when the chapter isn't in the cut", () => {
        const clips = [clip("M", 0, 100), clip("X", 100, 200)];
        expect(removeChapter(clips, "M", ch, 25)).toBe(clips);
    });
});

describe("chapterClips", () => {
    it("lists the meeting clips that hold part of the chapter, in cut order", () => {
        const clips = [
            clip("M", 150, 250),
            clip("X", 100, 200),
            clip("M", 0, 100),
            clip("M", 90, 120, 25, "a"),
            clip("M", 400, 500, 50), // frames 200..250 at 25 fps
        ];
        expect(chapterClips(clips, "M", chapter("a", 100, 200), 25)).toEqual([
            0, 3,
        ]);
        expect(chapterClips(clips, "M", chapter("b", 220, 300), 25)).toEqual([
            0, 4,
        ]);
        expect(chapterClips(clips, "M", chapter("c", 600, 700), 25)).toEqual(
            [],
        );
    });
});

describe("chapterStartInClip", () => {
    const program = buildProgram([clip("M", 0, 50), clip("M", 150, 250)]);

    it("is the chapter's start in the clip, in program seconds", () => {
        // clip 1 starts at 2 s; the chapter starts 50 frames into it
        expect(chapterStartInClip(program, 1, chapter("a", 200, 300), 25)).toBe(
            4,
        );
    });

    it("is the clip's start when the clip begins inside the chapter", () => {
        expect(chapterStartInClip(program, 1, chapter("a", 100, 300), 25)).toBe(
            2,
        );
    });

    it("is undefined for a clip that isn't there", () => {
        expect(
            chapterStartInClip(program, 5, chapter("a", 0, 10), 25),
        ).toBeUndefined();
    });
});
