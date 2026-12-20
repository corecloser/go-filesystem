//go:build !windows

package filesystem_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"go.farcloser.world/filesystem"
)

// The open of a FIFO waits for whoever writes to it: a Publish that opened
// one would not return.
func TestPublishOfAFIFO(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path, fifo := filepath.Join(dir, "target"), filepath.Join(dir, "source")

	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("no FIFO here: %v", err)
	}

	before, listed := take(path), entries(dir)
	refused := make(chan error, 1)

	go func() { refused <- filesystem.Publish(fifo, path) }()

	select {
	case err := <-refused:
		if failed, is := errors.AsType[*fs.PathError](err); !is || failed.Op != "publish" || failed.Path != fifo {
			t.Errorf("publishing a FIFO: %v, want it refused as no regular file", err)
		}
	case <-time.After(5 * time.Second):
		// The publish waits on the FIFO: a writer lets it go.
		writer, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0)
		if err == nil {
			_ = writer.Close()
		}

		t.Fatal("Publish has not returned after 5 s")
	}

	if !take(path).equal(before) || len(strays(dir, "target", listed)) != 0 {
		t.Error("publishing a FIFO changed the name or its directory")
	}

	if info, err := os.Lstat(fifo); err != nil || info.Mode()&os.ModeNamedPipe == 0 {
		t.Errorf("publishing a FIFO left %v at its name, %v", info, err)
	}
}

func TestPublishOfAFileNotToBeRead(t *testing.T) {
	t.Parallel()

	if os.Geteuid() == 0 {
		t.Skip("root reads any file")
	}

	for _, perm := range []os.FileMode{0o200, 0} {
		dir := t.TempDir()
		path, source := filepath.Join(dir, "target"), filepath.Join(dir, "source")

		if err := os.WriteFile(source, []byte("new"), 0o600); err != nil {
			t.Fatal(err)
		}

		if err := os.Chmod(source, perm); err != nil {
			t.Fatal(err)
		}

		listed := entries(dir)

		if err := filesystem.Publish(source, path); !errors.Is(err, fs.ErrPermission) {
			t.Errorf("publishing a file of mode %v: %v, want that it may not be opened", perm, err)
		}

		if take(path).kind != "missing" || len(strays(dir, "target", listed)) != 0 {
			t.Errorf("publishing a file of mode %v changed the directory", perm)
		}

		if info, err := os.Lstat(source); err != nil || info.Mode().Perm() != perm || info.Size() != 3 {
			t.Errorf("publishing a file of mode %v changed the source: %v", perm, err)
		}
	}
}
