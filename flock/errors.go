package flock

import "errors"

var (
	// ErrLockFail is returned when a lock cannot be acquired.
	ErrLockFail = errors.New("failed to acquire lock")
	// ErrLockWouldBlock is returned when a lock is not acquired because
	// another holder has a conflicting lock: by a Try call at once, by a call
	// that waits when its context ends first.
	ErrLockWouldBlock = errors.New("lock would block")
	// ErrUnlockFail is returned when a lock cannot be released: a failure of
	// the platform, a nil Lock, or one already released.
	ErrUnlockFail = errors.New("failed to release lock")
)
