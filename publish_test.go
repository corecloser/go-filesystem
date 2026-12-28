package filesystem_test

// The contract of Publish, from its documentation:
//   - it ends one of two ways: it succeeds, and name holds the file source
//     was, its content and its mode, and source names nothing, but for the
//     two cases below where source and name are one file; or it fails before
//     the rename, and name and source are exactly as they were;
//   - it succeeds where a WriteFile to name does (contract_test.go), from the
//     directory of name or from another;
//   - it creates nothing: no temporary file, in either directory;
//   - a file that readers hold open is published, and replaced, the readers
//     keeping the file they opened: on Windows when they opened it through
//     xos;
//   - a source that is another name of the file at name, a hard link to it,
//     beside it or in another directory, is published with no error, and name
//     holds the file; on Unix the source stays;
//   - a source that is the name, however the two are spelled, is left where
//     it is, with what it held;
//   - a source that is not there is the error that says so;
//   - a source that is no regular file, a directory or a symbolic link (a
//     FIFO in publish_unix_test.go), is refused, and nothing changes;
//   - a source the process may not write is published on Unix, and is not on
//     Windows, where it cannot be flushed; one it may not read is not
//     published on Unix (publish_unix_test.go).

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"go.farcloser.world/xos"

	"go.farcloser.world/filesystem"
)

func TestBoundedPublish(t *testing.T) {
	t.Parallel()

	for _, from := range starts() {
		for _, size := range []int{0, 1, 1 << 20} {
			for _, perm := range []os.FileMode{0o600, 0o644, 0o755} {
				for _, beside := range []bool{true, false} {
					// A source is beside a name whose directory exists.
					if beside && from.name == "in a missing directory" {
						continue
					}

					boundedPublish(t, from, size, perm, beside)
				}
			}
		}
	}
}

func boundedPublish(t *testing.T, from start, size int, perm os.FileMode, beside bool) {
	t.Helper()

	dir, sourceDir := t.TempDir(), t.TempDir()
	if from.name == "in a missing directory" {
		dir = filepath.Join(dir, "missing")
	}

	if beside {
		sourceDir = dir
	}

	path, source := filepath.Join(dir, "target"), filepath.Join(sourceDir, "source")
	from.setup(t, path)

	data := bytes.Repeat([]byte{'n'}, size)
	if err := os.WriteFile(source, data, perm); err != nil {
		t.Fatal(err)
	}

	before, made := take(path), take(source)
	listed, listedSource := entries(dir), entries(sourceDir)

	err := filesystem.Publish(source, path)
	after, left := take(path), take(source)

	switch {
	case err == nil && (!after.equal(made) || left.kind != "missing"):
		t.Fatalf("%s, %d bytes, %v: published, but the path holds %s %v %d bytes and the source is %s",
			from.name, size, perm, after.kind, after.mode, len(after.data), left.kind)
	case err != nil && (!after.equal(before) || !left.equal(made)):
		t.Fatalf("%s, %d bytes, %v: failed (%v), and the path or the source changed", from.name, size, perm, err)
	case from.succeed != nil && (err == nil) != *from.succeed:
		t.Fatalf("%s, %d bytes, %v: error %v, the contract says succeed=%v", from.name, size, perm, err, *from.succeed)
	}

	if strayed := strays(dir, "target", listed); len(strayed) != 0 {
		t.Fatalf("%s, %d bytes, %v: left %v beside the name", from.name, size, perm, strayed)
	}

	if strayed := strays(sourceDir, "target", listedSource); len(strayed) != 0 {
		t.Fatalf("%s, %d bytes, %v: left %v beside the source", from.name, size, perm, strayed)
	}
}

// TestPublishOfNoFile: a source that is not there fails as such, and the
// name is as it was.
func TestPublishOfNoFile(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "target")

	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}

	before, listed := take(path), entries(dir)

	if err := filesystem.Publish(filepath.Join(dir, "source"), path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("publishing a source that is not there: %v, want that it does not exist", err)
	}

	if !take(path).equal(before) || len(strays(dir, "target", listed)) != 0 {
		t.Error("publishing a source that is not there changed the directory")
	}
}

// TestPublishOfAHardLinkToTheName: a source that is another name of the file
// at name, beside it or in another directory, is published with no error and
// name holds the file it held. On Unix the rename of one over the other does
// nothing, and the source stays.
func TestPublishOfAHardLinkToTheName(t *testing.T) {
	t.Parallel()

	for _, beside := range []bool{true, false} {
		dir, sourceDir := t.TempDir(), t.TempDir()
		if beside {
			sourceDir = dir
		}

		path, source := filepath.Join(dir, "target"), filepath.Join(sourceDir, "source")

		if err := os.WriteFile(path, []byte("content"), 0o600); err != nil {
			t.Fatal(err)
		}

		if err := os.Link(path, source); err != nil {
			t.Skipf("no hard link here: %v", err)
		}

		before, listed := take(path), entries(dir)

		was, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}

		if err = filesystem.Publish(source, path); err != nil {
			t.Fatalf("beside %v: publishing a hard link to the name: %v", beside, err)
		}

		if left := take(source); runtime.GOOS != "windows" && !left.equal(before) {
			t.Errorf("beside %v: published, and the source is now a %s", beside, left.kind)
		}

		is, err := os.Lstat(path)
		if err != nil || !os.SameFile(was, is) || !take(path).equal(before) {
			t.Errorf("beside %v: the name no longer holds the file it held: %v", beside, err)
		}

		if strayed := strays(dir, "target", listed); len(strayed) != 0 {
			t.Errorf("beside %v: left %v beside the name", beside, strayed)
		}
	}
}

// spellings are the ways to write the path of the file named target in dir
// that this filesystem takes: as it is, with a "." in it, through a symbolic
// link to dir, and in another case.
func spellings(t *testing.T, dir string) []string {
	t.Helper()

	separator := string(filepath.Separator)
	plain := filepath.Join(dir, "target")
	found := []string{plain, dir + separator + "." + separator + "target"}

	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err == nil {
		found = append(found, filepath.Join(link, "target"))
	}

	was, err := os.Lstat(plain)
	if err != nil {
		t.Fatal(err)
	}

	folded := filepath.Join(dir, "TARGET")
	if is, statErr := os.Lstat(folded); statErr == nil && os.SameFile(was, is) {
		found = append(found, folded)
	}

	return found
}

// TestPublishOfTheNameItself: a source that is the name, however each is
// spelled, is the one name the file has there, and is left: the file is
// where it was, with what it held, whether or not it has a name elsewhere.
func TestPublishOfTheNameItself(t *testing.T) {
	t.Parallel()

	for _, linked := range []bool{false, true} {
		dir := t.TempDir()
		path := filepath.Join(dir, "target")

		if err := os.WriteFile(path, []byte("content"), 0o600); err != nil {
			t.Fatal(err)
		}

		if linked {
			if err := os.Link(path, filepath.Join(dir, "another")); err != nil {
				t.Skipf("no hard link here: %v", err)
			}
		}

		before, listed := take(path), entries(dir)

		was, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}

		ways := spellings(t, dir)

		for _, source := range ways {
			for _, name := range ways {
				if err = filesystem.Publish(source, name); err != nil {
					t.Fatalf("linked %v: publishing %s as %s: %v", linked, source, name, err)
				}

				is, statErr := os.Lstat(path)
				if statErr != nil || !os.SameFile(was, is) || !take(path).equal(before) {
					t.Fatalf("linked %v: publishing %s as %s took the file from its name: %v",
						linked, source, name, statErr)
				}

				// The name may come out in the case it was published in.
				if now := entries(dir); len(now) != len(listed) {
					t.Fatalf("linked %v: publishing %s as %s left the directory holding %d names, want %d",
						linked, source, name, len(now), len(listed))
				}
			}
		}
	}
}

// TestPublishOfFilesHeldOpen: a source and a name that readers hold through
// xos are published and replaced, and each reader keeps the file it opened.
func TestPublishOfFilesHeldOpen(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path, source := filepath.Join(dir, "target"), filepath.Join(dir, "source")

	for name, content := range map[string]string{path: "old", source: "new"} {
		if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	replaced, err := xos.Open(path)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = replaced.Close() }()

	published, err := xos.Open(source)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = published.Close() }()

	if err = filesystem.Publish(source, path); err != nil {
		t.Fatalf("publishing a file held open over one held open: %v", err)
	}

	if got := take(path); string(got.data) != "new" || take(source).kind != "missing" {
		t.Errorf("the name holds %q and the source is %s", got.data, take(source).kind)
	}

	for want, reader := range map[string]*os.File{"old": replaced, "new": published} {
		if got, readErr := io.ReadAll(reader); readErr != nil || string(got) != want {
			t.Errorf("the reader of the %s file reads %q, %v", want, got, readErr)
		}
	}
}

// TestPublishOfAFileNotToBeWritten: a source the process may not write is
// published as it is on Unix; on Windows it cannot be flushed, and nothing
// changes.
func TestPublishOfAFileNotToBeWritten(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path, source := filepath.Join(dir, "target"), filepath.Join(dir, "source")

	if err := os.WriteFile(source, []byte("new"), 0o444); err != nil {
		t.Fatal(err)
	}

	// Windows cannot remove a read-only file.
	t.Cleanup(func() {
		_ = os.Chmod(source, 0o644)
		_ = os.Chmod(path, 0o644)
	})

	made := take(source)

	err := filesystem.Publish(source, path)

	switch {
	case runtime.GOOS != "windows" && (err != nil || !take(path).equal(made) || take(source).kind != "missing"):
		t.Errorf("publishing a read-only file: %v, and the name holds %q", err, take(path).data)
	case runtime.GOOS == "windows" && (err == nil || take(path).kind != "missing" || !take(source).equal(made)):
		t.Errorf("publishing a read-only file on Windows: %v, and the name or the source changed", err)
	}
}

func TestPublishOfWhatIsNoRegularFile(t *testing.T) {
	t.Parallel()

	for what, make := range map[string]func(t *testing.T, source string){
		"a directory": func(t *testing.T, source string) {
			t.Helper()

			if err := os.Mkdir(source, 0o755); err != nil {
				t.Fatal(err)
			}
		},
		"a symbolic link to a file": func(t *testing.T, source string) {
			t.Helper()

			file := source + ".file"
			if err := os.WriteFile(file, []byte("new"), 0o644); err != nil {
				t.Fatal(err)
			}

			if err := os.Symlink(file, source); err != nil {
				t.Skipf("no symbolic link here: %v", err)
			}
		},
	} {
		dir := t.TempDir()
		path, source := filepath.Join(dir, "target"), filepath.Join(dir, "source")

		if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}

		make(t, source)

		before, listed := take(path), entries(dir)

		was, err := os.Lstat(source)
		if err != nil {
			t.Fatal(err)
		}

		err = filesystem.Publish(source, path)
		if refused, is := errors.AsType[*fs.PathError](err); !is || refused.Op != "publish" || refused.Path != source {
			t.Errorf("publishing %s: %v, want it refused as no regular file", what, err)
		}

		if !take(path).equal(before) || len(strays(dir, "target", listed)) != 0 {
			t.Errorf("publishing %s changed the name or its directory", what)
		}

		if is, statErr := os.Lstat(source); statErr != nil || !os.SameFile(was, is) || is.Mode() != was.Mode() {
			t.Errorf("publishing %s changed the source: %v", what, statErr)
		}
	}
}
