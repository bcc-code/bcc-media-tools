package main

import (
	apiv1 "bcc-media-tools/api/v1"
	"net/http"

	"github.com/bcc-code/mediabank-bridge/log"
)

// editorialPreviewHandler proxies a session's source video through the server,
// the way the transcription and Vault previews already do (see previewProxy).
//
// Keyed on the session rather than the VXID, so that being allowed to open the
// review stays what authorizes its video — the client never names an asset.
// GET /editorial/preview?session=<id>.
type editorialPreviewHandler struct {
	editorial *EditorialAPI
	previews  *previewProxy
}

func (h editorialPreviewHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	email := getEmailFromHttp(r)
	if email == "" || PermissionsForEmail(email).EditorialRole() < apiv1.EditorialReviewer {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	id := r.URL.Query().Get("session")
	if id == "" {
		http.Error(w, "missing session", http.StatusBadRequest)
		return
	}

	// A live session has no asset to preview yet, so it has no VXID either.
	sess, err := h.editorial.loadSession(r.Context(), id, "")
	if err != nil || sess.GetVXID() == "" {
		log.L.Debug().Err(err).Str("session", id).Msg("editorial: preview session not available")
		http.Error(w, "no preview", http.StatusNotFound)
		return
	}

	h.previews.serve(w, r, sess.GetVXID(), "editorial")
}
