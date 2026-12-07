package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bcc-code/mediabank-bridge/log"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// previewTestSetup serves a fake proxy file and counts preview URL lookups.
func previewTestSetup(t *testing.T, upstreamStatus *atomic.Int32) (vxidPreviewHandler, *atomic.Int32, *atomic.Value) {
	t.Helper()
	configureTestLogger.Do(func() { log.ConfigureGlobalLogger(zerolog.WarnLevel) })
	grantRoughCut(t, false)
	gotRange := &atomic.Value{}
	gotRange.Store("")
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotRange.Store(r.Header.Get("Range"))
		assert.Equal(t, "secret", r.Header.Get("Auth-Token"))
		if s := upstreamStatus.Load(); s != 0 && s != http.StatusPartialContent {
			http.Error(w, "gone", int(s))
			return
		}
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Content-Range", "bytes 0-3/100")
		w.Header().Set("Accept-Ranges", "bytes")
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write([]byte("mp4!"))
	}))
	t.Cleanup(upstream.Close)

	lookups := &atomic.Int32{}
	proxy := newPreviewProxy(func(vxid string) (string, error) {
		lookups.Add(1)
		if vxid == "VX-NONE" {
			return "", nil
		}
		return upstream.URL + "/" + vxid + ".mp4", nil
	}, "secret")
	return vxidPreviewHandler{previews: proxy, allowed: canUseRoughCut, logName: "rough cut"}, lookups, gotRange
}

func previewGet(h http.Handler, vxid, email string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/rough-cut/preview?vxid="+vxid, nil)
	if email != "" {
		req.Header.Set(EmailHeader, email)
	}
	req.Header.Set("Range", "bytes=0-3")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestRoughCutPreviewForwardsRangeAndCachesURL(t *testing.T) {
	t.Setenv("DEBUG_AUTH_EMAIL", "")
	status := &atomic.Int32{}
	h, lookups, gotRange := previewTestSetup(t, status)

	rec := previewGet(h, "VX-1", "someone@example.com")
	require.Equal(t, http.StatusPartialContent, rec.Code)
	assert.Equal(t, "mp4!", rec.Body.String())
	assert.Equal(t, "bytes 0-3/100", rec.Header().Get("Content-Range"))
	assert.Equal(t, "video/mp4", rec.Header().Get("Content-Type"))
	assert.Equal(t, "bytes=0-3", gotRange.Load())

	// A seek reuses the URL instead of asking Cantemo again.
	previewGet(h, "VX-1", "someone@example.com")
	assert.Equal(t, int32(1), lookups.Load())

	// Another item is looked up on its own.
	previewGet(h, "VX-2", "someone@example.com")
	assert.Equal(t, int32(2), lookups.Load())
}

func TestRoughCutPreviewLooksUpAgainAfterUpstreamError(t *testing.T) {
	t.Setenv("DEBUG_AUTH_EMAIL", "")
	status := &atomic.Int32{}
	h, lookups, _ := previewTestSetup(t, status)

	previewGet(h, "VX-1", "someone@example.com")
	status.Store(http.StatusNotFound) // the proxy was replaced
	rec := previewGet(h, "VX-1", "someone@example.com")
	assert.Equal(t, http.StatusNotFound, rec.Code)
	status.Store(0)
	rec = previewGet(h, "VX-1", "someone@example.com")
	assert.Equal(t, http.StatusPartialContent, rec.Code)
	assert.Equal(t, int32(2), lookups.Load())
}

func TestRoughCutPreviewRefusals(t *testing.T) {
	t.Setenv("DEBUG_AUTH_EMAIL", "")
	status := &atomic.Int32{}
	h, lookups, _ := previewTestSetup(t, status)

	assert.Equal(t, http.StatusForbidden, previewGet(h, "VX-1", "").Code)
	// Logged in, but without the Rough Cut permission: no video, whatever
	// the item (the route reads with the service account).
	assert.Equal(t, http.StatusForbidden, previewGet(h, "VX-1", "stranger@bcc.media").Code)
	assert.Equal(t, http.StatusBadRequest, previewGet(h, "", "someone@example.com").Code)
	// Not a VXID: refused before the lookup, which puts it in a Cantemo URL path.
	for _, bad := range []string{"VX-1/../../API/v2/users", "VX-1%2F..", "../VX-1", "VX-", "vx 1"} {
		assert.Equal(t, http.StatusBadRequest, previewGet(h, url.QueryEscape(bad), "someone@example.com").Code, bad)
	}
	// No preview shape: 404, and not cached as "".
	assert.Equal(t, http.StatusNotFound, previewGet(h, "VX-NONE", "someone@example.com").Code)
	assert.Equal(t, http.StatusNotFound, previewGet(h, "VX-NONE", "someone@example.com").Code)
	assert.Equal(t, int32(2), lookups.Load())
}

func TestRoughCutPreviewKeepsURLWhenTheBrowserCancels(t *testing.T) {
	t.Setenv("DEBUG_AUTH_EMAIL", "")
	configureTestLogger.Do(func() { log.ConfigureGlobalLogger(zerolog.WarnLevel) })
	grantRoughCut(t, false)
	release := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(func() { close(release); upstream.Close() })

	lookups := &atomic.Int32{}
	h := vxidPreviewHandler{allowed: canUseRoughCut, logName: "rough cut", previews: newPreviewProxy(func(vxid string) (string, error) {
		lookups.Add(1)
		return upstream.URL + "/" + vxid + ".mp4", nil
	}, "")}

	// A seek: the browser drops the request before the upstream answers.
	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodGet, "/rough-cut/preview?vxid=VX-1", nil).WithContext(ctx)
	req.Header.Set(EmailHeader, "someone@example.com")
	time.AfterFunc(50*time.Millisecond, cancel)
	h.ServeHTTP(httptest.NewRecorder(), req)

	_, ok := h.previews.urls.Get("VX-1")
	assert.True(t, ok, "a cancelled request must not drop the cached URL")
	assert.Equal(t, int32(1), lookups.Load())
}

func TestRoughCutPreviewSharesConcurrentLookups(t *testing.T) {
	gate := make(chan struct{})
	lookups := &atomic.Int32{}
	proxy := newPreviewProxy(func(vxid string) (string, error) {
		lookups.Add(1)
		<-gate
		return "http://cantemo/" + vxid, nil
	}, "")

	var wg sync.WaitGroup
	for range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			u, err := proxy.previewURL("VX-1")
			assert.NoError(t, err)
			assert.Equal(t, "http://cantemo/VX-1", u)
		}()
	}
	time.Sleep(50 * time.Millisecond)
	close(gate)
	wg.Wait()
	assert.Equal(t, int32(1), lookups.Load())
}
