package filesystem

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"go.farcloser.world/xos"
)

// errNotRegular is the error of a source that is no regular file.
var errNotRegular = errors.New("not a regular file")

// Publish makes source the file at name, as the last step of [WriteFile]
// does for its own temporary file: for a file the caller made and keeps the
// name of, which readers may know, or which is kept from one run to the
// next. It flushes the content of source, renames it over name, and flushes
// the directory of name, and that of source when it is another.
//
// The two are on one filesystem, in one directory or in two. A reader sees
// at name the old file or source whole, and name holds a new file after it,
// as after a WriteFile. A publish that returned survives a crash where a
// WriteFile that returned does.
//
// It never removes source: when it fails before the rename, source and name
// are as they were. When the flush of a directory fails, it fails with name
// already holding the file.
//
// A source that is another name of the file name holds, a hard link to it,
// is published as the system renames one: on Unix that rename does nothing
// and succeeds, and the source stays.
//
// source is a regular file. A symbolic link, a directory, a FIFO and any
// other are refused before anything is opened, and so is a name that names
// another file by the time it is open. Publish makes no file: source keeps
// its mode, and on Windows the access it was made with.
//
// source is opened to be flushed, for reading, and on Windows for writing:
// one the process may not open so is not published. On Windows it is renamed
// while others hold it open, when they opened it through xos. A name that
// holds a read-only file is not replaced on Windows: the rename is refused, as
// os.Rename over it is, and the name keeps the old file.
//
// The error is the one the failing step gave, as os gives it.
func Publish(source, name string) error {
	// Looked at before it is opened: the open of a FIFO waits for whoever
	// writes to it, and that of a symbolic link is of the file it points
	// to, which is not what the rename moves.
	listed, err := os.Lstat(source)
	if err != nil {
		return err //nolint:wrapcheck // as os gives it
	}

	if !listed.Mode().IsRegular() {
		return &fs.PathError{Op: "publish", Path: source, Err: errNotRegular}
	}

	file, err := openToFlush(source)
	if err != nil {
		return err
	}

	err = held(file, listed, source)
	if err == nil {
		err = file.Sync()
	}

	if closeErr := file.Close(); err == nil {
		err = closeErr
	}

	if err != nil {
		return err
	}

	if err = xos.Rename(source, name); err != nil {
		return err //nolint:wrapcheck // as os gives it
	}

	// As they are written, and not as filepath.Dir cleans them: see Create.
	from, _ := filepath.Split(source)
	dir, _ := filepath.Split(name)

	err = syncDir(dir + ".")

	// The name that is gone is as much of the rename as the one that came.
	if from != dir {
		if fromErr := syncDir(from + "."); err == nil {
			err = fromErr
		}
	}

	return err
}

// held is nil when the open file is the one that was listed at source.
func held(file *os.File, listed os.FileInfo, source string) error {
	opened, err := file.Stat()
	if err != nil {
		return err //nolint:wrapcheck // as os gives it
	}

	if !os.SameFile(opened, listed) {
		return &fs.PathError{Op: "publish", Path: source, Err: errReplaced}
	}

	return nil
}
