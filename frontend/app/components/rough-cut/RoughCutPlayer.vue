<script setup lang="ts">
// One player with a Source / Program switch (plan decision 7).
//
// Source plays one item (the meeting for now). Program plays the cut: intro,
// clips and outro one after the other. It has two <video> elements that take
// turns: while one plays a clip, the other loads the next one and waits on
// its first frame, so a cut doesn't stall on loading. Clips that continue
// straight on in the same file play through without a switch. The switch
// happens within about a frame of the cut; the saved cut list is exact.
import type { RoughCutAsset } from "~~/src/gen/api/v1/api_pb";
import {
    isInDialog,
    isTypingTarget,
} from "~/composables/useVideoKeyboardControls";
import {
    programContinues,
    programLocate,
    programTimeOf,
    secondsToFrames,
    type Playhead,
    type Program,
    type ProgramEntry,
} from "~/utils/roughCutProgram";

type Mode = "source" | "program";

interface Props {
    /** the item shown in Source */
    source?: RoughCutAsset;
    program: Program;
    /** frame rate of the cut (the meeting's) */
    programFps: number;
    /** the playhead in the program, shared with the timeline */
    playhead?: Playhead;
}

const props = defineProps<Props>();
const mode = defineModel<Mode>("mode", { default: "source" });

const { t } = useI18n();
const config = useRuntimeConfig();

function previewUrl(vxid: string) {
    return `${config.public.grpcUrl}/rough-cut/preview?vxid=${encodeURIComponent(vxid)}`;
}

// Shown frames sit a hair after the frame's start so float error never
// shows the frame before.
const NUDGE = 1e-3;

const playing = ref(false);
const rate = ref("1");
// Remembered in this browser: editors who cut without sound keep it off.
const muted = useLocalStorage("roughCut.muted", false);
const speeds = computed(() =>
    ["0.5", "1", "1.5", "2"].map((v) => ({ value: v, label: `${v}×` })),
);
const modes = computed(() => [
    // Program first: the editor opens on it whenever the cut has clips.
    { value: "program", label: t("roughCut.player.program") },
    { value: "source", label: t("roughCut.player.source") },
]);

// ---- Source ----------------------------------------------------------------

const sourceEl = useTemplateRef<HTMLVideoElement>("sourceEl");
const sourceTime = ref(0);
const sourceLoading = ref(true);
const sourceFailed = ref(false);
/** the file's own length, for an item whose frame rate is unknown */
const sourceMediaDuration = ref(0);
const sourceFps = computed(() => props.source?.frameRate ?? 0);
const sourceDuration = computed(() =>
    sourceFps.value > 0
        ? Number(props.source?.durationFrames ?? 0n) / sourceFps.value
        : sourceMediaDuration.value,
);
const sourceSrc = computed(() =>
    props.source ? previewUrl(props.source.VXID) : undefined,
);
watch(sourceSrc, () => {
    sourceTime.value = 0;
    sourceMediaDuration.value = 0;
    sourceLoading.value = true;
    sourceFailed.value = false;
});

function onSourceMetadata() {
    const d = sourceEl.value?.duration ?? 0;
    sourceMediaDuration.value = Number.isFinite(d) ? d : 0;
}

function seekSource(sec: number) {
    const el = sourceEl.value;
    const end = Math.max(0, sourceDuration.value - 1 / (sourceFps.value || 25));
    const t = Math.min(Math.max(sec, 0), end);
    sourceTime.value = t;
    if (el) el.currentTime = t + NUDGE;
}

// ---- Program ---------------------------------------------------------------

const slotA = useTemplateRef<HTMLVideoElement>("slotA");
const slotB = useTemplateRef<HTMLVideoElement>("slotB");
const slotEl = (slot: number) => (slot === 0 ? slotA.value : slotB.value);

/** the slot that is shown and plays */
const active = ref(0);
/** what each slot is cued to: entry index, and whether its frame is ready;
 * id tells a cue apart from a later one of the same entry */
interface Slot {
    index: number;
    ready: boolean;
    id: number;
}
let cueSeq = 0;
const emptySlot = (): Slot => ({ index: -1, ready: false, id: ++cueSeq });
const slots = reactive<Slot[]>([emptySlot(), emptySlot()]);
/** the entry playing */
const current = ref(0);
/** the playhead in the program, in seconds (the timeline draws it) */
const programTime = props.playhead?.time ?? ref(0);
const programWaiting = ref(false);
/** the item that failed to play, if any */
const programFailed = ref("");
// Bumped on every seek, so a cue that finishes after a newer seek does nothing.
let generation = 0;

const entries = computed(() => props.program.entries);
const currentEntry = computed<ProgramEntry | undefined>(
    () => entries.value[current.value],
);

/** Resolves true once el shows the frame at sec, false if it can't play. */
function waitFor(el: HTMLVideoElement, ok: string): Promise<boolean> {
    return new Promise((resolve) => {
        const done = (v: boolean) => {
            el.removeEventListener(ok, onOk);
            el.removeEventListener("error", onErr);
            resolve(v);
        };
        const onOk = () => done(true);
        const onErr = () => done(false);
        el.addEventListener(ok, onOk);
        el.addEventListener("error", onErr);
    });
}

async function cue(slot: number, index: number, sourceSec: number) {
    const el = slotEl(slot);
    const entry = entries.value[index];
    if (!el || !entry) return false;
    const id = ++cueSeq;
    slots[slot] = { index, ready: false, id };
    const src = previewUrl(entry.vxid);
    // A failed element never retries by itself, so reload it.
    if (el.getAttribute("src") !== src || el.error) {
        el.setAttribute("src", src);
        el.load();
    }
    if (el.readyState < HTMLMediaElement.HAVE_METADATA) {
        if (!(await waitFor(el, "loadedmetadata"))) return false;
    }
    el.playbackRate = Number(rate.value);
    const seeked = waitFor(el, "seeked");
    el.currentTime = sourceSec + NUDGE;
    if (!(await seeked)) return false;
    if (slots[slot]!.id !== id) return false;
    slots[slot]!.ready = true;
    return true;
}

/** The next entry after `index` that needs a switch of video. */
function nextSwitch(index: number) {
    const list = entries.value;
    for (let j = index + 1; j < list.length; j++) {
        if (!programContinues(list[j - 1]!, list[j]!)) return j;
    }
    return -1;
}

function preloadNext() {
    const next = nextSwitch(current.value);
    const other = 1 - active.value;
    if (next < 0 || slots[other]!.index === next) return;
    const entry = entries.value[next]!;
    void cue(other, next, entry.inSec);
}

async function seekProgram(sec: number, keepPlaying = playing.value) {
    const loc = programLocate(props.program, sec);
    const my = ++generation;
    pauseVideos();
    if (!loc) {
        programTime.value = 0;
        playing.value = false;
        return;
    }
    programTime.value = programTimeOf(loc.entry, loc.sourceSec);
    current.value = loc.index;
    programFailed.value = "";
    programWaiting.value = true;
    const ok = await cue(active.value, loc.index, loc.sourceSec);
    if (my !== generation) return;
    if (!ok && !slotEl(active.value)?.error) {
        // Superseded by a newer cue of this slot (the cut changed).
        programWaiting.value = false;
        return;
    }
    programWaiting.value = false;
    if (!ok) {
        programFailed.value = loc.entry.vxid;
        playing.value = false;
        return;
    }
    if (keepPlaying) startActive();
    preloadNext();
}

/** Moves on from the current entry when it reaches its out point. */
function advance() {
    const list = entries.value;
    const next = current.value + 1;
    if (next >= list.length) {
        pause();
        programTime.value = props.program.duration;
        return;
    }
    if (programContinues(list[current.value]!, list[next]!)) {
        current.value = next;
        return;
    }
    const other = 1 - active.value;
    if (slots[other]!.index === next && slots[other]!.ready) {
        slotEl(active.value)?.pause();
        active.value = other;
        current.value = next;
        programTime.value = list[next]!.startSec;
        startActive();
        preloadNext();
        return;
    }
    // The next clip isn't loaded yet: wait for it here.
    void seekProgram(list[next]!.startSec, true);
}

function startActive() {
    const el = slotEl(active.value);
    if (!el) return;
    el.playbackRate = Number(rate.value);
    el.play().catch(() => {
        playing.value = false;
    });
}

function onSlotEnded(slot: number) {
    // The file ended before the clip's out point.
    if (slot === active.value && playing.value && mode.value === "program") {
        advance();
    }
}

function onSlotError(slot: number) {
    const index = slots[slot]!.index;
    if (slot === active.value && index === current.value) {
        programFailed.value = entries.value[index]?.vxid ?? "";
        pause();
    }
}

// Also runs on timeupdate: hidden tabs get no animation frames, and the
// video would otherwise play on past the cut.
function followProgram() {
    if (!playing.value || mode.value !== "program" || programWaiting.value) {
        return;
    }
    const el = slotEl(active.value);
    const entry = currentEntry.value;
    if (!el || !entry) return;
    const t = el.currentTime;
    if (t >= entry.outSec - 0.5 / entry.fps) advance();
    else programTime.value = programTimeOf(entry, t);
}

// Re-cue when the clips change (timeline edits, intro/outro), keeping the
// playhead where it was; not when only the draft object is new (a save).
const programKey = computed(() =>
    entries.value
        .map((e) => `${e.vxid}@${e.fps}:${e.inFrame}-${e.outFrame}`)
        .join("|"),
);
watch(programKey, () => {
    slots[0] = emptySlot();
    slots[1] = emptySlot();
    if (mode.value === "program") void seekProgram(programTime.value);
});

// ---- Shared ----------------------------------------------------------------

let raf = 0;
function tick() {
    if (!playing.value) return;
    if (mode.value === "source") {
        if (sourceEl.value) sourceTime.value = sourceEl.value.currentTime;
    } else {
        followProgram();
    }
    raf = requestAnimationFrame(tick);
}

function pauseVideos() {
    sourceEl.value?.pause();
    slotA.value?.pause();
    slotB.value?.pause();
}

function play() {
    if (mode.value === "source") {
        const el = sourceEl.value;
        if (!el || !sourceSrc.value) return;
        if (sourceFailed.value) {
            sourceFailed.value = false;
            sourceLoading.value = true;
            el.load();
            el.currentTime = sourceTime.value + NUDGE;
        }
        if (sourceTime.value >= sourceDuration.value - 0.05) seekSource(0);
        el.playbackRate = Number(rate.value);
        el.play().catch(() => {
            playing.value = false;
        });
    } else {
        if (!entries.value.length) return;
        playing.value = true;
        if (programTime.value >= props.program.duration - 1e-6) {
            void seekProgram(0, true);
        } else if (
            programFailed.value ||
            slots[active.value]!.index !== current.value
        ) {
            void seekProgram(programTime.value, true);
        } else {
            startActive();
        }
    }
    playing.value = true;
    cancelAnimationFrame(raf);
    raf = requestAnimationFrame(tick);
}

function pause() {
    playing.value = false;
    cancelAnimationFrame(raf);
    pauseVideos();
}

function togglePlay() {
    if (playing.value) pause();
    else play();
}

watch(mode, (m) => {
    pause();
    if (m === "program") void seekProgram(programTime.value, false);
});

watch(rate, (r) => {
    for (const el of [sourceEl.value, slotA.value, slotB.value]) {
        if (el) el.playbackRate = Number(r);
    }
});

const fps = computed(() =>
    mode.value === "source" ? sourceFps.value : props.programFps,
);
const time = computed(() =>
    mode.value === "source" ? sourceTime.value : programTime.value,
);
const duration = computed(() =>
    mode.value === "source" ? sourceDuration.value : props.program.duration,
);

function seek(sec: number) {
    if (mode.value === "source") seekSource(sec);
    else void seekProgram(Math.min(sec, props.program.duration));
}

// Source shows the meeting's own timecode (its start timecode added, as
// Mediabanken shows it): the playhead and where the recording ends. Program
// counts from zero: the playhead and the cut's length.
const startFrames = computed(() =>
    mode.value === "source" ? Number(props.source?.startFrames ?? 0n) : 0,
);
const timecode = computed(() => {
    if (!fps.value) return framesToTimecode(0, 0);
    return framesToTimecode(
        startFrames.value + secondsToFrames(time.value, fps.value),
        fps.value,
    );
});
const durationTimecode = computed(() =>
    framesToTimecode(
        startFrames.value + secondsToFrames(duration.value, fps.value),
        fps.value,
    ),
);

function stepFrames(n: number) {
    if (!fps.value) return;
    const frame = secondsToFrames(time.value, fps.value) + n;
    seek(Math.max(0, frame) / fps.value);
}

function skipSeconds(n: number) {
    seek(Math.max(0, time.value + n));
}

function prevClip() {
    const entry = currentEntry.value;
    if (!entry) return;
    const atStart = programTime.value - entry.startSec < 0.5;
    const target = atStart ? entries.value[current.value - 1] : entry;
    void seekProgram((target ?? entry).startSec);
}

function nextClip() {
    const next = entries.value[current.value + 1];
    if (next) void seekProgram(next.startSec);
}

const scrub = computed({
    get: () => time.value,
    set: (v: number) => seek(v),
});

const fpsMismatch = computed(
    () =>
        mode.value === "source" &&
        sourceFps.value > 0 &&
        props.programFps > 0 &&
        sourceFps.value !== props.programFps,
);

/** Play again after a failed video; not when there is no video at all. */
const canRetry = computed(() => mode.value === "program" || !!props.source);
const empty = computed(
    () => mode.value === "program" && entries.value.length === 0,
);
const loading = computed(() =>
    mode.value === "source"
        ? !!sourceSrc.value && sourceLoading.value
        : programWaiting.value,
);
const failedText = computed(() => {
    if (mode.value === "source") {
        if (!props.source) return t("roughCut.player.noSource");
        return sourceFailed.value
            ? t("roughCut.player.cantPlay", { vxid: props.source.VXID })
            : "";
    }
    return programFailed.value
        ? t("roughCut.player.cantPlay", { vxid: programFailed.value })
        : "";
});

const marks = computed(() => {
    const d = props.program.duration;
    if (mode.value !== "program" || d <= 0) return [];
    return entries.value.map((e, i) => ({
        key: `${i}-${e.vxid}`,
        left: (e.startSec / d) * 100,
        width: ((e.endSec - e.startSec) / d) * 100,
        kind: e.kind,
        current: i === current.value,
    }));
});

function shortcutTarget(event: KeyboardEvent) {
    if (event.altKey || event.ctrlKey || event.metaKey) return "ignore";
    // A dialog over the editor gets its own keys (Space presses its buttons).
    if (isInDialog(event)) return "ignore";
    if (isTypingTarget(event)) return "typing";
    const el = event.target;
    if (
        el instanceof HTMLElement &&
        el.closest(
            "[role=slider],[role=radio],[role=radiogroup],input[type=radio]",
        )
    ) {
        return "control";
    }
    return "page";
}
onKeyStroke(" ", (event) => {
    const target = shortcutTarget(event);
    if (target === "ignore" || target === "typing") return;
    event.preventDefault();
    if (!event.repeat) togglePlay();
});
onKeyStroke(["m", "M"], (event) => {
    const target = shortcutTarget(event);
    if (target === "ignore" || target === "typing" || event.repeat) return;
    muted.value = !muted.value;
});
onKeyStroke(["ArrowLeft", "ArrowRight"], (event) => {
    if (shortcutTarget(event) !== "page") return;
    event.preventDefault();
    stepFrames(event.key === "ArrowRight" ? 1 : -1);
});

onMounted(() => {
    if (mode.value === "program") void seekProgram(0, false);
});
onBeforeUnmount(() => cancelAnimationFrame(raf));

defineExpose({ seekProgram, seekSource, pause });
</script>

<template>
    <div class="flex min-h-0 w-full grow flex-col gap-3">
        <div class="flex flex-wrap items-center gap-2">
            <DesignSegmentGroup v-model="mode" :items="modes" />
            <DesignTooltip
                v-if="fps"
                :content="
                    fpsMismatch
                        ? t('roughCut.player.fpsMismatch', {
                              fps: sourceFps,
                              cutFps: programFps,
                          })
                        : undefined
                "
                :disabled="!fpsMismatch"
            >
                <DesignBadge :variant="fpsMismatch ? 'warning' : 'neutral'">
                    <Icon
                        v-if="fpsMismatch"
                        name="tabler:alert-triangle"
                        class="size-3.5"
                    />
                    {{ t("roughCut.editor.fps", { fps }) }}
                </DesignBadge>
            </DesignTooltip>
            <p
                v-if="mode === 'program' && currentEntry"
                class="text-caption-1 text-text-hint ml-auto truncate"
            >
                {{
                    currentEntry.kind === "clip"
                        ? t("roughCut.player.clipOf", {
                              n: currentEntry.clipIndex + 1,
                              vxid: currentEntry.vxid,
                          })
                        : t(`roughCut.player.${currentEntry.kind}`, {
                              vxid: currentEntry.vxid,
                          })
                }}
            </p>
        </div>

        <div
            class="relative aspect-video w-full overflow-hidden rounded-xl bg-black md:aspect-auto md:min-h-0 md:grow"
            @click="togglePlay"
        >
            <video
                v-show="mode === 'source'"
                ref="sourceEl"
                :src="sourceSrc"
                :muted="muted"
                preload="metadata"
                playsinline
                class="absolute inset-0 size-full object-contain"
                @loadedmetadata="onSourceMetadata"
                @loadeddata="sourceLoading = false"
                @waiting="sourceLoading = true"
                @playing="sourceLoading = false"
                @seeked="sourceLoading = false"
                @error="sourceFailed = !!sourceSrc"
                @pause="mode === 'source' && (playing = false)"
                @ended="pause"
            />
            <!-- Written out twice: a string ref inside v-for gives an array. -->
            <video
                v-show="mode === 'program'"
                ref="slotA"
                preload="auto"
                playsinline
                class="absolute inset-0 size-full object-contain"
                :class="active === 0 ? 'opacity-100' : 'opacity-0'"
                :muted="muted || active !== 0"
                @timeupdate="active === 0 && followProgram()"
                @ended="onSlotEnded(0)"
                @error="onSlotError(0)"
            />
            <video
                v-show="mode === 'program'"
                ref="slotB"
                preload="auto"
                playsinline
                class="absolute inset-0 size-full object-contain"
                :class="active === 1 ? 'opacity-100' : 'opacity-0'"
                :muted="muted || active !== 1"
                @timeupdate="active === 1 && followProgram()"
                @ended="onSlotEnded(1)"
                @error="onSlotError(1)"
            />

            <div
                v-if="empty"
                class="text-body-2 text-text-muted absolute inset-0 flex flex-col items-center justify-center gap-3 p-6 text-center"
                @click.stop
            >
                <Icon name="tabler:movie-off" class="text-3xl" />
                <p>{{ t("roughCut.player.empty") }}</p>
                <DesignButton
                    variant="secondary"
                    size="small"
                    :label="t('roughCut.player.showSource')"
                    @click="mode = 'source'"
                />
            </div>
            <div
                v-else-if="failedText"
                class="text-body-2 text-text-muted absolute inset-0 flex flex-col items-center justify-center gap-3 p-6 text-center"
                @click.stop
            >
                <Icon name="tabler:video-off" class="text-3xl" />
                <p>{{ failedText }}</p>
                <DesignButton
                    v-if="canRetry"
                    variant="secondary"
                    size="small"
                    icon="tabler:refresh"
                    :label="t('roughCut.player.retry')"
                    @click="play"
                />
            </div>
            <div
                v-else-if="loading"
                class="pointer-events-none absolute inset-0 flex items-center justify-center text-white/80"
                role="status"
                :aria-label="t('roughCut.player.loading')"
            >
                <Icon name="tabler:loader-2" class="animate-spin text-3xl" />
            </div>
        </div>

        <div class="flex flex-col gap-1">
            <div v-if="marks.length" class="relative h-1.5">
                <div
                    v-for="m in marks"
                    :key="m.key"
                    class="absolute inset-y-0 rounded-full border-x border-black/40"
                    :class="[
                        m.kind === 'clip'
                            ? 'bg-primary-contrast/40'
                            : 'bg-text-hint/50',
                        m.current ? 'brightness-150' : '',
                    ]"
                    :style="{ left: `${m.left}%`, width: `${m.width}%` }"
                />
            </div>
            <DesignSlider
                v-model="scrub"
                :min="0"
                :max="Math.max(duration, 0.001)"
                :step="fps ? 1 / fps : 0.04"
                :disabled="!duration || empty"
                :aria-label="t('roughCut.player.position')"
            />
        </div>

        <div class="flex flex-wrap items-center gap-x-3 gap-y-2">
            <div class="flex items-center gap-1">
                <DesignButton
                    v-if="mode === 'program'"
                    variant="tertiary"
                    size="small"
                    icon="tabler:player-skip-back"
                    :aria-label="t('roughCut.player.prevClip')"
                    :title="t('roughCut.player.prevClip')"
                    :disabled="empty"
                    @click="prevClip"
                />
                <DesignButton
                    variant="tertiary"
                    size="small"
                    icon="tabler:rewind-backward-5"
                    :aria-label="t('roughCut.player.back5')"
                    :title="t('roughCut.player.back5')"
                    :disabled="!duration || empty"
                    @click="skipSeconds(-5)"
                />
                <DesignButton
                    variant="tertiary"
                    size="small"
                    icon="tabler:chevron-left"
                    :aria-label="t('roughCut.player.prevFrame')"
                    :title="t('roughCut.player.prevFrame')"
                    :disabled="!duration || empty"
                    @click="stepFrames(-1)"
                />
                <DesignButton
                    variant="primary"
                    size="small"
                    :icon="
                        playing ? 'tabler:player-pause' : 'tabler:player-play'
                    "
                    :aria-label="
                        playing
                            ? t('roughCut.player.pause')
                            : t('roughCut.player.play')
                    "
                    :title="
                        playing
                            ? t('roughCut.player.pause')
                            : t('roughCut.player.play')
                    "
                    :disabled="
                        !duration || empty || (!!failedText && !canRetry)
                    "
                    @click="togglePlay"
                />
                <DesignButton
                    variant="tertiary"
                    size="small"
                    icon="tabler:chevron-right"
                    :aria-label="t('roughCut.player.nextFrame')"
                    :title="t('roughCut.player.nextFrame')"
                    :disabled="!duration || empty"
                    @click="stepFrames(1)"
                />
                <DesignButton
                    variant="tertiary"
                    size="small"
                    icon="tabler:rewind-forward-5"
                    :aria-label="t('roughCut.player.forward5')"
                    :title="t('roughCut.player.forward5')"
                    :disabled="!duration || empty"
                    @click="skipSeconds(5)"
                />
                <DesignButton
                    v-if="mode === 'program'"
                    variant="tertiary"
                    size="small"
                    icon="tabler:player-skip-forward"
                    :aria-label="t('roughCut.player.nextClip')"
                    :title="t('roughCut.player.nextClip')"
                    :disabled="empty || current >= entries.length - 1"
                    @click="nextClip"
                />
            </div>

            <p class="text-body-3 text-text-default font-mono tabular-nums">
                <DesignTooltip :content="t(`roughCut.player.time.${mode}.at`)">
                    <span tabindex="0" class="ds-focus-ring rounded">
                        {{ timecode }}
                    </span>
                </DesignTooltip>
                <span class="text-text-hint"> / </span>
                <DesignTooltip :content="t(`roughCut.player.time.${mode}.end`)">
                    <span
                        tabindex="0"
                        class="text-text-hint ds-focus-ring rounded"
                    >
                        {{ durationTimecode }}
                    </span>
                </DesignTooltip>
            </p>

            <div class="ml-auto flex items-center gap-2">
                <DesignButton
                    variant="tertiary"
                    size="small"
                    :icon="muted ? 'tabler:volume-off' : 'tabler:volume'"
                    :aria-label="
                        muted
                            ? t('roughCut.player.unmute')
                            : t('roughCut.player.mute')
                    "
                    :aria-pressed="muted"
                    :title="
                        muted
                            ? t('roughCut.player.unmute')
                            : t('roughCut.player.mute')
                    "
                    @click="muted = !muted"
                />
                <span class="text-caption-1 text-text-hint">
                    {{ t("roughCut.player.speed") }}
                </span>
                <DesignSegmentGroup v-model="rate" :items="speeds" />
            </div>
        </div>
    </div>
</template>
