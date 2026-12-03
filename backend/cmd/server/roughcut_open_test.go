package main

import (
	apiv1 "bcc-media-tools/api/v1"
	"bcc-media-tools/editorial"
	"context"
	"encoding/xml"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/bcc-code/bcc-media-flows/services/vidispine/vsapi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeItems is Mediabanken for opening a meeting: item metadata, the cuts
// linked to each item, and the cuts' sequences.
type fakeItems struct {
	infos map[string]itemInfo
	cuts  map[string][]string
	seqs  map[string]*sequenceDocument
	// failInfo makes ItemInfo fail for these items (not a 404).
	failInfo map[string]error
	chapters map[string][]subclip
	// failChapters makes Chapters fail for these items.
	failChapters map[string]error
	// sequenceReads counts ReadSequence calls.
	sequenceReads int
}

func newFakeItems() *fakeItems {
	infos := map[string]itemInfo{}
	for vxID, v := range testVideos {
		infos[vxID] = v.info
	}
	return &fakeItems{
		infos:        infos,
		cuts:         map[string][]string{},
		seqs:         map[string]*sequenceDocument{},
		failInfo:     map[string]error{},
		chapters:     map[string][]subclip{},
		failChapters: map[string]error{},
	}
}

func (f *fakeItems) Chapters(_ context.Context, vxID string) ([]subclip, error) {
	if err := f.failChapters[vxID]; err != nil {
		return nil, err
	}
	return f.chapters[vxID], nil
}

func (f *fakeItems) ItemInfo(_ context.Context, vxID string) (itemInfo, error) {
	if err := f.failInfo[vxID]; err != nil {
		return itemInfo{}, err
	}
	info, ok := f.infos[vxID]
	if !ok {
		return itemInfo{}, errItemNotFound
	}
	return info, nil
}

func (f *fakeItems) CutsUsing(_ context.Context, vxID string) ([]string, error) {
	return f.cuts[vxID], nil
}

func (f *fakeItems) ReadSequence(_ context.Context, vxID string) (*sequenceDocument, error) {
	f.sequenceReads++
	doc, ok := f.seqs[vxID]
	if !ok {
		return nil, errItemNotFound
	}
	return doc, nil
}

// addCut puts a cut made in the old editor into the fake Mediabanken.
func (f *fakeItems) addCut(t *testing.T, vxID, title string, created time.Time, clips ...seqClip) {
	t.Helper()
	doc, err := buildSequence(clips)
	require.NoError(t, err)
	f.seqs[vxID] = doc
	f.infos[vxID] = itemInfo{Title: title, User: "old.editor", Created: created, IsSequence: true}
	for _, c := range clips {
		if !slices.Contains(f.cuts[c.VXID], vxID) {
			f.cuts[c.VXID] = append(f.cuts[c.VXID], vxID)
		}
	}
}

func TestRoughCutAsset(t *testing.T) {
	ctx := context.Background()
	api := newTestRoughCutAPI(t, newFakeWriter(), nil)
	items := api.items.(*fakeItems)
	items.addCut(t, "VX-OLD", "Old cut", time.Now(), seqClip{VXID: "VX-MEET", In: 0, Out: 250, Timebase: 25, Channels: 2})

	get := func(vxID string) (*apiv1.RoughCutAsset, error) {
		res, err := api.GetRoughCutAsset(ctx, connect.NewRequest(&apiv1.GetRoughCutAssetRequest{VXID: vxID}))
		if err != nil {
			return nil, err
		}
		return res.Msg, nil
	}

	meet, err := get("VX-MEET")
	require.NoError(t, err)
	assert.Equal(t, "Søndag 11:00", meet.Title)
	assert.Equal(t, int32(25), meet.FrameRate)
	assert.Equal(t, int64(169256), meet.DurationFrames)
	assert.Equal(t, int64(450000), meet.StartFrames, "900000@50 = 10:00:00:00 at 25 fps")
	assert.Empty(t, meet.Unsupported)
	assert.False(t, meet.IsSequence)

	ntsc, err := get("VX-NTSC")
	require.NoError(t, err)
	assert.Equal(t, unsupportedFrameRate, ntsc.Unsupported)
	assert.Equal(t, int32(30), ntsc.FrameRate)

	// 29.97 fps is not a whole frame rate: refused for its frame rate, not
	// as "no video".
	api.shapes = withShape(api.shapes, "VX-2997", vsapi.Shape{
		Tag: []string{"original"},
		VideoComponent: []vsapi.VideoComponent{{
			RealBaseFrameRate: vsapi.Fraction{Numerator: 30000, Denominator: 1001},
		}},
	})
	items.infos["VX-2997"] = itemInfo{Title: "29.97"}
	fractional, err := get("VX-2997")
	require.NoError(t, err)
	assert.Equal(t, unsupportedFrameRate, fractional.Unsupported)
	assert.Equal(t, int32(30), fractional.FrameRate)

	audio, err := get("VX-AUDIO")
	require.NoError(t, err)
	assert.Equal(t, unsupportedNoVideo, audio.Unsupported)

	seq, err := get("VX-OLD")
	require.NoError(t, err)
	assert.True(t, seq.IsSequence)
	assert.Equal(t, "Old cut", seq.Title)
	assert.Empty(t, seq.Unsupported)

	_, err = get("VX-MISSING")
	assert.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
	_, err = get("")
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func TestRoughCutAssetChapters(t *testing.T) {
	ctx := context.Background()
	api := newTestRoughCutAPI(t, newFakeWriter(), nil)
	items := api.items.(*fakeItems)
	// VX-MEET starts at 10:00:00:00 (900000@50) and is 169256 frames at 25 fps.
	items.chapters["VX-MEET"] = []subclip{
		{UUID: "b", Title: "Tale", Start: "902500@50", End: "903000@50"},
		{UUID: "a", Title: "Sang", Start: "900500@50", End: "901000@50"},
	}
	get := func() *apiv1.RoughCutAsset {
		res, err := api.GetRoughCutAsset(ctx, connect.NewRequest(&apiv1.GetRoughCutAssetRequest{VXID: "VX-MEET"}))
		require.NoError(t, err)
		return res.Msg
	}

	chapters := get().Chapters
	require.Len(t, chapters, 2)
	assert.Equal(t, "a", chapters[0].Id)
	assert.Equal(t, "Sang", chapters[0].Title)
	assert.Equal(t, int64(250), chapters[0].InFrames, "start timecode taken off, at 25 fps")
	assert.Equal(t, int64(500), chapters[0].OutFrames)
	assert.Equal(t, "b", chapters[1].Id)

	// A failed read still opens the item, without chapters.
	items.failChapters["VX-MEET"] = errors.New("boom")
	assert.Empty(t, get().Chapters)
}

func TestParseSubclipChapters(t *testing.T) {
	body, err := os.ReadFile("../../testdata/roughcut/metadata-VX-465120.xml")
	require.NoError(t, err)
	subclips, err := parseSubclipChapters(body)
	require.NoError(t, err)
	// Three subclips; the Reference group (a Bible verse) is not a chapter.
	require.Len(t, subclips, 3)
	assert.Equal(t, subclip{
		UUID:  "2df4bfc9-0a29-486e-bbff-680608c5ac12",
		Title: "Jakob gift med Rakel",
		Start: "910158@PAL",
		End:   "912872@PAL",
	}, subclips[0])

	// The item starts at 900000@PAL (10:00:00:00) and is 652.28 s long.
	chapters := roughCutChapters(subclips, 25, "900000@PAL", 16307)
	require.Len(t, chapters, 3)
	assert.Equal(t, "Fortelling - Jakob og Esau", chapters[0].Title)
	assert.Equal(t, int64(3742), chapters[0].InFrames)
	assert.Equal(t, int64(9779), chapters[0].OutFrames)
	assert.Equal(t, "Jakob gift med Rakel", chapters[1].Title)
	assert.Equal(t, "jakob bryter med Gud", chapters[2].Title)
	assert.Equal(t, int64(15707), chapters[2].OutFrames)
}

func TestParseSubclipChaptersSkipsUntitled(t *testing.T) {
	body := []byte(`<MetadataListDocument xmlns="http://xml.vidispine.com/schema/vidispine"><item id="VX-1"><metadata>
<timespan start="-INF" end="+INF"><field><name>title</name><value>Item</value></field></timespan>
<timespan start="100@PAL" end="200@PAL"><group uuid="u1"><name>Subclips</name><field><name>title</name><value> </value></field></group></timespan>
<timespan start="300@PAL" end="400@PAL"><group uuid="u2"><name>Subclips</name><field><name>title</name><value>Bønn</value></field></group></timespan>
</metadata></item></MetadataListDocument>`)
	subclips, err := parseSubclipChapters(body)
	require.NoError(t, err)
	require.Len(t, subclips, 1)
	assert.Equal(t, "Bønn", subclips[0].Title)
}

func TestRoughCutChaptersClampsAndConverts(t *testing.T) {
	subclips := []subclip{
		// before the item's start: cut to its first frame
		{UUID: "early", Title: "Early", Start: "800@25", End: "1100@25"},
		// past the end: cut to the item's length
		{UUID: "late", Title: "Late", Start: "1900@25", End: "2500@25"},
		// wholly outside: left out
		{UUID: "outside", Title: "Outside", Start: "3000@25", End: "3100@25"},
		// microseconds, rounded to the nearest frame at 50 fps
		{UUID: "micro", Title: "Micro", Start: "20010000@1000000", End: "21000000@1000000"},
		// not understood: left out
		{UUID: "bad", Title: "Bad", Start: "10:00:00:00", End: "10:00:01:00"},
	}
	at25 := roughCutChapters(subclips[:3], 25, "1000@25", 1000)
	require.Len(t, at25, 2)
	assert.Equal(t, [2]int64{0, 100}, [2]int64{at25[0].InFrames, at25[0].OutFrames})
	assert.Equal(t, [2]int64{900, 1000}, [2]int64{at25[1].InFrames, at25[1].OutFrames})

	at50 := roughCutChapters(subclips[3:], 50, "1000@50", 100000)
	require.Len(t, at50, 1)
	assert.Equal(t, int64(1), at50[0].InFrames, "0.01 s after the start = half a frame, rounded up")
	assert.Equal(t, int64(50), at50[0].OutFrames)

	// A start timecode between frames: a chapter that begins at the start
	// is at frame 0 (measured from the start, not rounded twice).
	offFrame := roughCutChapters([]subclip{
		{UUID: "first", Title: "First", Start: "630000@1000000", End: "2630000@1000000"},
	}, 25, "630000@1000000", 1000)
	require.Len(t, offFrame, 1)
	assert.Equal(t, [2]int64{0, 50}, [2]int64{offFrame[0].InFrames, offFrame[0].OutFrames})
}

func TestListMediabankenCuts(t *testing.T) {
	ctx := context.Background()
	writer := newFakeWriter()
	api := newTestRoughCutAPI(t, writer, nil)
	items := api.items.(*fakeItems)

	day := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	items.addCut(t, "VX-OLD", "Old cut", day, seqClip{VXID: "VX-MEET", In: 0, Out: 250, Timebase: 25, Channels: 2})
	items.addCut(t, "VX-NEWER", "Newer old cut", day.Add(24*time.Hour), seqClip{VXID: "VX-MEET", In: 250, Out: 500, Timebase: 25, Channels: 2})
	// A cut deleted in Mediabanken leaves its relation behind.
	items.cuts["VX-MEET"] = append(items.cuts["VX-MEET"], "VX-DELETED")
	// A cut that can't be read (no access, timeout) doesn't block the list.
	items.cuts["VX-MEET"] = append(items.cuts["VX-MEET"], "VX-LOCKED")
	items.failInfo["VX-LOCKED"] = errors.New("403 Forbidden")

	// A cut saved from a draft here.
	draft := createTestRoughCut(t, api)
	draft = saveTestRoughCut(t, api, draft, meetSeg(0, 100))
	saved, err := saveToMB(t, api, draft.Id, false)
	require.NoError(t, err)
	items.infos[saved.VXID] = itemInfo{Title: "Søndag", User: "editor", Created: day.Add(48 * time.Hour), IsSequence: true}
	items.cuts["VX-MEET"] = append(items.cuts["VX-MEET"], saved.VXID)

	res, err := api.ListMediabankenCuts(ctx, connect.NewRequest(&apiv1.ListMediabankenCutsRequest{SourceVxid: "VX-MEET"}))
	require.NoError(t, err)
	cuts := res.Msg.Cuts
	require.Len(t, cuts, 3, "the deleted and the unreadable cut are left out")
	assert.Equal(t, saved.VXID, cuts[0].VXID, "newest first")
	assert.Equal(t, draft.Id, cuts[0].RoughCutId, "points at the draft that saves to it")
	assert.Equal(t, "VX-NEWER", cuts[1].VXID)
	assert.Equal(t, "VX-OLD", cuts[2].VXID)
	assert.Equal(t, "old.editor", cuts[2].CreatedBy)
	assert.Equal(t, day, cuts[2].CreatedAt.AsTime())
	assert.Empty(t, cuts[2].RoughCutId)

	none, err := api.ListMediabankenCuts(ctx, connect.NewRequest(&apiv1.ListMediabankenCutsRequest{SourceVxid: "VX-INTRO"}))
	require.NoError(t, err)
	assert.Empty(t, none.Msg.Cuts)
}

func TestContinueMediabankenCut(t *testing.T) {
	ctx := context.Background()
	writer := newFakeWriter()
	api := newTestRoughCutAPI(t, writer, nil)
	items := api.items.(*fakeItems)
	created := time.Date(2026, 9, 25, 8, 40, 0, 0, time.UTC)
	items.addCut(t, "VX-OLD", "Old cut", created,
		seqClip{VXID: "VX-INTRO", In: 0, Out: 500, Timebase: 50, Channels: 8},
		seqClip{VXID: "VX-MEET", In: 7500, Out: 9000, Timebase: 25, Channels: 16},
		seqClip{VXID: "VX-MEET", In: 30000, Out: 30250, Timebase: 25, Channels: 16},
	)

	cont := func(vxID, source string) (*apiv1.RoughCut, error) {
		res, err := api.ContinueMediabankenCut(ctx, connect.NewRequest(&apiv1.ContinueMediabankenCutRequest{VXID: vxID, SourceVxid: source}))
		if err != nil {
			return nil, err
		}
		return res.Msg, nil
	}

	cut, err := cont("VX-OLD", "")
	require.NoError(t, err)
	assert.Equal(t, "Old cut", cut.Title)
	assert.Equal(t, "VX-MEET", cut.SourceVxid, "the item with the most time in the cut")
	assert.Equal(t, "VX-OLD", cut.SavedVxid, "Save updates the cut")
	assert.Equal(t, "old.editor", cut.SavedBy)
	assert.Equal(t, created, cut.SavedAt.AsTime())
	assert.Equal(t, roughCutTestEmail, cut.CreatedBy)
	assert.Empty(t, cut.IntroVxid, "a sequence doesn't say which clip is the intro")
	require.Len(t, cut.Segments, 3)
	assert.Equal(t, &apiv1.RoughCutSegment{VXID: "VX-INTRO", InSamples: 0, OutSamples: 500, Timebase: 50}, cut.Segments[0])
	assert.Equal(t, &apiv1.RoughCutSegment{VXID: "VX-MEET", InSamples: 7500, OutSamples: 9000, Timebase: 25}, cut.Segments[1], "back in the meeting's 25 fps")
	assert.Equal(t, int64(30250), cut.Segments[2].OutSamples)

	// Continuing again opens the same draft without reading the cut again.
	reads := items.sequenceReads
	again, err := cont("VX-OLD", "VX-MEET")
	require.NoError(t, err)
	assert.Equal(t, cut.Id, again.Id)
	assert.Equal(t, reads, items.sequenceReads)

	// Someone else's cut: saving over it is refused (decision 21).
	_, err = saveToMB(t, api, cut.Id, false)
	assert.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	assert.Contains(t, err.Error(), "old.editor")
	assert.Empty(t, writer.sequences, "nothing written")

	// Its maker (the same Cantemo user) saves the same clips back into it.
	api.users = fakeUsers{roughCutTestEmail: "old.editor"}
	saved, err := saveToMB(t, api, cut.Id, false)
	require.NoError(t, err)
	assert.Equal(t, "VX-OLD", saved.VXID)
	assert.Empty(t, writer.created, "no new item")
	assert.Equal(t, items.seqs["VX-OLD"].Tracks, writer.sequences["VX-OLD"].Tracks, "same sequence as before")
}

// Saving over a cut is for whoever made it, whoever last saved it from here,
// and tools admins; everyone else saves as new (decision 21).
func TestSaveOverSomeoneElsesCut(t *testing.T) {
	ctx := context.Background()
	writer := newFakeWriter()
	api := newTestRoughCutAPI(t, writer, fakeUsers{roughCutTestEmail: "kari"})
	items := api.items.(*fakeItems)
	items.addCut(t, "VX-OLA", "Ola's cut", time.Now(),
		seqClip{VXID: "VX-MEET", In: 7500, Out: 9000, Timebase: 25, Channels: 16})

	res, err := api.ContinueMediabankenCut(ctx, connect.NewRequest(&apiv1.ContinueMediabankenCutRequest{VXID: "VX-OLA"}))
	require.NoError(t, err)
	items.infos["VX-OLA"] = itemInfo{Title: "Ola's cut", IsSequence: true, User: "ola"}
	id := res.Msg.Id

	_, err = saveToMB(t, api, id, false)
	assert.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))

	// As new: a cut of her own, which she may then save over.
	asNew, err := saveToMB(t, api, id, true)
	require.NoError(t, err)
	assert.NotEqual(t, "VX-OLA", asNew.VXID)
	again, err := saveToMB(t, api, id, false)
	require.NoError(t, err)
	assert.Equal(t, asNew.VXID, again.VXID)
	assert.NotContains(t, writer.sequences, "VX-OLA")

	// A tools admin may save over anyone's cut.
	actAsToolsAdmin(t, true)
	_, err = api.queries.SetRoughCutSaved(ctx, editorial.SetRoughCutSavedParams{SavedVxid: "VX-OLA", SavedBy: "ola", SavedAt: 1, ID: id})
	require.NoError(t, err)
	saved, err := saveToMB(t, api, id, false)
	require.NoError(t, err)
	assert.Equal(t, "VX-OLA", saved.VXID)
}

// A cut made by saving a draft is the draft's: whoever works on the draft
// saves over it, without making a new item per person (decision 21).
func TestSaveOverTheDraftsOwnCut(t *testing.T) {
	writer := newFakeWriter()
	api := newTestRoughCutAPI(t, writer, nil)
	cut := createTestRoughCut(t, api)
	saveTestRoughCut(t, api, cut, &apiv1.RoughCutSegment{VXID: "VX-MEET", InSamples: 0, OutSamples: 100, Timebase: 25})

	first, err := saveToMB(t, api, cut.Id, false)
	require.NoError(t, err)

	// A colleague with the draft open saves over it: the same item.
	t.Setenv("DEBUG_AUTH_EMAIL", "ola.nordmann@bcc.media")
	again, err := saveToMB(t, api, cut.Id, false)
	require.NoError(t, err)
	assert.Equal(t, first.VXID, again.VXID)
	assert.Len(t, writer.created, 1, "no new item")
	assert.Equal(t, "ola.nordmann@bcc.media", again.RoughCut.SavedBy)
}

func TestContinueMediabankenCutRefuses(t *testing.T) {
	ctx := context.Background()
	api := newTestRoughCutAPI(t, newFakeWriter(), nil)
	items := api.items.(*fakeItems)
	items.addCut(t, "VX-NTSCCUT", "29.97 cut", time.Now(), seqClip{VXID: "VX-NTSC", In: 0, Out: 300, Timebase: 50, Channels: 2})
	// 15001@50 is half a frame into a 25 fps meeting.
	off := cutPoint(15001)
	items.seqs["VX-OFF"] = &sequenceDocument{Tracks: []seqTrack{{Segments: []seqSegment{{
		Item: "VX-MEET", SourceTrack: 1, In: cutPoint(0), Out: cutPoint(100), SourceIn: off, SourceOut: cutPoint(15101),
	}}}}}
	items.infos["VX-OFF"] = itemInfo{Title: "off", IsSequence: true}

	cont := func(vxID string) error {
		_, err := api.ContinueMediabankenCut(ctx, connect.NewRequest(&apiv1.ContinueMediabankenCutRequest{VXID: vxID}))
		return err
	}
	assert.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(cont("VX-NTSCCUT")), "29.97 source")
	assert.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(cont("VX-OFF")), "not on a frame")
	// The meeting is 169256 frames; the cut ends after it (the file was
	// replaced by a shorter one), so the draft could never be saved.
	items.addCut(t, "VX-LONG", "too long", time.Now(), seqClip{VXID: "VX-MEET", In: 169000, Out: 170000, Timebase: 25, Channels: 2})
	assert.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(cont("VX-LONG")), "ends after the source")
	assert.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(cont("VX-MEET")), "not a cut")
	assert.Equal(t, connect.CodeNotFound, connect.CodeOf(cont("VX-MISSING")))
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(cont("")))

	list, err := api.ListRoughCuts(ctx, connect.NewRequest(&apiv1.ListRoughCutsRequest{}))
	require.NoError(t, err)
	assert.Empty(t, list.Msg.RoughCuts, "no draft left behind")
}

// The old editor's cut reads back into its one clip, and writing that clip
// gives the same video track.
func TestClipsFromSequenceFixture(t *testing.T) {
	raw, err := os.ReadFile("../../testdata/roughcut/sequence-VX-519568.xml")
	require.NoError(t, err)
	var doc sequenceDocument
	require.NoError(t, xml.Unmarshal(raw, &doc))

	clips, err := clipsFromSequence(&doc, func(string) (sourceInfo, error) {
		return sourceInfo{FPS: 50, Duration: 31907}, nil
	})
	require.NoError(t, err)
	require.Equal(t, []seqClip{{VXID: "VX-516952", In: 0, Out: 31906, Timebase: 50}}, clips)

	clips[0].Channels = 8
	rebuilt, err := buildSequence(clips)
	require.NoError(t, err)
	assert.Equal(t, doc.Tracks[0].Segments, rebuilt.Tracks[0].Segments)
	assert.Len(t, rebuilt.Tracks, len(doc.Tracks))
}

func TestToSourceFrames(t *testing.T) {
	at := func(samples, num, den int64) seqTimePoint {
		return seqTimePoint{Samples: samples, TimeBase: seqTimeBase{Numerator: num, Denominator: den}}
	}
	f, err := toSourceFrames(at(15000, 1, 50), 25)
	require.NoError(t, err)
	assert.Equal(t, int64(7500), f)
	f, err = toSourceFrames(at(300, 1, 25), 50)
	require.NoError(t, err)
	assert.Equal(t, int64(600), f)
	_, err = toSourceFrames(at(15001, 1, 50), 25)
	assert.Error(t, err)
	_, err = toSourceFrames(at(10, 0, 0), 25)
	assert.Error(t, err)
}

func TestStartFrames(t *testing.T) {
	assert.Equal(t, int64(450000), startFrames("900000@50", 25))
	assert.Equal(t, int64(900000), startFrames("900000@50", 50))
	assert.Equal(t, int64(900000), startFrames("900000@PAL", 25))
	assert.Equal(t, int64(0), startFrames("", 25))
	assert.Equal(t, int64(0), startFrames("10:00:00:00", 25))
	assert.Equal(t, int64(0), startFrames("12@x", 25))
	// A start between frames rounds down (Mediabanken shows the frame it is
	// in); time between two points rounds to the nearest frame.
	assert.Equal(t, int64(15), startFrames("630000@1000000", 25), "0.63 s = frame 15.75")
	f, ok := framesBetween("", "630000@1000000", 25)
	assert.True(t, ok)
	assert.Equal(t, int64(16), f)
	f, ok = framesBetween("900000@PAL", "899975@PAL", 25)
	assert.True(t, ok)
	assert.Equal(t, int64(-25), f, "before the start")
	_, ok = framesBetween("900000@PAL", "10:00:00:00", 25)
	assert.False(t, ok)
}

func TestMostUsedSource(t *testing.T) {
	assert.Equal(t, "VX-MEET", mostUsedSource([]seqClip{
		{VXID: "VX-INTRO", In: 0, Out: 500, Timebase: 50},    // 10 s
		{VXID: "VX-MEET", In: 0, Out: 200, Timebase: 25},     // 8 s
		{VXID: "VX-MEET", In: 1000, Out: 1100, Timebase: 25}, // 4 s
	}))
	assert.Equal(t, "VX-A", mostUsedSource([]seqClip{
		{VXID: "VX-A", In: 0, Out: 25, Timebase: 25},
		{VXID: "VX-B", In: 0, Out: 50, Timebase: 50},
	}), "first of equals")
	assert.Empty(t, mostUsedSource(nil))
}

// Answers as the sandbox gave them (plan §9).
func TestParseCutRelations(t *testing.T) {
	body := []byte(`{"relation":[
		{"id":"VX-37684","direction":{"source":"VX-516952","target":"VX-517449","type":"D"},"value":[{"value":"portal_metadata_cascade","key":"type"}]},
		{"id":"VX-39092","direction":{"source":"VX-516952","target":"VX-519568","type":"D"},"value":[{"value":"unknown","key":"type"},{"value":"VX-6630","key":"sequenceId"}]},
		{"id":"VX-39093","direction":{"source":"VX-1","target":"VX-516952","type":"D"},"value":[{"value":"VX-1","key":"sequenceId"}]},
		{"id":"VX-39094","direction":{"source":"VX-516952","target":"VX-519568","type":"D"},"value":[{"value":"VX-6630","key":"sequenceId"}]}
	]}`)
	cuts, err := parseCutRelations(body, "VX-516952")
	require.NoError(t, err)
	assert.Equal(t, []string{"VX-519568"}, cuts)

	_, err = parseCutRelations([]byte("<xml/>"), "VX-1")
	assert.Error(t, err)
}

func TestParseItemInfo(t *testing.T) {
	body := []byte(`{"terse":{"created":[{"end":"+INF","start":"-INF","uuid":"x","value":"2026-09-25T08:40:10.461Z"}],"__sequence_size":[{"end":"+INF","start":"-INF","uuid":"","value":"1"}],"title":[{"end":"+INF","start":"-INF","uuid":"y","value":"JOSV_VB_05_JerikosBy_v1"}],"user":[{"end":"+INF","start":"-INF","uuid":"","value":"jannahaugen"}]},"id":"VX-519568"}`)
	info, err := parseItemInfo(body)
	require.NoError(t, err)
	assert.Equal(t, "JOSV_VB_05_JerikosBy_v1", info.Title)
	assert.Equal(t, "jannahaugen", info.User)
	assert.True(t, info.IsSequence)
	assert.Equal(t, time.Date(2026, 9, 25, 8, 40, 10, 461e6, time.UTC), info.Created)

	video, err := parseItemInfo([]byte(`{"terse":{"startTimeCode":[{"value":"900000@50"}],"title":[{"value":"meeting.mov"}]},"id":"VX-516952"}`))
	require.NoError(t, err)
	assert.False(t, video.IsSequence)
	assert.Equal(t, "900000@50", video.StartTimecode)

	// A chapter's title is a timed "title" too: the item's own one wins,
	// wherever it is listed.
	chaptered, err := parseItemInfo([]byte(`{"terse":{"title":[{"start":"910158@PAL","end":"912872@PAL","value":"Jakob gift med Rakel"},{"start":"-INF","end":"+INF","value":"BIUT_S01_E03_FULL_MAS_NOR.mxf"}]},"id":"VX-465120"}`))
	require.NoError(t, err)
	assert.Equal(t, "BIUT_S01_E03_FULL_MAS_NOR.mxf", chaptered.Title)
}

// withShape answers GetShapes for one extra item, and asks next for the rest.
func withShape(next shapeReader, vxID string, shape vsapi.Shape) shapeReader {
	return shapeFunc(func(id string) (*vsapi.ShapeResult, error) {
		if id == vxID {
			return &vsapi.ShapeResult{Shape: []vsapi.Shape{shape}}, nil
		}
		return next.GetShapes(id)
	})
}

type shapeFunc func(vxID string) (*vsapi.ShapeResult, error)

func (f shapeFunc) GetShapes(vxID string) (*vsapi.ShapeResult, error) { return f(vxID) }

// Segments stored out of timeline order come back in timeline order.
func TestClipsFromSequenceOrder(t *testing.T) {
	at := func(samples int64) seqTimePoint {
		return seqTimePoint{Samples: samples, TimeBase: seqTimeBase{Numerator: 1, Denominator: 50}}
	}
	doc := &sequenceDocument{Tracks: []seqTrack{{Segments: []seqSegment{
		{Item: "VX-B", In: at(100), Out: at(200), SourceIn: at(1000), SourceOut: at(1100)},
		{Item: "VX-A", In: at(0), Out: at(100), SourceIn: at(0), SourceOut: at(100)},
	}}}}
	clips, err := clipsFromSequence(doc, func(string) (sourceInfo, error) {
		return sourceInfo{FPS: 50, Duration: 5000}, nil
	})
	require.NoError(t, err)
	require.Len(t, clips, 2)
	assert.Equal(t, "VX-A", clips[0].VXID)
	assert.Equal(t, "VX-B", clips[1].VXID)

	assert.True(t, timeBefore(at(99), seqTimePoint{Samples: 50, TimeBase: seqTimeBase{Numerator: 1, Denominator: 25}}), "99@50 < 50@25")
	assert.False(t, timeBefore(at(100), seqTimePoint{Samples: 50, TimeBase: seqTimeBase{Numerator: 1, Denominator: 25}}), "100@50 = 50@25")
}
