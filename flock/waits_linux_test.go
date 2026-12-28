package flock_test

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.farcloser.world/filesystem/flock"
)

// queued reports whether the kernel lists a call of this process as waiting
// in flock(2): /proc/locks has one line for each, marked "->", after the
// lock it waits behind.
func queued(t *testing.T) bool {
	t.Helper()

	locks, err := os.ReadFile("/proc/locks")
	if err != nil {
		t.Skipf("the kernel's list of locks cannot be read here: %v", err)
	}

	const marked = 6

	for line := range strings.SplitSeq(string(locks), "\n") {
		// "1: -> FLOCK  ADVISORY  WRITE 2146 08:06:1183748 0 EOF"
		fields := strings.Fields(line)
		if len(fields) >= marked && fields[1] == "->" && fields[2] == "FLOCK" &&
			fields[5] == strconv.Itoa(os.Getpid()) {
			return true
		}
	}

	return false
}

// TestAWaitThatCannotEndIsTheKernels: a call whose context cannot end waits
// in flock(2) itself, where the kernel queues it behind the holder, and is
// not one that asks again and again. No time is measured: the kernel says
// who waits.
//
// Not parallel, so that every parallel test of the package waits until this
// one is done: the call this process has waiting is then this test's.
//
//nolint:paralleltest // see above
func TestAWaitThatCannotEndIsTheKernels(t *testing.T) {
	path := newLockFile(t)

	holder, err := flock.Exclusive(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}

	granted := make(chan error, 1)

	go func() {
		lock, lockErr := flock.Exclusive(context.WithoutCancel(t.Context()), path)
		if lockErr == nil {
			lockErr = lock.Unlock()
		}

		granted <- lockErr
	}()

	listed := false

	for until := time.Now().Add(grantLimit); !listed && time.Now().Before(until); {
		if listed = queued(t); !listed {
			time.Sleep(time.Millisecond)
		}
	}

	if err = holder.Unlock(); err != nil {
		t.Fatal(err)
	}

	if err = <-granted; err != nil {
		t.Fatal(err)
	}

	if !listed {
		t.Errorf("a call whose context cannot end waited %v behind a holder, and the kernel never listed it as waiting",
			grantLimit)
	}
}
