package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	lru "github.com/hashicorp/golang-lru/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func thumbnailGet(h http.Handler, vxid, email string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/thumbnail?vxid="+vxid, nil)
	if email != "" {
		req.Header.Set(EmailHeader, email)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// The Rough Cut Editor's thumbnails are open to everyone logged in (no Vault
// permission needed), Vault's are not, and both share one cache.
func TestRoughCutThumbnailAccess(t *testing.T) {
	t.Setenv("DEBUG_AUTH_EMAIL", "")
	path := filepath.Join(t.TempDir(), "permissions.json")
	require.NoError(t, os.WriteFile(path, []byte(`{"volunteer@bcc.media":{"bmm":{}}}`), 0644))
	old := PermissionsFile
	PermissionsFile = path
	t.Cleanup(func() { PermissionsFile = old })

	fetches := &atomic.Int32{}
	cache, _ := lru.New[string, cachedThumbnail](16)
	vault := &vaultThumbnailHandler{
		fetch: func(vxID, _ string) ([]byte, string, error) {
			fetches.Add(1)
			return []byte("jpeg " + vxID), "image/jpeg", nil
		},
		cache:   cache,
		allowed: func(email string) bool { return PermissionsForEmail(email).CanVault() },
	}
	roughCut := vault.forRoughCut()

	assert.Equal(t, http.StatusForbidden, thumbnailGet(vault, "VX-1", "volunteer@bcc.media").Code)
	assert.Equal(t, http.StatusForbidden, thumbnailGet(roughCut, "VX-1", "").Code)
	assert.Equal(t, http.StatusBadRequest, thumbnailGet(roughCut, "", "volunteer@bcc.media").Code)

	rec := thumbnailGet(roughCut, "VX-1", "volunteer@bcc.media")
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "image/jpeg", rec.Header().Get("Content-Type"))
	assert.Equal(t, "jpeg VX-1", rec.Body.String())
	assert.Equal(t, "MISS", rec.Header().Get("X-Cache"))

	assert.Equal(t, "HIT", thumbnailGet(roughCut, "VX-1", "volunteer@bcc.media").Header().Get("X-Cache"))
	// The rough cut route serves the poster only: a frame asked for with f
	// is the cached poster, no new fetch.
	assert.Equal(t, "HIT", thumbnailGet(roughCut, "VX-1&f=0.5", "volunteer@bcc.media").Header().Get("X-Cache"))
	assert.Equal(t, int32(1), fetches.Load())
}
