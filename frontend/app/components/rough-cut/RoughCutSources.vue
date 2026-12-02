<script setup lang="ts">
// The left panel: the videos the cut is made from (docs/rough-cut-editor-plan.md,
// Phase 4, "Add clips from other videos"). The meeting first, then the
// other videos added with "+" (found by VXID), then any other video the cut
// has clips from. Each is a RoughCutSourcePanel: a card to add it whole and
// its chapters to tick. Clicking a card's title shows it in Source, where
// parts of it are marked and added.
//
// Each source has its own "Keep gaps" (the switch in its chapters drawer),
// saved with the draft: switching it on adds the gaps between that
// source's chapters in the cut, switching it off takes its gaps out, as one
// undo step together with the switch. Which sources are unfolded is
// remembered in this browser only.
import { create } from "@bufbuild/protobuf";
import {
    RoughCutSegmentSchema,
    type RoughCutAsset,
    type RoughCutSegment,
} from "~~/src/gen/api/v1/api_pb";
import {
    addGapsBetweenUsed,
    removeGaps,
    sourceGaps,
    type TimelineChapter,
    type TimelineClip,
} from "~/utils/roughCutTimeline";

export interface SourceEntry {
    vxid: string;
    /** undefined while it loads, or when it couldn't be loaded */
    asset?: RoughCutAsset;
    failed?: boolean;
    /** it can be taken off the panel (every video but the meeting) */
    removable?: boolean;
    /** its gaps go into the cut */
    keepGaps: boolean;
}

const props = defineProps<{
    /** the meeting first */
    sources: SourceEntry[];
    /** the VXID playing in Source */
    current: string;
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
    /** show this source in Source, at sec (undefined: as it is) */
    show: [vxid: string, sec?: number];
    find: [clipIndex: number, chapter: TimelineChapter, vxid: string];
    highlight: [clipIndexes: number[]];
    /** a video found by VXID, to add to the panel */
    addSource: [asset: RoughCutAsset];
    removeSource: [vxid: string];
    /** switch a source's Keep gaps, with the clips its gaps were added to
     * or taken out of, and the clip to select */
    keepGaps: [
        vxid: string,
        on: boolean,
        clips: RoughCutSegment[],
        select: number,
    ];
}>();

const { t } = useI18n();

// The meeting's chapters open by default, the other videos' folded (one
// added in this tab opens).
const meetingOpen = useLocalStorage("roughCut.chaptersOpen", true);
const othersOpen = ref<Record<string, boolean>>({});
function isOpen(i: number, vxid: string) {
    return i === 0 ? meetingOpen.value : (othersOpen.value[vxid] ?? false);
}
function setOpen(i: number, vxid: string, on: boolean) {
    if (i === 0) meetingOpen.value = on;
    else othersOpen.value = { ...othersOpen.value, [vxid]: on };
}

/** Switches a source's "Keep gaps" and adds or takes out its gaps. */
function setKeepGaps(s: SourceEntry, on: boolean) {
    const a = s.asset;
    let next = props.clips;
    if (a && a.chapters.length && a.frameRate > 0) {
        const make = (c: TimelineClip) => create(RoughCutSegmentSchema, c);
        const gaps = sourceGaps(
            a.chapters,
            Number(a.durationFrames),
            a.frameRate,
        );
        next = on
            ? addGapsBetweenUsed(
                  next,
                  s.vxid,
                  a.chapters,
                  gaps,
                  a.frameRate,
                  make,
              )
            : removeGaps(next, s.vxid, gaps, a.frameRate);
    }
    // Keep the selected clip selected if it is left whole.
    const sel = props.clips[props.selectedClip ?? -1];
    emit("keepGaps", s.vxid, on, next, sel ? next.indexOf(sel) : -1);
}

// ── Adding a video ────────────────────────────────────────
const addOpen = ref(false);
function listed(vxid: string) {
    return props.sources.some((s) => s.vxid === vxid);
}
function addSource(asset: RoughCutAsset) {
    othersOpen.value = { ...othersOpen.value, [asset.VXID]: true };
    emit("addSource", asset);
    addOpen.value = false;
}
</script>

<template>
    <div class="flex min-h-0 grow flex-col gap-3">
        <div class="flex items-center justify-between gap-2">
            <h2 class="text-title-3 text-text-default">
                {{ t("roughCut.sources.heading") }}
            </h2>
            <div class="flex items-center gap-1">
                <DesignTooltip :content="t('roughCut.sources.add')">
                    <DesignButton
                        variant="tertiary"
                        size="xsmall"
                        icon="tabler:plus"
                        :aria-label="t('roughCut.sources.add')"
                        :disabled="disabled"
                        @click="addOpen = true"
                    />
                </DesignTooltip>
                <!-- The page's buttons for the panel, e.g. fold it. -->
                <slot name="actions" />
            </div>
        </div>

        <div
            class="scrollbar-minimal -mx-1 flex min-h-0 grow flex-col gap-2.5 overflow-y-auto px-1"
        >
            <template v-for="(s, i) in sources" :key="s.vxid">
                <!-- The meeting is the main source; the others are extra. -->
                <h3
                    v-if="i === 1"
                    class="text-caption-1 text-text-default mt-1 pl-1 font-medium tracking-wide uppercase"
                >
                    {{ t("roughCut.sources.others") }}
                </h3>
                <RoughCutSourcePanel
                    :asset="s.asset"
                    :vxid="s.vxid"
                    :failed="s.failed"
                    :removable="s.removable"
                    :meeting="i === 0"
                    :active="s.vxid === current"
                    :open="isOpen(i, s.vxid)"
                    :clips="clips"
                    :keep-gaps="s.keepGaps"
                    :disabled="disabled"
                    :highlight-clip="highlightClip"
                    :selected-clip="selectedClip"
                    @update:open="setOpen(i, s.vxid, $event)"
                    @edit="(c, sel) => emit('edit', c, sel)"
                    @add="emit('add', $event)"
                    @show="emit('show', s.vxid, $event)"
                    @find="(ci, c) => emit('find', ci, c, s.vxid)"
                    @highlight="emit('highlight', $event)"
                    @remove="emit('removeSource', s.vxid)"
                    @keep-gaps="setKeepGaps(s, $event)"
                />
            </template>
        </div>

        <DesignDialog
            v-model:open="addOpen"
            :title="t('roughCut.sources.add')"
            :description="t('roughCut.sources.addHint')"
        >
            <template #default="{ initialFocus }">
                <RoughCutAssetSearch :initial-focus="initialFocus">
                    <template #actions="{ asset, usable }">
                        <div class="flex items-center justify-end gap-3">
                            <span
                                v-if="listed(asset.VXID)"
                                class="text-caption-1 text-text-hint"
                            >
                                {{ t("roughCut.sources.inList") }}
                            </span>
                            <DesignButton
                                icon="tabler:plus"
                                :label="t('roughCut.sources.addShort')"
                                :disabled="!usable || listed(asset.VXID)"
                                @click="addSource(asset)"
                            />
                        </div>
                    </template>
                </RoughCutAssetSearch>
            </template>
        </DesignDialog>
    </div>
</template>
