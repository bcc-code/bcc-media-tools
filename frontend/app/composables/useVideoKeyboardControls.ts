interface Options {
    togglePlay: () => void;
    forward: () => void;
    backward: () => void;
    setStartPoint?: () => void;
    setEndPoint?: () => void;
    addClip?: () => void;
}

/**
 * Modifier keys as shortcut labels show them: "⌘" and "⌥" on Apple
 * devices, "Ctrl+" and "Alt+" elsewhere (e.g. `Undo (${mod}Z)`).
 */
export function useModifierLabels() {
    const apple = computed(
        () => import.meta.client && /Mac|iPhone|iPad/.test(navigator.platform),
    );
    return {
        mod: computed(() => (apple.value ? "⌘" : "Ctrl+")),
        alt: computed(() => (apple.value ? "⌥" : "Alt+")),
    };
}

/**
 * Whether the keystroke was aimed at somewhere text is being typed.
 *
 * Every shortcut here is a bare letter or space, so without this a space in the
 * transcript search box plays the video and an "o" sets the out point.
 */
export function isTypingTarget(event: KeyboardEvent): boolean {
    const target = event.target;
    if (!(target instanceof HTMLElement)) return false;
    if (target.isContentEditable) return true;
    // A radio button takes no text: shortcuts still work while it has focus
    // (its arrows are left to it, see RoughCutPlayer).
    if (target instanceof HTMLInputElement && target.type === "radio")
        return false;
    return ["INPUT", "TEXTAREA", "SELECT"].includes(target.tagName);
}

/** The key was pressed inside a dialog (focus is trapped there while it is
 * open), so the page behind it must not act on it. */
export function isInDialog(event: KeyboardEvent): boolean {
    const target = event.target;
    return (
        target instanceof Element &&
        !!target.closest("[role=dialog],[role=alertdialog]")
    );
}

function onVideoKey(
    keys: string | string[],
    handler: (() => void) | undefined,
) {
    if (!handler) return;
    onKeyStroke(keys, (event) => {
        if (isTypingTarget(event) || isInDialog(event)) return;
        handler();
    });
}

export function useVideoKeyboardControls(options: Options) {
    onVideoKey(" ", options.togglePlay);
    onVideoKey("ArrowRight", options.forward);
    onVideoKey("ArrowLeft", options.backward);
    onVideoKey(["i", "I"], options.setStartPoint);
    onVideoKey(["o", "O"], options.setEndPoint);
    onVideoKey(["a", "A"], options.addClip);
}
