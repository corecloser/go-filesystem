//go:build darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd

// Portions from internal go
//
// Copyright 2018 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE-golang file.

//nolint:wrapcheck // the platform layer; the portable functions wrap
package flock

import (
	"errors"
	"os"
	"syscall"
)

type lockKind int

const (
	shared    lockKind = syscall.LOCK_SH
	exclusive lockKind = syscall.LOCK_EX
)

// platformLock locks file. When another holder conflicts, it waits for as
// long as that takes, or without wait is ErrLockWouldBlock at once.
func platformLock(file *os.File, kind lockKind, wait bool) error {
	how := int(kind)
	if !wait {
		how |= syscall.LOCK_NB
	}

	for {
		err := syscall.Flock(int(file.Fd()), how)

		switch {
		case errors.Is(err, syscall.EINTR):
		case !wait && (errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN)):
			return ErrLockWouldBlock
		default:
			return err
		}
	}
}

func platformUnlock(file *os.File) error {
	for {
		err := syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
		if !errors.Is(err, syscall.EINTR) {
			return err
		}
	}
}
