package main

import (
	"sort"
	"sync"
	"time"
)

// Open pages follow what they show over a server stream: an editorial session
// (editorial_watch.go) or a rough cut draft (roughcut_watch.go). watchHub
// keeps those streams by room (the session or draft id): who is watching,
// with what presence, and the wake-ups when the room or its presence changes.
// Each watcher then sends its client the room as it now is.
//
// The hub lives in memory: the server is a single instance (the database is
// a local SQLite file), so there is no one else to tell.

// watchKeepAlive is how often a quiet stream sends an empty event, well under
// the idle timeouts of proxies in front of the server.
var watchKeepAlive = 20 * time.Second

type watchHub[P any] struct {
	mu     sync.Mutex
	rooms  map[string]map[*hubWatcher[P]]struct{}
	joined int
}

func newWatchHub[P any]() *watchHub[P] {
	return &watchHub[P]{rooms: map[string]map[*hubWatcher[P]]struct{}{}}
}

// hubWatcher is one open stream. Its wake channels hold at most one pending
// signal, so a burst of changes coalesces into one send.
type hubWatcher[P any] struct {
	room string
	// join order: lower joined earlier
	order int
	// what this tab shows the others; guarded by the hub's lock
	presence  P
	changed   chan struct{}
	presenceC chan struct{}
}

func signal(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// join adds a stream to its room. locked, if set, runs under the hub's lock
// with the watcher already in the room.
func (h *watchHub[P]) join(room string, presence P, locked func(w *hubWatcher[P])) *hubWatcher[P] {
	w := &hubWatcher[P]{
		room:      room,
		presence:  presence,
		changed:   make(chan struct{}, 1),
		presenceC: make(chan struct{}, 1),
	}
	h.mu.Lock()
	if h.rooms[room] == nil {
		h.rooms[room] = map[*hubWatcher[P]]struct{}{}
	}
	h.joined++
	w.order = h.joined
	h.rooms[room][w] = struct{}{}
	if locked != nil {
		locked(w)
	}
	h.mu.Unlock()
	h.presenceChanged(room)
	return w
}

// leave removes a stream from its room. locked, if set, runs under the hub's
// lock with the watchers still in the room (none when it is now empty).
func (h *watchHub[P]) leave(w *hubWatcher[P], locked func(others map[*hubWatcher[P]]struct{})) {
	h.mu.Lock()
	delete(h.rooms[w.room], w)
	others := h.rooms[w.room]
	if len(others) == 0 {
		delete(h.rooms, w.room)
	}
	if locked != nil {
		locked(others)
	}
	h.mu.Unlock()
	h.presenceChanged(w.room)
}

// changed tells everyone in the room to send it again.
func (h *watchHub[P]) changed(room string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for w := range h.rooms[room] {
		signal(w.changed)
	}
}

// presenceChanged tells everyone in the room to send who is there.
func (h *watchHub[P]) presenceChanged(room string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for w := range h.rooms[room] {
		signal(w.presenceC)
	}
}

// update runs fn on every watcher in the room, under the hub's lock. fn
// reports whether it changed the watcher's presence; if any did, the room is
// told. Returns whether any did.
func (h *watchHub[P]) update(room string, fn func(w *hubWatcher[P]) bool) bool {
	h.mu.Lock()
	found := false
	for w := range h.rooms[room] {
		if fn(w) {
			found = true
		}
	}
	h.mu.Unlock()
	if found {
		h.presenceChanged(room)
	}
	return found
}

// presences lists the presence of everyone in the room, ordered by less.
func (h *watchHub[P]) presences(room string, less func(a, b P) bool) []P {
	h.mu.Lock()
	out := make([]P, 0, len(h.rooms[room]))
	for w := range h.rooms[room] {
		out = append(out, w.presence)
	}
	h.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return less(out[i], out[j]) })
	return out
}
