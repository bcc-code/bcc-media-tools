<script setup lang="ts">
// The Rough Cut Editor. Loads the draft, its meeting and the other items in
// the cut; the player and timeline edit and play it. The chapters and
// intro/outro panels are filled in by later tickets
// (docs/rough-cut-editor-plan.md §4 and §5).
import { Code, ConnectError } from "@connectrpc/connect";
import type { RoughCut, RoughCutAsset } from "~~/src/gen/api/v1/api_pb";
import type { Playhead, ProgramBookend } from "~/utils/roughCutProgram";

const { t } = useI18n();
const api = useAPI();
const route = useRoute("rough-cut-id");
const draftId = computed(() => route.params.id);

const draft = ref<RoughCut>();
const asset = ref<RoughCutAsset>();
// The other items in the cut (intro, outro, clips from other videos), by
// VXID. An intro or outro that can't be loaded is left out of the program.
const otherAssets = ref<Record<string, RoughCutAsset>>({});
const failedAssets = ref<string[]>([]);
const loading = ref(true);
const errorText = ref("");
const playerMode = ref<"source" | "program">("source");
// Not read in this template, so the page doesn't re-render as it moves.
const playhead: Playhead = markRaw({ time: ref(0) });
const player = useTemplateRef<{ seekProgram: (sec: number) => unknown }>(
    "player",
);

const cut = useRoughCut();

useHead({
    title: computed(() =>
        draft.value
            ? `${draft.value.title || t("roughCut.untitled")} · ${t("roughCut.title")}`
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
    try {
        asset.value = await api.getRoughCutAsset({
            VXID: draft.value.sourceVxid,
        });
        if (draft.value.segments.length > 0) playerMode.value = "program";
    } catch (err) {
        errorText.value =
            err instanceof ConnectError && err.code === Code.NotFound
                ? t("roughCut.notFound", { vxid: draft.value.sourceVxid })
                : t("roughCut.loadFailed");
    } finally {
        loading.value = false;
    }
}
onMounted(load);

// Every item the cut uses besides the meeting, loaded once each.
const otherVxids = computed(() => {
    if (!draft.value) return [];
    const all = [
        cut.introVxid.value,
        cut.outroVxid.value,
        ...cut.segments.value.map((s) => s.VXID),
    ];
    return [...new Set(all)].filter(
        (v) => v !== "" && v !== draft.value?.sourceVxid,
    );
});
const requested = new Set<string>();
watch(otherVxids, (vxids) => {
    const missing = vxids.filter((v) => !requested.has(v));
    missing.forEach((v) => requested.add(v));
    void Promise.allSettled(
        missing.map(async (VXID) => {
            try {
                const a = await api.getRoughCutAsset({ VXID });
                otherAssets.value = { ...otherAssets.value, [VXID]: a };
            } catch {
                failedAssets.value = [...failedAssets.value, VXID];
            }
        }),
    );
});

function assetOf(vxid: string): RoughCutAsset | undefined {
    return vxid === draft.value?.sourceVxid
        ? asset.value
        : otherAssets.value[vxid];
}

function bookend(vxid: string): ProgramBookend | undefined {
    const a = otherAssets.value[vxid];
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
const bookendFailed = computed(() =>
    failedAssets.value.filter(
        (v) => v === cut.introVxid.value || v === cut.outroVxid.value,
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

// The cut is shown at the meeting's frame rate.
const fps = computed(() => asset.value?.frameRate ?? 0);
const cutLength = computed(() =>
    framesToTimecode(
        secondsToFrames(program.value.duration, fps.value),
        fps.value,
    ),
);
const unsupported = computed(() =>
    asset.value?.unsupported
        ? t(`roughCut.unsupported.${asset.value.unsupported}`, {
              fps: asset.value.frameRate,
          })
        : "",
);
const clipCount = computed(() => cut.segments.value.length);
const saveErrorText = computed(() =>
    cut.saveError.value ? t(`roughCut.editor.save.${cut.saveError.value}`) : "",
);
function reload() {
    window.location.reload();
}

const panel =
    "bg-surface-raise gradient-border flex min-h-32 flex-col gap-2 rounded-2xl p-4";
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
            <div
                class="border-border-1 flex flex-wrap items-center gap-x-4 gap-y-1 border-b px-4 py-3"
            >
                <div class="min-w-0">
                    <h1 class="text-title-1 text-text-default truncate">
                        {{ draft.title || t("roughCut.untitled") }}
                    </h1>
                    <p class="text-caption-1 text-text-hint truncate">
                        {{
                            t("roughCut.editor.source", {
                                title: asset?.title || draft.sourceVxid,
                            })
                        }}
                        · {{ draft.sourceVxid }}
                    </p>
                </div>
                <div
                    class="text-body-3 text-text-muted flex items-center gap-3"
                >
                    <DesignBadge v-if="fps" variant="neutral">
                        {{ t("roughCut.editor.fps", { fps }) }}
                    </DesignBadge>
                    <span v-if="fps" class="font-mono tabular-nums">
                        {{ cutLength }}
                    </span>
                    <span>
                        {{
                            t(
                                "roughCut.editor.clips",
                                { n: clipCount },
                                clipCount,
                            )
                        }}
                    </span>
                </div>
                <p class="text-caption-1 text-text-hint ml-auto">
                    {{
                        draft.savedVxid
                            ? t("roughCut.editor.savedAs", {
                                  vxid: draft.savedVxid,
                              })
                            : t("roughCut.editor.notSaved")
                    }}
                </p>
            </div>

            <div v-if="errorText || unsupported" class="px-4 pt-3">
                <DesignBanner variant="error" icon="tabler:alert-triangle">
                    {{ errorText || unsupported }}
                </DesignBanner>
            </div>
            <div v-if="saveErrorText" class="px-4 pt-3">
                <DesignBanner
                    :variant="
                        cut.saveError.value === 'stale' ? 'error' : 'warning'
                    "
                    icon="tabler:cloud-off"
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
                 intro/outro right, timeline bottom. -->
            <div
                class="grid min-h-0 grow grid-cols-1 gap-3 p-3 md:grid-cols-[16rem_1fr_16rem] md:grid-rows-[1fr_15rem]"
            >
                <section :class="panel">
                    <h2 class="text-title-3 text-text-default">
                        {{ t("roughCut.editor.chapters") }}
                    </h2>
                    <p class="text-caption-1 text-text-hint">
                        {{ t("roughCut.editor.comingSoon") }}
                    </p>
                </section>
                <section :class="[panel, 'min-h-80']">
                    <RoughCutPlayer
                        ref="player"
                        v-model:mode="playerMode"
                        :playhead="playhead"
                        :source="asset"
                        :program="program"
                        :program-fps="fps"
                    />
                </section>
                <section :class="panel">
                    <h2 class="text-title-3 text-text-default">
                        {{ t("roughCut.editor.introOutro") }}
                    </h2>
                    <p class="text-caption-1 text-text-hint">
                        {{ t("roughCut.editor.comingSoon") }}
                    </p>
                </section>
                <section :class="[panel, 'min-h-60 md:col-span-3 md:min-h-0']">
                    <RoughCutTimeline
                        v-model:selected="cut.selected.value"
                        :program="program"
                        :clips="cut.segments.value"
                        :fps="fps"
                        :playhead="playhead"
                        :meeting-vxid="draft.sourceVxid"
                        :chapters="asset?.chapters ?? []"
                        :chapter-fps="asset?.frameRate ?? 0"
                        :titles="cutItems.titles"
                        :source-frames="cutItems.sourceFrames"
                        :can-undo="cut.canUndo.value"
                        :can-redo="cut.canRedo.value"
                        @edit="cut.apply"
                        @seek="seekProgram"
                        @undo="cut.undo()"
                        @redo="cut.redo()"
                    />
                </section>
            </div>
        </template>
    </div>
</template>
