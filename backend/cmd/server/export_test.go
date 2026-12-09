package main

import (
	"fmt"
	"sort"
	"testing"

	"github.com/bcc-code/bcc-media-flows/services/vidispine"
	"github.com/bcc-code/bcc-media-flows/services/vidispine/vsapi"
	"github.com/bcc-code/bcc-media-flows/services/vidispine/vscommon"
)

func tp(seconds float64) vsapi.TimePoint {
	return vsapi.TimePoint{Samples: int(seconds * 25), TimeBase: vsapi.TimeBase{Numerator: 1, Denominator: 25}}
}

func seg(vxID string, srcIn, srcOut, seqIn float64) vsapi.Segment {
	return vsapi.Segment{
		VXID:      vxID,
		SourceIn:  tp(srcIn),
		SourceOut: tp(srcOut),
		In:        tp(seqIn),
		Out:       tp(seqIn + srcOut - srcIn),
	}
}

func TestSequenceClips(t *testing.T) {
	seq := &vsapi.SequenceDocument{Track: []vsapi.Track{
		{Audio: true, Segments: []vsapi.Segment{seg("VX-AUDIO", 0, 100, 0)}},
		{Segments: []vsapi.Segment{
			seg("VX-1", 10, 20, 0),
			seg("VX-2", 110, 120, 10),
		}},
	}}

	clips := sequenceClips(seq)
	want := []vidispine.Clip{
		{VXID: "VX-1", InSeconds: 10, OutSeconds: 20, SequenceIn: 0, SequenceOut: 10},
		{VXID: "VX-2", InSeconds: 110, OutSeconds: 120, SequenceIn: 10, SequenceOut: 20},
	}
	if len(clips) != len(want) {
		t.Fatalf("got %d clips, want %d (audio track skipped): %+v", len(clips), len(want), clips)
	}
	for i, w := range want {
		c := clips[i]
		if c.VXID != w.VXID || c.InSeconds != w.InSeconds || c.OutSeconds != w.OutSeconds ||
			c.SequenceIn != w.SequenceIn || c.SequenceOut != w.SequenceOut {
			t.Errorf("clip %d: got %+v, want %+v", i, *c, w)
		}
	}
}

// fakeVS serves fixed metadata and Subclips data, counting calls.
type fakeVS struct {
	vidispine.Client // nil: unexpected calls panic

	meta     map[string]*vsapi.MetadataResult
	chapters map[string]*vsapi.MetadataResult

	metaCalls    map[string]int
	advanced     []vsapi.GetMetadataAdvancedParams
	advancedByVX map[string]int
}

func newFakeVS() *fakeVS {
	return &fakeVS{
		meta:         map[string]*vsapi.MetadataResult{},
		chapters:     map[string]*vsapi.MetadataResult{},
		metaCalls:    map[string]int{},
		advancedByVX: map[string]int{},
	}
}

func (f *fakeVS) GetMetadata(vxID string) (*vsapi.MetadataResult, error) {
	f.metaCalls[vxID]++
	m, ok := f.meta[vxID]
	if !ok {
		return &vsapi.MetadataResult{Terse: map[string][]*vsapi.MetadataField{}}, nil
	}
	return m, nil
}

// GetMetadataAdvanced returns the fields overlapping the interval, like
// Vidispine does, as copies.
func (f *fakeVS) GetMetadataAdvanced(p vsapi.GetMetadataAdvancedParams) (*vsapi.MetadataResult, error) {
	f.advanced = append(f.advanced, p)
	f.advancedByVX[p.ItemID]++
	out := &vsapi.MetadataResult{Terse: map[string][]*vsapi.MetadataField{}}
	src, ok := f.chapters[p.ItemID]
	if !ok {
		return out, nil
	}
	for name, values := range src.Terse {
		for _, v := range values {
			var s, e int
			fmt.Sscanf(v.Start, "%d@PAL", &s)
			fmt.Sscanf(v.End, "%d@PAL", &e)
			if float64(s)/25 >= p.OutTC || float64(e)/25 <= p.InTC {
				continue
			}
			c := *v
			out.Terse[name] = append(out.Terse[name], &c)
		}
	}
	return out, nil
}

func subclipField(title string, start, end float64) map[string][]*vsapi.MetadataField {
	tc := func(s float64) string { return fmt.Sprintf("%.0f@PAL", s*25) }
	return map[string][]*vsapi.MetadataField{
		"title": {{Value: title, Start: tc(start), End: tc(end)}},
	}
}

func chapterSet(chs ...map[string][]*vsapi.MetadataField) *vsapi.MetadataResult {
	out := &vsapi.MetadataResult{Terse: map[string][]*vsapi.MetadataField{}}
	for _, c := range chs {
		for k, v := range c {
			out.Terse[k] = append(out.Terse[k], v...)
		}
	}
	return out
}

func TestSourceCacheFetchesEachSourceOnce(t *testing.T) {
	fake := newFakeVS()
	fake.meta["VX-1"] = &vsapi.MetadataResult{Terse: map[string][]*vsapi.MetadataField{
		"startTimeCode": {{Value: "2500@PAL", Start: "-INF", End: "+INF"}}, // 100s
	}}
	// In absolute source time (start TC 100s).
	fake.chapters["VX-1"] = chapterSet(
		subclipField("Intro", 100, 160),
		subclipField("Song", 250, 400),
		subclipField("Outro", 1000, 1100),
	)

	// Several cuts of the same source.
	clips := []*vidispine.Clip{
		{VXID: "VX-1", InSeconds: 0, OutSeconds: 100, SequenceIn: 0, SequenceOut: 100},
		{VXID: "VX-1", InSeconds: 200, OutSeconds: 260, SequenceIn: 100, SequenceOut: 160},
		{VXID: "VX-1", InSeconds: 270, OutSeconds: 300, SequenceIn: 160, SequenceOut: 190},
	}

	cache := newSourceCache(fake, clips)
	results, err := vidispine.GetChapterMetaForClips(cache, clips)
	if err != nil {
		t.Fatal(err)
	}

	if fake.advancedByVX["VX-1"] != 1 {
		t.Errorf("chapter lookups for VX-1: got %d, want 1", fake.advancedByVX["VX-1"])
	}
	if fake.metaCalls["VX-1"] != 1 {
		t.Errorf("metadata lookups for VX-1: got %d, want 1", fake.metaCalls["VX-1"])
	}
	if p := fake.advanced[0]; p.InTC != 100 || p.OutTC != 400 || p.Group != "Subclips" {
		t.Errorf("chapter lookup: got %+v, want Subclips 100-400", p)
	}

	var titles []string
	for _, r := range results {
		titles = append(titles, r.Meta.Get(vscommon.FieldTitle, ""))
	}
	sort.Strings(titles)
	// Outro is outside every clip. Song spans two cuts that are not
	// back-to-back in the sequence, so the library keeps it once per cut.
	if fmt.Sprint(titles) != "[Intro Song Song]" {
		t.Errorf("titles: got %v, want [Intro Song Song]", titles)
	}

	// The cached data is untouched by trimming.
	if got := fake.chapters["VX-1"].Terse["title"][1].Start; got != "6250@PAL" {
		t.Errorf("source data modified: Song start %q", got)
	}
}

func TestChaptersInRange(t *testing.T) {
	raw := chapterSet(
		subclipField("A", 0, 50),    // overlaps start, trimmed to 20
		subclipField("B", 30, 60),   // inside
		subclipField("C", 90, 95),   // inside but under 10s: dropped
		subclipField("D", 100, 200), // touches the end only: excluded
		subclipField("A", 500, 600), // same title, outside: must not replace the first A
	)

	got := chaptersInRange(raw, 20, 100)

	var keys []string
	for k := range got {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if fmt.Sprint(keys) != "[A B]" {
		t.Fatalf("keys: got %v, want [A B]", keys)
	}
	if a := got["A"].Terse["title"][0]; a.Start != "500@PAL" || a.End != "1250@PAL" {
		t.Errorf("A: got %s-%s, want 500@PAL-1250@PAL", a.Start, a.End)
	}
	if raw.Terse["title"][0].Start != "0@PAL" {
		t.Errorf("raw data modified: %q", raw.Terse["title"][0].Start)
	}

	// Calling again gives fresh copies.
	again := chaptersInRange(raw, 20, 100)
	if again["A"].Terse["title"][0] == got["A"].Terse["title"][0] {
		t.Error("chaptersInRange returned shared fields")
	}
}
