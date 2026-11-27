<script setup lang="ts">
// The Rough Cut Editor. Loads the draft, its meeting and its intro/outro;
// the timeline, chapters and intro/outro panels are filled in by later
// tickets (docs/rough-cut-editor-plan.md §4 and §5).
import { Code, ConnectError } from "@connectrpc/connect";
import type { RoughCut, RoughCutAsset } from "~~/src/gen/api/v1/api_pb";
import type { ProgramBookend } from "~/utils/roughCutProgram";

const { t } = useI18n();
const api = useAPI();
const route = useRoute("rough-cut-id");
const draftId = computed(() => route.params.id);

const draft = ref<RoughCut>();
const asset = ref<RoughCutAsset>();
// The intro and outro items, by VXID; one that can't be loaded is missing
// and left out of the program.
const bookendAssets = ref<Record<string, RoughCutAsset>>({});
const bookendFailed = ref<string[]>([]);
const loading = ref(true);
const errorText = ref("");
const playerMode = ref<"source" | "program">("source");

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
    const bookends = [draft.value.introVxid, draft.value.outroVxid].filter(
        (v) => v !== "",
    );
    void loadBookends([...new Set(bookends)]);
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

async function loadBookends(vxids: string[]) {
    const results = await Promise.allSettled(
        vxids.map((VXID) => api.getRoughCutAsset({ VXID })),
    );
    const found: Record<string, RoughCutAsset> = {};
    const failed: string[] = [];
    results.forEach((r, i) => {
        if (r.status === "fulfilled") found[vxids[i]!] = r.value;
        else failed.push(vxids[i]!);
    });
    bookendAssets.value = found;
    bookendFailed.value = failed;
}

function bookend(vxid: string): ProgramBookend | undefined {
    const a = bookendAssets.value[vxid];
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
        draft.value?.segments ?? [],
        bookend(draft.value?.introVxid ?? ""),
        bookend(draft.value?.outroVxid ?? ""),
    ),
);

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
const clipCount = computed(() => draft.value?.segments.length ?? 0);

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
                class="grid min-h-0 grow grid-cols-1 gap-3 p-3 md:grid-cols-[16rem_1fr_16rem] md:grid-rows-[1fr_14rem]"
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
                        v-model:mode="playerMode"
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
                <section :class="[panel, 'md:col-span-3']">
                    <h2 class="text-title-3 text-text-default">
                        {{ t("roughCut.editor.timeline") }}
                    </h2>
                    <p class="text-caption-1 text-text-hint">
                        {{ t("roughCut.editor.comingSoon") }}
                    </p>
                </section>
            </div>
        </template>
    </div>
</template>
