//go:build integration

package main

// Saves a rough cut to a real Vidispine and reads it back. It creates sequence
// items, so run it against the sandbox only:
//
//	VIDISPINE_TEST_URL=http://c6.lan.bcc.media:8080/API \
//	[RCE_TEST_EMAIL=…] \
//	go test -tags integration ./cmd/server/ -run TestRoughCutAgainstVidispine -v
//
// Credentials (VIDISPINE_*, CANTEMO_*) are read from backend/.env.
// Sources default to a 25 fps meeting (VX-519332, 16 channels) and a 50 fps
// clip used as intro (VX-516952, 8 channels); override with RCE_TEST_MEETING
// and RCE_TEST_INTRO. With RCE_TEST_EMAIL, the cut is created as the Cantemo
// user with that email (RunAs).
//
// The test deletes the items it created, and the relations Vidispine left on
// the sources (deleting an item does not remove them). VIDISPINE_TEST_KEEP=1
// keeps them to look at in Cantemo; clean up with scripts/rce (README).

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"

	apiv1 "bcc-media-tools/api/v1"

	"connectrpc.com/connect"
	"github.com/bcc-code/bcc-media-flows/services/vidispine/vsapi"
	"github.com/bcc-code/bcc-media-flows/services/vidispine/vscommon"
	"github.com/go-resty/resty/v2"
	"github.com/joho/godotenv"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func TestRoughCutAgainstVidispine(t *testing.T) {
	url := os.Getenv("VIDISPINE_TEST_URL")
	if url == "" {
		t.Skip("set VIDISPINE_TEST_URL")
	}
	// Credentials may come from backend/.env; variables already set win.
	_ = godotenv.Load("../../.env")
	user, pass := os.Getenv("VIDISPINE_USERNAME"), os.Getenv("VIDISPINE_PASSWORD")
	meeting := envOr("RCE_TEST_MEETING", "VX-519332")
	intro := envOr("RCE_TEST_INTRO", "VX-516952")
	ctx := context.Background()

	vs := vsapi.NewClient(vidispineConfig{baseURL: url, username: user, password: pass})
	var users cantemoUsers
	if os.Getenv("CANTEMO_URL") != "" && os.Getenv("RCE_TEST_EMAIL") != "" {
		users = newCantemoUsers(os.Getenv("CANTEMO_URL"), os.Getenv("CANTEMO_TOKEN"))
	}

	api := newTestRoughCutAPI(t, newFakeWriter(), nil)
	api.shapes = vs
	api.writer = newSequenceWriter(url, user, pass)
	api.users = users
	api.items = newMediabankenReader(url, user, pass)
	if email := os.Getenv("RCE_TEST_EMAIL"); email != "" {
		t.Setenv("DEBUG_AUTH_EMAIL", email)
	}

	rest := resty.New().SetBaseURL(strings.TrimRight(url, "/")).SetBasicAuth(user, pass).SetDisableWarn(true)
	var created []string
	t.Cleanup(func() {
		if os.Getenv("VIDISPINE_TEST_KEEP") != "" {
			t.Logf("kept items %v", created)
			return
		}
		for _, id := range created {
			resp, err := rest.R().Delete("/item/" + id)
			if err != nil || !resp.IsSuccess() {
				t.Errorf("delete item %s: %v %s", id, err, resp.Status())
			}
		}
		for _, src := range []string{meeting, intro} {
			rels, err := vs.GetRelations(src)
			if err != nil {
				t.Errorf("relations of %s: %v", src, err)
				continue
			}
			for _, rel := range rels {
				for _, id := range created {
					if rel.Direction.Target == id || rel.Direction.Source == id {
						resp, err := rest.R().Delete("/relation/" + rel.ID)
						if err != nil || (!resp.IsSuccess() && resp.StatusCode() != http.StatusNotFound) {
							t.Errorf("delete relation %s: %v %s", rel.ID, err, resp.Status())
						}
					}
				}
			}
		}
	})

	res, err := api.CreateRoughCut(ctx, connect.NewRequest(&apiv1.CreateRoughCutRequest{SourceVxid: meeting, Title: "RCE TEST - safe to delete"}))
	require.NoError(t, err)
	cut := res.Msg
	cut.IntroVxid = intro
	cut = saveTestRoughCut(t, api, cut,
		&apiv1.RoughCutSegment{VXID: meeting, InSamples: 7500, OutSamples: 9000, Timebase: 25},
		&apiv1.RoughCutSegment{VXID: meeting, InSamples: 30000, OutSamples: 30250, Timebase: 25},
	)

	// Save: creates the item and writes the sequence.
	saved, err := saveToMB(t, api, cut.Id, false)
	require.NoError(t, err)
	created = append(created, saved.VXID)
	t.Logf("saved %s", saved.VXID)

	seq, err := vs.GetSequence(saved.VXID)
	require.NoError(t, err)
	require.NotNil(t, seq)
	var video vsapi.Track
	audio := 0
	for _, tr := range seq.Track {
		if tr.Audio {
			audio++
		} else {
			video = tr
		}
	}
	require.Len(t, video.Segments, 3)
	assert.Equal(t, intro, video.Segments[0].VXID)
	assert.Equal(t, meeting, video.Segments[1].VXID)
	assert.Equal(t, 15000, video.Segments[1].SourceIn.Samples, "7500@25 written as 15000@50")
	assert.Equal(t, 50, video.Segments[1].SourceIn.TimeBase.Denominator)
	assert.Greater(t, audio, 0)

	// Created as the person saving, when they could be matched.
	if users != nil {
		username, ok, err := users.UsernameByEmail(ctx, os.Getenv("RCE_TEST_EMAIL"))
		require.NoError(t, err)
		require.True(t, ok, "RCE_TEST_EMAIL matches one Cantemo user")
		md, err := vs.GetMetadataFields(saved.VXID, []string{"user"})
		require.NoError(t, err)
		assert.Equal(t, username, md.Get(vscommon.FieldType{Value: "user"}, ""), "creator")
	}

	// Vidispine linked the sources to the cut.
	for _, src := range []string{meeting, intro} {
		assert.True(t, relatedTo(t, vs, src, saved.VXID), "%s linked to %s", src, saved.VXID)
	}

	// Opening the meeting finds the cut and the draft that saves to it.
	listed, err := api.ListMediabankenCuts(ctx, connect.NewRequest(&apiv1.ListMediabankenCutsRequest{SourceVxid: meeting}))
	require.NoError(t, err)
	var found *apiv1.MediabankenCut
	for _, c := range listed.Msg.Cuts {
		if c.VXID == saved.VXID {
			found = c
		}
	}
	require.NotNil(t, found, "%s listed for %s", saved.VXID, meeting)
	assert.Equal(t, cut.Id, found.RoughCutId)
	assert.Equal(t, "RCE TEST - safe to delete", found.Title)

	// Save again: same item, replaced sequence.
	cut = saved.RoughCut
	cut = saveTestRoughCut(t, api, cut, &apiv1.RoughCutSegment{VXID: meeting, InSamples: 100, OutSamples: 200, Timebase: 25})
	again, err := saveToMB(t, api, cut.Id, false)
	require.NoError(t, err)
	assert.Equal(t, saved.VXID, again.VXID)
	seq, err = vs.GetSequence(saved.VXID)
	require.NoError(t, err)
	for _, tr := range seq.Track {
		if !tr.Audio {
			assert.Len(t, tr.Segments, 2, "intro + one meeting clip")
		}
	}

	// Save as new: a separate item.
	asNew, err := saveToMB(t, api, cut.Id, true)
	require.NoError(t, err)
	created = append(created, asNew.VXID)
	assert.NotEqual(t, saved.VXID, asNew.VXID)
	assert.True(t, relatedTo(t, vs, meeting, asNew.VXID))
	t.Logf("saved as new %s", asNew.VXID)
}

func relatedTo(t *testing.T, vs *vsapi.Client, src, cut string) bool {
	t.Helper()
	rels, err := vs.GetRelations(src)
	require.NoError(t, err)
	for _, r := range rels {
		if r.Direction.Target == cut || r.Direction.Source == cut {
			return true
		}
	}
	return false
}

// Opens the old editor's cut (read-only: the draft is only in the test
// database). Defaults to the sandbox's VX-519568, a cut of VX-516952.
//
//	VIDISPINE_TEST_URL=http://c6.lan.bcc.media:8080/API \
//	go test -tags integration ./cmd/server/ -run TestRoughCutOpenAgainstVidispine -v
func TestRoughCutOpenAgainstVidispine(t *testing.T) {
	url := os.Getenv("VIDISPINE_TEST_URL")
	if url == "" {
		t.Skip("set VIDISPINE_TEST_URL")
	}
	_ = godotenv.Load("../../.env")
	user, pass := os.Getenv("VIDISPINE_USERNAME"), os.Getenv("VIDISPINE_PASSWORD")
	source := envOr("RCE_TEST_OLD_SOURCE", "VX-516952")
	oldCut := envOr("RCE_TEST_OLD_CUT", "VX-519568")
	ctx := context.Background()

	api := newTestRoughCutAPI(t, newFakeWriter(), nil)
	api.shapes = vsapi.NewClient(vidispineConfig{baseURL: url, username: user, password: pass})
	api.items = newMediabankenReader(url, user, pass)

	asset, err := api.GetRoughCutAsset(ctx, connect.NewRequest(&apiv1.GetRoughCutAssetRequest{VXID: source}))
	require.NoError(t, err)
	t.Logf("asset %+v", asset.Msg)
	assert.NotEmpty(t, asset.Msg.Title)
	assert.Positive(t, asset.Msg.FrameRate)
	assert.Positive(t, asset.Msg.DurationFrames)
	assert.False(t, asset.Msg.IsSequence)

	seqAsset, err := api.GetRoughCutAsset(ctx, connect.NewRequest(&apiv1.GetRoughCutAssetRequest{VXID: oldCut}))
	require.NoError(t, err)
	assert.True(t, seqAsset.Msg.IsSequence)

	listed, err := api.ListMediabankenCuts(ctx, connect.NewRequest(&apiv1.ListMediabankenCutsRequest{SourceVxid: source}))
	require.NoError(t, err)
	var found bool
	for _, c := range listed.Msg.Cuts {
		t.Logf("cut %s %q by %s at %v", c.VXID, c.Title, c.CreatedBy, c.CreatedAt.AsTime())
		if c.VXID == oldCut {
			found = true
			assert.NotEmpty(t, c.CreatedBy)
			assert.NotNil(t, c.CreatedAt)
		}
	}
	assert.True(t, found, "%s listed for %s", oldCut, source)

	cont, err := api.ContinueMediabankenCut(ctx, connect.NewRequest(&apiv1.ContinueMediabankenCutRequest{VXID: oldCut, SourceVxid: source}))
	require.NoError(t, err)
	t.Logf("draft %q with %d clips", cont.Msg.Title, len(cont.Msg.Segments))
	assert.Equal(t, oldCut, cont.Msg.SavedVxid)
	assert.NotEmpty(t, cont.Msg.Segments)
	for _, s := range cont.Msg.Segments {
		assert.Equal(t, asset.Msg.FrameRate, s.Timebase)
	}
}

// TestRoughCutChaptersAgainstVidispine reads the chapters of an item that has
// subclips (VX-465120 on the sandbox: three, from 10:00:00:00 at 25 fps).
func TestRoughCutChaptersAgainstVidispine(t *testing.T) {
	url := os.Getenv("VIDISPINE_TEST_URL")
	if url == "" {
		t.Skip("set VIDISPINE_TEST_URL")
	}
	_ = godotenv.Load("../../.env")
	user, pass := os.Getenv("VIDISPINE_USERNAME"), os.Getenv("VIDISPINE_PASSWORD")
	vxID := envOr("RCE_TEST_CHAPTERS", "VX-465120")

	api := newTestRoughCutAPI(t, newFakeWriter(), nil)
	api.shapes = vsapi.NewClient(vidispineConfig{baseURL: url, username: user, password: pass})
	api.items = newMediabankenReader(url, user, pass)

	asset, err := api.GetRoughCutAsset(context.Background(), connect.NewRequest(&apiv1.GetRoughCutAssetRequest{VXID: vxID}))
	require.NoError(t, err)
	require.NotEmpty(t, asset.Msg.Chapters)
	for _, c := range asset.Msg.Chapters {
		t.Logf("chapter %q %s–%s", c.Title,
			framesTC(c.InFrames+asset.Msg.StartFrames, asset.Msg.FrameRate),
			framesTC(c.OutFrames+asset.Msg.StartFrames, asset.Msg.FrameRate))
		assert.NotEmpty(t, c.Id)
		assert.Less(t, c.InFrames, c.OutFrames)
		assert.LessOrEqual(t, c.OutFrames, asset.Msg.DurationFrames)
	}
}

func framesTC(frames int64, fps int32) string {
	f := int64(fps)
	return fmt.Sprintf("%02d:%02d:%02d:%02d", frames/f/3600, frames/f/60%60, frames/f%60, frames%f)
}
