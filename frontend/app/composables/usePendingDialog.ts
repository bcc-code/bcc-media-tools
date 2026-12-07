/**
 * A dialog that asks about one thing at a time: open while `pending` holds
 * it; closing the dialog (Escape, Cancel) drops it, and `take` returns it
 * and closes.
 */
export function usePendingDialog<T>() {
    const pending = shallowRef<T>();
    const open = computed({
        get: () => pending.value !== undefined,
        set: (isOpen: boolean) => {
            if (!isOpen) pending.value = undefined;
        },
    });
    function take(): T | undefined {
        const p = pending.value;
        pending.value = undefined;
        return p;
    }
    return { pending, open, take };
}
