//go:build !windows

package filesystem_test

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"go.farcloser.world/filesystem"
)

// killedEnv names, for the child TestAProcessKilledBeforeCommit starts, the
// path it writes to and does not commit.
const killedEnv = "GO_FILESYSTEM_TEST_KILLED"

const killedContent = "what the process had written when it was killed"

// killed is the child: it writes to a Pending, says so, and waits to be
// killed.
func killed(path string) int {
	pending, err := filesystem.Create(path, 0o644)
	if err == nil {
		_, err = pending.Write([]byte(killedContent))
	}

	if err != nil {
		fmt.Fprintln(os.Stderr, "writing:", err)

		return 1
	}

	fmt.Fprintln(os.Stdout, "written")

	// Not select {}: with no other goroutine the runtime ends the process
	// itself, as a deadlock, before anything kills it.
	for {
		time.Sleep(time.Hour)
	}
}

// TestAProcessKilledBeforeCommit: a process that ends between its writes and
// its Commit leaves the name as it was, whole, and the temporary file beside
// it. Only another process can be ended there, so a child is.
func TestAProcessKilledBeforeCommit(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "target")

	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}

	before, listed := take(path), entries(dir)

	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^$")

	child.Env = append(os.Environ(), killedEnv+"="+path)
	child.Stderr = os.Stderr

	said, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}

	if err = child.Start(); err != nil {
		t.Fatal(err)
	}

	line, err := bufio.NewReader(said).ReadString('\n')
	if err != nil || line != "written\n" {
		_ = child.Process.Kill()
		_ = child.Wait()

		t.Fatalf("the child said %q, %v", line, err)
	}

	if err = child.Process.Kill(); err != nil {
		t.Fatal(err)
	}

	_ = child.Wait()

	if ended, is := child.ProcessState.Sys().(syscall.WaitStatus); !is || !ended.Signaled() {
		t.Fatalf("the child ended by itself, %v, and was to be killed", child.ProcessState)
	}

	if after := take(path); !after.equal(before) {
		t.Fatalf("a process killed before its Commit left the name holding %q, mode %v", after.data, after.mode)
	}

	if left := take(only(t, dir, listed)); string(left.data) != killedContent {
		t.Fatalf("the temporary file of a process killed before its Commit holds %q", left.data)
	}
}

// TestAPendingLeavesNoFileOpen: a Pending that is committed, that fails to
// be, and that is discarded leaves the process with the files it had open.
// The count is the process's, so this runs sequential, before any parallel
// test opens one.
//
//nolint:paralleltest // counts the process's open files
func TestAPendingLeavesNoFileOpen(t *testing.T) {
	open := func() int {
		listed, err := os.ReadDir("/dev/fd")
		if err != nil {
			t.Skipf("no list of open files here: %v", err)
		}

		return len(listed)
	}

	dir := t.TempDir()
	landing, failing := filepath.Join(dir, "file"), filepath.Join(dir, "directory")

	if err := os.Mkdir(failing, 0o755); err != nil {
		t.Fatal(err)
	}

	write := func() {
		for _, target := range []string{landing, failing} {
			pending, err := filesystem.Create(target, 0o644)
			if err != nil {
				t.Fatal(err)
			}

			if _, err = pending.Write([]byte("n")); err != nil {
				t.Fatal(err)
			}

			if err = pending.Commit(); (err == nil) != (target == landing) {
				t.Fatalf("a Commit to %s returned %v", filepath.Base(target), err)
			}
		}

		given, err := filesystem.Create(landing, 0o644)
		if err != nil {
			t.Fatal(err)
		}

		if err = given.Discard(); err != nil {
			t.Fatal(err)
		}

		if err = filesystem.Publish(landing, filepath.Join(dir, "published")); err != nil {
			t.Fatal(err)
		}
	}

	write() // what the first opens for good, the runtime's own, is not a leak

	before := open()

	for range 20 {
		write()
	}

	if after := open(); after != before {
		t.Fatalf("%d files open before 60 Pendings and 20 publishes, %d after", before, after)
	}
}
