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
    // An input that takes no text (a radio, or the hidden checkbox behind
    // DesignCheckbox and DesignSwitch, focused by a click on its label):
    // shortcuts still work while it has focus. A radio's arrows are left to
    // it, see shortcutTarget.
    if (target instanceof HTMLInputElement)
        return !NO_TEXT_INPUTS.has(target.type);
    return ["TEXTAREA", "SELECT"].includes(target.tagName);
}

const NO_TEXT_INPUTS = new Set([
    "radio",
    "checkbox",
    "button",
    "submit",
    "reset",
    "range",
    "color",
    "file",
    "image",
]);

/** The key was pressed inside a dialog (focus is trapped there while it is
 * open), so the page behind it must not act on it. */
export function isInDialog(event: KeyboardEvent): boolean {
    const target = event.target;
    return (
        target instanceof Element &&
        !!target.closest("[role=dialog],[role=alertdialog]")
    );
}

/**
 * Where a key press is aimed, for the editors' keyboard shortcuts:
 * - "ignore": text being typed, a dialog, or an open list (a select's
 *   options, which take letters, Space and the arrows): no shortcut acts;
 * - "control": a slider, radio group or panel divider, which use the arrow
 *   keys themselves: other shortcuts still act;
 * - "page": anywhere else.
 * Modifier keys are left to each shortcut (some use Alt, ⌘ or Ctrl).
 */
export function shortcutTarget(
    event: KeyboardEvent,
): "ignore" | "control" | "page" {
    if (isTypingTarget(event) || isInDialog(event)) return "ignore";
    const el = event.target;
    if (!(el instanceof HTMLElement)) return "page";
    if (el.closest("[data-scope=select]")) return "ignore";
    if (
        el.closest(
            // A panel divider (RoughCutPanels) moves with the arrows.
            "[role=slider],[role=radio],[role=radiogroup],input[type=radio],[role=separator]",
        )
    ) {
        return "control";
    }
    return "page";
}

/** Alt, Ctrl or ⌘ is held: the browser's or the system's shortcut. */
export function hasModifier(event: KeyboardEvent): boolean {
    return event.altKey || event.ctrlKey || event.metaKey;
}

function onVideoKey(
    keys: string | string[],
    handler: (() => void) | undefined,
) {
    if (!handler) return;
    onKeyStroke(keys, (event) => {
        if (shortcutTarget(event) === "ignore") return;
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
