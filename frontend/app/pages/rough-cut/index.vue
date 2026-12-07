<script setup lang="ts">
// Drafts of the Rough Cut Editor. Everyone with access sees every draft and
// can continue it (plan decision 12), and sees who has one open now. A new
// cut starts from a video's VXID, through the same page the Rough cut action
// in Vault and Mediabanken opens. Tools admins delete any draft, others the
// ones they started; the cut in Mediabanken stays.
import type { RoughCut } from "~~/src/gen/api/v1/api_pb";

const { t } = useI18n();
const api = useAPI();

useHead({ title: computed(() => t("roughCut.title")) });

const drafts = ref<RoughCut[]>([]);
const loading = ref(true);
const errorText = ref("");

// Refreshes can overlap (timer, coming back to the tab); only the newest
// one's answer is shown.
let requests = 0;
let loaded = false;
async function load(quiet = false) {
    const request = ++requests;
    if (!quiet) loading.value = true;
    try {
        const res = await api.listRoughCuts({});
        if (request !== requests) return;
        drafts.value = res.roughCuts;
        errorText.value = "";
        loaded = true;
    } catch {
        // A quiet refresh keeps the list it has, if it has one.
        if ((!quiet || !loaded) && request === requests) {
            errorText.value = t("roughCut.drafts.loadFailed");
        }
    } finally {
        if (request === requests) loading.value = false;
    }
}

// Who is editing changes as people open and close drafts: refresh while the
// tab is visible, and when it is shown again.
let refreshTimer: ReturnType<typeof setInterval> | undefined;
onMounted(() => {
    void load();
    refreshTimer = setInterval(() => {
        if (!document.hidden) void load(true);
    }, 20_000);
});
onBeforeUnmount(() => clearInterval(refreshTimer));
useEventListener(
    typeof document === "undefined" ? undefined : document,
    "visibilitychange",
    () => {
        if (!document.hidden) void load(true);
    },
);

// Found by VXID first (title, thumbnail, length), then opened: open.vue
// makes or continues the draft, as from the Rough cut action. A cut opens
// too: that continues it.
async function startFrom(id: string) {
    await navigateTo({ path: "/rough-cut/open", query: { id } });
}

// Deleting (tools admins any draft, others the drafts they started; the
// server says which with canDelete). The confirmation shows the draft as the
// list has it now, so who has it open stays current: the list is refreshed
// when it opens, and every 20 s as always. A draft gone from the list
// meanwhile is shown as last seen.
const toDeleteId = ref("");
let lastSeen: RoughCut | undefined;
const toDelete = computed(() => {
    if (!toDeleteId.value) return undefined;
    const d = drafts.value.find((x) => x.id === toDeleteId.value);
    if (d) lastSeen = d;
    return d ?? lastSeen;
});
function askDelete(d: RoughCut) {
    lastSeen = d;
    toDeleteId.value = d.id;
    void load(true);
}
function onDeleted(id: string) {
    drafts.value = drafts.value.filter((d) => d.id !== id);
    toDeleteId.value = "";
}

// "From VX-1 → VX-2 · Updated by Kari Nordmann, 2 Dec 2026, 10:09"
function draftMeta(d: RoughCut): string {
    const from = t("roughCut.drafts.from", { vxid: d.sourceVxid });
    return [
        d.savedVxid ? `${from} → ${d.savedVxid}` : from,
        t("roughCut.drafts.updatedBy", {
            name: displayName(d.updatedBy || d.createdBy),
            date: formatDateTime(d.updatedAt),
        }),
    ].join(" · ");
}
</script>

<template>
    <div class="mx-auto flex w-full max-w-3xl flex-col gap-6 px-4 py-12">
        <div>
            <h1 class="text-heading-2 text-text-default">
                {{ t("roughCut.title") }}
            </h1>
            <p class="text-body-3 text-text-muted mt-1">
                {{ t("roughCut.drafts.description") }}
            </p>
        </div>

        <section
            class="bg-surface-raise gradient-border flex flex-col gap-3 rounded-2xl p-4"
            aria-labelledby="rce-start-heading"
        >
            <h2
                id="rce-start-heading"
                class="text-body-2 text-text-default font-medium"
            >
                {{ t("roughCut.drafts.start") }}
            </h2>
            <RoughCutAssetSearch allow-cuts>
                <template #actions="{ asset, usable }">
                    <div class="flex justify-end">
                        <DesignButton
                            icon="tabler:scissors"
                            :label="t('roughCut.drafts.open')"
                            :disabled="!usable"
                            @click="startFrom(asset.VXID)"
                        />
                    </div>
                </template>
            </RoughCutAssetSearch>
        </section>

        <div
            v-if="loading"
            class="text-body-2 text-text-muted flex items-center justify-center gap-3 py-12"
        >
            <Icon name="tabler:loader-2" class="animate-spin text-xl" />
        </div>

        <div v-else-if="errorText" class="flex flex-col gap-4">
            <DesignBanner variant="error" icon="tabler:alert-triangle">
                {{ errorText }}
            </DesignBanner>
            <div>
                <DesignButton
                    variant="secondary"
                    icon="tabler:refresh"
                    @click="load()"
                >
                    {{ t("roughCut.retry") }}
                </DesignButton>
            </div>
        </div>

        <p
            v-else-if="drafts.length === 0"
            class="text-body-3 text-text-hint py-8 text-center"
        >
            {{ t("roughCut.drafts.empty") }}
        </p>

        <ul v-else class="flex flex-col gap-2">
            <RoughCutDraftRow
                v-for="d in drafts"
                :key="d.id"
                :kind="d.savedVxid ? 'saved' : 'draft'"
                :meta="draftMeta(d)"
                :open-by="d.openBy"
            >
                <template #title>
                    <NuxtLink
                        :to="`/rough-cut/${d.id}`"
                        class="text-title-2 text-text-default ds-focus-ring truncate rounded hover:underline"
                    >
                        {{ d.title || t("roughCut.untitled") }}
                    </NuxtLink>
                </template>
                <template #actions>
                    <DesignButton
                        v-if="d.canDelete"
                        size="small"
                        variant="tertiary"
                        intent="danger"
                        icon="tabler:trash"
                        :aria-label="
                            t('roughCut.drafts.delete', {
                                title: d.title || t('roughCut.untitled'),
                            })
                        "
                        :title="t('roughCut.drafts.deleteHint')"
                        @click="askDelete(d)"
                    />
                    <DesignButton
                        size="small"
                        @click="navigateTo(`/rough-cut/${d.id}`)"
                    >
                        {{ t("roughCut.drafts.open") }}
                    </DesignButton>
                </template>
            </RoughCutDraftRow>
        </ul>

        <RoughCutDeleteDialog
            :draft="toDelete"
            @close="toDeleteId = ''"
            @deleted="onDeleted"
        />
    </div>
</template>
