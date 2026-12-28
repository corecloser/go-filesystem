//go:build !windows

package filesystem

import (
	"errors"
	"io/fs"
	"syscall"

	"go.farcloser.world/xos"
)

// syncDir flushes dir, which is what makes a rename inside it outlast a crash.
//
//nolint:wrapcheck // Pending.Commit and Publish, its callers, return it as os gave it
func syncDir(dir string) error {
	handle, err := xos.Open(dir)
	if err != nil {
		// A directory that may be written and not read refuses the open, and
		// there is no flushing it: the rename it just took is not a failure.
		if errors.Is(err, fs.ErrPermission) {
			return nil
		}

		return err
	}

	err = handle.Sync()
	// A filesystem with no flush for a directory answers EINVAL or
	// unsupported: there is nothing to flush it with, and nothing failed.
	if errors.Is(err, syscall.EINVAL) || errors.Is(err, errors.ErrUnsupported) {
		err = nil
	}

	if closeErr := handle.Close(); err == nil {
		err = closeErr
	}

	return err
}
