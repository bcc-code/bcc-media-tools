<script setup lang="ts">
// The editor's panels: Sources | Player | Intro/Outro on top, the timeline
// below, with dividers between them. The three dividers can be dragged (or
// moved with the arrow keys; Enter folds a side panel), a double-click puts
// a panel back to its default size, and Sources and Intro/Outro fold to a
// narrow strip. Sizes are kept in pixels, so a side panel keeps its width
// when the window changes, and are remembered in the browser
// (`roughCut.layout`, the same for every draft). On narrow screens the same
// panels are stacked with CSS, without dividers or folding, so crossing
// the breakpoint never remounts the player or the lists
// (docs/rough-cut-editor-plan.md §5, Resizable panels).
import { normalizeProps, useMachine } from "@zag-js/vue";
import * as splitter from "@zag-js/splitter";
import type { PanelSize } from "@zag-js/splitter";

type SidePanel = "sources" | "introOutro";
type DividerId = "sources:player" | "player:introOutro" | "top:timeline";

defineSlots<{
    // `collapse` folds the panel; not given on narrow screens.
    sources(props: { collapse?: () => void }): unknown;
    player(): unknown;
    introOutro(props: { collapse?: () => void }): unknown;
    timeline(): unknown;
}>();

const { t } = useI18n();

const layout = useRoughCutLayout();
const wide = useMediaQuery("(min-width: 48rem)");

// A collapsed side panel is a strip this wide.
const COLLAPSED = "40px";

const rowRoot = useTemplateRef<HTMLElement>("rowRoot");
const colRoot = useTemplateRef<HTMLElement>("colRoot");

// Sizes for the splitter: the side panels in pixels, the player takes the
// rest (a missing entry shares what is left).
function rowSizes(): PanelSize[] {
    const l = layout.value;
    return [
        l.sourcesCollapsed ? COLLAPSED : `${l.sources}px`,
        undefined,
        l.introOutroCollapsed ? COLLAPSED : `${l.introOutro}px`,
    ] as PanelSize[];
}
function colSizes(): PanelSize[] {
    return [undefined, `${layout.value.timeline}px`] as PanelSize[];
}

// The splitter goes back to its `defaultSize` whenever a row changes size
// but not width (dragging the timeline divider changes the top row's
// height), so `defaultSize` must be the current layout. It is updated when
// a resize ends, not from the layout directly: folding or opening a panel
// by dragging changes the layout mid-drag, and the splitter would then snap
// to the remembered width under the pointer.
const rowSpec = shallowRef(rowSizes());
const colSpec = shallowRef(colSizes());
function syncSpecs() {
    rowSpec.value = rowSizes();
    colSpec.value = colSizes();
}

// Only a drag or the arrow keys change the remembered sizes. The splitter
// also reports the end of a resize for sizes set by the editor (folding,
// a reset), clamped to fit the window, and storing those would shrink the
// remembered widths on a small window for good.
const userResize = { row: false, col: false };

function toPx(
    percent: number | undefined,
    root: HTMLElement | null,
    horizontal: boolean,
) {
    if (percent == null || !root) return undefined;
    const rect = root.getBoundingClientRect();
    return Math.round(
        ((horizontal ? rect.width : rect.height) * percent) / 100,
    );
}

const rowId = useId();
const colId = useId();
const row = useMachine(
    splitter.machine,
    computed(() => ({
        id: rowId,
        orientation: "horizontal" as const,
        defaultSize: rowSpec.value,
        panels: [
            {
                id: "sources",
                minSize: "14rem",
                collapsible: true,
                collapsedSize: COLLAPSED,
                resizeBehavior: "preserve-pixel-size" as const,
            },
            { id: "player", minSize: "20rem" },
            {
                id: "introOutro",
                minSize: "13rem",
                collapsible: true,
                collapsedSize: COLLAPSED,
                resizeBehavior: "preserve-pixel-size" as const,
            },
        ],
        onResizeEnd({ size }: { size: number[] }) {
            if (userResize.row) {
                userResize.row = false;
                // Folded or not is read from the sizes (a drag can fold or
                // open a panel); a folded panel keeps its open width, for
                // when it opens again.
                const l = layout.value;
                const sourcesCollapsed = splitterFolded("sources");
                const introOutroCollapsed = splitterFolded("introOutro");
                const sources = sourcesCollapsed
                    ? undefined
                    : toPx(size[0], rowRoot.value, true);
                const introOutro = introOutroCollapsed
                    ? undefined
                    : toPx(size[2], rowRoot.value, true);
                layout.value = {
                    ...l,
                    sourcesCollapsed: sourcesCollapsed ?? l.sourcesCollapsed,
                    introOutroCollapsed:
                        introOutroCollapsed ?? l.introOutroCollapsed,
                    ...(sources ? { sources } : {}),
                    ...(introOutro ? { introOutro } : {}),
                };
            }
            syncSpecs();
        },
    })),
);
const rowApi = computed(() => splitter.connect(row, normalizeProps));

// Whether the splitter has a side panel folded; undefined until it has
// measured the row. Its own fold/open callbacks aren't used: they only fire
// relative to sizes it has reported itself, so not for a panel that starts
// folded from the remembered layout and is then dragged open.
function splitterFolded(id: SidePanel): boolean | undefined {
    try {
        return rowApi.value.isPanelCollapsed(id);
    } catch {
        return undefined;
    }
}
// What is shown: the strip while the panel is folded, also while it is
// being dragged; never on narrow screens, where the panels are stacked.
const sourcesFolded = computed(
    () =>
        wide.value &&
        (splitterFolded("sources") ?? layout.value.sourcesCollapsed),
);
const introOutroFolded = computed(
    () =>
        wide.value &&
        (splitterFolded("introOutro") ?? layout.value.introOutroCollapsed),
);

const col = useMachine(
    splitter.machine,
    computed(() => ({
        id: colId,
        orientation: "vertical" as const,
        defaultSize: colSpec.value,
        panels: [
            { id: "top", minSize: "16rem" },
            {
                id: "timeline",
                minSize: "10rem",
                resizeBehavior: "preserve-pixel-size" as const,
            },
        ],
        onResizeEnd({ size }: { size: number[] }) {
            if (userResize.col) {
                userResize.col = false;
                const timeline = toPx(size[1], colRoot.value, false);
                if (timeline) layout.value = { ...layout.value, timeline };
            }
            syncSpecs();
        },
    })),
);
const colApi = computed(() => splitter.connect(col, normalizeProps));

function setCollapsed(id: string, collapsed: boolean) {
    if (id === "sources") {
        layout.value = { ...layout.value, sourcesCollapsed: collapsed };
    } else if (id === "introOutro") {
        layout.value = { ...layout.value, introOutroCollapsed: collapsed };
    }
}

// Folding or opening; opening goes back to the width the panel had, not to
// its minimum.
function toggle(id: SidePanel, collapsed: boolean) {
    setCollapsed(id, collapsed);
    rowApi.value.setSizes(rowSizes());
    syncSpecs();
}

// Double-click on a divider: the panel next to it goes back to its default
// size (and opens, if it was folded).
function reset(id: DividerId) {
    // A double-click selects the word under the pointer, next to the divider.
    window.getSelection()?.removeAllRanges();
    const d = defaultRoughCutLayout;
    if (id === "top:timeline") {
        layout.value = { ...layout.value, timeline: d.timeline };
        colApi.value.setSizes(colSizes());
    } else if (id === "sources:player") {
        layout.value = {
            ...layout.value,
            sources: d.sources,
            sourcesCollapsed: false,
        };
        rowApi.value.setSizes(rowSizes());
    } else {
        layout.value = {
            ...layout.value,
            introOutro: d.introOutro,
            introOutroCollapsed: false,
        };
        rowApi.value.setSizes(rowSizes());
    }
    syncSpecs();
}

const RESIZE_KEYS = new Set([
    "ArrowLeft",
    "ArrowRight",
    "ArrowUp",
    "ArrowDown",
    "Home",
    "End",
]);

// The divider the pointer focused. The splitter focuses a divider on
// pointer down, and the browser then shows the keyboard focus ring; it is
// left off until a key is pressed, so the divider keeps focus (click, then
// arrow keys) without a ring after every drag.
const pointerFocus = ref<DividerId | null>(null);

// The divider's props, with Enter folding or opening the side panel next to
// it: the splitter's own Enter only works on the panel before the divider
// (never Intro/Outro) and resizes from the layout it started with.
function dividerProps(api: splitter.Api, id: DividerId) {
    const props = api.getResizeTriggerProps({ id });
    const machine = id === "top:timeline" ? "col" : "row";
    const panel: SidePanel | undefined =
        id === "sources:player"
            ? "sources"
            : id === "player:introOutro"
              ? "introOutro"
              : undefined;
    return {
        ...props,
        onPointerdown(e: PointerEvent) {
            pointerFocus.value = id;
            userResize[machine] = true;
            props.onPointerdown?.(e);
        },
        onKeydown(e: KeyboardEvent) {
            pointerFocus.value = null;
            if (e.key === "Enter") {
                e.preventDefault();
                if (panel) toggle(panel, !layout.value[`${panel}Collapsed`]);
                return;
            }
            if (RESIZE_KEYS.has(e.key)) userResize[machine] = true;
            props.onKeydown?.(e);
        },
        onBlur(e: FocusEvent) {
            if (pointerFocus.value === id) pointerFocus.value = null;
            props.onBlur?.(e);
        },
    };
}

function dividerClass(id: DividerId) {
    const keyboard = pointerFocus.value !== id;
    return [
        "group relative z-10 flex items-center justify-center rounded-full outline-offset-0 before:absolute max-md:hidden",
        keyboard && "ds-focus-ring",
        id === "top:timeline"
            ? "h-1 before:inset-x-0 before:-inset-y-1"
            : "w-1 before:-inset-x-1 before:inset-y-0",
    ];
}
function gripClass(id: DividerId) {
    const keyboard = pointerFocus.value !== id;
    return [
        "bg-border-1 rounded-full transition-colors group-hover:bg-text-hint group-data-[dragging]:bg-primary-contrast",
        keyboard && "group-focus-visible:bg-primary-contrast",
        id === "top:timeline" ? "h-0.5 w-8" : "h-8 w-0.5",
    ];
}

// On narrow screens the panels are stacked: the splitter's inline sizes are
// overridden and the page scrolls.
const panel =
    "bg-surface-raise gradient-border flex min-h-0 min-w-0 flex-col gap-2 rounded-xl px-2.5 pt-1.5 pb-2.5 max-md:!flex-none max-md:!min-w-0";
// A folded panel needs !min-w-0: the splitter sets its smallest size as an
// inline min-width.
const folded = "!min-w-0 items-center !p-0";
</script>

<template>
    <div
        ref="colRoot"
        v-bind="colApi.getRootProps()"
        class="flex min-h-0 grow p-1 max-md:gap-1 max-md:!overflow-y-auto"
    >
        <div
            v-bind="colApi.getPanelProps({ id: 'top' })"
            class="flex min-h-0 max-md:!flex-none"
        >
            <div
                ref="rowRoot"
                v-bind="rowApi.getRootProps()"
                class="flex min-h-0 min-w-0 grow max-md:!flex-col max-md:gap-1"
            >
                <section
                    v-bind="rowApi.getPanelProps({ id: 'sources' })"
                    :class="[panel, sourcesFolded && folded]"
                >
                    <RoughCutFoldedStrip
                        v-if="sourcesFolded"
                        icon="tabler:layout-sidebar-left-expand"
                        :label="t('roughCut.sources.heading')"
                        :action="t('roughCut.editor.layout.expandSources')"
                        @open="toggle('sources', false)"
                    />
                    <div
                        v-show="!sourcesFolded"
                        class="flex min-h-0 grow flex-col"
                    >
                        <slot
                            name="sources"
                            :collapse="
                                wide ? () => toggle('sources', true) : undefined
                            "
                        />
                    </div>
                </section>
                <div
                    v-bind="dividerProps(rowApi, 'sources:player')"
                    :class="dividerClass('sources:player')"
                    :aria-label="t('roughCut.editor.layout.resizeSources')"
                    :title="t('roughCut.editor.layout.hint')"
                    @dblclick="reset('sources:player')"
                >
                    <span :class="gripClass('sources:player')" />
                </div>
                <section
                    v-bind="rowApi.getPanelProps({ id: 'player' })"
                    :class="[panel, 'max-md:min-h-80']"
                >
                    <slot name="player" />
                </section>
                <div
                    v-bind="dividerProps(rowApi, 'player:introOutro')"
                    :class="dividerClass('player:introOutro')"
                    :aria-label="t('roughCut.editor.layout.resizeIntroOutro')"
                    :title="t('roughCut.editor.layout.hint')"
                    @dblclick="reset('player:introOutro')"
                >
                    <span :class="gripClass('player:introOutro')" />
                </div>
                <section
                    v-bind="rowApi.getPanelProps({ id: 'introOutro' })"
                    :class="[panel, introOutroFolded && folded]"
                >
                    <RoughCutFoldedStrip
                        v-if="introOutroFolded"
                        icon="tabler:layout-sidebar-right-expand"
                        :label="t('roughCut.editor.introOutro')"
                        :action="t('roughCut.editor.layout.expandIntroOutro')"
                        @open="toggle('introOutro', false)"
                    />
                    <div
                        v-show="!introOutroFolded"
                        class="flex min-h-0 grow flex-col"
                    >
                        <slot
                            name="introOutro"
                            :collapse="
                                wide
                                    ? () => toggle('introOutro', true)
                                    : undefined
                            "
                        />
                    </div>
                </section>
            </div>
        </div>
        <div
            v-bind="dividerProps(colApi, 'top:timeline')"
            :class="dividerClass('top:timeline')"
            :aria-label="t('roughCut.editor.layout.resizeTimeline')"
            :title="t('roughCut.editor.layout.hint')"
            @dblclick="reset('top:timeline')"
        >
            <span :class="gripClass('top:timeline')" />
        </div>
        <section
            v-bind="colApi.getPanelProps({ id: 'timeline' })"
            :class="[panel, 'max-md:!min-h-60']"
        >
            <slot name="timeline" />
        </section>
    </div>
</template>
