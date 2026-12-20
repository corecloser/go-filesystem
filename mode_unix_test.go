//go:build !windows

package filesystem_test

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"go.farcloser.world/filesystem"
)

// testUmask is the process's umask for the run, so that what a mode is
// stripped to is known.
const testUmask = 0o022

func TestMain(m *testing.M) {
	syscall.Umask(testUmask)

	if path := os.Getenv(cutShortEnv); path != "" {
		os.Exit(cutShort(path))
	}

	if path := os.Getenv(killedEnv); path != "" {
		os.Exit(killed(path))
	}

	m.Run()
}

// expectedMode is the mode a written file has: what was asked, less the
// process's umask.
func expectedMode(perm os.FileMode) os.FileMode {
	return perm &^ testUmask
}

// TestModeUnderUmask: a written file has the mode os.WriteFile gives, under
// a umask that strips what was asked. The umask is the process's, so this
// runs sequential: Go runs every sequential test before any parallel one
// starts, and nothing else creates files meanwhile.
//
//nolint:paralleltest // sets the process's umask
func TestModeUnderUmask(t *testing.T) {
	syscall.Umask(0o077)
	defer syscall.Umask(testUmask)

	dir := t.TempDir()

	ours, theirs := filepath.Join(dir, "ours"), filepath.Join(dir, "theirs")

	if err := filesystem.WriteFile(ours, []byte("n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(theirs, []byte("n"), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := os.Stat(ours)
	if err != nil {
		t.Fatal(err)
	}

	want, err := os.Stat(theirs)
	if err != nil {
		t.Fatal(err)
	}

	if got.Mode().Perm() != want.Mode().Perm() || want.Mode().Perm() != 0o600 {
		t.Fatalf("under umask 0o077, WriteFile gives %v, os.WriteFile %v", got.Mode().Perm(), want.Mode().Perm())
	}
}

// TestDirectoryNotReadable: a directory the process may write and search but
// not read takes a write, as it takes os.WriteFile's. Root reads any
// directory, so the case does not exist for it.
func TestDirectoryNotReadable(t *testing.T) {
	t.Parallel()

	if os.Geteuid() == 0 {
		t.Skip("root reads any directory")
	}

	dir := filepath.Join(t.TempDir(), "dropbox")
	if err := os.Mkdir(dir, 0o300); err != nil {
		t.Fatal(err)
	}

	// TempDir's removal lists the directory.
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	path := filepath.Join(dir, "file")

	for _, content := range []string{"new", "replaced"} {
		if err := filesystem.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("writing %q: %v", content, err)
		}

		got, err := os.ReadFile(path)
		if err != nil || string(got) != content {
			t.Fatalf("after writing %q the path holds %q (%v)", content, got, err)
		}
	}
}

// TestLeavesNoFileOpen: a write, landed or failed, leaves the process with
// the files it had open. The count is the process's, so this runs sequential,
// before any parallel test opens one.
//
//nolint:paralleltest // counts the process's open files
func TestLeavesNoFileOpen(t *testing.T) {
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
		if err := filesystem.WriteFile(landing, []byte("n"), 0o644); err != nil {
			t.Fatal(err)
		}

		if err := filesystem.WriteFile(failing, []byte("n"), 0o644); err == nil {
			t.Fatal("a write over a directory landed")
		}
	}

	write() // what the first write opens for good, the runtime's own, is not a leak

	before := open()

	for range 20 {
		write()
	}

	if after := open(); after != before {
		t.Fatalf("%d files open before 40 writes, %d after", before, after)
	}
}
