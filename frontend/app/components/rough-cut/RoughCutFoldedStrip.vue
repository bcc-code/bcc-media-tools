<script setup lang="ts">
// A folded side panel of the Rough Cut Editor (RoughCutPanels): a narrow
// strip with the panel's icon and its name written downwards. Clicking it
// opens the panel.
defineProps<{ icon: string; label: string; action: string }>();
defineEmits<{ open: [] }>();
</script>

<template>
    <button
        type="button"
        class="text-text-muted hover:text-text-default hover:bg-surface-indent ds-focus-ring flex size-full flex-col items-center gap-3 rounded-xl py-3"
        :aria-label="action"
        :title="action"
        @click="$emit('open')"
    >
        <Icon :name="icon" class="shrink-0 text-lg" />
        <span class="text-body-3 font-medium [writing-mode:vertical-rl]">
            {{ label }}
        </span>
    </button>
</template>
