package main

import (
	"context"
	"testing"

	apiv1 "bcc-media-tools/api/v1"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func startRoughCutWatch(t *testing.T, api *RoughCutAPI, draftID, clientID, email string) *streamTest[*apiv1.RoughCutEvent] {
	t.Helper()
	return startStream(t, func(ctx context.Context, send func(*apiv1.RoughCutEvent) error) error {
		return api.watch(ctx, draftID, clientID, email, send)
	})
}

func presenceEmails(ev *apiv1.RoughCutEvent) []string {
	var out []string
	for _, p := range ev.Presence {
		out = append(out, p.Email)
	}
	return out
}

func listOpenBy(t *testing.T, api *RoughCutAPI, id string) []string {
	t.Helper()
	res, err := api.ListRoughCuts(context.Background(), connect.NewRequest(&apiv1.ListRoughCutsRequest{}))
	require.NoError(t, err)
	for _, c := range res.Msg.RoughCuts {
		if c.Id == id {
			return c.OpenBy
		}
	}
	t.Fatalf("draft %s not listed", id)
	return nil
}

// Two people have a draft open: both see each other, a save by one reaches
// the other, and closing a tab removes it.
func TestRoughCutWatch(t *testing.T) {
	api := newTestRoughCutAPI(t, newFakeWriter(), nil)
	cut := createTestRoughCut(t, api)

	kari := startRoughCutWatch(t, api, cut.Id, "tab-kari", "kari@bcc.media")
	first := kari.next(t, func(ev *apiv1.RoughCutEvent) bool { return ev.RoughCut != nil })
	assert.Equal(t, cut.Id, first.RoughCut.Id)
	assert.Equal(t, int64(1), first.RoughCut.Version)

	ola := startRoughCutWatch(t, api, cut.Id, "tab-ola", "ola@bcc.media")
	ola.next(t, func(ev *apiv1.RoughCutEvent) bool { return ev.RoughCut != nil })
	ev := kari.next(t, func(ev *apiv1.RoughCutEvent) bool { return len(ev.Presence) == 2 })
	assert.Equal(t, []string{"kari@bcc.media", "ola@bcc.media"}, presenceEmails(ev))
	assert.Equal(t, []string{"kari@bcc.media", "ola@bcc.media"}, listOpenBy(t, api, cut.Id))

	saved := saveTestRoughCut(t, api, cut, meetSeg(100, 200))
	ev = kari.next(t, func(ev *apiv1.RoughCutEvent) bool { return ev.RoughCut != nil && ev.RoughCut.Version == saved.Version })
	require.Len(t, ev.RoughCut.Segments, 1)
	assert.Equal(t, int64(100), ev.RoughCut.Segments[0].InSamples)
	assert.Equal(t, roughCutTestEmail, ev.RoughCut.UpdatedBy)
	assert.Len(t, ev.Presence, 2, "a draft event carries presence too")
	ola.next(t, func(ev *apiv1.RoughCutEvent) bool { return ev.RoughCut != nil && ev.RoughCut.Version == saved.Version })

	require.NoError(t, ola.stop())
	ev = kari.next(t, func(ev *apiv1.RoughCutEvent) bool { return len(ev.Presence) == 1 })
	assert.Equal(t, []string{"kari@bcc.media"}, presenceEmails(ev))

	require.NoError(t, kari.stop())
	assert.Empty(t, listOpenBy(t, api, cut.Id))
}

// One person with the draft open in two tabs is listed once.
func TestRoughCutOpenByIsPerPerson(t *testing.T) {
	api := newTestRoughCutAPI(t, newFakeWriter(), nil)
	cut := createTestRoughCut(t, api)
	a := startRoughCutWatch(t, api, cut.Id, "tab-a", "kari@bcc.media")
	b := startRoughCutWatch(t, api, cut.Id, "tab-b", "kari@bcc.media")
	a.next(t, func(ev *apiv1.RoughCutEvent) bool { return len(ev.Presence) == 2 })
	b.next(t, func(ev *apiv1.RoughCutEvent) bool { return len(ev.Presence) == 2 })
	assert.Equal(t, []string{"kari@bcc.media"}, listOpenBy(t, api, cut.Id))
}

// Saving to Mediabanken doesn't change the version, but open tabs still hear
// about it (the header shows where the cut is saved).
func TestRoughCutWatchSeesSaveToMediabanken(t *testing.T) {
	api := newTestRoughCutAPI(t, newFakeWriter(), nil)
	cut := createTestRoughCut(t, api)
	cut = saveTestRoughCut(t, api, cut, meetSeg(100, 200))

	tab := startRoughCutWatch(t, api, cut.Id, "tab", "kari@bcc.media")
	tab.next(t, func(ev *apiv1.RoughCutEvent) bool { return ev.RoughCut != nil })

	res, err := api.SaveRoughCutToMediabanken(context.Background(), connect.NewRequest(&apiv1.SaveRoughCutToMediabankenRequest{Id: cut.Id, Version: cut.Version}))
	require.NoError(t, err)
	ev := tab.next(t, func(ev *apiv1.RoughCutEvent) bool { return ev.RoughCut != nil && ev.RoughCut.SavedVxid != "" })
	assert.Equal(t, res.Msg.VXID, ev.RoughCut.SavedVxid)
	assert.Equal(t, cut.Version, ev.RoughCut.Version)
}

func TestRoughCutWatchMissingDraft(t *testing.T) {
	api := newTestRoughCutAPI(t, newFakeWriter(), nil)
	err := api.watch(context.Background(), "nope", "tab", "kari@bcc.media", func(*apiv1.RoughCutEvent) error { return nil })
	assert.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
	assert.Empty(t, api.hub.openBy("nope"))
}

func TestRoughCutUpdatedBy(t *testing.T) {
	api := newTestRoughCutAPI(t, newFakeWriter(), nil)
	cut := createTestRoughCut(t, api)
	assert.Equal(t, roughCutTestEmail, cut.UpdatedBy, "a new draft was last updated by its creator")

	t.Setenv("DEBUG_AUTH_EMAIL", "ola@bcc.media")
	saved := saveTestRoughCut(t, api, cut, meetSeg(100, 200))
	assert.Equal(t, "ola@bcc.media", saved.UpdatedBy)
	assert.Equal(t, roughCutTestEmail, saved.CreatedBy)
}

// The tabs that have a draft open share one read of it per change, and a
// read from before a change is never reused after it.
func TestRoughCutHubReadsOncePerChange(t *testing.T) {
	hub := newRoughCutHub()
	w := hub.join("d1", "tab", "kari@bcc.media")
	reads := 0
	load := func() (*apiv1.RoughCut, error) {
		reads++
		return &apiv1.RoughCut{Id: "d1", Version: int64(reads)}, nil
	}

	first, err := hub.current("d1", load)
	require.NoError(t, err)
	again, err := hub.current("d1", load)
	require.NoError(t, err)
	assert.Same(t, first, again)
	assert.Equal(t, 1, reads)

	hub.changed("d1")
	after, err := hub.current("d1", load)
	require.NoError(t, err)
	assert.Equal(t, int64(2), after.Version)
	_, _ = hub.current("d1", load)
	assert.Equal(t, 2, reads)

	// Forgotten once nobody watches.
	hub.leave(w)
	_, _ = hub.current("d1", load)
	assert.Equal(t, 3, reads)
}
