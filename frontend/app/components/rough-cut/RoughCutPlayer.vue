<script setup lang="ts">
// One player with a Source / Program switch (plan decision 7).
//
// Source plays one item: the meeting, or another video from the Sources
// panel, whose parts are added the same way. Program plays the cut: intro,
// clips and outro one after the other. It has two <video> elements that take
// turns: while one plays a clip, the other loads the next one and waits on
// its first frame, so a cut doesn't stall on loading. Clips that continue
// straight on in the same file play through without a switch. The switch
// happens within about a frame of the cut; the saved cut list is exact.
//
// In Source, I and O mark a part of the item (Alt+I, Alt+O, Alt+X clear the
// marks). It shows as a band on the scrub bar and as a card under it (In,
// Out, length); drag the card by its grip onto the timeline, or use its
// "Insert at playhead" (also "," in Source and Cut) and "Add to end". With
// no marks the whole item is used (docs/rough-cut-editor-plan.md, Phase 4).
//
// J/K/L shuttle in both views: L plays forward, J backward, each press in
// the same direction doubles the speed up to 32×, the other key starts at 1×
// its way, K stops. <video> plays forward up to 16× itself; faster and
// backward are shown by seeking, the next seek as soon as the last one has
// its frame (docs/rough-cut-editor-plan.md, Player lab).
import { create } from "@bufbuild/protobuf";
import {
    RoughCutSegmentSchema,
    type RoughCutAsset,
    type RoughCutSegment,
} from "~~/src/gen/api/v1/api_pb";
import {
    hasModifier,
    shortcutTarget,
    useModifierLabels,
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
import {
    markedClips,
    markedRange,
    setMarkIn,
    setMarkOut,
    type Marks,
} from "~/utils/roughCutMarks";
import { framesToDuration } from "~/utils/roughCutTime";
import { startClipsDrag } from "~/utils/roughCutTimeline";

type Mode = "source" | "program";

interface Props {
    /** the item shown in Source */
    source?: RoughCutAsset;
    program: Program;
    /** frame rate of the cut (the meeting's) */
    programFps: number;
    /** the playhead in the program, shared with the timeline */
    playhead?: Playhead;
    /** whether parts of Source can be added to the cut */
    canAdd?: boolean;
    /** Keep gaps of the source in Source: adding it without marks adds what
     * its card adds */
    sourceKeepGaps?: boolean;
}

const props = defineProps<Props>();
const mode = defineModel<Mode>("mode", { default: "source" });
const emit = defineEmits<{
    /** add clips from Source at the playhead (between clips) or the end */
    add: [clips: RoughCutSegment[], where: "playhead" | "end"];
}>();

const { t } = useI18n();
const config = useRuntimeConfig();

function previewUrl(vxid: string) {
    return `${config.public.grpcUrl}/rough-cut/preview?vxid=${encodeURIComponent(vxid)}`;
}

// Shown frames sit a hair after the frame's start so float error never
// shows the frame before.
const NUDGE = 1e-3;

const playing = ref(false);
/** the speed Space plays at (the speed list) */
const rate = ref("1");
/** the J/L speed, negative backward; 0 when not shuttling */
const shuttle = ref(0);
/** what plays now: the J/L speed, else the speed list's */
const speed = computed(() => shuttle.value || Number(rate.value));
/** fastest forward speed <video> plays itself (Chrome's limit) */
const NATIVE_MAX = 16;
const SHUTTLE_MAX = 32;
/** backward or faster than <video> can: shown by seeking */
const seeking = computed(() => speed.value < 0 || speed.value > NATIVE_MAX);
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
    // Another video in Source: it starts paused. The browser drops the old
    // file without a pause event, so stop here, or the button stays on
    // "pause" while nothing plays.
    if (mode.value === "source") pause();
    sourceMarks.value = {};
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

// ---- Marks (Source) --------------------------------------------------------

const { alt } = useModifierLabels();

/** in and out in frames of the item in Source; cleared when it changes */
const sourceMarks = ref<Marks>({});
const sourceFrames = computed(() => Number(props.source?.durationFrames ?? 0n));
const canMark = computed(
    () =>
        !!props.source &&
        !props.source.unsupported &&
        sourceFps.value > 0 &&
        sourceFrames.value > 0,
);
const marked = computed(() =>
    markedRange(sourceMarks.value, sourceFrames.value),
);
/** what adding from Source puts in the cut; empty while it can't */
const sourceClips = computed<RoughCutSegment[]>(() => {
    if (!props.canAdd || !canMark.value || !props.source) return [];
    return markedClips(
        props.source.VXID,
        sourceFrames.value,
        sourceFps.value,
        props.source.chapters,
        sourceMarks.value,
        props.sourceKeepGaps ?? true,
    ).map((c) => create(RoughCutSegmentSchema, c));
});

/** the frame shown in Source */
function sourceFrame() {
    return Math.min(
        secondsToFrames(sourceTime.value, sourceFps.value),
        Math.max(0, sourceFrames.value - 1),
    );
}
function markIn() {
    if (canMark.value)
        sourceMarks.value = setMarkIn(sourceMarks.value, sourceFrame());
}
function markOut() {
    if (canMark.value)
        sourceMarks.value = setMarkOut(sourceMarks.value, sourceFrame());
}
function clearIn() {
    sourceMarks.value = { ...sourceMarks.value, in: undefined };
}
function clearOut() {
    sourceMarks.value = { ...sourceMarks.value, out: undefined };
}
function clearMarks() {
    sourceMarks.value = {};
}

// Insert at playhead (",") and Add to end, as round icon buttons.
const addButtons = computed(() => [
    {
        where: "playhead" as const,
        icon: "tabler:arrow-bar-to-down",
        label: t("roughCut.player.marks.insertKey"),
        title: `${t("roughCut.player.marks.insertKey")}\n${addHint("insertHint")}`,
    },
    {
        where: "end" as const,
        icon: "tabler:arrow-bar-to-right",
        label: t("roughCut.player.marks.append"),
        title: `${t("roughCut.player.marks.append")}\n${addHint("appendHint")}`,
    },
]);

function addFromSource(where: "playhead" | "end") {
    if (sourceClips.value.length) emit("add", sourceClips.value, where);
}

function onMarksDragStart(e: DragEvent) {
    // A small label under the pointer instead of a picture of the card.
    startClipsDrag(e, sourceClips.value, dragImage.value);
}

const dragImage = useTemplateRef<HTMLElement>("dragImage");
const dragClass = computed(() =>
    sourceClips.value.length ? "cursor-grab active:cursor-grabbing" : "",
);

// The marked part over the scrub bar, in % of the item.
const markBand = computed(() => {
    const r = marked.value;
    const n = sourceFrames.value;
    if (mode.value !== "source" || !r || n <= 0) return undefined;
    return {
        left: (r.lo / n) * 100,
        width: ((r.hi - r.lo) / n) * 100,
        hasIn: sourceMarks.value.in !== undefined,
        hasOut: sourceMarks.value.out !== undefined,
    };
});

/** the card's fields: in and out as Mediabanken's timecode (undefined when
 * not set), and the length of what adding puts in the cut */
const marksView = computed(() => {
    const fpsS = sourceFps.value;
    const start = Number(props.source?.startFrames ?? 0n);
    const tc = (f: number) => framesToTimecode(start + f, fpsS);
    const m = sourceMarks.value;
    const r = marked.value;
    return {
        inTc: m.in !== undefined ? tc(m.in) : undefined,
        outTc: m.out !== undefined ? tc(m.out - 1) : undefined,
        length: framesToDuration(
            r ? r.hi - r.lo : sourceFrames.value,
            fpsS,
            true,
        ),
        marked: !!r,
        // what a drag carries: the marked part, else the whole item
        from: tc(r ? r.lo : 0),
        to: tc((r ? r.hi : sourceFrames.value) - 1),
    };
});

const markFields = computed(() => [
    {
        key: "in",
        keyCap: "I",
        label: t("roughCut.player.marks.inLabel"),
        tc: marksView.value.inTc,
        title: t("roughCut.player.marks.in", { alt: alt.value }),
        set: markIn,
    },
    {
        key: "out",
        keyCap: "O",
        label: t("roughCut.player.marks.outLabel"),
        tc: marksView.value.outTc,
        title: t("roughCut.player.marks.out", { alt: alt.value }),
        set: markOut,
    },
]);

/** A button's tooltip: what it adds (the marked part, or the whole video)
 * and where. */
function addHint(key: "insertHint" | "appendHint") {
    const what = marksView.value.marked
        ? t("roughCut.player.marks.whatMarked")
        : t("roughCut.player.marks.whatWhole");
    return t(`roughCut.player.marks.${key}`, { what });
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
        // A newer cue took the slot while this one waited (maybe with
        // another file): leave the element to it.
        if (slots[slot]!.id !== id) return false;
    }
    if (!seeking.value) el.playbackRate = speed.value;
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
    // Not after a pause or a switch to Source while a cue was loading.
    if (!el || seeking.value || !playing.value || mode.value !== "program") {
        return;
    }
    el.playbackRate = speed.value;
    playNative(el);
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
    if (
        !playing.value ||
        seeking.value ||
        mode.value !== "program" ||
        programWaiting.value
    ) {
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
let lastTick = 0;
function tick(now: number) {
    if (!playing.value) return;
    if (seeking.value) {
        seekStep(now);
    } else if (mode.value === "source") {
        if (sourceEl.value) sourceTime.value = sourceEl.value.currentTime;
    } else {
        followProgram();
    }
    lastTick = now;
    if (playing.value) raf = requestAnimationFrame(tick);
}

// Shuttling by seeking: the playhead moves with the clock, and a seek
// follows it as soon as the last one has its frame.
let shuttleTime = 0;
/** One shuttle run: bumped on pause, mode change and the user's own seeks,
 * so a seek of an older run neither blocks nor moves a newer one. */
let shuttleRun = 0;
let busyRun = -1;
/** A seek that never answers mustn't stop the shuttle. */
const SEEK_GIVE_UP_MS = 2000;

function giveUp(p: Promise<unknown>) {
    return Promise.race([
        p,
        new Promise((r) => setTimeout(r, SEEK_GIVE_UP_MS)),
    ]);
}

/** The user moved the playhead: the shuttle carries on from there. */
function rebaseShuttle(sec: number) {
    shuttleRun++;
    shuttleTime = sec;
    lastTick = performance.now();
}

function seekStep(now: number) {
    const s = speed.value;
    const end = Math.max(0, duration.value - 1 / (fps.value || 25));
    shuttleTime = Math.min(
        Math.max(shuttleTime + (s * (now - lastTick)) / 1000, 0),
        end,
    );
    const atEnd = s < 0 ? shuttleTime <= 0 : shuttleTime >= end;
    if (atEnd) {
        pause();
        seek(shuttleTime);
        return;
    }
    const run = shuttleRun;
    if (busyRun === run) return;
    busyRun = run;
    const done = () => {
        if (busyRun === run) busyRun = -1;
    };
    if (mode.value === "source") {
        void seekSourceAndWait(shuttleTime).finally(done);
    } else {
        void giveUp(seekProgram(shuttleTime, false)).finally(done);
    }
}

async function seekSourceAndWait(sec: number) {
    const el = sourceEl.value;
    if (!el) return;
    const seeked = waitFor(el, "seeked");
    seekSource(sec);
    await giveUp(seeked);
}

/** J (dir −1) and L (dir 1): start at 1× that way, double while it goes that way. */
function shuttleKey(dir: 1 | -1) {
    const now = playing.value ? speed.value : 0;
    const next =
        Math.sign(now) === dir
            ? Math.min(Math.abs(now) * 2, SHUTTLE_MAX) * dir
            : dir;
    if (next === now) return;
    shuttle.value = next === Number(rate.value) ? 0 : next;
    if (!playing.value) {
        play();
        // Couldn't start (e.g. J at the very start): don't keep the speed.
        if (!playing.value) shuttle.value = 0;
    }
}

/** Bumped by every native play() and by pauseVideos(). */
let playIntent = 0;

/** el.play(), where a failure stops playback only if this request is still
 * the current one: pausing a play() that is still buffering rejects it, and
 * that pause may be a switch to seeking, which keeps playing. */
function playNative(el: HTMLVideoElement) {
    const mine = ++playIntent;
    el.play().catch(() => {
        if (mine === playIntent) playing.value = false;
    });
}

/** Speed or direction changed while playing: play natively, or seek. */
watch(seeking, (isSeeking) => {
    if (!playing.value) return;
    if (isSeeking) {
        pauseVideos();
        shuttleTime = time.value;
    } else if (mode.value === "source") {
        if (sourceEl.value) playNative(sourceEl.value);
    } else {
        // Picks up where the seeking left the playhead.
        void seekProgram(programTime.value, true);
    }
});

// Every deliberate pause goes through here: a play() it aborts mustn't stop
// playback (seeking, a new seek in Cut, a cut edit).
function pauseVideos() {
    playIntent++;
    sourceEl.value?.pause();
    slotA.value?.pause();
    slotB.value?.pause();
}

function play() {
    const backward = speed.value < 0;
    if (mode.value === "source") {
        const el = sourceEl.value;
        if (!el || !sourceSrc.value) return;
        if (sourceFailed.value) {
            sourceFailed.value = false;
            sourceLoading.value = true;
            el.load();
            el.currentTime = sourceTime.value + NUDGE;
        }
        if (backward && sourceTime.value <= 0) return;
        if (!backward && sourceTime.value >= sourceDuration.value - 0.05) {
            seekSource(0);
        }
        if (!seeking.value) {
            el.playbackRate = speed.value;
            playNative(el);
        }
    } else {
        if (!entries.value.length) return;
        if (backward && programTime.value <= 0) return;
        playing.value = true;
        if (seeking.value) {
            // seekStep moves the playhead.
        } else if (programTime.value >= props.program.duration - 1e-6) {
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
    rebaseShuttle(time.value);
    cancelAnimationFrame(raf);
    raf = requestAnimationFrame(tick);
}

function pause() {
    playing.value = false;
    shuttle.value = 0;
    shuttleRun++;
    // A cue still loading must not start playback or keep the spinner.
    generation++;
    programWaiting.value = false;
    cancelAnimationFrame(raf);
    pauseVideos();
    syncSourceTime();
}

function onSourcePause() {
    // Shuttling by seeking pauses the video but keeps playing.
    if (mode.value !== "source" || (playing.value && seeking.value)) return;
    playing.value = false;
    syncSourceTime();
}

// The loop updates sourceTime only while playing: after a pause the video
// may have moved on a little, and a mark must be the frame on screen.
function syncSourceTime() {
    const el = sourceEl.value;
    if (mode.value === "source" && el && el.readyState > 0)
        sourceTime.value = el.currentTime;
}

function togglePlay() {
    if (playing.value) {
        pause();
    } else {
        // Space plays at the list's speed, never a left-over shuttle.
        shuttle.value = 0;
        play();
    }
}

watch(mode, (m) => {
    pause();
    if (m === "program") void seekProgram(programTime.value, false);
});

// The speed list. While shuttling it shows the shuttle speed with nothing
// picked, so picking any speed, the old one too, ends the shuttle.
const speedChoice = computed({
    get: () => (playing.value && shuttle.value ? "" : rate.value),
    set: (v: string) => {
        shuttle.value = 0;
        if (v) rate.value = v;
    },
});
const shuttleLabel = computed(
    () => `${shuttle.value > 0 ? "▶" : "◀"} ${Math.abs(shuttle.value)}×`,
);
watch(speed, (s) => {
    if (s < 0 || s > NATIVE_MAX) return;
    for (const el of [sourceEl.value, slotA.value, slotB.value]) {
        if (el) el.playbackRate = s;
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
    rebaseShuttle(sec);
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
    seek((target ?? entry).startSec);
}

function nextClip() {
    const next = entries.value[current.value + 1];
    if (next) seek(next.startSec);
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
// Not while shuttling by seeking: every seek would flash the spinner.
const loading = computed(
    () =>
        !(playing.value && seeking.value) &&
        (mode.value === "source"
            ? !!sourceSrc.value && sourceLoading.value
            : programWaiting.value),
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

const clipMarks = computed(() => {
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

// Which keys reach the player: shortcutTarget (a dialog, a field, the open
// speed list get their own keys; the arrows are left to sliders, radios and
// panel dividers).
onKeyStroke(" ", (event) => {
    if (hasModifier(event) || shortcutTarget(event) === "ignore") return;
    event.preventDefault();
    if (!event.repeat) togglePlay();
});
onKeyStroke(["j", "J", "k", "K", "l", "L"], (event) => {
    if (hasModifier(event) || shortcutTarget(event) === "ignore") return;
    if (empty.value || !duration.value) return;
    event.preventDefault();
    // A held key is one press, not a run to 32×.
    if (event.repeat) return;
    const k = event.key.toLowerCase();
    if (k === "k") pause();
    else shuttleKey(k === "l" ? 1 : -1);
});
onKeyStroke(["m", "M"], (event) => {
    if (hasModifier(event) || shortcutTarget(event) === "ignore") return;
    if (!event.repeat) muted.value = !muted.value;
});
onKeyStroke(["ArrowLeft", "ArrowRight"], (event) => {
    if (hasModifier(event) || shortcutTarget(event) !== "page") return;
    event.preventDefault();
    stepFrames(event.key === "ArrowRight" ? 1 : -1);
});

// Marks: I / O set, Alt+I / Alt+O / Alt+X clear (Source only); "," inserts
// the Source marks at the playhead, also in Cut, since moving the playhead
// on the timeline switches the player to Cut. The Alt keys go by the key's
// place (event.code): on a Mac Alt+I types "ˆ".
useEventListener(document, "keydown", (event: KeyboardEvent) => {
    if (event.repeat) return;
    if (event.ctrlKey || event.metaKey || event.shiftKey) return;
    if (shortcutTarget(event) === "ignore") return;
    if (!event.altKey && event.key === ",") {
        if (!sourceClips.value.length) return;
        event.preventDefault();
        addFromSource("playhead");
        return;
    }
    if (mode.value !== "source") return;
    let act: (() => void) | undefined;
    if (event.altKey) {
        if (event.code === "KeyI") act = clearIn;
        else if (event.code === "KeyO") act = clearOut;
        else if (event.code === "KeyX") act = clearMarks;
    } else {
        const k = event.key.toLowerCase();
        if (k === "i") act = markIn;
        else if (k === "o") act = markOut;
    }
    if (!act) return;
    event.preventDefault();
    act();
});

onMounted(() => {
    if (mode.value === "program") void seekProgram(0, false);
});
onBeforeUnmount(() => cancelAnimationFrame(raf));

// For the timeline and Sources panel: the user's own seeks, so a shuttle
// carries on from where they put the playhead.
defineExpose({
    seekProgram: (sec: number, keepPlaying?: boolean) => {
        rebaseShuttle(sec);
        return seekProgram(sec, keepPlaying);
    },
    seekSource: (sec: number) => {
        rebaseShuttle(sec);
        seekSource(sec);
    },
    pause,
});
</script>

<template>
    <div class="flex min-h-0 w-full grow flex-col gap-2">
        <div class="flex flex-wrap items-center gap-2">
            <DesignSegmentGroup v-model="mode" :items="modes" size="small" />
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
            <!-- What plays in Source (chosen in the Sources panel). -->
            <p
                v-if="mode === 'source' && source"
                class="text-caption-1 text-text-hint ml-auto truncate"
                :title="source.title || source.VXID"
            >
                {{ source.title || source.VXID }}
            </p>
            <p
                v-else-if="mode === 'program' && currentEntry"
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
                @pause="onSourcePause"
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
                    :label="t('roughCut.retry')"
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
            <div v-if="clipMarks.length" class="relative h-1.5">
                <div
                    v-for="m in clipMarks"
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
            <div v-else-if="mode === 'source'" class="relative h-1.5">
                <div
                    v-if="markBand"
                    class="bg-primary-contrast/60 absolute inset-y-0 border-white"
                    :class="[
                        markBand.hasIn
                            ? 'rounded-l-none border-l-2'
                            : 'rounded-l-full',
                        markBand.hasOut
                            ? 'rounded-r-none border-r-2'
                            : 'rounded-r-full',
                    ]"
                    :style="{
                        left: `${markBand.left}%`,
                        width: `${markBand.width}%`,
                    }"
                />
            </div>
            <DesignSlider
                v-model="scrub"
                prominent
                :min="0"
                :max="Math.max(duration, 0.001)"
                :step="fps ? 1 / fps : 0.04"
                :disabled="!duration || empty"
                :aria-label="t('roughCut.player.position')"
            />
        </div>

        <!-- The drag image: drawn off screen, only its picture is used. -->
        <div
            v-if="mode === 'source' && canMark"
            ref="dragImage"
            class="bg-surface-raise border-primary-contrast text-body-3 text-text-default pointer-events-none fixed -top-96 -left-96 flex items-center gap-2 rounded-lg border px-2.5 py-1 font-mono whitespace-nowrap tabular-nums shadow-lg"
            aria-hidden="true"
        >
            <span>{{ marksView.from }} – {{ marksView.to }}</span>
            <span class="text-caption-1 text-text-hint font-sans">
                {{ marksView.length }}
            </span>
        </div>

        <!-- The part to add, as one card: what it is (in, out, length)
             and where it can go. Only the grip and the length start a
             drag, so a press on a button is always a click. -->
        <div
            v-if="mode === 'source' && canMark"
            class="border-border-1 bg-surface-indent/50 flex flex-wrap items-center gap-x-1 gap-y-1 rounded-xl border p-1 transition-colors"
            :class="
                sourceClips.length
                    ? 'hover:border-primary-contrast/60'
                    : 'opacity-60'
            "
        >
            <span
                class="text-text-hint flex shrink-0 items-center self-stretch px-1"
                :class="dragClass"
                :draggable="sourceClips.length > 0"
                :title="t('roughCut.player.marks.drag')"
                @dragstart="onMarksDragStart"
            >
                <Icon name="tabler:grip-vertical" aria-hidden="true" />
            </span>
            <button
                v-for="f in markFields"
                :key="f.key"
                type="button"
                class="hover:bg-surface-raise ds-focus-ring flex cursor-pointer items-center gap-1.5 rounded-lg px-2 py-1 text-left transition-colors"
                :title="f.title"
                @click="f.set"
            >
                <span class="text-caption-1 text-text-hint">{{ f.label }}</span>
                <span
                    class="text-body-3 font-mono tabular-nums"
                    :class="f.tc ? 'text-text-default' : 'text-text-hint'"
                >
                    {{ f.tc ?? "--:--:--:--" }}
                </span>
                <!-- The key that sets it (the tooltip says the rest). -->
                <kbd
                    class="bg-surface-raise border-border-1 text-caption-1 text-text-muted ml-0.5 inline-flex size-6 items-center justify-center rounded-md border font-mono leading-none"
                    aria-hidden="true"
                    >{{ f.keyCap }}</kbd
                >
            </button>
            <span
                class="text-caption-1 text-text-hint flex items-center self-stretch px-1 tabular-nums"
                :class="dragClass"
                :draggable="sourceClips.length > 0"
                :title="
                    (marksView.marked
                        ? t('roughCut.player.marks.lengthMarked')
                        : t('roughCut.player.marks.lengthWhole')) +
                    '\n' +
                    t('roughCut.player.marks.drag')
                "
                @dragstart="onMarksDragStart"
            >
                {{ marksView.length }}
            </span>
            <DesignButton
                v-if="marksView.inTc || marksView.outTc"
                variant="tertiary"
                size="small"
                icon="tabler:x"
                :aria-label="t('roughCut.player.marks.clear', { alt })"
                :title="t('roughCut.player.marks.clear', { alt })"
                @click="clearMarks"
            />
            <!-- Two round icon buttons, their names and keys in the
                 tooltip: the arrow down onto a line drops the part in at
                 the playhead, the arrow right onto a line adds it at the
                 end. -->
            <div class="ml-auto flex items-center gap-1">
                <button
                    v-for="b in addButtons"
                    :key="b.where"
                    type="button"
                    class="bg-surface-raise text-text-default hover:bg-surface-indent ds-focus-ring flex size-8 cursor-pointer items-center justify-center rounded-full transition active:scale-95 disabled:pointer-events-none disabled:opacity-50"
                    :aria-label="b.label"
                    :title="b.title"
                    :disabled="!sourceClips.length"
                    @click="addFromSource(b.where)"
                >
                    <Icon :name="b.icon" class="size-4" aria-hidden="true" />
                </button>
            </div>
        </div>

        <div class="flex flex-wrap items-center gap-x-3 gap-y-1">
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

            <div class="ml-auto flex items-center gap-1">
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
                <DesignTooltip :content="t('roughCut.player.shuttle')">
                    <DesignSelect
                        v-model="speedChoice"
                        :items="speeds"
                        :placeholder="shuttleLabel"
                        size="small"
                        placement="top-end"
                        :aria-label="t('roughCut.player.speed')"
                    />
                </DesignTooltip>
            </div>
        </div>
    </div>
</template>
