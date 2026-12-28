package flock_test

// What a lock is to another process, which only another process shows: the
// holder is a child, the test binary run again, and the test asks for the
// lock the child holds. And what the collector does to a lock, held and
// unlocked.

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"testing"
	"time"

	"go.farcloser.world/filesystem/flock"
)

// Each names, for the child a test starts, the lock file it locks and what it
// does with the lock.
const (
	holdsExclusiveEnv = "GO_FILESYSTEM_FLOCK_TEST_HOLDS_EXCLUSIVE"
	holdsSharedEnv    = "GO_FILESYSTEM_FLOCK_TEST_HOLDS_SHARED"
	keepsNothingEnv   = "GO_FILESYSTEM_FLOCK_TEST_KEEPS_NOTHING"
)

func TestMain(m *testing.M) {
	if path := os.Getenv(holdsExclusiveEnv); path != "" {
		os.Exit(holds(flock.TryExclusive, path))
	}

	if path := os.Getenv(holdsSharedEnv); path != "" {
		os.Exit(holds(flock.TryShared, path))
	}

	if path := os.Getenv(keepsNothingEnv); path != "" {
		os.Exit(keepsNothing(path))
	}

	m.Run()
}

// holds is the child that takes a lock, says so, and ends when its standard
// input does, without an Unlock.
func holds(take func(string) (*flock.Lock, error), path string) int {
	lock, err := take(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, "locking:", err)

		return 1
	}

	said(lock)

	return 0
}

// keepsNothing is the child that takes the exclusive lock as a process that
// runs once at a time does, keeping nothing of it, and has the collector run
// before it says so.
func keepsNothing(path string) int {
	if _, err := flock.TryExclusive(path); err != nil {
		fmt.Fprintln(os.Stderr, "locking:", err)

		return 1
	}

	collect()
	said(nil)

	return 0
}

// said tells the parent the child holds its lock, and returns when the
// child's standard input ends, with lock referred to until then.
func said(lock *flock.Lock) {
	fmt.Fprintln(os.Stdout, "held")

	_, _ = io.Copy(io.Discard, os.Stdin)

	runtime.KeepAlive(lock)
}

// collect returns once the collector has closed every file nothing refers
// to. A collection only queues the finalizer that closes one: it has run
// once a finalizer queued by a later collection has, since the finalizers of
// one collection run before those of the next.
func collect() {
	for range 2 {
		finalized := make(chan struct{})

		runtime.SetFinalizer(new([64]byte), func(*[64]byte) { close(finalized) })
		//revive:disable-next-line:call-to-gc // what a collection closes is what the test is of.
		runtime.GC()

		<-finalized
	}
}

// holding starts a child that locks the lock file at path as env says, and
// returns once it holds the lock, with what ends it. The test ends it: its
// context, which ends before its cleanups run, would kill it first.
func holding(t *testing.T, env, path string) (end func()) {
	t.Helper()

	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^$")

	child.Env = append(os.Environ(), env+"="+path)
	child.Stderr = os.Stderr

	input, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}

	output, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}

	if err = child.Start(); err != nil {
		t.Fatal(err)
	}

	end = sync.OnceFunc(func() { ended(t, child, input) })

	line, err := bufio.NewReader(output).ReadString('\n')
	if err != nil || line != "held\n" {
		end()

		t.Fatalf("the child said %q, %v", line, err)
	}

	return end
}

// ended ends a child that waits for the end of its standard input, and fails
// the test when the child failed.
func ended(t *testing.T, child *exec.Cmd, input io.Closer) {
	t.Helper()

	_ = input.Close()

	if err := child.Wait(); err != nil {
		t.Errorf("the child: %v", err)
	}
}

// refused fails unless take, on a lock file another process holds a
// conflicting lock of, is ErrLockWouldBlock alone and no lock.
func refused(t *testing.T, what string, take func(string) (*flock.Lock, error), path string) {
	t.Helper()

	lock, err := take(path)
	if !errors.Is(err, flock.ErrLockWouldBlock) || errors.Is(err, flock.ErrLockFail) || lock != nil {
		_ = lock.Unlock()

		t.Fatalf("%s = %v, %v; want ErrLockWouldBlock alone, no lock", what, lock, err)
	}
}

// TestHeldWithNothingReferringToIt: a lock whose holder kept nothing of it,
// and never unlocks it, is held while the holder runs: the collector, which
// closes a file nothing refers to, does not release it.
func TestHeldWithNothingReferringToIt(t *testing.T) {
	t.Parallel()

	path := newLockFile(t)

	done := holding(t, keepsNothingEnv, path)
	defer done()

	refused(t, "TryExclusive under a lock its holder kept nothing of", flock.TryExclusive, path)
	refused(t, "TryShared under a lock its holder kept nothing of", flock.TryShared, path)
}

// TestAnUnlockedLockIsCollected: a lock unlocked is referred to by its caller
// alone, and is collected once the caller drops it.
func TestAnUnlockedLockIsCollected(t *testing.T) {
	t.Parallel()

	lock, err := flock.TryExclusive(newLockFile(t))
	if err != nil {
		t.Fatal(err)
	}

	collected := make(chan struct{})

	runtime.SetFinalizer(lock, func(*flock.Lock) { close(collected) })

	if err = lock.Unlock(); err != nil {
		t.Fatal(err)
	}

	collect()

	select {
	case <-collected:
	case <-time.After(grantLimit):
		t.Fatal("a lock unlocked, and dropped, was never collected")
	}
}

// TestExclusiveBetweenProcesses: an exclusive lock another process holds
// refuses every lock, and is released when that process ends, which never
// unlocked it.
func TestExclusiveBetweenProcesses(t *testing.T) {
	t.Parallel()

	path := newLockFile(t)

	end := holding(t, holdsExclusiveEnv, path)
	defer end()

	refused(t, "TryExclusive under another process's exclusive lock", flock.TryExclusive, path)
	refused(t, "TryShared under another process's exclusive lock", flock.TryShared, path)

	end()

	// Waited for, not tried: Windows unlocks what a process held some time
	// after the process ended.
	lock := grantedWithin(t, unbounded(flock.Exclusive), path, "Exclusive, once the process that held ended")

	if err := lock.Unlock(); err != nil {
		t.Fatal(err)
	}
}

// TestSharedBetweenProcesses: a shared lock another process holds coexists
// with a shared lock, and refuses an exclusive one.
func TestSharedBetweenProcesses(t *testing.T) {
	t.Parallel()

	path := newLockFile(t)

	done := holding(t, holdsSharedEnv, path)
	defer done()

	lock, err := flock.TryShared(path)
	if err != nil {
		t.Fatalf("TryShared beside another process's shared lock: %v", err)
	}

	// Let go first: held, it would refuse the exclusive lock itself.
	if err = lock.Unlock(); err != nil {
		t.Fatal(err)
	}

	refused(t, "TryExclusive under another process's shared lock", flock.TryExclusive, path)
}
