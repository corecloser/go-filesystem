package filesystem_test

// The bounded check: every starting state, data size and mode, held to the
// contract; then readers racing writers, which may only see whole contents.

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"go.farcloser.world/xos"

	"go.farcloser.world/filesystem"
)

// start is a state a write starts from.
type start struct {
	name    string
	succeed *bool // whether the contract says it succeeds; nil when the platform decides
	setup   func(t *testing.T, path string)
}

func starts() []start {
	yes, no := true, false

	file := func(data string, mode os.FileMode) func(*testing.T, string) {
		return func(t *testing.T, path string) {
			t.Helper()

			if err := os.WriteFile(path, []byte(data), mode); err != nil {
				t.Fatal(err)
			}

			// Windows cannot remove a read-only file: give it back write
			// before the temporary directory goes.
			t.Cleanup(func() { _ = os.Chmod(path, 0o644) })
		}
	}

	return []start{
		{"missing", &yes, func(*testing.T, string) {}},
		{"empty", &yes, file("", 0o644)},
		{"holding data", &yes, file("old content", 0o600)},
		{"read-only", nil, file("old content", 0o444)},
		{"a directory", &no, func(t *testing.T, path string) {
			t.Helper()

			if err := os.Mkdir(path, 0o755); err != nil {
				t.Fatal(err)
			}
		}},
		{"a directory with an entry", &no, func(t *testing.T, path string) {
			t.Helper()

			if err := os.MkdirAll(filepath.Join(path, "entry"), 0o755); err != nil {
				t.Fatal(err)
			}
		}},
		{"in a missing directory", &no, func(*testing.T, string) {}},
	}
}

func TestBoundedWriteFile(t *testing.T) {
	t.Parallel()

	for _, from := range starts() {
		for _, size := range []int{0, 1, 4096, 1 << 20} {
			for _, perm := range []os.FileMode{0o600, 0o644, 0o444, 0o755} {
				dir := t.TempDir()
				if from.name == "in a missing directory" {
					dir = filepath.Join(dir, "missing")
				}

				path := filepath.Join(dir, "target")
				from.setup(t, path)

				before := take(path)
				listed := entries(dir)
				data := bytes.Repeat([]byte{'n'}, size)

				err := filesystem.WriteFile(path, data, perm)
				after := take(path)

				if after.kind == "file" {
					t.Cleanup(func() { _ = os.Chmod(path, 0o644) })
				}

				switch {
				case err == nil && !after.equal(snapshot{kind: "file", data: data, mode: expectedMode(perm)}):
					t.Fatalf("%s, %d bytes, %v: succeeded, but the path holds %s %v %d bytes",
						from.name, size, perm, after.kind, after.mode, len(after.data))
				case err != nil && !after.equal(before):
					t.Fatalf("%s, %d bytes, %v: failed (%v), and the path changed", from.name, size, perm, err)
				case from.succeed != nil && (err == nil) != *from.succeed:
					t.Fatalf(
						"%s, %d bytes, %v: error %v, the contract says succeed=%v",
						from.name,
						size,
						perm,
						err,
						*from.succeed,
					)
				}

				if left := strays(dir, "target", listed); len(left) != 0 {
					t.Fatalf("%s, %d bytes, %v: left %v behind", from.name, size, perm, left)
				}
			}
		}
	}
}

// TestWholeContents: readers racing writes that alternate two contents of
// different lengths see one or the other, whole, every time, and every write
// lands, on Windows too, the readers holding the file through xos.
func TestWholeContents(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "target")
	contents := [][]byte{bytes.Repeat([]byte{'a'}, 10), bytes.Repeat([]byte{'b'}, 70000)}

	if err := filesystem.WriteFile(path, contents[0], 0o644); err != nil {
		t.Fatal(err)
	}

	var (
		wg   sync.WaitGroup
		stop = make(chan struct{})
	)

	for range 4 {
		wg.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}

				// xos opens with FILE_SHARE_DELETE on Windows, which lets the rename land.
				data, err := xos.ReadFile(path)
				if err != nil {
					continue // Windows may refuse a read while the rename lands
				}

				if !bytes.Equal(data, contents[0]) && !bytes.Equal(data, contents[1]) {
					t.Errorf("a reader saw %d bytes, neither content whole", len(data))

					return
				}
			}
		})
	}

	const writes = 200

	landed := 0

	for i := range writes {
		err := filesystem.WriteFile(path, contents[i%2], 0o644)
		if err != nil {
			t.Errorf("write %d: %v", i, err)

			continue
		}

		landed++
	}

	close(stop)
	wg.Wait()

	if landed != writes {
		t.Errorf("%d of %d writes landed", landed, writes)
	}
}

// TestHeldTarget: a WriteFile over a file a reader holds open lands, the
// reader keeping the file it opened, on every platform when the reader opened
// it through xos; a reader that opened it through os.Open, with no
// FILE_SHARE_DELETE, makes Windows refuse the rename, so there the write fails
// and leaves the file whole, and lands once the reader lets go.
func TestHeldTarget(t *testing.T) {
	t.Parallel()

	for name, open := range map[string]func(string) (*os.File, error){"os.Open": os.Open, "xos.Open": xos.Open} {
		path := filepath.Join(t.TempDir(), "target")
		if err := filesystem.WriteFile(path, []byte("old"), 0o644); err != nil {
			t.Fatal(err)
		}

		reader, err := open(path)
		if err != nil {
			t.Fatal(err)
		}

		err = filesystem.WriteFile(path, []byte("new"), 0o644)
		refused := runtime.GOOS == "windows" && name == "os.Open"

		switch {
		case !refused && err != nil:
			t.Fatalf("%s held: %v; a rename over an open file lands here", name, err)
		case !refused:
			if got := take(path); !bytes.Equal(got.data, []byte("new")) {
				t.Fatalf("%s held: the write landed as %q", name, got.data)
			}

			if still, readErr := io.ReadAll(reader); readErr != nil || string(still) != "old" {
				t.Fatalf("%s held: the reader reads %q, %v; want the file it opened", name, still, readErr)
			}
		case err == nil:
			t.Fatalf("%s held: the write landed, where Windows refuses the rename", name)
		default:
			if got := take(path); !bytes.Equal(got.data, []byte("old")) {
				t.Fatalf("%s held: the refused write left %q", name, got.data)
			}
		}

		if err = reader.Close(); err != nil {
			t.Fatal(err)
		}

		if err = filesystem.WriteFile(path, []byte("after"), 0o644); err != nil {
			t.Fatalf("%s released: %v", name, err)
		}

		if got := take(path); !bytes.Equal(got.data, []byte("after")) {
			t.Fatalf("%s released: the path holds %q", name, got.data)
		}
	}
}

// TestLongName: a name as long as the filesystem takes is written, as
// os.WriteFile writes it, though it leaves no room for a temporary file named
// after it; one byte more fails for both.
func TestLongName(t *testing.T) {
	t.Parallel()

	for _, length := range []int{240, 241, 250, 255} {
		dir := t.TempDir()
		name := strings.Repeat("n", length)
		path := filepath.Join(dir, name)

		for _, content := range []string{"new", "replaced"} {
			if err := filesystem.WriteFile(path, []byte(content), 0o644); err != nil {
				t.Fatalf("a name of %d bytes, writing %q: %v", length, content, err)
			}

			if got := take(path); string(got.data) != content {
				t.Fatalf("a name of %d bytes holds %q, want %q", length, got.data, content)
			}
		}

		if left := strays(dir, name, map[string]bool{}); len(left) != 0 {
			t.Fatalf("a name of %d bytes: left %v behind", length, left)
		}
	}

	dir := t.TempDir()
	tooLong := filepath.Join(dir, strings.Repeat("n", 256))

	if err := os.WriteFile(tooLong, []byte("n"), 0o644); err == nil {
		t.Skip("this filesystem takes a name of 256 bytes")
	}

	if err := filesystem.WriteFile(tooLong, []byte("n"), 0o644); err == nil {
		t.Fatal("a name of 256 bytes was written, which os.WriteFile refuses")
	}

	if left := entries(dir); len(left) != 0 {
		t.Fatalf("a name of 256 bytes: left %v behind", left)
	}
}

// deep is a path under base that is size bytes long, in directories of up to
// 200 bytes each.
func deep(base string, size int) string {
	path := base

	for len(path) < size {
		// What is left after a separator; never one byte short of the
		// size, which no name fills.
		step := min(size-len(path)-1, 200)
		if size-len(path)-1-step == 1 {
			step--
		}

		path += string(filepath.Separator) + strings.Repeat("d", step)
	}

	return path
}

// TestLongPath: a path as long as os.WriteFile writes is written, though it
// leaves no room for the path of a temporary file beside it. On the path
// way the temporary file's path is up to 15 bytes longer than the target's,
// and the longest 15 are refused.
func TestLongPath(t *testing.T) {
	t.Parallel()

	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	// writes says whether os.WriteFile writes a one-byte name at a path
	// of size bytes, and where.
	writes := func(size int) (string, bool) {
		dir := deep(base, size-2)
		if os.MkdirAll(dir, 0o755) != nil {
			return "", false
		}

		path := filepath.Join(dir, "a")
		if os.WriteFile(path, []byte("os"), 0o644) != nil {
			return "", false
		}

		return path, os.Remove(path) == nil
	}

	// The longest path it writes, searched for between one it does and
	// one no system here takes.
	shortest, longest := len(base)+8, 40000
	if _, ok := writes(shortest); !ok {
		t.Fatalf("os.WriteFile does not write a path of %d bytes", shortest)
	}

	for longest-shortest > 1 {
		middle := (shortest + longest) / 2
		if _, ok := writes(middle); ok {
			shortest = middle
		} else {
			longest = middle
		}
	}

	// On Windows the temporary file goes by its path, which is 15 bytes
	// longer than this target's: the longest 15 are not written there.
	written := shortest
	if runtime.GOOS == "windows" {
		written -= 15
	}

	for size := written - 20; size <= written; size++ {
		path, ok := writes(size)
		if !ok {
			t.Fatalf("os.WriteFile writes a path of %d bytes and not one of %d", shortest, size)
		}

		for _, content := range []string{"new", "replaced"} {
			if err = filesystem.WriteFile(path, []byte(content), 0o644); err != nil {
				t.Fatalf(
					"a path of %d bytes, the longest os.WriteFile writes being %d and the longest held to %d, writing %q: %v",
					size,
					shortest,
					written,
					content,
					err,
				)
			}

			if got := take(path); string(got.data) != content {
				t.Fatalf("a path of %d bytes holds %q, want %q", size, got.data, content)
			}
		}

		if left := strays(filepath.Dir(path), "a", map[string]bool{}); len(left) != 0 {
			t.Fatalf("a path of %d bytes: left %v behind", size, left)
		}
	}
}

// TestSymbolicLink: a name that is a symbolic link becomes the file written,
// and what it pointed to is left as it was.
func TestSymbolicLink(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	target, link := filepath.Join(dir, "target"), filepath.Join(dir, "link")

	if err := os.WriteFile(target, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(target, link); err != nil {
		t.Skipf("no symbolic link here: %v", err)
	}

	if err := filesystem.WriteFile(link, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}

	info, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}

	if !info.Mode().IsRegular() {
		t.Errorf("the link is now %v, want a regular file", info.Mode())
	}

	if got := take(link); string(got.data) != "new" {
		t.Errorf("the name holds %q, want what was written", got.data)
	}

	if got := take(target); string(got.data) != "old" {
		t.Errorf("what the link pointed to holds %q, want it left as it was", got.data)
	}
}

// TestHardLink: a name that has a hard link becomes the file written, a new
// one, and the link keeps the old file with the old content.
func TestHardLink(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path, link := filepath.Join(dir, "target"), filepath.Join(dir, "link")

	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := os.Link(path, link); err != nil {
		t.Skipf("no hard link here: %v", err)
	}

	kept := take(link)

	was, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}

	if err = filesystem.WriteFile(path, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}

	if got := take(path); string(got.data) != "new" {
		t.Errorf("the name holds %q, want what was written", got.data)
	}

	is, err := os.Lstat(link)
	if err != nil || !os.SameFile(was, is) || !take(link).equal(kept) {
		t.Errorf("the link holds %q, mode %v, want the old file as it was: %v", take(link).data, take(link).mode, err)
	}

	if named, statErr := os.Lstat(path); statErr != nil || os.SameFile(named, is) {
		t.Errorf("the name and its link are one file still: %v", statErr)
	}
}
