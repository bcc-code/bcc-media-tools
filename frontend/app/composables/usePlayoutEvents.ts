import type { PlayoutEvent } from "~~/src/gen/api/v1/api_pb";

// Playout's events, read once on first use. load resolves whether they are
// there; the caller says what a failure means for it.
export function usePlayoutEvents() {
    const api = useAPI();
    const events = ref<PlayoutEvent[]>([]);
    const loading = ref(false);
    let loaded = false;

    async function load(): Promise<boolean> {
        if (loaded) return true;
        loading.value = true;
        try {
            events.value = (await api.listPlayoutEvents({})).events;
            loaded = true;
        } catch {
            // not loaded: the next call tries again
        } finally {
            loading.value = false;
        }
        return loaded;
    }

    return { events, loading, load };
}
