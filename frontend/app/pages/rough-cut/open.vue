<script setup lang="ts">
// Entry point of the Rough Cut Editor, opened from the "Rough cut" action in
// Vault and Mediabanken with ?id=VX-…. Creates a draft for the meeting, or,
// when the meeting already has cuts (drafts here, or cuts in Mediabanken from
// this editor or the old one), asks whether to continue one or start new
// (docs/rough-cut-editor-plan.md, decisions 8 and 17). Opening a cut itself
// continues it.
import type {
    MediabankenCut,
    RoughCut,
    RoughCutAsset,
} from "~~/src/gen/api/v1/api_pb";

const { t } = useI18n();
const api = useAPI();
const route = useRoute();

useHead({ title: t("roughCut.title") });

// The VXID in ?id= ("vx-123" and a pasted Vault link work too).
const vxId = computed(() => firstVXID(route.query.id?.toString() ?? ""));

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

const { lookupError, unsupportedText } = useRoughCutMessages();

// vxid is the item the failed call was about, named when it isn't found.
function describeError(
    err: unknown,
    fallback: string,
    vxid = vxId.value,
): string {
    return lookupError(err, vxid, fallback, true);
}

async function openDraft(id: string) {
    await navigateTo(`/rough-cut/${id}`, { replace: true });
}

// Counts loads: a load for an earlier ?id= that is still running when
// another starts must not show its result, create a draft or navigate.
let loads = 0;

async function load() {
    const my = ++loads;
    state.value = "loading";
    asset.value = undefined;
    existing.value = [];
    if (!vxId.value) {
        // Something was given, but not a VXID: say so, not "no video".
        fail(
            route.query.id?.toString().trim()
                ? t("roughCut.assetSearch.invalid")
                : t("roughCut.missingId"),
        );
        return;
    }
    cutsFailed.value = false;
    let noCuts = false;
    try {
        // The three calls only need the id, so they run together. The lists
        // are not used when the item turns out to be a cut or can't be cut.
        const id = vxId.value;
        const [a, drafts, cuts] = await Promise.all([
            api.getRoughCutAsset({ VXID: id }),
            api.listRoughCuts({ sourceVxid: id }),
            api.listMediabankenCuts({ sourceVxid: id }).catch(() => {
                noCuts = true;
                return { cuts: [] as MediabankenCut[] };
            }),
        ]);
        if (my !== loads) return;
        asset.value = a;
        cutsFailed.value = noCuts;

        // The item is a cut: continue it.
        if (a.isSequence) {
            const draft = await api.continueMediabankenCut({ VXID: a.VXID });
            if (my !== loads) return;
            await openDraft(draft.id);
            return;
        }
        if (a.unsupported) {
            fail(unsupportedText(a));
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
            await startNew(my);
            return;
        }
        state.value = "choose";
    } catch (err) {
        if (my !== loads) return;
        fail(describeError(err, t("roughCut.loadFailed")));
    }
}

// from is the load that started it, when it did (not the button).
async function startNew(from?: number) {
    if (!asset.value || busy.value) return;
    const stale = () => from !== undefined && from !== loads;
    busy.value = "new";
    try {
        const draft = await api.createRoughCut({
            sourceVxid: asset.value.VXID,
            title: asset.value.title,
        });
        if (stale()) return;
        await openDraft(draft.id);
    } catch (err) {
        if (stale()) return;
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
            displayName(d.createdBy),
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
                <RoughCutDraftRow
                    v-for="entry in existing"
                    :key="entry.key"
                    :kind="
                        entry.kind === 'mediabanken'
                            ? 'mediabanken'
                            : entry.draft.savedVxid
                              ? 'saved'
                              : 'draft'
                    "
                    :meta="entryMeta(entry)"
                    :open-by="entry.kind === 'draft' ? entry.draft.openBy : []"
                >
                    <template #title>
                        <p class="text-title-2 text-text-default truncate">
                            {{ entryTitle(entry) }}
                        </p>
                    </template>
                    <template #actions>
                        <DesignButton
                            size="small"
                            :loading="busy === entry.key"
                            :disabled="!!busy && busy !== entry.key"
                            @click="continueWith(entry)"
                        >
                            {{ t("roughCut.existing.continue") }}
                        </DesignButton>
                    </template>
                </RoughCutDraftRow>
            </ul>

            <div>
                <DesignButton
                    variant="secondary"
                    icon="tabler:plus"
                    :loading="busy === 'new'"
                    :disabled="!!busy && busy !== 'new'"
                    @click="startNew()"
                >
                    {{ t("roughCut.existing.startNew") }}
                </DesignButton>
            </div>
        </div>
    </div>
</template>
