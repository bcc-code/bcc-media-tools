<script setup lang="ts">
// The source as a card: drag it onto the timeline to put it in a gap, or +
// to add it at the end. What it adds (one clip, or one per chapter and gap)
// is decided by RoughCutSourcePanel and comes in as `clips`. Its title
// shows it in the Source player; `active` marks the one playing there. It
// has no box of its own: RoughCutSourcePanel draws one around it and the
// source's chapters.
import type { RoughCutAsset, RoughCutSegment } from "~~/src/gen/api/v1/api_pb";
import { startClipsDrag } from "~/utils/roughCutTimeline";

const props = defineProps<{
    asset?: RoughCutAsset;
    vxid: string;
    /** what adding it puts in the cut; empty while it can't be added */
    clips: RoughCutSegment[];
    /** under the title, e.g. "13:59 · 8 chapters" */
    meta: string;
    /** what + does, for its tooltip */
    addLabel: string;
    /** it plays in the Source player now (its group shows it) */
    active?: boolean;
    /** it is the meeting: the main source, labelled so */
    meeting?: boolean;
    /** the cut has clips from it already: no +, it would add it all again
     * (dragging still can, after the "Already in the cut" question) */
    inCut?: boolean;
    /** show × to take it off the panel */
    removable?: boolean;
}>();

const emit = defineEmits<{
    /** add the clips at the end of the cut */
    add: [clips: RoughCutSegment[]];
    /** show it in the Source player */
    show: [];
    remove: [];
}>();

const { t } = useI18n();

const title = computed(() => props.asset?.title || props.vxid);

const iconButton =
    "ds-focus-ring text-text-default hover:bg-surface-raise flex size-7 cursor-pointer items-center justify-center rounded-full transition active:scale-95 disabled:pointer-events-none disabled:opacity-50";

function onDragStart(e: DragEvent) {
    startClipsDrag(e, props.clips);
}
</script>

<template>
    <div
        class="flex items-center gap-2 rounded-lg py-1.5 pr-1 pl-1.5 transition-colors"
        :class="
            clips.length
                ? 'hover:bg-surface-indent cursor-grab active:cursor-grabbing'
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
        <button
            type="button"
            class="ds-focus-ring flex min-w-0 grow cursor-pointer flex-col items-start rounded-md text-left"
            :aria-pressed="active"
            :aria-label="t('roughCut.sources.show', { title })"
            @click="emit('show')"
        >
            <span class="text-body-3 text-text-default max-w-full truncate">
                {{ title }}
            </span>
            <span class="flex max-w-full items-center gap-1.5">
                <span
                    v-if="meeting"
                    class="bg-primary-contrast/15 text-primary-contrast text-caption-2 shrink-0 rounded px-1 font-medium"
                >
                    {{ t("roughCut.sources.meeting") }}
                </span>
                <span
                    class="text-caption-2 text-text-hint truncate tabular-nums"
                >
                    {{ meta }}
                </span>
            </span>
        </button>
        <!-- Round icon buttons, close together: add it, take it off. -->
        <div class="flex shrink-0 items-center gap-0.5">
            <button
                v-if="!inCut"
                type="button"
                :class="iconButton"
                :aria-label="addLabel"
                :title="addLabel"
                :disabled="!clips.length"
                @click="emit('add', clips)"
            >
                <Icon name="tabler:plus" class="size-4" aria-hidden="true" />
            </button>
            <button
                v-if="removable"
                type="button"
                :class="iconButton"
                :aria-label="t('roughCut.sources.remove', { title })"
                :title="t('roughCut.sources.removeHint')"
                @click="emit('remove')"
            >
                <Icon name="tabler:x" class="size-4" aria-hidden="true" />
            </button>
        </div>
    </div>
</template>
