<script setup lang="ts">
// Entry point of the Rough Cut Editor, opened from the "Rough cut" action in
// Vault and Mediabanken with ?id=VX-…. Creates a draft for the meeting, or,
// when the meeting already has cuts (drafts here, or cuts in Mediabanken from
// this editor or the old one), asks whether to continue one or start new
// (docs/rough-cut-editor-plan.md, decisions 8 and 17). Opening a cut itself
// continues it.
import { Code, ConnectError } from "@connectrpc/connect";
import type {
    MediabankenCut,
    RoughCut,
    RoughCutAsset,
} from "~~/src/gen/api/v1/api_pb";

const { t, locale } = useI18n();
const api = useAPI();
const route = useRoute();

useHead({ title: t("roughCut.title") });

// Upper case, as Mediabanken writes VXIDs: the server refuses "vx-123".
const vxId = computed(
    () => route.query.id?.toString().trim().toUpperCase() ?? "",
);

type Existing =
    | { kind: "draft"; key: string; draft: RoughCut }
    | { kind: "mediabanken"; key: string; cut: MediabankenCut };

const asset = ref<RoughCutAsset>();
const existing = ref<Existing[]>([]);
// "loading" until we know whether to ask; "choose" shows the list.
const state = ref<"loading" | "choose" | "error">("loading");
const errorText = ref("");
// Set when Mediabanken couldn't be asked for the meeting's cuts: the drafts
// are still shown, with a warning that a cut may be missing.
const cutsFailed = ref(false);
// The key of the entry being opened, or "new".
const busy = ref<string>();

function fail(text: string) {
    errorText.value = text;
    state.value = "error";
}

// vxid is the item the failed call was about, named when it isn't found.
function describeError(
    err: unknown,
    fallback: string,
    vxid = vxId.value,
): string {
    if (err instanceof ConnectError && err.code === Code.NotFound) {
        return t("roughCut.notFound", { vxid });
    }
    const msg = err instanceof ConnectError ? err.rawMessage : "";
    return msg ? `${fallback}: ${msg}` : fallback;
}

async function openDraft(id: string) {
    await navigateTo(`/rough-cut/${id}`, { replace: true });
}

async function load() {
    state.value = "loading";
    if (!vxId.value) {
        fail(t("roughCut.missingId"));
        return;
    }
    cutsFailed.value = false;
    try {
        // The three calls only need the id, so they run together. The lists
        // are not used when the item turns out to be a cut or can't be cut.
        const id = vxId.value;
        const [a, drafts, cuts] = await Promise.all([
            api.getRoughCutAsset({ VXID: id }),
            api.listRoughCuts({ sourceVxid: id }),
            api.listMediabankenCuts({ sourceVxid: id }).catch(() => {
                cutsFailed.value = true;
                return { cuts: [] as MediabankenCut[] };
            }),
        ]);
        asset.value = a;

        // The item is a cut: continue it.
        if (a.isSequence) {
            const draft = await api.continueMediabankenCut({ VXID: a.VXID });
            await openDraft(draft.id);
            return;
        }
        if (a.unsupported) {
            fail(
                t(`roughCut.unsupported.${a.unsupported}`, {
                    fps: a.frameRate,
                }),
            );
            return;
        }

        const draftIds = new Set(drafts.roughCuts.map((d) => d.id));
        existing.value = [
            ...drafts.roughCuts.map((draft): Existing => ({
                kind: "draft",
                key: draft.id,
                draft,
            })),
            // A cut saved from one of these drafts is listed as the draft.
            ...cuts.cuts
                .filter((c) => !c.roughCutId || !draftIds.has(c.roughCutId))
                .map((cut): Existing => ({
                    kind: "mediabanken",
                    key: cut.VXID,
                    cut,
                })),
        ];

        // Without the Mediabanken list we can't tell there is no cut, so ask.
        if (existing.value.length === 0 && !cutsFailed.value) {
            await startNew();
            return;
        }
        state.value = "choose";
    } catch (err) {
        fail(describeError(err, t("roughCut.loadFailed")));
    }
}

async function startNew() {
    if (!asset.value || busy.value) return;
    busy.value = "new";
    try {
        const draft = await api.createRoughCut({
            sourceVxid: asset.value.VXID,
            title: asset.value.title,
        });
        await openDraft(draft.id);
    } catch (err) {
        fail(describeError(err, t("roughCut.existing.startFailed")));
    } finally {
        busy.value = undefined;
    }
}

async function continueWith(entry: Existing) {
    if (busy.value) return;
    busy.value = entry.key;
    try {
        if (entry.kind === "draft") {
            await openDraft(entry.draft.id);
        } else if (entry.cut.roughCutId) {
            await openDraft(entry.cut.roughCutId);
        } else {
            const draft = await api.continueMediabankenCut({
                VXID: entry.cut.VXID,
                sourceVxid: asset.value?.VXID ?? "",
            });
            await openDraft(draft.id);
        }
    } catch (err) {
        const vxid =
            entry.kind === "draft" ? entry.draft.sourceVxid : entry.cut.VXID;
        fail(describeError(err, t("roughCut.existing.continueFailed"), vxid));
    } finally {
        busy.value = undefined;
    }
}

function entryTitle(entry: Existing): string {
    const title = entry.kind === "draft" ? entry.draft.title : entry.cut.title;
    return title || t("roughCut.untitled");
}

function entryMeta(entry: Existing): string {
    if (entry.kind === "draft") {
        const d = entry.draft;
        return [
            d.createdBy,
            t("roughCut.existing.updated", {
                date: formatDateTime(d.updatedAt),
            }),
        ].join(" · ");
    }
    const c = entry.cut;
    return [c.VXID, c.createdBy, formatDateTime(c.createdAt)]
        .filter(Boolean)
        .join(" · ");
}

onMounted(load);
// Same page, another item (e.g. ?id= changed in place): load it.
watch(vxId, load);
</script>

<template>
    <div class="mx-auto w-full max-w-2xl px-4 py-12">
        <div
            v-if="state === 'loading'"
            class="text-body-2 text-text-muted flex items-center justify-center gap-3 py-16"
        >
            <Icon name="tabler:loader-2" class="animate-spin text-xl" />
            {{ t("roughCut.opening") }}
        </div>

        <div v-else-if="state === 'error'" class="flex flex-col gap-4">
            <h1 class="text-heading-2 text-text-default">
                {{ t("roughCut.title") }}
            </h1>
            <DesignBanner variant="error" icon="tabler:alert-triangle">
                {{ errorText }}
            </DesignBanner>
            <div v-if="vxId">
                <DesignButton
                    variant="secondary"
                    icon="tabler:refresh"
                    @click="load"
                >
                    {{ t("roughCut.retry") }}
                </DesignButton>
            </div>
        </div>

        <div v-else class="flex flex-col gap-6">
            <div>
                <h1 class="text-heading-2 text-text-default">
                    {{
                        existing.length
                            ? t(
                                  "roughCut.existing.title",
                                  { n: existing.length },
                                  existing.length,
                              )
                            : t("roughCut.title")
                    }}
                </h1>
                <p class="text-body-3 text-text-muted mt-1">
                    {{ asset?.title }} ({{ asset?.VXID }}).
                    {{ t("roughCut.existing.description") }}
                </p>
            </div>

            <DesignBanner
                v-if="cutsFailed"
                variant="warning"
                icon="tabler:alert-triangle"
            >
                {{ t("roughCut.existing.cutsFailed") }}
            </DesignBanner>

            <ul v-if="existing.length" class="flex flex-col gap-2">
                <li
                    v-for="entry in existing"
                    :key="entry.key"
                    class="bg-surface-raise gradient-border shadow-resting flex items-center justify-between gap-4 rounded-2xl px-4 py-3"
                >
                    <div class="min-w-0">
                        <div class="flex min-w-0 items-center gap-2">
                            <p class="text-title-2 text-text-default truncate">
                                {{ entryTitle(entry) }}
                            </p>
                            <DesignBadge
                                v-if="entry.kind === 'draft'"
                                :variant="
                                    entry.draft.savedVxid
                                        ? 'success'
                                        : 'neutral'
                                "
                                class="shrink-0"
                            >
                                {{
                                    entry.draft.savedVxid
                                        ? t(
                                              "roughCut.existing.savedToMediabanken",
                                          )
                                        : t("roughCut.existing.draft")
                                }}
                            </DesignBadge>
                            <DesignBadge v-else variant="info" class="shrink-0">
                                {{ t("roughCut.existing.inMediabanken") }}
                            </DesignBadge>
                        </div>
                        <p class="text-caption-1 text-text-hint truncate">
                            {{ entryMeta(entry) }}
                        </p>
                        <p
                            v-if="
                                entry.kind === 'draft' &&
                                entry.draft.openBy.length
                            "
                            class="text-caption-1 text-semantic-info mt-0.5 flex items-center gap-1"
                        >
                            <Icon name="tabler:users" class="shrink-0" />
                            {{
                                t(
                                    "roughCut.drafts.editingNow",
                                    {
                                        names: listNames(
                                            entry.draft.openBy,
                                            locale,
                                        ),
                                    },
                                    entry.draft.openBy.length,
                                )
                            }}
                        </p>
                    </div>
                    <DesignButton
                        size="small"
                        :loading="busy === entry.key"
                        :disabled="!!busy && busy !== entry.key"
                        @click="continueWith(entry)"
                    >
                        {{ t("roughCut.existing.continue") }}
                    </DesignButton>
                </li>
            </ul>

            <div>
                <DesignButton
                    variant="secondary"
                    icon="tabler:plus"
                    :loading="busy === 'new'"
                    :disabled="!!busy && busy !== 'new'"
                    @click="startNew"
                >
                    {{ t("roughCut.existing.startNew") }}
                </DesignButton>
            </div>
        </div>
    </div>
</template>
