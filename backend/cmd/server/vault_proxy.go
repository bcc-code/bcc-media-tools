package main

import (
	"net/http"

	"github.com/bcc-code/mediabank-bridge/log"
	lru "github.com/hashicorp/golang-lru/v2"
)

// vaultThumbnailHandler streams an item's thumbnail through the server (the
// Vidispine thumbnail endpoints require basic auth, so they cannot be loaded
// directly by the browser), with an LRU cache. The filmstrip in the shorts
// editor requests many frames per asset, so caching keeps us from hammering
// Vidispine on every load. GET /vault/thumbnail?vxid=VX-123[&f=<0..1>].
type vaultThumbnailHandler struct {
	vault *VaultAPI
	cache *lru.Cache[string, cachedThumbnail]
}

type cachedThumbnail struct {
	data        []byte
	contentType string
}

func newVaultThumbnailHandler(vault *VaultAPI) *vaultThumbnailHandler {
	cache, _ := lru.New[string, cachedThumbnail](4096)
	return &vaultThumbnailHandler{vault: vault, cache: cache}
}

func (h *vaultThumbnailHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Vault users get thumbnails for search; shorts creators get them for the
	// editor filmstrip.
	perms := PermissionsForEmail(getEmailFromHttp(r))
	if !perms.CanVault() && !perms.CanShorts() {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	vxID := r.URL.Query().Get("vxid")
	if vxID == "" {
		http.Error(w, "missing vxid", http.StatusBadRequest)
		return
	}

	// Optional fraction (0..1) along the asset for trick-play; empty = poster.
	f := r.URL.Query().Get("f")
	cacheKey := vxID + "|" + f
	if c, ok := h.cache.Get(cacheKey); ok {
		writeThumbnail(w, c, "HIT")
		return
	}

	data, contentType, err := h.vault.fetchThumbnail(vxID, f)
	if err != nil {
		log.L.Debug().Err(err).Str("vxid", vxID).Msg("vault: thumbnail not available")
		http.Error(w, "no thumbnail", http.StatusNotFound)
		return
	}

	c := cachedThumbnail{data: data, contentType: contentType}
	h.cache.Add(cacheKey, c)
	writeThumbnail(w, c, "MISS")
}

func writeThumbnail(w http.ResponseWriter, c cachedThumbnail, cacheStatus string) {
	w.Header().Set("Content-Type", c.contentType)
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Header().Set("X-Cache", cacheStatus)
	_, _ = w.Write(c.data)
}

// vaultPreviewHandler proxies an item's preview shape through the server so no
// upstream (Cantemo) URL is exposed to the browser. GET /vault/preview?vxid=VX-123.
type vaultPreviewHandler struct {
	previews *previewProxy
}

func (h vaultPreviewHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !PermissionsForEmail(getEmailFromHttp(r)).CanVault() {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	vxID := r.URL.Query().Get("vxid")
	if vxID == "" {
		http.Error(w, "missing vxid", http.StatusBadRequest)
		return
	}
	h.previews.serve(w, r, vxID, "vault")
}
