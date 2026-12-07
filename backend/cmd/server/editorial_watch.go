package main

import (
	apiv1 "bcc-media-tools/api/v1"
	"context"
	"errors"
	"fmt"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Several people work on one session at once, typically someone marking a
// live meeting and someone commenting on a phone. Every open page watches its
// session over a server stream; any change wakes the watchers, who each send
// their client the session as it now is. Sessions are small, so sending the
// whole thing keeps clients simple and correct.
//
// The hub is a watchHub (watch_hub.go) by session id, plus the Playout sync
// lock.

// editorialTab is what the hub knows of one open tab.
type editorialTab struct {
	presence *apiv1.EditorialPresence
	// the user has the live role, so this tab may run the Playout sync
	canSync bool
}

type watcher = hubWatcher[editorialTab]

type editorialHub struct {
	*watchHub[editorialTab]
	// The tab that runs the Playout sync for each session, so a session with
	// several live users open syncs once. Held by a tab that may sync; passed
	// on, in join order, when it leaves. Guarded by the watchHub's lock.
	syncOwner map[string]*watcher
}

func newEditorialHub() *editorialHub {
	return &editorialHub{watchHub: newWatchHub[editorialTab](), syncOwner: map[string]*watcher{}}
}

func (h *editorialHub) join(sessionID, clientID, email string, canSync bool) *watcher {
	tab := editorialTab{
		presence: &apiv1.EditorialPresence{ClientId: clientID, Email: email, Activity: "viewing"},
		canSync:  canSync,
	}
	return h.watchHub.join(sessionID, tab, func(w *watcher) {
		if canSync && h.syncOwner[sessionID] == nil {
			h.syncOwner[sessionID] = w
		}
	})
}

func (h *editorialHub) leave(w *watcher) {
	h.watchHub.leave(w, func(others map[*watcher]struct{}) {
		if h.syncOwner[w.room] != w {
			return
		}
		// The longest-open tab that may sync takes over.
		var next *watcher
		for other := range others {
			if other.presence.canSync && (next == nil || other.order < next.order) {
				next = other
			}
		}
		if next != nil {
			h.syncOwner[w.room] = next
		} else {
			delete(h.syncOwner, w.room)
		}
	})
}

// changed tells everyone watching the session to send it again. Safe on a
// nil hub (tests build EditorialAPI without one).
func (h *editorialHub) changed(sessionID string) {
	if h == nil {
		return
	}
	h.watchHub.changed(sessionID)
}

// setPresence updates what one tab is doing. Only that tab's own user may
// set it: the email must match the stream that joined.
func (h *editorialHub) setPresence(sessionID, clientID, email, activity, markerID string) bool {
	return h.update(sessionID, func(w *watcher) bool {
		p := w.presence.presence
		if p.ClientId != clientID || p.Email != email {
			return false
		}
		w.presence.presence = &apiv1.EditorialPresence{ClientId: clientID, Email: email, Activity: activity, MarkerId: markerID}
		return true
	})
}

// presence lists everyone watching the session, in a stable order.
func (h *editorialHub) presence(sessionID string) []*apiv1.EditorialPresence {
	tabs := h.presences(sessionID, func(a, b editorialTab) bool {
		if a.presence.Email != b.presence.Email {
			return a.presence.Email < b.presence.Email
		}
		return a.presence.ClientId < b.presence.ClientId
	})
	out := make([]*apiv1.EditorialPresence, len(tabs))
	for i, tab := range tabs {
		out[i] = tab.presence
	}
	return out
}

// syncClient is the tab holding the session's sync lock, or "".
func (h *editorialHub) syncClient(sessionID string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if w := h.syncOwner[sessionID]; w != nil {
		return w.presence.presence.ClientId
	}
	return ""
}

// maySync reports whether a tab may run the session's Playout sync: it holds
// the lock, or no open tab does (nobody is watching, or the stream is down
// for everyone).
func (h *editorialHub) maySync(sessionID, clientID string) bool {
	if h == nil {
		return true
	}
	owner := h.syncClient(sessionID)
	return owner == "" || owner == clientID
}

// takeSync moves the lock to one of the user's own tabs that may sync.
func (h *editorialHub) takeSync(sessionID, clientID, email string) bool {
	return h.update(sessionID, func(w *watcher) bool {
		p := w.presence.presence
		if p.ClientId != clientID || p.Email != email || !w.presence.canSync {
			return false
		}
		h.syncOwner[sessionID] = w
		return true
	})
}

var presenceActivities = map[string]bool{"viewing": true, "commenting": true, "editing": true}

func (e EditorialAPI) WatchEditorialSession(ctx context.Context, req *connect.Request[apiv1.WatchEditorialSessionRequest], stream *connect.ServerStream[apiv1.EditorialSessionEvent]) error {
	email, err := requireEditorial(req, apiv1.EditorialReviewer)
	if err != nil {
		return err
	}
	if e.hub == nil {
		return connect.NewError(connect.CodeUnavailable, fmt.Errorf("live updates are not available"))
	}
	if req.Msg.GetId() == "" || req.Msg.GetClientId() == "" {
		return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("missing id or client_id"))
	}
	canSync := PermissionsForEmail(email).EditorialRole() >= apiv1.EditorialLive
	return e.watch(ctx, req.Msg.GetId(), req.Msg.GetClientId(), email, canSync, stream.Send)
}

// watch sends the session and its presence until ctx ends or the session is
// deleted. send is the stream's Send. A closed tab ends it without error,
// whatever it was doing at the time.
func (e EditorialAPI) watch(ctx context.Context, sessionID, clientID, email string, canSync bool, send func(*apiv1.EditorialSessionEvent) error) error {
	err := e.watchUntilDone(ctx, sessionID, clientID, email, canSync, send)
	if ctx.Err() != nil {
		return nil
	}
	return err
}

func (e EditorialAPI) watchUntilDone(ctx context.Context, sessionID, clientID, email string, canSync bool, send func(*apiv1.EditorialSessionEvent) error) error {
	w := e.hub.join(sessionID, clientID, email, canSync)
	defer e.hub.leave(w)

	// sendSession sends the session as it is now; done reports the session
	// was deleted and the stream should end.
	sendSession := func() (done bool, err error) {
		sess, err := e.loadSession(ctx, sessionID, email)
		if errors.Is(err, errEditorialNotFound) {
			return true, send(&apiv1.EditorialSessionEvent{Deleted: true})
		}
		if err != nil {
			return false, connect.NewError(connect.CodeInternal, err)
		}
		// So open pages switch video when an admin changes the asset.
		if sess.VXID != "" {
			sess.PreviewUrl = editorialPreviewPath(sess.Id, sess.VXID)
		}
		return false, send(&apiv1.EditorialSessionEvent{Session: sess, Presence: e.hub.presence(sessionID), SyncClientId: e.hub.syncClient(sessionID)})
	}

	if done, err := sendSession(); done || err != nil {
		return err
	}
	keepAlive := time.NewTicker(watchKeepAlive)
	defer keepAlive.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-w.changed:
			if done, err := sendSession(); done || err != nil {
				return err
			}
		case <-w.presenceC:
			if err := send(&apiv1.EditorialSessionEvent{Presence: e.hub.presence(sessionID), SyncClientId: e.hub.syncClient(sessionID)}); err != nil {
				return err
			}
		case <-keepAlive.C:
			if err := send(&apiv1.EditorialSessionEvent{}); err != nil {
				return err
			}
		}
	}
}

func (e EditorialAPI) SetEditorialPresence(ctx context.Context, req *connect.Request[apiv1.SetEditorialPresenceRequest]) (*connect.Response[apiv1.Void], error) {
	email, err := requireEditorial(req, apiv1.EditorialReviewer)
	if err != nil {
		return nil, err
	}
	if !presenceActivities[req.Msg.GetActivity()] {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("unknown activity %q", req.Msg.GetActivity()))
	}
	if e.hub == nil {
		return connect.NewResponse(&apiv1.Void{}), nil
	}
	// A tab whose stream isn't connected has no presence to update; that's
	// not an error the user can act on.
	e.hub.setPresence(req.Msg.GetSessionId(), req.Msg.GetClientId(), email, req.Msg.GetActivity(), req.Msg.GetMarkerId())
	return connect.NewResponse(&apiv1.Void{}), nil
}

func (e EditorialAPI) TakeEditorialSync(ctx context.Context, req *connect.Request[apiv1.TakeEditorialSyncRequest]) (*connect.Response[apiv1.Void], error) {
	email, err := requireEditorial(req, apiv1.EditorialLive)
	if err != nil {
		return nil, err
	}
	if e.hub == nil || !e.hub.takeSync(req.Msg.GetSessionId(), req.Msg.GetClientId(), email) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("this tab isn't connected to the session"))
	}
	return connect.NewResponse(&apiv1.Void{}), nil
}

// GetServerTime reports the server's clock. A page compares it with its own
// to see how far the computer's clock is off: markers are stamped with the
// computer's clock, Playout's entries with Playout's.
func (e EditorialAPI) GetServerTime(ctx context.Context, req *connect.Request[apiv1.Void]) (*connect.Response[apiv1.ServerTime], error) {
	if _, err := requireEditorial(req, apiv1.EditorialReviewer); err != nil {
		return nil, err
	}
	return connect.NewResponse(&apiv1.ServerTime{Now: timestamppb.Now()}), nil
}
