// The videos the Rough Cut Editor knows about, by VXID: the meeting, the
// intro and outro, the videos the clips come from and the other videos in
// the Sources panel. Each is looked up once (GetRoughCutAsset); one that
// can't be is listed in `failed`, and the editor carries on without it.
import type { RoughCutAsset } from "~~/src/gen/api/v1/api_pb";

export function useRoughCutAssets() {
    const api = useAPI();
    const assets = ref<Record<string, RoughCutAsset>>({});
    const failed = ref<string[]>([]);
    /** asked for (or given), so never looked up twice */
    const requested = new Set<string>();

    /** The video as loaded; undefined while loading or when it failed. */
    function assetOf(vxid: string): RoughCutAsset | undefined {
        return vxid ? assets.value[vxid] : undefined;
    }

    /** A video already known (from a search): no lookup needed. */
    function put(a: RoughCutAsset) {
        requested.add(a.VXID);
        assets.value = { ...assets.value, [a.VXID]: a };
        failed.value = failed.value.filter((v) => v !== a.VXID);
    }

    /** Looks one up now; its error is the caller's (the meeting). */
    async function load(vxid: string): Promise<RoughCutAsset> {
        requested.add(vxid);
        try {
            const a = await api.getRoughCutAsset({ VXID: vxid });
            put(a);
            return a;
        } catch (err) {
            markFailed(vxid);
            throw err;
        }
    }

    // Known by now (found by the search meanwhile): not failed.
    function markFailed(vxid: string) {
        if (!assets.value[vxid] && !failed.value.includes(vxid))
            failed.value = [...failed.value, vxid];
    }

    /** Looks up, in the background, the ones not asked for yet. */
    function ensure(vxids: string[]) {
        for (const vxid of new Set(vxids)) {
            if (!vxid || requested.has(vxid)) continue;
            requested.add(vxid);
            api.getRoughCutAsset({ VXID: vxid }).then(put, () =>
                markFailed(vxid),
            );
        }
    }

    return { assetOf, put, load, ensure, failed: readonly(failed) };
}
