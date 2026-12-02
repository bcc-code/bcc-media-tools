<script setup lang="ts">
// A Mediabanken item's thumbnail for the Rough Cut Editor, 16:9, through
// /rough-cut/thumbnail (open to everyone who may use the editor, like the
// preview; docs/rough-cut-editor-plan.md, decision 19). A film icon while it
// loads and when the item has none. Decorative: the title is always beside it.
const props = defineProps<{ vxid: string }>();

const config = useRuntimeConfig();
const src = computed(
    () =>
        `${config.public.grpcUrl}/rough-cut/thumbnail?vxid=${encodeURIComponent(props.vxid)}`,
);
const loaded = ref(false);
const failed = ref(false);
watch(src, () => {
    loaded.value = false;
    failed.value = false;
});
</script>

<template>
    <span
        aria-hidden="true"
        class="bg-surface-indent text-text-hint relative flex aspect-video shrink-0 items-center justify-center overflow-hidden rounded-md"
    >
        <Icon v-if="!loaded" name="tabler:movie" class="size-1/3" />
        <img
            v-if="!failed"
            :key="src"
            :src="src"
            alt=""
            loading="lazy"
            draggable="false"
            class="absolute inset-0 size-full object-cover transition-opacity"
            :class="loaded ? 'opacity-100' : 'opacity-0'"
            @load="loaded = true"
            @error="failed = true"
        />
    </span>
</template>
