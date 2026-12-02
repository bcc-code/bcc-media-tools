// The Rough Cut Editor's panel sizes (pixels) and folded panels, remembered
// in the browser (RoughCutPanels). The same for every draft.

export type RoughCutLayout = {
    sources: number;
    introOutro: number;
    timeline: number;
    sourcesCollapsed: boolean;
    introOutroCollapsed: boolean;
};

// The sizes of the fixed layout before the panels could be resized.
export const defaultRoughCutLayout: Readonly<RoughCutLayout> = {
    sources: 288,
    introOutro: 256,
    timeline: 240,
    sourcesCollapsed: false,
    introOutroCollapsed: false,
};

// A stored value from an older version or edited by hand falls back to the
// default, field by field.
function clean(v: unknown): RoughCutLayout {
    const d = defaultRoughCutLayout;
    const o = (v && typeof v === "object" ? v : {}) as Record<string, unknown>;
    const px = (x: unknown, def: number) =>
        typeof x === "number" && Number.isFinite(x) && x > 0 && x < 10000
            ? Math.round(x)
            : def;
    const bool = (x: unknown, def: boolean) =>
        typeof x === "boolean" ? x : def;
    return {
        sources: px(o.sources, d.sources),
        introOutro: px(o.introOutro, d.introOutro),
        timeline: px(o.timeline, d.timeline),
        sourcesCollapsed: bool(o.sourcesCollapsed, d.sourcesCollapsed),
        introOutroCollapsed: bool(o.introOutroCollapsed, d.introOutroCollapsed),
    };
}

export function useRoughCutLayout() {
    return useLocalStorage<RoughCutLayout>(
        "roughCut.layout",
        { ...defaultRoughCutLayout },
        {
            serializer: {
                read: (raw) => {
                    try {
                        return clean(JSON.parse(raw));
                    } catch {
                        return { ...defaultRoughCutLayout };
                    }
                },
                write: (v) => JSON.stringify(v),
            },
        },
    );
}
