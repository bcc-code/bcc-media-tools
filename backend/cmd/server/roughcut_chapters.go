package main

import (
	apiv1 "bcc-media-tools/api/v1"
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
)

// A meeting's chapters are its Cantemo subclips: Vidispine timed metadata in
// the "Subclips" group (see editorial_chapters.go). Their timespans are
// absolute, so they include the item's start timecode.

// Chapters reads only the Subclips group: an item's full metadata can be
// megabytes (a meeting's subtitles are timed metadata too).
func (m restMediabankenReader) Chapters(ctx context.Context, vxID string) ([]subclip, error) {
	resp, err := m.rest.R().SetContext(ctx).
		SetHeader("Accept", "application/xml").
		SetPathParam("id", vxID).
		SetQueryParam("group", subclipsGroup).
		Get("/item/{id}/metadata")
	if err != nil {
		return nil, fmt.Errorf("read chapters of %s: %w", vxID, err)
	}
	if resp.StatusCode() == http.StatusNotFound {
		return nil, fmt.Errorf("read chapters of %s: %w", vxID, errItemNotFound)
	}
	if !resp.IsSuccess() {
		return nil, fmt.Errorf("read chapters of %s: %s", vxID, resp.Status())
	}
	return parseSubclipChapters(resp.Body())
}

// parseSubclipChapters is the subclips with a title in an item metadata
// document, ordered by uuid. Subclips without a title are left out, as Export
// leaves them out (bcc-media-flows chapter.go).
func parseSubclipChapters(body []byte) ([]subclip, error) {
	all, err := parseSubclips(body)
	if err != nil {
		return nil, err
	}
	var out []subclip
	for _, s := range all {
		if s.Title != "" {
			out = append(out, s)
		}
	}
	slices.SortFunc(out, func(a, b subclip) int { return strings.Compare(a.UUID, b.UUID) })
	return out, nil
}

// roughCutChapters maps subclips to chapters in frames at fps from the start
// of the file: the start timecode is taken off, spans are cut to the item's
// length, and empty or unreadable ones are left out. Sorted by start.
func roughCutChapters(subclips []subclip, fps, start, duration int64) []*apiv1.RoughCutChapter {
	var out []*apiv1.RoughCutChapter
	for _, s := range subclips {
		in, okIn := timepointFrames(s.Start, fps)
		end, okOut := timepointFrames(s.End, fps)
		if !okIn || !okOut {
			continue
		}
		in = min(max(in-start, 0), duration)
		end = min(max(end-start, 0), duration)
		if end <= in {
			continue
		}
		out = append(out, &apiv1.RoughCutChapter{Id: s.UUID, Title: s.Title, InFrames: in, OutFrames: end})
	}
	slices.SortStableFunc(out, func(a, b *apiv1.RoughCutChapter) int {
		if a.InFrames != b.InFrames {
			return int(a.InFrames - b.InFrames)
		}
		return int(a.OutFrames - b.OutFrames)
	})
	return out
}
