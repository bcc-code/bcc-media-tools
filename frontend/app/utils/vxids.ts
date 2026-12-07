// A resolved asset shown in the bulk-export list: a VX-id and its title.
export interface AssetRef {
    vxId: string;
    title: string;
    // false when the backend could not resolve the id (unknown / inaccessible)
    found?: boolean;
}

// Matches Vidispine item ids, e.g. "VX-123456". Mirrors the validation regex
// used elsewhere (/^VX-[a-zA-Z0-9]+$/). Not inside a longer word ("devx-tools"
// has no VXID); after "_" or "/" is fine, as in file names and links.
const VXID_RE = /(?<![A-Za-z0-9])VX-[A-Za-z0-9]+/g;

// extractVXIDs pulls every VX-id out of arbitrary pasted text, deduplicated and
// in first-seen order.
export function extractVXIDs(text: string): string[] {
    return [...new Set(text.match(VXID_RE) ?? [])];
}

// firstVXID is the first VX-id in pasted text, also written "vx-123" or
// inside a Vault link, with the "VX-" in capitals as Mediabanken writes it;
// "" when there is none.
export function firstVXID(text: string): string {
    const m = text.match(new RegExp(VXID_RE.source, "i"));
    return m ? "VX-" + m[0].slice(3) : "";
}
