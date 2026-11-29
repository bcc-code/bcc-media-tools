package main

import (
	"io"
	"net/http"

	"github.com/bcc-code/bcc-media-flows/services/cantemo"
	"github.com/bcc-code/mediabank-bridge/log"
)

// proxyPreview streams vxID's preview video from Cantemo through the server.
// The browser can't load it directly: the upstream wants an Auth-Token header
// the browser will not send, and its host only resolves on the internal
// network, so a <video> pointed straight at it fails with "no video with
// supported format and MIME type found". Range is forwarded so the element
// can seek. tool names the caller in logs.
func proxyPreview(w http.ResponseWriter, r *http.Request, c *cantemo.Client, token, vxID, tool string) {
	previewURL, err := c.GetPreviewUrl(vxID)
	if err != nil || previewURL == "" {
		log.L.Debug().Err(err).Str("vxid", vxID).Msg(tool + ": preview not available")
		http.Error(w, "no preview", http.StatusNotFound)
		return
	}

	upstream, err := http.NewRequestWithContext(r.Context(), http.MethodGet, previewURL, nil)
	if err != nil {
		http.Error(w, "bad upstream", http.StatusInternalServerError)
		return
	}
	if rng := r.Header.Get("Range"); rng != "" {
		upstream.Header.Set("Range", rng)
	}
	if token != "" {
		upstream.Header.Set("Auth-Token", token)
	}

	resp, err := http.DefaultClient.Do(upstream)
	if err != nil {
		log.L.Debug().Err(err).Str("vxid", vxID).Msg(tool + ": preview upstream failed")
		http.Error(w, "preview upstream failed", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	for _, hdr := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges", "Last-Modified", "ETag"} {
		if val := resp.Header.Get(hdr); val != "" {
			w.Header().Set(hdr, val)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}
