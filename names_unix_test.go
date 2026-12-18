//go:build !windows

package filesystem_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"

	"go.farcloser.world/filesystem"
)

// tree is every name under a directory, with its mode.
func tree(t *testing.T, dir string) []string {
	t.Helper()

	var names []string

	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		info, err := entry.Info()
		if err != nil {
			return err
		}

		names = append(names, path+" "+info.Mode().String())

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	return names
}

// TestNameThatIsNoFile: a name that ends at a directory, however it is
// written, is refused as os.WriteFile refuses it, and nothing is left of the
// attempt. It sets the process's directory, for a name that is "..", so it
// is not parallel.
func TestNameThatIsNoFile(t *testing.T) {
	dir := t.TempDir()

	if err := os.MkdirAll(filepath.Join(dir, "sub", "inner"), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Chdir(filepath.Join(dir, "sub"))

	before := tree(t, dir)

	for _, name := range []string{
		".", "..", "inner/", "inner/.", "inner/..",
		dir + "/sub/", dir + "/sub/.", dir + "/sub/..", dir + "/sub/inner/../",
	} {
		theirs := os.WriteFile(name, []byte("new"), 0o644)
		ours := filesystem.WriteFile(name, []byte("new"), 0o644)

		if ours == nil || theirs == nil {
			t.Errorf("%q: WriteFile returned %v, os.WriteFile %v; want both refused", name, ours, theirs)
		}

		if after := tree(t, dir); !slices.Equal(before, after) {
			t.Fatalf("%q: the tree is now %v, want %v", name, after, before)
		}
	}
}

// TestParentOfALinkedDirectory: ".." after a symbolic link to a directory is
// the parent of the directory the link leads to, and that is where the file
// is written, as os.WriteFile writes it; not beside the link.
func TestParentOfALinkedDirectory(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	for _, made := range []string{filepath.Join("real", "sub"), "a"} {
		if err := os.MkdirAll(filepath.Join(dir, made), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.Symlink(filepath.Join(dir, "real", "sub"), filepath.Join(dir, "a", "b")); err != nil {
		t.Fatal(err)
	}

	// Not joined: filepath.Join strikes the ".." out with the link.
	through := dir + "/a/b/../"

	if err := filesystem.WriteFile(through+"ours", []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(through+"theirs", []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Both where the link leads, and nothing else anywhere: no file beside
	// the link, no temporary file.
	for where, want := range map[string][]string{
		"real":                       {"ours", "sub", "theirs"},
		"a":                          {"b"},
		filepath.Join("real", "sub"): {},
	} {
		entries, err := os.ReadDir(filepath.Join(dir, where))
		if err != nil {
			t.Fatal(err)
		}

		got := []string{}
		for _, entry := range entries {
			got = append(got, entry.Name())
		}

		if !slices.Equal(got, want) {
			t.Errorf("%s holds %v, want %v", where, got, want)
		}
	}
}

// TestDirectoryThatIsAFIFO: a name under a FIFO is refused at once, as
// os.WriteFile refuses it. Opening the FIFO to look would wait for whoever
// writes to it.
func TestDirectoryThatIsAFIFO(t *testing.T) {
	t.Parallel()

	fifo := filepath.Join(t.TempDir(), "fifo")

	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("no FIFO here: %v", err)
	}

	refused := make(chan error, 1)

	go func() { refused <- filesystem.WriteFile(fifo+"/x", []byte("new"), 0o644) }()

	select {
	case err := <-refused:
		if !errors.Is(err, syscall.ENOTDIR) {
			t.Errorf("WriteFile returned %v, want %v", err, syscall.ENOTDIR)
		}
	case <-time.After(5 * time.Second):
		// The write waits on the FIFO: a writer lets it go.
		writer, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0)
		if err == nil {
			_ = writer.Close()
		}

		t.Fatal("WriteFile has not returned after 5 s")
	}
}

// TestModeBeyondPermissionBits: a perm with setuid, setgid or sticky gives
// the file the mode os.WriteFile gives it, whatever the system makes of the
// bit.
func TestModeBeyondPermissionBits(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	for _, bit := range []os.FileMode{os.ModeSetuid, os.ModeSetgid, os.ModeSticky, os.ModeSetuid | os.ModeSetgid} {
		ours, theirs := filepath.Join(dir, "ours"+bit.String()), filepath.Join(dir, "theirs"+bit.String())

		oursErr := filesystem.WriteFile(ours, []byte("new"), 0o755|bit)
		theirsErr := os.WriteFile(theirs, []byte("new"), 0o755|bit)

		if (oursErr == nil) != (theirsErr == nil) {
			t.Fatalf("%v: WriteFile returned %v, os.WriteFile %v", bit, oursErr, theirsErr)
		}

		if oursErr != nil {
			continue
		}

		got, err := os.Stat(ours)
		if err != nil {
			t.Fatal(err)
		}

		want, err := os.Stat(theirs)
		if err != nil {
			t.Fatal(err)
		}

		if got.Mode() != want.Mode() {
			t.Errorf("%v: WriteFile gives %v, os.WriteFile %v", bit, got.Mode(), want.Mode())
		}
	}
}
