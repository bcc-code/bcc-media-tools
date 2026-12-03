<script setup lang="ts">
// Adding a video by its VXID: the search (RoughCutAssetSearch), a note when
// the video is in the list already, and one Add button. Used for the Sources
// panel and the intro and outro lists.
import type { RoughCutAsset } from "~~/src/gen/api/v1/api_pb";

defineProps<{
    title: string;
    description: string;
    /** the video is in the list already: Add is off and inListText shows */
    isListed: (vxid: string) => boolean;
    inListText: string;
    addLabel: string;
    addIcon?: string;
    /** an add is on its way */
    loading?: boolean;
}>();
const emit = defineEmits<{ add: [asset: RoughCutAsset] }>();
const open = defineModel<boolean>("open", { default: false });
</script>

<template>
    <DesignDialog v-model:open="open" :title="title" :description="description">
        <template #default="{ initialFocus }">
            <RoughCutAssetSearch :initial-focus="initialFocus">
                <template #actions="{ asset, usable }">
                    <div class="flex items-center justify-end gap-3">
                        <span
                            v-if="isListed(asset.VXID)"
                            class="text-caption-1 text-text-hint"
                        >
                            {{ inListText }}
                        </span>
                        <DesignButton
                            :icon="addIcon"
                            :label="addLabel"
                            :disabled="!usable || isListed(asset.VXID)"
                            :loading="loading"
                            @click="emit('add', asset)"
                        />
                    </div>
                </template>
            </RoughCutAssetSearch>
        </template>
    </DesignDialog>
</template>
