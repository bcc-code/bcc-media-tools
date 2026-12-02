package main

import (
	apiv1 "bcc-media-tools/api/v1"
	"context"
	"fmt"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/bcc-code/bcc-media-flows/services/vidispine/vsapi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// actAsToolsAdmin makes the test user (roughCutTestEmail) a tools admin, or
// an ordinary user when admin is false.
func actAsToolsAdmin(t *testing.T, admin bool) {
	t.Helper()
	usePermissionsFile(t, fmt.Sprintf(`{%q:{"bmm":{},"admin":%t}}`, roughCutTestEmail, admin))
}

func addIntroOutro(api *RoughCutAPI, kind, vxID string) (*apiv1.IntroOutro, error) {
	res, err := api.AddIntroOutro(context.Background(), connect.NewRequest(&apiv1.AddIntroOutroRequest{Kind: kind, VXID: vxID}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func listIntroOutro(t *testing.T, api *RoughCutAPI) []*apiv1.IntroOutro {
	t.Helper()
	res, err := api.ListIntroOutro(context.Background(), connect.NewRequest(&apiv1.Void{}))
	require.NoError(t, err)
	return res.Msg.Entries
}

func TestIntroOutroLists(t *testing.T) {
	ctx := context.Background()
	api := newTestRoughCutAPI(t, newFakeWriter(), nil)
	actAsToolsAdmin(t, true)

	assert.Empty(t, listIntroOutro(t, api), "empty at the start")

	intro, err := addIntroOutro(api, "intro", " VX-INTRO ")
	require.NoError(t, err)
	assert.Equal(t, "intro", intro.Kind)
	assert.Equal(t, "VX-INTRO", intro.VXID, "spaces around a pasted VXID are dropped")
	assert.Equal(t, "Intro", intro.Title)
	assert.Equal(t, int32(50), intro.FrameRate)
	assert.Equal(t, int64(500), intro.DurationFrames)
	assert.Equal(t, roughCutTestEmail, intro.AddedBy)
	assert.WithinDuration(t, time.Now(), intro.AddedAt.AsTime(), time.Minute)

	outro, err := addIntroOutro(api, "outro", "VX-OUTRO")
	require.NoError(t, err)
	// The same video may be in both lists.
	_, err = addIntroOutro(api, "outro", "VX-INTRO")
	require.NoError(t, err)

	_, err = addIntroOutro(api, "intro", "VX-INTRO")
	assert.Equal(t, connect.CodeAlreadyExists, connect.CodeOf(err), "once per list")

	list := listIntroOutro(t, api)
	require.Len(t, list, 3)
	assert.Equal(t, []string{"intro:VX-INTRO", "outro:VX-OUTRO", "outro:VX-INTRO"}, kindsAndVxids(list), "by kind, oldest first")

	_, err = api.RemoveIntroOutro(ctx, connect.NewRequest(&apiv1.RemoveIntroOutroRequest{Id: outro.Id}))
	require.NoError(t, err)
	assert.Equal(t, []string{"intro:VX-INTRO", "outro:VX-INTRO"}, kindsAndVxids(listIntroOutro(t, api)))

	_, err = api.RemoveIntroOutro(ctx, connect.NewRequest(&apiv1.RemoveIntroOutroRequest{Id: outro.Id}))
	assert.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
	_, err = api.RemoveIntroOutro(ctx, connect.NewRequest(&apiv1.RemoveIntroOutroRequest{}))
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func TestIntroOutroRefuses(t *testing.T) {
	api := newTestRoughCutAPI(t, newFakeWriter(), nil)
	actAsToolsAdmin(t, true)
	items := api.items.(*fakeItems)
	items.addCut(t, "VX-OLD", "Old cut", time.Now(), seqClip{VXID: "VX-MEET", In: 0, Out: 250, Timebase: 25, Channels: 2})

	for _, tc := range []struct {
		name, kind, vxID string
		code             connect.Code
	}{
		{"unknown kind", "middle", "VX-INTRO", connect.CodeInvalidArgument},
		{"no VXID", "intro", " ", connect.CodeInvalidArgument},
		{"not in Mediabanken", "intro", "VX-MISSING", connect.CodeNotFound},
		{"a cut", "intro", "VX-OLD", connect.CodeInvalidArgument},
		{"no video", "outro", "VX-AUDIO", connect.CodeInvalidArgument},
		{"30 fps", "outro", "VX-NTSC", connect.CodeInvalidArgument},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := addIntroOutro(api, tc.kind, tc.vxID)
			assert.Equal(t, tc.code, connect.CodeOf(err))
		})
	}
	assert.Empty(t, listIntroOutro(t, api))

	// A 29.97 video is refused with its own frame rate, as saving says it.
	api.shapes = withShape(api.shapes, "VX-2997", vsapi.Shape{
		Tag: []string{"original"},
		VideoComponent: []vsapi.VideoComponent{{
			RealBaseFrameRate: vsapi.Fraction{Numerator: 30000, Denominator: 1001},
		}},
	})
	items.infos["VX-2997"] = itemInfo{Title: "29.97"}
	_, err := addIntroOutro(api, "intro", "VX-2997")
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	assert.Contains(t, err.Error(), "29.97 fps")
}

func TestIntroOutroRemovedStaysInDraft(t *testing.T) {
	ctx := context.Background()
	api := newTestRoughCutAPI(t, newFakeWriter(), nil)
	actAsToolsAdmin(t, true)
	entry, err := addIntroOutro(api, "intro", "VX-INTRO")
	require.NoError(t, err)

	cut := createTestRoughCut(t, api)
	cut.IntroVxid = "VX-INTRO"
	cut = saveTestRoughCut(t, api, cut, meetSeg(0, 250))

	_, err = api.RemoveIntroOutro(ctx, connect.NewRequest(&apiv1.RemoveIntroOutroRequest{Id: entry.Id}))
	require.NoError(t, err)
	got, err := api.GetRoughCut(ctx, connect.NewRequest(&apiv1.GetRoughCutRequest{Id: cut.Id}))
	require.NoError(t, err)
	assert.Equal(t, "VX-INTRO", got.Msg.IntroVxid)
}

func TestContinueMediabankenCutFindsIntroOutro(t *testing.T) {
	ctx := context.Background()
	api := newTestRoughCutAPI(t, newFakeWriter(), nil)
	actAsToolsAdmin(t, true)
	items := api.items.(*fakeItems)
	_, err := addIntroOutro(api, "intro", "VX-INTRO")
	require.NoError(t, err)
	_, err = addIntroOutro(api, "outro", "VX-OUTRO")
	require.NoError(t, err)

	intro := seqClip{VXID: "VX-INTRO", In: 0, Out: 500, Timebase: 50, Channels: 8}
	outro := seqClip{VXID: "VX-OUTRO", In: 0, Out: 250, Timebase: 50, Channels: 8}
	meet := seqClip{VXID: "VX-MEET", In: 7500, Out: 9000, Timebase: 25, Channels: 16}
	cont := func(vxID string, clips ...seqClip) *apiv1.RoughCut {
		t.Helper()
		items.addCut(t, vxID, vxID, time.Now(), clips...)
		res, err := api.ContinueMediabankenCut(ctx, connect.NewRequest(&apiv1.ContinueMediabankenCutRequest{VXID: vxID, SourceVxid: "VX-MEET"}))
		require.NoError(t, err)
		return res.Msg
	}

	both := cont("VX-CUT1", intro, meet, outro)
	assert.Equal(t, "VX-INTRO", both.IntroVxid)
	assert.Equal(t, "VX-OUTRO", both.OutroVxid)
	require.Len(t, both.Segments, 1)
	assert.Equal(t, "VX-MEET", both.Segments[0].VXID)

	// A frame off from rounding still counts as whole.
	nearly := intro
	nearly.Out = 499
	near := cont("VX-CUT6", nearly, meet, outro)
	assert.Equal(t, "VX-INTRO", near.IntroVxid)
	assert.Len(t, near.Segments, 1)

	// Only whole videos count: a trimmed intro stays a clip.
	trimmed := intro
	trimmed.Out = 400
	partial := cont("VX-CUT2", trimmed, meet, outro)
	assert.Empty(t, partial.IntroVxid)
	assert.Equal(t, "VX-OUTRO", partial.OutroVxid)
	assert.Len(t, partial.Segments, 2)

	// The intro only counts at the start, the outro only at the end.
	swapped := cont("VX-CUT3", outro, meet, intro)
	assert.Empty(t, swapped.IntroVxid)
	assert.Empty(t, swapped.OutroVxid)
	assert.Len(t, swapped.Segments, 3)

	// The meeting is the item with the most time in the cut once the intro
	// and outro are out, even when they are longer than its clips.
	items.addCut(t, "VX-CUT5", "VX-CUT5", time.Now(), intro, seqClip{VXID: "VX-MEET", In: 0, Out: 100, Timebase: 25, Channels: 16}, outro)
	res, err := api.ContinueMediabankenCut(ctx, connect.NewRequest(&apiv1.ContinueMediabankenCutRequest{VXID: "VX-CUT5"}))
	require.NoError(t, err)
	assert.Equal(t, "VX-MEET", res.Msg.SourceVxid)
	assert.Equal(t, "VX-INTRO", res.Msg.IntroVxid)

	// At least one clip stays a clip.
	only := cont("VX-CUT4", intro, outro)
	assert.Equal(t, "VX-INTRO", only.IntroVxid)
	assert.Empty(t, only.OutroVxid)
	require.Len(t, only.Segments, 1)
	assert.Equal(t, "VX-OUTRO", only.Segments[0].VXID)
}

func kindsAndVxids(list []*apiv1.IntroOutro) []string {
	out := make([]string, len(list))
	for i, e := range list {
		out[i] = e.Kind + ":" + e.VXID
	}
	return out
}

func TestIntroOutroOnlyToolsAdmins(t *testing.T) {
	ctx := context.Background()
	api := newTestRoughCutAPI(t, newFakeWriter(), nil)

	actAsToolsAdmin(t, true)
	entry, err := addIntroOutro(api, "intro", "VX-INTRO")
	require.NoError(t, err)
	res, err := api.ListIntroOutro(ctx, connect.NewRequest(&apiv1.Void{}))
	require.NoError(t, err)
	assert.True(t, res.Msg.CanManage)

	// Everyone else sees and picks from the lists, but can't change them,
	// whatever client they use.
	actAsToolsAdmin(t, false)
	res, err = api.ListIntroOutro(ctx, connect.NewRequest(&apiv1.Void{}))
	require.NoError(t, err)
	assert.False(t, res.Msg.CanManage)
	require.Len(t, res.Msg.Entries, 1)

	_, err = addIntroOutro(api, "outro", "VX-INTRO")
	assert.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	_, err = api.RemoveIntroOutro(ctx, connect.NewRequest(&apiv1.RemoveIntroOutroRequest{Id: entry.Id}))
	assert.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	assert.Len(t, listIntroOutro(t, api), 1, "nothing removed")

	cut := createTestRoughCut(t, api)
	cut.IntroVxid = entry.VXID
	saved := saveTestRoughCut(t, api, cut, meetSeg(0, 250))
	assert.Equal(t, "VX-INTRO", saved.IntroVxid, "picking still works")

	// Someone not in the permissions file at all is no admin either.
	t.Setenv("DEBUG_AUTH_EMAIL", "stranger@bcc.media")
	_, err = addIntroOutro(api, "outro", "VX-INTRO")
	assert.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
}
