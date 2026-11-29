package main

import (
	"net/http"
	"strconv"

	"github.com/bcc-code/bcc-media-flows/services/cantemo"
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
	perms := PermissionsForEmail(emailFrom(r.Header))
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
		writeCached(w, c.data, c.contentType, 3600, "HIT")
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
	writeCached(w, c.data, c.contentType, 3600, "MISS")
}

// writeCached writes a cached media response; cacheStatus is HIT or MISS.
func writeCached(w http.ResponseWriter, data []byte, contentType string, maxAge int, cacheStatus string) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "private, max-age="+strconv.Itoa(maxAge))
	w.Header().Set("X-Cache", cacheStatus)
	_, _ = w.Write(data)
}

// vaultPreviewHandler proxies an item's preview (proxyPreview).
// GET /vault/preview?vxid=VX-123.
type vaultPreviewHandler struct {
	cantemo      *cantemo.Client
	cantemoToken string
}

func (h vaultPreviewHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !PermissionsForEmail(emailFrom(r.Header)).CanVault() {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	vxID := r.URL.Query().Get("vxid")
	if vxID == "" {
		http.Error(w, "missing vxid", http.StatusBadRequest)
		return
	}

	proxyPreview(w, r, h.cantemo, h.cantemoToken, vxID, "vault")
}
