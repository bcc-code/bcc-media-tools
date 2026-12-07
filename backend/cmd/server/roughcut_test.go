package main

import (
	apiv1 "bcc-media-tools/api/v1"
	"bcc-media-tools/editorial"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/bcc-code/bcc-media-flows/services/vidispine/vsapi"
	"github.com/bcc-code/mediabank-bridge/log"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

// fakeShapes answers GetShapes from a table of fps / length / channels.
type fakeShapes map[string]sourceInfo

func (f fakeShapes) GetShapes(vxID string) (*vsapi.ShapeResult, error) {
	info, ok := f[vxID]
	if !ok {
		return nil, fmt.Errorf("no item %s", vxID)
	}
	if info.FPS == 0 {
		// An item without video, e.g. an audio file.
		return &vsapi.ShapeResult{Shape: []vsapi.Shape{{Tag: []string{"original"}}}}, nil
	}
	shape := vsapi.Shape{
		Tag: []string{"original"},
		VideoComponent: []vsapi.VideoComponent{{
			RealBaseFrameRate: vsapi.Fraction{Numerator: int(info.FPS), Denominator: 1},
			Duration:          vsapi.Timestamp{Samples: int(info.Duration), TimeBase: vsapi.Fraction{Numerator: 1, Denominator: int(info.FPS)}},
		}},
	}
	for i := 0; i < info.Channels; i++ {
		shape.AudioComponent = append(shape.AudioComponent, vsapi.AudioComponent{ChannelCount: 1})
	}
	return &vsapi.ShapeResult{Shape: []vsapi.Shape{shape}}, nil
}

type createdItem struct{ vxID, title, runAs string }

// fakeWriter records what would be written to Vidispine.
type fakeWriter struct {
	created   []createdItem
	titles    map[string]string
	sequences map[string]sequenceDocument
	// refuseRunAs makes CreateSequenceItem refuse any RunAs user.
	refuseRunAs bool
	// failPut makes the next PutSequence fail.
	failPut bool
	// missing items answer 404.
	missing map[string]bool
}

func newFakeWriter() *fakeWriter {
	return &fakeWriter{titles: map[string]string{}, sequences: map[string]sequenceDocument{}, missing: map[string]bool{}}
}

func (w *fakeWriter) CreateSequenceItem(_ context.Context, title, runAs string) (string, error) {
	if runAs != "" && w.refuseRunAs {
		return "", errRunAsRefused
	}
	id := fmt.Sprintf("VX-SEQ%d", len(w.created)+1)
	w.created = append(w.created, createdItem{vxID: id, title: title, runAs: runAs})
	w.titles[id] = title
	return id, nil
}

func (w *fakeWriter) SetSequenceTitle(_ context.Context, vxID, title string) error {
	if w.missing[vxID] {
		return errItemNotFound
	}
	w.titles[vxID] = title
	return nil
}

func (w *fakeWriter) PutSequence(_ context.Context, vxID string, doc []byte) error {
	if w.missing[vxID] {
		return errItemNotFound
	}
	if w.failPut {
		w.failPut = false
		return errors.New("vidispine is down")
	}
	var d sequenceDocument
	if err := xml.Unmarshal(doc, &d); err != nil {
		return err
	}
	w.sequences[vxID] = d
	return nil
}

type fakeUsers map[string]string

func (f fakeUsers) UsernameByEmail(_ context.Context, email string) (string, bool, error) {
	u, ok := f[email]
	return u, ok, nil
}

const roughCutTestEmail = "editor@bcc.media"

// roughCutTestUsers are the people the rough cut tests act as; all may use
// the editor (grantRoughCut).
var roughCutTestUsers = []string{roughCutTestEmail, "kari@bcc.media", "ola@bcc.media", "ola.nordmann@bcc.media", "someone@example.com"}

// grantRoughCut writes a permissions file that lets roughCutTestUsers use
// the Rough Cut Editor, and makes roughCutTestEmail a tools admin when
// admin. Anyone else has no permissions.
func grantRoughCut(t *testing.T, admin bool) {
	t.Helper()
	perms := map[string]any{}
	for _, email := range roughCutTestUsers {
		perms[email] = map[string]any{"bmm": map[string]any{}, "rough_cut": map[string]any{"enabled": true}}
	}
	perms[roughCutTestEmail].(map[string]any)["admin"] = admin
	body, err := json.Marshal(perms)
	require.NoError(t, err)
	usePermissionsFile(t, string(body))
}

// The handlers log fallbacks with log.L, which main configures at startup.
var configureTestLogger sync.Once

func newTestRoughCutAPI(t *testing.T, writer *fakeWriter, users cantemoUsers) *RoughCutAPI {
	t.Helper()
	configureTestLogger.Do(func() { log.ConfigureGlobalLogger(zerolog.WarnLevel) })
	db, err := editorial.Open(filepath.Join(t.TempDir(), "roughcut_test.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	t.Setenv("DEBUG_AUTH_EMAIL", roughCutTestEmail)
	grantRoughCut(t, false)

	shapes := fakeShapes{}
	for vxID, v := range testVideos {
		shapes[vxID] = v.src
	}
	return NewRoughCutAPI(db, shapes, writer, users, newFakeItems())
}

// testVideos are the Mediabanken items the rough cut tests use: what
// fakeItems answers about them, and the frame rate, length and audio
// channels fakeShapes answers.
var testVideos = map[string]struct {
	info itemInfo
	src  sourceInfo
}{
	"VX-MEET":  {itemInfo{Title: "Søndag 11:00", StartTimecode: "900000@50"}, sourceInfo{FPS: 25, Duration: 169256, Channels: 16}},
	"VX-INTRO": {itemInfo{Title: "Intro"}, sourceInfo{FPS: 50, Duration: 500, Channels: 8}},
	"VX-OUTRO": {itemInfo{Title: "Avslutning"}, sourceInfo{FPS: 50, Duration: 250, Channels: 8}},
	"VX-NTSC":  {itemInfo{Title: "29.97"}, sourceInfo{FPS: 30, Duration: 900, Channels: 2}},
	"VX-AUDIO": {itemInfo{Title: "Sound"}, sourceInfo{FPS: 0, Channels: 2}},
}

func createTestRoughCut(t *testing.T, api *RoughCutAPI) *apiv1.RoughCut {
	t.Helper()
	res, err := api.CreateRoughCut(context.Background(), connect.NewRequest(&apiv1.CreateRoughCutRequest{SourceVxid: "VX-MEET", Title: "Søndag"}))
	require.NoError(t, err)
	return res.Msg
}

func saveTestRoughCut(t *testing.T, api *RoughCutAPI, cut *apiv1.RoughCut, segs ...*apiv1.RoughCutSegment) *apiv1.RoughCut {
	t.Helper()
	res, err := api.SaveRoughCut(context.Background(), connect.NewRequest(&apiv1.SaveRoughCutRequest{
		Id: cut.Id, Version: cut.Version, Title: cut.Title, IntroVxid: cut.IntroVxid, OutroVxid: cut.OutroVxid, Segments: segs,
	}))
	require.NoError(t, err)
	return res.Msg
}

func meetSeg(in, out int64) *apiv1.RoughCutSegment {
	return &apiv1.RoughCutSegment{VXID: "VX-MEET", InSamples: in, OutSamples: out, Timebase: 25}
}

func TestRoughCutDrafts(t *testing.T) {
	ctx := context.Background()
	api := newTestRoughCutAPI(t, newFakeWriter(), nil)

	cut := createTestRoughCut(t, api)
	assert.Equal(t, "VX-MEET", cut.SourceVxid)
	assert.Equal(t, roughCutTestEmail, cut.CreatedBy)
	assert.Equal(t, int64(1), cut.Version)
	assert.Empty(t, cut.SavedVxid)
	assert.Nil(t, cut.SavedAt)

	cut.Title = "Søndag kl 11"
	cut.IntroVxid = "VX-INTRO"
	seg := meetSeg(7500, 9000)
	seg.ChapterId = "ch-1"
	saved := saveTestRoughCut(t, api, cut, seg, meetSeg(100, 200))
	assert.Equal(t, int64(2), saved.Version)
	assert.Equal(t, "Søndag kl 11", saved.Title)
	assert.Equal(t, "VX-INTRO", saved.IntroVxid)
	require.Len(t, saved.Segments, 2)
	assert.Equal(t, "ch-1", saved.Segments[0].ChapterId)
	assert.Equal(t, int64(100), saved.Segments[1].InSamples)

	got, err := api.GetRoughCut(ctx, connect.NewRequest(&apiv1.GetRoughCutRequest{Id: cut.Id}))
	require.NoError(t, err)
	assert.Len(t, got.Msg.Segments, 2)

	// Saving with the old version is refused, and changes nothing.
	_, err = api.SaveRoughCut(ctx, connect.NewRequest(&apiv1.SaveRoughCutRequest{Id: cut.Id, Version: 1, Title: "stale"}))
	assert.Equal(t, connect.CodeAborted, connect.CodeOf(err))
	got, err = api.GetRoughCut(ctx, connect.NewRequest(&apiv1.GetRoughCutRequest{Id: cut.Id}))
	require.NoError(t, err)
	assert.Equal(t, "Søndag kl 11", got.Msg.Title)

	// Lists, filtered by source.
	other, err := api.CreateRoughCut(ctx, connect.NewRequest(&apiv1.CreateRoughCutRequest{SourceVxid: "VX-OTHER"}))
	require.NoError(t, err)
	all, err := api.ListRoughCuts(ctx, connect.NewRequest(&apiv1.ListRoughCutsRequest{}))
	require.NoError(t, err)
	assert.Len(t, all.Msg.RoughCuts, 2)
	forMeet, err := api.ListRoughCuts(ctx, connect.NewRequest(&apiv1.ListRoughCutsRequest{SourceVxid: "VX-MEET"}))
	require.NoError(t, err)
	require.Len(t, forMeet.Msg.RoughCuts, 1)
	assert.Equal(t, cut.Id, forMeet.Msg.RoughCuts[0].Id)
	assert.Empty(t, forMeet.Msg.RoughCuts[0].Segments)
	assert.NotEqual(t, other.Msg.Id, cut.Id)
}

func TestRoughCutValidationAndNotFound(t *testing.T) {
	ctx := context.Background()
	api := newTestRoughCutAPI(t, newFakeWriter(), nil)

	_, err := api.CreateRoughCut(ctx, connect.NewRequest(&apiv1.CreateRoughCutRequest{}))
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	// Not a VXID: a draft whose autosave would refuse its own meeting.
	for _, v := range []string{"vx-123", "VX-1 ", "../VX-1"} {
		_, err = api.CreateRoughCut(ctx, connect.NewRequest(&apiv1.CreateRoughCutRequest{SourceVxid: v}))
		assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err), v)
	}
	_, err = api.GetRoughCutAsset(ctx, connect.NewRequest(&apiv1.GetRoughCutAssetRequest{VXID: "vx-123"}))
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	_, err = api.ContinueMediabankenCut(ctx, connect.NewRequest(&apiv1.ContinueMediabankenCutRequest{VXID: "VX-1", SourceVxid: "vx-123"}))
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))

	_, err = api.GetRoughCut(ctx, connect.NewRequest(&apiv1.GetRoughCutRequest{Id: "nope"}))
	requireNotFound(t, err)
	_, err = api.SaveRoughCut(ctx, connect.NewRequest(&apiv1.SaveRoughCutRequest{Id: "nope", Version: 1}))
	requireNotFound(t, err)
	_, err = api.SaveRoughCutToMediabanken(ctx, connect.NewRequest(&apiv1.SaveRoughCutToMediabankenRequest{Id: "nope"}))
	requireNotFound(t, err)

	cut := createTestRoughCut(t, api)
	for name, seg := range map[string]*apiv1.RoughCutSegment{
		"no item":       {InSamples: 0, OutSamples: 10, Timebase: 25},
		"29.97":         {VXID: "VX-MEET", InSamples: 0, OutSamples: 10, Timebase: 30},
		"out before in": {VXID: "VX-MEET", InSamples: 10, OutSamples: 5, Timebase: 25},
		"not a VXID":    {VXID: "../item", InSamples: 0, OutSamples: 10, Timebase: 25},
	} {
		_, err := api.SaveRoughCut(ctx, connect.NewRequest(&apiv1.SaveRoughCutRequest{Id: cut.Id, Version: cut.Version, Segments: []*apiv1.RoughCutSegment{seg}}))
		assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err), name)
	}
	for name, req := range map[string]*apiv1.SaveRoughCutRequest{
		"intro not a VXID": {IntroVxid: "VX-1?x=1"},
		"outro not a VXID": {OutroVxid: "nope"},
		"too many clips": {Segments: func() []*apiv1.RoughCutSegment {
			segs := make([]*apiv1.RoughCutSegment, maxRoughCutSegments+1)
			for i := range segs {
				segs[i] = &apiv1.RoughCutSegment{VXID: "VX-MEET", InSamples: 0, OutSamples: 10, Timebase: 25}
			}
			return segs
		}()},
	} {
		req.Id, req.Version = cut.Id, cut.Version
		_, err := api.SaveRoughCut(ctx, connect.NewRequest(req))
		assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err), name)
	}

	t.Setenv("DEBUG_AUTH_EMAIL", "")
	_, err = api.ListRoughCuts(ctx, connect.NewRequest(&apiv1.ListRoughCutsRequest{}))
	assert.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))
}

// saveToMB saves the draft as it currently is (its current version).
func saveToMB(t *testing.T, api *RoughCutAPI, id string, asNew bool) (*apiv1.SaveRoughCutToMediabankenResponse, error) {
	t.Helper()
	version := int64(0)
	if cut, err := api.queries.GetRoughCut(context.Background(), id); err == nil {
		version = cut.Version
	}
	res, err := api.SaveRoughCutToMediabanken(context.Background(), connect.NewRequest(&apiv1.SaveRoughCutToMediabankenRequest{Id: id, AsNew: asNew, Version: version}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func TestRoughCutSaveToMediabanken(t *testing.T) {
	writer := newFakeWriter()
	api := newTestRoughCutAPI(t, writer, fakeUsers{roughCutTestEmail: "editor.name"})

	cut := createTestRoughCut(t, api)
	cut.IntroVxid = "VX-INTRO"
	cut.OutroVxid = "VX-OUTRO"
	cut = saveTestRoughCut(t, api, cut, meetSeg(7500, 9000))

	// First save creates the item, as the person saving.
	res, err := saveToMB(t, api, cut.Id, false)
	require.NoError(t, err)
	assert.Equal(t, "VX-SEQ1", res.VXID)
	assert.Equal(t, []createdItem{{vxID: "VX-SEQ1", title: "Søndag", runAs: "editor.name"}}, writer.created)
	assert.Equal(t, "VX-SEQ1", res.RoughCut.SavedVxid)
	assert.Equal(t, roughCutTestEmail, res.RoughCut.SavedBy)
	assert.NotNil(t, res.RoughCut.SavedAt)

	// Intro (500 @ 1/50), meeting clip (7500-9000 @ 1/25 = 15000-18000 @ 1/50),
	// outro (250 @ 1/50), back to back; 1 video + 16 audio tracks.
	seq := writer.sequences["VX-SEQ1"]
	require.Len(t, seq.Tracks, 17)
	video := seq.Tracks[0].Segments
	require.Len(t, video, 3)
	assert.Equal(t, "VX-INTRO", video[0].Item)
	assert.Equal(t, cutPoint(500), video[0].Out)
	assert.Equal(t, cutPoint(15000), video[1].SourceIn)
	assert.Equal(t, cutPoint(3500), video[1].Out)
	assert.Equal(t, "VX-OUTRO", video[2].Item)
	assert.Equal(t, cutPoint(3750), video[2].Out)
	assert.Len(t, seq.Tracks[16].Segments, 1, "8-channel intro/outro are not on track 16")

	// Save again updates the same item, with the new title and clips.
	cut = res.RoughCut
	cut.Title = "Søndag (kort)"
	cut = saveTestRoughCut(t, api, cut, meetSeg(0, 250))
	res, err = saveToMB(t, api, cut.Id, false)
	require.NoError(t, err)
	assert.Equal(t, "VX-SEQ1", res.VXID)
	assert.Len(t, writer.created, 1)
	assert.Equal(t, "Søndag (kort)", writer.titles["VX-SEQ1"])
	assert.Equal(t, cutPoint(500), writer.sequences["VX-SEQ1"].Tracks[0].Segments[1].SourceOut)

	// Save as new creates a second item; later saves go to it.
	res, err = saveToMB(t, api, cut.Id, true)
	require.NoError(t, err)
	assert.Equal(t, "VX-SEQ2", res.VXID)
	assert.Equal(t, "VX-SEQ2", res.RoughCut.SavedVxid)
	res, err = saveToMB(t, api, cut.Id, false)
	require.NoError(t, err)
	assert.Equal(t, "VX-SEQ2", res.VXID)
	assert.Len(t, writer.created, 2)
}

func TestRoughCutSaveRunAsFallback(t *testing.T) {
	for name, tc := range map[string]struct {
		users       cantemoUsers
		refuseRunAs bool
	}{
		"no Cantemo user": {users: fakeUsers{}},
		"no lookup":       {users: nil},
		"RunAs refused":   {users: fakeUsers{roughCutTestEmail: "editor.name"}, refuseRunAs: true},
	} {
		t.Run(name, func(t *testing.T) {
			writer := newFakeWriter()
			writer.refuseRunAs = tc.refuseRunAs
			api := newTestRoughCutAPI(t, writer, tc.users)
			cut := saveTestRoughCut(t, api, createTestRoughCut(t, api), meetSeg(0, 25))

			res, err := saveToMB(t, api, cut.Id, false)
			require.NoError(t, err)
			require.Len(t, writer.created, 1)
			assert.Empty(t, writer.created[0].runAs, "saved as the service account")
			assert.Equal(t, roughCutTestEmail, res.RoughCut.SavedBy)
		})
	}
}

func TestRoughCutSaveFailures(t *testing.T) {
	ctx := context.Background()
	stored := func(t *testing.T, api *RoughCutAPI, id string) editorial.RoughCut {
		t.Helper()
		c, err := api.queries.GetRoughCut(ctx, id)
		require.NoError(t, err)
		return c
	}

	t.Run("failed first write is retried into the same item", func(t *testing.T) {
		writer := newFakeWriter()
		api := newTestRoughCutAPI(t, writer, nil)
		cut := saveTestRoughCut(t, api, createTestRoughCut(t, api), meetSeg(0, 25))

		writer.failPut = true
		_, err := saveToMB(t, api, cut.Id, false)
		require.Error(t, err)
		c := stored(t, api, cut.Id)
		assert.Empty(t, c.SavedVxid, "the draft doesn't point at an empty item")
		assert.Equal(t, "VX-SEQ1", c.PendingVxid)

		res, err := saveToMB(t, api, cut.Id, false)
		require.NoError(t, err)
		assert.Equal(t, "VX-SEQ1", res.VXID)
		assert.Len(t, writer.created, 1)
		assert.Empty(t, stored(t, api, cut.Id).PendingVxid, "no longer pending once written")
	})

	t.Run("failed Save as new keeps the last good cut", func(t *testing.T) {
		writer := newFakeWriter()
		api := newTestRoughCutAPI(t, writer, nil)
		cut := saveTestRoughCut(t, api, createTestRoughCut(t, api), meetSeg(0, 25))
		_, err := saveToMB(t, api, cut.Id, false)
		require.NoError(t, err)
		before := stored(t, api, cut.Id)

		writer.failPut = true
		_, err = saveToMB(t, api, cut.Id, true)
		require.Error(t, err)
		after := stored(t, api, cut.Id)
		assert.Equal(t, "VX-SEQ1", after.SavedVxid)
		assert.Equal(t, before.SavedAt, after.SavedAt)
		assert.Equal(t, "VX-SEQ2", after.PendingVxid)

		// A plain Save still updates the last good cut ...
		res, err := saveToMB(t, api, cut.Id, false)
		require.NoError(t, err)
		assert.Equal(t, "VX-SEQ1", res.VXID)
		// ... and retrying Save as new reuses the pending item.
		res, err = saveToMB(t, api, cut.Id, true)
		require.NoError(t, err)
		assert.Equal(t, "VX-SEQ2", res.VXID)
		assert.Len(t, writer.created, 2)
		assert.Contains(t, writer.sequences, "VX-SEQ2")
		assert.Empty(t, stored(t, api, cut.Id).PendingVxid)
	})

	t.Run("pending item deleted meanwhile is replaced", func(t *testing.T) {
		writer := newFakeWriter()
		api := newTestRoughCutAPI(t, writer, nil)
		cut := saveTestRoughCut(t, api, createTestRoughCut(t, api), meetSeg(0, 25))
		writer.failPut = true
		_, err := saveToMB(t, api, cut.Id, false)
		require.Error(t, err)
		writer.missing["VX-SEQ1"] = true

		res, err := saveToMB(t, api, cut.Id, false)
		require.NoError(t, err)
		assert.Equal(t, "VX-SEQ2", res.VXID)
	})

	t.Run("saved cut deleted in Mediabanken", func(t *testing.T) {
		writer := newFakeWriter()
		api := newTestRoughCutAPI(t, writer, nil)
		cut := saveTestRoughCut(t, api, createTestRoughCut(t, api), meetSeg(0, 25))
		_, err := saveToMB(t, api, cut.Id, false)
		require.NoError(t, err)
		writer.missing["VX-SEQ1"] = true

		_, err = saveToMB(t, api, cut.Id, false)
		assert.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err), "Save says to use Save as new")
		assert.True(t, cutGone(err), "with the reason, so the editor offers Save as new")
		res, err := saveToMB(t, api, cut.Id, true)
		require.NoError(t, err)
		assert.Equal(t, "VX-SEQ2", res.VXID)
	})

	t.Run("refused cuts create nothing", func(t *testing.T) {
		writer := newFakeWriter()
		api := newTestRoughCutAPI(t, writer, nil)
		for name, segs := range map[string][]*apiv1.RoughCutSegment{
			"30 fps source":                  {{VXID: "VX-NTSC", InSamples: 0, OutSamples: 50, Timebase: 50}},
			"timebase 50 on a 25 fps source": {{VXID: "VX-MEET", InSamples: 15001, OutSamples: 15100, Timebase: 50}},
			"past the end":                   {meetSeg(169000, 169257)},
			"no clips":                       nil,
		} {
			c := saveTestRoughCut(t, api, createTestRoughCut(t, api), segs...)
			_, err := saveToMB(t, api, c.Id, false)
			assert.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err), name)
			assert.False(t, cutGone(err), "%s: not the cut gone, so the editor shows why", name)
			if name == "30 fps source" {
				assert.Contains(t, err.Error(), "30 fps")
			}
		}
		assert.Empty(t, writer.created)

		// Up to the last frame is fine.
		last := saveTestRoughCut(t, api, createTestRoughCut(t, api), meetSeg(169000, 169256))
		_, err := saveToMB(t, api, last.Id, false)
		require.NoError(t, err)
	})
}

// Saving to Mediabanken needs the version the user saw: a draft changed
// since (a late autosave, a colleague) is not saved unseen.
func TestRoughCutSaveToMediabankenVersion(t *testing.T) {
	writer := newFakeWriter()
	api := newTestRoughCutAPI(t, writer, nil)
	shown := saveTestRoughCut(t, api, createTestRoughCut(t, api), meetSeg(0, 25))
	saveTestRoughCut(t, api, shown, meetSeg(0, 50)) // changed after it was shown

	_, err := api.SaveRoughCutToMediabanken(context.Background(), connect.NewRequest(&apiv1.SaveRoughCutToMediabankenRequest{Id: shown.Id, Version: shown.Version}))
	assert.Equal(t, connect.CodeAborted, connect.CodeOf(err))
	_, err = api.SaveRoughCutToMediabanken(context.Background(), connect.NewRequest(&apiv1.SaveRoughCutToMediabankenRequest{Id: shown.Id}))
	assert.Equal(t, connect.CodeAborted, connect.CodeOf(err), "no version")
	assert.Empty(t, writer.created)
}

// Vidispine answers RunAs with 401 for an unknown user and 403 for one who
// may not create items; both mean "save as the service account".
func TestSequenceWriterRunAsRefused(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("RunAs") != "" {
				w.WriteHeader(status)
				return
			}
			w.Header().Set("Content-Type", "application/xml")
			_, _ = w.Write([]byte(`<ItemDocument xmlns="http://xml.vidispine.com/schema/vidispine" id="VX-9"/>`))
		}))
		w := newVidispineREST(srv.URL, "u", "p")
		_, err := w.CreateSequenceItem(context.Background(), "t", "some.user")
		assert.ErrorIs(t, err, errRunAsRefused, "status %d", status)
		id, err := w.CreateSequenceItem(context.Background(), "t", "")
		require.NoError(t, err)
		assert.Equal(t, "VX-9", id)
		srv.Close()
	}
}

func TestPickUserByEmail(t *testing.T) {
	users := []cantemoUser{
		{Username: "ola.nordmann", Email: "Ola.Nordmann@example.org"},
		{Username: "other", Email: "ola.nordmann@example.org.example"},
		{Username: "dup1", Email: "shared@example.org"},
		{Username: "dup2", Email: "shared@example.org"},
	}
	u, ok := pickUserByEmail(users, "ola.nordmann@example.org")
	assert.True(t, ok)
	assert.Equal(t, "ola.nordmann", u)
	_, ok = pickUserByEmail(users, "shared@example.org")
	assert.False(t, ok, "two users with one email")
	_, ok = pickUserByEmail(users, "nobody@example.org")
	assert.False(t, ok)

	// The shape Cantemo 6 answers with (checked on the sandbox).
	got, err := parseCantemoUsers([]byte(`{"users":[{"username":"a","email":"a@x","is_active":true,"groups":["g"]}],"total":1}`))
	require.NoError(t, err)
	assert.Equal(t, []cantemoUser{{Username: "a", Email: "a@x"}}, got)
	_, err = parseCantemoUsers([]byte(`<html>`))
	assert.Error(t, err)
}

// The videos in the Sources panel are saved with the draft, each with its
// own Keep gaps: the meeting first (added, Keep gaps on, when missing), the
// others in order, without empty entries or repeats, replaced on every save.
func TestRoughCutSources(t *testing.T) {
	ctx := context.Background()
	api := newTestRoughCutAPI(t, newFakeWriter(), nil)
	cut := createTestRoughCut(t, api)
	type src = apiv1.RoughCutSource
	meetingOn := &src{Vxid: "VX-MEET", KeepGaps: true}
	// A new draft has no rows: just the meeting, with Keep gaps on.
	assertSources := func(want []*src, got []*src) {
		t.Helper()
		require.Len(t, got, len(want))
		for i := range want {
			assert.Equal(t, want[i].Vxid, got[i].Vxid, "source %d", i)
			assert.Equal(t, want[i].KeepGaps, got[i].KeepGaps, "keep gaps of %s", want[i].Vxid)
		}
	}
	assertSources([]*src{meetingOn}, cut.Sources)

	save := func(version int64, sources ...*src) *apiv1.RoughCut {
		res, err := api.SaveRoughCut(ctx, connect.NewRequest(&apiv1.SaveRoughCutRequest{
			Id: cut.Id, Version: version, Title: cut.Title, Sources: sources,
		}))
		require.NoError(t, err)
		return res.Msg
	}
	saved := save(cut.Version,
		&src{Vxid: "VX-B", KeepGaps: false},
		&src{Vxid: "VX-MEET", KeepGaps: false},
		&src{Vxid: ""},
		&src{Vxid: "VX-A", KeepGaps: true},
		&src{Vxid: "VX-B", KeepGaps: true},
	)
	want := []*src{{Vxid: "VX-MEET"}, {Vxid: "VX-B"}, {Vxid: "VX-A", KeepGaps: true}}
	assertSources(want, saved.Sources)

	got, err := api.GetRoughCut(ctx, connect.NewRequest(&apiv1.GetRoughCutRequest{Id: cut.Id}))
	require.NoError(t, err)
	assertSources(want, got.Msg.Sources)

	// The meeting left out: added back, Keep gaps on.
	saved = save(saved.Version, &src{Vxid: "VX-A"})
	assertSources([]*src{meetingOn, {Vxid: "VX-A"}}, saved.Sources)

	// The drafts list doesn't carry them.
	list, err := api.ListRoughCuts(ctx, connect.NewRequest(&apiv1.ListRoughCutsRequest{}))
	require.NoError(t, err)
	require.Len(t, list.Msg.RoughCuts, 1)
	assert.Empty(t, list.Msg.RoughCuts[0].Sources)

	// Not a VXID, or too many: refused, nothing changed.
	for _, bad := range [][]*src{
		{{Vxid: "VX-1; DROP"}},
		func() []*src {
			many := make([]*src, maxRoughCutSources+1)
			for i := range many {
				many[i] = &src{Vxid: fmt.Sprintf("VX-%d", i+1)}
			}
			return many
		}(),
	} {
		_, err := api.SaveRoughCut(ctx, connect.NewRequest(&apiv1.SaveRoughCutRequest{
			Id: cut.Id, Version: saved.Version, Title: cut.Title, Sources: bad,
		}))
		assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	}
	got, err = api.GetRoughCut(ctx, connect.NewRequest(&apiv1.GetRoughCutRequest{Id: cut.Id}))
	require.NoError(t, err)
	assert.Equal(t, saved.Version, got.Msg.Version)
}

// cutGone: the error carries the "cut gone" reason (roughCutCutGone).
func cutGone(err error) bool {
	var ce *connect.Error
	if !errors.As(err, &ce) {
		return false
	}
	for _, d := range ce.Details() {
		v, derr := d.Value()
		if s, ok := v.(*wrapperspb.StringValue); derr == nil && ok && s.GetValue() == roughCutCutGone {
			return true
		}
	}
	return false
}

// A long Vidispine answer in an error is cut on a character boundary.
func TestTrimAnswer(t *testing.T) {
	assert.Equal(t, "short", trimAnswer("  short \n", 300))
	// "ø" is two bytes: a cut at 3 bytes would split it.
	got := trimAnswer("abøcd", 3)
	assert.Equal(t, "ab…", got)
	assert.True(t, utf8.ValidString(got))
	assert.Equal(t, "abø…", trimAnswer("abøcd", 4))
}

func TestInternalErrHidesDetails(t *testing.T) {
	err := internalErr(fmt.Errorf("create item: 500 Internal Server Error: <html>stack trace</html>"))
	var ce *connect.Error
	if !errors.As(err, &ce) || ce.Code() != connect.CodeInternal {
		t.Fatalf("want CodeInternal, got %v", err)
	}
	if strings.Contains(ce.Message(), "stack trace") || strings.Contains(ce.Message(), "create item") {
		t.Fatalf("details leaked to the client: %q", ce.Message())
	}
}

// Without the Rough Cut permission, being logged in is not enough: every
// RPC refuses, the ones reading Mediabanken with the service account first.
func TestRoughCutNeedsItsPermission(t *testing.T) {
	ctx := context.Background()
	api := newTestRoughCutAPI(t, newFakeWriter(), nil)
	cut := createTestRoughCut(t, api)

	t.Setenv("DEBUG_AUTH_EMAIL", "stranger@bcc.media")
	denied := func(name string, err error) {
		t.Helper()
		assert.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err), name)
	}
	_, err := api.GetRoughCutAsset(ctx, connect.NewRequest(&apiv1.GetRoughCutAssetRequest{VXID: "VX-MEET"}))
	denied("GetRoughCutAsset", err)
	_, err = api.ListMediabankenCuts(ctx, connect.NewRequest(&apiv1.ListMediabankenCutsRequest{SourceVxid: "VX-MEET"}))
	denied("ListMediabankenCuts", err)
	_, err = api.ContinueMediabankenCut(ctx, connect.NewRequest(&apiv1.ContinueMediabankenCutRequest{VXID: "VX-CUT5"}))
	denied("ContinueMediabankenCut", err)
	_, err = api.CreateRoughCut(ctx, connect.NewRequest(&apiv1.CreateRoughCutRequest{SourceVxid: "VX-MEET"}))
	denied("CreateRoughCut", err)
	_, err = api.ListRoughCuts(ctx, connect.NewRequest(&apiv1.ListRoughCutsRequest{}))
	denied("ListRoughCuts", err)
	_, err = api.GetRoughCut(ctx, connect.NewRequest(&apiv1.GetRoughCutRequest{Id: cut.Id}))
	denied("GetRoughCut", err)
	_, err = api.ListIntroOutro(ctx, connect.NewRequest(&apiv1.Void{}))
	denied("ListIntroOutro", err)

	// A tools admin has every permission, this one included.
	usePermissionsFile(t, `{"stranger@bcc.media":{"bmm":{},"admin":true}}`)
	_, err = api.GetRoughCutAsset(ctx, connect.NewRequest(&apiv1.GetRoughCutAssetRequest{VXID: "VX-MEET"}))
	assert.NoError(t, err)
}
