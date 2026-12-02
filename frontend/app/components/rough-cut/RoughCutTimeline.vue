<script setup lang="ts">
// The timeline: one video track (intro, clips, outro) under a ruler and a
// lane with the meeting's chapters. Split, delete, trim, drag to reorder,
// zoom, undo/redo, and drop a clip dragged in (CLIP_DRAG_TYPE, e.g. the whole
// source) into a gap. Edits are emitted as a new list of clips (see
// utils/roughCutTimeline.ts); the page applies them and rebuilds the program.
import { create } from "@bufbuild/protobuf";
import {
    RoughCutSegmentSchema,
    type RoughCutSegment,
} from "~~/src/gen/api/v1/api_pb";
import {
    isInDialog,
    isTypingTarget,
    useModifierLabels,
} from "~/composables/useVideoKeyboardControls";
import {
    secondsToFrames,
    type Playhead,
    type Program,
} from "~/utils/roughCutProgram";
import {
    chapterBoundaries,
    chapterEdges,
    chapterSpans,
    CLIP_DRAG_TYPE,
    clipAt,
    clipsFromDragData,
    fitClip,
    gapAtTime,
    gapTime,
    isGapClip,
    moveClip,
    movedIndex,
    removeClip,
    rulerStep,
    snapTime,
    splitClip,
    trimClip,
    type SourceChapters,
} from "~/utils/roughCutTimeline";

interface Props {
    program: Program;
    clips: readonly RoughCutSegment[];
    /** frame rate of the cut (the meeting's) */
    fps: number;
    /** the playhead, shared with the player */
    playhead: Playhead;
    /** the chapters of every source (the meeting and the other videos in
     * the Sources panel), each in its own frame rate */
    sources: readonly SourceChapters[];
    /** titles of the items in the cut, by VXID */
    titles: Record<string, string>;
    /** length in frames of each item in the cut, by VXID (for trimming) */
    sourceFrames: Record<string, number>;
    canUndo: boolean;
    canRedo: boolean;
    /** clips to highlight (indexes), e.g. a chapter hovered in the list */
    highlight?: readonly number[];
    /** the cut can only be looked at and played (the draft was deleted):
     * no split, delete, trim, drag or drop */
    readonly?: boolean;
}

const props = defineProps<Props>();
const selected = defineModel<number>("selected", { default: -1 });
const emit = defineEmits<{
    /** new clips, as one undo step; select = the clip to select after */
    edit: [clips: RoughCutSegment[], select?: number];
    /** clips dropped in from outside (the source), to insert into gap */
    drop: [clips: RoughCutSegment[], gap: number];
    seek: [sec: number];
    undo: [];
    redo: [];
    /** a press or drag on a clip is on (true) or over (false); the clips
     * must not change meanwhile, the drag holds their indexes */
    dragging: [on: boolean];
    /** the clip under the pointer (index), or -1; the chapter list
     * highlights its chapters */
    hover: [clipIndex: number];
}>();

const { t } = useI18n();

const PAD = 12; // px before 0 and after the end
const MAX_PX_PER_SEC = 150; // 3 px per frame at 50 fps
const DRAG_PX = 4; // movement before a press becomes a drag
const SNAP_PX = 8;

const { mod } = useModifierLabels();

// ---- Zoom ------------------------------------------------------------------

const scroller = useTemplateRef<HTMLDivElement>("scroller");
const { width: viewWidth } = useElementSize(scroller);
const scrollLeft = ref(0);

const duration = computed(() => props.program.duration);
/** px per second that shows the whole program */
const fitPx = computed(() =>
    duration.value > 0
        ? Math.max((viewWidth.value - 2 * PAD) / duration.value, 0.001)
        : 1,
);
const maxPx = computed(() => Math.max(MAX_PX_PER_SEC, fitPx.value));
// Fitted until the user zooms; stays fitted while clips change.
const fitted = ref(true);
const zoomPx = ref(1);
const pxPerSec = computed(() =>
    fitted.value ? fitPx.value : Math.max(zoomPx.value, fitPx.value),
);
const contentWidth = computed(() => duration.value * pxPerSec.value + 2 * PAD);

/** slider 0 (fit) … 100 (closest), logarithmic */
const zoomLevel = computed({
    get: () => {
        if (maxPx.value <= fitPx.value) return 0;
        return (
            (100 * Math.log(pxPerSec.value / fitPx.value)) /
            Math.log(maxPx.value / fitPx.value)
        );
    },
    set: (v: number) => {
        zoomAround(
            fitPx.value * (maxPx.value / fitPx.value) ** (v / 100),
            zoomAnchor(),
        );
    },
});

/** Zooms to px per second, keeping the time at viewport x where it is. */
function zoomAround(px: number, viewX: number) {
    const el = scroller.value;
    if (!el) return;
    const at = secAtView(viewX);
    const next = Math.min(Math.max(px, fitPx.value), maxPx.value);
    fitted.value = next <= fitPx.value * 1.0001;
    zoomPx.value = next;
    nextTick(() => {
        el.scrollLeft = Math.max(0, at * pxPerSec.value + PAD - viewX);
    });
}

/** Where the slider and buttons zoom around: the playhead when it is in
 * view, else the middle of the view (viewport x). */
function zoomAnchor() {
    const px = playheadX.value - scrollLeft.value;
    return px >= 0 && px <= viewWidth.value ? px : viewWidth.value / 2;
}

// The buttons zoom by a factor of 2.
const canZoomOut = computed(() => duration.value > 0 && !fitted.value);
const canZoomIn = computed(
    () => duration.value > 0 && pxPerSec.value < maxPx.value * 0.9999,
);
function zoomStep(dir: 1 | -1) {
    zoomAround(pxPerSec.value * 2 ** dir, zoomAnchor());
}

function fit() {
    fitted.value = true;
    nextTick(() => {
        if (scroller.value) scroller.value.scrollLeft = 0;
    });
}

function onWheel(e: WheelEvent) {
    if (!e.ctrlKey && !e.metaKey) return; // plain wheel scrolls
    e.preventDefault();
    const rect = scroller.value!.getBoundingClientRect();
    zoomAround(
        pxPerSec.value * Math.exp(-e.deltaY * 0.002),
        e.clientX - rect.left,
    );
}

const x = (sec: number) => sec * pxPerSec.value + PAD;
/** program seconds at x px from the viewport's left edge, within the
 * program unless clamp is false (a trim can pull a clip past either end) */
function secAtView(viewX: number, clamp = true) {
    const sec = (scrollLeft.value + viewX - PAD) / pxPerSec.value;
    return clamp ? Math.min(Math.max(sec, 0), duration.value) : sec;
}
function secAtEvent(e: PointerEvent, clamp = true) {
    const rect = scroller.value!.getBoundingClientRect();
    return secAtView(e.clientX - rect.left, clamp);
}

/** the playhead, in program seconds */
const time = computed(() => props.playhead.time.value);
const playheadX = computed(() => x(Math.min(time.value, duration.value)));

// Keep the playhead in view while it moves (playing, stepping).
watch(playheadX, (px) => {
    const el = scroller.value;
    if (!el || drag.value) return;
    if (px < el.scrollLeft || px > el.scrollLeft + el.clientWidth - PAD) {
        el.scrollLeft = Math.max(0, px - el.clientWidth * 0.1);
    }
});

// ---- Ruler -----------------------------------------------------------------

const ticks = computed(() => {
    const step = rulerStep(pxPerSec.value);
    const from = Math.max(0, Math.floor(secAtView(0) / step) - 1);
    const to = Math.ceil(secAtView(viewWidth.value) / step) + 1;
    const out: { sec: number; label: string }[] = [];
    for (let i = from; i <= to && i * step <= duration.value; i++) {
        const sec = i * step;
        out.push({
            sec,
            // HH:MM:SS
            label: framesToTimecode(Math.round(sec), 1).slice(0, 8),
        });
    }
    return out;
});

// ---- Lanes -----------------------------------------------------------------

const chapterTitles = computed(
    () =>
        new Map(
            props.sources.flatMap((s) =>
                s.chapters.map((c): [string, string] => [c.id, c.title]),
            ),
        ),
);
const sourceOf = computed(() => new Map(props.sources.map((s) => [s.vxid, s])));

const spans = computed(() =>
    props.sources.flatMap((s) =>
        chapterSpans(props.program, s.vxid, [...s.chapters], s.fps),
    ),
);

const items = computed(() =>
    props.program.entries.map((e, i) => {
        const clip = e.kind === "clip" ? props.clips[e.clipIndex] : undefined;
        // a clip of the meeting outside its chapters
        const gap =
            !!clip &&
            isGapClip(
                clip,
                clip.VXID,
                sourceOf.value.get(clip.VXID)?.chapters ?? [],
                sourceOf.value.get(clip.VXID)?.fps ?? 0,
            );
        const title =
            e.kind !== "clip"
                ? t(`roughCut.timeline.${e.kind}`)
                : gap
                  ? t("roughCut.timeline.gap")
                  : (clip?.chapterId &&
                        chapterTitles.value.get(clip.chapterId)) ||
                    props.titles[e.vxid] ||
                    e.vxid;
        return {
            key: `${i}:${e.kind}:${e.clipIndex}`,
            entry: e,
            index: i,
            gap,
            title,
            length: framesToTimecode(
                secondsToFrames(e.endSec - e.startSec, props.fps),
                props.fps,
            ),
        };
    }),
);

// ---- Pointer: scrub, select, trim, move -------------------------------------

type Drag =
    | { kind: "scrub" }
    | { kind: "press"; clipIndex: number; startX: number; sec: number }
    | { kind: "move"; clipIndex: number; gap: number; sec: number }
    | {
          kind: "trim";
          entryIndex: number;
          clipIndex: number;
          edge: "in" | "out";
          frame: number;
      };
const drag = shallowRef<Drag>();
/** the gap a clip dragged in from outside (HTML drag and drop) would land in */
const dropGap = ref<number>();
// After the handler that ends a drag, so its edit comes first. A drop holds
// the clips too: its gap is an index into them.
watch(
    () => drag.value !== undefined || dropGap.value !== undefined,
    (on) => emit("dragging", on),
);

function onPointerDown(e: PointerEvent) {
    if (e.button !== 0 || duration.value <= 0) return;
    const target = e.target as HTMLElement;
    (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
    // Read-only: a click anywhere only moves the playhead.
    const handle = props.readonly
        ? null
        : target.closest<HTMLElement>("[data-edge]");
    const item = props.readonly
        ? null
        : target.closest<HTMLElement>("[data-entry]");
    if (handle && item) {
        const entryIndex = Number(item.dataset.entry);
        const entry = props.program.entries[entryIndex]!;
        const edge = handle.dataset.edge as "in" | "out";
        selected.value = entry.clipIndex;
        drag.value = {
            kind: "trim",
            entryIndex,
            clipIndex: entry.clipIndex,
            edge,
            frame: edge === "in" ? entry.inFrame : entry.outFrame,
        };
        return;
    }
    const sec = secAtEvent(e);
    if (item) {
        const entry = props.program.entries[Number(item.dataset.entry)]!;
        if (entry.kind === "clip") {
            drag.value = {
                kind: "press",
                clipIndex: entry.clipIndex,
                startX: e.clientX,
                sec,
            };
            return;
        }
    }
    drag.value = { kind: "scrub" };
    seekTo(sec);
}

function onPointerMove(e: PointerEvent) {
    const d = drag.value;
    if (!d) return;
    const sec = secAtEvent(e, d.kind !== "trim");
    switch (d.kind) {
        case "scrub":
            seekTo(sec);
            return;
        case "press":
            if (Math.abs(e.clientX - d.startX) < DRAG_PX) return;
            drag.value = {
                kind: "move",
                clipIndex: d.clipIndex,
                gap: gapAt(sec),
                sec,
            };
            return;
        case "move":
            drag.value = { ...d, gap: gapAt(sec), sec };
            return;
        case "trim":
            drag.value = { ...d, frame: trimFrame(d, sec) };
            return;
    }
}

function onPointerUp() {
    const d = drag.value;
    drag.value = undefined;
    if (!d) return;
    switch (d.kind) {
        case "press":
            selected.value = d.clipIndex;
            seekTo(d.sec);
            return;
        case "move": {
            const list = [...props.clips];
            const next = moveClip(list, d.clipIndex, d.gap);
            if (next !== list) {
                emit("edit", next, movedIndex(d.clipIndex, d.gap));
            }
            return;
        }
        case "trim": {
            const clip = props.clips[d.clipIndex];
            if (!clip) return;
            const list = [...props.clips];
            const next = trimClip(
                list,
                d.clipIndex,
                d.edge,
                d.frame,
                props.sourceFrames[clip.VXID],
            );
            if (next !== list) emit("edit", next, d.clipIndex);
            return;
        }
    }
}

function onPointerCancel() {
    drag.value = undefined;
}

/** Moves the playhead to sec, snapped to a chapter start or end nearby. */
function seekTo(sec: number) {
    emit(
        "seek",
        snapTime(sec, chapterBoundaries(spans.value), SNAP_PX / pxPerSec.value),
    );
}

/** The gap (between clips) nearest to program time sec. */
function gapAt(sec: number): number {
    return gapAtTime(props.program, props.clips.length, sec);
}

/** x of a gap's marker */
function gapX(gap: number): number {
    return x(gapTime(props.program, gap));
}

// ---- Drop: a clip dragged in from outside (the whole source) ----------------

function isClipDrag(e: DragEvent) {
    return !!e.dataTransfer?.types.includes(CLIP_DRAG_TYPE);
}

function onDragOver(e: DragEvent) {
    if (props.readonly || !isClipDrag(e) || drag.value) return;
    e.preventDefault();
    e.dataTransfer!.dropEffect = "copy";
    if (duration.value <= 0) {
        dropGap.value = props.clips.length;
        return;
    }
    const rect = scroller.value!.getBoundingClientRect();
    dropGap.value = gapAt(secAtView(e.clientX - rect.left));
}

function onDragLeave(e: DragEvent) {
    const into = e.relatedTarget as Node | null;
    if (!into || !(e.currentTarget as Node).contains(into))
        dropGap.value = undefined;
}

function onDrop(e: DragEvent) {
    const gap = dropGap.value;
    dropGap.value = undefined;
    if (!isClipDrag(e)) return;
    e.preventDefault();
    const data = clipsFromDragData(e.dataTransfer!.getData(CLIP_DRAG_TYPE));
    const added = (data ?? [])
        .map((c) => fitClip(c, props.sourceFrames[c.VXID]))
        .filter((c) => c !== undefined)
        .map((c) => create(RoughCutSegmentSchema, c));
    if (!added.length || gap === undefined) return;
    emit("drop", added, gap);
}

/** The source frame a trim edge is dragged to, snapped and kept in range. */
function trimFrame(d: Extract<Drag, { kind: "trim" }>, sec: number): number {
    const entry = props.program.entries[d.entryIndex]!;
    // the playhead, clip edges, and the chapters' own starts and ends
    const targets = [time.value];
    for (const e of props.program.entries) targets.push(e.startSec, e.endSec);
    const source = sourceOf.value.get(entry.vxid);
    if (source) {
        targets.push(
            ...chapterEdges(
                entry,
                source.vxid,
                [...source.chapters],
                source.fps,
            ),
        );
    }
    const snapped = snapTime(sec, targets, SNAP_PX / pxPerSec.value);
    const frame =
        entry.inFrame + Math.round((snapped - entry.startSec) * entry.fps);
    if (d.edge === "in") {
        return Math.min(Math.max(frame, 0), entry.outFrame - 1);
    }
    // Unknown source length: only shorten (the source may end here).
    const end = props.sourceFrames[entry.vxid];
    return Math.max(
        Math.min(frame, end && end > 0 ? end : entry.outFrame),
        entry.inFrame + 1,
    );
}

// Below this width a clip has no room for its padding, border, text and trim
// handles; drawn with them it would be wider than its time and cover the next
// clip. It is drawn as a bar of its true width instead (zoom in to trim it).
const NARROW_PX = 16;

/** Where an item is drawn: as it is, or as the trim being dragged. */
function itemBox(index: number) {
    const e = props.program.entries[index]!;
    let start = e.startSec;
    let end = e.endSec;
    const d = drag.value;
    if (d?.kind === "trim" && d.entryIndex === index) {
        if (d.edge === "in") start += (d.frame - e.inFrame) / e.fps;
        else end = e.startSec + (d.frame - e.inFrame) / e.fps;
    }
    const width = Math.max((end - start) * pxPerSec.value, 2);
    return { left: x(start), width, narrow: width < NARROW_PX };
}

/** Every item's box, worked out once per change (zoom, clips, a drag). */
const boxes = computed(() => props.program.entries.map((_, i) => itemBox(i)));

const trimLabel = computed(() => {
    const d = drag.value;
    if (d?.kind !== "trim") return undefined;
    const e = props.program.entries[d.entryIndex]!;
    const frames = d.edge === "in" ? e.outFrame - d.frame : d.frame - e.inFrame;
    const box = itemBox(d.entryIndex);
    return {
        x: d.edge === "in" ? box.left : box.left + box.width,
        text: framesToTimecode(
            secondsToFrames(frames / e.fps, props.fps),
            props.fps,
        ),
    };
});

// ---- Commands ----------------------------------------------------------------

const splitTarget = computed(() => clipAt(props.program, time.value));
const canSplit = computed(() => {
    const s = splitTarget.value;
    const c = s && props.clips[s.clipIndex];
    return (
        !props.readonly &&
        !!c &&
        s.frame > Number(c.inSamples) &&
        s.frame < Number(c.outSamples)
    );
});

function split() {
    const s = splitTarget.value;
    if (!s || !canSplit.value) return;
    emit(
        "edit",
        splitClip([...props.clips], s.clipIndex, s.frame),
        s.clipIndex + 1,
    );
}

function remove() {
    const i = selected.value;
    if (props.readonly || i < 0 || i >= props.clips.length) return;
    emit("edit", removeClip([...props.clips], i), i);
}

// No edits from the keyboard while a drag is on: the drag holds clip
// indexes that an edit would shift.
function shortcutOk(e: KeyboardEvent) {
    return !e.repeat && !isTypingTarget(e) && !isInDialog(e) && !drag.value;
}
onKeyStroke(["s", "S"], (e) => {
    if (e.altKey || e.ctrlKey || e.metaKey || !shortcutOk(e)) return;
    e.preventDefault();
    split();
});
onKeyStroke(["Delete", "Backspace"], (e) => {
    if (e.altKey || e.ctrlKey || e.metaKey || !shortcutOk(e)) return;
    if (selected.value < 0) return;
    e.preventDefault();
    remove();
});
onKeyStroke(["z", "Z", "y", "Y"], (e) => {
    if (!(e.ctrlKey || e.metaKey) || e.altKey) return;
    if (isTypingTarget(e) || isInDialog(e)) return;
    if (drag.value) return;
    e.preventDefault();
    if (e.key.toLowerCase() === "y" || e.shiftKey) emit("redo");
    else emit("undo");
});
// Escape cancels a drag, else clears the selection, but only when focus is
// on the page or the timeline (not closing a menu or dialog elsewhere).
const root = useTemplateRef<HTMLDivElement>("root");
onKeyStroke("Escape", () => {
    if (drag.value) {
        drag.value = undefined;
        return;
    }
    const focused = document.activeElement;
    if (
        focused &&
        focused !== document.body &&
        !root.value?.contains(focused)
    ) {
        return;
    }
    selected.value = -1;
});
</script>

<template>
    <div ref="root" class="flex min-h-0 grow flex-col gap-2">
        <div class="flex flex-wrap items-center gap-1">
            <h2 class="text-title-3 text-text-default mr-2">
                {{ t("roughCut.editor.timeline") }}
            </h2>
            <DesignButton
                variant="tertiary"
                size="xsmall"
                icon="tabler:scissors"
                :aria-label="t('roughCut.timeline.split')"
                :title="t('roughCut.timeline.split')"
                :disabled="!canSplit"
                @click="split"
            />
            <DesignButton
                variant="tertiary"
                size="xsmall"
                icon="tabler:trash"
                :aria-label="t('roughCut.timeline.delete')"
                :title="t('roughCut.timeline.delete')"
                :disabled="readonly || selected < 0"
                @click="remove"
            />
            <DesignButton
                variant="tertiary"
                size="xsmall"
                icon="tabler:arrow-back-up"
                :aria-label="t('roughCut.timeline.undo', { key: mod })"
                :title="t('roughCut.timeline.undo', { key: mod })"
                :disabled="!canUndo"
                @click="emit('undo')"
            />
            <DesignButton
                variant="tertiary"
                size="xsmall"
                icon="tabler:arrow-forward-up"
                :aria-label="t('roughCut.timeline.redo', { key: mod })"
                :title="t('roughCut.timeline.redo', { key: mod })"
                :disabled="!canRedo"
                @click="emit('redo')"
            />
            <div class="ml-auto flex w-64 items-center gap-1">
                <DesignButton
                    variant="tertiary"
                    size="xsmall"
                    icon="tabler:zoom-out"
                    :aria-label="t('roughCut.timeline.zoomOut')"
                    :title="t('roughCut.timeline.zoomOut')"
                    :disabled="!canZoomOut"
                    @click="zoomStep(-1)"
                />
                <DesignSlider
                    v-model="zoomLevel"
                    :min="0"
                    :max="100"
                    :step="0.5"
                    :disabled="duration <= 0"
                    :aria-label="t('roughCut.timeline.zoom', { key: mod })"
                    :title="t('roughCut.timeline.zoom', { key: mod })"
                />
                <DesignButton
                    variant="tertiary"
                    size="xsmall"
                    icon="tabler:zoom-in"
                    :aria-label="t('roughCut.timeline.zoomIn')"
                    :title="t('roughCut.timeline.zoomIn')"
                    :disabled="!canZoomIn"
                    @click="zoomStep(1)"
                />
                <DesignButton
                    variant="tertiary"
                    size="xsmall"
                    icon="tabler:arrows-horizontal"
                    :aria-label="t('roughCut.timeline.fit')"
                    :title="t('roughCut.timeline.fit')"
                    :disabled="fitted || duration <= 0"
                    @click="fit"
                />
            </div>
        </div>

        <div
            ref="scroller"
            class="bg-surface-indent scrollbar-minimal relative min-h-0 grow overflow-x-auto overflow-y-hidden rounded-xl select-none"
            :class="
                dropGap !== undefined
                    ? 'ring-primary-contrast ring-2 ring-inset'
                    : ''
            "
            @scroll="scrollLeft = ($event.target as HTMLElement).scrollLeft"
            @wheel="onWheel"
            @dragover="onDragOver"
            @dragleave="onDragLeave"
            @drop="onDrop"
        >
            <p
                v-if="duration <= 0"
                class="text-caption-1 text-text-hint flex h-full items-center justify-center px-4 text-center"
            >
                {{
                    t(
                        sources.some((s) => s.chapters.length)
                            ? "roughCut.timeline.empty"
                            : "roughCut.timeline.emptyNoChapters",
                    )
                }}
            </p>
            <div
                v-else
                class="relative h-full min-h-32 touch-none"
                :class="drag?.kind === 'move' ? 'cursor-grabbing' : ''"
                :style="{ width: `${contentWidth}px` }"
                @pointerdown="onPointerDown"
                @pointermove="onPointerMove"
                @pointerup="onPointerUp"
                @pointercancel="onPointerCancel"
                @lostpointercapture="onPointerUp"
            >
                <!-- Ruler -->
                <div
                    class="border-border-1 absolute inset-x-0 top-0 h-6 cursor-pointer border-b"
                >
                    <div
                        v-for="tick in ticks"
                        :key="tick.sec"
                        class="text-caption-2 text-text-hint border-border-1 absolute top-0 h-full border-l pl-1 font-mono tabular-nums"
                        :style="{ left: `${x(tick.sec)}px` }"
                    >
                        {{ tick.label }}
                    </div>
                </div>

                <!-- Chapters -->
                <div class="absolute inset-x-0 top-7 h-6 cursor-pointer">
                    <div
                        v-for="(s, i) in spans"
                        :key="`${s.id}-${i}`"
                        class="text-caption-2 text-text-muted bg-semantic-info/15 border-semantic-info/50 absolute inset-y-0 truncate border px-1.5 leading-6"
                        :class="[
                            s.startsHere ? 'rounded-l-md' : 'border-l-0',
                            s.endsHere ? 'rounded-r-md' : 'border-r-0',
                        ]"
                        :style="{
                            left: `${x(s.startSec)}px`,
                            width: `${(s.endSec - s.startSec) * pxPerSec}px`,
                        }"
                        :title="s.title"
                    >
                        {{ s.title }}
                    </div>
                </div>

                <!-- V1 -->
                <div class="absolute inset-x-0 top-14 bottom-2">
                    <div
                        v-for="item in items"
                        :key="item.key"
                        :data-entry="item.index"
                        @mouseenter="
                            emit(
                                'hover',
                                item.entry.kind === 'clip'
                                    ? item.entry.clipIndex
                                    : -1,
                            )
                        "
                        @mouseleave="emit('hover', -1)"
                        class="group absolute inset-y-0 flex flex-col justify-between overflow-hidden"
                        :class="[
                            boxes[item.index]!.narrow
                                ? 'rounded-sm'
                                : 'rounded-md border px-1.5 py-1',
                            item.entry.kind !== 'clip'
                                ? 'bg-text-hint/20 border-text-hint/40 cursor-pointer'
                                : item.gap
                                  ? 'bg-primary-contrast/10 border-primary-contrast/50 cursor-grab border-dashed'
                                  : 'bg-primary-contrast/25 border-primary-contrast/50 cursor-grab',
                            // Read-only: a click only moves the playhead.
                            readonly && 'cursor-pointer!',
                            // Selected (ring) and highlighted (from the
                            // Sources panel or a chapter row) show together.
                            item.entry.kind === 'clip' &&
                            item.entry.clipIndex === selected
                                ? 'ring-primary-contrast ring-2'
                                : '',
                            item.entry.kind === 'clip' &&
                            highlight?.includes(item.entry.clipIndex)
                                ? 'bg-primary-contrast/45'
                                : '',
                            drag?.kind === 'move' &&
                            drag.clipIndex === item.entry.clipIndex &&
                            item.entry.kind === 'clip'
                                ? 'opacity-40'
                                : '',
                            drag?.kind === 'trim' &&
                            drag.entryIndex === item.index
                                ? 'z-10'
                                : '',
                        ]"
                        :style="{
                            left: `${boxes[item.index]!.left}px`,
                            width: `${boxes[item.index]!.width}px`,
                        }"
                        :title="`${item.title} · ${item.length}`"
                    >
                        <template v-if="!boxes[item.index]!.narrow">
                            <span
                                class="text-caption-1 text-text-default truncate"
                            >
                                <span
                                    v-if="item.entry.kind === 'clip'"
                                    class="text-text-hint"
                                    >{{ item.entry.clipIndex + 1 }}</span
                                >
                                {{ item.title }}
                            </span>
                            <span
                                class="text-caption-2 text-text-hint truncate font-mono tabular-nums"
                            >
                                {{ item.length }}
                            </span>
                            <template
                                v-if="item.entry.kind === 'clip' && !readonly"
                            >
                                <div
                                    data-edge="in"
                                    class="hover:bg-primary-contrast/60 absolute inset-y-0 left-0 w-2 cursor-ew-resize"
                                    :title="t('roughCut.timeline.trimIn')"
                                />
                                <div
                                    data-edge="out"
                                    class="hover:bg-primary-contrast/60 absolute inset-y-0 right-0 w-2 cursor-ew-resize"
                                    :title="t('roughCut.timeline.trimOut')"
                                />
                            </template>
                        </template>
                    </div>
                </div>

                <!-- Where a dragged clip will land -->
                <div
                    v-if="drag?.kind === 'move' || dropGap !== undefined"
                    class="bg-primary-contrast pointer-events-none absolute top-14 bottom-2 z-20 w-0.5 -translate-x-1/2"
                    :style="{
                        left: `${gapX(drag?.kind === 'move' ? drag.gap : dropGap!)}px`,
                    }"
                />
                <div
                    v-if="trimLabel"
                    class="text-caption-2 bg-surface-raise text-text-default pointer-events-none absolute top-7 z-20 -translate-x-1/2 rounded px-1.5 py-0.5 font-mono tabular-nums shadow"
                    :style="{ left: `${trimLabel.x}px` }"
                >
                    {{ trimLabel.text }}
                </div>

                <!-- Playhead -->
                <div
                    class="bg-semantic-error pointer-events-none absolute top-0 bottom-0 z-30 w-px"
                    :style="{ left: `${playheadX}px` }"
                >
                    <div
                        class="bg-semantic-error absolute -top-0 -left-1 size-2 rotate-45"
                    />
                </div>
            </div>
        </div>
    </div>
</template>
