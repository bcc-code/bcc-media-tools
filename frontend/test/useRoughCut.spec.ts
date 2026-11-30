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
    const rc = useRoughCut({
        api: { saveRoughCut } as never,
        debounceMs: DEBOUNCE,
        historyLimit: 3,
    });
    rc.reset(draft());
    return { ...rc, saveRoughCut };
}

const spans = (s: RoughCutSegment[]) =>
    s.map((c) => [Number(c.inSamples), Number(c.outSamples)]);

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
