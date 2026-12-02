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
//
// The Rough Cut Editor serves the same thumbnails, from the same cache, at
// /rough-cut/thumbnail with its own access check (forRoughCut).
type vaultThumbnailHandler struct {
	fetch func(vxID, frac string) ([]byte, string, error)
	cache *lru.Cache[string, cachedThumbnail]
	// allowed says who may load thumbnails through this route.
	allowed func(email string) bool
	// posterOnly ignores f: the route serves the poster frame only.
	posterOnly bool
}

type cachedThumbnail struct {
	data        []byte
	contentType string
}

func newVaultThumbnailHandler(vault *VaultAPI) *vaultThumbnailHandler {
	cache, _ := lru.New[string, cachedThumbnail](4096)
	return &vaultThumbnailHandler{
		fetch: vault.fetchThumbnail,
		cache: cache,
		// Vault users get thumbnails for search; shorts creators get them
		// for the editor filmstrip.
		allowed: func(email string) bool {
			perms := PermissionsForEmail(email)
			return perms.CanVault() || perms.CanShorts()
		},
	}
}

// forRoughCut is the same handler (and cache) for the Rough Cut Editor: open
// to everyone who may use the editor, like /rough-cut/preview (plan decision
// 19), and for the poster only: f is ignored, so the wider access can't
// trigger a Vidispine fetch (and a cache entry) per frame asked for.
// GET /rough-cut/thumbnail?vxid=VX-123.
func (h *vaultThumbnailHandler) forRoughCut() *vaultThumbnailHandler {
	return &vaultThumbnailHandler{fetch: h.fetch, cache: h.cache, allowed: canUseRoughCut, posterOnly: true}
}

func (h *vaultThumbnailHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !h.allowed(getEmailFromHttp(r)) {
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
	if h.posterOnly {
		f = ""
	}
	cacheKey := vxID + "|" + f
	if c, ok := h.cache.Get(cacheKey); ok {
		writeThumbnail(w, c, "HIT")
		return
	}

	data, contentType, err := h.fetch(vxID, f)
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
