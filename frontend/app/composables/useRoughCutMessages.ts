// Texts the Rough Cut Editor shows in more than one place: why a call failed
// and why a video can't be cut.
import { Code, ConnectError } from "@connectrpc/connect";
import type { RoughCutAsset } from "~~/src/gen/api/v1/api_pb";

export function useRoughCutMessages() {
    const { t } = useI18n();

    /** fallback, with the server's reason when it gave one
     * ("Couldn't save: …"). */
    function withReason(err: unknown, fallback: string): string {
        const msg = err instanceof ConnectError ? err.rawMessage : "";
        return msg ? `${fallback}: ${msg}` : fallback;
    }

    /** For a call about one video: "VX-… isn't in Mediabanken" when it
     * isn't, else fallback (with the server's reason when `reason`). */
    function lookupError(
        err: unknown,
        vxid: string,
        fallback: string,
        reason = false,
    ): string {
        if (ConnectError.from(err).code === Code.NotFound)
            return t("roughCut.notFound", { vxid });
        return reason ? withReason(err, fallback) : fallback;
    }

    /** Why the video can't be cut (no video, its frame rate), or "". */
    function unsupportedText(a: RoughCutAsset | undefined): string {
        return a?.unsupported
            ? t(`roughCut.unsupported.${a.unsupported}`, { fps: a.frameRate })
            : "";
    }

    return { withReason, lookupError, unsupportedText };
}
