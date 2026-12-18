package filesystem

import (
	"errors"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"

	"go.farcloser.world/xos"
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
//
// It takes a path as long as os.WriteFile does where it may open the
// directory: the temporary file is then made and renamed by its name alone.
// On Windows, in a directory the process may not read, and with a perm of
// more than permission bits, the temporary file goes by its path, which is
// up to 15 bytes longer than the target's and may be refused where the
// target's would not be.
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
// temporary file when that is what could not be created or written, by its
// name alone where the directory was opened.
func WriteFile(name string, data []byte, perm os.FileMode) error {
	// The directory as it is written, and not as filepath.Dir cleans it: a
	// ".." after a symbolic link leads where the link does, which is not
	// where the path with both struck out leads.
	dir, base := filepath.Split(name)

	// A name too long to carry the prefix and the suffix as well is still one
	// os.WriteFile takes: its temporary file goes without it.
	prefix := tempPrefix + base
	if len(prefix)+tempSuffixMax > nameMax {
		prefix = tempPrefix
	}

	where := beside(dir, base, perm)
	defer where.done()

	tmpName, tmpFile, err := createTemp(where, prefix)
	if err != nil {
		return err
	}

	if err = fill(tmpFile, data); err == nil {
		err = where.rename(tmpName)
	}

	// Until the rename has landed, the temporary file is all there is to
	// undo. After it, that name is no longer this write's to remove.
	if err != nil {
		_ = where.remove(tmpName)

		return err
	}

	return syncDir(dir + ".")
}

// place is a directory a file is written in: how a temporary file of a name
// is created there, renamed over the target, and removed.
type place struct {
	create func(name string) (*os.File, error)
	rename func(name string) error
	remove func(name string) error
	done   func()
}

// beside is the directory of a target, dir and base as filepath.Split has
// them, by the open directory where the platform and the directory allow
// it, so that no path longer than the target's is given to the system; and
// by its path where they do not.
func beside(dir, base string, perm os.FileMode) place {
	// By the open directory only for a target that is a name in it: one
	// written "dir/", "." or ".." is refused as os refuses it, by its path.
	var root *os.Root
	if base != "" && base != "." && base != ".." {
		root = openRoot(dir, perm)
	}

	if root != nil {
		return place{
			create: func(name string) (*os.File, error) {
				return root.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, perm)
			},
			rename: func(name string) error { return root.Rename(name, base) },
			remove: root.Remove,
			done:   func() { _ = root.Close() },
		}
	}

	// Joined as they were split, with nothing cleaned.
	return place{
		create: func(name string) (*os.File, error) {
			return xos.OpenFile(dir+name, os.O_RDWR|os.O_CREATE|os.O_EXCL, perm)
		},
		rename: func(name string) error { return xos.Rename(dir+name, dir+base) },
		remove: func(name string) error { return os.Remove(dir + name) },
		done:   func() {},
	}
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
// would have given, which a Chmod after the fact would not. It returns the
// file's name in its directory.
func createTemp(where place, prefix string) (string, *os.File, error) {
	for try := 0; ; try++ {
		// The suffix is a name, not a secret: O_EXCL is what makes it unique.
		name := prefix + strconv.FormatUint(uint64(rand.Uint32()), 10) // #nosec G404 -- see above

		file, err := where.create(name)
		if !errors.Is(err, fs.ErrExist) || try >= tempAttempts {
			return name, file, err
		}
	}
}
