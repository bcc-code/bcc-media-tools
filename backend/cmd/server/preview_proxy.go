package main

import (
	"io"
	"net/http"
	"time"

	"github.com/bcc-code/mediabank-bridge/log"
	"github.com/hashicorp/golang-lru/v2/expirable"
	"golang.org/x/sync/singleflight"
)

// previewURLTTL is how long a resolved preview URL is reused. Resolving it
// fetches the item's Cantemo metadata (~2 s), and a <video> sends a range
// request for every seek, so without a cache each seek waits on that lookup.
// The URL is stable between lookups and carries no token; a new proxy
// (re-transcode) shows up after at most this long, or at once when the old
// URL fails.
const previewURLTTL = 10 * time.Minute

// previewProxy streams an item's preview (proxy) video from Cantemo through
// the server. The upstream wants an Auth-Token header the browser will not
// send, and its host only resolves on the internal network, so a <video>
// pointed straight at it fails. It forwards the Range header so the element
// can seek. Each handler that uses it does its own access check first.
type previewProxy struct {
	resolve func(vxid string) (string, error)
	token   string
	client  *http.Client
	urls    *expirable.LRU[string, string]
	// A <video> opening a proxy sends several range requests at once (the
	// index is at the end of the file); they share one lookup.
	lookups singleflight.Group
}

func newPreviewProxy(resolve func(vxid string) (string, error), token string) *previewProxy {
	return &previewProxy{
		resolve: resolve,
		token:   token,
		client:  http.DefaultClient,
		urls:    expirable.NewLRU[string, string](1024, nil, previewURLTTL),
	}
}

// previewURL returns the item's preview URL, from the cache when it can.
// "" means the item has no preview.
func (p *previewProxy) previewURL(vxid string) (string, error) {
	if u, ok := p.urls.Get(vxid); ok {
		return u, nil
	}
	v, err, _ := p.lookups.Do(vxid, func() (any, error) {
		u, err := p.resolve(vxid)
		if err == nil && u != "" {
			p.urls.Add(vxid, u)
		}
		return u, err
	})
	u, _ := v.(string)
	return u, err
}

// serve writes the item's preview to w. logName prefixes log lines.
func (p *previewProxy) serve(w http.ResponseWriter, r *http.Request, vxid, logName string) {
	// The lookup puts vxid in a Cantemo URL path unescaped: only a VXID may
	// get there, never "VX-1/../…".
	if !vxidPattern.MatchString(vxid) {
		http.Error(w, "invalid vxid", http.StatusBadRequest)
		return
	}
	previewURL, err := p.previewURL(vxid)
	if err != nil || previewURL == "" {
		log.L.Debug().Err(err).Str("vxid", vxid).Msg(logName + ": preview not available")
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
	if p.token != "" {
		upstream.Header.Set("Auth-Token", p.token)
	}

	resp, err := p.client.Do(upstream)
	if err != nil {
		// The browser cancels range requests all the time while seeking;
		// that says nothing about the URL, so keep it.
		if r.Context().Err() == nil {
			p.urls.Remove(vxid)
		}
		log.L.Debug().Err(err).Str("vxid", vxid).Msg(logName + ": preview upstream failed")
		http.Error(w, "preview upstream failed", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	// The proxy may have been replaced since the URL was cached: look it up
	// again on the next request. 416 is a bad range, not a stale URL.
	if resp.StatusCode >= 400 && resp.StatusCode != http.StatusRequestedRangeNotSatisfiable {
		p.urls.Remove(vxid)
	}

	for _, hdr := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges", "Last-Modified", "ETag"} {
		if val := resp.Header.Get(hdr); val != "" {
			w.Header().Set(hdr, val)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

// vxidPreviewHandler streams the preview of the item in ?vxid= to whoever
// allowed lets through: GET /vault/preview?vxid=VX-123 (Vault users) and
// /rough-cut/preview?vxid=VX-123 (everyone who may use the Rough Cut Editor,
// plan decisions 6 and 19: the meeting, intro, outro, clips, and videos it
// previews before adding them). logName prefixes log lines.
type vxidPreviewHandler struct {
	previews *previewProxy
	allowed  func(email string) bool
	logName  string
}

func (h vxidPreviewHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !h.allowed(getEmailFromHttp(r)) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	vxid := r.URL.Query().Get("vxid")
	if vxid == "" {
		http.Error(w, "missing vxid", http.StatusBadRequest)
		return
	}
	h.previews.serve(w, r, vxid, h.logName)
}

func canUseVault(email string) bool { return PermissionsForEmail(email).CanVault() }
