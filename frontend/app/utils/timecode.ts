// "HH:MM:SS", or "HH:MM:SS.mmm" with withMs. Rounded to the millisecond
// first, so a time never reads ".1000".
export function formatTimecode(ms: number, withMs = false): string {
    const clamped = Math.max(0, Math.round(ms));
    const total = Math.floor(clamped / 1000);
    const pad = (n: number) => String(n).padStart(2, "0");
    const out = `${pad(Math.floor(total / 3600))}:${pad(Math.floor((total % 3600) / 60))}:${pad(total % 60)}`;
    return withMs ? `${out}.${String(clamped % 1000).padStart(3, "0")}` : out;
}

// Parses "HH:MM:SS(.mmm)", "MM:SS" or "SS" into milliseconds; invalid → 0.
export function parseTimecode(tc: string): number {
    const parts = tc
        .trim()
        .split(":")
        .map((p) => Number(p));
    if (parts.some((n) => Number.isNaN(n))) return 0;
    let seconds = 0;
    for (const p of parts) seconds = seconds * 60 + p;
    return Math.max(0, Math.round(seconds * 1000));
}
