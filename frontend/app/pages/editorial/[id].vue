<script setup lang="ts">
import type {
    EditorialApproval,
    EditorialSession,
    EditorialMarker,
    EditorialPresence,
    PlayoutEvent,
    GetRecordingWindowResponse,
} from "~~/src/gen/api/v1/api_pb";
import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError } from "@connectrpc/connect";
import { clone, equals } from "@bufbuild/protobuf";
import { EditorialSessionSchema } from "~~/src/gen/api/v1/api_pb";
import type {
    MobileMarker,
    MarkerDetails,
} from "~/components/editorial/MobileMarkerList.vue";
import type { Contributor } from "~/components/editorial/ContributorInput.vue";
import {
    timestampDate,
    timestampFromDate,
    timestampMs,
} from "@bufbuild/protobuf/wkt";

const route = useRoute("editorial-id");
const sessionId = computed(() => route.params.id as string);
const config = useRuntimeConfig();

// The session's preview_url is a path on our own server — the proxy that
// fetches the video from Cantemo, which wants an auth header the browser will
// not send and whose host only resolves on the internal network. Like the
// other tools' media URLs, it needs the API base in front of it.
function previewSrc(path: string | undefined): string | undefined {
    return path ? `${config.public.grpcUrl}${path}` : undefined;
}

const { t, te, locale } = useI18n();
const api = useAPI();
const perms = usePermissions();
const toaster = useToast();

// Live and up: the edit view, live logging, Playout, attaching the recording.
const canLive = perms.canRunLiveEditorial;
// Editor and up: contributors, type and Bible verses on existing markers.
const canEditDetails = perms.canEditEditorialDetails;

useHead({ title: t("tools.editorial.title") });

const analytics = useAnalytics();
onMounted(() =>
    analytics.page({
        id: "editorial_session",
        title: "editorial",
        meta: { id: sessionId.value },
    }),
);

const TYPE_OPTIONS = [
    "vitnesbyrd",
    "sang",
    "allsang",
    "tale",
    "bønn",
    "tydning",
    "programleder",
    "video",
    "intervju",
    "annet",
];

// Translated type label; falls back to the raw value for legacy types.
function typeLabel(type: string): string {
    const key = `editorial.types.${type}`;
    if (te(key)) return t(key);
    return type ? type.charAt(0).toUpperCase() + type.slice(1) : type;
}

const typeItems = computed(() =>
    TYPE_OPTIONS.map((value) => ({ label: typeLabel(value), value })),
);

// A single editable row. Start/End are kept as "HH:MM:SS" strings so text
// editing is natural; they're parsed to milliseconds only at save/preview.
interface Row {
    key: string;
    id: string;
    name: string;
    // the names of contributorList joined, as the table shows them
    contributors: string;
    contributorList: Contributor[];
    bibleVerses: string;
    comment: string;
    type: string;
    start: string;
    end: string;
    // what start/end showed when loaded, and their exact values: an untouched
    // field saves its original milliseconds instead of a rounded re-parse
    shown: { start: string; end: string; startMs: number; endMs: number };
    publishBmm: boolean;
    publishBcc: boolean;
    source: string;
    playoutKey: string;
    playoutSynced: boolean;
}

const session = ref<EditorialSession>();
const title = ref("");
const rows = ref<Row[]>([]);
const loading = ref(true);
const notFound = ref(false);

// Likely people for names linked to no one (Playout often sends no member
// uid), offered on their chips.
provideMemberSuggestions(
    sessionId,
    computed(() =>
        rows.value.flatMap((r) =>
            r.contributorList.filter((c) => !c.memberUid).map((c) => c.name),
        ),
    ),
);

// A live session is logged in real time: no recording yet, times are this
// computer's clock (shown in Oslo time), and Playout fills in the details.
const isLive = computed(() => session.value?.kind === "live");
const clockStartMs = computed(() =>
    session.value?.clockStart
        ? timestampDate(session.value.clockStart).getTime()
        : 0,
);

const mode = ref<"simple" | "edit">("simple");
// Phones get the card layout, which is simple mode: the edit table doesn't fit.
const isPhone = useIsPhone();
const effectiveMode = computed(() =>
    canLive.value && !isPhone.value ? mode.value : "simple",
);
// The edit view of a recording collects changes for one Save. A live session's
// saves each change as it is made, like the simple view: others marking and
// the Playout sync keep running, and nobody's changes wait on anyone's Save.
const batchEdit = computed(
    () => effectiveMode.value === "edit" && !isLive.value,
);

// Whether there is a preview column beside the list: a live session has no
// asset to show yet, and phones get the card layout instead.
const hasPreview = computed(() => !isLive.value && !isPhone.value);

// Fixed-width mode control, so switching modes doesn't shift the layout.
const modeItems = computed(() => [
    { label: t("editorial.viewSimple"), value: "simple" },
    { label: t("editorial.viewEdit"), value: "edit" },
]);
const modeModel = computed<string>({
    get: () => mode.value,
    set: (v) => (mode.value = v === "edit" ? "edit" : "simple"),
});

const dirty = ref(false);
let hydrated = false;

// "HH:MM:SS", or "HH:MM:SS.mmm" with withMs (the edit view edits to the
// millisecond).
function formatMs(ms: number, withMs = false): string {
    const clamped = Math.max(0, Math.round(ms));
    const total = Math.floor(clamped / 1000);
    const h = Math.floor(total / 3600);
    const m = Math.floor((total % 3600) / 60);
    const s = total % 60;
    const pad = (n: number) => String(n).padStart(2, "0");
    const out = `${pad(h)}:${pad(m)}:${pad(s)}`;
    return withMs ? `${out}.${String(clamped % 1000).padStart(3, "0")}` : out;
}

// A displayed time without its milliseconds, for the read-only views.
function withoutMs(text: string): string {
    return text.replace(/\.\d+$/, "");
}

const dateTimeFormatter = new Intl.DateTimeFormat("en-GB", {
    timeZone: "Europe/Oslo",
    dateStyle: "medium",
    timeStyle: "short",
});
function formatDateTime(ts?: Timestamp): string {
    if (!ts) return "";
    return dateTimeFormatter.format(timestampDate(ts));
}

const osloClock = new Intl.DateTimeFormat("en-GB", {
    timeZone: "Europe/Oslo",
    hourCycle: "h23",
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
});

// Live rows show the time of day; recording rows show the offset.
// Rows keep their times as text to the millisecond; read-only views drop
// the milliseconds with withoutMs.
function displayMs(ms: number): string {
    if (!isLive.value) return formatMs(ms, true);
    const at = clockStartMs.value + ms;
    const millis = String(((at % 1000) + 1000) % 1000).padStart(3, "0");
    return `${osloClock.format(new Date(at))}.${millis}`;
}

// Inverse of displayMs. A live time of day is read as the moment on or after
// the session's start, so a meeting can run past midnight.
function parseDisplay(text: string): number {
    if (!isLive.value) return parseTc(text);
    const base = parseTc(osloClock.format(new Date(clockStartMs.value)));
    let offset = parseTc(text) - base;
    // the clock start itself has sub-second precision the display drops
    offset -= clockStartMs.value % 1000;
    if (offset < -12 * 3600_000) offset += 24 * 3600_000;
    return offset;
}

function startMsOf(row: Row): number {
    return row.start === row.shown.start
        ? row.shown.startMs
        : parseDisplay(row.start);
}
function endMsOf(row: Row): number {
    return row.end === row.shown.end ? row.shown.endMs : parseDisplay(row.end);
}

// Parses "HH:MM:SS(.mmm)", "MM:SS" or "SS" into milliseconds; invalid → 0.
function parseTc(tc: string): number {
    const parts = tc
        .trim()
        .split(":")
        .map((p) => Number(p));
    if (parts.some((n) => Number.isNaN(n))) return 0;
    let seconds = 0;
    for (const p of parts) seconds = seconds * 60 + p;
    return Math.max(0, Math.round(seconds * 1000));
}

let rowSeq = 0;
const nextRowKey = () => `r${++rowSeq}`;

function toRow(m: EditorialMarker): Row {
    const startMs = Number(m.startMs);
    const endMs = Number(m.endMs);
    const start = displayMs(startMs);
    const end = displayMs(endMs);
    return {
        key: nextRowKey(),
        id: m.id,
        name: m.name,
        contributors: m.contributorList.map((c) => c.name).join(", "),
        contributorList: m.contributorList.map((c) => ({
            name: c.name,
            memberUid: c.memberUid,
            u26: c.u26,
            age: c.age,
            church: c.church,
        })),
        bibleVerses: m.bibleVerses,
        comment: m.comment,
        type: m.type,
        start,
        end,
        shown: { start, end, startMs, endMs },
        publishBmm: m.publishBmm,
        publishBcc: m.publishBcc,
        source: m.source || "manual",
        playoutKey: m.playoutKey,
        playoutSynced: m.playoutSynced,
    };
}

function durationOf(row: Row, i: number): string {
    if (isLive.value) {
        // A live row runs until the next one; the last is still running.
        const next = rows.value[i + 1];
        if (!next) return t("editorial.running");
        return formatMs(
            startMsOf(next) - startMsOf(row),
            effectiveMode.value === "edit",
        );
    }
    return formatMs(
        endMsOf(row) - startMsOf(row),
        effectiveMode.value === "edit",
    );
}

// Where a live row's details came from, for the "From" column.
function sourceLabel(row: Row): string {
    if (row.source === "import") return t("editorial.fromPlayout");
    if (row.playoutKey) return t("editorial.fromYouFilled");
    if (!row.name && !row.contributors) return t("editorial.fromYouWaiting");
    return t("editorial.fromYou");
}

const previewUrl = ref<string>();
const videoEl = useTemplateRef<HTMLVideoElement>("videoEl");

function preview(row: Row) {
    currentRowKey.value = row.key;
    const el = videoEl.value;
    if (!el) return;
    el.currentTime = startMsOf(row) / 1000;
    void el.play();
}

// Highlight the marker whose [start, end) range contains the playhead.
const currentMs = ref(0);
function onTimeUpdate(e: Event) {
    currentMs.value = (e.target as HTMLVideoElement).currentTime * 1000;
}
const activeIndex = computed(() =>
    rows.value.findIndex((r) => {
        const start = startMsOf(r);
        const end = endMsOf(r);
        return end > start && currentMs.value >= start && currentMs.value < end;
    }),
);
const activeMarker = computed(() =>
    activeIndex.value >= 0 ? rows.value[activeIndex.value] : undefined,
);
// Playhead position within the active marker (ms). Reading follows playback;
// setting (dragging the slider) scrubs the video within the marker.
const scrubMs = computed<number>({
    get() {
        const m = activeMarker.value;
        if (!m) return 0;
        const start = startMsOf(m);
        const end = endMsOf(m);
        return Math.min(end, Math.max(start, currentMs.value));
    },
    set(v) {
        const el = videoEl.value;
        if (!el) return;
        el.currentTime = v / 1000;
        currentMs.value = v;
    },
});

async function load() {
    loading.value = true;
    notFound.value = false;
    hydrated = false;
    try {
        const s = await api.getEditorialSession({ id: sessionId.value });
        session.value = s;
        approvals.value = {};
        takeApprovals(s);
        title.value = s.title;
        rows.value = s.markers.map(toRow);
        serverBase = s;
        previewUrl.value = previewSrc(s.previewUrl);
        if (s.kind === "live") lastSyncedAt.value = Date.now();
    } catch {
        notFound.value = true;
    } finally {
        loading.value = false;
        await nextTick();
        hydrated = true;
    }
}
onMounted(load);

watch(
    [title, rows],
    () => {
        // Changes are saved as they're made except in a recording's edit
        // view, the only place with unsaved changes.
        if (hydrated && batchEdit.value) dirty.value = true;
    },
    { deep: true },
);

// ── Auto-save status ──────────────────────────────────────
// Simple-mode edits persist immediately (no Save button), so surface an inline
// "Saving…/Saved" indicator. `tracked` wraps each write; concurrent writes are
// counted so the indicator only settles once the last one lands.
type SaveStatus = "idle" | "saving" | "saved" | "error";
const saveStatus = ref<SaveStatus>("idle");
let inFlight = 0;
let inFlightError = false;
let saveResetTimer: ReturnType<typeof setTimeout> | undefined;

async function tracked<T>(fn: () => Promise<T>): Promise<T> {
    if (saveResetTimer) {
        clearTimeout(saveResetTimer);
        saveResetTimer = undefined;
    }
    inFlight++;
    saveStatus.value = "saving";
    try {
        return await fn();
    } catch (e) {
        inFlightError = true;
        throw e;
    } finally {
        inFlight--;
        if (inFlight === 0) {
            const errored = inFlightError;
            inFlightError = false;
            // These RPCs return Void; reflect the server's touch of updated_at
            // locally so "Last updated" tracks simple-mode edits without a reload.
            if (!errored && session.value) {
                session.value.updatedAt = timestampFromDate(new Date());
            }
            saveStatus.value = errored ? "error" : "saved";
            saveResetTimer = setTimeout(
                () => {
                    saveStatus.value = "idle";
                    saveResetTimer = undefined;
                },
                errored ? 4000 : 2000,
            );
        }
    }
}

// ── Publish toggle ────────────────────────────────────────
// Publish writes in progress, by marker id. A row's writes go one at a time
// (a toggle made meanwhile is sent when the running one lands), so they can't
// reach the server out of order, and while any is pending the session merge
// leaves the row's switches as they are shown. `confirmed` is what the server
// last had, to fall back to if a write fails.
type PublishFlags = { publishBmm: boolean; publishBcc: boolean };
const publishWrites = new Map<
    string,
    { confirmed: PublishFlags; again: boolean }
>();

async function onPublishToggle(
    row: Row,
    target: "bmm" | "bcc",
    value: boolean,
) {
    const id = row.id;
    const pending = publishWrites.get(id);
    const confirmed = pending?.confirmed ?? {
        publishBmm: row.publishBmm,
        publishBcc: row.publishBcc,
    };
    if (target === "bmm") row.publishBmm = value;
    else row.publishBcc = value;
    // A recording's edit view persists the change on Save. Otherwise there is
    // no Save button, so persist immediately (both flags, from the row's state).
    if (batchEdit.value || !id) return;
    if (pending) {
        pending.again = true;
        return;
    }
    const write = { confirmed, again: false };
    publishWrites.set(id, write);
    // The row is looked up again each round: a merge may have replaced it.
    const current = () => rows.value.find((r) => r.id === id);
    try {
        do {
            write.again = false;
            const r = current();
            if (!r) break;
            const sent = {
                publishBmm: r.publishBmm,
                publishBcc: r.publishBcc,
            };
            await tracked(() =>
                api.setEditorialPublish({
                    sessionId: sessionId.value,
                    markerId: id,
                    ...sent,
                }),
            );
            write.confirmed = sent;
        } while (write.again);
    } catch {
        const r = current();
        if (r) Object.assign(r, write.confirmed);
        toaster.create({ title: t("editorial.saveFailed"), type: "error" });
    } finally {
        publishWrites.delete(id);
    }
}

// ── Session approvals (any reviewer, saved at once) ──
const APPROVAL_KEYS = ["redactional", "technical"] as const;
type ApprovalKey = (typeof APPROVAL_KEYS)[number];
const SET_APPROVAL = {
    redactional: api.setEditorialRedactionalApproval,
    technical: api.setEditorialTechnicalApproval,
} satisfies Record<ApprovalKey, unknown>;
// The latest from the server, taken from every session that arrives, even one
// the edit view holds back while it has unsaved changes.
const approvals = ref<Partial<Record<ApprovalKey, EditorialApproval>>>({});
//
// Sessions can arrive out of order (a push read before this tab's last write
// may land after its answer), so an approval only gives way to a later one:
// the server stamps `at` on every approve and clear.
function takeApprovals(s: EditorialSession) {
    const incoming: Record<ApprovalKey, EditorialApproval | undefined> = {
        redactional: s.redactionalApproval,
        technical: s.technicalApproval,
    };
    for (const key of APPROVAL_KEYS) {
        const current = approvals.value[key]?.at;
        const next = incoming[key]?.at;
        if (current && (!next || timestampMs(next) < timestampMs(current)))
            continue;
        approvals.value[key] = incoming[key];
    }
}
// The switch's value while its write is in flight, so a session that arrives
// meanwhile doesn't flip it back.
const approvalPending = ref<Partial<Record<ApprovalKey, boolean>>>({});

function isApproved(key: ApprovalKey): boolean {
    return approvalPending.value[key] ?? !!approvals.value[key]?.approved;
}

// The line under an approval, always one line so the layout holds still while
// it changes: a status, or who approved it (their address) and when.
interface ApprovalLine {
    status: string;
    email: string;
    date: string;
}
const approvalLines = computed(() => {
    const out = {} as Record<ApprovalKey, ApprovalLine>;
    for (const key of APPROVAL_KEYS) {
        const a = approvals.value[key];
        const line = { status: "", email: "", date: "" };
        if (approvalPending.value[key] !== undefined)
            line.status = t("editorial.saving");
        else if (!a?.approved) line.status = t("editorial.notApproved");
        else {
            line.email = a.by;
            line.date = formatApprovalDate(a.at);
        }
        out[key] = line;
    }
    return out;
});

// "9 Nov, 15:40", with the year only when it isn't this year.
const approvalDateOptions: Intl.DateTimeFormatOptions = {
    timeZone: "Europe/Oslo",
    day: "numeric",
    month: "short",
    hour: "2-digit",
    minute: "2-digit",
    hourCycle: "h23",
};
const approvalDate = new Intl.DateTimeFormat("en-GB", approvalDateOptions);
const approvalDateWithYear = new Intl.DateTimeFormat("en-GB", {
    ...approvalDateOptions,
    year: "numeric",
});
const osloYear = new Intl.DateTimeFormat("en-GB", {
    timeZone: "Europe/Oslo",
    year: "numeric",
});
function formatApprovalDate(ts?: Timestamp): string {
    if (!ts) return "";
    const d = timestampDate(ts);
    return osloYear.format(d) === osloYear.format(new Date())
        ? approvalDate.format(d)
        : approvalDateWithYear.format(d);
}

// Saves the approval at once; the server records who and when. Clicks while
// the write is in flight are ignored.
async function onApprovalToggle(key: ApprovalKey, value: boolean) {
    if (approvalPending.value[key] !== undefined) return;
    approvalPending.value[key] = value;
    try {
        approvals.value[key] = await tracked(() =>
            SET_APPROVAL[key]({ sessionId: sessionId.value, approved: value }),
        );
        toaster.create({
            title: t(
                `editorial.${key}Approval${value ? "Recorded" : "Removed"}`,
            ),
            type: "success",
        });
    } catch {
        toaster.create({ title: t("editorial.saveFailed"), type: "error" });
    } finally {
        // The server's value takes over again.
        delete approvalPending.value[key];
    }
}

// What stands in for a missing title, in the order of what best says which row
// this is: who contributed it, else what kind of item it is. Imported chapters
// often carry a subclip type but no title, and those rows were reading as
// blank. A row with none of the three stays blank — there is nothing to say.
function titlePlaceholder(row: Row): string {
    return row.contributors || (row.type ? typeLabel(row.type) : "");
}

// ── Row title/name (editable in both views, edit rights required) ──
const nameBeforeEdit = ref("");

// A recording's edit view persists on the batch Save; otherwise it's written
// immediately.
async function persistName(row: Row) {
    if (batchEdit.value) return;
    if (!row.id || row.name === nameBeforeEdit.value) return;
    try {
        await tracked(() =>
            api.setEditorialName({
                sessionId: sessionId.value,
                markerId: row.id,
                name: row.name,
            }),
        );
    } catch {
        row.name = nameBeforeEdit.value;
        toaster.create({ title: t("editorial.saveFailed"), type: "error" });
    }
}

// ── Comment (editable in both views) ──────────────────────
const commentBeforeEdit = ref("");

// Edit mode persists on the batch Save; simple mode writes immediately.
// ── Phone layout ──────────────────────────────────────────
const mobileMarkers = computed<MobileMarker[]>(() => {
    const items = rows.value.map((r, i) => ({
        key: r.key,
        time: withoutMs(r.start),
        duration: durationOf(r, i),
        type: r.type,
        typeLabel: r.type ? typeLabel(r.type) : "",
        name: r.name,
        contributors: r.contributors,
        contributorList: r.contributorList,
        bibleVerses: r.bibleVerses,
        comment: r.comment,
        publishBmm: r.publishBmm,
        publishBcc: r.publishBcc,
        commentingBy: r.id ? commentingOn(r.id) : "",
    }));
    // Live: the marker just logged is the one to comment on.
    return isLive.value ? items.reverse() : items;
});

function rowByKey(key: string): Row | undefined {
    return rows.value.find((r) => r.key === key);
}

async function onMobileComment(key: string, comment: string) {
    const row = rowByKey(key);
    if (!row?.id) return;
    const before = row.comment;
    row.comment = comment;
    try {
        await tracked(() =>
            api.setEditorialComment({
                sessionId: sessionId.value,
                markerId: row.id,
                comment,
            }),
        );
    } catch {
        row.comment = before;
        toaster.create({ title: t("editorial.saveFailed"), type: "error" });
    }
}

// ── Details (contributors, type, Bible verses; editor and up) ──
// Simple and phone views save each change on its own; edit mode saves on Save.
type Details = Pick<
    Row,
    | "name"
    | "contributors"
    | "contributorList"
    | "type"
    | "bibleVerses"
    | "playoutSynced"
>;
function snapshot(row: Row): Details {
    const { name, contributors, contributorList, type, bibleVerses } = row;
    return {
        name,
        contributors,
        contributorList: [...contributorList],
        type,
        bibleVerses,
        playoutSynced: row.playoutSynced,
    };
}

function sameContributors(a: Contributor[], b: Contributor[]): boolean {
    return (
        a.length === b.length &&
        a.every(
            (c, i) => c.name === b[i]!.name && c.memberUid === b[i]!.memberUid,
        )
    );
}

// The chips changed: the joined names follow.
function setContributors(row: Row, list: Contributor[]) {
    row.contributorList = list;
    row.contributors = list.map((c) => c.name).join(", ");
}

function hasU26(row: Row): boolean {
    return row.contributorList.some((c) => c.u26);
}

// The phone drawer and the live edit view edit details; the table shows them
// read-only in simple mode, and a recording's edit view saves on Save.
async function persistDetails(row: Row, before: Details) {
    if (batchEdit.value || !row.id) return;
    const changed =
        row.name !== before.name ||
        !sameContributors(row.contributorList, before.contributorList) ||
        row.type !== before.type ||
        row.bibleVerses !== before.bibleVerses;
    if (!changed) return;
    // A hand edit stops Playout from refreshing the row.
    row.playoutSynced = false;
    try {
        await tracked(() =>
            api.setEditorialDetails({
                sessionId: sessionId.value,
                markerId: row.id,
                name: row.name,
                contributorList: row.contributorList,
                type: row.type,
                bibleVerses: row.bibleVerses,
            }),
        );
    } catch {
        Object.assign(row, before);
        toaster.create({ title: t("editorial.saveFailed"), type: "error" });
    }
}

function onMobileTitle(key: string, name: string) {
    const row = rowByKey(key);
    if (!row) return;
    nameBeforeEdit.value = row.name;
    row.name = name;
    void persistName(row);
}

function onMobileDetails(key: string, details: MarkerDetails) {
    const row = rowByKey(key);
    if (!row) return;
    const before = snapshot(row);
    Object.assign(row, details);
    void persistDetails(row, before);
}

async function takeSync() {
    try {
        await api.takeEditorialSync({ sessionId: sessionId.value, clientId });
        syncClientId.value = clientId;
        void syncNow();
    } catch {
        toaster.create({ title: t("editorial.syncFailed"), type: "error" });
    }
}

// key: the marker whose comment field has focus; null when none.
function onMobileCommenting(key: string | null) {
    if (key) onCommentFocus(rowByKey(key));
    else onCommentBlur();
}

// Throw away this tab's unsaved edit-view changes and take the session as
// it is now.
async function discardAndReload() {
    remoteChanged.value = false;
    dirty.value = false;
    await applyServerSession(
        await api.getEditorialSession({ id: sessionId.value }),
    );
}

function onMobilePublish(key: string, target: "bmm" | "bcc", value: boolean) {
    const row = rowByKey(key);
    if (row) void onPublishToggle(row, target, value);
}

async function persistComment(row: Row) {
    if (batchEdit.value) return;
    if (!row.id || row.comment === commentBeforeEdit.value) return;
    try {
        await tracked(() =>
            api.setEditorialComment({
                sessionId: sessionId.value,
                markerId: row.id,
                comment: row.comment,
            }),
        );
    } catch {
        row.comment = commentBeforeEdit.value;
        toaster.create({ title: t("editorial.saveFailed"), type: "error" });
    }
}

// ── Live edit view: each change saved as it is made ───────
// The marker as the server last sent it, to see what this tab changed.
function serverMarker(id: string): EditorialMarker | undefined {
    return serverBase?.markers.find((m) => m.id === id);
}

// Contributors, type or Bible verses changed in the live edit view.
function persistLiveDetails(row: Row) {
    if (!isLive.value) return;
    const m = row.id ? serverMarker(row.id) : undefined;
    if (!m) return;
    void persistDetails(row, {
        name: m.name,
        contributors: m.contributorList.map((c) => c.name).join(", "),
        contributorList: m.contributorList.map((c) => ({
            name: c.name,
            memberUid: c.memberUid,
            u26: c.u26,
            age: c.age,
            church: c.church,
        })),
        type: m.type,
        bibleVerses: m.bibleVerses,
        playoutSynced: m.playoutSynced,
    });
}

const TIME_PATTERN = /^\s*\d{1,2}(:\d{1,2}){0,2}(\.\d{1,3})?\s*$/;

// A live marker's time changed. The server keeps the rows in time order, so
// the row moves into place when the change comes back.
async function persistStart(row: Row) {
    if (!isLive.value || !row.id) return;
    if (!TIME_PATTERN.test(row.start)) {
        row.start = row.shown.start;
        return;
    }
    const startMs = startMsOf(row);
    if (startMs === Number(serverMarker(row.id)?.startMs ?? startMs)) return;
    try {
        await tracked(() =>
            api.setEditorialMarkerStart({
                sessionId: sessionId.value,
                markerId: row.id,
                startMs: BigInt(startMs),
            }),
        );
    } catch {
        row.start = row.shown.start;
        toaster.create({ title: t("editorial.saveFailed"), type: "error" });
    }
}

const titleBeforeEdit = ref("");
async function persistTitle() {
    if (!isLive.value || title.value === titleBeforeEdit.value) return;
    try {
        await tracked(() =>
            api.setEditorialTitle({ id: sessionId.value, title: title.value }),
        );
    } catch {
        title.value = titleBeforeEdit.value;
        toaster.create({ title: t("editorial.saveFailed"), type: "error" });
    }
}

// Removes live rows at once; on failure the page takes the session as saved.
async function deleteLiveRows(removed: Row[]) {
    const markerIds = removed.map((r) => r.id).filter(Boolean);
    if (!markerIds.length) return;
    try {
        await tracked(() =>
            api.deleteEditorialMarkers({
                sessionId: sessionId.value,
                markerIds,
            }),
        );
    } catch {
        toaster.create({ title: t("editorial.saveFailed"), type: "error" });
        await applyServerSession(
            await api.getEditorialSession({ id: sessionId.value }),
        );
    }
}

// ── Edit-mode mutations ───────────────────────────────────
function addRow() {
    rows.value.push(blankRow(displayMs(0), displayMs(0), 0, 0));
}

function blankRow(
    start: string,
    end: string,
    startMs: number,
    endMs: number,
): Row {
    return {
        key: nextRowKey(),
        id: "",
        name: "",
        contributors: "",
        contributorList: [],
        bibleVerses: "",
        comment: "",
        type: "",
        start,
        end,
        shown: { start, end, startMs, endMs },
        publishBmm: false,
        publishBcc: false,
        source: "manual",
        playoutKey: "",
        playoutSynced: false,
    };
}

function removeRow(i: number) {
    const row = rows.value[i];
    if (!row) return;
    selectedKeys.value.delete(row.key);
    rows.value.splice(i, 1);
    if (isLive.value) void deleteLiveRows([row]);
}

// ── Bulk selection ────────────────────────────────────────
// Imports can add twenty-odd rows at once; removing the unwanted ones one
// trash-click at a time is the slow part of the review
const selectedKeys = ref(new Set<string>());
const selectedCount = computed(() => selectedKeys.value.size);
const allSelected = computed(
    () => rows.value.length > 0 && selectedCount.value === rows.value.length,
);

function isSelected(row: Row) {
    return selectedKeys.value.has(row.key);
}

let rangeAnchor: number | null = null;
let shiftHeld = false;
function noteModifier(e: MouseEvent) {
    shiftHeld = e.shiftKey;
    if (!e.shiftKey) return;
    e.preventDefault();
    window.getSelection()?.removeAllRanges();
}

function setSelected(row: Row, on: boolean) {
    const index = rows.value.findIndex((r) => r.key === row.key);
    const next = new Set(selectedKeys.value);
    if (shiftHeld && rangeAnchor !== null && index >= 0) {
        const from = Math.min(rangeAnchor, index);
        const to = Math.max(rangeAnchor, index);
        for (let i = from; i <= to; i++) {
            const key = rows.value[i]?.key;
            if (!key) continue;
            if (on) next.add(key);
            else next.delete(key);
        }
    } else {
        if (on) next.add(row.key);
        else next.delete(row.key);
        // The anchor only moves on a plain click, so the range can be widened or narrowed with repeated shift-clicks.
        rangeAnchor = index;
    }
    selectedKeys.value = next;
    shiftHeld = false;
}
function toggleAll(on: boolean) {
    selectedKeys.value = on ? new Set(rows.value.map((r) => r.key)) : new Set();
    rangeAnchor = null;
}
function removeSelected() {
    const removed = rows.value.filter((r) => selectedKeys.value.has(r.key));
    rows.value = rows.value.filter((r) => !selectedKeys.value.has(r.key));
    selectedKeys.value = new Set();
    rangeAnchor = null;
    if (isLive.value) void deleteLiveRows(removed);
    else dirty.value = true;
}

// Drag-to-reorder. Only the grip handle is draggable so the row's inputs stay
// selectable; the whole row is used as the drag image for clear feedback.
const dragIndex = ref<number | null>(null);
const dragOverIndex = ref<number | null>(null);

function onDragStart(i: number, e: DragEvent) {
    dragIndex.value = i;
    if (!e.dataTransfer) return;
    e.dataTransfer.effectAllowed = "move";
    // Firefox only starts a drag once data is set.
    e.dataTransfer.setData("text/plain", String(i));
    const tr = (e.target as HTMLElement).closest("tr");
    if (tr) e.dataTransfer.setDragImage(tr, 24, 16);
}

function onDragOver(i: number) {
    if (dragIndex.value !== null) dragOverIndex.value = i;
}

function onDrop(i: number) {
    const from = dragIndex.value;
    onDragEnd();
    if (from === null || from === i) return;
    const [item] = rows.value.splice(from, 1);
    rows.value.splice(i, 0, item!);
}

function onDragEnd() {
    dragIndex.value = null;
    dragOverIndex.value = null;
}

// ── Backend actions ───────────────────────────────────────
const importing = ref(false);
const importingPlayout = ref(false);
const saving = ref(false);
const syncing = ref(false);
const attaching = ref(false);
const mutationInProgress = computed(
    () =>
        importing.value ||
        importingPlayout.value ||
        saving.value ||
        syncing.value ||
        attaching.value,
);

// Replace local state with what the server saved, without counting it as an
// unsaved edit.
async function applyServerSession(s: EditorialSession) {
    hydrated = false;
    session.value = s;
    takeApprovals(s);
    serverBase = s;
    heldSession = undefined;
    remoteChanged.value = false;
    title.value = s.title;
    rows.value = s.markers.map(toRow);
    if (s.previewUrl) previewUrl.value = previewSrc(s.previewUrl);
    await nextTick();
    dirty.value = false;
    hydrated = true;
}

// ── Multiplayer ───────────────────────────────────────────
// Every open page follows the session over a server stream, so someone
// marking and someone commenting see each other's changes as they happen.
// Changes arrive as the whole session and are merged row by row, leaving the
// field you are typing in alone.
const clientId =
    globalThis.crypto?.randomUUID?.() ??
    `tab-${Math.random().toString(36).slice(2)}`;
const presence = ref<EditorialPresence[]>([]);
// How far this computer's clock is from the server's. Shown to whoever marks;
// not applied yet: Mark now still uses this computer's clock.
const serverClock = useServerClock();
const clockWarning = computed(() => {
    const offset = serverClock.offsetMs.value;
    if (offset === undefined || Math.abs(offset) < 1000) return "";
    const { ahead, seconds } = describeOffset(offset);
    const plusMinus = ((serverClock.uncertaintyMs.value ?? 0) / 1000).toFixed(
        2,
    );
    return t(ahead ? "editorial.clockAhead" : "editorial.clockBehind", {
        seconds,
        plusMinus,
    });
});
const clockInSync = computed(() => {
    const offset = serverClock.offsetMs.value;
    if (offset === undefined || Math.abs(offset) >= 1000) return "";
    return t("editorial.clockInSync", {
        ms: Math.round(
            Math.abs(offset) + (serverClock.uncertaintyMs.value ?? 0),
        ),
    });
});
// The tab that runs the Playout sync for everyone ("" when no live tab is
// connected). Only it syncs; other live users can take over.
const syncClientId = ref("");
const liveConnected = ref(false);
// Others changed the session while this tab has unsaved edit-view changes.
const remoteChanged = ref(false);
let unmounted = false;
let watchAbort: AbortController | undefined;
let fallbackTimer: ReturnType<typeof setInterval> | undefined;
// The session as this tab last took it from the server: what the live edit
// view compares a row with to see what changed, and what tells a real change
// from a repeat while a recording's edit view has unsaved edits.
let serverBase: EditorialSession | undefined;
// A session that arrived while this tab's Save was in flight: the echo of
// that Save, which the Save's own answer replaces.
let heldSession: EditorialSession | undefined;

// Whether s is what this tab last took, apart from when it was touched and
// its approvals, which are saved apart from the edit view.
function sameAsBase(s: EditorialSession): boolean {
    const base = serverBase;
    if (!base) return false;
    const comparable = (x: EditorialSession) => {
        const c = clone(EditorialSessionSchema, x);
        c.updatedAt = undefined;
        c.previewUrl = "";
        c.redactionalApproval = undefined;
        c.technicalApproval = undefined;
        return c;
    };
    return equals(EditorialSessionSchema, comparable(s), comparable(base));
}

// Looks at a session held back while a Save was in flight.
function releaseHeldSession() {
    const s = heldSession;
    heldSession = undefined;
    if (s) void mergeServerSession(s);
}

// The text fields of a row that can be typed in, as named by data-field.
const TYPED_FIELDS = [
    "name",
    "contributors",
    "bibleVerses",
    "comment",
    "start",
] as const;
type TypedField = (typeof TYPED_FIELDS)[number];

// Merge a session from the server into the page without counting it as an
// edit. Rows keep their keys (and so their DOM and focus) and take every
// change, except the one field being typed in, which keeps its text until it
// is left (and saved).
async function mergeServerSession(s: EditorialSession) {
    takeApprovals(s);
    if (batchEdit.value && dirty.value) {
        if (saving.value) heldSession = s;
        else if (!sameAsBase(s)) remoteChanged.value = true;
        return;
    }
    serverBase = s;
    remoteChanged.value = false;
    const active = document.activeElement as HTMLElement | null;
    const focusedKey = active
        ?.closest("[data-row-key]")
        ?.getAttribute("data-row-key");
    const focusedField = active
        ?.closest("[data-field]")
        ?.getAttribute("data-field") as TypedField | null | undefined;
    const byId = new Map(rows.value.filter((r) => r.id).map((r) => [r.id, r]));

    hydrated = false;
    session.value = s;
    if (!document.activeElement?.closest("[data-session-title]"))
        title.value = s.title;
    if (s.previewUrl) previewUrl.value = previewSrc(s.previewUrl);
    rows.value = s.markers.map((m) => {
        const fresh = toRow(m);
        const row = byId.get(m.id);
        if (!row) return fresh;
        const typing =
            row.key === focusedKey &&
            focusedField &&
            TYPED_FIELDS.includes(focusedField)
                ? focusedField === "contributors"
                    ? {
                          contributors: row.contributors,
                          contributorList: row.contributorList,
                      }
                    : { [focusedField]: row[focusedField] }
                : {};
        // A publish write still pending: the server's flags are what it
        // last had, to fall back to; the switches stay as toggled.
        const write = publishWrites.get(m.id);
        let publishing = {};
        if (write) {
            write.confirmed = {
                publishBmm: fresh.publishBmm,
                publishBcc: fresh.publishBcc,
            };
            publishing = {
                publishBmm: row.publishBmm,
                publishBcc: row.publishBcc,
            };
        }
        Object.assign(row, fresh, { key: row.key }, typing, publishing);
        return row;
    });
    await nextTick();
    hydrated = true;
}

async function watchSession() {
    let backoff = 1000;
    while (!unmounted) {
        watchAbort = new AbortController();
        try {
            for await (const ev of api.watchEditorialSession(
                { id: sessionId.value, clientId },
                { signal: watchAbort.signal },
            )) {
                if (!liveConnected.value) void serverClock.measure();
                liveConnected.value = true;
                backoff = 1000;
                if (ev.deleted) {
                    toaster.create({
                        title: t("editorial.deletedByOther"),
                        type: "info",
                    });
                    dirty.value = false;
                    await navigateTo("/editorial/");
                    return;
                }
                // Keep-alives carry neither; presence always includes us.
                if (ev.session || ev.presence.length) {
                    presence.value = ev.presence;
                    syncClientId.value = ev.syncClientId;
                }
                if (ev.session) await mergeServerSession(ev.session);
            }
        } catch {
            if (unmounted) return;
        }
        liveConnected.value = false;
        await new Promise((r) => setTimeout(r, backoff));
        backoff = Math.min(backoff * 2, 30_000);
    }
}

// Without the stream (a proxy that doesn't allow it, a dropped connection),
// fall back to reading the session every few seconds.
async function pollFallback() {
    if (liveConnected.value || loading.value || notFound.value) return;
    try {
        await mergeServerSession(
            await api.getEditorialSession({ id: sessionId.value }),
        );
    } catch {
        // The next round tries again.
    }
}

onMounted(() => {
    void watchSession();
    fallbackTimer = setInterval(pollFallback, 5000);
});
onBeforeUnmount(() => {
    unmounted = true;
    watchAbort?.abort();
    clearInterval(fallbackTimer);
});

// What this tab is doing, for the others. Only sent when it changes.
let sentPresence = "viewing|";
function reportPresence(
    activity: "viewing" | "commenting" | "editing",
    markerId = "",
) {
    const key = `${activity}|${markerId}`;
    if (key === sentPresence) return;
    sentPresence = key;
    api.setEditorialPresence({
        sessionId: sessionId.value,
        clientId,
        activity,
        markerId,
    }).catch(() => {
        sentPresence = "";
    });
}

function onCommentFocus(row: Row | undefined) {
    if (row?.id) reportPresence("commenting", row.id);
}
function onCommentBlur() {
    reportPresence(batchEdit.value && dirty.value ? "editing" : "viewing");
}
watch(
    () => batchEdit.value && dirty.value,
    (editing) => reportPresence(editing ? "editing" : "viewing"),
);

// "kari.nordmann@bcc.media" → "Kari Nordmann"
function displayName(email: string): string {
    return email
        .split("@")[0]!
        .split(/[._-]+/)
        .filter(Boolean)
        .map((p) => p.charAt(0).toUpperCase() + p.slice(1))
        .join(" ");
}
function initials(email: string): string {
    return displayName(email)
        .split(" ")
        .map((p) => p.charAt(0))
        .slice(0, 2)
        .join("");
}

// The others in the session, one entry per person.
const others = computed(() => {
    const seen = new Map<string, EditorialPresence>();
    for (const p of presence.value) {
        if (p.clientId === clientId) continue;
        const prev = seen.get(p.email);
        if (!prev || prev.activity === "viewing") seen.set(p.email, p);
    }
    return [...seen.values()];
});
const othersEditing = computed(() =>
    others.value.filter((p) => p.activity === "editing"),
);

// Who is commenting on a marker, by marker id ("Kari", "Kari and Ola").
function commentingOn(markerId: string): string {
    const names = presence.value
        .filter(
            (p) =>
                p.clientId !== clientId &&
                p.activity === "commenting" &&
                p.markerId === markerId,
        )
        .map((p) => displayName(p.email).split(" ")[0]!);
    return [...new Set(names)].join(", ");
}

// ── Live logging ──────────────────────────────────────────
const marking = ref(false);

// Saved at once with this computer's clock: the moment the editor saw.
async function markNow() {
    if (!isLive.value || !canLive.value || marking.value) return;
    const at = new Date();
    marking.value = true;
    try {
        const m = await tracked(() =>
            api.addEditorialMarker({
                sessionId: sessionId.value,
                at: timestampFromDate(at),
            }),
        );
        // The stream may have delivered it already.
        if (!rows.value.some((r) => r.id === m.id)) rows.value.push(toRow(m));
    } catch {
        toaster.create({ title: t("editorial.saveFailed"), type: "error" });
    } finally {
        marking.value = false;
    }
}

function onKeydown(e: KeyboardEvent) {
    if (e.metaKey || e.ctrlKey || e.altKey || e.repeat) return;
    const el = e.target as HTMLElement | null;
    // Enter marks from anywhere on the page, a text field included, so the
    // marker can be set without leaving the row being typed in. Not in a
    // dialog, where Enter confirms, nor on a phone, whose keyboard's return
    // key ends a comment.
    if (e.key === "Enter") {
        if (!isLive.value || !canLive.value || isPhone.value) return;
        if (e.isComposing || el?.closest("[role=dialog], [role=alertdialog]"))
            return;
        e.preventDefault();
        void markNow();
        return;
    }
    const key = e.key.toLowerCase();
    if (!["m", "i", "o"].includes(key)) return;
    if (
        el &&
        (el.isContentEditable ||
            ["INPUT", "TEXTAREA", "SELECT"].includes(el.tagName))
    )
        return;
    if (key === "m") {
        e.preventDefault();
        void markNow();
        return;
    }
    if (effectiveMode.value !== "edit") return;
    if (setFromPlayhead(key === "i" ? "start" : "end")) e.preventDefault();
}

// ── In/out from the playhead (edit view) ──────────────────
// I and O set the current row's in and out to where the video is (a live
// session has no video: now). The row is the one last clicked into or
// previewed, else the one playing. Each row's out stays the next row's in.
const currentRowKey = ref<string>();
const currentIndex = computed(() => {
    const i = rows.value.findIndex((r) => r.key === currentRowKey.value);
    return i >= 0 ? i : activeIndex.value;
});

function playheadMs(): number | undefined {
    if (isLive.value) return Date.now() - clockStartMs.value;
    const el = videoEl.value;
    return el ? Math.round(el.currentTime * 1000) : undefined;
}

function setFromPlayhead(field: "start" | "end"): boolean {
    const i = currentIndex.value;
    const row = rows.value[i];
    const ms = playheadMs();
    if (!row || ms === undefined) return false;
    // A live row ends where the next starts: only its in can be set.
    if (isLive.value && field === "end") return false;
    row[field] = displayMs(ms);
    linkNeighbour(i, field);
    if (isLive.value) void persistStart(row);
    return true;
}

// After a row's in or out changes, a row may leave a gap to its neighbour but
// not overlap it: the neighbour's out (or in) is moved out of the way.
function linkNeighbour(i: number, field: "start" | "end") {
    const row = rows.value[i];
    if (!row || isLive.value) return;
    if (field === "end") {
        const next = rows.value[i + 1];
        if (next && endMsOf(row) > startMsOf(next)) next.start = row.end;
    } else {
        const prev = rows.value[i - 1];
        if (prev && startMsOf(row) < endMsOf(prev)) prev.end = row.start;
    }
}

// Time between a row's out and the next row's in, shown as a placeholder in
// the edit view that can be made into a section. Under a frame is rounding.
const MIN_GAP_MS = 40;
function gapAfter(i: number): { startMs: number; endMs: number } | undefined {
    if (effectiveMode.value !== "edit" || isLive.value) return undefined;
    const row = rows.value[i];
    const next = rows.value[i + 1];
    if (!row || !next) return undefined;
    const startMs = endMsOf(row);
    const endMs = startMsOf(next);
    return endMs - startMs >= MIN_GAP_MS ? { startMs, endMs } : undefined;
}

function fillGap(i: number) {
    const row = rows.value[i];
    const next = rows.value[i + 1];
    if (!row || !next) return;
    const added = blankRow(row.end, next.start, endMsOf(row), startMsOf(next));
    rows.value.splice(i + 1, 0, added);
    currentRowKey.value = added.key;
}

// Playout is re-read every two minutes while the session is open, whatever
// anyone is doing: every change in a live session is saved as it is made,
// and what the sync brings merges around the field being typed in.
const SYNC_INTERVAL_MS = 2 * 60_000;
const lastSyncedAt = ref<number>();
const syncFailed = ref(false);
const nowTick = ref(Date.now());
let syncTimer: ReturnType<typeof setInterval> | undefined;
let clockTimer: ReturnType<typeof setInterval> | undefined;

const nextSyncIn = computed(() => {
    if (!lastSyncedAt.value) return 0;
    return Math.max(0, lastSyncedAt.value + SYNC_INTERVAL_MS - nowTick.value);
});

// Without a connection nobody is known to hold the lock, so try: the server
// refuses if another tab holds it.
const holdsSync = computed(
    () =>
        canLive.value &&
        (syncClientId.value === clientId || syncClientId.value === ""),
);
// Where the sync runs, for the other live users.
const syncHolderLabel = computed(() => {
    const holder = presence.value.find(
        (p) => p.clientId === syncClientId.value,
    );
    if (!holder) return "";
    const me = presence.value.find((p) => p.clientId === clientId);
    return me && holder.email === me.email
        ? t("editorial.syncedInYourOtherTab")
        : t("editorial.syncedBy", { name: displayName(holder.email) });
});

async function syncNow() {
    if (!isLive.value || !holdsSync.value || mutationInProgress.value) return;
    syncing.value = true;
    try {
        // Everyone else gets the result through the stream.
        const s = await api.syncEditorialSessionFromPlayout({
            id: sessionId.value,
            clientId,
        });
        await mergeServerSession(s);
        syncFailed.value = false;
    } catch (e) {
        // Another tab holds the lock: not a failure, it syncs for us.
        syncFailed.value =
            ConnectError.from(e).code !== Code.FailedPrecondition;
    } finally {
        lastSyncedAt.value = Date.now();
        syncing.value = false;
    }
}

watch(isLive, (live) => {
    clearInterval(syncTimer);
    clearInterval(clockTimer);
    if (!live) return;
    syncTimer = setInterval(syncNow, SYNC_INTERVAL_MS);
    clockTimer = setInterval(() => (nowTick.value = Date.now()), 1000);
    void syncNow();
});
onMounted(() => window.addEventListener("keydown", onKeydown));
onBeforeUnmount(() => {
    clearInterval(syncTimer);
    clearInterval(clockTimer);
    window.removeEventListener("keydown", onKeydown);
});

function formatCountdown(ms: number): string {
    const total = Math.ceil(ms / 1000);
    return `${Math.floor(total / 60)}:${String(total % 60).padStart(2, "0")}`;
}

// ── Send to Mediabanken (attach the recording) ────────────
const attachOpen = ref(false);
const windowDialogOpen = computed({
    get: () => playoutPickerOpen.value || attachOpen.value,
    set: (open: boolean) => {
        if (open) return;
        playoutPickerOpen.value = false;
        attachOpen.value = false;
    },
});
const attachVxid = ref("");
// The VXID the shown window belongs to.
const attachLookedUp = ref("");

function openAttach() {
    if (mutationInProgress.value) return;
    attachVxid.value = "";
    attachLookedUp.value = "";
    recWindow.value = undefined;
    recAdjusting.value = false;
    attachOpen.value = true;
}

async function lookUpAttachWindow() {
    const vxid = attachVxid.value.trim();
    if (!vxid || vxid === attachLookedUp.value) return;
    attachLookedUp.value = vxid;
    await loadRecordingWindow(vxid);
}

// Rows whose clock time falls outside the recording: kept, but the editor
// should know before attaching.
const markersOutsideRecording = computed(() => {
    const w = recWindow.value;
    if (!w?.start || !w?.end || !isLive.value) return 0;
    const start = timestampDate(w.start).getTime();
    const end = timestampDate(w.end).getTime();
    return rows.value.filter((r) => {
        const at = clockStartMs.value + startMsOf(r);
        return at < start || at > end;
    }).length;
});

async function attachRecording() {
    const vxid = attachVxid.value.trim();
    if (!vxid || mutationInProgress.value) return;
    const range = adjustedWindow();
    if (!range) return;
    attaching.value = true;
    try {
        const s = await api.attachEditorialRecording({
            id: sessionId.value,
            VXID: vxid,
            recordingStart: range.start
                ? timestampFromDate(range.start)
                : undefined,
            recordingEnd: range.end ? timestampFromDate(range.end) : undefined,
        });
        attachOpen.value = false;
        await applyServerSession(s);
        toaster.create({ title: t("editorial.attached"), type: "success" });
    } catch (e) {
        toaster.create({
            title: t("editorial.attachFailed"),
            description: e instanceof Error ? e.message : undefined,
            type: "error",
        });
    } finally {
        attaching.value = false;
    }
}
const deleteOpen = ref(false);

// ── Session details (admin) ───────────────────────────────
// Title, asset and, for a live session, its start and Playout event. Moving a
// live session's start keeps its markers at the moment they were made.
const detailsOpen = ref(false);
const detailsTitle = ref("");
const detailsVxid = ref("");
const detailsEventId = ref("");
const detailsStartDate = ref("");
const detailsStartTime = ref("");
const savingDetails = ref(false);
const detailsEvents = ref<PlayoutEvent[]>([]);
const loadingDetailsEvents = ref(false);

// The inputs only hold minutes: an untouched start sends the exact original.
const detailsStart = computed(() => {
    const original = session.value?.clockStart;
    if (
        original &&
        detailsStartDate.value === osloDateInput(timestampDate(original)) &&
        detailsStartTime.value === osloTimeInput(timestampDate(original))
    )
        return original;
    const d = osloToDate(detailsStartDate.value, detailsStartTime.value);
    return d ? timestampFromDate(d) : undefined;
});
const canSaveDetails = computed(() =>
    isLive.value
        ? !!detailsStart.value && !!detailsEventId.value
        : !!detailsVxid.value.trim(),
);

async function openDetails() {
    const s = session.value;
    if (!s) return;
    detailsTitle.value = s.title;
    detailsVxid.value = s.VXID;
    detailsEventId.value = s.playoutEventId;
    const start = s.clockStart ? timestampDate(s.clockStart) : new Date();
    detailsStartDate.value = osloDateInput(start);
    detailsStartTime.value = osloTimeInput(start);
    detailsOpen.value = true;
    if (!isLive.value || detailsEvents.value.length) return;
    loadingDetailsEvents.value = true;
    try {
        detailsEvents.value = (await api.listPlayoutEvents({})).events;
    } catch {
        toaster.create({ title: t("editorial.importFailed"), type: "error" });
    } finally {
        loadingDetailsEvents.value = false;
    }
}

async function saveDetails() {
    if (!canSaveDetails.value || savingDetails.value) return;
    savingDetails.value = true;
    try {
        const s = await api.updateEditorialSessionInfo({
            id: sessionId.value,
            title: detailsTitle.value.trim(),
            VXID: detailsVxid.value.trim(),
            playoutEventId: detailsEventId.value,
            clockStart: isLive.value ? detailsStart.value : undefined,
        });
        previewUrl.value = previewSrc(s.previewUrl);
        await applyServerSession(s);
        detailsOpen.value = false;
        toaster.create({ title: t("editorial.saved"), type: "success" });
    } catch (e) {
        toaster.create({
            title: t("editorial.saveFailed"),
            description: e instanceof ConnectError ? e.rawMessage : undefined,
            type: "error",
        });
    } finally {
        savingDetails.value = false;
    }
}

// ── Import merge ──────────────────────────────────────────
// A second import is usually a retry after correcting the window, so appending
// would double the table. Ask, but only when there's something to replace.
const importMergeOpen = ref(false);
const pendingImport = ref<Row[]>([]);
const importedRowCount = computed(
    () => rows.value.filter((r) => r.source === "import").length,
);

function applyImport(markers: EditorialMarker[]) {
    const incoming = markers.map(toRow);
    if (importedRowCount.value === 0) {
        commitImport(incoming, false);
        return;
    }
    pendingImport.value = incoming;
    importMergeOpen.value = true;
}

function commitImport(incoming: Row[], replace: boolean) {
    if (replace) {
        rows.value = rows.value.filter((r) => r.source !== "import");
        selectedKeys.value = new Set();
    }
    rows.value.push(...incoming);
    dirty.value = true;
    toaster.create({
        title: t("editorial.importedCount", { n: incoming.length }),
        type: "success",
    });
}

function resolveImportMerge(replace: boolean) {
    importMergeOpen.value = false;
    commitImport(pendingImport.value, replace);
    pendingImport.value = [];
}

const playoutPickerOpen = ref(false);
const playoutEvents = ref<PlayoutEvent[]>([]);
const loadingPlayoutEvents = ref(false);

// ── Recording window ──────────────────────────────────────
// A Playout event covers a whole conference, so the import needs this
// recording's span. The server derives it from the file name — a convention,
// not a guarantee — so it's shown: a wrong window imports the wrong meeting.
const recWindow = ref<GetRecordingWindowResponse>();
const loadingRecWindow = ref(false);
const recAdjusting = ref(false);
const recDate = ref("");
const recStartTime = ref("");
const recEndTime = ref("");

// No usable duration, so an end can't be inferred and must be entered.
const recNeedsEnd = computed(() => (recWindow.value?.durationMs ?? 0n) === 0n);

const osloTime = new Intl.DateTimeFormat("en-GB", {
    timeZone: "Europe/Oslo",
    timeStyle: "short",
});

function formatDuration(ms: number): string {
    const minutes = Math.round(ms / 60000);
    const h = Math.floor(minutes / 60);
    const m = minutes % 60;
    return h > 0 ? `${h}h${String(m).padStart(2, "0")}m` : `${m}m`;
}

// "22 Sept 2026, 14:45–16:38 (1h53m)"
const recWindowSummary = computed(() => {
    const w = recWindow.value;
    if (!w?.start || !w?.end) return "";
    const start = timestampDate(w.start);
    const end = timestampDate(w.end);
    return `${formatDateTime(w.start)}-${osloTime.format(end)} (${formatDuration(
        end.getTime() - start.getTime(),
    )})`;
});

// Until the editor sets an end themselves, it follows the start so moving the
// start doesn't silently shorten the window.
const recEndEdited = ref(false);
let syncingEnd = false;
function setEndTime(value: string) {
    syncingEnd = true;
    recEndTime.value = value;
    syncingEnd = false;
}
watch(
    recEndTime,
    () => {
        if (!syncingEnd) recEndEdited.value = true;
    },
    { flush: "sync" },
);
watch([recDate, recStartTime], () => {
    const duration = Number(recWindow.value?.durationMs ?? 0n);
    if (recEndEdited.value || !duration) return;
    const start = osloToDate(recDate.value, recStartTime.value);
    if (start)
        setEndTime(osloTime.format(new Date(start.getTime() + duration)));
});

// Splits a window into the inputs, in Oslo time to match what's shown.
function fillRecInputs(w?: GetRecordingWindowResponse) {
    const start = w?.start ? timestampDate(w.start) : undefined;
    const end = w?.end ? timestampDate(w.end) : undefined;
    recDate.value = start ? osloDateInput(start) : "";
    recStartTime.value = start ? osloTime.format(start) : "";
    setEndTime(end ? osloTime.format(end) : "");
    // A stored end that isn't just start + duration was chosen deliberately;
    // don't let the follow-the-start rule overwrite it.
    const duration = Number(w?.durationMs ?? 0n);
    recEndEdited.value = Boolean(
        start &&
        end &&
        duration &&
        Math.abs(end.getTime() - start.getTime() - duration) > 60_000,
    );
}

async function loadRecordingWindow(vxid = "") {
    loadingRecWindow.value = true;
    recAdjusting.value = false;
    recWindow.value = undefined;
    try {
        const w = await api.getRecordingWindow({
            sessionId: sessionId.value,
            VXID: vxid,
        });
        recWindow.value = w;
        fillRecInputs(w);
        // Nothing to confirm without a window — ask straight away.
        if (!w.start) recAdjusting.value = true;
    } catch (e) {
        toaster.create({
            title: t("editorial.importFailed"),
            description: e instanceof Error ? e.message : undefined,
            type: "error",
        });
        recAdjusting.value = true;
    } finally {
        loadingRecWindow.value = false;
    }
}

// Secondary/destructive actions live in the overflow menu; Save stays primary.
const menuItems = computed(() => [
    {
        value: "export",
        label: t("editorial.exportExcel"),
        icon: "tabler:file-spreadsheet",
        disabled: exporting.value,
    },
    ...(isLive.value && canLive.value
        ? [
              {
                  value: "attach",
                  label: t("editorial.sendToMediabanken"),
                  icon: "tabler:upload",
                  disabled: mutationInProgress.value,
              },
          ]
        : []),
    ...(!isLive.value && session.value?.VXID && canLive.value
        ? [
              {
                  value: "chapters",
                  label: t("editorial.saveChapters"),
                  icon: "tabler:list-details",
                  disabled: mutationInProgress.value,
              },
          ]
        : []),
    ...(effectiveMode.value === "edit" && !isLive.value
        ? [
              {
                  value: "import",
                  label: t("editorial.importVidispine"),
                  icon: "tabler:download",
                  disabled: mutationInProgress.value,
              },
              {
                  value: "import-playout",
                  label: t("editorial.importPlayout"),
                  icon: "tabler:download",
                  disabled: mutationInProgress.value,
              },
          ]
        : []),
    ...(perms.isEditorialAdmin.value
        ? [
              {
                  value: "details",
                  label: t("editorial.editDetails"),
                  icon: "tabler:pencil",
                  // Saving reloads the session, which would drop unsaved edits.
                  disabled: mutationInProgress.value || dirty.value,
              },
              {
                  value: "delete",
                  label: t("editorial.delete"),
                  icon: "tabler:trash",
                  intent: "danger" as const,
              },
          ]
        : []),
]);
function onMenuSelect(value: string) {
    if (value === "delete") deleteOpen.value = true;
    else if (value === "details") void openDetails();
    else if (value === "import") void importMarkers();
    else if (value === "import-playout") void openPlayoutPicker();
    else if (value === "attach") openAttach();
    else if (value === "export") void exportExcel();
    else if (value === "chapters") chaptersOpen.value = true;
}

// ── Save chapters to Mediabanken ──────────────────────────
// Writes the saved markers to the asset as Cantemo subclips, replacing the
// ones an earlier save wrote; chapters made by hand in Cantemo stay.
const chaptersOpen = ref(false);
const savingChapters = ref(false);

async function saveChapters() {
    if (savingChapters.value) return;
    savingChapters.value = true;
    try {
        const res = await api.exportEditorialChapters({ id: sessionId.value });
        chaptersOpen.value = false;
        toaster.create({
            title: t("editorial.chaptersSaved", { n: res.written }),
            description: [
                res.removed
                    ? t("editorial.chaptersReplaced", { n: res.removed })
                    : "",
                res.skipped
                    ? t("editorial.chaptersSkipped", { n: res.skipped })
                    : "",
            ]
                .filter(Boolean)
                .join(" "),
            type: "success",
        });
    } catch (e) {
        toaster.create({
            title: t("editorial.chaptersFailed"),
            description: e instanceof Error ? e.message : undefined,
            type: "error",
        });
    } finally {
        savingChapters.value = false;
    }
}

// ── Excel export ──────────────────────────────────────────
// The server builds the workbook from the saved session, so unsaved edits
// aren't in it; say so rather than export something that looks current.
const exporting = ref(false);

async function exportExcel() {
    if (exporting.value) return;
    exporting.value = true;
    try {
        const res = await api.exportEditorialSession({
            id: sessionId.value,
            language: locale.value,
        });
        const blob = new Blob([res.data as BlobPart], {
            type: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
        });
        const url = URL.createObjectURL(blob);
        const a = document.createElement("a");
        a.href = url;
        a.download = res.filename;
        a.click();
        URL.revokeObjectURL(url);
        if (dirty.value) {
            toaster.create({
                title: t("editorial.exportedSavedOnly"),
                type: "info",
            });
        }
    } catch {
        toaster.create({ title: t("editorial.exportFailed"), type: "error" });
    } finally {
        exporting.value = false;
    }
}

async function openPlayoutPicker() {
    if (mutationInProgress.value) return;
    playoutPickerOpen.value = true;
    loadingPlayoutEvents.value = true;
    void loadRecordingWindow();
    try {
        const res = await api.listPlayoutEvents({});
        playoutEvents.value = res.events;
    } catch {
        toaster.create({ title: t("editorial.importFailed"), type: "error" });
        playoutPickerOpen.value = false;
    } finally {
        loadingPlayoutEvents.value = false;
    }
}

// The window typed into the adjust inputs, or an empty one when they weren't
// opened (the server then derives it). undefined: invalid, already reported.
function adjustedWindow(): { start?: Date; end?: Date } | undefined {
    if (!recAdjusting.value) return {};
    const invalid = () => {
        toaster.create({
            title: t("editorial.recordingWindowInvalid"),
            type: "error",
        });
        return undefined;
    };
    const start = osloToDate(recDate.value, recStartTime.value);
    if (!start) return invalid();
    let end: Date | undefined;
    if (recEndTime.value.trim()) {
        end = osloToDate(recDate.value, recEndTime.value);
        if (!end) return invalid();
        // An earlier end means the recording ran past midnight.
        if (end <= start) end = new Date(end.getTime() + 86400000);
    } else if (recNeedsEnd.value) {
        return invalid();
    }
    return { start, end };
}

function selectPlayoutEvent(eventId: string) {
    // Only send a window if the inputs were opened; otherwise the server
    // re-derives it, keeping the untouched case at two clicks.
    const range = adjustedWindow();
    if (!range) return;
    playoutPickerOpen.value = false;
    void importPlayoutMarkers(eventId, range.start, range.end);
}

async function importMarkers() {
    if (mutationInProgress.value) return;
    importing.value = true;
    try {
        const res = await api.importEditorialMarkers({ id: sessionId.value });
        applyImport(res.markers);
    } catch {
        toaster.create({ title: t("editorial.importFailed"), type: "error" });
    } finally {
        importing.value = false;
    }
}

async function importPlayoutMarkers(
    eventId: string,
    recordingStart?: Date,
    recordingEnd?: Date,
) {
    if (mutationInProgress.value) return;
    importingPlayout.value = true;
    try {
        const res = await api.importEditorialMarkersFromPlayout({
            id: sessionId.value,
            eventId,
            recordingStart: recordingStart
                ? timestampFromDate(recordingStart)
                : undefined,
            recordingEnd: recordingEnd
                ? timestampFromDate(recordingEnd)
                : undefined,
        });
        applyImport(res.markers);
    } catch (e) {
        // Surface the server's specific reason, a bare "import failed" would
        // leave the editor with no way to act on it.
        toaster.create({
            title: t("editorial.importFailed"),
            description: e instanceof Error ? e.message : undefined,
            type: "error",
        });
    } finally {
        importingPlayout.value = false;
    }
}

async function save() {
    if (mutationInProgress.value) return;
    saving.value = true;
    try {
        const s = await api.saveEditorialSession({
            id: sessionId.value,
            title: title.value,
            markers: rows.value.map((r, i) => ({
                id: r.id,
                sortOrder: i,
                name: r.name,
                contributorList: r.contributorList,
                bibleVerses: r.bibleVerses,
                comment: r.comment,
                type: r.type,
                startMs: BigInt(startMsOf(r)),
                endMs: BigInt(endMsOf(r)),
                publishBmm: r.publishBmm,
                publishBcc: r.publishBcc,
                source: r.source,
                playoutKey: r.playoutKey,
            })),
        });
        await applyServerSession(s);
        toaster.create({ title: t("editorial.saved"), type: "success" });
    } catch {
        toaster.create({ title: t("editorial.saveFailed"), type: "error" });
    } finally {
        saving.value = false;
        releaseHeldSession();
    }
}

async function remove() {
    try {
        await api.deleteEditorialSession({ id: sessionId.value });
        dirty.value = false;
        deleteOpen.value = false;
        toaster.create({ title: t("editorial.deleted"), type: "success" });
        await navigateTo("/editorial/");
    } catch {
        toaster.create({ title: t("editorial.saveFailed"), type: "error" });
    }
}

onBeforeRouteLeave(() => {
    if (canLive.value && dirty.value) {
        return window.confirm(t("editorial.unsavedWarning"));
    }
});
</script>

<template>
    <div v-if="!perms.canUseEditorial.value" class="py-16 text-center">
        <p class="text-body-2 text-text-muted">{{ t("noPermissions") }}</p>
    </div>

    <div
        v-else
        class="mx-auto w-full max-w-[1700px] px-4 py-6"
        :class="effectiveMode === 'simple' ? 'large-type' : ''"
    >
        <NuxtLink
            to="/editorial/"
            class="text-caption-1 text-text-hint hover:text-text-default mb-4 inline-flex items-center gap-1"
        >
            <Icon name="tabler:chevron-left" class="size-4" />
            {{ t("editorial.backToList") }}
        </NuxtLink>

        <div v-if="loading" class="flex flex-col gap-2">
            <DesignSkeleton v-for="i in 6" :key="i" class="h-10 rounded-xl" />
        </div>

        <p
            v-else-if="notFound"
            class="text-body-3 text-text-hint py-16 text-center"
        >
            {{ t("editorial.loadFailed") }}
        </p>

        <template v-else>
            <div
                class="mb-4 flex flex-col gap-x-8 gap-y-4 md:flex-row md:items-start md:justify-between"
            >
                <div class="max-w-xl min-w-0 md:flex-1">
                    <DesignInput
                        v-if="effectiveMode === 'edit'"
                        v-model="title"
                        data-session-title
                        :placeholder="session?.VXID"
                        @focusin="titleBeforeEdit = title"
                        @change="persistTitle"
                    />
                    <div v-else class="flex min-w-0 items-center gap-3">
                        <h1 class="text-heading-2 text-text-default truncate">
                            {{
                                title ||
                                session?.VXID ||
                                t("editorial.untitled")
                            }}
                        </h1>
                        <DesignBadge v-if="isLive" variant="warning">
                            {{ t("editorial.live") }}
                        </DesignBadge>
                    </div>
                    <p v-if="isLive" class="text-caption-1 text-text-hint mt-1">
                        {{ t("editorial.notInMediabanken") }}
                    </p>
                    <p
                        v-else-if="title && title !== session?.VXID"
                        class="text-caption-1 text-text-hint mt-1"
                    >
                        {{ session?.VXID }}
                    </p>
                    <p
                        v-if="session?.updatedAt"
                        class="text-caption-1 text-text-hint mt-1"
                    >
                        {{
                            t("editorial.lastUpdated", {
                                date: formatDateTime(session.updatedAt),
                            })
                        }}
                    </p>
                </div>
                <!--
                    A fixed width and one detail line per approval that is
                    always there, so ticking a box doesn't move anything. The
                    width is in em of the detail text, so it grows with the
                    simple view's larger type and the line still fits.
                -->
                <div
                    role="group"
                    :aria-label="t('editorial.approvals')"
                    class="text-caption-1 flex shrink-0 flex-col gap-3 md:w-[27em]"
                >
                    <DesignCheckbox
                        v-for="key in APPROVAL_KEYS"
                        :key="key"
                        class="w-full"
                        :model-value="isApproved(key)"
                        :label="t(`editorial.${key}Approval`)"
                        @update:model-value="onApprovalToggle(key, $event)"
                    >
                        <template #description>
                            <span
                                v-if="approvalLines[key].status"
                                class="block truncate"
                            >
                                {{ approvalLines[key].status }}
                            </span>
                            <!--
                                Only the address gives way, cut off with an
                                ellipsis (all of it on hover), so the date
                                stays readable in a narrow column.
                            -->
                            <i18n-t
                                v-else
                                keypath="editorial.approvedBy"
                                tag="span"
                                class="flex min-w-0 whitespace-pre"
                            >
                                <template #name>
                                    <DesignTooltip
                                        :content="approvalLines[key].email"
                                    >
                                        <span class="min-w-0 truncate">
                                            {{ approvalLines[key].email }}
                                        </span>
                                    </DesignTooltip>
                                </template>
                                <template #date>
                                    {{ approvalLines[key].date }}
                                </template>
                            </i18n-t>
                        </template>
                    </DesignCheckbox>
                </div>
            </div>

            <div
                v-if="!loading && !notFound"
                class="mb-6 flex flex-wrap items-center gap-3"
            >
                <DesignSegmentGroup
                    v-if="canLive && !isPhone"
                    v-model="modeModel"
                    :items="modeItems"
                    class="border-border-1 border"
                />
                <DesignButton
                    v-if="isLive && canLive"
                    size="large"
                    icon="tabler:plus"
                    class="grow md:grow-0"
                    :loading="marking"
                    :title="t('editorial.markNowHint')"
                    @click="markNow"
                >
                    {{ t("editorial.markNow") }}
                    <span
                        class="text-caption-2 rounded-md border border-current px-1.5 opacity-70"
                        >M / Enter</span
                    >
                </DesignButton>
                <!--
                    Next to Mark now on a phone, where the status row below
                    wraps; last in the toolbar on wider screens.
                -->
                <div class="flex max-md:ml-auto md:order-last">
                    <DesignMenu
                        :items="menuItems"
                        :trigger-label="t('editorial.moreActions')"
                        @select="onMenuSelect"
                    />
                </div>
                <div
                    class="flex flex-wrap items-center gap-3 max-md:w-full md:ml-auto"
                >
                    <div
                        v-if="others.length"
                        class="flex -space-x-1.5"
                        :aria-label="
                            t('editorial.othersHere', {
                                names: others
                                    .map((p) => displayName(p.email))
                                    .join(', '),
                            })
                        "
                    >
                        <span
                            v-for="p in others"
                            :key="p.clientId"
                            :title="displayName(p.email)"
                            class="bg-primary-default text-on-primary text-caption-2 ring-surface-default flex size-7 items-center justify-center rounded-full ring-2"
                        >
                            {{ initials(p.email) }}
                        </span>
                    </div>
                    <span
                        class="text-caption-1 flex items-center gap-1.5"
                        :class="
                            liveConnected
                                ? 'text-text-hint'
                                : 'text-semantic-warning'
                        "
                        :title="
                            [
                                liveConnected
                                    ? t('editorial.connectedHint')
                                    : t('editorial.reconnectingHint'),
                                isLive && canLive ? clockInSync : '',
                            ]
                                .filter(Boolean)
                                .join(' · ')
                        "
                    >
                        <span
                            class="size-2 rounded-full"
                            :class="
                                liveConnected
                                    ? 'bg-semantic-success'
                                    : 'bg-semantic-warning'
                            "
                        />
                        {{
                            liveConnected
                                ? t("editorial.connected")
                                : t("editorial.reconnecting")
                        }}
                    </span>
                    <span
                        v-if="isLive && canLive && clockWarning"
                        class="text-caption-1 bg-semantic-warning/15 text-semantic-warning flex items-center gap-1.5 rounded-full px-2.5 py-1"
                    >
                        <Icon name="tabler:clock-exclamation" class="size-4" />
                        {{ clockWarning }}
                    </span>
                    <template v-if="isLive && canLive && !holdsSync">
                        <span class="text-caption-1 text-text-hint">
                            {{ syncHolderLabel }}
                        </span>
                        <DesignButton
                            variant="tertiary"
                            size="small"
                            class="border-border-1 border"
                            @click="takeSync"
                        >
                            {{ t("editorial.takeOverSync") }}
                        </DesignButton>
                    </template>
                    <template v-if="isLive && holdsSync">
                        <span
                            class="text-caption-1 flex items-center gap-1.5"
                            :class="
                                syncFailed
                                    ? 'text-semantic-error'
                                    : 'text-text-hint'
                            "
                        >
                            <Icon
                                v-if="syncing"
                                name="svg-spinners:ring-resize"
                                class="size-4"
                            />
                            <Icon
                                v-else-if="syncFailed"
                                name="tabler:alert-triangle"
                                class="size-4"
                            />
                            <template v-if="syncing">
                                {{ t("editorial.syncing") }}
                            </template>
                            <template v-else-if="syncFailed">
                                {{ t("editorial.syncFailed") }}
                            </template>
                            <template v-else-if="lastSyncedAt">
                                {{
                                    t("editorial.syncStatus", {
                                        time: osloTime.format(
                                            new Date(lastSyncedAt),
                                        ),
                                        next: formatCountdown(nextSyncIn),
                                    })
                                }}
                            </template>
                        </span>
                        <DesignButton
                            variant="tertiary"
                            icon="tabler:refresh"
                            class="border-border-1 border"
                            :disabled="mutationInProgress"
                            @click="syncNow"
                        >
                            {{ t("editorial.syncNow") }}
                        </DesignButton>
                    </template>
                    <span
                        v-if="saveStatus !== 'idle'"
                        class="text-caption-1 flex items-center gap-1.5"
                        :class="
                            saveStatus === 'error'
                                ? 'text-semantic-error'
                                : 'text-text-hint'
                        "
                    >
                        <template v-if="saveStatus === 'saving'">
                            <Icon
                                name="svg-spinners:ring-resize"
                                class="size-4"
                            />
                            {{ t("editorial.saving") }}
                        </template>
                        <template v-else-if="saveStatus === 'saved'">
                            <Icon
                                name="tabler:check"
                                class="text-semantic-success size-4"
                            />
                            {{ t("editorial.saved") }}
                        </template>
                        <template v-else>
                            <Icon name="tabler:alert-triangle" class="size-4" />
                            {{ t("editorial.saveFailed") }}
                        </template>
                    </span>
                    <template v-if="canLive">
                        <DesignButton
                            v-if="batchEdit"
                            icon="tabler:device-floppy"
                            :loading="saving"
                            :disabled="importing || importingPlayout"
                            @click="save"
                        >
                            {{ t("editorial.save") }}
                        </DesignButton>
                    </template>
                </div>
            </div>

            <div
                v-if="othersEditing.length || remoteChanged"
                class="mb-4 flex flex-col gap-2"
            >
                <DesignBanner
                    v-if="othersEditing.length"
                    variant="warning"
                    icon="tabler:users"
                >
                    {{
                        t("editorial.otherIsEditing", {
                            name: othersEditing
                                .map((p) => displayName(p.email))
                                .join(", "),
                        })
                    }}
                </DesignBanner>
                <DesignBanner
                    v-if="remoteChanged"
                    variant="warning"
                    icon="tabler:alert-triangle"
                >
                    <div class="flex flex-wrap items-center gap-3">
                        <span class="grow">
                            {{ t("editorial.remoteChanged") }}
                        </span>
                        <DesignButton
                            variant="secondary"
                            size="small"
                            @click="discardAndReload"
                        >
                            {{ t("editorial.discardAndReload") }}
                        </DesignButton>
                    </div>
                </DesignBanner>
            </div>

            <div
                class="grid gap-6"
                :class="isLive ? '' : 'lg:grid-cols-[1fr_500px]'"
            >
                <div class="min-w-0">
                    <p
                        v-if="rows.length === 0"
                        class="text-body-3 text-text-hint bg-surface-indent rounded-2xl px-4 py-10 text-center"
                    >
                        {{
                            isLive
                                ? t("editorial.noMarkersLive")
                                : t("editorial.noMarkers")
                        }}
                    </p>
                    <!--
                        Floats over the page rather than sitting in the flow:
                        in-flow it pushed the table and the preview down every
                        time a row was ticked. Fixed also keeps it reachable
                        without scrolling back up a long import.
                    -->
                    <Transition
                        enter-active-class="transition duration-150 ease-out"
                        enter-from-class="translate-y-3 opacity-0"
                        leave-active-class="transition duration-100 ease-in"
                        leave-to-class="translate-y-3 opacity-0"
                    >
                        <div
                            v-if="
                                rows.length &&
                                effectiveMode === 'edit' &&
                                selectedCount
                            "
                            class="bg-surface-raise gradient-border shadow-resting fixed bottom-6 left-1/2 z-40 flex -translate-x-1/2 items-center gap-4 rounded-2xl py-2.5 pr-2.5 pl-5"
                        >
                            <p class="text-body-3 text-text-default">
                                {{
                                    t("editorial.selectedCount", {
                                        n: selectedCount,
                                    })
                                }}
                            </p>
                            <div class="flex items-center gap-2">
                                <DesignButton
                                    variant="tertiary"
                                    size="small"
                                    @click="toggleAll(false)"
                                >
                                    {{ t("editorial.clearSelection") }}
                                </DesignButton>
                                <DesignButton
                                    variant="primary"
                                    intent="danger"
                                    size="small"
                                    icon="tabler:trash"
                                    @click="removeSelected"
                                >
                                    {{ t("editorial.removeSelected") }}
                                </DesignButton>
                            </div>
                        </div>
                    </Transition>

                    <template v-if="rows.length && isPhone">
                        <p class="text-caption-1 text-text-hint mb-2">
                            {{
                                t("editorial.commentSummary", {
                                    n: rows.length,
                                    commented: rows.filter((r) => r.comment)
                                        .length,
                                })
                            }}
                        </p>
                        <EditorialMobileMarkerList
                            :session-id="sessionId"
                            :markers="mobileMarkers"
                            :can-edit="canEditDetails"
                            :type-items="typeItems"
                            @comment="onMobileComment"
                            @details="onMobileDetails"
                            @commenting="onMobileCommenting"
                            @title="onMobileTitle"
                            @publish="onMobilePublish"
                        />
                    </template>
                    <!--
                        Horizontal scroll for the edit table's dozen columns
                        only. It has to come off in simple view, because
                        overflow-x makes this a scroll container on BOTH axes
                        (the spec turns the other axis's `visible` into `auto`),
                        and the sticky headers below would then stick to a box
                        that never scrolls instead of to the page. Simple view's
                        five columns fit the width anyway.
                    -->
                    <div
                        v-else-if="rows.length"
                        :class="
                            effectiveMode === 'edit' ? 'overflow-x-auto' : ''
                        "
                    >
                        <table class="w-full border-separate border-spacing-0">
                            <!--
                                Parks under the app header, which is itself
                                sticky at the top; below its z-10, so the header
                                wins wherever they meet. The fill is the body's
                                own background (nuxt.config bodyAttrs) rather
                                than a surface token, so the row reads exactly
                                as it did unstuck — it is only there to stop the
                                rows showing through as they pass under.
                            -->
                            <thead
                                class="text-caption-1 text-text-hint text-left"
                                :class="
                                    effectiveMode === 'simple'
                                        ? '[&>tr>th]:sticky [&>tr>th]:top-[var(--header-height)] [&>tr>th]:z-[5] [&>tr>th]:bg-neutral-100 dark:[&>tr>th]:bg-neutral-950'
                                        : ''
                                "
                            >
                                <tr>
                                    <th
                                        v-if="effectiveMode === 'edit'"
                                        class="border-border-1 w-8 border-b py-2 pl-2 select-none"
                                    >
                                        <DesignCheckbox
                                            :model-value="allSelected"
                                            :aria-label="
                                                t('editorial.selectAll')
                                            "
                                            @update:model-value="toggleAll"
                                        />
                                    </th>
                                    <th
                                        v-if="!isLive"
                                        class="border-border-1 w-10 border-b py-2 pl-2"
                                    ></th>
                                    <th
                                        v-else
                                        class="border-border-1 border-b py-2 pl-3 font-normal"
                                    >
                                        {{ t("editorial.col.time") }}
                                    </th>
                                    <th
                                        class="border-border-1 border-b py-2 pr-2 pl-3 font-normal"
                                        :class="
                                            effectiveMode === 'simple'
                                                ? 'w-[42%]'
                                                : ''
                                        "
                                    >
                                        <template
                                            v-if="effectiveMode === 'edit'"
                                        >
                                            {{ t("editorial.col.title") }} /
                                            {{
                                                t("editorial.col.contributors")
                                            }}
                                        </template>
                                        <template v-else>
                                            {{ t("editorial.col.title") }}
                                        </template>
                                    </th>
                                    <th
                                        v-if="effectiveMode === 'edit'"
                                        class="border-border-1 border-b px-2 py-2 font-normal"
                                    >
                                        {{ t("editorial.col.type") }} /
                                        {{ t("editorial.col.bibleVerses") }}
                                    </th>
                                    <th
                                        v-if="effectiveMode === 'edit'"
                                        class="border-border-1 border-b px-2 py-2 font-normal"
                                    >
                                        <template v-if="!isLive">
                                            {{ t("editorial.col.inOut") }} /
                                        </template>
                                        {{ t("editorial.col.duration") }}
                                    </th>
                                    <th
                                        class="border-border-1 border-b px-2 py-2 font-normal"
                                    >
                                        {{ t("editorial.col.comment") }}
                                    </th>
                                    <th
                                        class="border-border-1 border-b px-2 py-2 text-center font-normal"
                                    >
                                        {{ t("editorial.col.publishBmm") }}
                                    </th>
                                    <th
                                        class="border-border-1 border-b px-2 py-2 text-center font-normal"
                                    >
                                        {{ t("editorial.col.publishBcc") }}
                                    </th>
                                    <th
                                        v-if="isLive"
                                        class="border-border-1 border-b px-2 py-2 font-normal"
                                    >
                                        {{ t("editorial.col.from") }}
                                    </th>
                                    <th
                                        v-if="effectiveMode === 'edit'"
                                        class="border-border-1 border-b py-2 pl-2"
                                    ></th>
                                </tr>
                            </thead>
                            <tbody>
                                <template
                                    v-for="(row, i) in rows"
                                    :key="row.key"
                                >
                                    <tr
                                        :data-row-key="row.key"
                                        class="[&>td]:border-border-1/50 transition-colors [&>td]:border-b"
                                        :class="[
                                            i === activeIndex
                                                ? 'bg-primary-default/10'
                                                : '',
                                            i === dragIndex ? 'opacity-40' : '',
                                            // the row I and O set
                                            effectiveMode === 'edit' &&
                                            i === currentIndex &&
                                            i !== activeIndex
                                                ? 'bg-surface-indent'
                                                : '',
                                            dragOverIndex === i &&
                                            dragIndex !== i
                                                ? '[&>td]:border-t-primary-default [&>td]:border-t'
                                                : '',
                                            // The title cell is the tall one once
                                            // Medvirkende rides under it, and
                                            // centring the rest against the whole
                                            // stack drops them below the title.
                                            // Topped out they line up with its
                                            // first line: the cells share py-2, so
                                            // the switches and the play button land
                                            // within a pixel or two of it.
                                            effectiveMode === 'simple'
                                                ? '[&>td]:align-top'
                                                : '',
                                        ]"
                                        @focusin="currentRowKey = row.key"
                                        @dragover.prevent="onDragOver(i)"
                                        @drop.prevent="onDrop(i)"
                                        @dragend="onDragEnd"
                                    >
                                        <td
                                            v-if="effectiveMode === 'edit'"
                                            class="py-2 pl-2 select-none"
                                            @mousedown.capture="noteModifier"
                                        >
                                            <DesignCheckbox
                                                :model-value="isSelected(row)"
                                                :title="
                                                    t('editorial.selectRowHint')
                                                "
                                                :aria-label="
                                                    t('editorial.selectRow')
                                                "
                                                @update:model-value="
                                                    setSelected(row, $event)
                                                "
                                            />
                                        </td>
                                        <td
                                            v-if="isLive"
                                            class="py-2 pl-3 whitespace-nowrap"
                                        >
                                            <DesignInput
                                                v-if="effectiveMode === 'edit'"
                                                v-model="row.start"
                                                data-field="start"
                                                class="w-28"
                                                @change="persistStart(row)"
                                            />
                                            <span
                                                v-else
                                                class="text-body-3 text-text-default tabular-nums"
                                            >
                                                {{ withoutMs(row.start) }}
                                            </span>
                                        </td>
                                        <td v-else class="py-2 pl-2">
                                            <DesignButton
                                                variant="tertiary"
                                                size="small"
                                                icon="tabler:player-play"
                                                :disabled="!previewUrl"
                                                class="border-border-1 border"
                                                @click="preview(row)"
                                            />
                                        </td>
                                        <td class="py-2 pr-2 pl-3">
                                            <div
                                                v-if="effectiveMode === 'edit'"
                                                class="flex min-w-56 flex-col gap-1.5"
                                            >
                                                <DesignInput
                                                    v-model="row.name"
                                                    data-field="name"
                                                    :placeholder="
                                                        t('editorial.col.title')
                                                    "
                                                    @focusin="
                                                        nameBeforeEdit =
                                                            row.name
                                                    "
                                                    @change="persistName(row)"
                                                />
                                                <EditorialContributorInput
                                                    :model-value="
                                                        row.contributorList
                                                    "
                                                    :session-id="sessionId"
                                                    data-field="contributors"
                                                    :placeholder="
                                                        t(
                                                            'editorial.col.contributors',
                                                        )
                                                    "
                                                    @update:model-value="
                                                        setContributors(
                                                            row,
                                                            $event,
                                                        )
                                                    "
                                                    @change="
                                                        persistLiveDetails(row)
                                                    "
                                                />
                                            </div>
                                            <!--
                                            Simple view wraps the title instead
                                            of truncating it, and stands the
                                            contributor — or failing that the
                                            type — in as the placeholder: most
                                            rows have no title at all, and what
                                            the row is belongs on the line
                                            reviewers scan rather than in a
                                            footnote under an empty box. Typing
                                            a title replaces it.
                                        -->
                                            <EditorialGrowingTextarea
                                                v-else
                                                v-model="row.name"
                                                data-field="name"
                                                :placeholder="
                                                    titlePlaceholder(row)
                                                "
                                                placeholder-is-value
                                                :aria-label="
                                                    t('editorial.col.title')
                                                "
                                                class="title-field"
                                                @focusin="
                                                    nameBeforeEdit = row.name
                                                "
                                                @change="persistName(row)"
                                            >
                                                <!-- with a title, the names and U26 go on the line below -->
                                                <template
                                                    v-if="
                                                        !row.name && hasU26(row)
                                                    "
                                                    #end
                                                >
                                                    <EditorialU26Badge />
                                                </template>
                                            </EditorialGrowingTextarea>
                                            <!--
                                            Medvirkende and Bibelvers ride under
                                            the title rather than taking columns
                                            of their own: both are empty on most
                                            rows, and a column that is blank
                                            most of the way down just holds the
                                            row apart. Read-only here; both are
                                            set in Edit mode.

                                            A line each, rather than joined: a
                                            talk can carry ten references, and
                                            run together the name was just the
                                            start of a long muted run. Three
                                            steps down from the title: the name
                                            keeps the full text colour and the
                                            heavier weight, since it is who the
                                            row is and what a reviewer scans
                                            for, while the references drop to
                                            the hint tone — ten of them wrap to
                                            three lines and would otherwise
                                            outweigh everything above them by
                                            sheer volume. Dimmer rather than
                                            smaller, because the people reading
                                            this need the size.

                                            The name is skipped where the title
                                            field is already standing it in as
                                            its placeholder.
                                        -->
                                            <p
                                                v-if="
                                                    effectiveMode ===
                                                        'simple' &&
                                                    row.name &&
                                                    row.contributors
                                                "
                                                class="text-body-3 text-text-default mt-1 flex items-baseline gap-1.5 px-3 font-medium"
                                            >
                                                {{ row.contributors }}
                                                <EditorialU26Badge
                                                    v-if="hasU26(row)"
                                                />
                                            </p>
                                            <p
                                                v-if="
                                                    effectiveMode ===
                                                        'simple' &&
                                                    row.bibleVerses
                                                "
                                                class="text-body-3 text-text-hint mt-0.5 px-3 tabular-nums"
                                            >
                                                {{ row.bibleVerses }}
                                            </p>
                                        </td>
                                        <td
                                            v-if="effectiveMode === 'edit'"
                                            class="px-2 py-2"
                                        >
                                            <div
                                                class="flex min-w-44 flex-col gap-1.5"
                                            >
                                                <DesignSelect
                                                    :model-value="row.type"
                                                    :items="typeItems"
                                                    @update:model-value="
                                                        row.type =
                                                            $event as string;
                                                        persistLiveDetails(row);
                                                    "
                                                />
                                                <DesignInput
                                                    v-model="row.bibleVerses"
                                                    data-field="bibleVerses"
                                                    :placeholder="
                                                        t(
                                                            'editorial.col.bibleVerses',
                                                        )
                                                    "
                                                    @change="
                                                        persistLiveDetails(row)
                                                    "
                                                />
                                            </div>
                                        </td>
                                        <td
                                            v-if="effectiveMode === 'edit'"
                                            class="px-2 py-2"
                                        >
                                            <div class="flex flex-col gap-1.5">
                                                <div
                                                    v-if="!isLive"
                                                    class="flex items-center gap-1"
                                                >
                                                    <DesignInput
                                                        v-model="row.start"
                                                        class="w-36 tabular-nums"
                                                        :placeholder="
                                                            t(
                                                                'editorial.col.in',
                                                            )
                                                        "
                                                        @change="
                                                            linkNeighbour(
                                                                i,
                                                                'start',
                                                            )
                                                        "
                                                    />
                                                    <span class="text-text-hint"
                                                        >–</span
                                                    >
                                                    <DesignInput
                                                        v-model="row.end"
                                                        class="w-36 tabular-nums"
                                                        :placeholder="
                                                            t(
                                                                'editorial.col.out',
                                                            )
                                                        "
                                                        @change="
                                                            linkNeighbour(
                                                                i,
                                                                'end',
                                                            )
                                                        "
                                                    />
                                                </div>
                                                <span
                                                    class="text-body-3 text-text-muted px-1 tabular-nums"
                                                >
                                                    {{ durationOf(row, i) }}
                                                </span>
                                            </div>
                                        </td>
                                        <td
                                            class="px-2 py-2"
                                            @focusin="
                                                commentBeforeEdit = row.comment;
                                                onCommentFocus(row);
                                            "
                                            @focusout="onCommentBlur"
                                            @change="persistComment(row)"
                                        >
                                            <DesignInput
                                                v-if="effectiveMode === 'edit'"
                                                v-model="row.comment"
                                                data-field="comment"
                                            />
                                            <!--
                                            The comment is the one thing every
                                            reviewer writes, and the notes run
                                            longer than the column — so in
                                            simple view it wraps rather than
                                            scrolling out of sight. No
                                            placeholder: the column header
                                            already says Kommentar, and
                                            repeating it down every row of the
                                            table only adds noise. The phone
                                            cards keep theirs — a card has no
                                            header to label the field.
                                        -->
                                            <EditorialGrowingTextarea
                                                v-else
                                                v-model="row.comment"
                                                data-field="comment"
                                                :aria-label="
                                                    t('editorial.col.comment')
                                                "
                                            />
                                            <p
                                                v-if="
                                                    row.id &&
                                                    commentingOn(row.id)
                                                "
                                                class="text-caption-2 text-text-hint mt-1 flex items-center gap-1"
                                            >
                                                <Icon
                                                    name="tabler:pencil"
                                                    class="size-3"
                                                />
                                                {{
                                                    t(
                                                        "editorial.isCommenting",
                                                        {
                                                            name: commentingOn(
                                                                row.id,
                                                            ),
                                                        },
                                                    )
                                                }}
                                            </p>
                                        </td>
                                        <td class="px-2 py-2">
                                            <div class="flex justify-center">
                                                <DesignSwitch
                                                    :model-value="
                                                        row.publishBmm
                                                    "
                                                    @update:model-value="
                                                        onPublishToggle(
                                                            row,
                                                            'bmm',
                                                            $event,
                                                        )
                                                    "
                                                />
                                            </div>
                                        </td>
                                        <td class="px-2 py-2">
                                            <div class="flex justify-center">
                                                <DesignSwitch
                                                    :model-value="
                                                        row.publishBcc
                                                    "
                                                    @update:model-value="
                                                        onPublishToggle(
                                                            row,
                                                            'bcc',
                                                            $event,
                                                        )
                                                    "
                                                />
                                            </div>
                                        </td>
                                        <td
                                            v-if="isLive"
                                            class="text-caption-1 text-text-muted px-2 py-2 whitespace-nowrap"
                                        >
                                            {{ sourceLabel(row) }}
                                        </td>
                                        <td
                                            v-if="effectiveMode === 'edit'"
                                            class="py-2 pl-2"
                                        >
                                            <div
                                                class="flex items-center gap-0.5"
                                            >
                                                <button
                                                    v-if="!isLive"
                                                    type="button"
                                                    :title="
                                                        t('editorial.reorder')
                                                    "
                                                    :aria-label="
                                                        t('editorial.reorder')
                                                    "
                                                    draggable="true"
                                                    class="text-text-hint hover:text-text-default hover:bg-surface-indent flex cursor-grab items-center rounded-2xl p-1.5 active:cursor-grabbing"
                                                    @dragstart="
                                                        onDragStart(i, $event)
                                                    "
                                                >
                                                    <Icon
                                                        name="tabler:grip-vertical"
                                                        class="size-4"
                                                    />
                                                </button>
                                                <DesignButton
                                                    variant="tertiary"
                                                    intent="danger"
                                                    size="small"
                                                    icon="tabler:trash"
                                                    @click="removeRow(i)"
                                                />
                                            </div>
                                        </td>
                                    </tr>
                                    <!--
                                    Time no section covers: a placeholder, not
                                    a row, until it is made into one.
                                -->
                                    <tr v-if="gapAfter(i)">
                                        <td
                                            colspan="99"
                                            class="border-border-1/50 border-b px-2 py-1.5"
                                        >
                                            <div
                                                class="border-border-1 text-caption-1 text-text-hint flex items-center gap-3 rounded-lg border border-dashed px-3 py-1"
                                            >
                                                <Icon
                                                    name="tabler:arrows-horizontal"
                                                    class="size-4"
                                                />
                                                <span class="tabular-nums">
                                                    {{ t("editorial.gap") }} ·
                                                    {{
                                                        displayMs(
                                                            gapAfter(i)!
                                                                .startMs,
                                                        )
                                                    }}
                                                    –
                                                    {{
                                                        displayMs(
                                                            gapAfter(i)!.endMs,
                                                        )
                                                    }}
                                                    ({{
                                                        formatMs(
                                                            gapAfter(i)!.endMs -
                                                                gapAfter(i)!
                                                                    .startMs,
                                                            true,
                                                        )
                                                    }})
                                                </span>
                                                <DesignButton
                                                    variant="tertiary"
                                                    size="small"
                                                    icon="tabler:plus"
                                                    class="ml-auto"
                                                    @click="fillGap(i)"
                                                >
                                                    {{ t("editorial.fillGap") }}
                                                </DesignButton>
                                            </div>
                                        </td>
                                    </tr>
                                </template>
                            </tbody>
                        </table>
                    </div>

                    <DesignButton
                        v-if="effectiveMode === 'edit' && !isLive"
                        variant="tertiary"
                        icon="tabler:plus"
                        class="mt-3"
                        @click="addRow"
                    >
                        {{ t("editorial.addRow") }}
                    </DesignButton>
                    <p
                        v-if="effectiveMode === 'edit' && rows.length"
                        class="text-caption-1 text-text-hint mt-2"
                    >
                        {{
                            isLive
                                ? t("editorial.inOutKeysLive")
                                : t("editorial.inOutKeys")
                        }}
                    </p>
                </div>
                <div v-if="hasPreview">
                    <div
                        class="gradient-border shadow-resting sticky top-[calc(var(--header-height)+1rem)] overflow-hidden rounded-2xl"
                    >
                        <div
                            class="bg-surface-indent aspect-video overflow-hidden"
                        >
                            <video
                                v-if="previewUrl"
                                ref="videoEl"
                                :src="previewUrl"
                                controls
                                class="h-full w-full"
                                @timeupdate="onTimeUpdate"
                            />
                            <div
                                v-else
                                class="text-text-hint flex h-full items-center justify-center"
                            >
                                <Icon name="tabler:video-off" class="size-8" />
                            </div>
                        </div>
                        <div
                            v-if="activeMarker"
                            class="bg-surface-default border-border-1 border-t px-4 py-4"
                        >
                            <div
                                class="flex items-center justify-between gap-3"
                            >
                                <span
                                    class="text-title-2 text-text-default truncate"
                                >
                                    {{ activeMarker.name || "—" }}
                                </span>
                                <DesignBadge v-if="activeMarker.type">
                                    {{ typeLabel(activeMarker.type) }}
                                </DesignBadge>
                            </div>
                            <p
                                v-if="activeMarker.contributors"
                                class="text-body-3 text-text-muted mt-1 truncate"
                            >
                                {{ activeMarker.contributors }}
                            </p>
                            <DesignSlider
                                v-model="scrubMs"
                                :min="startMsOf(activeMarker)"
                                :max="endMsOf(activeMarker)"
                                :step="100"
                                class="mt-3 mb-2 flex-1"
                            />
                            <div
                                class="flex items-center justify-between gap-2"
                            >
                                <span
                                    class="text-caption-1 text-text-muted tabular-nums"
                                >
                                    {{ formatMs(scrubMs) }}
                                </span>
                                <span
                                    class="text-caption-1 text-text-muted tabular-nums"
                                >
                                    {{ withoutMs(activeMarker.end) }}
                                </span>
                            </div>
                        </div>
                    </div>
                </div>
            </div>
        </template>
    </div>

    <DesignDialog
        v-model:open="importMergeOpen"
        :title="t('editorial.importMergeTitle')"
        :description="
            t('editorial.importMergeMessage', {
                existing: importedRowCount,
                incoming: pendingImport.length,
            })
        "
    >
        <div class="flex justify-end gap-2">
            <DesignButton
                variant="secondary"
                @click="resolveImportMerge(false)"
            >
                {{ t("editorial.importMergeAdd") }}
            </DesignButton>
            <DesignButton variant="primary" @click="resolveImportMerge(true)">
                {{ t("editorial.importMergeReplace") }}
            </DesignButton>
        </div>
    </DesignDialog>

    <DesignDialog
        v-model:open="chaptersOpen"
        :title="t('editorial.saveChapters')"
        :description="
            t('editorial.saveChaptersMessage', {
                n: rows.length,
                vxid: session?.VXID ?? '',
            })
        "
    >
        <div class="flex flex-col gap-4">
            <DesignBanner
                v-if="dirty"
                variant="warning"
                icon="tabler:alert-triangle"
            >
                {{ t("editorial.saveChaptersUnsaved") }}
            </DesignBanner>
            <div class="flex justify-end gap-2">
                <DesignButton variant="secondary" @click="chaptersOpen = false">
                    {{ t("editorial.cancel") }}
                </DesignButton>
                <DesignButton
                    icon="tabler:upload"
                    :loading="savingChapters"
                    :disabled="dirty"
                    @click="saveChapters"
                >
                    {{ t("editorial.saveChapters") }}
                </DesignButton>
            </div>
        </div>
    </DesignDialog>

    <DesignDialog
        v-model:open="detailsOpen"
        :title="t('editorial.editDetails')"
        :size="isLive ? 'lg' : undefined"
    >
        <template #default="{ initialFocus }">
            <form class="flex flex-col gap-4" @submit.prevent="saveDetails">
                <DesignInput
                    :ref="initialFocus"
                    v-model="detailsTitle"
                    :label="t('editorial.titleLabel')"
                />
                <DesignInput
                    v-if="!isLive"
                    v-model="detailsVxid"
                    :label="t('editorial.vxidLabel')"
                    placeholder="VX-123456"
                />
                <template v-else>
                    <div class="flex flex-wrap gap-3">
                        <DesignInput
                            v-model="detailsStartDate"
                            type="date"
                            :label="t('editorial.meetingDate')"
                            class="min-w-40 grow"
                        />
                        <DesignInput
                            v-model="detailsStartTime"
                            placeholder="HH:MM"
                            :invalid="
                                !!detailsStartTime &&
                                !isClockTime(detailsStartTime)
                            "
                            :label="t('editorial.meetingStart')"
                            class="min-w-28 grow"
                        />
                    </div>
                    <p class="text-caption-1 text-text-hint">
                        {{ t("editorial.editStartHint") }}
                    </p>
                    <p class="text-caption-1 text-text-muted">
                        {{ t("editorial.playoutEventLabel") }}
                    </p>
                    <EditorialPlayoutEventList
                        :events="detailsEvents"
                        :loading="loadingDetailsEvents"
                        :selected-id="detailsEventId"
                        @select="detailsEventId = $event.id"
                    />
                </template>
                <div class="flex justify-end gap-2">
                    <DesignButton
                        variant="secondary"
                        type="button"
                        @click="detailsOpen = false"
                    >
                        {{ t("editorial.cancel") }}
                    </DesignButton>
                    <DesignButton
                        type="submit"
                        :loading="savingDetails"
                        :disabled="!canSaveDetails"
                    >
                        {{ t("editorial.save") }}
                    </DesignButton>
                </div>
            </form>
        </template>
    </DesignDialog>

    <DesignDialog
        v-model:open="deleteOpen"
        :title="t('editorial.deleteConfirmTitle')"
        :description="t('editorial.deleteConfirmMessage')"
    >
        <div class="flex justify-end gap-2">
            <DesignButton variant="secondary" @click="deleteOpen = false">
                {{ t("editorial.cancel") }}
            </DesignButton>
            <DesignButton variant="primary" intent="danger" @click="remove">
                {{ t("editorial.delete") }}
            </DesignButton>
        </div>
    </DesignDialog>

    <!--
        Shared by the Playout import and "Send to Mediabanken": both need the
        recording's window on the wall clock, and both let the editor fix it.
    -->
    <DesignDialog
        v-model:open="windowDialogOpen"
        :title="
            attachOpen
                ? t('editorial.sendToMediabanken')
                : t('editorial.selectPlayoutEvent')
        "
        size="lg"
    >
        <div class="flex flex-col gap-3">
            <template v-if="attachOpen">
                <p class="text-body-3 text-text-muted">
                    {{ t("editorial.attachDescription") }}
                </p>
                <form
                    class="flex items-end gap-2"
                    @submit.prevent="lookUpAttachWindow"
                >
                    <DesignInput
                        v-model="attachVxid"
                        :label="t('editorial.recordingVxid')"
                        placeholder="VX-123456"
                        class="grow"
                        @change="lookUpAttachWindow"
                    />
                    <DesignButton
                        type="submit"
                        variant="secondary"
                        :disabled="!attachVxid.trim()"
                    >
                        {{ t("editorial.lookUp") }}
                    </DesignButton>
                </form>
            </template>
            <!--
                The window the import will use. Above the list because picking
                an event imports at once — the only moment to catch a bad one.
            -->
            <div
                v-if="!attachOpen || attachLookedUp"
                class="flex flex-col gap-2"
            >
                <DesignSkeleton
                    v-if="loadingRecWindow"
                    class="h-16 rounded-xl"
                />

                <template v-else>
                    <div
                        v-if="recWindow?.start"
                        class="bg-surface-raise gradient-border shadow-resting flex items-center justify-between gap-4 rounded-xl px-4 py-2.5"
                    >
                        <div class="flex min-w-0 items-center gap-3">
                            <Icon
                                name="tabler:clock"
                                class="text-text-hint size-5 shrink-0"
                            />
                            <div class="min-w-0">
                                <p
                                    class="text-title-2 text-text-default truncate"
                                >
                                    {{ recWindowSummary }}
                                </p>
                                <p
                                    class="text-caption-1 text-text-hint truncate"
                                >
                                    {{
                                        recWindow.source === "manual"
                                            ? t(
                                                  "editorial.recordingWindowManual",
                                              )
                                            : t(
                                                  "editorial.recordingWindowFromMetadata",
                                              )
                                    }}
                                </p>
                            </div>
                        </div>
                        <DesignButton
                            v-if="!recAdjusting"
                            variant="tertiary"
                            size="small"
                            @click="recAdjusting = true"
                        >
                            {{ t("editorial.recordingWindowAdjust") }}
                        </DesignButton>
                    </div>

                    <DesignBanner
                        v-else
                        variant="warning"
                        icon="tabler:alert-triangle"
                    >
                        <div class="min-w-0">
                            <p>{{ t("editorial.recordingWindowUnknown") }}</p>
                            <p v-if="recWindow?.error" class="opacity-80">
                                {{ recWindow.error }}
                            </p>
                        </div>
                    </DesignBanner>

                    <div
                        v-if="recAdjusting"
                        class="bg-surface-indent flex flex-col gap-3 rounded-xl p-3"
                    >
                        <div class="flex flex-wrap gap-3">
                            <DesignInput
                                v-model="recDate"
                                type="date"
                                :label="t('editorial.recordingDate')"
                                class="min-w-40 grow"
                            />
                            <DesignInput
                                v-model="recStartTime"
                                placeholder="HH:MM"
                                :invalid="
                                    !!recStartTime && !isClockTime(recStartTime)
                                "
                                :label="t('editorial.recordingStartTime')"
                                class="min-w-28 grow"
                            />
                            <DesignInput
                                v-model="recEndTime"
                                placeholder="HH:MM"
                                :invalid="
                                    !!recEndTime && !isClockTime(recEndTime)
                                "
                                :label="t('editorial.recordingEndTime')"
                                class="min-w-28 grow"
                            />
                        </div>
                        <p class="text-caption-1 text-text-hint">
                            {{
                                attachOpen
                                    ? t("editorial.attachWindowHint")
                                    : t("editorial.recordingWindowHint")
                            }}
                        </p>
                    </div>
                </template>
            </div>

            <template v-if="attachOpen">
                <DesignBanner
                    v-if="markersOutsideRecording"
                    variant="warning"
                    icon="tabler:alert-triangle"
                >
                    {{
                        t("editorial.markersOutsideRecording", {
                            n: markersOutsideRecording,
                        })
                    }}
                </DesignBanner>
                <div class="flex justify-end gap-2">
                    <DesignButton
                        variant="secondary"
                        @click="attachOpen = false"
                    >
                        {{ t("editorial.cancel") }}
                    </DesignButton>
                    <DesignButton
                        :loading="attaching"
                        :disabled="
                            !attachLookedUp ||
                            attachLookedUp !== attachVxid.trim() ||
                            loadingRecWindow ||
                            (!recWindow?.start && !recAdjusting)
                        "
                        @click="attachRecording"
                    >
                        {{ t("editorial.attachRecording") }}
                    </DesignButton>
                </div>
            </template>
            <EditorialPlayoutEventList
                v-else
                :events="playoutEvents"
                :loading="loadingPlayoutEvents"
                @select="selectPlayoutEvent($event.id)"
            />
        </div>
    </DesignDialog>
</template>

<!--
    The simple view is the one the editorial reviewers sit with for hours, and
    several of them read it with tired eyes. Overriding the design system's
    type-scale tokens on this subtree lifts every size at once — including the
    text inside Design* components, which hard-code the token classes — instead
    of rewriting a class on each of the hundred-odd elements below. Edit mode
    keeps the Figma scale: it is a power-user view and needs the density.
-->
<style scoped>
.large-type {
    --text-heading-2: 36px;
    --text-heading-3: 25px;

    --text-title-1: 22px;
    --text-title-2: 20px;
    --text-title-3: 18px;

    --text-body-1: 21px;
    --text-body-2: 19px;
    --text-body-2--line-height: 1.35;
    --text-body-3: 17px;
    --text-body-3--line-height: 1.35;

    --text-caption-1: 14px;
    --text-caption-1--line-height: 1.4;
    --text-caption-2: 13px;
    --text-caption-2--line-height: 1.4;
}

/*
    The title carries the row, so it steps up once more above the body text
    around it. DesignInput hard-codes text-body-3 on its own input, so the
    token is the way in.
*/
.title-field {
    --text-body-3: 20px;
}
</style>
