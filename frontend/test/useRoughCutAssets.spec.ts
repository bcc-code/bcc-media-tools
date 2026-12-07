import { create } from "@bufbuild/protobuf";
import { mockNuxtImport } from "@nuxt/test-utils/runtime";
import { describe, expect, it, vi } from "vitest";
import { useRoughCutAssets } from "~/composables/useRoughCutAssets";
import { RoughCutAssetSchema } from "~~/src/gen/api/v1/api_pb";

const { getRoughCutAsset } = vi.hoisted(() => ({ getRoughCutAsset: vi.fn() }));
mockNuxtImport("useAPI", () => () => ({ getRoughCutAsset }));

describe("useRoughCutAssets", () => {
    it("lists the meeting as failed when it can't be looked up, and still throws", async () => {
        getRoughCutAsset.mockRejectedValueOnce(new Error("not found"));
        const assets = useRoughCutAssets();
        await expect(assets.load("VX-M")).rejects.toThrow("not found");
        expect(assets.failed.value).toEqual(["VX-M"]);
        // Not looked up again in the background.
        assets.ensure(["VX-M"]);
        expect(getRoughCutAsset).toHaveBeenCalledTimes(1);
    });

    it("is no longer failed once found", async () => {
        getRoughCutAsset.mockRejectedValueOnce(new Error("not found"));
        const assets = useRoughCutAssets();
        await expect(assets.load("VX-M")).rejects.toThrow();
        assets.put(create(RoughCutAssetSchema, { VXID: "VX-M" }));
        expect(assets.failed.value).toEqual([]);
        expect(assets.assetOf("VX-M")?.VXID).toBe("VX-M");
    });
});
