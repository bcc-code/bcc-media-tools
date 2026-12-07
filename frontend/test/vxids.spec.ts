import { describe, expect, it } from "vitest";
import { extractVXIDs, firstVXID } from "../app/utils/vxids";

describe("firstVXID", () => {
    it("finds the VXID in what was pasted", () => {
        expect(firstVXID("VX-519332")).toBe("VX-519332");
        expect(firstVXID("  vx-519332 ")).toBe("VX-519332");
        expect(firstVXID("https://vault.bcc.media/vault/VX-12?x=1")).toBe(
            "VX-12",
        );
        expect(firstVXID("VX-1 and VX-2")).toBe("VX-1");
    });

    it("is empty without one", () => {
        expect(firstVXID("")).toBe("");
        expect(firstVXID("519332")).toBe("");
        expect(firstVXID("devx-tools")).toBe("");
    });

    it("leaves extractVXIDs as it was (capitals only)", () => {
        expect(extractVXIDs("VX-1 vx-2 VX-1")).toEqual(["VX-1"]);
    });

    it("finds VXIDs in file names and links, not inside words", () => {
        expect(extractVXIDs("clip_VX-3.mp4 /item/VX-4 DEVX-5")).toEqual([
            "VX-3",
            "VX-4",
        ]);
    });
});
