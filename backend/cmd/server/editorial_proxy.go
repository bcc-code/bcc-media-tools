package main

import (
	apiv1 "bcc-media-tools/api/v1"
	"net/http"

	"github.com/bcc-code/mediabank-bridge/log"
)

// editorialPreviewHandler proxies a session's source video (proxyPreview).
//
// Keyed on the session rather than the VXID, so that being allowed to open the
// review stays what authorizes its video — the client never names an asset.
// GET /editorial/preview?session=<id>.
type editorialPreviewHandler struct {
	editorial    *EditorialAPI
	cantemoToken string
}

func (h editorialPreviewHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	email := emailFrom(r.Header)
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
	sess, err := h.editorial.queries.GetSession(r.Context(), id)
	if err != nil || sess.Vxid == "" {
		log.L.Debug().Err(err).Str("session", id).Msg("editorial: preview session not available")
		http.Error(w, "no preview", http.StatusNotFound)
		return
	}

	proxyPreview(w, r, h.editorial.cantemo, h.cantemoToken, sess.Vxid, "editorial")
}
