import { describe, expect, it, beforeEach, vi } from "vitest";
import { computed } from "vue";
import { mockNuxtImport, mountSuspended } from "@nuxt/test-utils/runtime";
import ContributorInput, {
    type Contributor,
} from "~/components/editorial/ContributorInput.vue";
import type { MemberSuggestions } from "~/composables/useMemberSuggestions";

const perms = vi.hoisted(() => ({ members: true }));

mockNuxtImport("usePermissions", () => () => ({
    canLookUpMembers: computed(() => perms.members),
}));
mockNuxtImport("useAPI", () => () => ({
    searchMembers: async () => ({ members: [] }),
}));

const OLA = {
    memberUid: "00000000-0000-4000-8000-000000090001",
    displayName: "Ola Johan Nordmann",
    age: 34,
    church: "Oslo",
};

function portal() {
    let el = document.getElementById("teleports");
    if (!el) {
        el = document.createElement("div");
        el.id = "teleports";
        document.body.appendChild(el);
    }
    return el;
}

function mountInput(model: Contributor[], suggestions: MemberSuggestions) {
    return mountSuspended(ContributorInput, {
        props: {
            sessionId: "s1",
            modelValue: model,
            "onUpdate:modelValue": (v: Contributor[]) => {
                model.splice(0, model.length, ...v);
            },
        },
        global: { provide: { [memberSuggestionsKey as symbol]: suggestions } },
        attachTo: document.body,
    });
}

describe("ContributorInput member suggestions", () => {
    beforeEach(() => {
        portal().innerHTML = "";
        perms.members = true;
    });

    const fake = (): MemberSuggestions & { dismissed: string[] } => {
        const dismissed: string[] = [];
        return {
            dismissed,
            get: (name) =>
                name === "Ola J. Nordmann" && !dismissed.includes(name)
                    ? [OLA as never]
                    : [],
            dismiss: (name) => dismissed.push(name),
        };
    };

    it("offers a likely person on an unlinked chip and links it in place", async () => {
        const model: Contributor[] = [
            { name: "Kari", memberUid: "" },
            { name: "Ola J. Nordmann", memberUid: "" },
            { name: "Per", memberUid: "" },
        ];
        const w = await mountInput(model, fake());
        const buttons = w.findAll('button[aria-label*="Ola J. Nordmann"]');
        // the suggestion trigger; the other is the remove button
        const trigger = buttons.find(
            (b) => !b.attributes("aria-label")!.startsWith("Remove"),
        );
        expect(trigger).toBeDefined();
        // the popover is placed by its trigger, which it finds by id
        expect(trigger!.attributes("id")).toMatch(/^popover:.*:trigger$/);

        await trigger!.trigger("click");
        await nextTick();
        const pick = [...portal().querySelectorAll("button")].find((b) =>
            b.textContent?.includes("Ola Johan Nordmann"),
        );
        expect(pick).toBeDefined();
        pick!.click();
        await nextTick();

        expect(model.map((c) => c.name)).toEqual([
            "Kari",
            "Ola Johan Nordmann",
            "Per",
        ]);
        expect(model[1]).toMatchObject({
            memberUid: OLA.memberUid,
            age: 34,
            church: "Oslo",
        });
        expect(w.emitted("change")).toHaveLength(1);
    });

    it("keeps the name unlinked when dismissed", async () => {
        const model: Contributor[] = [
            { name: "Ola J. Nordmann", memberUid: "" },
        ];
        const s = fake();
        const w = await mountInput(model, s);
        await w
            .findAll("button")
            .find((b) => b.attributes("aria-label")?.startsWith("Link"))!
            .trigger("click");
        await nextTick();
        const keep = [...portal().querySelectorAll("button")].find((b) =>
            b.textContent?.includes("keep the name unlinked"),
        );
        keep!.click();
        await nextTick();

        expect(s.dismissed).toEqual(["Ola J. Nordmann"]);
        expect(model[0]!.memberUid).toBe("");
    });

    it("offers nothing without the members permission", async () => {
        perms.members = false;
        const w = await mountInput(
            [{ name: "Ola J. Nordmann", memberUid: "" }],
            fake(),
        );
        expect(
            w
                .findAll("button")
                .filter((b) => b.attributes("aria-label")?.startsWith("Link")),
        ).toHaveLength(0);
    });
});
