// SPDX-License-Identifier: Unlicense OR MIT

//go:build linux && !android && !nox11

package app

import (
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// TestX11WaiterWakes checks that the waiter returns for data that is
// already there, for data that comes while it waits, on either of two
// descriptors, and that it loses no wakeup when data comes between two
// waits, as the X11 loop drains its descriptors and waits again.
func TestX11WaiterWakes(t *testing.T) {
	var a, b [2]int
	for _, p := range []*[2]int{&a, &b} {
		if err := unix.Pipe2(p[:], unix.O_NONBLOCK|unix.O_CLOEXEC); err != nil {
			t.Fatal(err)
		}
		defer unix.Close(p[0])
		defer unix.Close(p[1])
	}
	w, err := newX11Waiter(a[0], b[0])
	if err != nil {
		t.Fatal(err)
	}
	defer w.close()
	drain := func(fd int) {
		var buf [64]byte
		for {
			if _, err := unix.Read(fd, buf[:]); err != nil {
				return
			}
		}
	}
	waitFor := func(name string) {
		t.Helper()
		done := make(chan error, 1)
		go func() { done <- w.wait() }()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: the waiter didn't wake", name)
		}
	}
	// Already there.
	unix.Write(b[1], []byte{1})
	waitFor("data before the wait")
	drain(b[0])
	// Coming during the wait, on each descriptor.
	for i, fd := range []int{a[1], b[1]} {
		go func() {
			time.Sleep(20 * time.Millisecond)
			unix.Write(fd, []byte{1})
		}()
		waitFor([]string{"first", "second"}[i] + " descriptor")
		drain(a[0])
		drain(b[0])
	}
	// Many rounds of write, wait, drain, with the write racing the wait.
	for i := 0; i < 2000; i++ {
		go unix.Write(a[1], []byte{1})
		waitFor("round")
		drain(a[0])
	}
	// Nothing there: the wait blocks.
	done := make(chan struct{})
	go func() { w.wait(); close(done) }()
	select {
	case <-done:
		t.Fatal("the waiter returned with nothing to read")
	case <-time.After(100 * time.Millisecond):
	}
	unix.Write(a[1], []byte{1})
	<-done
}
