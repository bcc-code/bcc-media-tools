// What the Save to Mediabanken dialog shows about the cut: its frame rate as
// Export renders it, the items it uses, warnings, and why it can't be saved
// (docs/rough-cut-editor-plan.md, Phase 5).
import type { RoughCutAsset } from "~~/src/gen/api/v1/api_pb";
import type { RenderPart } from "~/utils/roughCutProgram";

export interface RoughCutSaveSummary {
    /** the cut's length, HH:MM:SS:FF */
    length: string;
    /** the frame rate Export renders the cut at; 0 while items load */
    fps: number;
    /** the clips have different frame rates */
    mixedFps: boolean;
    /** how many videos the clips come from */
    videoCount: number;
    /** titles; empty for none */
    intro: string;
    outro: string;
    /** things to know before saving; saving still works */
    warnings: string[];
    /** why the cut can't be saved now; empty when it can */
    blocked: string;
}

export interface UseRoughCutSaveSummaryOptions {
    cut: ReturnType<typeof useRoughCut>;
    /** the loaded item, the meeting included; undefined while loading */
    assetOf: (vxid: string) => RoughCutAsset | undefined;
    /** items that couldn't be loaded */
    failedAssets: Readonly<Ref<readonly string[]>>;
    /** the intro or outro, if it couldn't be loaded */
    bookendFailed: Readonly<Ref<string[]>>;
    /** emails of the other people with the draft open */
    othersEditing: Ref<string[]>;
    /** why the meeting can't be cut (not found, frame rate, …); empty if it can */
    cantCut: Ref<string>;
    length: Ref<string>;
}

export function useRoughCutSaveSummary(o: UseRoughCutSaveSummaryOptions) {
    const { t, locale } = useI18n();
    const { cut, assetOf } = o;

    const list = (items: string[]) =>
        new Intl.ListFormat(locale.value, { type: "conjunction" }).format(
            items,
        );
    const titleOf = (vxid: string) =>
        vxid ? assetOf(vxid)?.title || vxid : "";

    /** the videos the clips come from, once each */
    const clipVxids = computed(() => [
        ...new Set(cut.segments.value.map((s) => s.VXID)),
    ]);
    /** every item in the cut, intro and outro included, once each */
    const items = computed(() => [
        ...new Set(
            [
                cut.introVxid.value,
                ...clipVxids.value,
                cut.outroVxid.value,
            ].filter((v) => v !== ""),
        ),
    ]);

    // Unknown until every item is loaded or has failed: a long intro not
    // loaded yet would change the answer.
    const render = computed(() => {
        const loading = items.value.some(
            (v) => !assetOf(v) && !o.failedAssets.value.includes(v),
        );
        if (loading) return { fps: 0, rates: [] as number[], title: "" };
        const parts: RenderPart[] = [];
        const whole = (vxid: string) => {
            const a = vxid ? assetOf(vxid) : undefined;
            if (a && a.frameRate > 0)
                parts.push({
                    vxid,
                    fps: a.frameRate,
                    sec: Number(a.durationFrames) / a.frameRate,
                });
        };
        whole(cut.introVxid.value);
        for (const s of cut.segments.value) {
            parts.push({
                vxid: s.VXID,
                fps: assetOf(s.VXID)?.frameRate || s.timebase,
                sec: Number(s.outSamples - s.inSamples) / s.timebase,
            });
        }
        whole(cut.outroVxid.value);
        const r = renderFrameRate(parts);
        return {
            fps: r.fps,
            rates: r.rates,
            title: titleOf(r.longest?.vxid ?? ""),
        };
    });

    const warnings = computed(() => {
        const out: string[] = [];
        const bookends = o.bookendFailed.value;
        if (bookends.length) {
            out.push(
                t("roughCut.saveDialog.bookendFailed", {
                    vxids: bookends.join(", "),
                }),
            );
        }
        const missing = clipVxids.value.filter((v) =>
            o.failedAssets.value.includes(v),
        );
        if (missing.length) {
            out.push(
                t("roughCut.saveDialog.clipsFailed", {
                    vxids: missing.join(", "),
                }),
            );
        }
        // Plan scope item 8: mixed frame rates.
        const r = render.value;
        if (r.rates.length > 1) {
            out.push(
                t("roughCut.saveDialog.mixedFps", {
                    rates: list(r.rates.map(String)),
                    fps: r.fps,
                    title: r.title,
                }),
            );
        }
        const others = o.othersEditing.value;
        if (others.length) {
            out.push(
                t(
                    "roughCut.saveDialog.othersEditing",
                    { names: listNames(others, locale.value) },
                    others.length,
                ),
            );
        }
        return out;
    });

    const blocked = computed(() => {
        if (o.cantCut.value) return o.cantCut.value;
        if (cut.saveError.value === "stale")
            return t("roughCut.saveDialog.stale");
        if (cut.saveError.value === "deleted")
            return t("roughCut.saveDialog.deleted");
        if (cut.segments.value.length === 0)
            return t("roughCut.saveDialog.empty");
        return "";
    });

    return computed<RoughCutSaveSummary>(() => ({
        length: o.length.value,
        fps: render.value.fps,
        mixedFps: render.value.rates.length > 1,
        videoCount: clipVxids.value.length,
        intro: titleOf(cut.introVxid.value),
        outro: titleOf(cut.outroVxid.value),
        warnings: warnings.value,
        blocked: blocked.value,
    }));
}
