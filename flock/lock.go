package flock

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"sync"
	"syscall"
	"time"

	"go.farcloser.world/xos"
)

// Lock is a lock held on a lock file, from the call that returned it until
// its Unlock, whether or not the caller keeps it: one never unlocked is held
// until the process ends. Each one is a holder of its own, in one process as
// across several: shared holders coexist, an exclusive holder coexists with
// none.
type Lock struct {
	file *os.File
}

// held refers to every Lock from its grant to its Unlock. The collector
// closes a file nothing refers to, and closing a lock file releases its lock.
//
//nolint:gochecknoglobals // the locks a process holds are the process's
var held sync.Map

// Exclusive locks the lock file at path for this holder alone, waiting until
// it can or ctx ends. Like every call here, it is ErrLockFail and
// fs.ErrNotExist when there is no file at path.
//
// ctx bounds the wait and nothing else: a lock nobody conflicts with is
// granted whatever ctx says, and one granted is held until its Unlock. A wait
// that ctx ends is ErrLockWouldBlock and the error of ctx.
func Exclusive(ctx context.Context, path string) (*Lock, error) {
	return acquire(ctx, path, exclusive, true)
}

// Shared locks the lock file at path together with every other shared
// holder, waiting until no exclusive one is left or ctx ends, as Exclusive
// does.
func Shared(ctx context.Context, path string) (*Lock, error) {
	return acquire(ctx, path, shared, true)
}

// TryExclusive is Exclusive without the wait: ErrLockWouldBlock when another
// holder has the lock file.
func TryExclusive(path string) (*Lock, error) {
	return acquire(context.Background(), path, exclusive, false)
}

// TryShared is Shared without the wait: ErrLockWouldBlock when an exclusive
// holder has the lock file.
func TryShared(path string) (*Lock, error) {
	return acquire(context.Background(), path, shared, false)
}

// Unlock releases the lock. A nil Lock, or one already released, is
// ErrUnlockFail.
func (lock *Lock) Unlock() error {
	if lock == nil {
		return errors.Join(ErrUnlockFail, os.ErrInvalid)
	}

	held.Delete(lock)

	// Closing releases the lock whatever the unlock said.
	if err := errors.Join(platformUnlock(lock.file), lock.file.Close()); err != nil {
		return errors.Join(ErrUnlockFail, err)
	}

	return nil
}

// WithExclusive runs function while holding the exclusive lock of the lock
// file at path, taken as Exclusive takes it, and returns its error. A lock
// not taken runs nothing.
func WithExclusive(ctx context.Context, path string, function func() error) error {
	return with(ctx, path, exclusive, function)
}

// WithShared runs function while holding a shared lock of the lock file at
// path, taken as Shared takes it, and returns its error. A lock not taken
// runs nothing.
func WithShared(ctx context.Context, path string, function func() error) error {
	return with(ctx, path, shared, function)
}

func with(ctx context.Context, path string, kind lockKind, function func() error) (err error) {
	lock, err := acquire(ctx, path, kind, true)
	if err != nil {
		return err
	}

	defer func() {
		err = errors.Join(err, lock.Unlock())
	}()

	return function()
}

// acquire opens the lock file, which must be there, and locks it.
func acquire(ctx context.Context, path string, kind lockKind, wait bool) (*Lock, error) {
	for {
		file, err := open(path, kind)
		if err != nil {
			return nil, errors.Join(ErrLockFail, err)
		}

		if err = lockFile(ctx, file, kind, wait); err != nil {
			err = errors.Join(err, file.Close())
			if !errors.Is(err, ErrLockWouldBlock) {
				err = errors.Join(ErrLockFail, err)
			}

			return nil, err
		}

		// The file was opened before it was locked, and may have been
		// removed or replaced in between: the lock is then on a file no
		// other caller opens, and excludes nobody. Starting over finds the
		// file now there, or none, which is the lock gone.
		current, err := atPath(file, path)
		if current {
			lock := &Lock{file: file}
			held.Store(lock, struct{}{})

			return lock, nil
		}

		err = errors.Join(err, platformUnlock(file), file.Close())
		if err != nil {
			return nil, errors.Join(ErrLockFail, err)
		}
	}
}

// open opens the lock file with the least access its lock needs, so that a
// lock file the user may only read, in a tree mounted read-only or filled by
// another user, takes every lock the platform gives it. It creates nothing.
//
//nolint:wrapcheck // acquire, its only caller, wraps what it returns
func open(path string, kind lockKind) (*os.File, error) {
	// Refused before the open: on a FIFO it waits for the other end, for ever
	// when there is none, and lets in whoever waits there. A FIFO put at the
	// path after this look is opened, and waited on, all the same. lockFile's
	// check, after the open, is for what opens at once: a directory put there
	// in between.
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}

	if !info.Mode().IsRegular() {
		return nil, errNotAFile
	}

	// flock(2), on NFS: "in order to place an exclusive lock, the file must
	// be opened for writing". Where it may not be written, a lock on it
	// opened for reading is what is left, and every local filesystem gives
	// it.
	if kind == exclusive {
		file, err := xos.OpenFile(path, os.O_RDWR, 0)
		if err == nil || !(errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.EROFS)) {
			return file, err
		}
	}

	return xos.OpenFile(path, os.O_RDONLY, 0)
}

var errNotAFile = errors.New("not a regular file")

// A wait that can end asks again after firstPause, then after twice as long
// each time, up to longestPause: soon enough that a lock held briefly is
// taken as it is freed, seldom enough that a long wait costs nothing.
const (
	firstPause   = time.Millisecond
	longestPause = 16 * time.Millisecond
)

// lockFile locks file, which must be a regular file still: Unix opens a
// directory put at the path since open looked, and locks it.
//
//nolint:wrapcheck // acquire, its only caller, wraps what it returns
func lockFile(ctx context.Context, file *os.File, kind lockKind, wait bool) error {
	info, err := file.Stat()
	if err != nil {
		return err
	}

	if !info.Mode().IsRegular() {
		return errNotAFile
	}

	// The platform's own wait ends on a release and on nothing else: neither
	// flock(2) nor LockFileEx gives up when ctx ends. A context that cannot
	// end has nothing to give up for, and takes that wait, where the platform
	// knows the call is waiting. Any other gets a wait of ours, asking again
	// and again for a lock that is granted or refused at once: it can be
	// left, and it does not see a lock freed and taken again between two asks.
	if !wait || ctx.Done() == nil {
		return platformLock(file, kind, wait)
	}

	pause := time.NewTimer(firstPause)
	defer pause.Stop()

	for next := firstPause; ; next = min(2*next, longestPause) {
		err = platformLock(file, kind, false)
		if !errors.Is(err, ErrLockWouldBlock) {
			return err
		}

		pause.Reset(next)

		select {
		case <-ctx.Done():
			return errors.Join(err, ctx.Err())
		case <-pause.C:
		}
	}
}

// atPath reports whether file is the file now at path.
//
//nolint:wrapcheck // acquire, its only caller, wraps what it returns
func atPath(file *os.File, path string) (bool, error) {
	held, err := file.Stat()
	if err != nil {
		return false, err
	}

	found, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}

	if err != nil {
		return false, err
	}

	return os.SameFile(held, found), nil
}
