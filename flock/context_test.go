package flock_test

// What a context does to a call that waits, and what it does not.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"go.farcloser.world/filesystem/flock"
)

// everyWait is each call that waits for its lock, by name, as what it came
// back with: its lock, released here, or its function run, and its error.
func everyWait() map[string]func(context.Context, string) (bool, error) {
	waits := map[string]func(context.Context, string) (bool, error){}

	for name, take := range map[string]func(context.Context, string) (*flock.Lock, error){
		"Exclusive": flock.Exclusive, "Shared": flock.Shared,
	} {
		waits[name] = func(ctx context.Context, path string) (bool, error) {
			lock, err := take(ctx, path)
			if lock == nil {
				return false, err
			}

			return true, errors.Join(err, lock.Unlock())
		}
	}

	for name, with := range everyScope() {
		waits[name] = func(ctx context.Context, path string) (bool, error) {
			ran := false

			err := with(ctx, path, func() error {
				ran = true

				return nil
			})

			return ran, err
		}
	}

	return waits
}

// endings is each way a context ends, by name: what makes one, to be made as
// the call starts, and the error it has once ended. One ends before the
// call, the others while the call waits.
func endings(t *testing.T) map[string]func() (context.Context, error) {
	t.Helper()

	return map[string]func() (context.Context, error){
		"ended before the call": func() (context.Context, error) {
			ctx, cancel := context.WithCancel(t.Context())
			cancel()

			return ctx, context.Canceled
		},
		"cancelled in the wait": func() (context.Context, error) {
			ctx, cancel := context.WithCancel(t.Context())
			time.AfterFunc(earlyGrantWindow, cancel)

			return ctx, context.Canceled
		},
		"expired in the wait": func() (context.Context, error) {
			ctx, cancel := context.WithTimeout(t.Context(), earlyGrantWindow)
			t.Cleanup(cancel)

			return ctx, context.DeadlineExceeded
		},
	}
}

// TestAWaitEndsWithItsContext: a call that waits behind a holder that never
// lets go comes back when its context ends, with ErrLockWouldBlock and the
// context's error, with no lock and its function not run. It leaves no lock
// behind either: once the holder lets go, the file is free at once.
func TestAWaitEndsWithItsContext(t *testing.T) {
	t.Parallel()

	for name, wait := range everyWait() {
		for how, ending := range endings(t) {
			what := fmt.Sprintf("%s, context %s", name, how)
			path := newLockFile(t)

			holder, err := flock.Exclusive(t.Context(), path)
			if err != nil {
				t.Fatal(err)
			}

			type outcome struct {
				held bool
				err  error
			}

			done := make(chan outcome, 1)
			ctx, want := ending()

			go func() {
				held, waitErr := wait(ctx, path)
				done <- outcome{held, waitErr}
			}()

			select {
			case got := <-done:
				if got.held || !errors.Is(got.err, flock.ErrLockWouldBlock) || !errors.Is(got.err, want) ||
					errors.Is(got.err, flock.ErrLockFail) {
					t.Fatalf(
						"%s: held %v, %v; want no lock, ErrLockWouldBlock and %v",
						what,
						got.held,
						got.err,
						want,
					)
				}
			case <-time.After(grantLimit):
				t.Fatalf("%s: the call outlasted its context", what)
			}

			if err = holder.Unlock(); err != nil {
				t.Fatal(err)
			}

			free, err := flock.TryExclusive(path)
			if err != nil {
				t.Fatalf("%s: the call that gave up left the file locked: %v", what, err)
			}

			if err = free.Unlock(); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// TestAContextBoundsOnlyTheWait: under a context that has ended, a lock
// nobody conflicts with is granted, by every call, and one that cannot be
// placed is ErrLockFail and not the context's error; and a lock granted
// under a context is held after that context ends.
func TestAContextBoundsOnlyTheWait(t *testing.T) {
	t.Parallel()

	ended, cancel := context.WithCancel(t.Context())
	cancel()

	for name, wait := range everyWait() {
		held, err := wait(ended, newLockFile(t))
		if !held || err != nil {
			t.Fatalf("%s on a free file, its context ended: held %v, %v; want the lock", name, held, err)
		}

		held, err = wait(ended, t.TempDir())
		if held || !errors.Is(err, flock.ErrLockFail) || errors.Is(err, context.Canceled) {
			t.Fatalf("%s on a directory, its context ended: held %v, %v; want ErrLockFail alone", name, held, err)
		}
	}

	for name, take := range map[string]func(context.Context, string) (*flock.Lock, error){
		"Exclusive": flock.Exclusive, "Shared": flock.Shared,
	} {
		path := newLockFile(t)

		ctx, cancel := context.WithCancel(t.Context())

		lock, err := take(ctx, path)
		if err != nil {
			cancel()
			t.Fatalf("%s: %v", name, err)
		}

		cancel()

		if _, err = flock.TryExclusive(path); !errors.Is(err, flock.ErrLockWouldBlock) {
			t.Fatalf("%s: TryExclusive once the holder's context ended = %v, want ErrLockWouldBlock", name, err)
		}

		if err = lock.Unlock(); err != nil {
			t.Fatalf("%s: Unlock once the context ended: %v", name, err)
		}
	}
}

// TestALongWaitIsGrantedSoonAfterTheRelease: a call that has waited for a
// second has its lock soon after the lock is free. The pause between two
// asks stops growing: doubled without an end, it would be a second long by
// then, and the call would be granted most of a second late.
func TestALongWaitIsGrantedSoonAfterTheRelease(t *testing.T) {
	t.Parallel()

	const (
		held = 1100 * time.Millisecond
		soon = 500 * time.Millisecond
	)

	path := newLockFile(t)

	holder, err := flock.Exclusive(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}

	// A context that can end, so that the wait is one the call can leave.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	type grant struct {
		at  time.Time
		err error
	}

	granted := make(chan grant, 1)

	go func() {
		lock, lockErr := flock.Exclusive(ctx, path)
		at := time.Now()

		if lockErr == nil {
			lockErr = lock.Unlock()
		}

		granted <- grant{at: at, err: lockErr}
	}()

	time.Sleep(held)

	released := time.Now()

	if err = holder.Unlock(); err != nil {
		t.Fatal(err)
	}

	select {
	case got := <-granted:
		if got.err != nil {
			t.Fatal(got.err)
		}

		if late := got.at.Sub(released); late > soon {
			t.Errorf("granted %v after the lock was free, want within %v", late, soon)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the lock is free, and the call that waited for it has not returned")
	}
}

// grantedLate holds the lock file's lock for held, then lets go, and returns
// how long after that a call waiting under ctx had it.
func grantedLate(ctx context.Context, t *testing.T, path string, held time.Duration) time.Duration {
	t.Helper()

	holder, err := flock.Exclusive(ctx, path)
	if err != nil {
		t.Fatal(err)
	}

	type grant struct {
		at  time.Time
		err error
	}

	granted := make(chan grant, 1)

	go func() {
		lock, lockErr := flock.Exclusive(ctx, path)
		at := time.Now()

		if lockErr == nil {
			lockErr = lock.Unlock()
		}

		granted <- grant{at: at, err: lockErr}
	}()

	time.Sleep(held)

	released := time.Now()

	if err = holder.Unlock(); err != nil {
		t.Fatal(err)
	}

	select {
	case got := <-granted:
		if got.err != nil {
			t.Fatal(got.err)
		}

		return got.at.Sub(released)
	case <-time.After(grantLimit):
		t.Fatal("the lock is free, and the call that waited for it has not returned")

		return 0
	}
}

// TestAWaitThatCannotEndIsServedSooner: a call whose context cannot end waits
// where the platform knows it is waiting, and has its lock as the holder
// lets go; one whose context can end has it at its next ask, some
// milliseconds later. The two are measured against each other, turn by
// turn, so that a slow machine slows both.
func TestAWaitThatCannotEndIsServedSooner(t *testing.T) {
	t.Parallel()

	const (
		rounds = 15
		// Long enough for the pauses between two asks to be at their longest.
		held = 60 * time.Millisecond
		// A millisecond more each turn, so that the releases fall all along
		// the pause between two asks, and not at one place in it.
		longer = time.Millisecond
	)

	path := newLockFile(t)

	var atOnce, atTheNextAsk [rounds]time.Duration

	for round := range rounds {
		atOnce[round] = grantedLate(context.WithoutCancel(t.Context()), t, path, held+time.Duration(round)*longer)
		atTheNextAsk[round] = grantedLate(t.Context(), t, path, held+time.Duration(round)*longer)
	}

	slices.Sort(atOnce[:])
	slices.Sort(atTheNextAsk[:])

	if sooner, later := atOnce[rounds/2], atTheNextAsk[rounds/2]; 2*sooner >= later {
		t.Errorf("a context that cannot end is served %v after the release, one that can %v: want the first well ahead",
			sooner, later)
	}
}
