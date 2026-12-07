<script setup lang="ts">
import { Switch } from "@ark-ui/vue";

interface Props {
    label?: string;
    // Extension beyond admin-web: optional helper description under the label.
    description?: string;
    disabled?: boolean;
    /** Extension: "small" for settings inside a panel (compact track, caption label). */
    size?: "default" | "small";
}

withDefaults(defineProps<Props>(), {
    label: undefined,
    description: undefined,
    size: "default",
});

const model = defineModel<boolean>({ default: false });
</script>

<template>
    <Switch.Root
        v-model:checked="model"
        :disabled="disabled"
        class="inline-flex cursor-pointer items-center disabled:cursor-not-allowed disabled:opacity-50"
        :class="size === 'small' ? 'gap-2' : 'gap-2.5'"
    >
        <Switch.Control
            class="bg-text-default/15 data-[state=checked]:bg-primary-contrast ease-out-expo ds-focus-ring inline-flex shrink-0 items-center rounded-full p-0.5 transition-colors duration-200"
            :class="size === 'small' ? 'h-4 w-7' : 'mt-0.5 h-6 w-10'"
        >
            <Switch.Thumb
                class="shadow-resting ease-out-expo data-[state=checked]:bg-surface-default rounded-full bg-white transition-transform duration-200"
                :class="
                    size === 'small'
                        ? 'size-3 data-[state=checked]:translate-x-3'
                        : 'size-5 data-[state=checked]:translate-x-4'
                "
            />
        </Switch.Control>
        <div v-if="label || description" class="flex flex-col">
            <Switch.Label
                v-if="label"
                class="text-text-default select-none"
                :class="size === 'small' ? 'text-caption-1' : 'text-body-3'"
            >
                {{ label }}
            </Switch.Label>
            <span
                v-if="description"
                class="text-caption-1 text-text-hint select-none"
            >
                {{ description }}
            </span>
        </div>
        <Switch.HiddenInput />
    </Switch.Root>
</template>
