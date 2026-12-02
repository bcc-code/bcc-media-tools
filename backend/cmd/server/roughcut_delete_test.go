package main

import (
	"context"
	"testing"
	"time"

	apiv1 "bcc-media-tools/api/v1"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func deleteRoughCut(api *RoughCutAPI, id string) error {
	_, err := api.DeleteRoughCut(context.Background(), connect.NewRequest(&apiv1.DeleteRoughCutRequest{Id: id}))
	return err
}

// createRoughCutAs starts a draft as someone else; requests after it are the
// test user's again.
func createRoughCutAs(t *testing.T, api *RoughCutAPI, email string) *apiv1.RoughCut {
	t.Helper()
	t.Setenv("DEBUG_AUTH_EMAIL", email)
	cut := createTestRoughCut(t, api)
	t.Setenv("DEBUG_AUTH_EMAIL", roughCutTestEmail)
	return cut
}

func listedDraft(t *testing.T, api *RoughCutAPI, id string) *apiv1.RoughCut {
	t.Helper()
	res, err := api.ListRoughCuts(context.Background(), connect.NewRequest(&apiv1.ListRoughCutsRequest{}))
	require.NoError(t, err)
	for _, c := range res.Msg.RoughCuts {
		if c.Id == id {
			return c
		}
	}
	return nil
}

// Whoever started a draft deletes it, with its clips and sources.
func TestDeleteRoughCut(t *testing.T) {
	actAsToolsAdmin(t, false)
	ctx := context.Background()
	writer := newFakeWriter()
	api := newTestRoughCutAPI(t, writer, nil)
	cut := createTestRoughCut(t, api)
	_, err := api.SaveRoughCut(ctx, connect.NewRequest(&apiv1.SaveRoughCutRequest{
		Id: cut.Id, Version: cut.Version, Title: cut.Title,
		Segments: []*apiv1.RoughCutSegment{meetSeg(100, 200)},
		Sources:  []*apiv1.RoughCutSource{{Vxid: "VX-MEET", KeepGaps: true}, {Vxid: "VX-INTRO"}},
	}))
	require.NoError(t, err)
	assert.True(t, listedDraft(t, api, cut.Id).CanDelete, "the person who started it")

	require.NoError(t, deleteRoughCut(api, cut.Id))
	assert.Nil(t, listedDraft(t, api, cut.Id))
	_, err = api.GetRoughCut(ctx, connect.NewRequest(&apiv1.GetRoughCutRequest{Id: cut.Id}))
	assert.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
	segs, err := api.queries.ListRoughCutSegments(ctx, cut.Id)
	require.NoError(t, err)
	assert.Empty(t, segs)
	sources, err := api.queries.ListRoughCutSources(ctx, cut.Id)
	require.NoError(t, err)
	assert.Empty(t, sources)
	assert.Empty(t, writer.created, "Mediabanken is not touched")

	// Gone already, or never there.
	assert.Equal(t, connect.CodeNotFound, connect.CodeOf(deleteRoughCut(api, cut.Id)))
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(deleteRoughCut(api, "")))

	// A save from a tab that still has it open finds it gone.
	_, err = api.SaveRoughCut(ctx, connect.NewRequest(&apiv1.SaveRoughCutRequest{Id: cut.Id, Version: 2}))
	assert.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
}

// Others can't delete a draft someone else started; tools admins can.
func TestDeleteRoughCutPermissions(t *testing.T) {
	api := newTestRoughCutAPI(t, newFakeWriter(), nil)

	actAsToolsAdmin(t, false)
	kari := createRoughCutAs(t, api, "kari@bcc.media")
	assert.False(t, listedDraft(t, api, kari.Id).CanDelete)
	assert.Equal(t, connect.CodePermissionDenied, connect.CodeOf(deleteRoughCut(api, kari.Id)))
	assert.NotNil(t, listedDraft(t, api, kari.Id), "still there")

	// The creator, whatever the case of the email.
	upper := createRoughCutAs(t, api, "EDITOR@bcc.media")
	assert.True(t, listedDraft(t, api, upper.Id).CanDelete)

	actAsToolsAdmin(t, true)
	assert.True(t, listedDraft(t, api, kari.Id).CanDelete)
	require.NoError(t, deleteRoughCut(api, kari.Id))
	assert.Nil(t, listedDraft(t, api, kari.Id))
}

// The cut saved from a deleted draft stays in Mediabanken and is continued
// into a new draft from there.
func TestDeleteRoughCutKeepsMediabankenCut(t *testing.T) {
	actAsToolsAdmin(t, false)
	ctx := context.Background()
	writer := newFakeWriter()
	api := newTestRoughCutAPI(t, writer, nil)
	cut := createTestRoughCut(t, api)
	saveTestRoughCut(t, api, cut, meetSeg(7500, 9000))
	saved, err := saveToMB(t, api, cut.Id, false)
	require.NoError(t, err)

	require.NoError(t, deleteRoughCut(api, cut.Id))
	assert.Contains(t, writer.sequences, saved.VXID, "the cut stays")

	// What Mediabanken holds now: the sequence just written.
	items := api.items.(*fakeItems)
	items.addCut(t, saved.VXID, "Søndag", time.Now(),
		seqClip{VXID: "VX-MEET", In: 7500, Out: 9000, Timebase: 25, Channels: 16})
	res, err := api.ContinueMediabankenCut(ctx, connect.NewRequest(&apiv1.ContinueMediabankenCutRequest{VXID: saved.VXID, SourceVxid: "VX-MEET"}))
	require.NoError(t, err)
	assert.NotEqual(t, cut.Id, res.Msg.Id, "a new draft")
	assert.Equal(t, saved.VXID, res.Msg.SavedVxid, "that saves to the same cut")
	require.Len(t, res.Msg.Segments, 1)
	assert.Equal(t, int64(9000), res.Msg.Segments[0].OutSamples)
}

// Tabs with the draft open are told who deleted it, and the stream ends; a
// tab reconnecting afterwards is told too.
func TestDeleteRoughCutTellsOpenTabs(t *testing.T) {
	actAsToolsAdmin(t, false)
	api := newTestRoughCutAPI(t, newFakeWriter(), nil)
	cut := createTestRoughCut(t, api)

	kari := startRoughCutWatch(t, api, cut.Id, "tab-kari", "kari@bcc.media")
	kari.next(t, func(ev *apiv1.RoughCutEvent) bool { return ev.RoughCut != nil })

	require.NoError(t, deleteRoughCut(api, cut.Id))
	ev := kari.next(t, func(ev *apiv1.RoughCutEvent) bool { return ev.Deleted })
	assert.Equal(t, roughCutTestEmail, ev.DeletedBy)
	assert.Nil(t, ev.RoughCut)
	require.NoError(t, kari.stop())
	assert.Empty(t, api.hub.openBy(cut.Id))

	var events []*apiv1.RoughCutEvent
	err := api.watch(context.Background(), cut.Id, "tab-later", "ola@bcc.media", func(ev *apiv1.RoughCutEvent) error {
		events = append(events, ev)
		return nil
	})
	require.NoError(t, err)
	require.Len(t, events, 1)
	assert.True(t, events[0].Deleted)
	assert.Equal(t, roughCutTestEmail, events[0].DeletedBy)
}

// A delete waits for a save to Mediabanken on its way (it holds the draft's
// lock), so the save is never cut short.
func TestDeleteRoughCutWaitsForSave(t *testing.T) {
	actAsToolsAdmin(t, false)
	api := newTestRoughCutAPI(t, newFakeWriter(), nil)
	cut := createTestRoughCut(t, api)

	unlock := api.saving.lock(cut.Id) // as SaveRoughCutToMediabanken does
	done := make(chan error, 1)
	go func() { done <- deleteRoughCut(api, cut.Id) }()
	select {
	case <-done:
		t.Fatal("deleted during a save")
	case <-time.After(50 * time.Millisecond):
	}
	assert.NotNil(t, listedDraft(t, api, cut.Id))

	unlock()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("delete never ran")
	}
	assert.Nil(t, listedDraft(t, api, cut.Id))
}

// A watcher that wakes to find its draft gone says so and ends, also when
// the hub doesn't know who deleted it (e.g. the draft went before the tab
// joined the hub).
func TestRoughCutWatchFindsDraftGone(t *testing.T) {
	api := newTestRoughCutAPI(t, newFakeWriter(), nil)
	cut := createTestRoughCut(t, api)
	tab := startRoughCutWatch(t, api, cut.Id, "tab", "kari@bcc.media")
	tab.next(t, func(ev *apiv1.RoughCutEvent) bool { return ev.RoughCut != nil })

	n, err := api.queries.DeleteRoughCut(context.Background(), cut.Id)
	require.NoError(t, err)
	require.Equal(t, int64(1), n)
	api.hub.changed(cut.Id)

	ev := tab.next(t, func(ev *apiv1.RoughCutEvent) bool { return ev.Deleted })
	assert.Empty(t, ev.DeletedBy)
	require.NoError(t, tab.stop())
	assert.Empty(t, api.hub.openBy(cut.Id))
}
