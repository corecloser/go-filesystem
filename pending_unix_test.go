//go:build !windows

package filesystem_test

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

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

	select {}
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

// TestADirectoryThatIsNoLongerTheNames: a Commit whose name leads to
// another directory than the one the temporary file was made in, or to
// none, fails, puts nothing at the name and leaves the file of that name in
// the directory that was moved as it was. The temporary file is removed
// from there, by Commit and by Discard, where the directory is held open,
// and stays there where the file goes by its path, which a perm of more
// than permission bits has it do.
func TestADirectoryThatIsNoLongerTheNames(t *testing.T) {
	t.Parallel()

	changes := map[string]func(dir, aside string) error{
		"moved, and another made at its path": func(dir, aside string) error {
			if err := os.Rename(dir, aside); err != nil {
				return err
			}

			return os.Mkdir(dir, 0o700)
		},
		"moved, and nothing at its path": os.Rename,
	}

	endings := map[string]func(*filesystem.Pending) error{
		"Commit":  (*filesystem.Pending).Commit,
		"Discard": (*filesystem.Pending).Discard,
	}

	for name, change := range changes {
		for ending, end := range endings {
			for how, perm := range map[string]os.FileMode{"held open": 0o600, "by its path": 0o600 | os.ModeSetuid} {
				t.Run(name+", "+ending+", "+how, func(t *testing.T) {
					t.Parallel()

					parent := t.TempDir()
					dir, aside := filepath.Join(parent, "dir"), filepath.Join(parent, "aside")
					path := filepath.Join(dir, "target")

					if err := os.Mkdir(dir, 0o700); err != nil {
						t.Fatal(err)
					}

					if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
						t.Fatal(err)
					}

					before, listed := take(path), entries(dir)

					pending, err := filesystem.Create(path, perm)
					if err != nil {
						t.Skipf("no file of the mode %v is made here: %v", perm, err)
					}

					if err = change(dir, aside); err != nil {
						t.Fatal(err)
					}

					if _, err = pending.Write([]byte("written")); err != nil {
						t.Fatal(err)
					}

					err = end(pending)

					refused, _ := errors.AsType[*fs.PathError](err)
					another := name == "moved, and another made at its path"

					switch {
					case ending == "Discard" && err != nil:
						t.Errorf("Discard: %v, want nil", err)
					case ending == "Commit" && err == nil:
						t.Error("Commit returned nil")
					case ending == "Commit" && !another && !errors.Is(err, fs.ErrNotExist):
						t.Errorf("Commit: %v, want that the directory does not exist", err)
					case ending == "Commit" && another && how == "held open" && (refused == nil || refused.Op != "commit"):
						t.Errorf("Commit: %v, want its own refusal of a directory that is no longer the name's", err)
					}

					if there := take(path); there.kind != "missing" {
						t.Errorf("%s put a %s holding %q at the name", ending, there.kind, there.data)
					}

					if !take(filepath.Join(aside, "target")).equal(before) {
						t.Errorf("%s changed the file in the directory that was moved", ending)
					}

					left := 0

					for entry := range entries(aside) {
						if !listed[entry] {
							left++
						}
					}

					want := 0
					if how == "by its path" {
						want = 1
					}

					if left != want {
						t.Errorf(
							"%s left %d files of its own in the directory that was moved, want %d",
							ending,
							left,
							want,
						)
					}

					if made := entries(dir); len(made) != 0 {
						t.Errorf("%s left %v in the directory at the name's path", ending, made)
					}
				})
			}
		}
	}
}

// TestALinkThatLeadsElsewhere: so does a Commit whose directory is a
// symbolic link that has been pointed at another directory since.
func TestALinkThatLeadsElsewhere(t *testing.T) {
	t.Parallel()

	parent := t.TempDir()
	first, second, link := filepath.Join(
		parent,
		"first",
	), filepath.Join(
		parent,
		"second",
	), filepath.Join(
		parent,
		"link",
	)

	for _, dir := range []string{first, second} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.Symlink(first, link); err != nil {
		t.Fatal(err)
	}

	pending, err := filesystem.Create(filepath.Join(link, "target"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	if _, err = pending.Write([]byte("written")); err != nil {
		t.Fatal(err)
	}

	if err = os.Remove(link); err == nil {
		err = os.Symlink(second, link)
	}

	if err != nil {
		t.Fatal(err)
	}

	if _, refused := errors.AsType[*fs.PathError](pending.Commit()); !refused {
		t.Error("Commit through a link that leads elsewhere now was not refused")
	}

	for _, dir := range []string{first, second} {
		if left := entries(dir); len(left) != 0 {
			t.Errorf("Commit left %v in %s", left, dir)
		}
	}
}

// TestALinkThatLeadsWhereItDid: a directory reached through a symbolic
// link, and one written with a ".." or a "." in it, is the name's still.
func TestALinkThatLeadsWhereItDid(t *testing.T) {
	t.Parallel()

	parent := t.TempDir()
	target, link := filepath.Join(parent, "real"), filepath.Join(parent, "link")

	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{
		filepath.Join(link, "through"),
		link + "/../real/./up",
		target + "//twice",
	} {
		pending, err := filesystem.Create(path, 0o600)
		if err == nil {
			_, err = pending.Write([]byte("written"))
		}

		if err == nil {
			err = pending.Commit()
		}

		if got := take(path); err != nil || string(got.data) != "written" {
			t.Errorf("%s: %v, and the name holds %q", path, err, got.data)
		}
	}
}

// TestARelativeNameIsOfTheWorkingDirectory: a name with no directory is in
// the working directory, and is committed while that is still the one it
// was created in.
func TestARelativeNameIsOfTheWorkingDirectory(t *testing.T) {
	first, second := t.TempDir(), t.TempDir()

	t.Chdir(first)

	pending, err := filesystem.Create("target", 0o600)
	if err != nil {
		t.Fatal(err)
	}

	if err = pending.Commit(); err != nil {
		t.Fatalf("Commit in the working directory: %v", err)
	}

	if pending, err = filesystem.Create("other", 0o600); err != nil {
		t.Fatal(err)
	}

	t.Chdir(second)

	if _, refused := errors.AsType[*fs.PathError](pending.Commit()); !refused {
		t.Error("Commit from another working directory was not refused")
	}

	if left := entries(first); len(left) != 1 || !left["target"] {
		t.Errorf("the first working directory holds %v", left)
	}

	if left := entries(second); len(left) != 0 {
		t.Errorf("the second working directory holds %v", left)
	}
}
