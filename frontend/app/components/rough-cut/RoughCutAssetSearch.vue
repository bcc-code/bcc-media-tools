<script setup lang="ts">
// Finds a Mediabanken item by VXID for the Rough Cut Editor: paste an ID (or
// a link with one in it), see the item's title, length and frame rate, and
// act on it in the #actions slot. Not a browser of Mediabanken: that stays
// in Vault (docs/rough-cut-editor-plan.md, decision 19). Used by the intro
// and outro lists, Start from a video, and loading another video into Source.
import { Code, ConnectError } from "@connectrpc/connect";
import type { RoughCutAsset } from "~~/src/gen/api/v1/api_pb";
import { framesToDuration } from "~/utils/roughCutTime";

const props = defineProps<{
    /** DesignDialog's initialFocus: the VXID box gets focus when it opens */
    initialFocus?: (el: unknown) => void;
    /** a cut (sequence) is usable too: opening one continues it */
    allowCuts?: boolean;
}>();

defineSlots<{
    /** what to do with the item found; usable: it can be cut */
    actions(props: { asset: RoughCutAsset; usable: boolean }): unknown;
}>();

const { t } = useI18n();
const api = useAPI();

const input = ref("");
const root = useTemplateRef<HTMLElement>("root");
onMounted(() => props.initialFocus?.(root.value?.querySelector("input")));
const asset = ref<RoughCutAsset>();
const looking = ref(false);
const errorText = ref("");

/** The VXID in what was pasted ("vx-123", a Vault link, …), or "". */
function vxidOf(text: string): string {
    const m = text.match(/VX-\d+/i);
    return m ? m[0].toUpperCase() : "";
}

// A new ID clears what was found for the old one.
watch(input, () => {
    asset.value = undefined;
    errorText.value = "";
});

let lookup = 0;
async function find() {
    const vxid = vxidOf(input.value);
    if (!vxid) {
        errorText.value = t("roughCut.assetSearch.invalid");
        return;
    }
    const mine = ++lookup;
    looking.value = true;
    errorText.value = "";
    try {
        const found = await api.getRoughCutAsset({ VXID: vxid });
        if (mine === lookup) asset.value = found;
    } catch (err) {
        if (mine !== lookup) return;
        errorText.value =
            ConnectError.from(err).code === Code.NotFound
                ? t("roughCut.notFound", { vxid })
                : t("roughCut.assetSearch.failed");
    } finally {
        if (mine === lookup) looking.value = false;
    }
}

/** Why the item can't be cut, or "". */
const reason = computed(() => {
    const a = asset.value;
    if (!a) return "";
    if (a.isSequence)
        return props.allowCuts ? "" : t("roughCut.assetSearch.isCut");
    if (a.unsupported)
        return t(`roughCut.unsupported.${a.unsupported}`, {
            fps: a.frameRate,
        });
    return "";
});
</script>

<template>
    <div ref="root" class="flex flex-col gap-3">
        <form class="flex items-center gap-2" @submit.prevent="find">
            <DesignInput
                v-model="input"
                class="grow"
                :aria-label="t('roughCut.assetSearch.label')"
                :placeholder="t('roughCut.assetSearch.placeholder')"
                :invalid="!!errorText"
            />
            <DesignButton
                type="submit"
                variant="secondary"
                icon="tabler:search"
                :aria-label="t('roughCut.assetSearch.find')"
                :title="t('roughCut.assetSearch.find')"
                :loading="looking"
                :disabled="!input.trim()"
            />
        </form>
        <p
            v-if="errorText"
            class="text-body-3 text-semantic-error"
            role="alert"
        >
            {{ errorText }}
        </p>
        <div
            v-if="asset"
            class="border-border-1 flex flex-col gap-3 rounded-xl border p-3"
        >
            <div class="flex min-w-0 items-center gap-3">
                <RoughCutThumbnail :vxid="asset.VXID" class="w-24" />
                <div class="min-w-0">
                    <p class="text-body-2 text-text-default truncate">
                        {{ asset.title || asset.VXID }}
                    </p>
                    <p
                        class="text-caption-1 text-text-hint flex flex-wrap items-center gap-x-2"
                    >
                        <RoughCutCopyVxid :vxid="asset.VXID" />
                        <span v-if="asset.isSequence && allowCuts">
                            {{ t("roughCut.assetSearch.cutContinues") }}
                        </span>
                        <template v-else-if="!reason">
                            <span class="font-mono tabular-nums">
                                {{
                                    framesToDuration(
                                        asset.durationFrames,
                                        asset.frameRate,
                                    )
                                }}
                            </span>
                            <span>
                                {{
                                    t("roughCut.editor.fps", {
                                        fps: asset.frameRate,
                                    })
                                }}
                            </span>
                        </template>
                    </p>
                </div>
            </div>
            <DesignBanner
                v-if="reason"
                variant="warning"
                icon="tabler:alert-triangle"
            >
                {{ reason }}
            </DesignBanner>
            <slot name="actions" :asset="asset" :usable="!reason" />
        </div>
    </div>
</template>
