<script setup lang="ts">
// The left panel: the source (RoughCutSourceClip) and, under it, its
// chapters (RoughCutChapterList). See docs/rough-cut-editor-plan.md, Phase 4.
//
// Adding the source (+ or drag) puts it in as one clip per chapter (and per
// gap, with "Keep gaps"); without chapters as one clip. Under a "Chapters"
// header (the arrow in front folds it) the one setting, as a small switch
// in a strip of its own, then the list:
// - "Keep gaps": the parts between chapters are kept, each as a clip of its
//   own. Switching it on adds the gaps between chapters the cut uses,
//   switching it off takes every gap out; each is one undo step. While it
//   is on, gaps are rows in the list and ticking a chapter brings the gaps
//   to its neighbours in the cut.
// It and the arrow are remembered in this browser, not saved with the
// draft.
import { create } from "@bufbuild/protobuf";
import {
    RoughCutSegmentSchema,
    type RoughCutAsset,
    type RoughCutSegment,
} from "~~/src/gen/api/v1/api_pb";
import { framesToDuration } from "~/utils/roughCutTime";
import {
    addGapsBetweenUsed,
    chapterUsage,
    removeGaps,
    sourceGaps,
    sourcePieces,
    type TimelineChapter,
    type TimelineClip,
} from "~/utils/roughCutTimeline";

const props = defineProps<{
    asset?: RoughCutAsset;
    vxid: string;
    clips: RoughCutSegment[];
    disabled?: boolean;
    highlightClip?: number;
    selectedClip?: number;
}>();

const emit = defineEmits<{
    /** the new clips, and the clip to select (-1 for none) */
    edit: [clips: RoughCutSegment[], select: number];
    /** add these clips at the end of the cut */
    add: [clips: RoughCutSegment[]];
    show: [sec: number];
    find: [clipIndex: number, chapter: TimelineChapter];
    highlight: [clipIndexes: number[]];
}>();

const { t } = useI18n();

const open = useLocalStorage("roughCut.chaptersOpen", true);
const keepGaps = useLocalStorage("roughCut.keepGaps", true);

const fps = computed(() => props.asset?.frameRate ?? 0);
const durationFrames = computed(() =>
    Number(props.asset?.durationFrames ?? 0n),
);
const chapters = computed(() => props.asset?.chapters ?? []);
const gaps = computed(() =>
    sourceGaps(chapters.value, durationFrames.value, fps.value),
);
// The gap rows: with Keep gaps every gap of a second or more; without it
// only those the cut uses (a draft made with it on, or by someone else),
// so they can still be found and unticked. Short gaps are never rows.
const listedGaps = computed(() => {
    const long = gaps.value.filter((g) => !g.short);
    if (keepGaps.value) return long;
    return long.filter(
        (g) =>
            chapterUsage(props.clips, props.vxid, g, fps.value).state !==
            "none",
    );
});

/** what adding the source puts in the cut */
const pieces = computed(() => {
    if (props.disabled || !props.asset || props.asset.unsupported) return [];
    return sourcePieces(
        props.vxid,
        durationFrames.value,
        fps.value,
        chapters.value,
        keepGaps.value ? gaps.value : [],
    ).map((c) => create(RoughCutSegmentSchema, c));
});

const meta = computed(() => {
    const parts: string[] = [];
    if (fps.value > 0)
        parts.push(framesToDuration(durationFrames.value, fps.value));
    const n = chapters.value.length;
    if (n) parts.push(t("roughCut.editor.sourceClip.chapters", { n }, n));
    return parts.join(" · ");
});

const addLabel = computed(() => {
    const n = chapters.value.length;
    if (!n) return t("roughCut.editor.sourceClip.add");
    return keepGaps.value
        ? t("roughCut.editor.sourceClip.addChaptersAndGaps", { n }, n)
        : t("roughCut.editor.sourceClip.addChapters", { n }, n);
});

/** Switches "Keep gaps" and adds or removes the gaps in the cut. */
function setKeepGaps(on: boolean) {
    keepGaps.value = on;
    const make = (c: TimelineClip) => create(RoughCutSegmentSchema, c);
    const next = on
        ? addGapsBetweenUsed(
              props.clips,
              props.vxid,
              chapters.value,
              gaps.value,
              fps.value,
              make,
          )
        : removeGaps(props.clips, props.vxid, gaps.value, fps.value);
    if (next === props.clips) return;
    // Keep the selected clip selected if it is left whole.
    const sel = props.clips[props.selectedClip ?? -1];
    emit("edit", next, sel ? next.indexOf(sel) : -1);
}
</script>

<template>
    <div class="flex min-h-0 grow flex-col gap-3">
        <h2 class="text-title-3 text-text-default">
            {{ t("roughCut.editor.sourceClip.heading") }}
        </h2>
        <RoughCutSourceClip
            :asset="asset"
            :vxid="vxid"
            :clips="pieces"
            :meta="meta"
            :add-label="addLabel"
            @add="emit('add', $event)"
        />

        <p v-if="!chapters.length" class="text-caption-1 text-text-hint">
            {{ t("roughCut.editor.chapterList.none") }}
        </p>
        <template v-else>
            <!-- Header like Intro / Outro; the arrow in front folds the
                 section (a disclosure button inside the heading). -->
            <div class="-ml-1 flex items-center gap-2">
                <h3 id="rce-chapters-heading">
                    <button
                        type="button"
                        class="ds-focus-ring text-caption-1 text-text-default flex cursor-pointer items-center gap-1 rounded pr-1 font-medium tracking-wide uppercase"
                        :aria-expanded="open"
                        aria-controls="rce-chapters-section"
                        :title="
                            t(
                                open
                                    ? 'roughCut.editor.sourceClip.hideChapters'
                                    : 'roughCut.editor.sourceClip.showChapters',
                            )
                        "
                        @click="open = !open"
                    >
                        <Icon
                            name="tabler:chevron-right"
                            class="text-text-hint size-4 transition-transform"
                            :class="open ? 'rotate-90' : ''"
                            aria-hidden="true"
                        />
                        {{ t("roughCut.editor.chapterList.heading") }}
                    </button>
                </h3>
                <span class="text-caption-1 text-text-hint tabular-nums">
                    {{ chapters.length }}
                </span>
            </div>
            <div
                v-show="open"
                id="rce-chapters-section"
                class="flex min-h-0 flex-col gap-2"
            >
                <!-- Settings: how chapters go into the cut. -->
                <div
                    class="bg-surface-indent/60 flex flex-wrap items-center gap-x-4 gap-y-2 rounded-lg px-2.5 py-2"
                    role="group"
                    :aria-label="t('roughCut.editor.chapterList.settings')"
                >
                    <DesignSwitch
                        :model-value="keepGaps"
                        size="small"
                        :label="t('roughCut.editor.chapterList.keepGaps')"
                        :title="t('roughCut.editor.chapterList.keepGapsHint')"
                        :disabled="disabled || !fps"
                        @update:model-value="setKeepGaps"
                    />
                </div>
                <RoughCutChapterList
                    aria-labelledby="rce-chapters-heading"
                    :chapters="chapters"
                    :gaps="gaps"
                    :listed-gaps="listedGaps"
                    :keep-gaps="keepGaps"
                    :clips="clips"
                    :meeting-vxid="vxid"
                    :fps="fps"
                    :disabled="disabled"
                    :highlight-clip="highlightClip"
                    :selected-clip="selectedClip"
                    @edit="(c, s) => emit('edit', c, s)"
                    @show="emit('show', $event)"
                    @find="(i, c) => emit('find', i, c)"
                    @highlight="emit('highlight', $event)"
                />
            </div>
        </template>
    </div>
</template>
