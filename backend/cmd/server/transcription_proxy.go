package main

import (
	"net/http"
)

// transcriptionPreviewHandler proxies the source video for the transcription
// editor (proxyPreview). GET /transcription/preview?vxid=VX-123.
type transcriptionPreviewHandler struct {
	transcription *TranscriptionAPI
	cantemoToken  string
}

func (h transcriptionPreviewHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	vxID := r.URL.Query().Get("vxid")
	if vxID == "" {
		http.Error(w, "missing vxid", http.StatusBadRequest)
		return
	}

	// Same policy as the transcription RPCs: admins always, volunteers only
	// while the asset is shared for editing.
	if err := h.transcription.authorize(emailFrom(r.Header), vxID); err != nil {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	proxyPreview(w, r, h.transcription.cantemoClient, h.cantemoToken, vxID, "transcription")
}
