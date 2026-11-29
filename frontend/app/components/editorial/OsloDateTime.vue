<script setup lang="ts">
// An Oslo date and an "HH:MM" time typed as text (see isClockTime), side by
// side. The default slot adds more inputs to the row.
defineProps<{ dateLabel: string; timeLabel: string }>();
const date = defineModel<string>("date", { required: true });
const time = defineModel<string>("time", { required: true });
</script>

<template>
    <div class="flex flex-wrap gap-3">
        <DesignInput
            v-model="date"
            type="date"
            :label="dateLabel"
            class="min-w-40 grow"
        />
        <DesignInput
            v-model="time"
            placeholder="HH:MM"
            :invalid="!!time && !isClockTime(time)"
            :label="timeLabel"
            class="min-w-28 grow"
        />
        <slot />
    </div>
</template>
