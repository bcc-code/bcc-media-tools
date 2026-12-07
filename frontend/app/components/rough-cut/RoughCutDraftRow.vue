<script setup lang="ts">
// One row in a list of drafts and cuts (the drafts list, and the choice
// shown when a meeting that already has cuts is opened): the title (slot),
// what it is, a line about it, who has it open now, and its buttons (slot).
const props = defineProps<{
    /** a draft never saved, a draft saved to Mediabanken, or a cut that
     * is only in Mediabanken */
    kind: "draft" | "saved" | "mediabanken";
    meta: string;
    /** emails of who has the draft open */
    openBy?: string[];
}>();

const { t, locale } = useI18n();

const badge = computed(
    () =>
        ({
            draft: { variant: "neutral", text: t("roughCut.existing.draft") },
            saved: {
                variant: "success",
                text: t("roughCut.existing.savedToMediabanken"),
            },
            mediabanken: {
                variant: "info",
                text: t("roughCut.existing.inMediabanken"),
            },
        })[props.kind] as {
            variant: "neutral" | "success" | "info";
            text: string;
        },
);
</script>

<template>
    <li
        class="bg-surface-raise gradient-border shadow-resting flex items-center justify-between gap-4 rounded-2xl px-4 py-3"
    >
        <div class="min-w-0">
            <div class="flex min-w-0 items-center gap-2">
                <slot name="title" />
                <DesignBadge :variant="badge.variant" class="shrink-0">
                    {{ badge.text }}
                </DesignBadge>
            </div>
            <p class="text-caption-1 text-text-hint truncate">{{ meta }}</p>
            <p
                v-if="openBy?.length"
                class="text-caption-1 text-semantic-info mt-0.5 flex items-center gap-1"
            >
                <Icon name="tabler:users" class="shrink-0" />
                {{
                    t(
                        "roughCut.drafts.editingNow",
                        { names: listNames(openBy, locale) },
                        openBy.length,
                    )
                }}
            </p>
        </div>
        <div class="flex shrink-0 items-center gap-1">
            <slot name="actions" />
        </div>
    </li>
</template>
