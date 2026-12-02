<script setup lang="ts">
// Save to Mediabanken: a summary of the cut (title, which can be changed
// here, length, frame rate, clips, intro/outro, warnings), then Save (the cut
// it was saved to before) or Save as new, then a link to the cut. Saving
// writes the sequence only; processing is the Export action
// (docs/rough-cut-editor-plan.md, decisions 11, 14 and 15).
import { Code, ConnectError } from "@connectrpc/connect";
import { StringValueSchema } from "@bufbuild/protobuf/wkt";
import type { RoughCut } from "~~/src/gen/api/v1/api_pb";
import type { RoughCutSaveSummary } from "~/composables/useRoughCutSaveSummary";

const props = defineProps<{
    cut: ReturnType<typeof useRoughCut>;
    draft: RoughCut;
    summary: RoughCutSaveSummary;
}>();
const emit = defineEmits<{ saved: [draft: RoughCut] }>();
const open = defineModel<boolean>("open", { default: false });

const { t } = useI18n();
const api = useAPI();
const { canUseVault } = usePermissions();

type Phase = "summary" | "saving" | "done";
const phase = ref<Phase>("summary");
const savingAsNew = ref(false);
const title = ref("");
const errorText = ref("");
/** the item saved to, shown when done */
const savedVxid = ref("");

/** Why Save (over the cut the draft saves to) can't work: "gone" (deleted
 * in Mediabanken) or "notYours" (a cut made elsewhere, decision 21). */
type Refusal = "gone" | "notYours";
/** A refused Save, remembered for that cut while the editor is open, so
 * the dialog then offers only Save as new (and says why) instead of
 * failing again. */
const refused = ref<{ vxid: string; why: Refusal }>();
const saveRefused = computed(() =>
    refused.value && refused.value.vxid === props.draft.savedVxid
        ? refused.value.why
        : undefined,
);
function refusalText(why: Refusal): string {
    return t(`roughCut.saveDialog.${why}`, { vxid: props.draft.savedVxid });
}

watch(open, (isOpen) => {
    if (!isOpen) return;
    phase.value = "summary";
    title.value = props.cut.title.value;
    errorText.value = saveRefused.value ? refusalText(saveRefused.value) : "";
});

// Stays open while saving, so the result is seen: the dialog can't be
// dismissed then, and a swipe on the phone sheet is ignored here.
const dialogOpen = computed({
    get: () => open.value,
    set: (v) => {
        if (phase.value !== "saving") open.value = v;
    },
});

const clipCount = computed(() => props.cut.segments.value.length);
const titleMissing = computed(() => title.value.trim() === "");
const canSave = computed(
    () =>
        !props.summary.blocked &&
        !titleMissing.value &&
        phase.value === "summary",
);

// The save buttons, main one last. Never saved: one that creates the cut.
// Saved: Save (that cut) and Save as new. That cut deleted in Mediabanken,
// or someone else's: only Save as new. Enter does the main one.
const actions = computed(() => {
    const first = { asNew: false, main: true, label: "saveFirst" };
    const asNew = { asNew: true, main: false, label: "saveAsNew" };
    const update = { asNew: false, main: true, label: "save" };
    if (!props.draft.savedVxid) return [first];
    if (saveRefused.value) return [{ ...asNew, main: true }];
    return [asNew, update];
});
const mainAsNew = computed(() => actions.value.some((a) => a.main && a.asNew));
/** this button's save is on its way */
const busy = (asNew: boolean) =>
    phase.value === "saving" && savingAsNew.value === asNew;

async function save(asNew: boolean) {
    if (!canSave.value) return;
    phase.value = "saving";
    savingAsNew.value = asNew;
    errorText.value = "";
    // Drafts saved elsewhere wait until this save is done, so the draft
    // written to Mediabanken is this tab's (the last save wins), with the
    // title typed here. One saved while the request is on its way makes it
    // fail as changed (ABORTED).
    props.cut.hold(true);
    try {
        props.cut.setTitle(title.value);
        if (!(await props.cut.flush())) {
            errorText.value = t("roughCut.saveDialog.draftFailed");
            phase.value = "summary";
            return;
        }
        const res = await api.saveRoughCutToMediabanken({
            id: props.draft.id,
            asNew,
            version: props.cut.version.value,
        });
        savedVxid.value = res.VXID;
        if (res.roughCut) emit("saved", res.roughCut);
        phase.value = "done";
    } catch (err) {
        errorText.value = describe(err);
        phase.value = "summary";
    } finally {
        props.cut.hold(false);
    }
}

// The reason the server puts on a FAILED_PRECONDITION when the cut was
// deleted in Mediabanken (roughCutCutGone in backend/cmd/server/roughcut.go).
// Without it, that code means the cut can't be saved as it is (a clip past
// the end of its video, a frame rate, …): its message says why.
const CUT_GONE = "cut_gone";

function describe(err: unknown): string {
    const e = ConnectError.from(err);
    switch (e.code) {
        case Code.Aborted:
            return t("roughCut.saveDialog.changed");
        case Code.FailedPrecondition:
            if (
                e
                    .findDetails(StringValueSchema)
                    .some((d) => d.value === CUT_GONE)
            )
                return refuse("gone");
            break;
        case Code.PermissionDenied:
            return refuse("notYours");
    }
    return e.rawMessage
        ? `${t("roughCut.saveDialog.failed")}: ${e.rawMessage}`
        : t("roughCut.saveDialog.failed");
}

function refuse(why: Refusal): string {
    refused.value = { vxid: props.draft.savedVxid, why };
    return refusalText(why);
}

function openInVault() {
    window.open(`/vault/${savedVxid.value}`, "_blank");
}
</script>

<template>
    <DesignDialog
        v-model:open="dialogOpen"
        :dismissable="phase !== 'saving'"
        :title="
            phase === 'done'
                ? t('roughCut.saveDialog.doneTitle')
                : t('roughCut.saveDialog.title')
        "
        :icon="phase === 'done' ? 'tabler:circle-check' : undefined"
        :icon-variant="phase === 'done' ? 'success' : 'neutral'"
    >
        <div v-if="phase === 'done'" class="flex flex-col gap-4">
            <i18n-t
                keypath="roughCut.saveDialog.done"
                tag="p"
                scope="global"
                class="text-body-2 text-text-default"
            >
                <template #title>{{ cut.title.value }}</template>
                <template #vxid>
                    <RoughCutCopyVxid :vxid="savedVxid" />
                </template>
            </i18n-t>
            <p class="text-body-3 text-text-muted">
                {{ t("roughCut.saveDialog.exportHint") }}
            </p>
            <div class="flex flex-wrap justify-end gap-2">
                <DesignButton
                    variant="secondary"
                    :label="t('roughCut.saveDialog.close')"
                    @click="open = false"
                />
                <DesignButton
                    v-if="canUseVault"
                    icon="tabler:external-link"
                    :label="t('roughCut.saveDialog.openInVault')"
                    @click="openInVault"
                />
            </div>
        </div>

        <form
            v-else
            class="flex flex-col gap-5"
            @submit.prevent="save(mainAsNew)"
        >
            <DesignInput
                v-model="title"
                :label="t('roughCut.saveDialog.name')"
                required
                :disabled="phase === 'saving'"
                :invalid="titleMissing"
                :error-text="
                    titleMissing ? t('roughCut.saveDialog.nameMissing') : ''
                "
            />

            <dl
                class="text-body-3 grid grid-cols-[max-content_1fr] gap-x-6 gap-y-2"
            >
                <dt class="text-text-muted">
                    {{ t("roughCut.saveDialog.length") }}
                </dt>
                <dd class="text-text-default font-mono tabular-nums">
                    {{ summary.length }}
                </dd>
                <dt class="text-text-muted">
                    {{ t("roughCut.saveDialog.frameRate") }}
                </dt>
                <dd class="text-text-default">
                    {{
                        summary.fps
                            ? t("roughCut.editor.fps", { fps: summary.fps })
                            : "–"
                    }}
                    <span v-if="summary.mixedFps" class="text-text-muted">
                        · {{ t("roughCut.saveDialog.convertedHint") }}
                    </span>
                </dd>
                <dt class="text-text-muted">
                    {{ t("roughCut.saveDialog.clips") }}
                </dt>
                <dd class="text-text-default">
                    {{
                        t("roughCut.editor.clips", { n: clipCount }, clipCount)
                    }}
                    <template v-if="clipCount">
                        ·
                        {{
                            t(
                                "roughCut.saveDialog.videos",
                                { n: summary.videoCount },
                                summary.videoCount,
                            )
                        }}
                    </template>
                </dd>
                <dt class="text-text-muted">
                    {{ t("roughCut.timeline.intro") }}
                </dt>
                <dd class="text-text-default truncate">
                    {{ summary.intro || t("roughCut.saveDialog.none") }}
                </dd>
                <dt class="text-text-muted">
                    {{ t("roughCut.timeline.outro") }}
                </dt>
                <dd class="text-text-default truncate">
                    {{ summary.outro || t("roughCut.saveDialog.none") }}
                </dd>
            </dl>

            <DesignBanner
                v-if="summary.blocked"
                variant="error"
                icon="tabler:alert-triangle"
            >
                {{ summary.blocked }}
            </DesignBanner>
            <DesignBanner
                v-else-if="errorText"
                variant="error"
                icon="tabler:alert-triangle"
            >
                {{ errorText }}
            </DesignBanner>
            <DesignBanner
                v-if="summary.warnings.length"
                variant="warning"
                icon="tabler:alert-triangle"
            >
                <ul class="flex flex-col gap-1">
                    <li v-for="w in summary.warnings" :key="w">{{ w }}</li>
                </ul>
            </DesignBanner>

            <p class="text-body-3 text-text-muted">
                <i18n-t
                    v-if="draft.savedVxid && !saveRefused"
                    keypath="roughCut.saveDialog.replaces"
                    scope="global"
                >
                    <template #vxid>
                        <RoughCutCopyVxid :vxid="draft.savedVxid" />
                    </template>
                </i18n-t>
                <template v-else>
                    {{ t("roughCut.saveDialog.creates") }}
                </template>
                {{ t("roughCut.saveDialog.noProcessing") }}
            </p>

            <div class="flex flex-wrap justify-end gap-2">
                <DesignButton
                    variant="tertiary"
                    :label="t('roughCut.saveDialog.cancel')"
                    :disabled="phase === 'saving'"
                    @click="open = false"
                />
                <DesignButton
                    v-for="a in actions"
                    :key="a.label"
                    :type="a.main ? 'submit' : 'button'"
                    :variant="a.main ? 'primary' : 'secondary'"
                    :icon="a.main ? 'tabler:cloud-upload' : undefined"
                    :label="t(`roughCut.saveDialog.${a.label}`)"
                    :disabled="!canSave"
                    :loading="busy(a.asNew)"
                    @click="a.main ? undefined : save(a.asNew)"
                />
            </div>
        </form>
    </DesignDialog>
</template>
