package main

import (
	"context"
	"sync"
	"testing"
	"time"
)

// streamTest runs a watch (a server stream) in the background, like an open
// tab, and collects what it sends.
type streamTest[E any] struct {
	events chan E
	done   chan error
	cancel context.CancelFunc
	once   sync.Once
	err    error
}

// startStream runs watch with a send that delivers to the test. The stream
// stops when the test ends.
func startStream[E any](t *testing.T, watch func(ctx context.Context, send func(E) error) error) *streamTest[E] {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	w := &streamTest[E]{events: make(chan E, 64), done: make(chan error, 1), cancel: cancel}
	go func() {
		w.done <- watch(ctx, func(ev E) error {
			// Like a real stream, a send gives up once the client is gone,
			// so a test that stops reading can't wedge the watcher.
			select {
			case w.events <- ev:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	t.Cleanup(func() { _ = w.stop() })
	return w
}

// stop closes the tab and returns what the watch returned. Safe to call
// twice.
func (w *streamTest[E]) stop() error {
	w.once.Do(func() {
		w.cancel()
		w.err = <-w.done
	})
	return w.err
}

// next waits for the next event that matches keep.
func (w *streamTest[E]) next(t *testing.T, keep func(E) bool) E {
	t.Helper()
	timeout := time.After(2 * time.Second)
	for {
		select {
		case ev := <-w.events:
			if keep(ev) {
				return ev
			}
		case <-timeout:
			t.Fatal("no matching event")
			var zero E
			return zero
		}
	}
}
