import { create } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { describe, expect, it, vi } from "vitest";
import { useRoughCut } from "~/composables/useRoughCut";
import {
    RoughCutSchema,
    RoughCutSegmentSchema,
    type RoughCut,
    type RoughCutSegment,
} from "~~/src/gen/api/v1/api_pb";
import { removeClip, splitClip } from "~/utils/roughCutTimeline";
import { spans } from "./helpers/roughCut";

const DEBOUNCE = 1;
const settled = () => new Promise((r) => setTimeout(r, DEBOUNCE + 10));

function seg(inFrames: number, outFrames: number): RoughCutSegment {
    return create(RoughCutSegmentSchema, {
        VXID: "VX-M",
        inSamples: BigInt(inFrames),
        outSamples: BigInt(outFrames),
        timebase: 25,
    });
}

function draft(): RoughCut {
    return create(RoughCutSchema, {
        id: "rc1",
        title: "Søndag",
        sourceVxid: "VX-M",
        introVxid: "VX-I",
        version: 3n,
        segments: [seg(0, 100), seg(200, 300)],
    });
}

type SaveRequest = { version: bigint; segments: RoughCutSegment[] };

function setup(save?: (req: SaveRequest) => Promise<{ version: bigint }>) {
    const saveRoughCut = vi.fn(
        save ?? (async (req: SaveRequest) => ({ version: req.version + 1n })),
    );
    const onTake = vi.fn();
    const rc = useRoughCut({
        api: { saveRoughCut } as never,
        debounceMs: DEBOUNCE,
        historyLimit: 3,
        onTake,
    });
    rc.reset(draft());
    return { ...rc, saveRoughCut, onTake };
}

describe("editing", () => {
    it("applies an edit and selects as asked", () => {
        const rc = setup();
        expect(rc.apply(splitClip(rc.segments.value, 0, 50), 1)).toBe(true);
        expect(spans(rc.segments.value)).toEqual([
            [0, 50],
            [50, 100],
            [200, 300],
        ]);
        expect(rc.selected.value).toBe(1);
    });

    it("ignores an edit that changed nothing", () => {
        const rc = setup();
        expect(rc.apply(splitClip(rc.segments.value, 0, 0))).toBe(false);
        expect(rc.canUndo.value).toBe(false);
    });

    it("keeps the selection within the clips", () => {
        const rc = setup();
        rc.selected.value = 1;
        rc.apply(removeClip(rc.segments.value, 1));
        expect(rc.selected.value).toBe(0);
        rc.apply(removeClip(rc.segments.value, 0));
        expect(rc.selected.value).toBe(-1);
    });
});

describe("reset", () => {
    it("starts over with the draft as loaded", () => {
        const rc = setup();
        rc.apply(splitClip(rc.segments.value, 0, 50), 1);
        rc.reset(draft());
        expect(rc.segments.value).toHaveLength(2);
        expect(rc.selected.value).toBe(-1);
        expect(rc.canUndo.value).toBe(false);
        expect(rc.dirty.value).toBe(false);
    });
});

describe("undo and redo", () => {
    it("steps back and forward through edits", () => {
        const rc = setup();
        rc.apply(splitClip(rc.segments.value, 0, 50));
        rc.apply(removeClip(rc.segments.value, 2));
        expect(rc.segments.value).toHaveLength(2);

        expect(rc.undo()).toBe(true);
        expect(rc.segments.value).toHaveLength(3);
        expect(rc.undo()).toBe(true);
        expect(spans(rc.segments.value)).toEqual([
            [0, 100],
            [200, 300],
        ]);
        expect(rc.undo()).toBe(false);

        expect(rc.redo()).toBe(true);
        expect(rc.redo()).toBe(true);
        expect(rc.segments.value).toHaveLength(2);
        expect(rc.redo()).toBe(false);
    });

    it("drops redo after a new edit", () => {
        const rc = setup();
        rc.apply(splitClip(rc.segments.value, 0, 50));
        rc.undo();
        rc.apply(removeClip(rc.segments.value, 0));
        expect(rc.canRedo.value).toBe(false);
    });

    it("keeps at most historyLimit steps", () => {
        const rc = setup();
        // each split cuts the first clip shorter
        for (const f of [40, 30, 20, 10]) {
            rc.apply(splitClip(rc.segments.value, 0, f));
        }
        let steps = 0;
        while (rc.undo()) steps++;
        expect(steps).toBe(3);
    });
});

describe("intro and outro", () => {
    it("chooses them as undo steps, together with clip edits", () => {
        const rc = setup();
        expect(rc.setOutro("VX-O")).toBe(true);
        expect(rc.setIntro("")).toBe(true);
        rc.apply(removeClip(rc.segments.value, 0));
        expect(rc.setIntro("")).toBe(false);

        expect(rc.undo()).toBe(true);
        expect(rc.segments.value).toHaveLength(2);
        expect(rc.introVxid.value).toBe("");
        rc.undo();
        expect(rc.introVxid.value).toBe("VX-I");
        expect(rc.outroVxid.value).toBe("VX-O");
        rc.undo();
        expect(rc.outroVxid.value).toBe("");
        expect(rc.canUndo.value).toBe(false);

        rc.redo();
        rc.redo();
        expect(rc.introVxid.value).toBe("");
        expect(rc.outroVxid.value).toBe("VX-O");
        rc.redo();
        expect(rc.segments.value).toHaveLength(1);
    });

    it("saves the choice like an edit", async () => {
        const rc = setup();
        rc.setOutro("VX-O");
        expect(rc.dirty.value).toBe(true);
        await settled();
        const req = rc.saveRoughCut.mock.calls[0]![0] as unknown as {
            introVxid: string;
            outroVxid: string;
        };
        expect(req.introVxid).toBe("VX-I");
        expect(req.outroVxid).toBe("VX-O");
    });

    it("takes them from a draft saved elsewhere", () => {
        const rc = setup();
        const remote = draft();
        remote.version = 4n;
        remote.introVxid = "";
        remote.outroVxid = "VX-O2";
        expect(rc.receive(remote)).toBe(true);
        expect(rc.introVxid.value).toBe("");
        expect(rc.outroVxid.value).toBe("VX-O2");
    });
});

describe("saving", () => {
    it("saves shortly after an edit, with the version, then the new one", async () => {
        const rc = setup();
        rc.apply(splitClip(rc.segments.value, 0, 50));
        await settled();
        expect(rc.saveRoughCut).toHaveBeenCalledTimes(1);
        const req = rc.saveRoughCut.mock.calls[0]![0] as SaveRequest & {
            id: string;
            title: string;
            introVxid: string;
        };
        expect(req.id).toBe("rc1");
        expect(req.version).toBe(3n);
        expect(req.title).toBe("Søndag");
        expect(req.introVxid).toBe("VX-I");
        expect(spans(req.segments)).toHaveLength(3);
        expect(rc.version.value).toBe(4n);
        expect(rc.dirty.value).toBe(false);

        rc.undo();
        await settled();
        const second = rc.saveRoughCut.mock.calls[1]![0] as SaveRequest;
        expect(second.version).toBe(4n);
        expect(spans(second.segments)).toHaveLength(2);
    });

    it("saves edits made during a save right after it", async () => {
        let release!: () => void;
        const rc = setup(
            (req) =>
                new Promise((resolve) => {
                    release = () => resolve({ version: req.version + 1n });
                }),
        );
        rc.apply(splitClip(rc.segments.value, 0, 50));
        await settled();
        expect(rc.saving.value).toBe(true);
        rc.apply(removeClip(rc.segments.value, 0));
        await settled();
        expect(rc.saveRoughCut).toHaveBeenCalledTimes(1);

        release();
        await settled();
        expect(rc.saveRoughCut).toHaveBeenCalledTimes(2);
        const second = rc.saveRoughCut.mock.calls[1]![0] as SaveRequest;
        expect(second.version).toBe(4n);
        expect(spans(second.segments)).toHaveLength(2);
        release();
        await settled();
        expect(rc.dirty.value).toBe(false);
    });

    it("reports a failed save and tries again", async () => {
        let fail = true;
        const rc = setup(async (req) => {
            if (fail) throw new ConnectError("down", Code.Unavailable);
            return { version: req.version + 1n };
        });
        rc.apply(splitClip(rc.segments.value, 0, 50));
        await settled();
        expect(rc.saveError.value).toBe("failed");
        expect(rc.dirty.value).toBe(true);

        fail = false;
        rc.retry();
        await settled();
        expect(rc.saveError.value).toBe("");
        expect(rc.dirty.value).toBe(false);
        expect(rc.version.value).toBe(4n);
    });

    it("stops saving once the draft was saved elsewhere", async () => {
        const rc = setup(async () => {
            throw new ConnectError("stale", Code.Aborted);
        });
        rc.apply(splitClip(rc.segments.value, 0, 50));
        await settled();
        expect(rc.saveError.value).toBe("stale");
        rc.apply(removeClip(rc.segments.value, 0));
        await settled();
        expect(rc.saveRoughCut).toHaveBeenCalledTimes(1);
    });
});

describe("title", () => {
    it("saves a new title, trimmed, without an undo step", async () => {
        const rc = setup();
        rc.setTitle("  Søndag, kutt  ");
        expect(rc.title.value).toBe("Søndag, kutt");
        expect(rc.canUndo.value).toBe(false);
        await settled();
        const req = rc.saveRoughCut.mock.calls[0]![0] as SaveRequest & {
            title: string;
        };
        expect(req.title).toBe("Søndag, kutt");
    });

    it("saves nothing when the title is the same", async () => {
        const rc = setup();
        rc.setTitle("Søndag ");
        await settled();
        expect(rc.saveRoughCut).not.toHaveBeenCalled();
    });
});

describe("sources", () => {
    type SourcesRequest = SaveRequest & {
        sources: { vxid: string; keepGaps: boolean }[];
    };
    const sent = (rc: ReturnType<typeof setup>, call = 0) =>
        (rc.saveRoughCut.mock.calls[call]![0] as SourcesRequest).sources;

    it("adds videos once each, as undo steps, saved after the meeting", async () => {
        const rc = setup();
        expect(rc.addSource("VX-B")).toBe(true);
        expect(rc.addSource("VX-B")).toBe(false);
        expect(rc.addSource("VX-M")).toBe(false);
        expect(rc.addSource("VX-C")).toBe(true);
        expect(rc.otherSources.value).toEqual(["VX-B", "VX-C"]);
        await settled();
        // The meeting first; Keep gaps on by default.
        expect(sent(rc)).toEqual([
            { vxid: "VX-M", keepGaps: true },
            { vxid: "VX-B", keepGaps: true },
            { vxid: "VX-C", keepGaps: true },
        ]);
        rc.undo();
        expect(rc.otherSources.value).toEqual(["VX-B"]);
        rc.redo();
        expect(rc.otherSources.value).toEqual(["VX-B", "VX-C"]);
    });

    it("takes a video out with its clips, as one undo step", () => {
        const rc = setup();
        rc.addSource("VX-B");
        rc.addSource("VX-C");
        const fromB = { ...seg(0, 10), VXID: "VX-B" } as RoughCutSegment;
        const meeting = rc.segments.value;
        rc.apply([meeting[0]!, fromB, meeting[1]!]);
        const withB = rc.segments.value;

        expect(rc.takeOutSource("VX-B")).toBe(true);
        expect(rc.takeOutSource("VX-B")).toBe(false);
        expect(rc.otherSources.value).toEqual(["VX-C"]);
        expect(rc.segments.value).toEqual(meeting);

        // Undo brings both back, in their places.
        rc.undo();
        expect(rc.otherSources.value).toEqual(["VX-B", "VX-C"]);
        expect(rc.segments.value).toBe(withB);
        rc.redo();
        expect(rc.otherSources.value).toEqual(["VX-C"]);
    });

    it("forgets a video's Keep gaps when it is taken out", () => {
        const rc = setup();
        rc.addSource("VX-B");
        rc.setKeepGaps("VX-B", false, rc.segments.value);
        expect(rc.keepGaps("VX-B")).toBe(false);
        rc.takeOutSource("VX-B");
        // Added again: on, like any new video.
        rc.addSource("VX-B");
        expect(rc.keepGaps("VX-B")).toBe(true);
        // Undo goes back to before it was added again, then to the video
        // with its setting.
        rc.undo();
        rc.undo();
        expect(rc.otherSources.value).toEqual(["VX-B"]);
        expect(rc.keepGaps("VX-B")).toBe(false);
    });

    it("keeps a video listed when its clips are deleted", () => {
        const rc = setup();
        const fromF = { ...seg(0, 10), VXID: "VX-F" } as RoughCutSegment;
        const meeting = rc.segments.value;
        rc.apply([...meeting, fromF]);
        expect(rc.otherSources.value).toEqual(["VX-F"]);
        rc.apply(meeting);
        expect(rc.otherSources.value).toEqual(["VX-F"]);
        // Undoing the clip that brought it in takes it away again.
        rc.undo();
        rc.undo();
        expect(rc.otherSources.value).toEqual([]);
    });

    it("switches Keep gaps per source with its clips, as one undo step", async () => {
        const rc = setup();
        rc.addSource("VX-B");
        const before = rc.segments.value;
        const withoutGap = [before[0]!];
        expect(rc.setKeepGaps("VX-M", false, withoutGap)).toBe(true);
        expect(rc.keepGaps("VX-M")).toBe(false);
        expect(rc.keepGaps("VX-B")).toBe(true);
        expect(rc.segments.value).toEqual(withoutGap);
        await settled();
        expect(sent(rc).map((s) => s.keepGaps)).toEqual([false, true]);

        rc.undo();
        expect(rc.keepGaps("VX-M")).toBe(true);
        expect(rc.segments.value).toBe(before);
        rc.redo();
        expect(rc.keepGaps("VX-M")).toBe(false);
        expect(rc.segments.value).toEqual(withoutGap);
        // Undo doesn't take the source off the panel.
        rc.undo();
        expect(rc.otherSources.value).toEqual(["VX-B"]);
    });

    it("saves the videos the cut has clips from, not the intro", async () => {
        const rc = setup();
        const fromF = { ...seg(0, 10), VXID: "VX-F" } as RoughCutSegment;
        const intro = { ...seg(0, 10), VXID: "VX-I" } as RoughCutSegment;
        rc.apply([...rc.segments.value, fromF, intro]);
        await settled();
        expect(sent(rc)).toEqual([
            { vxid: "VX-M", keepGaps: true },
            { vxid: "VX-F", keepGaps: true },
        ]);
    });

    it("takes them from a draft saved elsewhere", () => {
        const rc = setup();
        rc.receive({
            ...draft(),
            version: 9n,
            sources: [
                { vxid: "VX-M", keepGaps: false },
                { vxid: "VX-D", keepGaps: true },
            ],
        } as unknown as RoughCut);
        expect(rc.otherSources.value).toEqual(["VX-D"]);
        expect(rc.keepGaps("VX-M")).toBe(false);
        expect(rc.keepGaps("VX-D")).toBe(true);
    });
});

describe("flush", () => {
    it("saves pending edits at once and reports saved", async () => {
        const rc = setup();
        rc.setTitle("Nytt");
        expect(await rc.flush()).toBe(true);
        expect(rc.saveRoughCut).toHaveBeenCalledTimes(1);
        expect(rc.version.value).toBe(4n);
        expect(rc.dirty.value).toBe(false);
    });

    it("waits for a save on its way and the edits made meanwhile", async () => {
        const releases: (() => void)[] = [];
        const rc = setup(
            (req) =>
                new Promise((resolve) => {
                    releases.push(() => resolve({ version: req.version + 1n }));
                }),
        );
        rc.apply(splitClip(rc.segments.value, 0, 50));
        await settled();
        expect(rc.saving.value).toBe(true);
        rc.setTitle("Nytt");
        let done: boolean | undefined;
        void rc.flush().then((ok) => (done = ok));
        releases.shift()!();
        await settled();
        expect(done).toBeUndefined();
        expect(rc.saveRoughCut).toHaveBeenCalledTimes(2);
        releases.shift()!();
        await settled();
        expect(done).toBe(true);
        expect(rc.version.value).toBe(5n);
    });

    it("tries a failed save again, and reports a failure", async () => {
        let fail = true;
        const rc = setup(async (req) => {
            if (fail) throw new ConnectError("down", Code.Unavailable);
            return { version: req.version + 1n };
        });
        rc.setTitle("Nytt");
        expect(await rc.flush()).toBe(false);
        expect(rc.saveError.value).toBe("failed");
        fail = false;
        expect(await rc.flush()).toBe(true);
        expect(rc.saveError.value).toBe("");
    });

    it("reports a stale draft", async () => {
        const rc = setup(async () => {
            throw new ConnectError("stale", Code.Aborted);
        });
        rc.setTitle("Nytt");
        expect(await rc.flush()).toBe(false);
        expect(rc.saveError.value).toBe("stale");
    });

    it("is saved already when nothing changed", async () => {
        const rc = setup();
        expect(await rc.flush()).toBe(true);
        expect(rc.saveRoughCut).not.toHaveBeenCalled();
    });
});

describe("drafts saved elsewhere", () => {
    function remote(version: bigint, ...segments: RoughCutSegment[]) {
        return create(RoughCutSchema, {
            ...draft(),
            version,
            segments,
            updatedBy: "kari@bcc.media",
        });
    }

    it("takes a newer draft when nothing here is unsaved, without history", async () => {
        const rc = setup();
        rc.apply(splitClip(rc.segments.value, 0, 50));
        await settled();
        expect(rc.version.value).toBe(4n);
        expect(rc.canUndo.value).toBe(true);

        expect(rc.receive(remote(5n, seg(10, 20)))).toBe(true);
        expect(spans(rc.segments.value)).toEqual([[10, 20]]);
        expect(rc.version.value).toBe(5n);
        expect(rc.canUndo.value).toBe(false);
        expect(rc.dirty.value).toBe(false);
    });

    it("ignores its own save coming back and older drafts", async () => {
        const rc = setup();
        rc.apply(splitClip(rc.segments.value, 0, 50));
        await settled();
        expect(rc.version.value).toBe(4n);
        expect(rc.receive(remote(4n, seg(10, 20)))).toBe(false);
        expect(rc.receive(remote(2n, seg(10, 20)))).toBe(false);
        expect(rc.segments.value).toHaveLength(3);
        expect(rc.canUndo.value).toBe(true);
    });

    it("ignores another draft", () => {
        const rc = setup();
        const other = remote(9n, seg(10, 20));
        other.id = "rc2";
        expect(rc.receive(other)).toBe(false);
        expect(rc.segments.value).toHaveLength(2);
    });

    it("saves unsaved edits over a newer draft: the last save wins", async () => {
        const rc = setup(async (req) => {
            if (req.version < 5n) throw new ConnectError("stale", Code.Aborted);
            return { version: req.version + 1n };
        });
        rc.apply(splitClip(rc.segments.value, 0, 50));
        expect(rc.receive(remote(5n, seg(10, 20)))).toBe(false);
        expect(rc.segments.value).toHaveLength(3);
        await settled();
        expect(rc.saveRoughCut).toHaveBeenCalledTimes(1);
        expect(rc.saveRoughCut.mock.calls[0]![0].version).toBe(5n);
        expect(rc.version.value).toBe(6n);
        expect(rc.saveError.value).toBe("");
    });

    it("saves again over a draft saved while its own save was on the way", async () => {
        let release!: () => void;
        const rc = setup(
            (req) =>
                new Promise((resolve, reject) => {
                    release = () =>
                        req.version < 5n
                            ? reject(new ConnectError("stale", Code.Aborted))
                            : resolve({ version: req.version + 1n });
                }),
        );
        rc.apply(splitClip(rc.segments.value, 0, 50));
        await settled();
        expect(rc.saving.value).toBe(true);
        expect(rc.receive(remote(5n, seg(10, 20)))).toBe(false);
        release();
        await settled();
        expect(rc.saveRoughCut).toHaveBeenCalledTimes(2);
        expect(rc.saveRoughCut.mock.calls[1]![0].version).toBe(5n);
        expect(spans(rc.saveRoughCut.mock.calls[1]![0].segments)).toHaveLength(
            3,
        );
        release();
        await settled();
        expect(rc.version.value).toBe(6n);
        expect(rc.saveError.value).toBe("");
        expect(rc.dirty.value).toBe(false);
    });

    it("keeps the selection, within the new clips", () => {
        const rc = setup();
        rc.selected.value = 1;
        rc.receive(remote(5n, seg(10, 20), seg(30, 40)));
        expect(rc.selected.value).toBe(1);
        rc.receive(remote(6n, seg(10, 20)));
        expect(rc.selected.value).toBe(0);
        expect(rc.onTake).toHaveBeenCalledTimes(2);
    });

    it("takes a draft that arrived during its own save once that save is through", async () => {
        let release!: () => void;
        const rc = setup(
            (req) =>
                new Promise((resolve) => {
                    release = () => resolve({ version: req.version + 1n });
                }),
        );
        rc.apply(splitClip(rc.segments.value, 0, 50));
        await settled();
        expect(rc.saving.value).toBe(true);
        // Saved elsewhere over this tab's save (v4), before its answer came.
        expect(rc.receive(remote(5n, seg(10, 20)))).toBe(false);
        release();
        await settled();
        expect(rc.saveRoughCut).toHaveBeenCalledTimes(1);
        expect(rc.version.value).toBe(5n);
        expect(spans(rc.segments.value)).toEqual([[10, 20]]);
        expect(rc.onTake).toHaveBeenCalledTimes(1);
    });

    it("waits while held, then takes the newest draft", () => {
        const rc = setup();
        rc.hold(true);
        expect(rc.receive(remote(5n, seg(10, 20)))).toBe(false);
        expect(rc.receive(remote(6n, seg(30, 40)))).toBe(false);
        expect(rc.segments.value).toHaveLength(2);
        rc.hold(false);
        expect(rc.version.value).toBe(6n);
        expect(spans(rc.segments.value)).toEqual([[30, 40]]);
        expect(rc.onTake).toHaveBeenCalledTimes(1);
    });

    it("saves an edit made while held over the draft that waited", async () => {
        const rc = setup();
        rc.hold(true);
        rc.receive(remote(5n, seg(10, 20)));
        rc.apply(splitClip(rc.segments.value, 0, 50));
        rc.hold(false);
        expect(rc.segments.value).toHaveLength(3);
        await settled();
        expect(rc.saveRoughCut.mock.calls[0]![0].version).toBe(5n);
        expect(rc.version.value).toBe(6n);
        expect(rc.onTake).not.toHaveBeenCalled();
    });

    it("recovers from a stale save once it hears of the newer draft", async () => {
        const rc = setup(async (req) => {
            if (req.version < 5n) throw new ConnectError("stale", Code.Aborted);
            return { version: req.version + 1n };
        });
        rc.apply(splitClip(rc.segments.value, 0, 50));
        await settled();
        expect(rc.saveError.value).toBe("stale");

        expect(rc.receive(remote(5n, seg(10, 20)))).toBe(false);
        await settled();
        expect(rc.saveError.value).toBe("");
        expect(rc.version.value).toBe(6n);
        expect(rc.segments.value).toHaveLength(3);
    });
});

describe("deleted draft", () => {
    it("stops saving and editing once told the draft is gone", async () => {
        const rc = setup();
        rc.apply(splitClip(rc.segments.value, 0, 50));
        rc.markDeleted();
        await settled();
        expect(rc.saveRoughCut).not.toHaveBeenCalled();
        expect(rc.saveError.value).toBe("deleted");
        expect(rc.readOnly.value).toBe(true);

        expect(rc.apply(removeClip(rc.segments.value, 0))).toBe(false);
        expect(rc.setIntro("")).toBe(false);
        expect(rc.setOutro("VX-O")).toBe(false);
        expect(rc.addSource("VX-O")).toBe(false);
        expect(rc.takeOutSource("VX-M")).toBe(false);
        expect(rc.setKeepGaps("VX-M", false, rc.segments.value)).toBe(false);
        expect(rc.undo()).toBe(false);
        expect(rc.canUndo.value).toBe(false);
        rc.setTitle("Nytt");
        expect(rc.title.value).toBe("Søndag");
        expect(spans(rc.segments.value)).toEqual([
            [0, 50],
            [50, 100],
            [200, 300],
        ]);

        const newer = create(RoughCutSchema, { ...draft(), version: 9n });
        expect(rc.receive(newer)).toBe(false);
        expect(await rc.flush()).toBe(false);
        expect(rc.saveRoughCut).not.toHaveBeenCalled();
    });

    it("takes a save that finds the draft gone as deleted", async () => {
        const rc = setup(async () => {
            throw new ConnectError("gone", Code.NotFound);
        });
        rc.apply(splitClip(rc.segments.value, 0, 50));
        await settled();
        expect(rc.saveError.value).toBe("deleted");
        rc.retry();
        rc.apply(removeClip(rc.segments.value, 0));
        await settled();
        expect(rc.saveRoughCut).toHaveBeenCalledTimes(1);
    });
});
