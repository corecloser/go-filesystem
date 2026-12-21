package filesystem

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// errReplaced is the error of a name that names another file than the one
// held open: a temporary file's by the time it is committed or discarded, a
// published file's by the time it is opened.
var errReplaced = errors.New("the name no longer names the same file")

// errMoved is the error of a Commit whose name leads to another directory
// than the one its temporary file was made in.
var errMoved = errors.New("the path no longer leads to the directory the file was created in")

// Pending is a file being written, which becomes the file at its name when
// it is committed: what [WriteFile] does in one call, for content that comes
// as a stream. It is made by [Create], written through Write or ReadFrom,
// and ended by Commit or by Discard, one of which every Pending is owed: it
// holds an open file, and a temporary file beside its name.
//
// Until Commit the name holds what it held. A process that ends before it
// leaves the temporary file behind, and the name as it was.
//
// A Pending is not safe for concurrent use.
type Pending struct {
	where place
	// dir is the name's directory as filepath.Split gives it, and name the
	// temporary file's in it.
	dir, name string
	file      *os.File
	// over is set by Commit and by Discard, whatever they returned.
	over bool
}

// Create starts a write to the named file: it makes the temporary file
// beside it, as [WriteFile] does, with perm before umask and the access
// WriteFile gives that perm on Windows, and returns it open and empty. That
// it returned shows that the directory takes a file there, before there is
// any content. It says nothing of the name itself, which Commit is the first
// to try: one that is a directory, or longer than the directory takes, fails
// there, after the content was written.
//
// The error is the one os gave, and names the temporary file, by its name
// alone where the directory was opened.
func Create(name string, perm os.FileMode) (*Pending, error) {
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

	tmpName, file, err := createTemp(where, prefix)
	if err != nil {
		where.done()

		return nil, err
	}

	return &Pending{where: where, dir: dir, name: tmpName, file: file}, nil
}

// Write appends data to the file, as [os.File.Write] does. After Commit or
// Discard it fails as a write to a closed file.
func (p *Pending) Write(data []byte) (int, error) {
	return p.file.Write(data) //nolint:wrapcheck // as os gives it
}

// ReadFrom appends what source gives until its end, as [os.File.ReadFrom]
// does: it is what io.Copy calls.
func (p *Pending) ReadFrom(source io.Reader) (int64, error) {
	return p.file.ReadFrom(source) //nolint:wrapcheck // as os gives it, or source
}

// Commit makes what was written the file at the name, with the guarantees
// of [WriteFile] and their limits: it flushes the content, checks that the
// temporary file is still the one at its name, closes it, checks that the
// name still leads to the directory the temporary file is in, renames it
// over the name, and flushes the directory.
//
// When it fails before the rename the name is as it was and the temporary
// file is removed; but one that was replaced under its name, which is then
// another's file and is left alone: the file that was moved from under
// that name keeps what was written to it, and its mode, wherever it was
// moved. When the flush of the directory fails, it fails with the name
// already holding the content.
//
// A name whose path leads, by now, to another directory than the one the
// temporary file was made in, or to none, is not committed: the write was
// for the name, and the directory it began in is no longer at it. Each
// check is made before the rename and is no lock: what moves the
// directory, or replaces the temporary file, between a check and the
// rename is not seen, as what does so after Commit returned is not.
//
// The Pending is over either way: a second Commit fails and changes
// nothing, and Discard does nothing.
func (p *Pending) Commit() error {
	if p.over {
		return &fs.PathError{Op: "commit", Path: p.name, Err: fs.ErrClosed}
	}

	p.over = true

	defer p.where.done()

	err := p.file.Sync()

	// Until the rename has landed, the temporary file is all there is to
	// undo, while its name is still its own: looked at whatever the flush
	// did, since what is at that name is removed when this fails.
	own, namedErr := p.named("commit")
	if err == nil {
		err = namedErr
	}

	if closeErr := p.file.Close(); err == nil {
		err = closeErr
	}

	if err == nil {
		err = p.where.still()
	}

	if err == nil {
		err = p.where.rename(p.name)
	}

	if err != nil {
		if own {
			_ = p.where.remove(p.name)
		}

		return err
	}

	return syncDir(p.dir + ".")
}

// Discard gives the write up: it closes the temporary file and removes it,
// and the name is as it was. After Commit, landed or not, and after a first
// Discard, it does nothing and returns nil: it is what a caller defers.
//
// A temporary file that was replaced under its name is another's file, and
// is left where it is: that is its error. One that is gone is no error.
func (p *Pending) Discard() error {
	if p.over {
		return nil
	}

	p.over = true

	defer p.where.done()

	own, err := p.named("discard")
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}

	if closeErr := p.file.Close(); err == nil {
		err = closeErr
	}

	if own {
		if removeErr := p.where.remove(p.name); err == nil {
			err = removeErr
		}
	}

	return err
}

// named reports whether the temporary file's name still names the file that
// is held open, with the error that says why not: nothing is there, another
// file is, or the two could not be compared. ending is what asks, "commit"
// or "discard", as the error of a file that was replaced says it.
func (p *Pending) named(ending string) (bool, error) {
	held, err := p.file.Stat()
	if err != nil {
		return false, err //nolint:wrapcheck // as os gives it
	}

	there, err := p.where.lstat(p.name)
	if err != nil {
		return false, err
	}

	if !os.SameFile(held, there) {
		return false, &fs.PathError{Op: ending, Path: p.name, Err: errReplaced}
	}

	return true, nil
}
