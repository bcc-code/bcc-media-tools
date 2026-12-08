<script setup lang="ts">
import { Checkbox } from "@ark-ui/vue";

/*
 * No checkbox exists in the admin-web design system (it models on/off via
 * DesignSwitch). The export form is checkbox-heavy and checkboxes are the
 * semantically correct control for its multi-select lists, so this is a
 * deliberate, minimal extension built on Ark UI's Checkbox primitive and
 * styled with the shared design tokens.
 */
interface Props {
    label?: string;
    description?: string;
    disabled?: boolean;
    ariaLabel?: string;
    /** shown as partly checked (a dash), e.g. for part of a list; ticking
     * it sets the model to true */
    indeterminate?: boolean;
}

const props = withDefaults(defineProps<Props>(), {
    label: undefined,
    description: undefined,
    ariaLabel: undefined,
});

const model = defineModel<boolean>({ default: false });

const checked = computed(() =>
    props.indeterminate ? ("indeterminate" as const) : model.value,
);
function onChange(details: { checked: boolean | "indeterminate" }) {
    model.value = details.checked === true;
}
</script>

<template>
    <!--
        The whole row is the click target, so the keyboard focus ring goes
        around the row rather than just the box. The empty box's edge uses
        border-control (3:1 against the page); the tick is on-primary, dark on
        the light teal, like a primary button's text.
    -->
    <Checkbox.Root
        :checked="checked"
        @checked-change="onChange"
        :disabled="disabled"
        :aria-label="ariaLabel"
        class="ds-focus-ring relative inline-grid cursor-pointer grid-cols-[auto_minmax(0,1fr)] items-center gap-x-2.5 gap-y-0.5 rounded-md disabled:cursor-not-allowed disabled:opacity-50"
    >
        <Checkbox.Control
            class="border-border-control data-[state=checked]:bg-primary-default data-[state=checked]:border-primary-default data-[state=checked]:text-on-primary data-[state=indeterminate]:bg-primary-default data-[state=indeterminate]:border-primary-default data-[state=indeterminate]:text-on-primary flex size-5 shrink-0 items-center justify-center rounded-md border"
        >
            <Checkbox.Indicator class="flex items-center justify-center">
                <Icon name="tabler:check" class="size-3.5" />
            </Checkbox.Indicator>
            <Checkbox.Indicator
                indeterminate
                class="flex items-center justify-center"
            >
                <Icon name="tabler:minus" class="size-3.5" />
            </Checkbox.Indicator>
        </Checkbox.Control>
        <Checkbox.Label
            v-if="label || $slots.label"
            class="text-body-3 text-text-default select-none"
        >
            <slot name="label">{{ label }}</slot>
        </Checkbox.Label>
        <p
            v-if="description || $slots.description"
            class="text-caption-1 text-text-muted col-start-2 min-w-0 select-none"
        >
            <slot name="description">{{ description }}</slot>
        </p>
        <Checkbox.HiddenInput />
    </Checkbox.Root>
</template>
