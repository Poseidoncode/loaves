// SPDX-License-Identifier: Unlicense OR MIT

//go:build (freebsd || openbsd) && !nox11

package app

import "errors"

// x11Waiter is only implemented on Linux; elsewhere the loop blocks in
// poll.
type x11Waiter struct{}

func newX11Waiter(fds ...int) (*x11Waiter, error) {
	return nil, errors.New("x11: no waiter on this system")
}

func (w *x11Waiter) wait() error { return nil }

func (w *x11Waiter) close() {}
