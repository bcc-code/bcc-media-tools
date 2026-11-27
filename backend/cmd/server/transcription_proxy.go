package main

import (
	"net/http"
)

// transcriptionPreviewHandler proxies the source video for the transcription
// editor through the server. The upstream (Cantemo) host only resolves on the
// internal network, so handing its URL to the browser breaks for anyone whose
// DNS does not answer internally. It forwards the Range header so the <video>
// element can seek. GET /transcription/preview?vxid=VX-123.
type transcriptionPreviewHandler struct {
	transcription *TranscriptionAPI
	previews      *previewProxy
}

func (h transcriptionPreviewHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	vxID := r.URL.Query().Get("vxid")
	if vxID == "" {
		http.Error(w, "missing vxid", http.StatusBadRequest)
		return
	}

	// Same policy as the transcription RPCs: admins always, volunteers only
	// while the asset is shared for editing.
	if err := h.transcription.authorize(getEmailFromHttp(r), vxID); err != nil {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	h.previews.serve(w, r, vxID, "transcription")
}
