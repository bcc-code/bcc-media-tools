<script setup lang="ts">
// A short question before an edit in the editor: the text (description, or
// the default slot), Cancel, and the button that goes ahead, which has focus
// so Enter confirms.
defineProps<{
    title: string;
    description?: string;
    icon: string;
    cancelLabel: string;
    confirmLabel: string;
}>();
const emit = defineEmits<{ confirm: [] }>();
const open = defineModel<boolean>("open", { default: false });
</script>

<template>
    <DesignDialog
        v-model:open="open"
        size="sm"
        :icon="icon"
        icon-variant="warning"
        :title="title"
        :description="description"
    >
        <template #default="{ initialFocus }">
            <slot />
            <div class="flex justify-end gap-3">
                <DesignButton
                    variant="secondary"
                    :label="cancelLabel"
                    @click="open = false"
                />
                <DesignButton
                    :ref="initialFocus"
                    :label="confirmLabel"
                    @click="emit('confirm')"
                />
            </div>
        </template>
    </DesignDialog>
</template>
