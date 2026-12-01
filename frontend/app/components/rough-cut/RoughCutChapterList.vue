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
// The gaps between chapters (a second or more) are rows too, in meeting
// order, ticked on their own. With "keep gaps", ticking a chapter also adds
// the gaps to its neighbours in the cut, and unticking takes them out.
import { create } from "@bufbuild/protobuf";
import {
    RoughCutSegmentSchema,
    type RoughCutSegment,
} from "~~/src/gen/api/v1/api_pb";
import { framesToDuration } from "~/utils/roughCutTime";
import {
    addChapter,
    addChapterWithGaps,
    chapterClips,
    chapterUsage,
    removeChapter,
    removeChapterWithGaps,
    type SourceGap,
    type TimelineChapter,
    type TimelineClip,
} from "~/utils/roughCutTimeline";

const props = defineProps<{
    chapters: readonly TimelineChapter[];
    /** the gaps between the chapters (sourceGaps), for "keep gaps" */
    gaps?: readonly SourceGap[];
    /** the gaps shown as rows */
    listedGaps?: readonly SourceGap[];
    /** ticking a chapter also adds the gaps to its neighbours in the cut */
    keepGaps?: boolean;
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
    find: [clipIndex: number, chapter: TimelineChapter];
    /** the clips to highlight on the timeline (empty for none) */
    highlight: [clipIndexes: number[]];
}>();

const { t } = useI18n();

// Chapters and gaps, in meeting order.
const items = computed(() =>
    [
        ...props.chapters.map((chapter, index) => ({
            key: `chapter:${chapter.id}:${index}`,
            index,
            chapter,
            title: chapter.title,
            name: chapter.title,
        })),
        ...(props.listedGaps ?? []).map((gap) => ({
            key: gap.key,
            index: -1,
            chapter: gap as TimelineChapter,
            title: t("roughCut.editor.chapterList.gap"),
            name: gapName(gap),
        })),
    ].sort(
        (a, b) =>
            Number(a.chapter.inFrames - b.chapter.inFrames) ||
            Number(a.chapter.outFrames - b.chapter.outFrames),
    ),
);

/** A gap told apart from the others, for hover and screen readers. */
function gapName(gap: SourceGap): string {
    const before = props.chapters[gap.before];
    const after = props.chapters[gap.after];
    if (before)
        return t("roughCut.editor.chapterList.gapAfter", {
            title: before.title,
        });
    if (after)
        return t("roughCut.editor.chapterList.gapBefore", {
            title: after.title,
        });
    return t("roughCut.editor.chapterList.gap");
}

const rows = computed(() =>
    items.value.map(({ key, index, chapter, title, name }) => {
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
            key,
            /** the chapter's index, or -1 for a gap */
            index,
            gap: index < 0,
            chapter,
            title,
            name,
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

function toggle(row: Row, on: boolean) {
    const make = (c: TimelineClip) => create(RoughCutSegmentSchema, c);
    const withGaps = props.keepGaps && !row.gap;
    if (on) {
        const out = withGaps
            ? addChapterWithGaps(
                  props.clips,
                  props.meetingVxid,
                  props.chapters,
                  row.index,
                  props.gaps ?? [],
                  props.fps,
                  make,
              )
            : addChapter(
                  props.clips,
                  props.meetingVxid,
                  row.chapter,
                  props.fps,
                  make,
              );
        if (out.clips !== props.clips) emit("edit", out.clips, out.index);
    } else {
        const out = withGaps
            ? removeChapterWithGaps(
                  props.clips,
                  props.meetingVxid,
                  props.chapters,
                  row.index,
                  props.gaps ?? [],
                  props.fps,
              )
            : removeChapter(
                  props.clips,
                  props.meetingVxid,
                  row.chapter,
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
    return rows.value.find((r) => r.key === id)?.clips ?? [];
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
        rows.value.filter((r) => r.clips.includes(clipIndex)).map((r) => r.key),
    );
}
const hoveredOnTimeline = computed(() => chaptersOf(props.highlightClip));
const selectedOnTimeline = computed(() => chaptersOf(props.selectedClip));

// Keep the first of them in view in a long list.
const listEl = useTemplateRef<HTMLUListElement>("listEl");
function reveal(ids: Set<string>) {
    const first = rows.value.find((r) => ids.has(r.key));
    if (!first) return;
    void nextTick(() =>
        listEl.value
            ?.querySelector(`[data-chapter="${CSS.escape(first.key)}"]`)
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
        { title: row.name },
    );
    // The label replaces the button's text, so it carries the clips too.
    return row.clipLabel ? `${action} (${row.clipLabel})` : action;
}
</script>

<template>
    <!-- One line per row: tick, title (finds it in the cut, or shows it in
         Source), the clips that hold it, and its length ("0:48 / 1:48" when
         partly used). Gaps are quieter rows of their own. -->
    <ul
        ref="listEl"
        class="scrollbar-minimal flex min-h-0 flex-col overflow-y-auto"
        @mouseleave="pointerRow = undefined"
    >
        <li
            v-for="row in rows"
            :key="row.key"
            :data-chapter="row.key"
            class="flex shrink-0 items-center gap-2 rounded-md px-1.5 transition-colors"
            :class="[
                row.gap ? 'h-7' : 'h-8',
                hoveredOnTimeline.has(row.key)
                    ? 'bg-primary-contrast/15'
                    : 'hover:bg-surface-indent',
                selectedOnTimeline.has(row.key)
                    ? 'ring-primary-contrast/70 ring-1 ring-inset'
                    : '',
            ]"
            @mouseenter="pointerRow = row.key"
            @focusin="focusRow = row.key"
            @focusout="focusRow = undefined"
        >
            <DesignCheckbox
                :model-value="row.state === 'full'"
                :indeterminate="row.state === 'partial'"
                :disabled="disabled || !fps"
                :aria-label="row.name"
                @update:model-value="toggle(row, $event)"
            />
            <button
                type="button"
                class="ds-focus-ring min-w-0 grow cursor-pointer truncate rounded text-left hover:underline"
                :class="
                    row.gap
                        ? 'text-caption-1 text-text-hint italic'
                        : 'text-body-3 text-text-default'
                "
                :title="openLabel(row)"
                :aria-label="openLabel(row)"
                @click="open(row)"
            >
                {{ row.title }}
            </button>
            <span
                v-if="row.clips.length"
                class="text-caption-2 text-text-muted bg-surface-indent shrink-0 rounded px-1 tabular-nums"
                :title="row.clipLabel"
                aria-hidden="true"
            >
                {{ row.clips.map((i) => i + 1).join(", ") }}
            </span>
            <span
                class="text-caption-1 shrink-0 tabular-nums"
                :title="row.time"
                :aria-label="row.time"
            >
                <template v-if="row.state === 'partial'">
                    <span class="text-text-default">{{ row.used }}</span>
                    <span class="text-text-hint"> / {{ row.total }}</span>
                </template>
                <span v-else class="text-text-hint">{{ row.total }}</span>
            </span>
        </li>
    </ul>
</template>
