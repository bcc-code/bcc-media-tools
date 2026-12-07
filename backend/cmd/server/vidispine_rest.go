package main

import (
	"context"
	"encoding/xml"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-resty/resty/v2"
)

// vidispineREST talks to the Vidispine API directly, with basic auth, for
// what the bcc-media-flows client can't do: a request context, telling a
// missing item (errItemNotFound) from other failures, RunAs, and writing
// metadata and sequences. One client serves the editorial tool
// (vidispineMetadata) and the Rough Cut Editor (sequenceWriter,
// mediabankenReader).
type vidispineREST struct{ rest *resty.Client }

func newVidispineREST(baseURL, username, password string) vidispineREST {
	return vidispineREST{rest: resty.New().
		SetBaseURL(strings.TrimRight(baseURL, "/")).
		SetBasicAuth(username, password).
		SetTimeout(60 * time.Second).
		SetDisableWarn(true)}
}

// vsCall is one request to Vidispine.
type vsCall struct {
	method string
	// path may hold {id}, filled in from id
	path   string
	id     string
	accept string // "" for XML
	query  map[string]string
	// body is sent as XML
	body  []byte
	runAs string
}

// do sends the call. what names it in errors ("read VX-1"). A 404 is
// errItemNotFound; any other failure includes Vidispine's status and (the
// start of) its answer. The response is returned with the error when there
// is one, for callers that look at the status.
func (v vidispineREST) do(ctx context.Context, what string, c vsCall) (*resty.Response, error) {
	accept := c.accept
	if accept == "" {
		accept = "application/xml"
	}
	r := v.rest.R().SetContext(ctx).SetHeader("Accept", accept)
	if c.id != "" {
		r.SetPathParam("id", c.id)
	}
	if c.query != nil {
		r.SetQueryParams(c.query)
	}
	if c.body != nil {
		r.SetHeader("Content-Type", "application/xml").SetBody(c.body)
	}
	if c.runAs != "" {
		r.SetHeader("RunAs", c.runAs)
	}
	resp, err := r.Execute(c.method, c.path)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	if resp.StatusCode() == http.StatusNotFound {
		return resp, fmt.Errorf("%s: %w", what, errItemNotFound)
	}
	if !resp.IsSuccess() {
		return resp, fmt.Errorf("%s: %s: %s", what, resp.Status(), answer(resp))
	}
	return resp, nil
}

// answer is the start of Vidispine's answer, for an error message: an error
// page can be long.
func answer(resp *resty.Response) string {
	return trimAnswer(resp.String(), 300)
}

// trimAnswer is s without surrounding space, cut to at most limit bytes on a
// character boundary (a Norwegian message must not end in half an "ø").
func trimAnswer(s string, limit int) string {
	s = strings.TrimSpace(s)
	if len(s) <= limit {
		return s
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

// ── Item metadata (vidispineMetadata, editorial_chapters.go) ──

func (v vidispineREST) GetItemMetadata(ctx context.Context, vxID string) ([]byte, error) {
	resp, err := v.do(ctx, "get metadata for "+vxID, vsCall{method: http.MethodGet, path: "/item/{id}/metadata", id: vxID})
	if err != nil {
		return nil, err
	}
	return resp.Body(), nil
}

func (v vidispineREST) PutItemMetadata(ctx context.Context, vxID string, doc []byte) error {
	_, err := v.do(ctx, "set metadata for "+vxID, vsCall{method: http.MethodPut, path: "/item/{id}/metadata", id: vxID, body: doc})
	return err
}

// ── Writing cuts (sequenceWriter, roughcut_vidispine.go) ──

func (v vidispineREST) CreateSequenceItem(ctx context.Context, title, runAs string) (string, error) {
	body, err := sequenceMetadata(title)
	if err != nil {
		return "", err
	}
	what := "create sequence item"
	if runAs != "" {
		what += " as " + runAs
	}
	resp, err := v.do(ctx, what, vsCall{method: http.MethodPost, path: "/import/placeholder?container=1", body: body, runAs: runAs})
	// 401: no such user. 403: the user may not create items. Either way the
	// caller falls back to the service account.
	if runAs != "" && resp != nil && (resp.StatusCode() == http.StatusUnauthorized || resp.StatusCode() == http.StatusForbidden) {
		return "", fmt.Errorf("%s: %w: %s", what, errRunAsRefused, answer(resp))
	}
	if err != nil {
		return "", err
	}
	var item struct {
		ID string `xml:"id,attr"`
	}
	if err := xml.Unmarshal(resp.Body(), &item); err != nil || item.ID == "" {
		return "", fmt.Errorf("%s: no id in response: %s", what, answer(resp))
	}
	return item.ID, nil
}

func (v vidispineREST) SetSequenceTitle(ctx context.Context, vxID, title string) error {
	body, err := sequenceMetadata(title)
	if err != nil {
		return err
	}
	_, err = v.do(ctx, "set title of "+vxID, vsCall{method: http.MethodPut, path: "/item/{id}/metadata", id: vxID, body: body})
	return err
}

func (v vidispineREST) PutSequence(ctx context.Context, vxID string, doc []byte) error {
	_, err := v.do(ctx, "write sequence to "+vxID, vsCall{method: http.MethodPut, path: "/item/{id}/sequence/vidispine", id: vxID, body: doc})
	return err
}

// ── Reading items and cuts (mediabankenReader, roughcut_vidispine.go) ──

func (v vidispineREST) ItemInfo(ctx context.Context, vxID string) (itemInfo, error) {
	resp, err := v.do(ctx, "read "+vxID, vsCall{
		method: http.MethodGet,
		path:   "/item/{id}?content=metadata&terse=true&field=title,user,created,startTimeCode,__sequence_size",
		id:     vxID,
		accept: "application/json",
	})
	if err != nil {
		return itemInfo{}, err
	}
	return parseItemInfo(resp.Body())
}

func (v vidispineREST) CutsUsing(ctx context.Context, vxID string) ([]string, error) {
	resp, err := v.do(ctx, "read relations of "+vxID, vsCall{method: http.MethodGet, path: "/item/{id}/relation", id: vxID, accept: "application/json"})
	// An item with no relations may answer 404.
	if resp != nil && resp.StatusCode() == http.StatusNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return parseCutRelations(resp.Body(), vxID)
}

func (v vidispineREST) ReadSequence(ctx context.Context, vxID string) (*sequenceDocument, error) {
	what := "read sequence of " + vxID
	resp, err := v.do(ctx, what, vsCall{method: http.MethodGet, path: "/item/{id}/sequence/vidispine", id: vxID})
	if err != nil {
		return nil, err
	}
	var doc sequenceDocument
	if err := xml.Unmarshal(resp.Body(), &doc); err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	return &doc, nil
}

// Chapters reads only the Subclips group: an item's full metadata can be
// megabytes (a meeting's subtitles are timed metadata too).
func (v vidispineREST) Chapters(ctx context.Context, vxID string) ([]subclip, error) {
	resp, err := v.do(ctx, "read chapters of "+vxID, vsCall{
		method: http.MethodGet,
		path:   "/item/{id}/metadata",
		id:     vxID,
		query:  map[string]string{"group": subclipsGroup},
	})
	if err != nil {
		return nil, err
	}
	return parseSubclipChapters(resp.Body())
}
