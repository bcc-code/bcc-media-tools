import { afterEach, describe, expect, it } from "vitest";
import {
    isInDialog,
    isTypingTarget,
    shortcutTarget,
} from "~/composables/useVideoKeyboardControls";

/** The keydown event as it arrives with focus on el. */
function keyOn(el: HTMLElement, key = " "): KeyboardEvent {
    if (!el.isConnected) document.body.appendChild(el);
    let got: KeyboardEvent | undefined;
    el.addEventListener("keydown", (e) => (got = e), { once: true });
    el.dispatchEvent(new KeyboardEvent("keydown", { key, bubbles: true }));
    return got!;
}

function input(type: string): HTMLInputElement {
    const el = document.createElement("input");
    el.type = type;
    return el;
}

/** el inside a fresh element with the given attributes. */
function inside(attrs: Record<string, string>, el: HTMLElement): HTMLElement {
    const wrap = document.createElement("div");
    for (const [k, v] of Object.entries(attrs)) wrap.setAttribute(k, v);
    wrap.appendChild(el);
    document.body.appendChild(wrap);
    return el;
}

afterEach(() => {
    document.body.innerHTML = "";
});

describe("isTypingTarget", () => {
    it("is true where text is typed", () => {
        for (const type of ["text", "search", "number", "email", "url"])
            expect(isTypingTarget(keyOn(input(type))), type).toBe(true);
        expect(isTypingTarget(keyOn(document.createElement("textarea")))).toBe(
            true,
        );
        expect(isTypingTarget(keyOn(document.createElement("select")))).toBe(
            true,
        );
        const editable = document.createElement("div");
        editable.contentEditable = "true";
        // happy-dom/jsdom may not compute isContentEditable from the attribute.
        Object.defineProperty(editable, "isContentEditable", { value: true });
        expect(isTypingTarget(keyOn(editable))).toBe(true);
    });

    it("is false for inputs that take no text", () => {
        // The checkbox is the hidden input behind DesignCheckbox and
        // DesignSwitch: a click on the label focuses it.
        for (const type of ["checkbox", "radio", "button", "range"])
            expect(isTypingTarget(keyOn(input(type))), type).toBe(false);
    });

    it("is false elsewhere", () => {
        expect(isTypingTarget(keyOn(document.createElement("button")))).toBe(
            false,
        );
        expect(isTypingTarget(keyOn(document.createElement("div")))).toBe(
            false,
        );
    });
});

describe("isInDialog", () => {
    it("is true inside a dialog or alert dialog", () => {
        const b = document.createElement("button");
        expect(isInDialog(keyOn(inside({ role: "dialog" }, b)))).toBe(true);
        const c = document.createElement("button");
        expect(isInDialog(keyOn(inside({ role: "alertdialog" }, c)))).toBe(
            true,
        );
    });

    it("is false outside one", () => {
        expect(isInDialog(keyOn(document.createElement("button")))).toBe(false);
    });
});

describe("shortcutTarget", () => {
    it("lets shortcuts act after a checkbox or switch was clicked", () => {
        expect(shortcutTarget(keyOn(input("checkbox"), "z"))).toBe("page");
    });

    it("ignores keys typed in a field, a dialog or an open select", () => {
        expect(shortcutTarget(keyOn(input("text"), "s"))).toBe("ignore");
        expect(
            shortcutTarget(
                keyOn(inside({ role: "dialog" }, input("checkbox")), "s"),
            ),
        ).toBe("ignore");
        expect(
            shortcutTarget(
                keyOn(
                    inside(
                        { "data-scope": "select" },
                        document.createElement("div"),
                    ),
                    "a",
                ),
            ),
        ).toBe("ignore");
    });

    it("leaves the arrows to sliders, radios and panel dividers", () => {
        expect(shortcutTarget(keyOn(input("radio"), "ArrowLeft"))).toBe(
            "control",
        );
        for (const role of ["slider", "radiogroup", "separator"]) {
            const el = document.createElement("div");
            el.setAttribute("role", role);
            expect(shortcutTarget(keyOn(el, "ArrowLeft")), role).toBe(
                "control",
            );
        }
    });

    it("is the page anywhere else", () => {
        expect(shortcutTarget(keyOn(document.createElement("button")))).toBe(
            "page",
        );
    });
});
