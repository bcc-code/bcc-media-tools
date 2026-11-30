// The clips of a rough cut while it is edited: undo/redo and saving.
//
// Every edit replaces the list of clips (see utils/roughCutTimeline.ts), so
// undo keeps the lists edits replaced. Edits are saved to the draft quietly,
// shortly after the last one (SaveRoughCut with the version last saved). The
// saved indicator, presence and stale-draft handling beyond a banner come
// with the Drafts ticket (docs/rough-cut-editor-plan.md §5).
import { Code, ConnectError } from "@connectrpc/connect";
import type { RoughCut, RoughCutSegment } from "~~/src/gen/api/v1/api_pb";

/** "failed": the last save didn't go through (try again); "stale": the
 * draft was saved elsewhere since it was loaded, so nothing more is saved. */
export type RoughCutSaveError = "" | "failed" | "stale";

export type UseRoughCutOptions = {
    api?: Pick<ReturnType<typeof useAPI>, "saveRoughCut">;
    debounceMs?: number;
    historyLimit?: number;
};

export function useRoughCut(options: UseRoughCutOptions = {}) {
    const api = options.api ?? useAPI();
    const debounceMs = options.debounceMs ?? 800;
    const historyLimit = options.historyLimit ?? 100;

    let draftId = "";
    const segments = shallowRef<RoughCutSegment[]>([]);
    /** index of the selected clip; -1 for none */
    const selected = ref(-1);
    const version = ref(0n);
    const title = ref("");
    const introVxid = ref("");
    const outroVxid = ref("");

    const past = shallowRef<RoughCutSegment[][]>([]);
    const future = shallowRef<RoughCutSegment[][]>([]);
    const canUndo = computed(() => past.value.length > 0);
    const canRedo = computed(() => future.value.length > 0);

    /** edits not saved yet */
    const dirty = ref(false);
    const saving = ref(false);
    const saveError = ref<RoughCutSaveError>("");
    let timer: ReturnType<typeof setTimeout> | undefined;

    /** Starts editing a draft as loaded: no history, nothing to save. */
    function reset(draft: RoughCut) {
        clearTimeout(timer);
        timer = undefined;
        draftId = draft.id;
        segments.value = [...draft.segments];
        version.value = draft.version;
        title.value = draft.title;
        introVxid.value = draft.introVxid;
        outroVxid.value = draft.outroVxid;
        selected.value = -1;
        past.value = [];
        future.value = [];
        dirty.value = false;
        saveError.value = "";
    }

    function keepSelection(index = selected.value) {
        selected.value = Math.min(index, segments.value.length - 1);
    }

    /**
     * Makes `next` the clips, as one undo step, and selects `select` (by
     * default the selection stays, within the new list). Nothing happens when
     * next is the current list (an edit that changed nothing).
     */
    function apply(next: RoughCutSegment[], select?: number): boolean {
        if (next === segments.value) return false;
        past.value = [...past.value, segments.value].slice(-historyLimit);
        future.value = [];
        segments.value = next;
        keepSelection(select);
        changed();
        return true;
    }

    function undo(): boolean {
        const prev = past.value.at(-1);
        if (!prev) return false;
        past.value = past.value.slice(0, -1);
        future.value = [...future.value, segments.value];
        segments.value = prev;
        keepSelection();
        changed();
        return true;
    }

    function redo(): boolean {
        const next = future.value.at(-1);
        if (!next) return false;
        future.value = future.value.slice(0, -1);
        past.value = [...past.value, segments.value];
        segments.value = next;
        keepSelection();
        changed();
        return true;
    }

    function changed() {
        dirty.value = true;
        if (saveError.value === "stale") return;
        clearTimeout(timer);
        timer = setTimeout(() => void save(), debounceMs);
    }

    /** Saves now if there are unsaved edits; a save already running is
     * followed by another one for the edits made meanwhile. */
    async function save(): Promise<void> {
        clearTimeout(timer);
        timer = undefined;
        if (!dirty.value || saving.value || saveError.value === "stale") return;
        saving.value = true;
        dirty.value = false;
        try {
            const res = await api.saveRoughCut({
                id: draftId,
                version: version.value,
                title: title.value,
                introVxid: introVxid.value,
                outroVxid: outroVxid.value,
                segments: segments.value,
            });
            version.value = res.version;
            saveError.value = "";
        } catch (err) {
            dirty.value = true;
            saveError.value =
                ConnectError.from(err).code === Code.Aborted
                    ? "stale"
                    : "failed";
        } finally {
            saving.value = false;
        }
        if (dirty.value && saveError.value === "") await save();
    }

    /** Tries a failed save again. */
    function retry() {
        if (saveError.value !== "failed") return;
        saveError.value = "";
        void save();
    }

    // Leaving with edits not saved yet: save what we can, and let the
    // browser ask before closing the tab.
    if (getCurrentScope()) {
        onScopeDispose(() => void save());
        useEventListener(
            typeof window === "undefined" ? undefined : window,
            "beforeunload",
            (e: BeforeUnloadEvent) => {
                if (dirty.value || saving.value) e.preventDefault();
            },
        );
    }

    return {
        reset,
        /** the clips; change them with apply, undo and redo */
        segments: computed(() => segments.value),
        selected,
        version: readonly(version),
        title,
        introVxid,
        outroVxid,
        apply,
        undo,
        redo,
        canUndo,
        canRedo,
        dirty: readonly(dirty),
        saving: readonly(saving),
        saveError: readonly(saveError),
        save,
        retry,
    };
}
