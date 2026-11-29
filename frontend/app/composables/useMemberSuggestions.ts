// Likely BCC Members people for contributor names linked to no one, such as
// speakers Playout sent without a member uid. Nothing is linked from here: a
// chip offers the people and an editor picks. The editor page provides them;
// each ContributorInput injects them.
import type { InjectionKey, Ref } from "vue";
import type { Member } from "~~/src/gen/api/v1/api_pb";

export interface MemberSuggestions {
    // best first; empty when there are none or they were dismissed
    get(name: string): Member[];
    // "keep the name unlinked": not suggested again in this session
    dismiss(name: string): void;
}

export const memberSuggestionsKey: InjectionKey<MemberSuggestions> =
    Symbol("memberSuggestions");

// names are compared ignoring case and spacing, as the server does
function nameKey(name: string): string {
    return name.trim().toLowerCase().split(/\s+/).join(" ");
}

function storage(): Storage | undefined {
    try {
        return window.localStorage;
    } catch {
        return undefined;
    }
}

const dismissedKey = (sessionId: string) =>
    `editorial-dismissed-suggestions:${sessionId}`;

function readDismissed(sessionId: string): string[] {
    try {
        const v = JSON.parse(
            storage()?.getItem(dismissedKey(sessionId)) ?? "[]",
        );
        return Array.isArray(v)
            ? v.filter((x): x is string => typeof x === "string")
            : [];
    } catch {
        return [];
    }
}

// Asks once per name for those in names (unlinked contributor names) as they
// appear, and provides the answers.
export function provideMemberSuggestions(
    sessionId: Ref<string>,
    names: Ref<string[]>,
): MemberSuggestions {
    const api = useAPI();
    const { canLookUpMembers } = usePermissions();

    const found = shallowRef(new Map<string, Member[]>());
    const dismissed = shallowRef(new Set<string>());
    const asked = new Set<string>();

    watch(
        sessionId,
        (id) => {
            dismissed.value = new Set(readDismissed(id));
        },
        { immediate: true },
    );

    async function askNew() {
        if (!canLookUpMembers.value) return;
        const ask: string[] = [];
        for (const name of names.value) {
            const key = nameKey(name);
            if (key && !asked.has(key)) {
                asked.add(key);
                ask.push(name);
            }
        }
        if (!ask.length) return;
        try {
            const res = await api.suggestMembers({
                names: ask,
                sessionId: sessionId.value,
            });
            if (!res.suggestions.length) return;
            const next = new Map(found.value);
            for (const s of res.suggestions)
                next.set(nameKey(s.name), s.members);
            found.value = next;
        } catch {
            // asked again on the next change of names
            for (const name of ask) asked.delete(nameKey(name));
        }
    }

    // a sorted list, so a reorder or an unrelated edit doesn't ask again
    const namesKey = computed(() =>
        [...new Set(names.value)].sort().join("\n"),
    );
    watchDebounced([namesKey, canLookUpMembers], askNew, {
        debounce: 300,
        immediate: true,
    });

    const suggestions: MemberSuggestions = {
        get(name) {
            const key = nameKey(name);
            if (dismissed.value.has(key)) return [];
            return found.value.get(key) ?? [];
        },
        dismiss(name) {
            const next = new Set(dismissed.value);
            next.add(nameKey(name));
            dismissed.value = next;
            try {
                storage()?.setItem(
                    dismissedKey(sessionId.value),
                    JSON.stringify([...next]),
                );
            } catch {
                // kept for this page only
            }
        },
    };
    provide(memberSuggestionsKey, suggestions);
    return suggestions;
}
