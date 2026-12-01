<script setup lang="ts">
// The meeting's chapters as checkboxes (docs/rough-cut-editor-plan.md,
// Phase 4). A chapter is ticked as far as the meeting's clips cover it, so
// trims and splits on the timeline show here too; partly used chapters show
// how much ("2:17 of 2:40"). Ticking adds the missing parts in meeting
// order, unticking takes the chapter out of every clip; each is one edit.
// The list stays in meeting order; a used chapter shows the numbers of the
// clips that hold it (as on the timeline), highlights them on hover and
// finds them in the cut on click. The other way round, as on the timeline:
// a clip hovered there gives its chapters a background here, the selected
// clip a border.
import { create } from "@bufbuild/protobuf";
import {
    RoughCutSegmentSchema,
    type RoughCutChapter,
    type RoughCutSegment,
} from "~~/src/gen/api/v1/api_pb";
import { framesToDuration } from "~/utils/roughCutTime";
import {
    addChapter,
    chapterClips,
    chapterUsage,
    removeChapter,
} from "~/utils/roughCutTimeline";

const props = defineProps<{
    chapters: RoughCutChapter[];
    clips: RoughCutSegment[];
    meetingVxid: string;
    /** the meeting's frame rate (the chapters' frames are at it) */
    fps: number;
    disabled?: boolean;
    /** the clip hovered on the timeline (index), or -1: its chapters get a
     * background */
    highlightClip?: number;
    /** the clip selected on the timeline (index), or -1: its chapters get
     * a border */
    selectedClip?: number;
}>();

const emit = defineEmits<{
    /** the new clips, and the clip to select (-1 for none) */
    edit: [clips: RoughCutSegment[], select: number];
    /** show the chapter's start in the Source player (seconds in the file) */
    show: [sec: number];
    /** select clip clipIndex and show where the chapter starts in it */
    find: [clipIndex: number, chapter: RoughCutChapter];
    /** the clips to highlight on the timeline (empty for none) */
    highlight: [clipIndexes: number[]];
}>();

const { t } = useI18n();

const rows = computed(() =>
    props.chapters.map((chapter) => {
        const usage = chapterUsage(
            props.clips,
            props.meetingVxid,
            chapter,
            props.fps,
        );
        let total = framesToDuration(usage.totalFrames, props.fps);
        let used = framesToDuration(usage.usedFrames, props.fps);
        // In whole seconds a partly used chapter can read "2:40 of 2:40"
        // (a frame short) or "0:00 of 2:40": show frames then.
        if (usage.state === "partial" && (used === total || used === "0:00")) {
            total = framesToDuration(usage.totalFrames, props.fps, true);
            used = framesToDuration(usage.usedFrames, props.fps, true);
        }
        const clips = chapterClips(
            props.clips,
            props.meetingVxid,
            chapter,
            props.fps,
        );
        return {
            chapter,
            state: usage.state,
            clips,
            clipLabel: clips.length
                ? t(
                      "roughCut.editor.chapterList.clips",
                      { n: clips.map((i) => i + 1).join(", ") },
                      clips.length,
                  )
                : "",
            used,
            total,
            /** the length as one phrase, for hover and screen readers */
            time:
                usage.state === "partial"
                    ? t("roughCut.editor.chapterList.partly", { used, total })
                    : total,
        };
    }),
);

type Row = (typeof rows.value)[number];

function toggle(chapter: RoughCutChapter, on: boolean) {
    if (on) {
        const out = addChapter(
            props.clips,
            props.meetingVxid,
            chapter,
            props.fps,
            (c) => create(RoughCutSegmentSchema, c),
        );
        if (out.clips !== props.clips) emit("edit", out.clips, out.index);
    } else {
        const out = removeChapter(
            props.clips,
            props.meetingVxid,
            chapter,
            props.fps,
        );
        // Keep the selected clip selected if it is left whole (its index
        // may change); otherwise select none.
        const sel = props.clips[props.selectedClip ?? -1];
        if (out !== props.clips) emit("edit", out, sel ? out.indexOf(sel) : -1);
    }
}

// The row the pointer is on, else the one keyboard focus is in; its clips
// are highlighted on the timeline.
const pointerRow = ref<string>();
const focusRow = ref<string>();
const highlighted = computed(() => {
    const id = pointerRow.value ?? focusRow.value;
    return rows.value.find((r) => r.chapter.id === id)?.clips ?? [];
});
watch(highlighted, (v, old) => {
    if (v.join() !== old?.join()) emit("highlight", v);
});
onBeforeUnmount(() => emit("highlight", []));

// The chapters of the clip hovered and of the clip selected on the
// timeline, as on the timeline: hover a background, selected a border.
function chaptersOf(clipIndex: number | undefined): Set<string> {
    if (clipIndex === undefined || clipIndex < 0) return new Set();
    return new Set(
        rows.value
            .filter((r) => r.clips.includes(clipIndex))
            .map((r) => r.chapter.id),
    );
}
const hoveredOnTimeline = computed(() => chaptersOf(props.highlightClip));
const selectedOnTimeline = computed(() => chaptersOf(props.selectedClip));

// Keep the first of them in view in a long list.
const listEl = useTemplateRef<HTMLUListElement>("listEl");
function reveal(ids: Set<string>) {
    const first = rows.value.find((r) => ids.has(r.chapter.id));
    if (!first) return;
    void nextTick(() =>
        listEl.value
            ?.querySelector(`[data-chapter="${CSS.escape(first.chapter.id)}"]`)
            ?.scrollIntoView({ block: "nearest" }),
    );
}
watch(
    () => props.highlightClip,
    () => reveal(hoveredOnTimeline.value),
);
// Not when the selection comes from clicking a row here: that row is in
// view, and the clip may also hold chapters above it.
let selectingFromList = false;
watch(
    () => props.selectedClip,
    () => {
        if (selectingFromList) selectingFromList = false;
        else reveal(selectedOnTimeline.value);
    },
);

/** A used chapter: find it in the cut. Otherwise: show it in Source. */
function open(row: Row) {
    const first = row.clips[0];
    if (first !== undefined) {
        selectingFromList = first !== props.selectedClip;
        emit("find", first, row.chapter);
    } else if (props.fps > 0)
        emit("show", Number(row.chapter.inFrames) / props.fps);
}

function openLabel(row: Row) {
    const action = t(
        row.clips.length
            ? "roughCut.editor.chapterList.find"
            : "roughCut.editor.chapterList.show",
        { title: row.chapter.title },
    );
    // The label replaces the button's text, so it carries the clips too.
    return row.clipLabel ? `${action} (${row.clipLabel})` : action;
}
</script>

<template>
    <p v-if="!chapters.length" class="text-caption-1 text-text-hint">
        {{ t("roughCut.editor.chapterList.none") }}
    </p>
    <ul
        v-else
        ref="listEl"
        class="-mx-1 flex min-h-0 flex-col overflow-y-auto"
        @mouseleave="pointerRow = undefined"
    >
        <li
            v-for="row in rows"
            :key="row.chapter.id"
            :data-chapter="row.chapter.id"
            class="hover:bg-surface-indent flex items-center gap-2 rounded-lg px-1 py-1"
            :class="[
                hoveredOnTimeline.has(row.chapter.id)
                    ? 'bg-primary-contrast/25'
                    : '',
                selectedOnTimeline.has(row.chapter.id)
                    ? 'ring-primary-contrast ring-2 ring-inset'
                    : '',
            ]"
            @mouseenter="pointerRow = row.chapter.id"
            @focusin="focusRow = row.chapter.id"
            @focusout="focusRow = undefined"
        >
            <DesignCheckbox
                :model-value="row.state === 'full'"
                :indeterminate="row.state === 'partial'"
                :disabled="disabled || !fps"
                :aria-label="row.chapter.title"
                @update:model-value="toggle(row.chapter, $event)"
            />
            <button
                type="button"
                class="ds-focus-ring group flex min-w-0 grow cursor-pointer flex-col rounded text-left"
                :title="openLabel(row)"
                :aria-label="openLabel(row)"
                @click="open(row)"
            >
                <span
                    class="text-body-3 text-text-default truncate group-hover:underline"
                >
                    {{ row.chapter.title }}
                </span>
                <span
                    v-if="row.clipLabel"
                    class="text-caption-2 text-text-hint truncate"
                >
                    {{ row.clipLabel }}
                </span>
            </button>
            <!-- Lined up with the title and clip lines: the length, or for a
                 partly used chapter how much is used over "of" the length. -->
            <span
                class="flex shrink-0 flex-col items-end self-start tabular-nums"
                :title="row.time"
                :aria-label="row.time"
            >
                <span
                    class="text-body-3"
                    :class="
                        row.state === 'partial'
                            ? 'text-text-default'
                            : 'text-text-hint'
                    "
                >
                    {{ row.state === "partial" ? row.used : row.total }}
                </span>
                <span
                    v-if="row.state === 'partial'"
                    class="text-caption-2 text-text-hint"
                >
                    {{
                        t("roughCut.editor.chapterList.ofTotal", {
                            total: row.total,
                        })
                    }}
                </span>
            </span>
        </li>
    </ul>
</template>
