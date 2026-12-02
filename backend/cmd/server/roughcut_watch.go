package main

import (
	apiv1 "bcc-media-tools/api/v1"
	"context"
	"fmt"
	"sync"
	"time"

	"connectrpc.com/connect"
	"golang.org/x/sync/singleflight"
)

// Drafts (plan decision 18): every open editor tab watches its draft over a
// server stream. The stream is the tab's presence ("name is editing this
// draft"), and a save wakes the other tabs, who are sent the draft as it now
// is. Saves replace the whole draft, so the last save wins; the editor takes
// a draft saved elsewhere when it has nothing unsaved itself.
//
// The hub is a watchHub (watch_hub.go) by draft id. A save wakes every tab
// that has the draft open; the hub reads the saved draft once for all of
// them.

type roughCutHub struct {
	*watchHub[*apiv1.RoughCutPresence]

	// The draft as last read for its watchers, while anyone watches it. gen
	// goes up on every change, so a read from before a change is never sent
	// after it.
	cacheMu sync.Mutex
	gen     map[string]uint64
	cache   map[string]cachedRoughCut
	// reads: the watchers a change wakes share one read of the draft (by
	// draft and gen), done without cacheMu.
	reads singleflight.Group
	// deletedBy: who deleted a draft, so its open tabs can say so. Kept in
	// memory only, never removed; there are a few drafts a month.
	deletedBy map[string]string
}

type cachedRoughCut struct {
	gen   uint64
	draft *apiv1.RoughCut
}

func newRoughCutHub() *roughCutHub {
	return &roughCutHub{
		watchHub:  newWatchHub[*apiv1.RoughCutPresence](),
		gen:       map[string]uint64{},
		cache:     map[string]cachedRoughCut{},
		deletedBy: map[string]string{},
	}
}

func (h *roughCutHub) join(draftID, clientID, email string) *hubWatcher[*apiv1.RoughCutPresence] {
	return h.watchHub.join(draftID, &apiv1.RoughCutPresence{ClientId: clientID, Email: email}, nil)
}

func (h *roughCutHub) leave(w *hubWatcher[*apiv1.RoughCutPresence]) {
	h.watchHub.leave(w, func(others map[*hubWatcher[*apiv1.RoughCutPresence]]struct{}) {
		if len(others) > 0 {
			return
		}
		// Nobody watches the draft any more: forget it.
		h.cacheMu.Lock()
		delete(h.gen, w.room)
		delete(h.cache, w.room)
		h.cacheMu.Unlock()
	})
}

// changed tells everyone watching the draft to send it again. Safe on a nil
// hub.
func (h *roughCutHub) changed(draftID string) {
	if h == nil {
		return
	}
	h.cacheMu.Lock()
	if _, ok := h.gen[draftID]; ok {
		h.gen[draftID]++
	}
	h.cacheMu.Unlock()
	h.watchHub.changed(draftID)
}

// deleted records who deleted the draft and wakes its watchers, who then
// find it gone and say so. Safe on a nil hub.
func (h *roughCutHub) deleted(draftID, email string) {
	if h == nil {
		return
	}
	h.cacheMu.Lock()
	h.deletedBy[draftID] = email
	h.cacheMu.Unlock()
	h.changed(draftID)
}

// wasDeleted: the draft was deleted since the server started.
func (h *roughCutHub) wasDeleted(draftID string) bool {
	h.cacheMu.Lock()
	defer h.cacheMu.Unlock()
	_, ok := h.deletedBy[draftID]
	return ok
}

// deletedEvent is the last event on the stream of a deleted draft.
func (h *roughCutHub) deletedEvent(draftID string) *apiv1.RoughCutEvent {
	h.cacheMu.Lock()
	defer h.cacheMu.Unlock()
	return &apiv1.RoughCutEvent{Deleted: true, DeletedBy: h.deletedBy[draftID]}
}

// current returns the draft as it is now, reading it with load only when it
// changed since the last read. The watchers of one draft share the result,
// so they must not modify it.
//
// The watchers a change wakes share one load, and it runs without the lock,
// so one slow read doesn't hold up the watchers of other drafts or a save's
// changed(). load must not depend on the caller's request (another
// watcher may get its result). A read that a change overtook is still sent
// (the change wakes the watcher again, with the newer draft) but not cached.
func (h *roughCutHub) current(draftID string, load func() (*apiv1.RoughCut, error)) (*apiv1.RoughCut, error) {
	h.cacheMu.Lock()
	gen, ok := h.gen[draftID]
	if !ok {
		h.gen[draftID] = 0
	}
	if c, ok := h.cache[draftID]; ok && c.gen == gen {
		h.cacheMu.Unlock()
		return c.draft, nil
	}
	h.cacheMu.Unlock()

	v, err, _ := h.reads.Do(fmt.Sprintf("%s#%d", draftID, gen), func() (any, error) {
		return load()
	})
	if err != nil {
		return nil, err
	}
	draft := v.(*apiv1.RoughCut)

	h.cacheMu.Lock()
	// Not when the draft changed meanwhile, or nobody watches it any more
	// (leave forgot it).
	if now, ok := h.gen[draftID]; ok && now == gen {
		h.cache[draftID] = cachedRoughCut{gen: gen, draft: draft}
	}
	h.cacheMu.Unlock()
	return draft, nil
}

// presence lists every tab that has the draft open, in a stable order.
func (h *roughCutHub) presence(draftID string) []*apiv1.RoughCutPresence {
	return h.presences(draftID, func(a, b *apiv1.RoughCutPresence) bool {
		if a.Email != b.Email {
			return a.Email < b.Email
		}
		return a.ClientId < b.ClientId
	})
}

// openBy lists who has the draft open, one entry per person, sorted. Safe on
// a nil hub.
func (h *roughCutHub) openBy(draftID string) []string {
	if h == nil {
		return nil
	}
	var out []string
	for _, p := range h.presence(draftID) {
		if len(out) == 0 || out[len(out)-1] != p.Email {
			out = append(out, p.Email)
		}
	}
	return out
}

func (r RoughCutAPI) WatchRoughCut(ctx context.Context, req *connect.Request[apiv1.WatchRoughCutRequest], stream *connect.ServerStream[apiv1.RoughCutEvent]) error {
	email, err := requireRoughCut(req)
	if err != nil {
		return err
	}
	if req.Msg.GetId() == "" || req.Msg.GetClientId() == "" {
		return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("missing id or client_id"))
	}
	return r.watch(ctx, req.Msg.GetId(), req.Msg.GetClientId(), email, stream.Send)
}

// watch sends the draft and who has it open until ctx ends. send is the
// stream's Send. A closed tab ends it without error.
func (r RoughCutAPI) watch(ctx context.Context, draftID, clientID, email string, send func(*apiv1.RoughCutEvent) error) error {
	err := r.watchUntilDone(ctx, draftID, clientID, email, send)
	if ctx.Err() != nil {
		return nil
	}
	return err
}

func (r RoughCutAPI) watchUntilDone(ctx context.Context, draftID, clientID, email string, send func(*apiv1.RoughCutEvent) error) error {
	// A draft that doesn't exist has nothing to watch. One deleted since the
	// server started (a tab reconnecting) is told so, as the open tabs were;
	// the editor takes NOT_FOUND to mean deleted too.
	if _, err := r.queries.GetRoughCut(ctx, draftID); err != nil {
		if isNotFound(err) && r.hub.wasDeleted(draftID) {
			return send(r.hub.deletedEvent(draftID))
		}
		return roughCutErr(err)
	}
	w := r.hub.join(draftID, clientID, email)
	defer r.hub.leave(w)

	sendDraft := func() error {
		draft, err := r.hub.current(draftID, func() (*apiv1.RoughCut, error) {
			// Shared with the other tabs: not cut short when this one closes.
			return r.readDraft(context.WithoutCancel(ctx), r.queries, draftID)
		})
		if err != nil {
			return roughCutErr(err)
		}
		return send(&apiv1.RoughCutEvent{RoughCut: draft, Presence: r.hub.presence(draftID)})
	}
	// Ends the stream once the draft is gone, after saying so.
	sendDraftOrDeleted := func() (done bool, err error) {
		err = sendDraft()
		if err != nil && connect.CodeOf(err) == connect.CodeNotFound {
			return true, send(r.hub.deletedEvent(draftID))
		}
		return false, err
	}

	if done, err := sendDraftOrDeleted(); done || err != nil {
		return err
	}
	keepAlive := time.NewTicker(watchKeepAlive)
	defer keepAlive.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-w.changed:
			if done, err := sendDraftOrDeleted(); done || err != nil {
				return err
			}
		case <-w.presenceC:
			if err := send(&apiv1.RoughCutEvent{Presence: r.hub.presence(draftID)}); err != nil {
				return err
			}
		case <-keepAlive.C:
			if err := send(&apiv1.RoughCutEvent{}); err != nil {
				return err
			}
		}
	}
}
