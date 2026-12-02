<script setup lang="ts">
// The Rough Cut Editor. Loads the draft, its meeting and the other items in
// the cut; the player and timeline edit and play it. The page watches the
// draft while it is open: who else has it open, and saves made elsewhere
// (the last save wins). Save to Mediabanken opens RoughCutSaveDialog. The
// intro and outro are chosen in RoughCutIntroOutro, from the common lists
// (docs/rough-cut-editor-plan.md §4 and §5).
import { Code, ConnectError } from "@connectrpc/connect";
import type {
    RoughCut,
    RoughCutAsset,
    RoughCutPresence,
    RoughCutSegment,
} from "~~/src/gen/api/v1/api_pb";
import type { Playhead, ProgramBookend } from "~/utils/roughCutProgram";
import type { SourceChapters, TimelineChapter } from "~/utils/roughCutTimeline";
import type { SourceEntry } from "~/components/rough-cut/RoughCutSources.vue";

const { t, locale } = useI18n();
const api = useAPI();
const toaster = useToast();
const route = useRoute("rough-cut-id");
const draftId = computed(() => route.params.id);

const draft = ref<RoughCut>();
// The meeting and every other video the editor shows, looked up once each.
// An intro or outro that can't be loaded is left out of the program.
const assets = useRoughCutAssets();
const { assetOf } = assets;
const failedAssets = assets.failed;
const asset = computed(() =>
    draft.value ? assetOf(draft.value.sourceVxid) : undefined,
);
const loading = ref(true);
const errorText = ref("");
const playerMode = ref<"source" | "program">("source");
// Not read in this template, so the page doesn't re-render as it moves.
const playhead: Playhead = markRaw({ time: ref(0) });
const player = useTemplateRef<{
    seekProgram: (sec: number) => unknown;
    seekSource: (sec: number) => unknown;
}>("player");

const cut = useRoughCut({ onTake: toastTaken });
const { lookupError, unsupportedText } = useRoughCutMessages();
const { canUseVault } = usePermissions();

useHead({
    title: computed(() =>
        draft.value
            ? `${cut.title.value || t("roughCut.untitled")} · ${t("roughCut.title")}`
            : t("roughCut.title"),
    ),
});

async function load() {
    loading.value = true;
    errorText.value = "";
    try {
        draft.value = await api.getRoughCut({ id: draftId.value });
    } catch (err) {
        errorText.value =
            err instanceof ConnectError && err.code === Code.NotFound
                ? t("roughCut.editor.notFound")
                : t("roughCut.loadFailed");
        loading.value = false;
        return;
    }
    cut.reset(draft.value);
    void watchDraft();
    try {
        await assets.load(draft.value.sourceVxid);
        if (draft.value.segments.length > 0) playerMode.value = "program";
    } catch (err) {
        errorText.value = lookupError(
            err,
            draft.value.sourceVxid,
            t("roughCut.loadFailed"),
        );
    } finally {
        loading.value = false;
    }
}
onMounted(load);

// ── The draft while it is open ────────────────────────────
// One stream per tab: it is this tab's presence for the others, and brings
// the draft whenever it is saved, here or elsewhere. Without it the editor
// still works; a save made elsewhere then shows the "reload" banner.
const clientId =
    globalThis.crypto?.randomUUID?.() ??
    `tab-${Math.random().toString(36).slice(2)}`;
const presence = ref<RoughCutPresence[]>([]);
let watchAbort: AbortController | undefined;
let watching = false;
let unmounted = false;

async function watchDraft() {
    if (watching) return;
    watching = true;
    let backoff = 1000;
    while (!unmounted) {
        watchAbort = new AbortController();
        try {
            for await (const ev of api.watchRoughCut(
                { id: draftId.value, clientId },
                { signal: watchAbort.signal },
            )) {
                backoff = 1000;
                if (ev.deleted) {
                    onDeleted(ev.deletedBy);
                    return;
                }
                // Keep-alives carry neither; presence always includes us.
                if (ev.roughCut || ev.presence.length) {
                    presence.value = ev.presence;
                }
                if (ev.roughCut) onSaved(ev.roughCut);
            }
        } catch (err) {
            if (unmounted) return;
            // Gone, e.g. deleted while the server restarted.
            if (ConnectError.from(err).code === Code.NotFound) {
                onDeleted("");
                return;
            }
        }
        presence.value = [];
        await new Promise((r) => setTimeout(r, backoff));
        backoff = Math.min(backoff * 2, 30_000);
    }
}
onBeforeUnmount(() => {
    unmounted = true;
    watchAbort?.abort();
});

// Deleted (from the drafts list, by anyone): nothing more is saved or
// edited here; the banner says who, with the way back to the drafts.
const deletedBy = ref("");
function onDeleted(email: string) {
    presence.value = [];
    deletedBy.value = email;
    // An open Save dialog stays: it may be showing a save that went through
    // just before (the delete waited for it), and otherwise says why it
    // can't save now.
    cut.markDeleted();
}
const deleted = cut.readOnly;

/** The draft as saved now, by this tab or elsewhere. */
function onSaved(saved: RoughCut) {
    if (!draft.value || saved.id !== draft.value.id) return;
    // Title, where it is saved in Mediabanken, …; the clips are useRoughCut's.
    // Field by field, so this tab's own save coming back (the same values)
    // doesn't re-run everything that reads the draft.
    const d = draft.value;
    d.title = saved.title;
    d.version = saved.version;
    d.updatedBy = saved.updatedBy;
    d.updatedAt = saved.updatedAt;
    d.savedVxid = saved.savedVxid;
    d.savedBy = saved.savedBy;
    d.savedAt = saved.savedAt;
    cut.receive(saved);
}

/** A draft saved elsewhere now shows here. */
function toastTaken(saved: RoughCut) {
    toaster.create({
        title:
            saved.updatedBy === myEmail.value
                ? t("roughCut.editor.draft.updatedOtherTab")
                : t("roughCut.editor.draft.updatedBy", {
                      name: displayName(saved.updatedBy),
                  }),
        type: "info",
    });
}

const myEmail = computed(
    () => presence.value.find((p) => p.clientId === clientId)?.email ?? "",
);
// The other people with the draft open, one entry each.
const othersEditing = computed(() => {
    if (!myEmail.value) return [];
    const emails = presence.value
        .map((p) => p.email)
        .filter((e) => e !== myEmail.value);
    return [...new Set(emails)];
});
const openInOtherTab = computed(
    () =>
        !!myEmail.value &&
        presence.value.some(
            (p) => p.clientId !== clientId && p.email === myEmail.value,
        ),
);
// Shown beside the draft status: short, with the full sentence on hover.
const presenceLabel = computed(() => {
    const others = othersEditing.value;
    if (others.length) {
        const names = listNames(others, locale.value);
        return {
            short: t("roughCut.drafts.editingNow", { names }, others.length),
            long: t(
                "roughCut.editor.draft.othersEditing",
                { names },
                others.length,
            ),
        };
    }
    if (openInOtherTab.value) {
        return {
            short: t("roughCut.editor.draft.otherTabShort"),
            long: t("roughCut.editor.draft.otherTab"),
        };
    }
    return undefined;
});

// Saving the draft, shown in the header.
const draftStatus = computed(() =>
    cut.saveError.value
        ? "error"
        : cut.dirty.value || cut.saving.value
          ? "saving"
          : "saved",
);
const draftStatusIcon = {
    saving: "tabler:loader-2",
    saved: "tabler:cloud-check",
    error: "tabler:cloud-off",
} as const;

// Every item the cut uses besides the meeting, and the other videos in the
// Sources panel, loaded once each.
const otherVxids = computed(() => {
    if (!draft.value) return [];
    const all = [
        cut.introVxid.value,
        cut.outroVxid.value,
        ...cut.segments.value.map((s) => s.VXID),
        ...cut.otherSources.value,
    ];
    return [...new Set(all)].filter(
        (v) => v !== "" && v !== draft.value?.sourceVxid,
    );
});
watch(otherVxids, assets.ensure);

// ── Sources ───────────────────────────────────────────────
// The Sources panel: the meeting, then the other videos (added with "+",
// or brought in by clips; useRoughCut keeps the list, saved with the
// draft). A video stays when its clips are deleted (its + comes back).
// Every video but the meeting can be taken out with ×, after asking; its
// clips leave the cut too, as one undo step.
const sources = computed<SourceEntry[]>(() => {
    const meeting = draft.value?.sourceVxid ?? "";
    if (!meeting) return [];
    return [meeting, ...cut.otherSources.value].map((vxid) => ({
        vxid,
        asset: assetOf(vxid),
        failed: failedAssets.value.includes(vxid),
        removable: vxid !== meeting,
        keepGaps: cut.keepGaps(vxid),
    }));
});
// The chapters of every source, for the timeline's chapter lane.
const sourceChapters = computed<SourceChapters[]>(() =>
    sources.value.flatMap((s) =>
        s.asset
            ? [
                  {
                      vxid: s.vxid,
                      chapters: s.asset.chapters,
                      fps: s.asset.frameRate,
                  },
              ]
            : [],
    ),
);

// What plays in Source: the meeting ("") or another video in the panel.
const sourceVxid = ref("");
// A video that leaves the panel some other way than × (undoing its adding,
// a draft saved elsewhere) leaves Source too: back to the meeting.
watch(cut.otherSources, (list) => {
    if (sourceVxid.value && !list.includes(sourceVxid.value))
        sourceVxid.value = "";
});
const sourceAsset = computed(() =>
    sourceVxid.value ? assetOf(sourceVxid.value) : asset.value,
);

/** Shows a source in the Source player, at sec (seconds in its file). */
async function showSource(vxid: string, sec?: number) {
    sourceVxid.value = vxid === draft.value?.sourceVxid ? "" : vxid;
    playerMode.value = "source";
    if (sec === undefined) return;
    await nextTick();
    player.value?.seekSource(sec);
}

/** Adds a video found by VXID to the Sources panel and shows it. */
function addSource(a: RoughCutAsset) {
    if (a.VXID === draft.value?.sourceVxid) return;
    assets.put(a); // known now: no second lookup
    cut.addSource(a.VXID);
    void showSource(a.VXID);
}

/** Asks before taking a video out of Sources (and its clips out of the
 * cut). */
function removeSource(vxid: string) {
    pendingRemove.value = {
        vxid,
        title: assetOf(vxid)?.title || vxid,
        clips: cut.segments.value.filter((s) => s.VXID === vxid).length,
    };
}

const {
    pending: pendingRemove,
    open: confirmRemoveOpen,
    take: takeRemove,
} = usePendingDialog<{ vxid: string; title: string; clips: number }>();

/**
 * Takes the video asked about out of Sources and its clips out of the cut,
 * as one undo step. Source goes back to the meeting if it played there.
 */
function takeOut() {
    const p = takeRemove();
    if (!p) return;
    cut.takeOutSource(p.vxid);
    if (sourceVxid.value === p.vxid) sourceVxid.value = "";
}

function bookend(vxid: string): ProgramBookend | undefined {
    const a = assetOf(vxid);
    if (!a) return undefined;
    return {
        vxid,
        fps: a.frameRate,
        durationFrames: Number(a.durationFrames),
    };
}

// Intro, clips and outro, as the cut is saved.
const program = computed(() =>
    buildProgram(
        cut.segments.value,
        bookend(cut.introVxid.value),
        bookend(cut.outroVxid.value),
    ),
);
// The intro or outro that couldn't be loaded (once, if it is both).
const bookendFailed = computed(() =>
    [...new Set([cut.introVxid.value, cut.outroVxid.value])].filter(
        (v) => v && failedAssets.value.includes(v),
    ),
);

// Titles and lengths of the items in the cut, for the timeline.
const cutItems = computed(() => {
    const titles: Record<string, string> = {};
    const sourceFrames: Record<string, number> = {};
    for (const v of [draft.value?.sourceVxid ?? "", ...otherVxids.value]) {
        const a = assetOf(v);
        if (a?.title) titles[v] = a.title;
        if (a && a.durationFrames > 0n)
            sourceFrames[v] = Number(a.durationFrames);
    }
    return { titles, sourceFrames };
});

/** Shows program time sec in the player (switching it to Program). */
function seekProgram(sec: number) {
    if (playerMode.value !== "program") {
        playhead.time.value = sec;
        playerMode.value = "program";
    } else {
        void player.value?.seekProgram(sec);
    }
}

// The clips of the chapter hovered in the chapter list, and the clip
// hovered on the timeline (its chapters are highlighted in the list).
const highlighted = ref<number[]>([]);
const hoveredClip = ref(-1);
// An edit re-creates the timeline's clips without a mouseleave, so the
// hovered index may now be another clip: forget it until the pointer moves.
watch(cut.segments, () => (hoveredClip.value = -1));

/** Selects clip clipIndex and shows where the chapter starts in it. */
function findChapter(
    clipIndex: number,
    chapter: TimelineChapter,
    vxid: string,
) {
    cut.selected.value = clipIndex;
    const sec = chapterStartInClip(
        program.value,
        clipIndex,
        chapter,
        assetOf(vxid)?.frameRate ?? 0,
    );
    if (sec !== undefined) seekProgram(sec);
}

/**
 * Inserts clips (the source, from + or a drop) into gap `at`, the first
 * selected. If some of them are in the cut already, asks first: adding a
 * part twice can be wanted, but is more often a slip.
 */
function addClips(added: RoughCutSegment[], at: number, playheadAfter = false) {
    const p = { clips: added, at, playheadAfter };
    if (clipsOverlap(added, cut.segments.value)) pendingAdd.value = p;
    else insertNow(p);
}

/**
 * Adds clips marked in the Source player: at the playhead, in the gap
 * between clips nearest to it (never over a clip), or at the end.
 */
function addFromSource(added: RoughCutSegment[], where: "playhead" | "end") {
    const n = cut.segments.value.length;
    const gap = sourceInsertGap(program.value, n, where, playhead.time.value);
    addClips(added, gap, where === "playhead");
}

function insertNow(p: PendingAdd) {
    const segs = cut.segments.value;
    // The cut may have changed while the dialog was open: keep it in range.
    const g = Math.min(Math.max(p.at, 0), segs.length);
    cut.apply(insertClips([...segs], g, p.clips), g);
    // After an insert at the playhead, the playhead goes to the end of the
    // new clips, so the next insert lands after them.
    if (p.playheadAfter)
        playhead.time.value = playheadAfterInsert(
            program.value,
            g,
            p.clips.length,
        );
}

interface PendingAdd {
    clips: RoughCutSegment[];
    at: number;
    playheadAfter: boolean;
}
// Clips waiting for "Add again" in the dialog.
const {
    pending: pendingAdd,
    open: confirmAddOpen,
    take: takeAdd,
} = usePendingDialog<PendingAdd>();
function confirmAdd() {
    const p = takeAdd();
    if (p) insertNow(p);
}

// The cut is shown at the meeting's frame rate.
const fps = computed(() => asset.value?.frameRate ?? 0);
const cutLength = computed(() =>
    framesToTimecode(
        secondsToFrames(program.value.duration, fps.value),
        fps.value,
    ),
);
const unsupported = computed(() => unsupportedText(asset.value));
const clipCount = computed(() => cut.segments.value.length);
// "From <meeting>" in the header, only when the draft's title isn't the
// meeting's own (it is by default, and would say the same thing twice).
const sourceLabel = computed(() => {
    const title = asset.value?.title;
    return title && title !== cut.title.value
        ? t("roughCut.editor.source", { title })
        : "";
});
const saveErrorText = computed(() => {
    const e = cut.saveError.value;
    if (e === "deleted")
        return deletedBy.value
            ? t("roughCut.editor.deleted.by", {
                  name: displayName(deletedBy.value),
              })
            : t("roughCut.editor.deleted.unknown");
    return e ? t(`roughCut.editor.save.${e}`) : "";
});
function reload() {
    window.location.reload();
}

// ── Save to Mediabanken ───────────────────────────────────
const saveOpen = ref(false);
const saveSummary = useRoughCutSaveSummary({
    cut,
    assetOf,
    failedAssets,
    bookendFailed,
    othersEditing,
    cantCut: computed(() => errorText.value || unsupported.value),
    length: cutLength,
});
</script>

<template>
    <div class="flex h-[calc(100dvh-var(--header-height))] min-h-0 flex-col">
        <div
            v-if="loading"
            class="text-body-2 text-text-muted flex grow items-center justify-center gap-3"
        >
            <Icon name="tabler:loader-2" class="animate-spin text-xl" />
            {{ t("roughCut.opening") }}
        </div>

        <div
            v-else-if="!draft"
            class="mx-auto flex w-full max-w-2xl flex-col gap-4 px-4 py-12"
        >
            <h1 class="text-heading-2 text-text-default">
                {{ t("roughCut.title") }}
            </h1>
            <DesignBanner variant="error" icon="tabler:alert-triangle">
                {{ errorText }}
            </DesignBanner>
        </div>

        <template v-else>
            <!-- One row: what is cut, the cut in numbers, where it is
                 saved, and Save. Long texts are on hover. -->
            <div
                class="border-border-1 flex flex-wrap items-center gap-x-4 gap-y-1 border-b px-4 py-1.5 md:flex-nowrap"
            >
                <div class="flex min-w-0 items-baseline gap-2 md:shrink">
                    <h1
                        class="text-title-2 text-text-default truncate"
                        :title="cut.title.value || t('roughCut.untitled')"
                    >
                        {{ cut.title.value || t("roughCut.untitled") }}
                    </h1>
                    <!-- Never narrower than the VXID: only "From …" gives way. -->
                    <p
                        class="text-caption-1 text-text-hint flex shrink items-baseline gap-1"
                    >
                        <span
                            v-if="sourceLabel"
                            class="truncate"
                            :title="sourceLabel"
                        >
                            {{ sourceLabel }} ·
                        </span>
                        <RoughCutCopyVxid
                            class="shrink-0"
                            :vxid="draft.sourceVxid"
                        />
                    </p>
                </div>
                <p
                    class="text-body-3 text-text-muted flex shrink-0 items-center gap-1.5 tabular-nums"
                >
                    <template v-if="fps">
                        <span>{{ t("roughCut.editor.fps", { fps }) }}</span>
                        <span aria-hidden="true" class="text-text-hint">·</span>
                        <span class="font-mono">{{ cutLength }}</span>
                        <span aria-hidden="true" class="text-text-hint">·</span>
                    </template>
                    <span>
                        {{
                            t(
                                "roughCut.editor.clips",
                                { n: clipCount },
                                clipCount,
                            )
                        }}
                    </span>
                </p>
                <div
                    class="text-caption-1 text-text-hint ml-auto flex shrink-0 items-center gap-3"
                >
                    <DesignTooltip
                        v-if="presenceLabel"
                        :content="presenceLabel.long"
                        placement="bottom"
                    >
                        <p
                            class="text-semantic-info ds-focus-ring flex items-center gap-1 rounded"
                            tabindex="0"
                            :aria-label="presenceLabel.long"
                        >
                            <Icon name="tabler:users" />
                            <span class="hidden xl:inline">
                                {{ presenceLabel.short }}
                            </span>
                        </p>
                    </DesignTooltip>
                    <!-- Narrower than xl the states are icons: their text
                         is in a tooltip (hover, or focus with the keyboard)
                         and stays for screen readers (sr-only, not hidden);
                         a draft that didn't save always says so. -->
                    <DesignTooltip
                        v-if="!deleted"
                        :content="t(`roughCut.editor.draft.${draftStatus}`)"
                        placement="bottom"
                    >
                        <p
                            class="ds-focus-ring flex items-center gap-1 rounded"
                            :class="
                                draftStatus === 'error'
                                    ? 'text-semantic-warning'
                                    : ''
                            "
                            tabindex="0"
                            role="status"
                        >
                            <Icon
                                :name="draftStatusIcon[draftStatus]"
                                :class="{
                                    'animate-spin': draftStatus === 'saving',
                                }"
                            />
                            <span
                                :class="
                                    draftStatus === 'error'
                                        ? ''
                                        : 'sr-only xl:not-sr-only'
                                "
                            >
                                {{ t(`roughCut.editor.draft.${draftStatus}`) }}
                            </span>
                        </p>
                    </DesignTooltip>
                    <!-- Saved to Mediabanken: a filled archive in the success
                         colour, then the VXID (from xl) and the Vault link;
                         never saved: an archive crossed out. -->
                    <p v-if="draft.savedVxid" class="flex items-center gap-1">
                        <DesignTooltip
                            :content="
                                t('roughCut.editor.savedAs', {
                                    vxid: draft.savedVxid,
                                })
                            "
                            placement="bottom"
                        >
                            <span
                                class="text-semantic-success ds-focus-ring inline-flex rounded"
                                tabindex="0"
                                :aria-label="
                                    t('roughCut.editor.savedAs', {
                                        vxid: draft.savedVxid,
                                    })
                                "
                            >
                                <Icon name="tabler:archive" />
                            </span>
                        </DesignTooltip>
                        <!-- A wrapper hides it: the copy button's own
                             inline-flex would win over a hidden on it. -->
                        <span class="hidden xl:inline">
                            <RoughCutCopyVxid :vxid="draft.savedVxid" />
                        </span>
                        <NuxtLink
                            v-if="canUseVault"
                            :to="`/vault/${draft.savedVxid}`"
                            target="_blank"
                            class="hover:text-text-default ds-focus-ring inline-flex rounded"
                            :title="t('roughCut.saveDialog.openInVault')"
                            :aria-label="t('roughCut.saveDialog.openInVault')"
                        >
                            <Icon name="tabler:external-link" />
                        </NuxtLink>
                    </p>
                    <DesignTooltip
                        v-else
                        :content="t('roughCut.editor.notSaved')"
                        placement="bottom"
                    >
                        <p
                            class="ds-focus-ring flex items-center gap-1 rounded"
                            tabindex="0"
                        >
                            <Icon name="tabler:archive-off" />
                            <span class="sr-only xl:not-sr-only">
                                {{ t("roughCut.editor.notInMediabanken") }}
                            </span>
                        </p>
                    </DesignTooltip>
                </div>
                <DesignButton
                    class="shrink-0"
                    icon="tabler:cloud-upload"
                    size="small"
                    :label="t('roughCut.saveDialog.open')"
                    :disabled="deleted"
                    @click="saveOpen = true"
                />
            </div>

            <div v-if="errorText || unsupported" class="px-4 pt-3">
                <DesignBanner variant="error" icon="tabler:alert-triangle">
                    {{ errorText || unsupported }}
                </DesignBanner>
            </div>
            <div v-if="saveErrorText" class="px-4 pt-3">
                <DesignBanner
                    :variant="
                        cut.saveError.value === 'failed' ? 'warning' : 'error'
                    "
                    :icon="deleted ? 'tabler:trash' : 'tabler:cloud-off'"
                >
                    <div class="flex flex-wrap items-center gap-3">
                        <span>{{ saveErrorText }}</span>
                        <DesignButton
                            v-if="cut.saveError.value === 'failed'"
                            variant="secondary"
                            size="small"
                            :label="t('roughCut.retry')"
                            :loading="cut.saving.value"
                            @click="cut.retry()"
                        />
                        <DesignButton
                            v-else-if="deleted"
                            variant="secondary"
                            size="small"
                            :label="t('roughCut.editor.deleted.back')"
                            @click="navigateTo('/rough-cut')"
                        />
                        <DesignButton
                            v-else
                            variant="secondary"
                            size="small"
                            :label="t('roughCut.editor.save.reload')"
                            @click="reload"
                        />
                    </div>
                </DesignBanner>
            </div>
            <div v-if="bookendFailed.length" class="px-4 pt-3">
                <DesignBanner variant="warning" icon="tabler:alert-triangle">
                    {{
                        t("roughCut.editor.bookendFailed", {
                            vxids: bookendFailed.join(", "),
                        })
                    }}
                </DesignBanner>
            </div>

            <!-- Layout from the mockup: chapters left, player centre,
                 intro/outro right, timeline bottom. The panels can be
                 resized and the side ones folded (RoughCutPanels). -->
            <RoughCutPanels>
                <template #sources="{ collapse }">
                    <RoughCutSources
                        :sources="sources"
                        :current="sourceAsset?.VXID ?? ''"
                        :clips="cut.segments.value"
                        :disabled="!!(errorText || unsupported || deleted)"
                        :highlight-clip="hoveredClip"
                        :selected-clip="cut.selected.value"
                        @edit="cut.apply"
                        @add="addClips($event, cut.segments.value.length)"
                        @show="showSource"
                        @find="findChapter"
                        @highlight="highlighted = $event"
                        @add-source="addSource"
                        @keep-gaps="cut.setKeepGaps"
                        @remove-source="removeSource"
                    >
                        <template v-if="collapse" #actions>
                            <DesignTooltip
                                :content="
                                    t('roughCut.editor.layout.collapseSources')
                                "
                            >
                                <DesignButton
                                    variant="tertiary"
                                    size="xsmall"
                                    icon="tabler:layout-sidebar-left-collapse"
                                    :aria-label="
                                        t(
                                            'roughCut.editor.layout.collapseSources',
                                        )
                                    "
                                    @click="collapse"
                                />
                            </DesignTooltip>
                        </template>
                    </RoughCutSources>
                </template>
                <template #player>
                    <RoughCutPlayer
                        ref="player"
                        v-model:mode="playerMode"
                        :playhead="playhead"
                        :source="sourceAsset"
                        :program="program"
                        :program-fps="fps"
                        :can-add="!(errorText || unsupported || deleted)"
                        :source-keep-gaps="
                            cut.keepGaps(sourceAsset?.VXID ?? '')
                        "
                        @add="addFromSource"
                    />
                </template>
                <template #introOutro="{ collapse }">
                    <div class="flex min-h-0 grow flex-col gap-3">
                        <div class="flex items-center justify-between gap-2">
                            <h2 class="text-title-3 text-text-default">
                                {{ t("roughCut.editor.introOutro") }}
                            </h2>
                            <DesignTooltip
                                v-if="collapse"
                                :content="
                                    t(
                                        'roughCut.editor.layout.collapseIntroOutro',
                                    )
                                "
                            >
                                <DesignButton
                                    variant="tertiary"
                                    size="xsmall"
                                    icon="tabler:layout-sidebar-right-collapse"
                                    :aria-label="
                                        t(
                                            'roughCut.editor.layout.collapseIntroOutro',
                                        )
                                    "
                                    @click="collapse"
                                />
                            </DesignTooltip>
                        </div>
                        <RoughCutIntroOutro
                            :intro-vxid="cut.introVxid.value"
                            :outro-vxid="cut.outroVxid.value"
                            :titles="cutItems.titles"
                            :disabled="!!(errorText || unsupported || deleted)"
                            @intro="cut.setIntro"
                            @outro="cut.setOutro"
                        />
                    </div>
                </template>
                <template #timeline>
                    <RoughCutTimeline
                        v-model:selected="cut.selected.value"
                        :program="program"
                        :clips="cut.segments.value"
                        :fps="fps"
                        :playhead="playhead"
                        :sources="sourceChapters"
                        :titles="cutItems.titles"
                        :source-frames="cutItems.sourceFrames"
                        :can-undo="cut.canUndo.value"
                        :can-redo="cut.canRedo.value"
                        :highlight="highlighted"
                        :readonly="deleted"
                        @edit="cut.apply"
                        @drop="addClips"
                        @seek="seekProgram"
                        @undo="cut.undo()"
                        @redo="cut.redo()"
                        @dragging="cut.hold"
                        @hover="hoveredClip = $event"
                    />
                </template>
            </RoughCutPanels>
            <RoughCutConfirmDialog
                v-model:open="confirmAddOpen"
                icon="tabler:copy"
                :title="t('roughCut.editor.alreadyIn.title')"
                :description="t('roughCut.editor.alreadyIn.description')"
                :cancel-label="t('roughCut.editor.alreadyIn.cancel')"
                :confirm-label="t('roughCut.editor.alreadyIn.add')"
                @confirm="confirmAdd"
            />
            <RoughCutConfirmDialog
                v-model:open="confirmRemoveOpen"
                icon="tabler:trash"
                :title="t('roughCut.sources.takeOut.title')"
                :cancel-label="t('roughCut.sources.takeOut.cancel')"
                :confirm-label="t('roughCut.sources.takeOut.confirm')"
                @confirm="takeOut"
            >
                <!-- The file name on a line of its own: names are long and
                     have no spaces, so they wrap anywhere. -->
                <p
                    class="bg-surface-indent text-body-3 text-text-default -mt-2 mb-3 line-clamp-2 rounded-lg px-3 py-2 [overflow-wrap:anywhere]"
                    :title="pendingRemove?.title"
                >
                    {{ pendingRemove?.title }}
                </p>
                <p class="text-body-3 text-text-muted mb-5">
                    {{
                        t(
                            "roughCut.sources.takeOut.description",
                            { n: pendingRemove?.clips ?? 0 },
                            pendingRemove?.clips ?? 0,
                        )
                    }}
                </p>
            </RoughCutConfirmDialog>
            <RoughCutSaveDialog
                v-model:open="saveOpen"
                :cut="cut"
                :draft="draft"
                :summary="saveSummary"
                @saved="onSaved"
            />
        </template>
    </div>
</template>
