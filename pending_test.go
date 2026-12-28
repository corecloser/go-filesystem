package filesystem_test

// The contract of a Pending, from its documentation and Create's:
//   - Create makes one temporary file beside the name, empty, with the mode
//     asked for less the umask, and fails where the directory takes none; it
//     is named ".tmp-", the name and a number, and ".tmp-" and a number when
//     the name is too long to carry both;
//   - until Commit the name holds what it held, whatever was written;
//   - Commit ends as a WriteFile of what was written ends (contract_test.go),
//     however it was written: by Write, in one piece or in several, or by
//     ReadFrom;
//   - Discard removes the temporary file and leaves the name as it was;
//   - a Pending is over after either: Discard then does nothing and returns
//     nil, a Commit fails and changes nothing, and a Write fails as one to a
//     closed file;
//   - a temporary file that is no longer the one at its name is not
//     committed, and what is at its name is left alone; one that is gone is
//     no error for Discard;
//   - either way, nothing is left beside the name.

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"go.farcloser.world/xos"

	"go.farcloser.world/filesystem"
)

// writing is a way to give a Pending its content.
type writing struct {
	name string
	fill func(pending *filesystem.Pending, data []byte) error
}

func writings() []writing {
	return []writing{
		{"one Write", func(pending *filesystem.Pending, data []byte) error {
			_, err := pending.Write(data)

			return err
		}},
		{"Writes of 1000 bytes", func(pending *filesystem.Pending, data []byte) error {
			for chunk := range slices.Chunk(data, 1000) {
				if _, err := pending.Write(chunk); err != nil {
					return err
				}
			}

			return nil
		}},
		{"io.Copy", func(pending *filesystem.Pending, data []byte) error {
			// A reader that is nothing else: io.Copy then asks the Pending.
			copied, err := io.Copy(pending, struct{ io.Reader }{bytes.NewReader(data)})
			if err == nil && copied != int64(len(data)) {
				return io.ErrShortWrite
			}

			return err
		}},
	}
}

// only is the one name dir holds that it did not before, the target aside:
// the temporary file of a Pending.
func only(t *testing.T, dir string, before map[string]bool) string {
	t.Helper()

	left := strays(dir, "target", before)
	if len(left) != 1 {
		t.Fatalf("a Pending has %v beside its name, want one temporary file", left)
	}

	return filepath.Join(dir, left[0])
}

func TestBoundedPending(t *testing.T) {
	t.Parallel()

	for _, from := range starts() {
		for _, size := range []int{0, 1, 4096, 1 << 20} {
			for _, perm := range []os.FileMode{0o600, 0o644, 0o444, 0o755} {
				for _, how := range writings() {
					boundedPending(t, from, size, perm, how)
				}
			}
		}
	}
}

func boundedPending(t *testing.T, from start, size int, perm os.FileMode, how writing) {
	t.Helper()

	dir := t.TempDir()
	if from.name == "in a missing directory" {
		dir = filepath.Join(dir, "missing")
	}

	path := filepath.Join(dir, "target")
	from.setup(t, path)

	before, listed := take(path), entries(dir)
	data := bytes.Repeat([]byte{'n'}, size)
	what := from.name + ", " + how.name

	pending, err := filesystem.Create(path, perm)
	if err != nil {
		if from.name != "in a missing directory" {
			t.Fatalf("%s, %v: Create: %v", what, perm, err)
		}

		if after := take(path); !after.equal(before) || len(strays(dir, "target", listed)) != 0 {
			t.Fatalf("%s, %v: a Create that failed changed the directory", what, perm)
		}

		return
	}

	temporary := only(t, dir, listed)

	t.Cleanup(func() { _ = os.Chmod(temporary, 0o644) })

	if made := take(temporary); !made.equal(snapshot{kind: "file", data: []byte{}, mode: expectedMode(perm)}) {
		t.Fatalf("%s, %v: Create made a %s of %d bytes, mode %v", what, perm, made.kind, len(made.data), made.mode)
	}

	if err = how.fill(pending, data); err != nil {
		t.Fatalf("%s, %d bytes, %v: writing: %v", what, size, perm, err)
	}

	if during := take(path); !during.equal(before) {
		t.Fatalf("%s, %d bytes, %v: the name changed before Commit", what, size, perm)
	}

	err = pending.Commit()
	after := take(path)

	if after.kind == "file" {
		t.Cleanup(func() { _ = os.Chmod(path, 0o644) })
	}

	switch {
	case err == nil && !after.equal(snapshot{kind: "file", data: data, mode: expectedMode(perm)}):
		t.Fatalf("%s, %d bytes, %v: committed, but the path holds %s %v %d bytes",
			what, size, perm, after.kind, after.mode, len(after.data))
	case err != nil && !after.equal(before):
		t.Fatalf("%s, %d bytes, %v: Commit failed (%v), and the path changed", what, size, perm, err)
	case from.succeed != nil && (err == nil) != *from.succeed:
		t.Fatalf("%s, %d bytes, %v: error %v, the contract says succeed=%v", what, size, perm, err, *from.succeed)
	}

	if discardErr := pending.Discard(); discardErr != nil || !take(path).equal(after) {
		t.Fatalf(
			"%s, %d bytes, %v: a Discard after Commit returned %v, or changed the path",
			what,
			size,
			perm,
			discardErr,
		)
	}

	if left := strays(dir, "target", listed); len(left) != 0 {
		t.Fatalf("%s, %d bytes, %v: left %v behind", what, size, perm, left)
	}
}

// over checks that pending is over: a Discard does nothing and returns nil,
// a Commit and a Write fail as on a closed file, and the directory is as it
// is.
func over(t *testing.T, pending *filesystem.Pending, dir, what string) {
	t.Helper()

	path := filepath.Join(dir, "target")
	held, listed := take(path), entries(dir)

	if err := pending.Discard(); err != nil {
		t.Errorf("%s: a Discard returned %v, want nil", what, err)
	}

	if err := pending.Commit(); !errors.Is(err, fs.ErrClosed) {
		t.Errorf("%s: a Commit returned %v, want the error of a closed file", what, err)
	}

	if _, err := pending.Write([]byte("more")); !errors.Is(err, fs.ErrClosed) {
		t.Errorf("%s: a Write returned %v, want the error of a closed file", what, err)
	}

	if _, err := pending.ReadFrom(bytes.NewReader([]byte("more"))); !errors.Is(err, fs.ErrClosed) {
		t.Errorf("%s: a ReadFrom returned %v, want the error of a closed file", what, err)
	}

	if !take(path).equal(held) || len(strays(dir, "target", listed)) != 0 {
		t.Errorf("%s: the directory changed", what)
	}
}

// TestAPendingIsOverOnce: after a Discard, and after a Commit, the Pending
// does nothing more.
func TestAPendingIsOverOnce(t *testing.T) {
	t.Parallel()

	for _, existing := range []bool{false, true} {
		dir := t.TempDir()
		path := filepath.Join(dir, "target")

		if existing {
			if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
				t.Fatal(err)
			}
		}

		before, listed := take(path), entries(dir)

		discarded, err := filesystem.Create(path, 0o644)
		if err != nil {
			t.Fatal(err)
		}

		if _, err = discarded.Write([]byte("given up")); err != nil {
			t.Fatal(err)
		}

		if err = discarded.Discard(); err != nil {
			t.Fatalf("Discard: %v", err)
		}

		if !take(path).equal(before) || len(strays(dir, "target", listed)) != 0 {
			t.Fatalf("a Discard changed the name, or left %v behind", strays(dir, "target", listed))
		}

		over(t, discarded, dir, "after Discard")

		committed, err := filesystem.Create(path, 0o644)
		if err != nil {
			t.Fatal(err)
		}

		if _, err = committed.Write([]byte("kept")); err != nil {
			t.Fatal(err)
		}

		if err = committed.Commit(); err != nil {
			t.Fatalf("Commit: %v", err)
		}

		if got := take(path); string(got.data) != "kept" {
			t.Fatalf("a Commit left the name holding %q", got.data)
		}

		over(t, committed, dir, "after Commit")
	}
}

// TestTheTemporaryFilesName: from Create until it is ended, a Pending has
// one file beside its name, named ".tmp-", the name and a number; ".tmp-" and
// a number for a name of more than 240 bytes, which a name of 255 has no room
// for.
func TestTheTemporaryFilesName(t *testing.T) {
	t.Parallel()

	for ending, end := range map[string]func(*filesystem.Pending) error{
		"Commit":  (*filesystem.Pending).Commit,
		"Discard": (*filesystem.Pending).Discard,
	} {
		for _, named := range []struct {
			length int
			after  bool // whether the temporary file is named after it
		}{{6, true}, {240, true}, {241, false}, {255, false}} {
			dir := t.TempDir()
			name := strings.Repeat("n", named.length)

			prefix, want := ".tmp-", `".tmp-" and a number`
			if named.after {
				prefix, want = prefix+name, `".tmp-", the name and a number`
			}

			pending, err := filesystem.Create(filepath.Join(dir, name), 0o644)
			if err != nil {
				t.Fatalf("a name of %d bytes: %v", named.length, err)
			}

			beside := slices.Collect(maps.Keys(entries(dir)))

			if err = end(pending); err != nil {
				t.Fatalf("a name of %d bytes: %s: %v", named.length, ending, err)
			}

			if len(beside) != 1 {
				t.Fatalf("a name of %d bytes: before %s its directory held %v, want one temporary file",
					named.length, ending, beside)
			}

			number, found := strings.CutPrefix(beside[0], prefix)
			if _, err = strconv.ParseUint(number, 10, 32); !found || err != nil {
				t.Errorf("a name of %d bytes: before %s its temporary file was named %s, want %s",
					named.length, ending, beside[0], want)
			}
		}
	}
}

// TestATemporaryThatIsNoLongerItsOwn: a temporary file replaced under its
// name is not committed, and what replaced it is left alone, by Commit and
// by Discard; one that is gone fails a Commit and no Discard.
func TestATemporaryThatIsNoLongerItsOwn(t *testing.T) {
	t.Parallel()

	for name, end := range map[string]func(*filesystem.Pending) error{
		"Commit":  (*filesystem.Pending).Commit,
		"Discard": (*filesystem.Pending).Discard,
	} {
		for _, replaced := range []bool{true, false} {
			dir, aside := t.TempDir(), filepath.Join(t.TempDir(), "aside")
			path := filepath.Join(dir, "target")

			if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
				t.Fatal(err)
			}

			before, listed := take(path), entries(dir)

			pending, err := filesystem.Create(path, 0o644)
			if err != nil {
				t.Fatal(err)
			}

			if _, err = pending.Write([]byte("written")); err != nil {
				t.Fatal(err)
			}

			temporary := only(t, dir, listed)

			// Moved away and not removed: Windows keeps the name of a file
			// that is removed while it is open.
			if err = xos.Rename(temporary, aside); err != nil {
				t.Fatal(err)
			}

			if replaced {
				if err = os.WriteFile(temporary, []byte("another's"), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			err = end(pending)

			refused, _ := errors.AsType[*fs.PathError](err)

			switch {
			case replaced && (refused == nil || !strings.EqualFold(refused.Op, name)):
				t.Errorf("%s of a temporary file that was replaced: %v, want its own refusal of that file", name, err)
			case !replaced && name == "Commit" && !errors.Is(err, fs.ErrNotExist):
				t.Errorf("Commit of a temporary file that is gone: %v, want that it does not exist", err)
			case !replaced && name == "Discard" && err != nil:
				t.Errorf("Discard of a temporary file that is gone: %v, want nil", err)
			}

			if !take(path).equal(before) {
				t.Errorf("%s of a temporary file that is no longer its own changed the name", name)
			}

			there := take(temporary)

			switch {
			case replaced && string(there.data) != "another's":
				t.Errorf("%s left what replaced its temporary file as a %s holding %q", name, there.kind, there.data)
			case !replaced && there.kind != "missing":
				t.Errorf("%s of a temporary file that is gone made a %s at its name", name, there.kind)
			}

			if moved := take(aside); string(moved.data) != "written" {
				t.Errorf("%s reached the file that was moved away: it holds %q", name, moved.data)
			}

			over(t, pending, dir, "after a "+name+" that could not be")
		}
	}
}
