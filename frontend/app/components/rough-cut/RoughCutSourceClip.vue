<script setup lang="ts">
// The source as a card: drag it onto the timeline to put it in a gap, or +
// to add it at the end. What it adds (one clip, or one per chapter and gap)
// is decided by RoughCutSourcePanel and comes in as `clips`.
import type { RoughCutAsset, RoughCutSegment } from "~~/src/gen/api/v1/api_pb";
import { CLIP_DRAG_TYPE, clipsDragData } from "~/utils/roughCutTimeline";

const props = defineProps<{
    asset?: RoughCutAsset;
    vxid: string;
    /** what adding it puts in the cut; empty while it can't be added */
    clips: RoughCutSegment[];
    /** under the title, e.g. "13:59 · 8 chapters" */
    meta: string;
    /** what + does, for its tooltip */
    addLabel: string;
}>();

const emit = defineEmits<{
    /** add the clips at the end of the cut */
    add: [clips: RoughCutSegment[]];
}>();

const { t } = useI18n();

const title = computed(() => props.asset?.title || props.vxid);

function onDragStart(e: DragEvent) {
    if (!props.clips.length || !e.dataTransfer) {
        e.preventDefault();
        return;
    }
    e.dataTransfer.setData(CLIP_DRAG_TYPE, clipsDragData(props.clips));
    e.dataTransfer.effectAllowed = "copy";
}
</script>

<template>
    <div
        class="border-border-1 bg-surface-indent/50 flex items-center gap-2 rounded-xl border py-2 pr-1.5 pl-2 transition-colors"
        :class="
            clips.length
                ? 'hover:border-primary-contrast/60 cursor-grab active:cursor-grabbing'
                : 'opacity-60'
        "
        :draggable="clips.length > 0"
        :title="
            clips.length
                ? `${title}\n${t('roughCut.editor.sourceClip.drag')}`
                : title
        "
        @dragstart="onDragStart"
    >
        <Icon
            name="tabler:grip-vertical"
            class="text-text-hint shrink-0"
            aria-hidden="true"
        />
        <div class="flex min-w-0 grow flex-col">
            <span class="text-body-3 text-text-default truncate">
                {{ title }}
            </span>
            <span class="text-caption-2 text-text-hint truncate tabular-nums">
                {{ meta }}
            </span>
        </div>
        <DesignButton
            class="shrink-0"
            variant="tertiary"
            size="small"
            icon="tabler:plus"
            :aria-label="addLabel"
            :title="addLabel"
            :disabled="!clips.length"
            @click="emit('add', clips)"
        />
    </div>
</template>
