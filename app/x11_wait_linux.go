// SPDX-License-Identifier: Unlicense OR MIT

//go:build linux && !android && !nox11

package app

import (
	"os"

	"golang.org/x/sys/unix"
)

// x11Waiter waits for any of a set of file descriptors to become
// readable through Go's network poller, so that the waiting goroutine
// parks instead of holding a thread in a blocking system call. A thread
// blocked in poll makes the runtime take its processor away and then
// check on the other threads at a short interval again, which costs
// more than the frame of a window that updates a few times a second.
type x11Waiter struct {
	f   *os.File
	evs [4]unix.EpollEvent
}

// newX11Waiter watches fds, which must stay open while the waiter is in
// use, with an epoll set that Go's poller watches in turn.
func newX11Waiter(fds ...int) (*x11Waiter, error) {
	ep, err := unix.EpollCreate1(unix.EPOLL_CLOEXEC)
	if err != nil {
		return nil, err
	}
	for _, fd := range fds {
		ev := unix.EpollEvent{Events: unix.EPOLLIN, Fd: int32(fd)}
		if err := unix.EpollCtl(ep, unix.EPOLL_CTL_ADD, fd, &ev); err != nil {
			unix.Close(ep)
			return nil, err
		}
	}
	if err := unix.SetNonblock(ep, true); err != nil {
		unix.Close(ep)
		return nil, err
	}
	return &x11Waiter{f: os.NewFile(uintptr(ep), "x11-wait")}, nil
}

// wait returns when one of the descriptors is readable.
func (w *x11Waiter) wait() error {
	rc, err := w.f.SyscallConn()
	if err != nil {
		return err
	}
	var werr error
	err = rc.Read(func(fd uintptr) bool {
		// The set is level-triggered, so this sees what is ready now;
		// what becomes ready later wakes the poller.
		n, err := unix.EpollWait(int(fd), w.evs[:], 0)
		if err == unix.EINTR {
			return false
		}
		if err != nil {
			werr = err
			return true
		}
		return n > 0
	})
	if err != nil {
		return err
	}
	return werr
}

func (w *x11Waiter) close() {
	w.f.Close()
}
