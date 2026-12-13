// Adapted from AtomicWriteFile in github.com/containerd/continuity,
// Copyright The containerd Authors, under the Apache License, Version 2.0,
// which is in the LICENSE-containerd file. Changed from it: the file is
// created with its mode, the directory is flushed, and the rename is xos's.

package filesystem

import (
	"errors"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"

	"github.com/forkcloser/go-xos"
)

// WriteFile writes data to the named file as os.WriteFile does, and atomically:
// it writes a temporary file beside it, then renames that over the name. A
// reader sees the old content or the new, never part of one, and a write that
// fails leaves the name as it was, but for the flush of the directory below.
//
// The name holds a new file after every write, which is where it differs from
// os.WriteFile: the file has perm before umask whatever mode the one it
// replaces had, a hard link to the old file keeps the old content, and a name
// that is a symbolic link becomes the file, what it pointed to left as it was.
// A path within 15 bytes of the longest the system takes may fail where
// os.WriteFile's would not: the temporary file's path is that much longer.
//
// It replaces a file that readers hold open, on Windows too when they opened
// it through xos.
//
// The data is flushed before the rename and the directory after it, so that a
// write that returned survives a crash. Only the data is flushed on Windows,
// in a directory the process may not read, and on a filesystem that has no
// flush for a directory: there a crash may undo a write that returned. When
// the flush of the directory fails, the write fails after the rename: the
// name then holds the data, which a crash may still undo.
//
// An error is the one the failing step gave, as os gives it. It names the
// temporary file when that is what could not be created or written.
//
//nolint:wrapcheck // os's errors, as os.WriteFile returns them
func WriteFile(name string, data []byte, perm os.FileMode) error {
	// A name too long to carry the prefix and the suffix as well is still one
	// os.WriteFile takes: its temporary file goes without it.
	prefix := tempPrefix + filepath.Base(name)
	if len(prefix)+tempSuffixMax > nameMax {
		prefix = tempPrefix
	}

	tmpFile, err := createTemp(filepath.Dir(name), prefix, perm)
	if err != nil {
		return err
	}

	tmpName := tmpFile.Name()

	if err = fill(tmpFile, data); err == nil {
		err = xos.Rename(tmpName, name)
	}

	// Until the rename has landed, the temporary file is all there is to
	// undo. After it, that name is no longer this write's to remove.
	if err != nil {
		_ = os.Remove(tmpName)

		return err
	}

	return syncDir(filepath.Dir(name))
}

// fill writes data to file and flushes it, and closes it whatever happened.
func fill(file *os.File, data []byte) error {
	_, err := file.Write(data)
	if err == nil {
		err = file.Sync()
	}

	if closeErr := file.Close(); err == nil {
		err = closeErr
	}

	return err
}

const (
	// tempAttempts bounds the retries on a name collision, as os.CreateTemp does.
	tempAttempts = 10000
	// tempPrefix starts a temporary file's name, and tempSuffixMax is the
	// most digits that end it, a uint32's.
	tempPrefix    = ".tmp-"
	tempSuffixMax = 10
	// nameMax is the longest name the filesystems take: 255 bytes, or on
	// Windows 255 UTF-16 units, which a name's bytes never fall short of.
	nameMax = 255
)

// createTemp is os.CreateTemp with the mode the caller chose: created with
// perm, before umask, the temporary file lands with the mode os.WriteFile
// would have given, which a Chmod after the fact would not.
//
//nolint:wrapcheck // WriteFile, its only caller, returns it as os gave it
func createTemp(dir, prefix string, perm os.FileMode) (*os.File, error) {
	for try := 0; ; try++ {
		// The suffix is a name, not a secret: O_EXCL is what makes it unique.
		name := filepath.Join(dir, prefix+strconv.FormatUint(uint64(rand.Uint32()), 10)) // #nosec G404 -- see above

		file, err := xos.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, perm)
		if !errors.Is(err, fs.ErrExist) || try >= tempAttempts {
			return file, err
		}
	}
}
