// SPDX-License-Identifier: Unlicense OR MIT

package app

import (
	"errors"
	"testing"
	"time"
)

// A driver that reports its view gone just before its window leaves both
// events queued when the window no longer has a driver. Event must deliver
// them, not open another window.
func TestEventsAfterDestroy(t *testing.T) {
	w := new(Window)
	var view ViewEvent
	w.coalesced.view = &view
	w.coalesced.framePending = true
	gone := errors.New("gone")
	w.processEvent(DestroyEvent{Err: gone})
	w.Event() // The view.
	if w.driver != nil || w.decorations.Theme != nil {
		t.Fatal("Event opened a window with DestroyEvent pending")
	}
	if e, ok := w.Event().(DestroyEvent); !ok || e.Err != gone {
		t.Errorf("got %#v, want the queued DestroyEvent", e)
	}
}

// A window that is destroyed stops its timer, and may be destroyed again:
// a second window that fails to open ends that way.
func TestDestroyTwice(t *testing.T) {
	w := new(Window)
	w.scheduleInvalidate(time.Now().Add(time.Hour))
	done := make(chan struct{})
	go func() {
		defer close(done)
		w.processEvent(DestroyEvent{})
		w.processEvent(DestroyEvent{})
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the second DestroyEvent waits for a timer that has stopped")
	}
}
