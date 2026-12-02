<script setup lang="ts">
// The intro and outro of the cut, chosen from the common Intro and Outro
// lists (docs/rough-cut-editor-plan.md, decision 5). The lists start empty;
// "+" opens a VXID search whose Add puts the video in that list, and entries
// can be removed; only tools admins add and remove (the backend says so in
// can_manage), everyone picks. They are shared by everyone, so they are read
// again when the tab is shown. Removing an entry doesn't change cuts that use it: a
// chosen video that is no longer listed stays chosen, marked as such.
import { Code, ConnectError } from "@connectrpc/connect";
import type { IntroOutro, RoughCutAsset } from "~~/src/gen/api/v1/api_pb";
import { framesToDuration } from "~/utils/roughCutTime";

type Kind = "intro" | "outro";

const props = defineProps<{
    introVxid: string;
    outroVxid: string;
    /** titles of the items in the cut, by VXID (for a chosen video that is
     * no longer listed) */
    titles: Record<string, string>;
    disabled?: boolean;
}>();

const emit = defineEmits<{
    /** choose the intro ("" for none) */
    intro: [vxid: string];
    /** choose the outro ("" for none) */
    outro: [vxid: string];
}>();

const { t, locale } = useI18n();
const { isAdmin } = usePermissions();
const api = useAPI();
const toaster = useToast();

const entries = ref<IntroOutro[]>([]);
/** this user may add and remove entries (tools admins). Until the lists
 * load it is what the app knows of the user, so an admin's buttons don't
 * pop in; from then on the backend's can_manage decides. */
const canManage = ref(isAdmin.value);
const heard = ref(false);
watch(isAdmin, (v) => {
    if (!heard.value) canManage.value = v;
});
const loading = ref(true);
const loadFailed = ref(false);

let loads = 0;
async function load() {
    const mine = ++loads;
    try {
        const res = await api.listIntroOutro({});
        if (mine !== loads) return;
        entries.value = res.entries;
        canManage.value = res.canManage;
        heard.value = true;
        loadFailed.value = false;
    } catch {
        if (mine === loads) loadFailed.value = true;
    } finally {
        if (mine === loads) loading.value = false;
    }
}
onMounted(load);
const visibility = useDocumentVisibility();
watch(visibility, (v) => {
    if (v === "visible") void load();
});

const kinds: Kind[] = ["intro", "outro"];
const chosen = (kind: Kind) =>
    kind === "intro" ? props.introVxid : props.outroVxid;

// Each list by title, in the reader's language (Æ, Ø, Å after Z in
// Norwegian), worked out once per change rather than on every call.
const lists = computed(() => {
    const byTitle = new Intl.Collator(locale.value, { sensitivity: "base" });
    const sorted = [...entries.value].sort((a, b) =>
        byTitle.compare(a.title || a.VXID, b.title || b.VXID),
    );
    return {
        intro: sorted.filter((e) => e.kind === "intro"),
        outro: sorted.filter((e) => e.kind === "outro"),
    };
});
function listOf(kind: Kind) {
    return lists.value[kind];
}

/** The chosen video when it isn't in its list (removed since). */
function unlisted(kind: Kind) {
    const vxid = chosen(kind);
    if (!vxid || listOf(kind).some((e) => e.VXID === vxid)) return undefined;
    return { vxid, title: props.titles[vxid] || vxid };
}

/** Chosen with the mouse: give focus back to the page, so the editor's
 * keys (←/→ step a frame) work again instead of moving the choice. Chosen
 * with the keyboard (detail 0), focus stays in the list. */
function leaveAfterClick(e: MouseEvent) {
    if (e.detail === 0) return;
    const label = e.currentTarget as HTMLElement;
    requestAnimationFrame(() => {
        if (label.contains(document.activeElement))
            (document.activeElement as HTMLElement).blur();
    });
}

function choose(kind: Kind, vxid: string) {
    if (props.disabled || vxid === chosen(kind)) return;
    if (kind === "intro") emit("intro", vxid);
    else emit("outro", vxid);
}

// ── Adding ────────────────────────────────────────────────
const addOpen = ref(false);
const addKind = ref<Kind>("intro");
const adding = ref<Kind>();
function openAdd(kind: Kind) {
    addKind.value = kind;
    addOpen.value = true;
}

function listed(kind: Kind, vxid: string) {
    return listOf(kind).some((e) => e.VXID === vxid);
}

async function add(kind: Kind, asset: RoughCutAsset) {
    adding.value = kind;
    try {
        const entry = await api.addIntroOutro({ kind, VXID: asset.VXID });
        entries.value = [...entries.value, entry];
        toaster.create({
            title: t(`roughCut.introOutro.added.${kind}`, {
                title: entry.title || entry.VXID,
            }),
            type: "success",
        });
        addOpen.value = false;
        void load(); // with what others added meanwhile
    } catch (err) {
        const ce = ConnectError.from(err);
        toaster.create({
            title:
                ce.code === Code.AlreadyExists
                    ? t(`roughCut.introOutro.inList.${kind}`)
                    : ce.code === Code.PermissionDenied
                      ? t("roughCut.introOutro.adminsOnly")
                      : t("roughCut.introOutro.addFailed"),
            description:
                ce.code === Code.InvalidArgument
                    ? t("roughCut.introOutro.cantUse")
                    : "",
            type: "error",
        });
        // No longer an admin: learn it, which closes the dialog.
        if (ce.code === Code.PermissionDenied) void load();
    } finally {
        adding.value = undefined;
    }
}

// ── Removing (asks first: the lists are everyone's) ───────
const confirming = ref<string>();
const removing = ref<string>();
// A click outside the row, or Escape, closes the question (as "Keep it").
useEventListener(
    typeof document === "undefined" ? undefined : document,
    "pointerdown",
    (e: PointerEvent) => {
        if (!confirming.value || removing.value) return;
        const row = (e.target as Element | null)?.closest?.("[data-io-row]");
        if (row?.getAttribute("data-io-row") !== confirming.value)
            confirming.value = undefined;
    },
);
useEventListener(
    typeof window === "undefined" ? undefined : window,
    "keydown",
    (e: KeyboardEvent) => {
        if (e.key === "Escape" && confirming.value && !removing.value)
            confirming.value = undefined;
    },
);
// No longer an admin (seen on a reload of the lists): close what changes them.
watch(canManage, (can) => {
    if (can) return;
    addOpen.value = false;
    confirming.value = undefined;
});

async function remove(entry: IntroOutro) {
    removing.value = entry.id;
    try {
        await api.removeIntroOutro({ id: entry.id });
        entries.value = entries.value.filter((e) => e.id !== entry.id);
    } catch (err) {
        // Removed elsewhere already: the list is just out of date.
        const code = ConnectError.from(err).code;
        if (code !== Code.NotFound) {
            toaster.create({
                title:
                    code === Code.PermissionDenied
                        ? t("roughCut.introOutro.adminsOnly")
                        : t("roughCut.introOutro.removeFailed"),
                type: "error",
            });
        }
        void load(); // also learns can_manage again
    } finally {
        removing.value = undefined;
        confirming.value = undefined;
    }
}

/** One choice in a list: None, an entry, or the chosen video when it is no
 * longer listed. */
type Option = {
    key: string;
    vxid: string;
    title: string;
    /** length · fps, or why it is shown */
    meta: string;
    entry?: IntroOutro;
};

/** A title cut after _ . - /, so a file name wraps between its parts
 * rather than mid-word. */
function breakable(title: string): string[] {
    return title.split(/(?<=[_.\-/])/);
}

function optionsOf(kind: Kind): Option[] {
    const out: Option[] = [
        {
            key: "none",
            vxid: "",
            title: t("roughCut.introOutro.none"),
            meta: "",
        },
    ];
    for (const entry of listOf(kind)) {
        out.push({
            key: entry.id,
            vxid: entry.VXID,
            title: entry.title || entry.VXID,
            meta: `${framesToDuration(entry.durationFrames, entry.frameRate)} · ${t("roughCut.editor.fps", { fps: entry.frameRate })}`,
            entry,
        });
    }
    const gone = unlisted(kind);
    if (gone) {
        out.push({
            key: "unlisted",
            vxid: gone.vxid,
            title: gone.title,
            meta: t("roughCut.introOutro.notListed"),
        });
    }
    return out;
}
</script>

<template>
    <div
        class="scrollbar-minimal -mx-1 flex min-h-0 grow flex-col overflow-y-auto px-1"
    >
        <p
            v-if="loadFailed && !entries.length"
            class="text-caption-1 text-semantic-warning mb-3 flex items-center gap-2"
        >
            {{ t("roughCut.introOutro.loadFailed") }}
            <DesignButton
                variant="tertiary"
                size="small"
                :label="t('roughCut.retry')"
                @click="load"
            />
        </p>
        <section
            v-for="kind in kinds"
            :key="kind"
            class="not-first:border-border-1 flex flex-col gap-1 not-first:mt-3 not-first:border-t not-first:pt-3"
        >
            <div class="flex items-center justify-between gap-2 pl-1">
                <h3
                    :id="`rce-${kind}-heading`"
                    class="text-caption-1 text-text-default font-medium tracking-wide uppercase"
                >
                    {{ t(`roughCut.introOutro.${kind}`) }}
                </h3>
                <DesignTooltip
                    v-if="canManage"
                    :content="t(`roughCut.introOutro.add.${kind}`)"
                >
                    <DesignButton
                        variant="tertiary"
                        size="small"
                        icon="tabler:plus"
                        :aria-label="t(`roughCut.introOutro.add.${kind}`)"
                        @click="openAdd(kind)"
                    />
                </DesignTooltip>
            </div>
            <div
                role="radiogroup"
                :aria-labelledby="`rce-${kind}-heading`"
                class="flex flex-col gap-1.5"
            >
                <div
                    v-for="opt in optionsOf(kind)"
                    :key="opt.key"
                    :data-io-row="opt.key"
                    class="group relative flex flex-wrap items-center rounded-lg border transition-colors has-[input:focus-visible]:outline-2 has-[input:focus-visible]:outline-[var(--color-focus-ring)]"
                    :class="
                        chosen(kind) === opt.vxid
                            ? 'bg-primary-contrast/15 border-primary-contrast/70'
                            : 'border-border-1 hover:bg-surface-indent'
                    "
                >
                    <!-- The box is the choice: a radio underneath (arrow
                         keys, screen readers), no circle drawn. The chosen
                         one has the accent border and a check. -->
                    <label
                        class="flex min-w-0 grow basis-0 items-center gap-2.5"
                        :class="[
                            opt.vxid ? 'p-1.5' : 'px-2.5 py-1.5',
                            disabled
                                ? 'cursor-not-allowed opacity-60'
                                : 'cursor-pointer',
                        ]"
                        @click="leaveAfterClick"
                    >
                        <input
                            type="radio"
                            class="sr-only"
                            :name="`rce-${kind}`"
                            :checked="chosen(kind) === opt.vxid"
                            :disabled="disabled"
                            @change="choose(kind, opt.vxid)"
                        />
                        <span v-if="opt.vxid" class="relative shrink-0">
                            <RoughCutThumbnail :vxid="opt.vxid" class="w-28" />
                            <span
                                v-if="chosen(kind) === opt.vxid"
                                aria-hidden="true"
                                class="bg-surface-raise text-primary-contrast absolute top-1 left-1 flex size-5 items-center justify-center rounded-full"
                            >
                                <Icon name="tabler:check" class="size-3.5" />
                            </span>
                        </span>
                        <Icon
                            v-else-if="chosen(kind) === opt.vxid"
                            name="tabler:check"
                            class="text-primary-contrast size-4 shrink-0"
                            aria-hidden="true"
                        />
                        <span class="flex min-w-0 grow flex-col gap-0.5">
                            <span
                                class="text-body-3 line-clamp-2 [overflow-wrap:anywhere]"
                                :class="
                                    opt.vxid || chosen(kind) === opt.vxid
                                        ? 'text-text-default'
                                        : 'text-text-muted'
                                "
                                :title="opt.vxid ? opt.title : undefined"
                            >
                                <template
                                    v-for="(part, i) in breakable(opt.title)"
                                    :key="i"
                                    >{{ part }}<wbr
                                /></template>
                            </span>
                            <span
                                v-if="opt.meta"
                                class="text-caption-2 tabular-nums"
                                :class="
                                    opt.entry
                                        ? 'text-text-hint'
                                        : 'text-semantic-warning'
                                "
                            >
                                {{ opt.meta }}
                            </span>
                        </span>
                    </label>
                    <DesignTooltip
                        v-if="opt.entry && canManage"
                        :content="t('roughCut.introOutro.removeHint')"
                    >
                        <!-- Over the box's corner, on its own background so
                             it can cover the title; it turns red on hover,
                             as removing is what it does. -->
                        <button
                            type="button"
                            class="text-text-hint hover:text-semantic-error aria-expanded:text-semantic-error ds-focus-ring bg-surface-raise absolute top-1 right-1 flex cursor-pointer rounded-md p-1 opacity-0 transition group-focus-within:opacity-100 group-hover:opacity-100 aria-expanded:opacity-100 [@media(hover:none)]:opacity-100"
                            :aria-label="
                                t('roughCut.introOutro.removeNamed', {
                                    title: opt.title,
                                })
                            "
                            :aria-expanded="confirming === opt.key"
                            @click="
                                confirming =
                                    confirming === opt.key ? undefined : opt.key
                            "
                        >
                            <Icon name="tabler:trash" class="size-4" />
                        </button>
                    </DesignTooltip>
                    <div
                        v-if="opt.entry && canManage && confirming === opt.key"
                        class="border-border-1 mx-2 mb-2 flex basis-full flex-col gap-2 border-t pt-2"
                    >
                        <span class="text-caption-1 text-text-muted">
                            {{ t("roughCut.introOutro.removeConfirm") }}
                        </span>
                        <div class="flex justify-end gap-2">
                            <DesignButton
                                variant="tertiary"
                                size="small"
                                :label="t('roughCut.introOutro.keep')"
                                @click="confirming = undefined"
                            />
                            <DesignButton
                                variant="secondary"
                                intent="danger"
                                size="small"
                                :label="t('roughCut.introOutro.remove')"
                                :loading="removing === opt.key"
                                @click="remove(opt.entry)"
                            />
                        </div>
                    </div>
                </div>
                <p
                    v-if="!loading && !loadFailed && !listOf(kind).length"
                    class="text-caption-1 text-text-hint px-2 pt-1"
                >
                    {{
                        canManage
                            ? t(`roughCut.introOutro.empty.${kind}`)
                            : t(`roughCut.introOutro.emptyAskAdmin.${kind}`)
                    }}
                </p>
            </div>
        </section>

        <DesignDialog
            v-model:open="addOpen"
            :title="t(`roughCut.introOutro.add.${addKind}`)"
            :description="t('roughCut.introOutro.addHint')"
        >
            <template #default="{ initialFocus }">
                <RoughCutAssetSearch :initial-focus="initialFocus">
                    <template #actions="{ asset, usable }">
                        <!-- One Add: to the list whose "+" opened this. -->
                        <div class="flex items-center justify-end gap-3">
                            <span
                                v-if="listed(addKind, asset.VXID)"
                                class="text-caption-1 text-text-hint"
                            >
                                {{ t(`roughCut.introOutro.inList.${addKind}`) }}
                            </span>
                            <DesignButton
                                :label="t('roughCut.introOutro.addShort')"
                                :disabled="
                                    !usable || listed(addKind, asset.VXID)
                                "
                                :loading="!!adding"
                                @click="add(addKind, asset)"
                            />
                        </div>
                    </template>
                </RoughCutAssetSearch>
            </template>
        </DesignDialog>
    </div>
</template>
