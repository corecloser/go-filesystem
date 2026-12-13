//go:build !windows

package filesystem_test

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/forkcloser/go-filesystem"
)

// cutShortEnv names, for the child TestWriteCutShort starts, the path it
// writes to under a limit on the size of a file.
const cutShortEnv = "GO_FILESYSTEM_TEST_CUT_SHORT"

const (
	cutShortLimit = 1 << 10
	cutShortSize  = 64 << 10
)

// cutShort is the child: it writes more than the system lets a file of its
// hold, and exits 0 when the write failed as a file too large.
func cutShort(path string) int {
	// Past the limit the system also signals, which would kill the process
	// before the write returned.
	signal.Ignore(syscall.SIGXFSZ)

	limit := syscall.Rlimit{Cur: cutShortLimit, Max: cutShortLimit}
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &limit); err != nil {
		fmt.Fprintln(os.Stderr, "setting the limit:", err)

		return 2
	}

	err := filesystem.WriteFile(path, bytes.Repeat([]byte("n"), cutShortSize), 0o644)
	if !errors.Is(err, syscall.EFBIG) {
		fmt.Fprintf(os.Stderr, "a write past the limit returned %v\n", err)

		return 1
	}

	return 0
}

// TestWriteCutShort: a write the system stops part way fails, and leaves the
// name as it was and nothing beside it. The limit that stops it is a
// process's, so a child takes it.
func TestWriteCutShort(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "target")

	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}

	before, listed := take(path), entries(dir)

	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^$")

	child.Env = append(os.Environ(), cutShortEnv+"="+path)

	if out, err := child.CombinedOutput(); err != nil {
		t.Fatalf("the child: %v: %s", err, out)
	}

	if after := take(path); !after.equal(before) {
		t.Fatalf("a write cut short left the path holding %d bytes, mode %v", len(after.data), after.mode)
	}

	if left := strays(dir, "target", listed); len(left) != 0 {
		t.Fatalf("a write cut short left %v behind", left)
	}
}
