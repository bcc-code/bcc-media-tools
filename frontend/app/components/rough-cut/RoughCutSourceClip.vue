<script setup lang="ts">
// The whole source (the meeting) as one clip, above the chapters: drag it
// onto the timeline to put it in a gap, or + to add it at the end. Gives a
// meeting without chapters a way into the cut; split, trim and delete then
// cut it down (docs/rough-cut-editor-plan.md, Phase 4).
import { create } from "@bufbuild/protobuf";
import {
    RoughCutSegmentSchema,
    type RoughCutAsset,
    type RoughCutSegment,
} from "~~/src/gen/api/v1/api_pb";
import { framesToDuration } from "~/utils/roughCutTime";
import { CLIP_DRAG_TYPE, clipDragData } from "~/utils/roughCutTimeline";

const props = defineProps<{
    asset?: RoughCutAsset;
    vxid: string;
    disabled?: boolean;
}>();

const emit = defineEmits<{
    /** add the clip at the end of the cut */
    add: [clip: RoughCutSegment];
}>();

const { t } = useI18n();

/** the whole source, or undefined while it can't be added */
const clip = computed(() => {
    const a = props.asset;
    if (props.disabled || !a || a.frameRate <= 0 || a.durationFrames <= 0n)
        return undefined;
    return create(RoughCutSegmentSchema, {
        VXID: props.vxid,
        inSamples: 0n,
        outSamples: a.durationFrames,
        timebase: a.frameRate,
    });
});

const length = computed(() =>
    props.asset && props.asset.frameRate > 0
        ? framesToDuration(props.asset.durationFrames, props.asset.frameRate)
        : "",
);

function onDragStart(e: DragEvent) {
    if (!clip.value || !e.dataTransfer) {
        e.preventDefault();
        return;
    }
    e.dataTransfer.setData(CLIP_DRAG_TYPE, clipDragData(clip.value));
    e.dataTransfer.effectAllowed = "copy";
}
</script>

<template>
    <div
        class="-mx-1 flex items-center gap-2 rounded-lg px-1 py-1"
        :class="clip ? 'hover:bg-surface-indent cursor-grab' : 'opacity-60'"
        :draggable="!!clip"
        :title="clip ? t('roughCut.editor.sourceClip.drag') : undefined"
        @dragstart="onDragStart"
    >
        <Icon
            name="tabler:grip-vertical"
            class="text-text-hint shrink-0"
            aria-hidden="true"
        />
        <div class="flex min-w-0 grow flex-col">
            <span class="text-body-3 text-text-default truncate">
                {{ asset?.title || vxid }}
            </span>
            <span class="text-caption-2 text-text-hint truncate">
                {{ t("roughCut.editor.sourceClip.whole") }}
            </span>
        </div>
        <span
            v-if="length"
            class="text-body-3 text-text-hint shrink-0 self-start tabular-nums"
        >
            {{ length }}
        </span>
        <DesignButton
            class="shrink-0"
            variant="tertiary"
            size="small"
            icon="tabler:plus"
            :aria-label="t('roughCut.editor.sourceClip.add')"
            :title="t('roughCut.editor.sourceClip.add')"
            :disabled="!clip"
            @click="clip && emit('add', clip)"
        />
    </div>
</template>
