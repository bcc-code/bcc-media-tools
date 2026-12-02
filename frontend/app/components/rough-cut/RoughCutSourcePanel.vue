<script setup lang="ts">
// One source in the Sources panel (RoughCutSources): the meeting or another
// video. Its card (RoughCutSourceClip) and, under it, its chapters
// (RoughCutChapterList). See docs/rough-cut-editor-plan.md, Phase 4.
//
// Adding the source (+ or drag) puts it in as one clip per chapter (and per
// gap, with "Keep gaps"); without chapters as one clip. Ticking a chapter
// adds it in this source's own order among its clips in the cut, or at the
// end when the cut has none of them yet. Clicking the card's title shows
// the source in the Source player. Under a "Chapters" header (the arrow in
// front folds it) the "Keep gaps" switch and the list, all in one box per
// source. "Keep gaps" is one setting for every source: the switch shows it
// in each drawer, and RoughCutSources applies it to all of them.
import { create } from "@bufbuild/protobuf";
import {
    RoughCutSegmentSchema,
    type RoughCutAsset,
    type RoughCutSegment,
} from "~~/src/gen/api/v1/api_pb";
import { framesToDuration } from "~/utils/roughCutTime";
import {
    chapterUsage,
    sourceGaps,
    sourcePieces,
    type TimelineChapter,
} from "~/utils/roughCutTimeline";

const props = defineProps<{
    /** undefined while it loads, or when it couldn't be loaded */
    asset?: RoughCutAsset;
    vxid: string;
    clips: RoughCutSegment[];
    keepGaps: boolean;
    disabled?: boolean;
    /** it plays in the Source player now */
    active?: boolean;
    /** it can be taken off the panel (not the meeting) */
    removable?: boolean;
    /** it is the meeting */
    meeting?: boolean;
    /** it couldn't be loaded */
    failed?: boolean;
    highlightClip?: number;
    selectedClip?: number;
}>();

const open = defineModel<boolean>("open", { default: true });

const emit = defineEmits<{
    /** the new clips, and the clip to select (-1 for none) */
    edit: [clips: RoughCutSegment[], select: number];
    /** add these clips at the end of the cut */
    add: [clips: RoughCutSegment[]];
    /** show the source in the Source player, at sec (undefined: as is) */
    show: [sec?: number];
    find: [clipIndex: number, chapter: TimelineChapter];
    highlight: [clipIndexes: number[]];
    remove: [];
    /** switch "Keep gaps" (for every source) */
    keepGaps: [on: boolean];
}>();

const { t } = useI18n();
const uid = useId();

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
    if (props.keepGaps) return long;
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
        props.keepGaps ? gaps.value : [],
    ).map((c) => create(RoughCutSegmentSchema, c));
});

/** the cut has clips from it already */
const inCut = computed(() => props.clips.some((c) => c.VXID === props.vxid));

// Highlighted on the timeline: while the box is hovered, every clip from
// this video; while a chapter row is hovered (or focused), that chapter's.
const boxHovered = ref(false);
const rowHighlight = ref<number[]>([]);
const ownClips = computed(() =>
    props.clips.flatMap((c, i) => (c.VXID === props.vxid ? [i] : [])),
);
const highlighted = computed(() =>
    rowHighlight.value.length
        ? rowHighlight.value
        : boxHovered.value
          ? ownClips.value
          : [],
);
watch(highlighted, (v, old) => {
    if (v.join() !== old?.join()) emit("highlight", v);
});
onBeforeUnmount(() => {
    if (highlighted.value.length) emit("highlight", []);
});

const meta = computed(() => {
    if (props.failed) return t("roughCut.sources.failed");
    if (!props.asset) return t("roughCut.sources.loading");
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
    return props.keepGaps
        ? t("roughCut.editor.sourceClip.addChaptersAndGaps", { n }, n)
        : t("roughCut.editor.sourceClip.addChapters", { n }, n);
});
</script>

<template>
    <div
        class="bg-surface-indent/40 flex flex-col rounded-xl border p-1 transition-colors"
        :class="active ? 'border-primary-contrast/70' : 'border-border-1'"
        @mouseenter="boxHovered = true"
        @mouseleave="boxHovered = false"
    >
        <RoughCutSourceClip
            :asset="asset"
            :vxid="vxid"
            :clips="pieces"
            :meta="meta"
            :add-label="addLabel"
            :active="active"
            :removable="removable"
            :meeting="meeting"
            :in-cut="inCut"
            @add="emit('add', $event)"
            @show="emit('show')"
            @remove="emit('remove')"
        />

        <template v-if="chapters.length">
            <!-- Header like Intro / Outro; the arrow in front folds the
                 section (a disclosure button inside the heading). -->
            <div
                class="border-border-1 mx-1 mt-1 flex items-center gap-2 border-t pt-1.5 pb-0.5"
            >
                <h3 :id="`${uid}-heading`">
                    <button
                        type="button"
                        class="ds-focus-ring text-caption-1 text-text-default flex cursor-pointer items-center gap-1 rounded pr-1 font-medium tracking-wide uppercase"
                        :aria-expanded="open"
                        :aria-controls="`${uid}-section`"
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
                :id="`${uid}-section`"
                class="flex flex-col gap-2 px-1 pt-1.5 pb-0.5"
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
                        @update:model-value="emit('keepGaps', $event)"
                    />
                </div>
                <RoughCutChapterList
                    :aria-labelledby="`${uid}-heading`"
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
                    @highlight="rowHighlight = $event"
                />
            </div>
        </template>
    </div>
</template>
