package main

import (
	"fmt"
	"math"

	"github.com/bcc-code/bcc-media-flows/services/vidispine"
	"github.com/bcc-code/bcc-media-flows/services/vidispine/vsapi"
	"github.com/bcc-code/bcc-media-flows/services/vidispine/vscommon"
)

// minChapterDuration mirrors vsapi.GetChapterMeta: shorter chapters are not
// considered valid.
const minChapterDuration = 10.0

// sourceCache is a per-request vidispine.Client wrapper for
// vidispine.GetChapterMetaForClips. A sequence usually references the same few
// sources many times, so instead of one metadata and one chapter lookup per
// clip it fetches each source once and answers the per-clip chapter ranges
// locally. Every other method passes through to the wrapped client.
//
// Not safe for concurrent use; create one per request.
type sourceCache struct {
	vidispine.Client

	// spans is the source range (clip-relative seconds, i.e. before adding
	// the source's start TC) used by any clip of each VXID.
	spans map[string][2]float64

	meta     map[string]*vsapi.MetadataResult
	chapters map[string]*cachedChapters
}

// cachedChapters is a source's raw Subclips metadata over [in, out] (absolute
// source seconds).
type cachedChapters struct {
	raw     *vsapi.MetadataResult
	in, out float64
}

func newSourceCache(client vidispine.Client, clips []*vidispine.Clip) *sourceCache {
	spans := map[string][2]float64{}
	for _, c := range clips {
		s, ok := spans[c.VXID]
		if !ok {
			spans[c.VXID] = [2]float64{c.InSeconds, c.OutSeconds}
			continue
		}
		spans[c.VXID] = [2]float64{math.Min(s[0], c.InSeconds), math.Max(s[1], c.OutSeconds)}
	}
	return &sourceCache{
		Client:   client,
		spans:    spans,
		meta:     map[string]*vsapi.MetadataResult{},
		chapters: map[string]*cachedChapters{},
	}
}

func (s *sourceCache) GetMetadata(vxID string) (*vsapi.MetadataResult, error) {
	if m, ok := s.meta[vxID]; ok {
		return m, nil
	}
	m, err := s.Client.GetMetadata(vxID)
	if err != nil {
		return nil, err
	}
	s.meta[vxID] = m
	return m, nil
}

// GetChapterMeta behaves like vsapi.Client.GetChapterMeta (inTc/outTc are
// absolute source timecodes in seconds), but fetches each source's chapters
// only once, over the whole span its clips use.
func (s *sourceCache) GetChapterMeta(vxID string, inTc, outTc float64) (map[string]*vsapi.MetadataResult, error) {
	cached, ok := s.chapters[vxID]
	if !ok {
		var err error
		cached, err = s.fetchChapters(vxID)
		if err != nil {
			return nil, err
		}
		s.chapters[vxID] = cached
	}
	if cached == nil || inTc < cached.in || outTc > cached.out {
		// Outside what was fetched (not one of the clips we were told
		// about): fetch just this range, uncached.
		raw, err := s.rawChapters(vxID, inTc, outTc)
		if err != nil {
			return nil, err
		}
		return chaptersInRange(raw, inTc, outTc), nil
	}
	return chaptersInRange(cached.raw, inTc, outTc), nil
}

// fetchChapters fetches the chapters over the span the clips use of vxID, or
// returns nil if no clip uses it.
func (s *sourceCache) fetchChapters(vxID string) (*cachedChapters, error) {
	span, ok := s.spans[vxID]
	if !ok {
		return nil, nil
	}
	meta, err := s.GetMetadata(vxID)
	if err != nil {
		return nil, err
	}
	// Same start-TC offset vidispine.GetChapterMetaForClips applies.
	tcStart, err := vscommon.TCToSeconds(meta.Get(vscommon.FieldStartTC, "0@PAL"))
	if err != nil {
		return nil, err
	}
	in, out := span[0]+tcStart, span[1]+tcStart
	raw, err := s.rawChapters(vxID, in, out)
	if err != nil {
		return nil, err
	}
	return &cachedChapters{raw: raw, in: in, out: out}, nil
}

// rawChapters fetches the Subclips group as-is. It is not split by clips yet:
// SplitByClips keys chapters by title, so same-titled chapters at different
// times would collide over a wide range. chaptersInRange narrows it first.
func (s *sourceCache) rawChapters(vxID string, inTc, outTc float64) (*vsapi.MetadataResult, error) {
	vs, ok := s.Client.(interface {
		GetMetadataAdvanced(vsapi.GetMetadataAdvancedParams) (*vsapi.MetadataResult, error)
	})
	if !ok {
		return nil, fmt.Errorf("vidispine client does not support GetMetadataAdvanced")
	}
	res, err := vs.GetMetadataAdvanced(vsapi.GetMetadataAdvancedParams{
		ItemID: vxID,
		Group:  "Subclips",
		InTC:   inTc,
		OutTC:  outTc,
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// chaptersInRange does locally what a GetChapterMeta call for [inTc, outTc]
// would: keep the fields overlapping the range (what Vidispine's interval query
// returns), split them into chapters, trim them to the range and drop chapters
// vsapi.GetChapterMeta would drop. The fields are copied, so the cached result
// is never modified (callers mutate what they get back).
func chaptersInRange(raw *vsapi.MetadataResult, inTc, outTc float64) map[string]*vsapi.MetadataResult {
	narrowed := &vsapi.MetadataResult{ID: raw.ID, Terse: map[string][]*vsapi.MetadataField{}}
	for name, values := range raw.Terse {
		for _, v := range values {
			start, _ := vscommon.TCToSeconds(v.Start)
			end, _ := vscommon.TCToSeconds(v.End)
			if start >= outTc || end <= inTc {
				continue
			}
			f := *v
			narrowed.Terse[name] = append(narrowed.Terse[name], &f)
		}
	}

	out := map[string]*vsapi.MetadataResult{}
	for key, clip := range narrowed.SplitByClips() {
		duration := 0.0
		for _, field := range clip.Terse {
			for _, value := range field {
				duration = trimToRange(value, inTc, outTc)
			}
		}
		if duration < minChapterDuration {
			continue
		}
		out[key] = clip
	}
	return out
}

// trimToRange is a copy of vsapi's unexported trimTimecodesToBeWithinRange,
// kept identical (including returning the untrimmed duration) so results
// match vsapi.GetChapterMeta.
func trimToRange(value *vsapi.MetadataField, inTc, outTc float64) float64 {
	valueStart, _ := vscommon.TCToSeconds(value.Start)
	if valueStart < inTc {
		value.Start = fmt.Sprintf("%.0f@PAL", inTc*25)
	}

	valueEnd, _ := vscommon.TCToSeconds(value.End)
	if valueEnd > outTc {
		value.End = fmt.Sprintf("%.0f@PAL", outTc*25)
	}

	return valueEnd - valueStart
}
