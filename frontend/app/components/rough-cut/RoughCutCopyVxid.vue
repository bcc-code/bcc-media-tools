<script setup lang="ts">
// A VXID that copies itself when clicked: the copy icon beside it turns into
// a check for a moment once it is copied. Inline, so it can sit in a
// sentence.
const props = defineProps<{ vxid: string }>();

const { t } = useI18n();
const toaster = useToast();

const copied = ref(false);
let timer: ReturnType<typeof setTimeout> | undefined;

async function copy() {
    try {
        await navigator.clipboard.writeText(props.vxid);
    } catch {
        toaster.create({ title: t("roughCut.copy.failed"), type: "error" });
        return;
    }
    copied.value = true;
    clearTimeout(timer);
    timer = setTimeout(() => (copied.value = false), 2000);
}
onBeforeUnmount(() => clearTimeout(timer));
</script>

<template>
    <button
        type="button"
        class="hover:bg-surface-indent ds-focus-ring -mx-1 inline-flex cursor-pointer items-center gap-1 rounded-md px-1 align-baseline font-mono transition-colors"
        :title="copied ? t('roughCut.copy.copied') : t('roughCut.copy.copy')"
        :aria-label="`${vxid}, ${t('roughCut.copy.copy')}`"
        @click="copy"
    >
        {{ vxid }}
        <Icon
            :name="copied ? 'tabler:check' : 'tabler:copy'"
            class="size-[1em] shrink-0"
            :class="copied ? 'text-semantic-success' : 'opacity-60'"
        />
        <span class="sr-only" aria-live="polite">
            {{ copied ? t("roughCut.copy.copied") : "" }}
        </span>
    </button>
</template>
