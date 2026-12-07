import { timestampDate } from "@bufbuild/protobuf/wkt";
import type { Timestamp } from "@bufbuild/protobuf/wkt";

export function timestampToDate(ts: Timestamp | undefined) {
    if (!ts) return;
    return new Date(Number(ts.seconds) * 1000 + Math.round(ts.nanos / 1e6));
}

const osloDateTime = new Intl.DateTimeFormat("en-GB", {
    timeZone: "Europe/Oslo",
    dateStyle: "medium",
    timeStyle: "short",
});

/** "30 Nov 2026, 10:09", in Oslo time; "" for none. */
export function formatDateTime(ts?: Timestamp): string {
    return ts ? osloDateTime.format(timestampDate(ts)) : "";
}
