package filesystem

import (
	"errors"
	"io/fs"
	"math/rand/v2"
	"os"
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
// On Windows, where a mode keeps only whether the owner may write, a perm that
// gives group and others nothing makes the file the current user's alone: it
// is created with an access list that names that user and nobody else and
// takes nothing from the directory, so that no content is ever in a file
// another account may open. An account that is not the user's, a service's or
// the system's, then does not read the file; an administrator is kept out no
// more than root is by a mode. With any other perm the file has the access
// its directory gives it, as a file os writes has. A volume that keeps no
// access list keeps none of this.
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
	pending, err := Create(name, perm)
	if err != nil {
		return err
	}

	if _, err = pending.Write(data); err != nil {
		_ = pending.Discard()

		return err
	}

	return pending.Commit()
}

// place is a directory a file is written in: how a temporary file of a name
// is created there, looked at, renamed over the target, and removed.
type place struct {
	create func(name string) (*os.File, error)
	lstat  func(name string) (os.FileInfo, error)
	// still is nil while the target's path leads to this directory, and
	// the error of one that leads elsewhere, or nowhere.
	still  func() error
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
			lstat: root.Lstat,
			// An open directory is followed where it is moved, and a rename
			// in it lands there, at no path the caller named.
			still:  func() error { return leads(root, dir) },
			rename: func(name string) error { return root.Rename(name, base) },
			remove: root.Remove,
			done:   func() { _ = root.Close() },
		}
	}

	// Joined as they were split, with nothing cleaned.
	return place{
		create: func(name string) (*os.File, error) {
			return createNew(dir+name, perm)
		},
		lstat: func(name string) (os.FileInfo, error) { return os.Lstat(dir + name) },
		// By its path, the rename itself finds no temporary file where the
		// path leads elsewhere.
		still:  func() error { return nil },
		rename: func(name string) error { return xos.Rename(dir+name, dir+base) },
		remove: func(name string) error { return os.Remove(dir + name) },
		done:   func() {},
	}
}

// leads is nil when dir, as filepath.Split gives it, leads to the directory
// that is open: it was moved, or the path was given another, when it does
// not.
func leads(root *os.Root, dir string) error {
	held, err := root.Stat(".")
	if err != nil {
		return err //nolint:wrapcheck // as os gives it
	}

	// As the directory was opened.
	there, err := os.Stat(dir + ".")
	if err != nil {
		return err //nolint:wrapcheck // as os gives it
	}

	if !os.SameFile(held, there) {
		return &fs.PathError{Op: "commit", Path: dir + ".", Err: errMoved}
	}

	return nil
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
