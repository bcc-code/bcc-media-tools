<script setup lang="ts">
// Asks before deleting a draft. The cut saved in Mediabanken is kept (it can
// be continued from there), and anyone editing the draft now loses it.
import { Code, ConnectError } from "@connectrpc/connect";
import type { RoughCut } from "~~/src/gen/api/v1/api_pb";

const props = defineProps<{
    /** The draft to delete; the dialog is open while it is set. */
    draft?: RoughCut;
}>();
const emit = defineEmits<{
    close: [];
    /** Deleted, here or already elsewhere. */
    deleted: [id: string];
}>();

const { t, locale } = useI18n();
const api = useAPI();

const deleting = ref(false);
const errorText = ref("");

const open = computed({
    get: () => !!props.draft,
    set: (v) => {
        if (!v && !deleting.value) emit("close");
    },
});
watch(
    () => props.draft?.id,
    () => (errorText.value = ""),
);

const title = computed(() => props.draft?.title || t("roughCut.untitled"));

async function remove() {
    const d = props.draft;
    if (!d || deleting.value) return;
    deleting.value = true;
    errorText.value = "";
    try {
        await api.deleteRoughCut({ id: d.id });
        emit("deleted", d.id);
    } catch (err) {
        const code = ConnectError.from(err).code;
        if (code === Code.NotFound) emit("deleted", d.id);
        else
            errorText.value =
                code === Code.PermissionDenied
                    ? t("roughCut.deleteDialog.notAllowed")
                    : t("roughCut.deleteDialog.failed");
    } finally {
        deleting.value = false;
    }
}
</script>

<template>
    <DesignDialog
        v-model:open="open"
        size="sm"
        :dismissable="!deleting"
        icon="tabler:trash"
        icon-variant="error"
        :title="t('roughCut.deleteDialog.title')"
    >
        <form v-if="draft" class="flex flex-col gap-4" @submit.prevent="remove">
            <p class="text-body-2 text-text-default font-medium break-all">
                {{ title }}
            </p>

            <DesignBanner
                v-if="draft.openBy.length"
                variant="warning"
                icon="tabler:users"
            >
                {{
                    t(
                        "roughCut.deleteDialog.editingNow",
                        { names: listNames(draft.openBy, locale) },
                        draft.openBy.length,
                    )
                }}
            </DesignBanner>

            <p class="text-body-3 text-text-muted">
                <i18n-t
                    v-if="draft.savedVxid"
                    keypath="roughCut.deleteDialog.keepsCut"
                    scope="global"
                >
                    <template #vxid>
                        <RoughCutCopyVxid :vxid="draft.savedVxid" />
                    </template>
                </i18n-t>
                <template v-else>
                    {{ t("roughCut.deleteDialog.notSaved") }}
                </template>
            </p>

            <DesignBanner
                v-if="errorText"
                variant="error"
                icon="tabler:alert-triangle"
            >
                {{ errorText }}
            </DesignBanner>

            <div class="flex flex-wrap justify-end gap-2">
                <DesignButton
                    variant="tertiary"
                    :label="t('roughCut.deleteDialog.cancel')"
                    :disabled="deleting"
                    @click="open = false"
                />
                <DesignButton
                    type="submit"
                    intent="danger"
                    icon="tabler:trash"
                    :label="t('roughCut.deleteDialog.delete')"
                    :loading="deleting"
                />
            </div>
        </form>
    </DesignDialog>
</template>
