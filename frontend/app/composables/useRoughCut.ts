// The clips of a rough cut while it is edited: undo/redo and saving.
//
// Every edit replaces the list of clips (see utils/roughCutTimeline.ts) or
// the intro or outro, so undo keeps what each edit replaced. Edits are
// saved to the draft quietly, shortly after the last one (SaveRoughCut with
// the version last saved).
//
// Several tabs (or people) may have the draft open; the page passes drafts
// saved elsewhere to receive(). A tab with nothing unsaved takes them (once
// its own save is through and no drag is on, see hold); a tab with unsaved
// edits saves over them, so the last save wins
// (docs/rough-cut-editor-plan.md, decision 18).
import { Code, ConnectError } from "@connectrpc/connect";
import type { RoughCut, RoughCutSegment } from "~~/src/gen/api/v1/api_pb";

/** "failed": the last save didn't go through (try again); "stale": the
 * draft was saved elsewhere since it was loaded and this tab hasn't heard
 * of it (no live stream), so nothing more is saved. */
export type RoughCutSaveError = "" | "failed" | "stale";

/** What one undo step restores. */
type Snapshot = {
    segments: RoughCutSegment[];
    intro: string;
    outro: string;
};

export type UseRoughCutOptions = {
    api?: Pick<ReturnType<typeof useAPI>, "saveRoughCut">;
    debounceMs?: number;
    historyLimit?: number;
    /** called when a draft saved elsewhere replaces what this tab shows */
    onTake?: (draft: RoughCut) => void;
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
    /** the newest version saved elsewhere that this tab has heard of */
    let latest = 0n;
    /** the newest draft saved elsewhere, not taken yet (this tab was saving,
     * had unsaved edits, or was held) */
    let pending: RoughCut | undefined;
    /** a drag is on in the timeline: it holds clip indexes, so the clips
     * must not change under it */
    let held = false;
    const title = ref("");
    const introVxid = ref("");
    const outroVxid = ref("");

    const past = shallowRef<Snapshot[]>([]);
    const future = shallowRef<Snapshot[]>([]);
    const canUndo = computed(() => past.value.length > 0);
    const canRedo = computed(() => future.value.length > 0);

    /** edits not saved yet */
    const dirty = ref(false);
    const saving = ref(false);
    const saveError = ref<RoughCutSaveError>("");
    let timer: ReturnType<typeof setTimeout> | undefined;
    /** the save request on its way, if any (settles, never rejects) */
    let inflight: Promise<unknown> | undefined;

    /** Starts editing a draft as loaded: no history, nothing to save. */
    function reset(draft: RoughCut) {
        load(draft);
        selected.value = -1;
    }

    function load(draft: RoughCut) {
        clearTimeout(timer);
        timer = undefined;
        draftId = draft.id;
        segments.value = [...draft.segments];
        version.value = draft.version;
        latest = draft.version;
        title.value = draft.title;
        introVxid.value = draft.introVxid;
        outroVxid.value = draft.outroVxid;
        pending = undefined;
        past.value = [];
        future.value = [];
        dirty.value = false;
        saveError.value = "";
    }

    function keepSelection(index = selected.value) {
        selected.value = Math.min(index, segments.value.length - 1);
    }

    function snapshot(): Snapshot {
        return {
            segments: segments.value,
            intro: introVxid.value,
            outro: outroVxid.value,
        };
    }

    function restore(s: Snapshot) {
        segments.value = s.segments;
        introVxid.value = s.intro;
        outroVxid.value = s.outro;
    }

    /** Remembers the cut as it is now, before an edit (one undo step). */
    function remember() {
        past.value = [...past.value, snapshot()].slice(-historyLimit);
        future.value = [];
    }

    /**
     * Makes `next` the clips, as one undo step, and selects `select` (by
     * default the selection stays, within the new list). Nothing happens when
     * next is the current list (an edit that changed nothing).
     */
    function apply(next: RoughCutSegment[], select?: number): boolean {
        if (next === segments.value) return false;
        remember();
        segments.value = next;
        keepSelection(select);
        changed();
        return true;
    }

    /** Chooses the intro (a VXID, "" for none), as one undo step. */
    function setIntro(vxid: string): boolean {
        if (vxid === introVxid.value) return false;
        remember();
        introVxid.value = vxid;
        changed();
        return true;
    }

    /** Chooses the outro (a VXID, "" for none), as one undo step. */
    function setOutro(vxid: string): boolean {
        if (vxid === outroVxid.value) return false;
        remember();
        outroVxid.value = vxid;
        changed();
        return true;
    }

    function undo(): boolean {
        const prev = past.value.at(-1);
        if (!prev) return false;
        past.value = past.value.slice(0, -1);
        future.value = [...future.value, snapshot()];
        restore(prev);
        keepSelection();
        changed();
        return true;
    }

    function redo(): boolean {
        const next = future.value.at(-1);
        if (!next) return false;
        future.value = future.value.slice(0, -1);
        past.value = [...past.value, snapshot()];
        restore(next);
        keepSelection();
        changed();
        return true;
    }

    /** Renames the draft; saved like an edit, but not an undo step. */
    function setTitle(next: string) {
        const t = next.trim();
        if (t === title.value) return;
        title.value = t;
        changed();
    }

    function changed() {
        dirty.value = true;
        if (saveError.value === "stale") return;
        clearTimeout(timer);
        timer = setTimeout(() => void save(), debounceMs);
    }

    /**
     * A draft saved elsewhere (another tab, or someone else), from the live
     * stream. With nothing unsaved here it replaces what this tab shows,
     * history included (undo must not quietly revert someone else's work);
     * the selection stays where it is. While this tab's own save is on its
     * way, or a drag is on, it waits (see takePending). With unsaved edits,
     * those are saved over it: the last save wins. A draft this tab already
     * has (its own save coming back) changes nothing. Returns whether it was
     * taken now.
     */
    function receive(remote: RoughCut): boolean {
        if (remote.id !== draftId || remote.version <= version.value)
            return false;
        if (remote.version > latest) latest = remote.version;
        if (!pending || remote.version > pending.version) pending = remote;
        // Refused as stale before this tab heard of the other save: now it
        // knows the version to save over.
        if (saveError.value === "stale") {
            saveError.value = "";
            void save();
            return false;
        }
        return takePending();
    }

    /** Takes the draft saved elsewhere, if there is one newer than what this
     * tab has and nothing here is unsaved, being saved or held. */
    function takePending(): boolean {
        const remote = pending;
        if (!remote || dirty.value || saving.value || held) return false;
        pending = undefined;
        // This tab saved over it meanwhile.
        if (remote.version <= version.value) return false;
        load(remote);
        keepSelection();
        options.onTake?.(remote);
        return true;
    }

    /** While held (a drag in the timeline), drafts saved elsewhere wait;
     * releasing takes the newest. */
    function hold(on: boolean) {
        held = on;
        if (!on) takePending();
    }

    /** Saves now if there are unsaved edits; a save already running is
     * followed by another one for the edits made meanwhile. */
    async function save(): Promise<void> {
        clearTimeout(timer);
        timer = undefined;
        if (!dirty.value || saving.value || saveError.value === "stale") return;
        saving.value = true;
        dirty.value = false;
        // Over the newest version heard of, so this save wins over one made
        // elsewhere meanwhile.
        const sent = latest > version.value ? latest : version.value;
        const req = api.saveRoughCut({
            id: draftId,
            version: sent,
            title: title.value,
            introVxid: introVxid.value,
            outroVxid: outroVxid.value,
            segments: segments.value,
        });
        inflight = req.catch(() => undefined);
        try {
            const res = await req;
            version.value = res.version;
            saveError.value = "";
        } catch (err) {
            dirty.value = true;
            const aborted = ConnectError.from(err).code === Code.Aborted;
            // Saved elsewhere while this save was on its way: try again over
            // that version (the loop below). Otherwise there's a save this
            // tab hasn't heard of.
            if (aborted && latest > sent) saveError.value = "";
            else saveError.value = aborted ? "stale" : "failed";
        } finally {
            saving.value = false;
            inflight = undefined;
        }
        if (dirty.value && saveError.value === "") await save();
        else takePending();
    }

    /**
     * Saves everything now and waits until it is saved (a save on its way,
     * and the edits made meanwhile, included); a failed save is tried again.
     * Returns whether the draft is saved: version is then the one to save
     * to Mediabanken with.
     */
    async function flush(): Promise<boolean> {
        while (inflight) await inflight;
        if (saveError.value === "failed") saveError.value = "";
        await save();
        while (inflight) await inflight;
        return !dirty.value && saveError.value === "";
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
        receive,
        hold,
        /** the clips; change them with apply, undo and redo */
        segments: computed(() => segments.value),
        selected,
        version: readonly(version),
        title: readonly(title),
        setTitle,
        /** "" for none; change them with setIntro / setOutro */
        introVxid: readonly(introVxid),
        outroVxid: readonly(outroVxid),
        setIntro,
        setOutro,
        apply,
        undo,
        redo,
        canUndo,
        canRedo,
        dirty: readonly(dirty),
        saving: readonly(saving),
        saveError: readonly(saveError),
        save,
        flush,
        retry,
    };
}
